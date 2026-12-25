package parser_test

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bookpress/internal/parser"
	"bookpress/internal/storage"
)

func buildSampleEPUB(t *testing.T) string {
	t.Helper()
	epubPath := filepath.Join(t.TempDir(), "sample.epub")
	f, err := os.Create(epubPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	zw := zip.NewWriter(f)
	addFile := func(name, content string) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}

	addFile("META-INF/container.xml", `<?xml version="1.0" encoding="UTF-8"?>
<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
  <rootfiles>
    <rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/>
  </rootfiles>
</container>`)

	addFile("OEBPS/content.opf", `<?xml version="1.0" encoding="UTF-8"?>
<package xmlns="http://www.idpf.org/2007/opf" version="3.0">
  <metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
    <dc:title>Sample Film Essays</dc:title>
    <dc:creator>Test Author</dc:creator>
    <dc:language>en</dc:language>
  </metadata>
  <manifest>
    <item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/>
    <item id="cover" href="cover.xhtml" media-type="application/xhtml+xml"/>
    <item id="ch1_div" href="ch1_div.xhtml" media-type="application/xhtml+xml"/>
    <item id="ch1_body" href="ch1_body.xhtml" media-type="application/xhtml+xml"/>
    <item id="ch2" href="ch2.xhtml" media-type="application/xhtml+xml"/>
    <item id="colophon" href="colophon.xhtml" media-type="application/xhtml+xml"/>
  </manifest>
  <spine>
    <itemref idref="cover"/>
    <itemref idref="ch1_div"/>
    <itemref idref="ch1_body"/>
    <itemref idref="ch2"/>
    <itemref idref="colophon"/>
  </spine>
</package>`)

	addFile("OEBPS/nav.xhtml", `<?xml version="1.0" encoding="UTF-8"?>
<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops">
<body>
  <nav epub:type="toc">
    <ol>
      <li><a href="cover.xhtml">Cover</a></li>
      <li><a href="ch1_div.xhtml">Chapter 1: On Framing</a></li>
      <li><a href="ch2.xhtml">Chapter 2: On Movement</a></li>
      <li><a href="colophon.xhtml">Colophon</a></li>
    </ol>
  </nav>
</body>
</html>`)

	addFile("OEBPS/cover.xhtml", `<html xmlns="http://www.w3.org/1999/xhtml"><body><p></p></body></html>`)
	addFile("OEBPS/ch1_div.xhtml", `<html xmlns="http://www.w3.org/1999/xhtml"><body><h1><b>Chapter 1: On Framing</b></h1></body></html>`)
	addFile("OEBPS/ch1_body.xhtml", `<html xmlns="http://www.w3.org/1999/xhtml"><body><p>Cinema begins with the edge of the frame and what lies beyond it.</p><p>Every cut implies a choice of duration.</p></body></html>`)
	addFile("OEBPS/ch2.xhtml", `<html xmlns="http://www.w3.org/1999/xhtml"><body><h1>Chapter 2: On Movement</h1><p>A camera movement transforms space into lived time.</p></body></html>`)
	addFile("OEBPS/colophon.xhtml", `<html xmlns="http://www.w3.org/1999/xhtml"><body><p>Copyright 2026 Test Press</p></body></html>`)

	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return epubPath
}

func TestEPUBTOCGroupingFiltersFrontAndBackMatter(t *testing.T) {
	epubPath := buildSampleEPUB(t)
	meta, chaps, err := parser.ParseEPUBFile(epubPath, t.TempDir())
	if err != nil {
		t.Fatalf("ParseEPUBFile failed: %v", err)
	}
	if meta.Title != "Sample Film Essays" || meta.Author != "Test Author" || meta.Language != "en" {
		t.Fatalf("unexpected metadata: %+v", meta)
	}
	if len(chaps) != 2 {
		t.Fatalf("expected 2 chapters (cover & colophon filtered, ch1 divider merged), got %d", len(chaps))
	}
	for _, ch := range chaps {
		sum := storage.SummarizeChapter(&ch)
		if sum.TotalBlocks == 0 {
			t.Errorf("empty chapter detected: CH.%02d %q", ch.Number, ch.TitleOrig)
		}
		if strings.Contains(ch.TitleOrig, "**") {
			t.Errorf("raw markdown asterisks left in title: %q", ch.TitleOrig)
		}
	}
	if chaps[0].TitleOrig != "Chapter 1: On Framing" {
		t.Errorf("unexpected ch1 title: %q", chaps[0].TitleOrig)
	}
	if chaps[1].TitleOrig != "Chapter 2: On Movement" {
		t.Errorf("unexpected ch2 title: %q", chaps[1].TitleOrig)
	}
}
