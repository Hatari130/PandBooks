package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func sampleProject(t *testing.T, n int) (*Store, *BookProject) {
	t.Helper()
	s := NewStore(t.TempDir())
	b := &BookProject{ID: "bk_test", TitleOrig: "Original"}
	blocks := make([]Block, n)
	for i := range blocks {
		blocks[i] = Block{Type: "paragraph", Orig: fmt.Sprintf("source %d", i)}
	}
	if err := s.SaveAllChapters(b, []Chapter{{TitleOrig: "Original chapter", Blocks: blocks}}); err != nil {
		t.Fatal(err)
	}
	return s, b
}

func TestConcurrentMutationsAndStaleReparse(t *testing.T) {
	const count = 20
	s, b := sampleProject(t, count)
	oldVersion := b.UpdatedAt.Format(time.RFC3339Nano)
	if fresh, err := s.GetBookIfChanged(b.ID, oldVersion); err != nil || fresh != nil {
		t.Fatalf("unexpected change: %v %v", fresh, err)
	}
	var wg sync.WaitGroup
	for i := range count {
		wg.Go(func() {
			_, err := s.UpdateChapter(b.ID, 1, func(c *Chapter, b *BookProject) error {
				c.Blocks[i].Zh, c.Blocks[i].Status = fmt.Sprintf("校订 %d", i), "edited"
				b.MergeGlossary([]GlossaryEntry{{Source: c.Blocks[i].Orig, Target: c.Blocks[i].Zh}})
				return nil
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Go(func() {
		if _, err := s.UpdateBook(b.ID, func(cur *BookProject) error { cur.Author = "Author"; return nil }); err != nil {
			t.Error(err)
		}
	})
	wg.Wait()
	if err := s.SaveAllChapters(b, []Chapter{{TitleOrig: "obsolete"}}); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale save should conflict: %v", err)
	}
	fresh, err := s.GetBookIfChanged(b.ID, oldVersion)
	if err != nil || fresh == nil || fresh.TranslatedCount != count || len(fresh.Glossary) != count || fresh.Author != "Author" {
		t.Fatalf("lost changes: %+v %v", fresh, err)
	}
	ch, err := s.GetChapter(b.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	for i, blk := range ch.Blocks {
		if blk.Zh != fmt.Sprintf("校订 %d", i) {
			t.Fatalf("block %d: %+v", i, blk)
		}
	}
	if err := s.DeleteBook(b.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveAllChapters(fresh, []Chapter{{}}); !os.IsNotExist(err) {
		t.Fatalf("recreated deleted book: %v", err)
	}
	if _, err := s.UpdateChapter(b.ID, 1, func(*Chapter, *BookProject) error { return nil }); !os.IsNotExist(err) {
		t.Fatalf("late save: %v", err)
	}
	if _, err := os.Stat(s.BookDir(b.ID)); !os.IsNotExist(err) {
		t.Fatalf("orphan book folder: %v", err)
	}
}

func TestStagingFailureAndBackup(t *testing.T) {
	s, b := sampleProject(t, 1)
	dir := s.BookDir(b.ID)
	first := b.ParseRevision
	if err := s.SaveParsedBook(b, []Chapter{{TitleOrig: "New"}}, filepath.Join(dir, "book.json", "invalid")); err == nil {
		t.Fatal("expected error accessing malformed asset directory")
	}
	if b.ParseRevision != first || b.Chapters[0].TitleOrig != "Original chapter" {
		t.Fatal("failed operation changed the caller's book")
	}
	ch, err := s.GetChapter(b.ID, 1)
	if err != nil || ch.TitleOrig != "Original chapter" {
		t.Fatalf("lost old chapter: %v %v", ch, err)
	}
	if err := s.SaveAllChapters(b, []Chapter{{TitleOrig: "New"}}); err != nil {
		t.Fatal(err)
	}
	if b.ParseRevision == first {
		t.Fatal("missing parse revision")
	}
	raw, err := os.ReadFile(filepath.Join(dir, backupDir, chapterPath(1)))
	if err != nil || !strings.Contains(string(raw), "Original chapter") {
		t.Fatalf("old chapter backup: %s %v", raw, err)
	}
	if err := s.SaveAllChapters(b, []Chapter{{TitleOrig: "Newest"}}); err != nil {
		t.Fatal(err)
	}
	var previous BookProject
	raw, err = os.ReadFile(filepath.Join(dir, backupDir, "book.json"))
	if err != nil || json.Unmarshal(raw, &previous) != nil || previous.Chapters[0].TitleOrig != "New" {
		t.Fatalf("backup rotation: %s %v", raw, err)
	}
}

func TestRecoverPendingChapter(t *testing.T) {
	for _, step := range []string{"staged", "moved-old", "moved-new", "committed"} {
		t.Run(step, func(t *testing.T) {
			s, b := sampleProject(t, 1)
			dir := s.BookDir(b.ID)
			name := chapterPath(1)
			pending := filepath.Join(dir, pendingDir)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			next := Chapter{Number: 1, TitleOrig: "Updated"}
			b.Chapters[0] = SummarizeChapter(&next)
			must(writeJSONAtomic(filepath.Join(pending, "change.json"), changeSet{Chapter: 1}))
			must(writeJSONAtomic(filepath.Join(pending, "next", name), next))
			must(writeJSONAtomic(filepath.Join(pending, "next", "book.json"), b))
			if step != "staged" {
				_, err := moveIfPresent(filepath.Join(dir, name), filepath.Join(pending, "old", name))
				must(err)
			}
			if step == "moved-new" || step == "committed" {
				must(os.Rename(filepath.Join(pending, "next", name), filepath.Join(dir, name)))
			}
			expect := "Original chapter"
			if step == "committed" {
				must(os.Rename(filepath.Join(pending, "next", "book.json"), filepath.Join(dir, "book.json")))
				expect = "Updated"
			}
			recovered := NewStore(s.RootDir())
			got, err := recovered.GetBook(b.ID)
			must(err)
			ch, err := recovered.GetChapter(b.ID, 1)
			must(err)
			if ch.TitleOrig != expect || got.Chapters[0].TitleOrig != expect {
				t.Fatalf("inconsistent recovery: %+v %+v", ch, got.Chapters)
			}
			if _, err := os.Stat(pending); !os.IsNotExist(err) {
				t.Fatalf("journal remains: %v", err)
			}
		})
	}
}

func TestSaveSettingsFailureKeepsMemory(t *testing.T) {
	s := NewStore(t.TempDir())
	old := s.GetSettings()
	if err := os.Mkdir(filepath.Join(s.RootDir(), "settings.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveSettings(AppSettings{Model: "should-not-stick"}); err == nil {
		t.Fatal("expected publish error")
	}
	if s.GetSettings().Model != old.Model {
		t.Fatal("failed settings appeared in memory")
	}
	leftovers, _ := filepath.Glob(filepath.Join(s.RootDir(), ".pandbooks-*.tmp"))
	if len(leftovers) != 0 {
		t.Fatalf("temporary files: %v", leftovers)
	}
}

func TestLibraryReportsDamagedProjects(t *testing.T) {
	s, b := sampleProject(t, 1)
	writeSample(t, filepath.Join(s.BookDir("bk_corrupt"), "book.json"), "{")
	writeSample(t, filepath.Join(s.BookDir("bk_recover"), pendingDir, "change.json"), "[")
	s = NewStore(s.RootDir())
	books, problems, err := s.Library()
	if err != nil || len(books) != 1 || books[0].ID != b.ID || len(problems) != 2 {
		t.Fatalf("expected one readable book and two warnings: %+v %v %v", books, problems, err)
	}
	if book, err := s.GetBookIfChanged(b.ID, b.UpdatedAt.Format(time.RFC3339Nano)); book != nil || err != nil {
		t.Fatalf("unchanged after reopen: %v %v", book, err)
	}
}
