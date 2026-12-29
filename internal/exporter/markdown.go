package exporter

import (
	"fmt"
	"path/filepath"
	"strings"

	"bookpress/internal/storage"
	"bookpress/internal/translator"
)

func BuildMarkdownZip(store *storage.Store, bookID string, bilingual bool) ([]byte, string, error) {
	return buildBytes(store, bookID, bilingual, true)
}

func (p *publication) markdownFiles(ar *archive) error {
	book, bilingual := p.book, p.bilingual
	imgsDir := filepath.Join(p.dir, "imgs")
	if len(book.Glossary) > 0 {
		ar.add("glossary.txt", []byte(translator.FormatGlossaryText(book.Glossary)))
	}

	usedImgs := map[string]bool{}
	var complete []string
	suffix := ".zh.md"
	if p.original {
		suffix = ".md"
	}

	for i := range p.chapters {
		if ar.err != nil {
			return ar.err
		}
		ch := &p.chapters[i]
		chapTitle := strings.TrimSpace(ch.TitleZh)
		if chapTitle == "" {
			chapTitle = ch.TitleOrig
		}

		var md strings.Builder
		md.WriteString("# " + chapTitle + "\n\n")
		if bilingual && ch.TitleOrig != "" && ch.TitleOrig != chapTitle {
			md.WriteString("*" + ch.TitleOrig + "*\n\n")
		}

		for _, blk := range ch.Blocks {
			textMain := strings.TrimSpace(blk.Zh)
			if textMain == "" {
				textMain = strings.TrimSpace(blk.Orig)
			}
			switch blk.Type {
			case "heading":
				lvl := blk.Level
				if lvl < 2 {
					lvl = 2
				}
				md.WriteString(strings.Repeat("#", lvl) + " " + textMain + "\n\n")
			case "paragraph":
				if bilingual && strings.TrimSpace(blk.Zh) != "" && strings.TrimSpace(blk.Orig) != "" {
					md.WriteString(blk.Orig + "\n\n" + blk.Zh + "\n\n")
				} else {
					md.WriteString(textMain + "\n\n")
				}
			case "blockquote", "footnote":
				if blk.Type == "footnote" {
					md.WriteString("> [!NOTE]\n")
				}
				for _, ln := range strings.Split(textMain, "\n") {
					md.WriteString("> " + ln + "\n")
				}
				md.WriteString("\n")
				if bilingual && strings.TrimSpace(blk.Zh) != "" && strings.TrimSpace(blk.Orig) != "" {
					for _, ln := range strings.Split(blk.Orig, "\n") {
						md.WriteString("> *" + ln + "*\n")
					}
					md.WriteString("\n")
				}
			case "hr":
				md.WriteString("---\n\n")
			case "image":
				if blk.ImgFile != "" {
					md.WriteString(fmt.Sprintf("![](imgs/%s)\n\n", blk.ImgFile))
					capText := strings.TrimSpace(blk.CaptionZh)
					if capText == "" {
						capText = strings.TrimSpace(blk.CaptionOrig)
					}
					if capText != "" {
						md.WriteString("*" + capText + "*\n\n")
					}
					usedImgs[blk.ImgFile] = true
				}
			}
		}

		content := strings.TrimSpace(md.String()) + "\n"
		fname := fmt.Sprintf("%02d_%s%s", ch.Number, sanitizeFileName(chapTitle), suffix)
		ar.add(fname, []byte(content))
		complete = append(complete, strings.TrimSpace(content))
	}

	if len(complete) > 0 {
		ar.add("complete"+suffix, []byte(strings.Join(complete, "\n\n---\n\n")+"\n"))
	}

	for imgName := range usedImgs {
		if _, err := ar.image(imgsDir, imgName, "imgs/"); err != nil {
			return err
		}
	}
	return ar.err
}
