package storage

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// Deny FILE_SHARE_DELETE on book.json to force the very last rename to
// fail after the chapter (and for a parse, the cover) has already changed.
func TestLockedBookMetadataRollsBackWholeCommit(t *testing.T) {
	for _, mode := range []string{"chapter", "parse"} {
		t.Run(mode, func(t *testing.T) {
			st, book := sampleProject(t, 2)
			dir := st.BookDir(book.ID)
			writeSample(t, filepath.Join(dir, "cover.img"), "original")
			before := make(map[string][]byte)
			for _, name := range []string{"book.json", chapterPath(1), "cover.img"} {
				raw, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil {
					t.Fatal(err)
				}
				before[name] = raw
			}
			path, err := windows.UTF16PtrFromString(filepath.Join(dir, "book.json"))
			if err != nil {
				t.Fatal(err)
			}
			h, err := windows.CreateFile(path, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "chapter" {
				_, err = st.UpdateChapter(book.ID, 1, func(ch *Chapter, b *BookProject) error {
					ch.Blocks[0].Zh, ch.Blocks[0].Status = "draft", "done"
					b.MergeGlossary([]GlossaryEntry{{Source: "temp", Target: "temporary"}})
					return nil
				})
			} else {
				assets := t.TempDir()
				writeSample(t, filepath.Join(assets, "cover.img"), "replacement")
				err = st.SaveParsedBook(book, []Chapter{{TitleOrig: "Replacement chapter"}}, assets)
			}
			windows.CloseHandle(h)
			if err == nil {
				t.Fatal("metadata lock did not block the commit")
			}
			for name, old := range before {
				raw, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil || !bytes.Equal(old, raw) {
					t.Fatalf("rollback failed for %s: %v", name, err)
				}
			}
			if ok, err := exists(filepath.Join(dir, pendingDir)); err != nil || ok {
				t.Fatalf("journal left after rollback: %v", err)
			}
			if _, err := st.UpdateChapter(book.ID, 1, func(ch *Chapter, _ *BookProject) error { ch.TitleZh = "retry"; return nil }); err != nil {
				t.Fatalf("retry failed: %v", err)
			}
		})
	}
}
