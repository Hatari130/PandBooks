package exporter

import (
	"archive/zip"
	"errors"
	"fmt"
	"html"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"bookpress/internal/brand"
	"bookpress/internal/storage"
)

// Let the device decide ink and paper colours. Use type and rules for
// hierarchy so footnotes and parallel text work in light and night modes.
const epubCSS = `@charset "utf-8";
body {
  font-family: "Source Han Serif SC", "Noto Serif CJK SC", "Songti SC", "STSong", Georgia, serif;
  line-height: 1.88;
  margin: 0;
  padding: 0 0.6em;
}
a { color: inherit; text-decoration: underline; }
hr { border: 0; border-top: 1px solid currentColor; margin: 1.5em 0; }
h1, h2, h3, h4 {
  font-family: "PingFang SC", "Microsoft YaHei UI", "Noto Sans CJK SC", sans-serif;
  font-weight: 600;
  line-height: 1.4;
  page-break-after: avoid;
}
h1 { font-size: 1.48em; margin: 1.2em 0 0.35em; border-bottom: 1px solid currentColor; padding-bottom: 0.35em; }
.subtitle-orig { font-style: italic; font-size: 0.92em; margin: 0 0 1.4em; }
h2 { font-size: 1.2em; margin: 1.45em 0 0.55em; }
h3 { font-size: 1.06em; margin: 1.15em 0 0.45em; }
p { margin: 0 0 0.95em; text-align: justify; }
sup { font-size: 0.72em; line-height: 0; vertical-align: super; font-weight: 600; margin-left: 1px; }
blockquote {
  margin: 1em 0 1em 1em;
  padding: 0.35em 0 0.35em 0.9em;
  border-left: 2px solid currentColor;
  font-size: 0.95em;
}
aside.footnote {
  border-top: 1px solid currentColor;
  margin: 0.6em 0 1em;
  padding-top: 0.45em;
  font-size: 0.86em;
  line-height: 1.62;
}
.orig-para {
  margin: -0.45em 0 1.15em;
  padding: 0.45em 0.75em;
  border-left: 1px solid currentColor;
  font-family: Georgia, "Times New Roman", serif;
  font-size: 0.86em;
  line-height: 1.62;
}
figure { margin: 1.3em 0; text-align: center; page-break-inside: avoid; }
figure img { max-width: 100%; height: auto; }
figcaption { font-size: 0.84em; margin-top: 0.45em; text-align: center; }
.cover-page { text-align: center; padding: 2.6em 1em; }
.cover-kicker { font-size: 0.78em; letter-spacing: 0.18em; text-transform: uppercase; }
.cover-title { font-size: 1.9em; margin: 0.6em 0 0.25em; border: none; }
.cover-orig { font-style: italic; font-size: 1.1em; margin-bottom: 1.1em; }
.cover-author { font-size: 0.98em; margin-bottom: 1.8em; }
.cover-page p { text-align: center; text-indent: 0; }
.cover-img { max-width: 100%; max-height: 62vh; width: auto; }
`

var (
	reBoldInline   = regexp.MustCompile(`\*\*([^*\n]+)\*\*`)
	reItalicInline = regexp.MustCompile(`\*([^*\n]+)\*`)
	reSupInline    = regexp.MustCompile(`(?i)&lt;sup&gt;([^&]{1,20})&lt;/sup&gt;`)
	reMdFnInline   = regexp.MustCompile(`\[\^([^\]\s]{1,16})\]`)
)

func renderRichInline(raw string) string {
	s := html.EscapeString(raw)
	s = reSupInline.ReplaceAllString(s, "<sup>$1</sup>")
	s = reMdFnInline.ReplaceAllString(s, "<sup>$1</sup>")
	s = reBoldInline.ReplaceAllString(s, "<strong>$1</strong>")
	s = reItalicInline.ReplaceAllString(s, "<em>$1</em>")
	s = strings.ReplaceAll(s, "\n", "<br/>")
	return s
}

func BuildEPUBBytes(store *storage.Store, bookID string, bilingual bool) ([]byte, string, error) {
	return buildBytes(store, bookID, bilingual, false)
}

func (p *publication) epubFiles(ar *archive) error {
	book, titleMain, bookDir, bilingual := p.book, p.title, p.dir, p.bilingual
	imgsDir := filepath.Join(bookDir, "imgs")
	// 1. Uncompressed mimetype MUST be first entry in EPUB
	mh := &zip.FileHeader{
		Name:   "mimetype",
		Method: zip.Store,
	}
	mw, err := ar.writer.CreateHeader(mh)
	if err != nil {
		return err
	}
	if _, err = mw.Write([]byte("application/epub+zip")); err != nil {
		return err
	}
	ar.add("META-INF/container.xml", []byte(`<?xml version="1.0" encoding="UTF-8"?>
<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
  <rootfiles>
    <rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/>
  </rootfiles>
</container>`))

	lang, kicker, subtitle, style := "zh-CN", "数字精排译本", book.TitleOrig, epubCSS
	if p.original {
		kicker, subtitle = "原文重排版", ""
		switch book.SourceLang {
		case "zh", "zh-CN":
			style += "\nbody { font-family: 'Songti SC', 'Source Han Serif SC', 'SimSun', serif; }\nbody > p { text-indent: 2em; margin: 0 0 .45em; line-break: strict; orphans: 2; widows: 2; }"
		case "en", "ja", "de", "fr", "es", "ko", "it":
			lang = book.SourceLang
		default:
			lang = "und"
		}
	}
	ar.add("OEBPS/style.css", []byte(style))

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
	if err != nil && (!errors.Is(err, os.ErrNotExist) || book.HasCover) {
		return fmt.Errorf("无法读取封面: %w", err)
	}
	if err == nil && len(coverRaw) == 0 && book.HasCover {
		return errors.New("书籍封面文件为空")
	}
	if len(coverRaw) > 0 && !(p.original && book.ExtractMode == "scan_local") {
		ct := http.DetectContentType(coverRaw)
		ext := ".jpg"
		if strings.Contains(ct, "png") {
			ext = ".png"
		} else if strings.Contains(ct, "webp") {
			ext = ".webp"
		}
		cname := "imgs/cover_main" + ext
		ar.add("OEBPS/"+cname, coverRaw)
		manifestItems = append(manifestItems, fmt.Sprintf(`<item id="cover-img" href="%s" media-type="%s" properties="cover-image"/>`, cname, ct))
		coverImgTag = fmt.Sprintf(`<div><img class="cover-img" src="%s" alt="Cover"/></div>`, cname)
	}

	coverXHTML := fmt.Sprintf(`<?xml version="1.0" encoding="utf-8"?>
<!DOCTYPE html>
<html xmlns="http://www.w3.org/1999/xhtml" xml:lang="%s">
<head><title>%s</title><link rel="stylesheet" type="text/css" href="style.css"/></head>
<body class="cover-page">
  <div class="cover-kicker">%s · %s</div>
  <h1 class="cover-title">%s</h1>
  <p class="cover-orig">%s</p>
  <p class="cover-author">%s</p>
  %s
</body>
</html>`,
		lang,
		html.EscapeString(titleMain),
		brand.Name,
		kicker,
		html.EscapeString(titleMain),
		html.EscapeString(subtitle),
		html.EscapeString(book.Author),
		coverImgTag,
	)
	ar.add("OEBPS/cover.xhtml", []byte(coverXHTML))

	usedImages := map[string]bool{}

	for idx := range p.chapters {
		if ar.err != nil {
			return ar.err
		}
		ch := &p.chapters[idx]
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
			case "paragraph", "footnote":
				if blk.Type == "footnote" {
					body.WriteString("<aside class=\"footnote\">\n")
				}
				body.WriteString(fmt.Sprintf("<p>%s</p>\n", renderRichInline(textMain)))
				if bilingual && strings.TrimSpace(blk.Zh) != "" && strings.TrimSpace(blk.Orig) != "" {
					body.WriteString(fmt.Sprintf(`<p class="orig-para">%s</p>`+"\n", renderRichInline(blk.Orig)))
				}
				if blk.Type == "footnote" {
					body.WriteString("</aside>\n")
				}
			case "blockquote":
				body.WriteString(fmt.Sprintf("<blockquote><p>%s</p></blockquote>\n", renderRichInline(textMain)))
				if bilingual && strings.TrimSpace(blk.Zh) != "" && strings.TrimSpace(blk.Orig) != "" {
					body.WriteString(fmt.Sprintf(`<p class="orig-para">%s</p>`+"\n", renderRichInline(blk.Orig)))
				}
			case "hr":
				body.WriteString("<hr/>\n")
			case "image":
				if blk.ImgFile == "" {
					continue
				}
				if !usedImages[blk.ImgFile] {
					mt, err := ar.image(imgsDir, blk.ImgFile, "OEBPS/imgs/")
					if err != nil {
						return fmt.Errorf("第 %d 章: %w", ch.Number, err)
					}
					usedImages[blk.ImgFile] = true
					manifestItems = append(manifestItems, fmt.Sprintf(`<item id="img-%d" href="imgs/%s" media-type="%s"/>`, len(usedImages), html.EscapeString(blk.ImgFile), html.EscapeString(mt)))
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
		fname := fmt.Sprintf("ch_%03d.xhtml", idx+1)
		chXHTML := fmt.Sprintf(`<?xml version="1.0" encoding="utf-8"?>
<!DOCTYPE html>
<html xmlns="http://www.w3.org/1999/xhtml" xml:lang="%s">
<head><title>%s</title><link rel="stylesheet" type="text/css" href="style.css"/></head>
<body>
%s
</body>
</html>`, lang, html.EscapeString(chapTitle), body.String())

		ar.add("OEBPS/"+fname, []byte(chXHTML))
		manifestItems = append(manifestItems, fmt.Sprintf(`<item id="ch%03d" href="%s" media-type="application/xhtml+xml"/>`, idx+1, fname))
		spineItems = append(spineItems, fmt.Sprintf(`<itemref idref="ch%03d"/>`, idx+1))
		navLis = append(navLis, fmt.Sprintf(`<li><a href="%s">%s</a></li>`, fname, html.EscapeString(chapTitle)))
		ncxPoints = append(ncxPoints, fmt.Sprintf(`<navPoint id="np-%d" playOrder="%d"><navLabel><text>%s</text></navLabel><content src="%s"/></navPoint>`, idx+1, idx+2, html.EscapeString(chapTitle), fname))
	}

	navXHTML := fmt.Sprintf(`<?xml version="1.0" encoding="utf-8"?>
<!DOCTYPE html>
<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops" xml:lang="%s">
<head><title>目录</title><link rel="stylesheet" type="text/css" href="style.css"/></head>
<body><nav epub:type="toc" id="toc"><h1>目录</h1><ol>%s</ol></nav></body>
</html>`, lang, strings.Join(navLis, "\n"))
	ar.add("OEBPS/nav.xhtml", []byte(navXHTML))

	uid := fmt.Sprintf("urn:bookpress:%s:%v", book.ID, bilingual)
	if p.original {
		uid = "urn:bookpress:" + book.ID + ":original"
	}
	tocNCX := fmt.Sprintf(`<?xml version="1.0" encoding="utf-8"?>
<ncx xmlns="http://www.daisy.org/z3986/2005/ncx/" version="2005-1">
<head><meta name="dtb:uid" content="%s"/></head>
<docTitle><text>%s</text></docTitle>
<navMap>%s</navMap>
</ncx>`, html.EscapeString(uid), html.EscapeString(titleMain), strings.Join(ncxPoints, "\n"))
	ar.add("OEBPS/toc.ncx", []byte(tocNCX))

	opf := fmt.Sprintf(`<?xml version="1.0" encoding="utf-8"?>
<package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="pub-id">
<metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
  <dc:identifier id="pub-id">%s</dc:identifier>
  <dc:title>%s</dc:title>
  <dc:creator>%s</dc:creator>
  <dc:language>%s</dc:language>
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
		lang,
		time.Now().UTC().Format("2006-01-02T15:04:05Z"),
		strings.Join(manifestItems, "\n  "),
		strings.Join(spineItems, "\n  "),
	)
	ar.add("OEBPS/content.opf", []byte(opf))

	return ar.err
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
