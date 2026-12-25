package exporter

import (
	"archive/zip"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"bookpress/internal/storage"
	"bookpress/internal/translator"
)

func BuildMarkdownZip(store *storage.Store, bookID string, bilingual bool) ([]byte, string, error) {
	book, err := store.GetBook(bookID)
	if err != nil {
		return nil, "", err
	}
	titleMain := strings.TrimSpace(book.TitleZh)
	if titleMain == "" {
		titleMain = book.TitleOrig
	}
	suffix := "_zh_md"
	if bilingual {
		suffix = "_bilingual_md"
	}

	bookDir := store.BookDir(bookID)
	imgsDir := filepath.Join(bookDir, "imgs")

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	addFile := func(name string, data []byte) {
		if w, err := zw.Create(name); err == nil {
			_, _ = w.Write(data)
		}
	}

	if len(book.Glossary) > 0 {
		addFile("glossary.txt", []byte(translator.FormatGlossaryText(book.Glossary)))
	}

	usedImgs := map[string]bool{}
	var complete []string

	for _, csum := range book.Chapters {
		ch, err := store.GetChapter(bookID, csum.Number)
		if err != nil {
			continue
		}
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
			case "blockquote":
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
		fname := fmt.Sprintf("%02d_%s.zh.md", ch.Number, sanitizeFileName(chapTitle))
		addFile(fname, []byte(content))
		complete = append(complete, strings.TrimSpace(content))
	}

	if len(complete) > 0 {
		addFile("complete.zh.md", []byte(strings.Join(complete, "\n\n---\n\n")+"\n"))
	}

	for imgName := range usedImgs {
		if raw, err := os.ReadFile(filepath.Join(imgsDir, imgName)); err == nil && len(raw) > 0 {
			addFile("imgs/"+imgName, raw)
		}
	}

	if err := zw.Close(); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), sanitizeFileName(titleMain) + suffix + ".zip", nil
}
