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
	reHTMLComment = regexp.MustCompile(`(?s)<!--.*?-->`)
	reMultiBlank  = regexp.MustCompile(`\n\s*\n+`)
	reHeading     = regexp.MustCompile(`^(#{1,6})\s+(.+)$`)
	reHR          = regexp.MustCompile(`^[-*_]{3,}$`)
	reMDImg       = regexp.MustCompile(`^!\[([^\]]*)\]\(([^)]+)\)$`)
	reHTMLImg     = regexp.MustCompile(`(?i)^(?:<div[^>]*>\s*)?<img\s+[^>]*src=["']([^"']+)["'][^>]*>(?:\s*</div>)?$`)
	reLatexSup    = regexp.MustCompile(`\$\s*\^\{([^}]{1,30})\}\s*\$`)
	reHeaderLeft  = regexp.MustCompile(`(?i)^(?:#{0,4}\s*)?(?:\d{1,4}|[ivxlcdm]{1,7})\s*[:·•.–\-|]\s*(.+)$`)
	reHeaderRight = regexp.MustCompile(`(?i)^(?:#{0,4}\s*)?(.+?)\s*[:·•.–\-|]\s*(?:\d{1,4}|[ivxlcdm]{1,7})$`)
	reBarePageNum = regexp.MustCompile(`(?i)^[-–—\s]*(?:\d{1,4}|[ivxlcdm]{1,7})[-–—\s]*$`)
)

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
	if kana > 15 {
		return "ja"
	}
	if latin >= cjk {
		return "en"
	}
	return "auto"
}

func StripRunningHeaderFooter(pageText, bookTitle, chapTitle string, isFirstPage bool) string {
	rawLines := strings.Split(strings.ReplaceAll(pageText, "\r\n", "\n"), "\n")
	for len(rawLines) > 0 && strings.TrimSpace(rawLines[0]) == "" {
		rawLines = rawLines[1:]
	}
	for len(rawLines) > 0 && strings.TrimSpace(rawLines[len(rawLines)-1]) == "" {
		rawLines = rawLines[:len(rawLines)-1]
	}

	if len(rawLines) > 0 && !isFirstPage {
		first := strings.TrimSpace(rawLines[0])
		flat := strings.TrimSpace(strings.TrimLeft(first, "#"))
		if len([]rune(flat)) < 75 {
			isHead := reHeaderLeft.MatchString(first) || reHeaderRight.MatchString(first) || reBarePageNum.MatchString(flat)
			if !isHead && bookTitle != "" && len(bookTitle) > 3 && strings.Contains(strings.ToLower(flat), strings.ToLower(bookTitle)) {
				isHead = true
			}
			if !isHead && chapTitle != "" && len(chapTitle) > 3 && strings.Contains(strings.ToLower(flat), strings.ToLower(chapTitle)) {
				isHead = true
			}
			if isHead && !strings.HasSuffix(flat, ".") && !strings.HasSuffix(flat, "?") && !strings.HasSuffix(flat, "!") {
				rawLines = rawLines[1:]
			}
		}
	}

	for len(rawLines) > 0 && reBarePageNum.MatchString(strings.TrimSpace(rawLines[len(rawLines)-1])) {
		rawLines = rawLines[:len(rawLines)-1]
	}
	for len(rawLines) > 0 && strings.TrimSpace(rawLines[0]) == "" {
		rawLines = rawLines[1:]
	}
	return strings.TrimSpace(strings.Join(rawLines, "\n"))
}

func MarkdownToBlocks(md string, chapNum int) []storage.Block {
	cleaned := reHTMLComment.ReplaceAllString(md, "")
	cleaned = strings.ReplaceAll(cleaned, "\r\n", "\n")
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
