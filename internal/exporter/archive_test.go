package exporter

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bookpress/internal/storage"
)

func TestExportNeverReplacesGoodFileOnFailure(t *testing.T) {
	for _, format := range []string{"epub", "markdown"} {
		t.Run(format, func(t *testing.T) {
			store := storage.NewStore(t.TempDir())
			b := &storage.BookProject{ID: "bk_export", TitleOrig: "Test"}
			image := storage.Block{Type: "image", ImgFile: "picture.png"}
			chapters := []storage.Chapter{{TitleOrig: "One", Blocks: []storage.Block{{Type: "paragraph", Orig: "original"}, image}}, {TitleOrig: "Two", Blocks: []storage.Block{image}}}
			if err := store.SaveAllChapters(b, chapters); err != nil {
				t.Fatal(err)
			}
			dir := store.BookDir(b.ID)
			if err := os.Mkdir(filepath.Join(dir, "imgs"), 0o755); err != nil {
				t.Fatal(err)
			}
			img := filepath.Join(dir, "imgs", "picture.png")
			if err := os.WriteFile(img, []byte("image payload"), 0o644); err != nil {
				t.Fatal(err)
			}
			md := format == "markdown"
			path, n, err := ExportFile(store, b.ID, true, md)
			if err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(path)
			if err != nil || n != int64(len(before)) {
				t.Fatalf("size %d, %d, %v", n, len(before), err)
			}
			zr, err := zip.NewReader(bytes.NewReader(before), n)
			if err != nil {
				t.Fatal(err)
			}
			images := 0
			for _, f := range zr.File {
				if strings.HasSuffix(f.Name, "picture.png") {
					images++
				}
				rc, err := f.Open()
				if err != nil {
					t.Fatal(err)
				}
				if _, err := io.Copy(io.Discard, rc); err != nil {
					t.Fatal(err)
				}
				rc.Close()
			}
			if images != 1 {
				t.Fatalf("expected one copy of reused image, got %d", images)
			}
			for _, item := range []string{img, filepath.Join(dir, "chapters", "ch-002.json")} {
				if err := os.Remove(item); err != nil {
					t.Fatal(err)
				}
				_, _, err := ExportFile(store, b.ID, true, md)
				if err == nil || !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("silently skipped %s: %v", item, err)
				}
				if item != img && !strings.Contains(err.Error(), "第 2 章") {
					t.Fatalf("missing chapter not identified: %v", err)
				}
				after, err := os.ReadFile(path)
				if err != nil || !bytes.Equal(before, after) {
					t.Fatalf("previous export corrupted: %v", err)
				}
				files, err := os.ReadDir(store.ExportsDir())
				if err != nil || len(files) != 1 {
					t.Fatalf("unexpected temp files: %v %v", files, err)
				}
			}
		})
	}
}

type diskFull struct{}

func (diskFull) Write([]byte) (int, error) { return 0, io.ErrShortWrite }

func TestExportPropagatesWriterError(t *testing.T) {
	st := storage.NewStore(t.TempDir())
	b := &storage.BookProject{ID: "bk_disk"}
	if err := st.SaveAllChapters(b, []storage.Chapter{{TitleOrig: "One"}}); err != nil {
		t.Fatal(err)
	}
	for _, md := range []bool{true, false} {
		p, err := prepare(st, b.ID, false, md)
		if err != nil {
			t.Fatal(err)
		}
		if err := p.write(st, diskFull{}); !errors.Is(err, io.ErrShortWrite) {
			t.Fatalf("hidden writer error: %v", err)
		}
	}
}
