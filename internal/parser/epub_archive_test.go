package parser_test

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bookpress/internal/parser"
)

func illustratedEPUB(t *testing.T, omit string) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range map[string]string{
		"content.opf": `<package><manifest>
			<item id="one" href="part%201/text.xhtml" media-type="application/xhtml+xml"/>
			<item id="two" href="part2/text.xhtml" media-type="application/xhtml+xml"/>
			<item id="cover" href="front.jpg" properties="cover-image" media-type="image/jpeg"/>
		</manifest><spine><itemref idref="one"/><itemref idref="two"/></spine></package>`,
		"part 1/text.xhtml":     `<html><body><p>The first page.</p><p><img src="figure%20(1).jpg"/></p></body></html>`,
		"part2/text.xhtml":      `<html><body><p>The second page.</p><p><img src="figure%20(1).jpg"/></p><p><img src="../part%201/figure%20(1).jpg#fragment"/></p></body></html>`,
		"part 1/figure (1).jpg": "first",
		"part2/figure (1).jpg":  "second",
		"front.jpg":             "cover",
	} {
		if name == omit {
			continue
		}
		if omit == "truncate:"+name {
			content = strings.TrimSuffix(content, ">")
		}
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "book.epub")
	if err := os.WriteFile(file, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestEPUBKeepsDistinctImagesAcrossChapters(t *testing.T) {
	out := t.TempDir()
	meta, chapters, err := parser.ParseEPUBFile(illustratedEPUB(t, ""), out)
	if err != nil || len(chapters) != 2 || !meta.HasCover {
		t.Fatalf("illustrated book: %+v, %d chapters, %v", meta, len(chapters), err)
	}
	var names []string
	for _, ch := range chapters {
		for _, blk := range ch.Blocks {
			if blk.Type == "image" {
				names = append(names, blk.ImgFile)
			}
		}
	}
	if len(names) != 3 || names[0] == names[1] || names[2] != names[0] {
		t.Fatalf("incorrect image mapping: %v", names)
	}
	for i, want := range []string{"first", "second"} {
		data, err := os.ReadFile(filepath.Join(out, "imgs", names[i]))
		if err != nil || string(data) != want {
			t.Fatalf("image %d: %q, %v", i, data, err)
		}
	}
}

func TestEPUBRejectsPartialManuscript(t *testing.T) {
	for _, tc := range []struct{ omit, block, reason string }{
		{"part2/text.xhtml", "", "正文"},
		{"truncate:part2/text.xhtml", "", "正文"},
		{"truncate:content.opf", "", "清单"},
		{"part2/figure (1).jpg", "", "插图"},
		{"", "cover.img", "封面"},
		{"", "imgs/image-0002.jpg", "插图"},
	} {
		t.Run(tc.omit+tc.block, func(t *testing.T) {
			out := t.TempDir()
			if tc.block != "" {
				if err := os.MkdirAll(filepath.Join(out, tc.block), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			_, ch, err := parser.ParseEPUBFile(illustratedEPUB(t, tc.omit), out)
			if err == nil || !strings.Contains(err.Error(), tc.reason) || len(ch) != 0 {
				t.Fatalf("got %d chapters, %v", len(ch), err)
			}
		})
	}
}
