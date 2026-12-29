package translator

import (
	"fmt"
	"testing"

	"bookpress/internal/storage"
)

func TestGlossaryQAUsesCommittedChapters(t *testing.T) {
	st := storage.NewStore(t.TempDir())
	book := &storage.BookProject{ID: "bk_qa", Glossary: []storage.GlossaryEntry{
		{Source: "Cinema", Target: "电影"},
		{Source: "Cinema Studies", Target: "电影研究"},
		{Source: "unused", Target: ""},
	}}
	terms := indexGlossary(book.Glossary)
	hits := terms.match("Cinema STUDIES and unused")
	if len(hits) != 2 || hits[0].Source != "Cinema Studies" {
		t.Fatalf("expected specific terms first: %v", hits)
	}
	chapters := []storage.Chapter{{Blocks: []storage.Block{
		{Type: "paragraph", Orig: "Cinema studies", Zh: "电影研究", Status: "done"},
		{Type: "footnote", Orig: "Cinema", Zh: "影像", Status: "edited"},
		{Type: "paragraph", Orig: "Cinema"},
	}}}
	if err := st.SaveAllChapters(book, chapters); err != nil {
		t.Fatal(err)
	}
	report, err := RunBookQA(st, book.ID)
	if err != nil || report.GlossaryHits != 3 || report.WarnCount != 1 || report.Untranslated != 1 || report.TranslatedCount != 2 {
		t.Fatalf("QA: %+v %v", report, err)
	}
}

func BenchmarkGlossaryQA(b *testing.B) {
	entries := make([]storage.GlossaryEntry, 2000)
	for i := range entries {
		entries[i] = storage.GlossaryEntry{Source: fmt.Sprintf("Sample %d", i), Target: "定译"}
	}
	const paragraph = "The film Sample 1982 is sometimes discussed with Sample 502 in cinema studies."
	b.Run("per-paragraph", func(b *testing.B) {
		for b.Loop() {
			_ = matchGlossary(entries, paragraph)
		}
	})
	b.Run("reuse-index", func(b *testing.B) {
		index := indexGlossary(entries)
		for b.Loop() {
			_ = index.match(paragraph)
		}
	})
}
