package exporter_test

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"io"
	"strings"
	"testing"

	"bookpress/internal/exporter"
	"bookpress/internal/parser"
	"bookpress/internal/storage"
)

func TestPDFFootnoteRoundTrip(t *testing.T) {
	md := "A paragraph.<sup>3</sup>\n\n> [!NOTE] 3 An original note.\n\n> A quoted paragraph."
	blocks := parser.MarkdownToBlocks(md, 1)
	if len(blocks) != 3 || blocks[1].Type != "footnote" || blocks[2].Type != "blockquote" {
		t.Fatalf("unexpected PDF block structure: %+v", blocks)
	}
	if !storage.IsTranslatableBlock(blocks[1]) || blocks[1].Orig != "3 An original note." {
		t.Fatalf("invalid source for translation: %+v", blocks[1])
	}
	blocks[1].Zh = "3 一条脚注。"
	blocks[1].Status = "edited"
	st := storage.NewStore(t.TempDir())
	b := &storage.BookProject{ID: "sample", TitleOrig: "PDF test", SourceFormat: "pdf"}
	if err := st.SaveAllChapters(b, []storage.Chapter{{TitleOrig: "Part One", Blocks: blocks}}); err != nil {
		t.Fatal(err)
	}
	if b.TotalBlocks != 3 || b.TranslatedCount != 1 {
		t.Fatalf("incorrect totals: %d translated out of %d", b.TranslatedCount, b.TotalBlocks)
	}
	for _, bilingual := range []bool{false, true} {
		for _, format := range []string{"epub", "markdown"} {
			build := exporter.BuildEPUBBytes
			if format == "markdown" {
				build = exporter.BuildMarkdownZip
			}
			data, _, err := build(st, b.ID, bilingual)
			if err != nil {
				t.Fatal(err)
			}
			z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, f := range z.File {
				if !strings.HasSuffix(f.Name, ".xhtml") && f.Name != "complete.zh.md" {
					continue
				}
				r, err := f.Open()
				if err != nil {
					t.Fatal(err)
				}
				raw, err := io.ReadAll(r)
				r.Close()
				if err != nil {
					t.Fatal(err)
				}
				text := string(raw)
				if !strings.Contains(text, "3 一条脚注。") {
					continue
				}
				found = true
				if strings.Contains(text, "3 An original note.") != bilingual ||
					!strings.Contains(text, "A quoted paragraph.") {
					t.Errorf("bilingual=%t: wrong text in %s", bilingual, f.Name)
				}
				if format == "epub" {
					if !strings.Contains(text, `<aside class="footnote">`) || !strings.Contains(text, "<sup>3</sup>") ||
						!strings.Contains(text, "<blockquote>") {
						t.Errorf("PDF typography lost in %s", f.Name)
					}
					if err := xml.Unmarshal(raw, new(any)); err != nil {
						t.Errorf("invalid XHTML: %v", err)
					}
				} else if !strings.Contains(text, "> [!NOTE]\n> 3 一条脚注。") {
					t.Error("missing Markdown note")
				}
			}
			if !found {
				t.Errorf("no translated note in %s", format)
			}
		}
	}
}
