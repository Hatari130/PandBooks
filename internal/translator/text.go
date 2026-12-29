package translator

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"bookpress/internal/storage"
)

type batchLimits struct {
	chars, items int
	interval     time.Duration
}

func limitsFor(provider string) batchLimits {
	switch provider {
	case "baidu": // under the 6,000 byte ceiling, including four-byte runes
		return batchLimits{1450, 1, 1050 * time.Millisecond}
	case "youdao", "youdao-llm", "aliyun":
		return batchLimits{4500, 1, 220 * time.Millisecond}
	case "niutrans", "niutrans-v2", "openl":
		return batchLimits{1900, 1, 300 * time.Millisecond}
	case "qwen-mt":
		return batchLimits{3000, 1, 0}
	case "caiyun":
		return batchLimits{1800, 8, 220 * time.Millisecond}
	case "tencent", "volcengine":
		return batchLimits{4600, 8, 220 * time.Millisecond}
	default:
		return batchLimits{4800, 8, 0}
	}
}

type paceKey struct{}
type pacing struct {
	interval time.Duration
	next     time.Time
}

// The translation-only job uses a single worker. Pace all requests including
// titles and chunks, without sharing rate state between jobs or providers.
func withPacing(ctx context.Context, interval time.Duration) context.Context {
	if interval <= 0 || ctx.Value(paceKey{}) != nil {
		return ctx
	}
	return context.WithValue(ctx, paceKey{}, &pacing{interval: interval})
}
func waitForRequest(ctx context.Context) error {
	if p, _ := ctx.Value(paceKey{}).(*pacing); p != nil {
		if d := time.Until(p.next); d > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(d):
			}
		}
		p.next = time.Now().Add(p.interval)
	}
	return ctx.Err()
}

func sampleText(st storage.AppSettings) string {
	if TranslationOnly(st) {
		switch canonicalLang(st.APISourceLang) {
		case "zh-CN", "zh-TW":
			return "这本书很有趣。"
		case "en":
			return "This book is interesting."
		case "ja":
			return "この本は面白いです。"
		case "ko":
			return "이 책은 재미있어요."
		case "fr":
			return "Ce livre est intéressant."
		case "de":
			return "Dieses Buch ist interessant."
		case "es":
			return "Este libro es interesante."
		case "ru":
			return "Эта книга интересная."
		case "it":
			return "Questo libro è interessante."
		case "pt":
			return "Este livro é interessante."
		}
	}
	if strings.HasPrefix(canonicalLang(st.TargetLang), "en") {
		return "这本书很有趣。"
	}
	return "This book is interesting."
}

// Keep footnotes and inline emphasis out of plain-text translators. If a
// provider drops, reorders or invents a marker, never commit a damaged block.
var protectedInline = regexp.MustCompile("(?i)<sup>[^<>]{1,96}</sup>|\\*{1,3}|⟦[0-9]+⟧")
var inlineToken = regexp.MustCompile("⟦[0-9]+⟧")

type markedText struct {
	value string
	marks []string
}

func protectInline(input string) markedText {
	var m markedText
	m.value = protectedInline.ReplaceAllStringFunc(input, func(match string) string {
		m.marks = append(m.marks, match)
		return fmt.Sprintf("⟦%d⟧", len(m.marks))
	})
	return m
}
func (m markedText) restore(text string) (string, error) {
	i := 0
	valid := true
	text = inlineToken.ReplaceAllStringFunc(text, func(token string) string {
		i++
		if i > len(m.marks) || token != fmt.Sprintf("⟦%d⟧", i) {
			valid = false
			return token
		}
		return m.marks[i-1]
	})
	if !valid || i != len(m.marks) {
		return "", errors.New("服务未保留原文的脚注或强调标记，已保留原稿。请更换服务或手动校订此段")
	}
	return strings.TrimSpace(text), nil
}

// Split on sentence or word boundaries without dividing UTF-8 or placeholders.
func splitText(input string, n int) []string {
	runes := []rune(input)
	var parts []string
	for len(runes) > n {
		cut, space := n, 0
		for i := n - 1; i >= n/2; i-- {
			if strings.ContainsRune("。？！…\n.?!；", runes[i]) {
				cut = i + 1
				space = 0
				break
			}
			if space == 0 && unicode.IsSpace(runes[i]) {
				space = i + 1
			}
		}
		if space > 0 {
			cut = space
		}
		for i := cut - 1; i >= max(0, cut-12); i-- {
			if runes[i] == '⟧' {
				break
			}
			if runes[i] == '⟦' && i > 0 {
				cut = i
				break
			}
		}
		parts = append(parts, string(runes[:cut]))
		runes = runes[cut:]
	}
	if len(runes) > 0 {
		parts = append(parts, string(runes))
	}
	return parts
}

func translateTextList(ctx context.Context, st storage.AppSettings, terms []storage.GlossaryEntry, source []string) ([]string, error) {
	if err := validateAPI(st); err != nil {
		return nil, err
	}
	from, to, err := languagePair(st)
	if err != nil {
		return nil, err
	}
	lim := limitsFor(st.Provider)
	if st.BatchMaxChars >= 400 {
		lim.chars = min(lim.chars, st.BatchMaxChars)
	}
	ctx = withPacing(ctx, lim.interval)
	marks := make([]markedText, len(source))
	results := make([]string, len(source))
	var rows []string
	var owners []int
	for i, s := range source {
		marks[i] = protectInline(s)
		for _, part := range splitText(marks[i].value, lim.chars) {
			if strings.TrimSpace(part) == "" {
				continue
			}
			rows = append(rows, part)
			owners = append(owners, i)
		}
	}
	if len(rows) == 0 {
		return nil, errors.New("没有可翻译的文字")
	}
	for start := 0; start < len(rows); {
		end, chars := start, 0
		for end < len(rows) && end-start < lim.items {
			n := utf8.RuneCountInString(rows[end])
			if end > start && n+chars > lim.chars {
				break
			}
			chars += n
			end++
		}
		if err := waitForRequest(ctx); err != nil {
			return nil, err
		}
		out, err := requestTranslation(ctx, st, from, to, rows[start:end], terms)
		if err != nil {
			return nil, err
		}
		if len(out) != end-start {
			return nil, fmt.Errorf("翻译服务返回 %d 段，预期 %d 段。已停止，避免译文错位", len(out), end-start)
		}
		for i, part := range out {
			idx := owners[start+i]
			if strings.TrimSpace(part) == "" {
				return nil, errors.New("翻译服务返回空段落，未保存本批译文")
			}
			if results[idx] != "" && !strings.HasPrefix(to, "zh") && !strings.HasPrefix(to, "ZH") && to != "ja" && to != "jp" && to != "cht" {
				results[idx] += " "
			}
			results[idx] += strings.TrimSpace(part)
		}
		start = end
	}
	for i, text := range results {
		if text == "" {
			return nil, errors.New("原文包含空段，未保存本批译文")
		}
		if results[i], err = marks[i].restore(text); err != nil {
			return nil, err
		}
	}
	return results, nil
}
