package parser

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"bookpress/internal/storage"
)

var (
	reHTMLComment   = regexp.MustCompile(`(?s)<!--.*?-->`)
	reMultiBlank    = regexp.MustCompile(`\n\s*\n+`)
	reHeading       = regexp.MustCompile(`^(#{1,6})\s+(.+)$`)
	reHR            = regexp.MustCompile(`^[-*_]{3,}$`)
	reMDImg         = regexp.MustCompile(`^!\[([^\]]*)\]\(([^)]+)\)$`)
	reHTMLImg       = regexp.MustCompile(`(?i)^(?:<div[^>]*>\s*)?<img\s+[^>]*src=["']([^"']+)["'][^>]*>(?:\s*</div>)?$`)
	reLatexSup      = regexp.MustCompile(`\$\s*\^\{([^}]{1,30})\}\s*\$`)
	reHeaderLeft    = regexp.MustCompile(`(?i)^(?:#{0,4}\s*)?(?:\d{1,4}|[ivxlcdm]{1,7})\s*[:·•.–\-|]\s*(.+)$`)
	reHeaderRight   = regexp.MustCompile(`(?i)^(?:#{0,4}\s*)?(.+?)\s*[:·•.–\-|]\s*(?:\d{1,4}|[ivxlcdm]{1,7})$`)
	reSpaceHeaderL  = regexp.MustCompile(`(?i)^(?:#{0,4}\s*)?(?:\d{1,4}|[ivxlcdm]{1,6})\s+[A-Za-z\p{Han}\p{Hiragana}\p{Katakana}].*$`)
	reSpaceHeaderR  = regexp.MustCompile(`(?i)^(?:#{0,4}\s*)?[A-Za-z\p{Han}\p{Hiragana}\p{Katakana}].*\s+(?:\d{1,4}|[ivxlcdm]{1,6})$`)
	reBarePageNum   = regexp.MustCompile(`(?i)^[-–—\[\(\s]*(?:(?:p\.?|page)\s*)?(?:\d{1,4}|[ivxlcdm]{1,7})[-–—\]\)\s]*$`)
	reNonAlnumLoose = regexp.MustCompile(`[^\p{L}\p{N}]+`)
	reStripChapLead = regexp.MustCompile(`(?i)^(?:chapter\s+\w+|part\s+\w+|\d+[.)、:\s]+|第[一二三四五六七八九十百\d]+[章节讲篇部]\s*)`)
	reBrokenFiRight = regexp.MustCompile(`¤([A-Za-z])`)
	reBrokenFiLeft  = regexp.MustCompile(`([A-Za-z])¤`)
	reBrokenFlRight = regexp.MustCompile(`®([A-Za-z])`)
	reBrokenFlLeft  = regexp.MustCompile(`([A-Za-z])®`)
)

func FixBrokenLigatures(s string) string {
	s = strings.NewReplacer(
		"\uFB00", "ff",
		"\uFB01", "fi",
		"\uFB02", "fl",
		"\uFB03", "ffi",
		"\uFB04", "ffl",
		"\uFB05", "st",
		"\uFB06", "st",
	).Replace(s)
	if strings.Contains(s, "¤") {
		s = reBrokenFiLeft.ReplaceAllString(s, "${1}fi")
		s = reBrokenFiRight.ReplaceAllString(s, "fi${1}")
	}
	if strings.Contains(s, "®") {
		s = reBrokenFlLeft.ReplaceAllString(s, "${1}fl")
		s = reBrokenFlRight.ReplaceAllString(s, "fl${1}")
	}
	return s
}

func normLooseTitle(s string) string {
	s = strings.ToLower(FixBrokenLigatures(s))
	return reNonAlnumLoose.ReplaceAllString(s, "")
}

func looksLikeRunningEdge(line, bookTitle, chapTitle string) bool {
	flat := strings.TrimSpace(strings.TrimLeft(line, "#"))
	if flat == "" || len([]rune(flat)) > 110 {
		return false
	}
	if reBarePageNum.MatchString(flat) {
		return true
	}
	if strings.HasSuffix(flat, ".") || strings.HasSuffix(flat, "?") || strings.HasSuffix(flat, "!") ||
		strings.HasSuffix(flat, "。") || strings.HasSuffix(flat, "？") || strings.HasSuffix(flat, "！") {
		return false
	}
	if reHeaderLeft.MatchString(line) || reHeaderRight.MatchString(line) ||
		reSpaceHeaderL.MatchString(line) || reSpaceHeaderR.MatchString(line) {
		return true
	}
	flatNorm := normLooseTitle(flat)
	if len(flatNorm) < 4 {
		return false
	}
	for _, ref := range []string{bookTitle, chapTitle, reStripChapLead.ReplaceAllString(chapTitle, "")} {
		rn := normLooseTitle(ref)
		if len(rn) >= 4 && (flatNorm == rn || (len(flatNorm) >= 8 && (strings.Contains(rn, flatNorm) || strings.Contains(flatNorm, rn)))) {
			return true
		}
	}
	return false
}

func NormalizeLatexSup(s string) string {
	return reLatexSup.ReplaceAllString(s, "<sup>$1</sup>")
}

func DetectLanguage(sample string) string {
	var kana, cjk, latin int
	for _, r := range sample {
		switch {
		case (r >= 0x3040 && r <= 0x30FF) || (r >= 0x31F0 && r <= 0x31FF):
			kana++
		case unicode.Is(unicode.Han, r):
			cjk++
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z'):
			latin++
		}
	}
	if kana > 15 || (kana >= 2 && kana*8 >= cjk && kana+cjk > latin) {
		return "ja"
	}
	if cjk > latin {
		return "zh"
	}
	if latin > 0 {
		return "en"
	}
	return "auto"
}

func StripRunningHeaderFooter(pageText, bookTitle, chapTitle string, isFirstPage bool) string {
	pageText = FixBrokenLigatures(pageText)
	rawLines := strings.Split(strings.ReplaceAll(pageText, "\r\n", "\n"), "\n")
	for len(rawLines) > 0 && strings.TrimSpace(rawLines[0]) == "" {
		rawLines = rawLines[1:]
	}
	for len(rawLines) > 0 && strings.TrimSpace(rawLines[len(rawLines)-1]) == "" {
		rawLines = rawLines[:len(rawLines)-1]
	}

	// Top running header (1-line or 2-line wrapped)
	if len(rawLines) > 1 && !isFirstPage {
		if len(rawLines) >= 3 && looksLikeRunningEdge(strings.TrimSpace(rawLines[0])+" "+strings.TrimSpace(rawLines[1]), bookTitle, chapTitle) {
			rawLines = rawLines[2:]
		} else if looksLikeRunningEdge(strings.TrimSpace(rawLines[0]), bookTitle, chapTitle) {
			rawLines = rawLines[1:]
		}
	}

	// Bottom running footer (2-line wrapped or 1-line) & bare page numbers
	for len(rawLines) > 1 {
		last := strings.TrimSpace(rawLines[len(rawLines)-1])
		if last == "" {
			rawLines = rawLines[:len(rawLines)-1]
			continue
		}
		if len(rawLines) >= 3 {
			prev := strings.TrimSpace(rawLines[len(rawLines)-2])
			if prev != "" && looksLikeRunningEdge(prev+" "+last, bookTitle, chapTitle) {
				rawLines = rawLines[:len(rawLines)-2]
				continue
			}
		}
		if looksLikeRunningEdge(last, bookTitle, chapTitle) {
			rawLines = rawLines[:len(rawLines)-1]
			continue
		}
		break
	}

	for len(rawLines) > 0 && strings.TrimSpace(rawLines[0]) == "" {
		rawLines = rawLines[1:]
	}
	return strings.TrimSpace(strings.Join(rawLines, "\n"))
}

func MarkdownToBlocks(md string, chapNum int) []storage.Block {
	cleaned := reHTMLComment.ReplaceAllString(md, "")
	cleaned = strings.ReplaceAll(cleaned, "\r\n", "\n")
	cleaned = FixBrokenLigatures(cleaned)
	cleaned = NormalizeLatexSup(cleaned)

	chunks := reMultiBlank.Split(strings.TrimSpace(cleaned), -1)
	blocks := make([]storage.Block, 0, len(chunks))
	idx := 0

	nextID := func() string {
		idx++
		return fmt.Sprintf("c%d-b%d", chapNum, idx)
	}

	for i := 0; i < len(chunks); i++ {
		chunk := strings.TrimSpace(chunks[i])
		if chunk == "" {
			continue
		}
		lines := strings.Split(chunk, "\n")

		if len(lines) == 1 && reHR.MatchString(chunk) {
			blocks = append(blocks, storage.Block{
				ID:     nextID(),
				Type:   "hr",
				Status: "done",
			})
			continue
		}

		if len(lines) == 1 {
			// The local PDF parser places notes after the complete paragraph,
			// even if the paragraph spans a page break.
			if note, ok := strings.CutPrefix(chunk, "> [!NOTE] "); ok && strings.TrimSpace(note) != "" {
				blocks = append(blocks, storage.Block{
					ID:     nextID(),
					Type:   "footnote",
					Orig:   strings.TrimSpace(note),
					Status: "pending",
				})
				continue
			}
			if hm := reHeading.FindStringSubmatch(lines[0]); hm != nil {
				blocks = append(blocks, storage.Block{
					ID:     nextID(),
					Type:   "heading",
					Level:  len(hm[1]),
					Orig:   strings.TrimSpace(hm[2]),
					Status: "pending",
				})
				continue
			}

			var imgSrc string
			if mm := reMDImg.FindStringSubmatch(chunk); mm != nil {
				imgSrc = mm[2]
			} else if hm := reHTMLImg.FindStringSubmatch(chunk); hm != nil {
				imgSrc = hm[1]
			}
			if imgSrc != "" {
				base := filepath.Base(strings.ReplaceAll(imgSrc, "\\", "/"))
				caption := ""
				if i+1 < len(chunks) {
					nxt := strings.TrimSpace(chunks[i+1])
					if !strings.Contains(nxt, "\n") && len([]rune(nxt)) < 200 &&
						((strings.HasPrefix(nxt, "*") && strings.HasSuffix(nxt, "*") && !strings.HasPrefix(nxt, "**")) ||
							strings.HasPrefix(nxt, "Figure ") || strings.HasPrefix(nxt, "Fig.")) {
						caption = strings.Trim(nxt, "* ")
						i++
					}
				}
				blocks = append(blocks, storage.Block{
					ID:          nextID(),
					Type:        "image",
					ImgFile:     base,
					CaptionOrig: caption,
					Status:      "done",
				})
				continue
			}
		}

		allQuote := true
		for _, ln := range lines {
			if !strings.HasPrefix(strings.TrimSpace(ln), ">") {
				allQuote = false
				break
			}
		}
		if allQuote {
			qLines := make([]string, 0, len(lines))
			for _, ln := range lines {
				t := strings.TrimSpace(ln)
				t = strings.TrimPrefix(t, ">")
				qLines = append(qLines, strings.TrimSpace(t))
			}
			blocks = append(blocks, storage.Block{
				ID:     nextID(),
				Type:   "blockquote",
				Orig:   strings.Join(qLines, "\n"),
				Status: "pending",
			})
			continue
		}

		blocks = append(blocks, storage.Block{
			ID:     nextID(),
			Type:   "paragraph",
			Orig:   chunk,
			Status: "pending",
		})
	}
	return blocks
}
