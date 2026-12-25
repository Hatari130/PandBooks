package exporter

import (
	"archive/zip"
	"bytes"
	"fmt"
	"html"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"bookpress/internal/storage"
)

const epubCSS = `@charset "utf-8";
body {
  font-family: "Source Han Serif SC", "Noto Serif CJK SC", "Songti SC", "STSong", Georgia, serif;
  line-height: 1.88;
  margin: 0;
  padding: 0 0.6em;
  color: #1c1917;
}
h1, h2, h3, h4 {
  font-family: "PingFang SC", "Microsoft YaHei UI", "Noto Sans CJK SC", sans-serif;
  font-weight: 600;
  line-height: 1.4;
  page-break-after: avoid;
}
h1 { font-size: 1.48em; margin: 1.2em 0 0.35em; border-bottom: 1px solid #d6cec2; padding-bottom: 0.35em; }
.subtitle-orig { font-style: italic; color: #6c6256; font-size: 0.92em; margin: 0 0 1.4em; }
h2 { font-size: 1.2em; margin: 1.45em 0 0.55em; }
h3 { font-size: 1.06em; margin: 1.15em 0 0.45em; color: #3a342e; }
p { margin: 0 0 0.95em; text-align: justify; }
blockquote {
  margin: 1em 0 1em 1em;
  padding: 0.35em 0 0.35em 0.9em;
  border-left: 2.5px solid #9e3327;
  color: #3d3731;
  font-size: 0.95em;
}
.orig-para {
  margin: -0.45em 0 1.15em;
  padding: 0.45em 0.75em;
  background: #f6f1e7;
  border-left: 2px solid #c9beb0;
  color: #5b5349;
  font-family: Georgia, "Times New Roman", serif;
  font-size: 0.86em;
  line-height: 1.62;
}
figure { margin: 1.3em 0; text-align: center; page-break-inside: avoid; }
figure img { max-width: 100%; height: auto; }
figcaption { font-size: 0.84em; color: #5c544b; margin-top: 0.45em; text-align: center; }
.cover-page { text-align: center; padding: 2.6em 1em; }
.cover-kicker { font-size: 0.78em; letter-spacing: 0.18em; color: #9e3327; text-transform: uppercase; }
.cover-title { font-size: 1.9em; margin: 0.6em 0 0.25em; border: none; }
.cover-orig { font-style: italic; font-size: 1.1em; color: #5c544b; margin-bottom: 1.1em; }
.cover-author { font-size: 0.98em; color: #3d3731; margin-bottom: 1.8em; }
.cover-img { max-height: 62vh; width: auto; border: 1px solid #d6cec2; }
`

var (
	reBoldInline   = regexp.MustCompile(`\*\*([^*\n]+)\*\*`)
	reItalicInline = regexp.MustCompile(`\*([^*\n]+)\*`)
	reSupInline    = regexp.MustCompile(`(?i)&lt;sup&gt;([^&]{1,20})&lt;/sup&gt;`)
)

func renderRichInline(raw string) string {
	s := html.EscapeString(raw)
	s = reSupInline.ReplaceAllString(s, "<sup>$1</sup>")
	s = reBoldInline.ReplaceAllString(s, "<strong>$1</strong>")
	s = reItalicInline.ReplaceAllString(s, "<em>$1</em>")
	s = strings.ReplaceAll(s, "\n", "<br/>")
	return s
}

func BuildEPUBBytes(store *storage.Store, bookID string, bilingual bool) ([]byte, string, error) {
	book, err := store.GetBook(bookID)
	if err != nil {
		return nil, "", err
	}

	titleMain := strings.TrimSpace(book.TitleZh)
	if titleMain == "" {
		titleMain = book.TitleOrig
	}
	if bilingual {
		titleMain += "（双语对照版）"
	}

	bookDir := store.BookDir(bookID)
	imgsDir := filepath.Join(bookDir, "imgs")

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	// 1. Uncompressed mimetype MUST be first entry in EPUB
	mh := &zip.FileHeader{
		Name:   "mimetype",
		Method: zip.Store,
	}
	mw, err := zw.CreateHeader(mh)
	if err != nil {
		return nil, "", err
	}
	_, _ = mw.Write([]byte("application/epub+zip"))

	writeDeflated := func(name string, data []byte) error {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	}

	_ = writeDeflated("META-INF/container.xml", []byte(`<?xml version="1.0" encoding="UTF-8"?>
<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
  <rootfiles>
    <rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/>
  </rootfiles>
</container>`))

	_ = writeDeflated("OEBPS/style.css", []byte(epubCSS))

	manifestItems := []string{
		`<item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/>`,
		`<item id="ncx" href="toc.ncx" media-type="application/x-dtbncx+xml"/>`,
		`<item id="css" href="style.css" media-type="text/css"/>`,
		`<item id="cover" href="cover.xhtml" media-type="application/xhtml+xml"/>`,
	}
	spineItems := []string{`<itemref idref="cover"/>`}
	navLis := []string{`<li><a href="cover.xhtml">扉页</a></li>`}
	ncxPoints := []string{
		`<navPoint id="np-0" playOrder="1"><navLabel><text>扉页</text></navLabel><content src="cover.xhtml"/></navPoint>`,
	}

	coverImgTag := ""
	coverRaw, err := os.ReadFile(filepath.Join(bookDir, "cover.img"))
	if err == nil && len(coverRaw) > 0 {
		ct := http.DetectContentType(coverRaw)
		ext := ".jpg"
		if strings.Contains(ct, "png") {
			ext = ".png"
		} else if strings.Contains(ct, "webp") {
			ext = ".webp"
		}
		cname := "imgs/cover_main" + ext
		_ = writeDeflated("OEBPS/"+cname, coverRaw)
		manifestItems = append(manifestItems, fmt.Sprintf(`<item id="cover-img" href="%s" media-type="%s" properties="cover-image"/>`, cname, ct))
		coverImgTag = fmt.Sprintf(`<div><img class="cover-img" src="%s" alt="Cover"/></div>`, cname)
	}

	coverXHTML := fmt.Sprintf(`<?xml version="1.0" encoding="utf-8"?>
<!DOCTYPE html>
<html xmlns="http://www.w3.org/1999/xhtml" xml:lang="zh-CN">
<head><title>%s</title><link rel="stylesheet" type="text/css" href="style.css"/></head>
<body class="cover-page">
  <div class="cover-kicker">PANDBOOKS · 数字精排译本</div>
  <h1 class="cover-title">%s</h1>
  <p class="cover-orig">%s</p>
  <p class="cover-author">%s</p>
  %s
</body>
</html>`,
		html.EscapeString(titleMain),
		html.EscapeString(titleMain),
		html.EscapeString(book.TitleOrig),
		html.EscapeString(book.Author),
		coverImgTag,
	)
	_ = writeDeflated("OEBPS/cover.xhtml", []byte(coverXHTML))

	usedImages := map[string]bool{}

	for idx, csum := range book.Chapters {
		ch, err := store.GetChapter(bookID, csum.Number)
		if err != nil {
			continue
		}
		chapTitle := strings.TrimSpace(ch.TitleZh)
		if chapTitle == "" {
			chapTitle = ch.TitleOrig
		}

		var body strings.Builder
		body.WriteString(fmt.Sprintf("<h1>%s</h1>\n", html.EscapeString(chapTitle)))
		if ch.TitleOrig != "" && ch.TitleOrig != chapTitle {
			body.WriteString(fmt.Sprintf(`<p class="subtitle-orig">%s</p>`+"\n", html.EscapeString(ch.TitleOrig)))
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
				} else if lvl > 4 {
					lvl = 4
				}
				body.WriteString(fmt.Sprintf("<h%d>%s</h%d>\n", lvl, renderRichInline(textMain), lvl))
			case "paragraph":
				body.WriteString(fmt.Sprintf("<p>%s</p>\n", renderRichInline(textMain)))
				if bilingual && strings.TrimSpace(blk.Zh) != "" && strings.TrimSpace(blk.Orig) != "" {
					body.WriteString(fmt.Sprintf(`<p class="orig-para">%s</p>`+"\n", renderRichInline(blk.Orig)))
				}
			case "blockquote":
				body.WriteString(fmt.Sprintf("<blockquote><p>%s</p></blockquote>\n", renderRichInline(textMain)))
				if bilingual && strings.TrimSpace(blk.Zh) != "" && strings.TrimSpace(blk.Orig) != "" {
					body.WriteString(fmt.Sprintf(`<p class="orig-para">%s</p>`+"\n", renderRichInline(blk.Orig)))
				}
			case "hr":
				body.WriteString("<hr/>\n")
			case "image":
				if blk.ImgFile != "" {
					imgDisk := filepath.Join(imgsDir, blk.ImgFile)
					if rawImg, err := os.ReadFile(imgDisk); err == nil && len(rawImg) > 0 {
						if !usedImages[blk.ImgFile] {
							usedImages[blk.ImgFile] = true
							_ = writeDeflated("OEBPS/imgs/"+blk.ImgFile, rawImg)
							mt := mime.TypeByExtension(strings.ToLower(filepath.Ext(blk.ImgFile)))
							if mt == "" {
								mt = http.DetectContentType(rawImg)
							}
							manifestItems = append(manifestItems, fmt.Sprintf(`<item id="img-%d" href="imgs/%s" media-type="%s"/>`, len(usedImages), html.EscapeString(blk.ImgFile), mt))
						}
						capText := strings.TrimSpace(blk.CaptionZh)
						if capText == "" {
							capText = strings.TrimSpace(blk.CaptionOrig)
						}
						capHTML := ""
						if capText != "" {
							capHTML = fmt.Sprintf("<figcaption>%s</figcaption>", renderRichInline(capText))
						}
						body.WriteString(fmt.Sprintf(`<figure><img src="imgs/%s" alt=""/>%s</figure>`+"\n", html.EscapeString(blk.ImgFile), capHTML))
					}
				}
			}
		}

		fname := fmt.Sprintf("ch_%03d.xhtml", idx+1)
		chXHTML := fmt.Sprintf(`<?xml version="1.0" encoding="utf-8"?>
<!DOCTYPE html>
<html xmlns="http://www.w3.org/1999/xhtml" xml:lang="zh-CN">
<head><title>%s</title><link rel="stylesheet" type="text/css" href="style.css"/></head>
<body>
%s
</body>
</html>`, html.EscapeString(chapTitle), body.String())

		_ = writeDeflated("OEBPS/"+fname, []byte(chXHTML))
		manifestItems = append(manifestItems, fmt.Sprintf(`<item id="ch%03d" href="%s" media-type="application/xhtml+xml"/>`, idx+1, fname))
		spineItems = append(spineItems, fmt.Sprintf(`<itemref idref="ch%03d"/>`, idx+1))
		navLis = append(navLis, fmt.Sprintf(`<li><a href="%s">%s</a></li>`, fname, html.EscapeString(chapTitle)))
		ncxPoints = append(ncxPoints, fmt.Sprintf(`<navPoint id="np-%d" playOrder="%d"><navLabel><text>%s</text></navLabel><content src="%s"/></navPoint>`, idx+1, idx+2, html.EscapeString(chapTitle), fname))
	}

	navXHTML := fmt.Sprintf(`<?xml version="1.0" encoding="utf-8"?>
<!DOCTYPE html>
<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops" xml:lang="zh-CN">
<head><title>目录</title><link rel="stylesheet" type="text/css" href="style.css"/></head>
<body><nav epub:type="toc" id="toc"><h1>目录</h1><ol>%s</ol></nav></body>
</html>`, strings.Join(navLis, "\n"))
	_ = writeDeflated("OEBPS/nav.xhtml", []byte(navXHTML))

	uid := fmt.Sprintf("urn:bookpress:%s:%v", book.ID, bilingual)
	tocNCX := fmt.Sprintf(`<?xml version="1.0" encoding="utf-8"?>
<ncx xmlns="http://www.daisy.org/z3986/2005/ncx/" version="2005-1">
<head><meta name="dtb:uid" content="%s"/></head>
<docTitle><text>%s</text></docTitle>
<navMap>%s</navMap>
</ncx>`, html.EscapeString(uid), html.EscapeString(titleMain), strings.Join(ncxPoints, "\n"))
	_ = writeDeflated("OEBPS/toc.ncx", []byte(tocNCX))

	opf := fmt.Sprintf(`<?xml version="1.0" encoding="utf-8"?>
<package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="pub-id">
<metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
  <dc:identifier id="pub-id">%s</dc:identifier>
  <dc:title>%s</dc:title>
  <dc:creator>%s</dc:creator>
  <dc:language>zh-CN</dc:language>
  <meta property="dcterms:modified">%s</meta>
</metadata>
<manifest>
  %s
</manifest>
<spine toc="ncx">
  %s
</spine>
</package>`,
		html.EscapeString(uid),
		html.EscapeString(titleMain),
		html.EscapeString(book.Author),
		time.Now().UTC().Format("2006-01-02T15:04:05Z"),
		strings.Join(manifestItems, "\n  "),
		strings.Join(spineItems, "\n  "),
	)
	_ = writeDeflated("OEBPS/content.opf", []byte(opf))

	if err := zw.Close(); err != nil {
		return nil, "", err
	}

	safeName := sanitizeFileName(titleMain) + ".epub"
	return buf.Bytes(), safeName, nil
}

func sanitizeFileName(name string) string {
	invalid := `<>:"/\|?*`
	var b strings.Builder
	for _, r := range strings.TrimSpace(name) {
		if strings.ContainsRune(invalid, r) || r < 32 {
			b.WriteRune('_')
		} else {
			b.WriteRune(r)
		}
	}
	res := strings.TrimSpace(b.String())
	if res == "" {
		return "translated_book"
	}
	return res
}
