package exporter

import (
	"archive/zip"
	"bytes"
	"image"
	"image/png"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bookpress/internal/storage"
)

func TestReaderEditionOnlyUsesOriginalSnapshot(t *testing.T) {
	for _, lang := range []struct{ source, want string }{{"zh", "zh-CN"}, {"en", "en"}, {"auto", "und"}} {
		t.Run(lang.source, func(t *testing.T) {
			st := storage.NewStore(t.TempDir())
			b := &storage.BookProject{ID: "bk_reader", TitleOrig: "读本", TitleZh: "不应出现的译名", ExtractMode: "scan_local",
				SourceLang: lang.source, SourceFormat: "pdf", HasCover: true, Glossary: []storage.GlossaryEntry{{Source: "term", Target: "不应出现的术语"}}}
			ch := storage.Chapter{TitleOrig: "一 过桥", TitleZh: "不应出现的章名", Blocks: []storage.Block{
				{Type: "paragraph", Orig: "桥已经修好。", Extracted: "桥己经修好。", Zh: "不应出现的译文", Status: "edited"},
			}}
			if err := st.SaveAllChapters(b, []storage.Chapter{ch}); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(st.BookDir(b.ID), "cover.img"), []byte("scan bitmap"), 0600); err != nil {
				t.Fatal(err)
			}
			for _, md := range []bool{true, false} {
				path, n, err := ExportOriginalFile(st, b.ID, md)
				if err != nil || n == 0 || !strings.HasPrefix(filepath.Base(path), b.TitleOrig) {
					t.Fatalf("export failed: %s %v", path, err)
				}
				z, err := zip.OpenReader(path)
				if err != nil {
					t.Fatal(err)
				}
				var text strings.Builder
				for _, file := range z.File {
					r, err := file.Open()
					if err != nil {
						t.Fatal(err)
					}
					_, err = io.Copy(&text, r)
					r.Close()
					if err != nil {
						t.Fatal(err)
					}
				}
				z.Close()
				body := text.String()
				if !strings.Contains(body, ch.TitleOrig) || !strings.Contains(body, ch.Blocks[0].Orig) ||
					strings.Contains(body, "不应出现") || strings.Contains(body, ch.Blocks[0].Extracted) || strings.Contains(body, "scan bitmap") {
					t.Fatalf("reader export mixed content (md=%v): %s", md, body)
				}
				if !md && (!strings.Contains(body, "<dc:language>"+lang.want+"</dc:language>") ||
					!strings.Contains(body, "xml:lang=\""+lang.want+"\"")) {
					t.Fatalf("wrong language: %s", body)
				}
			}
			current, chapter, err := st.ChapterSnapshot(b.ID, 1)
			if err != nil || current.TitleZh != b.TitleZh || len(current.Glossary) != 1 || chapter.TitleZh != ch.TitleZh ||
				chapter.Blocks[0].Zh != ch.Blocks[0].Zh || chapter.Blocks[0].Extracted != ch.Blocks[0].Extracted {
				t.Fatalf("stored edits lost: %+v %v", chapter, err)
			}
		})
	}
}

func TestEPUBUsesDeviceColorsAndPreservesArtwork(t *testing.T) {
	st := storage.NewStore(t.TempDir())
	book := &storage.BookProject{ID: "bk_color", SourceFormat: "epub", SourceLang: "zh", TitleOrig: "样书", HasCover: true}
	chapter := storage.Chapter{TitleOrig: "第一章", Blocks: []storage.Block{
		{Type: "paragraph", Orig: "脚注[^1]", Zh: "译文[^1]"},
		{Type: "image", ImgFile: "plate.png"},
	}}
	if err := st.SaveAllChapters(book, []storage.Chapter{chapter}); err != nil {
		t.Fatal(err)
	}
	var rgb bytes.Buffer
	sample := image.NewNRGBA(image.Rect(0, 0, 3, 1))
	copy(sample.Pix, []byte{255, 0, 0, 255, 0, 255, 0, 255, 0, 0, 255, 255})
	if err := png.Encode(&rgb, sample); err != nil {
		t.Fatal(err)
	}
	dir := st.BookDir(book.ID)
	if err := os.MkdirAll(filepath.Join(dir, "imgs"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"cover.img", "imgs/plate.png"} {
		if err := os.WriteFile(filepath.Join(dir, name), rgb.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, edition := range []string{"original", "translated", "bilingual"} {
		t.Run(edition, func(t *testing.T) {
			var path string
			var err error
			if edition == "original" {
				path, _, err = ExportOriginalFile(st, book.ID, false)
			} else {
				path, _, err = ExportFile(st, book.ID, edition == "bilingual", false)
			}
			if err != nil {
				t.Fatal(err)
			}
			z, err := zip.OpenReader(path)
			if err != nil {
				t.Fatal(err)
			}
			defer z.Close()
			for _, name := range []string{"cover_main.png", "plate.png"} {
				data, err := fs.ReadFile(&z.Reader, "OEBPS/imgs/"+name)
				if err != nil || !bytes.Equal(data, rgb.Bytes()) {
					t.Fatalf("export changed %s: %v", name, err)
				}
			}
			css, err := fs.ReadFile(&z.Reader, "OEBPS/style.css")
			if err != nil || !bytes.Contains(css, []byte("currentColor")) ||
				bytes.Contains(css, []byte("#")) || bytes.Contains(css, []byte("filter:")) {
				t.Fatalf("unexpected colour overrides in stylesheet: %v\n%s", err, css)
			}
		})
	}
}
