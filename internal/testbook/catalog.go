// Package testbook supplies synthetic files for tests of the browser and shelf.
package testbook

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
)

// CatalogSample returns an in-memory EPUB or PDF for the reader's real parsers.
func CatalogSample(format string) []byte {
	var b bytes.Buffer
	if format == "epub" {
		z := zip.NewWriter(&b)
		add := func(name, body string) {
			out, _ := z.Create(name)
			io.WriteString(out, body)
		}
		add("mimetype", "application/epub+zip")
		add("META-INF/container.xml", `<container><rootfiles><rootfile full-path="main.opf"/></rootfiles></container>`)
		add("main.opf", `<package xmlns:dc="http://purl.org/dc/elements/1.1/"><metadata><dc:title>Pride and Prejudice</dc:title><dc:creator>Jane Austen</dc:creator><dc:language>en</dc:language></metadata><manifest><item id="one" href="one.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="one"/></spine></package>`)
		add("one.xhtml", `<html><body><h1>One</h1><p>A short fictional sample for the local bookshelf. It travels from the mock catalog into the reader without a website.</p></body></html>`)
		z.Close()
		return b.Bytes()
	}
	b.WriteString("%PDF-1.4\n")
	stream := "BT /F1 13 Tf 55 756 Td 24 TL\n"
	for i := 1; i <= 11; i++ {
		stream += fmt.Sprintf("(Paragraph %d of the local edition. This book is an isolated test sample.) Tj T*\n", i)
	}
	stream += "ET\n"
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Count 1 /Kids [3 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 600 800] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(stream), stream),
	}
	table := "xref\n0 6\n0000000000 65535 f \n"
	for i, obj := range objs {
		table += fmt.Sprintf("%010d 00000 n \n", b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, obj)
	}
	fmt.Fprintf(&b, "%strailer\n<< /Size 6 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", table, b.Len())
	return b.Bytes()
}
