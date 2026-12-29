package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"bookpress/internal/storage"
)

func readerFixture(t *testing.T) (*Server, *storage.BookProject) {
	t.Helper()
	s := fixture(t)
	book := &storage.BookProject{ID: "bk_reader", SourceLang: "zh", SourceFormat: "pdf", TitleOrig: "测试读本", PageCount: 3}
	content := []storage.Chapter{{
		TitleOrig: "第一章 河岸", TitleZh: "Chapter 1", TitleEdited: true, StartPage: 1, EndPage: 2,
		Blocks: []storage.Block{
			{Type: "paragraph", Orig: "船己经出发。", SourcePage: 1},
			{Type: "paragraph", Orig: "船己经出发。", SourcePage: 1, SourceEnd: 2, Zh: "Departed", Status: "edited"},
		},
	}, {
		TitleOrig: "第二章 合影", StartPage: 3, EndPage: 3,
		Blocks: []storage.Block{{Type: "paragraph", Orig: strings.Repeat("清晨", 25) + "一张 Photo 的背面" + strings.Repeat("晚风", 30), SourcePage: 3}},
	}}
	if err := s.store.SaveAllChapters(book, content); err != nil {
		t.Fatal(err)
	}
	return s, book
}

func TestSourceProofAndReparse(t *testing.T) {
	s, b := readerFixture(t)
	originalRev := b.ParseRevision
	post := func(title bool, id, original, next, revision string, status int) {
		t.Helper()
		postJSON(t, s.handleCorrectSource, map[string]any{"bookId": b.ID, "chapter": 1, "title": title, "block": id,
			"original": original, "text": next, "parseRevision": revision}, status)
	}
	post(false, "c1-b2", "船己经出发。", " ", originalRev, 400)
	post(false, "bad", "船己经出发。", "船已经出发。", originalRev, 404)
	post(false, "c1-b2", "船己经出发。", "船已经出发。", originalRev, 200)
	post(false, "c1-b2", "船己经出发。", "另一个修改", originalRev, 409)
	post(true, "", "第一章 河岸", "两行\n标题", originalRev, 400)
	post(true, "", "第一章 河岸", "第一章 河畔", originalRev, 200)
	post(true, "", "第一章 河岸", "失效修改", originalRev, 409)
	var rev = originalRev
	for range 2 {
		para := map[string]any{"text": "船己经出发。", "page": 1, "endPage": 2,
			"rects": []storage.SourceRect{{Page: 1, Left: 1100, Top: 6700, Right: 9200, Bottom: 8350}, {Page: 2, Left: 1100, Top: 500, Right: 6000, Bottom: 950}, {Page: 9, Right: 9500, Bottom: 20000}}}
		response := postJSON(t, s.handleFinalizeParse, map[string]any{"bookId": b.ID, "parseRevision": rev,
			"pageCount": 3, "ocrPages": 2, "forceScan": false, "unreadPages": []int{3},
			"chapters": []any{map[string]any{"titleOrig": "第一章 河岸", "startPage": 1, "endPage": 2,
				"paragraphs": []any{para, para}}}}, 200)
		var result struct {
			Book      storage.BookProject
			Unmatched int
		}
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		now := result.Book
		if now.ForceScan || now.ExtractMode != "scan_local" || now.SourceLang != "zh" || now.OCRPages != 2 ||
			now.TranslatedCount != 1 || result.Unmatched != 0 || now.Chapters[0].CorrectedCount != 2 || now.ParseRevision == rev {
			t.Fatalf("unexpected reparse: %s", response.Body)
		}
		rev = now.ParseRevision
		ch, err := s.store.GetChapter(b.ID, 1)
		if err != nil {
			t.Fatal(err)
		}
		if ch.TitleZh != "Chapter 1" || !ch.TitleEdited || ch.TitleOrig != "第一章 河畔" || ch.ExtractedTitle != "第一章 河岸" ||
			ch.Blocks[0].Extracted != "" || ch.Blocks[0].Zh != "" || ch.Blocks[1].Zh != "Departed" || ch.Blocks[1].Status != "edited" ||
			ch.Blocks[1].Orig != "船已经出发。" || ch.Blocks[1].Extracted != "船己经出发。" || len(ch.Blocks[1].SourceRects) != 2 {
			t.Fatalf("corrections shifted or lost: %+v", ch)
		}
	}
	post(false, "c1-b2", "船已经出发。", "过期", originalRev, 409)
	post(false, "c1-b2", "船已经出发。", "船己经出发。", rev, 200)
	post(true, "", "第一章 河畔", "第一章 河岸", rev, 200)
	book, ch, err := s.store.ChapterSnapshot(b.ID, 1)
	if err != nil || book.Chapters[0].CorrectedCount != 0 || ch.Blocks[1].Extracted != "" || ch.ExtractedTitle != "" || ch.Blocks[1].Zh != "Departed" {
		t.Fatalf("restore failed: %+v %v", ch, err)
	}
}

func TestReadingPositionIsSeparateAndOrdered(t *testing.T) {
	s, b := readerFixture(t)
	bookmark := storage.ReadPosition{Chapter: 2, Block: "c2-b1", Progress: .72, Fraction: .35, Anchor: "清晨", Page: 3}
	record := storage.ReadingRecord{Position: bookmark, Mode: "read", ReadView: "zh_focus", TranslateView: "bilingual", Bookmarks: []storage.ReadPosition{bookmark}, Updated: 40, Style: storage.ReadingStyle{Font: "serif", Size: 21, Tone: "sepia"}}
	save := func(rev string, status int) {
		t.Helper()
		postJSON(t, s.handleReading, map[string]any{"bookId": b.ID, "parseRevision": rev, "record": record}, status)
	}
	save(b.ParseRevision, 200)
	record.Position.Chapter = 1
	record.Updated = 39
	save(b.ParseRevision, 200)
	record.Updated = 41
	save("old", 409)
	record.Bookmarks[0].Fraction = 1.2
	save(b.ParseRevision, 400)
	record.Bookmarks[0] = bookmark
	books, err := s.store.ListBooks()
	if err != nil || len(books) != 1 || !books[0].UpdatedAt.Equal(b.UpdatedAt) {
		t.Fatalf("reading event mutated book: %+v %v", books, err)
	}
	history, warnings := s.store.ReadingHistory(books)
	got := history[b.ID]
	if len(warnings) != 0 || got == nil || got.ReadView != "zh_focus" || got.TranslateView != "bilingual" || got.Position != bookmark || got.Bookmarks[0] != bookmark || got.Updated != 40 || got.Style.Size != 21 {
		t.Fatalf("bad reading record: %+v %v", got, warnings)
	}
	dir := s.store.BookDir(b.ID)
	file := filepath.Join(dir, "reading.json")
	broken := []byte("{broken")
	if err := os.WriteFile(file, broken, 0600); err != nil {
		t.Fatal(err)
	}
	history, warnings = s.store.ReadingHistory(books)
	if len(history) != 0 || len(warnings) != 1 {
		t.Fatalf("bad file not reported: %+v %v", history, warnings)
	}
	save(b.ParseRevision, 500)
	data, err := os.ReadFile(file)
	if err != nil || !bytes.Equal(broken, data) {
		t.Fatalf("damaged file overwritten: %q %v", data, err)
	}
	if err := s.store.DeleteBook(b.ID); err != nil {
		t.Fatal(err)
	}
	save(b.ParseRevision, 404)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("late scroll recreated book: %v", err)
	}
}

func TestReaderSearchOriginalAndUnicode(t *testing.T) {
	s, b := readerFixture(t)
	view := ""
	search := func(term, rev string, want int) []readerHit {
		t.Helper()
		params := url.Values{"view": {view}, "q": {term}, "revision": {rev}, "bookId": {b.ID}}
		res := httptest.NewRecorder()
		s.handleReaderSearch(res, httptest.NewRequest(http.MethodGet, "/?"+params.Encode(), nil))
		if res.Code != want {
			t.Fatalf("search status %d: %s", res.Code, res.Body)
		}
		var data struct{ Hits []readerHit }
		if err := json.Unmarshal(res.Body.Bytes(), &data); err != nil {
			t.Fatal(err)
		}
		return data.Hits
	}
	search("船", "old", 409)
	search(strings.Repeat("河", 129), b.ParseRevision, 400)
	search(" ", b.ParseRevision, 400)
	if len(search("Departed", b.ParseRevision, 200)) != 0 {
		t.Fatal("included translation")
	}
	if len(search("出发", b.ParseRevision, 200)) != 2 {
		t.Fatal("collapsed duplicate occurrences")
	}
	hits := search("pHoTo", b.ParseRevision, 200)
	if len(hits) != 1 || hits[0].Page != 3 || hits[0].Chapter != 2 || !strings.Contains(hits[0].Text, "Photo") ||
		!utf8.ValidString(hits[0].Text) || !strings.HasPrefix(hits[0].Text, "…") || !strings.HasSuffix(hits[0].Text, "…") {
		t.Fatalf("unexpected snippet: %+v", hits)
	}
	view = "zh_focus"
	if hits := search("departed", b.ParseRevision, 200); len(hits) != 1 || !hits[0].Translated || hits[0].Title != "Chapter 1" {
		t.Fatalf("translated text not found: %+v", hits)
	}
	if hits := search("出发", b.ParseRevision, 200); len(hits) != 1 || hits[0].Translated {
		t.Fatalf("expected only the untranslated fallback: %+v", hits)
	}
	view = "bilingual"
	if len(search("出发", b.ParseRevision, 200)) != 2 || len(search("departed", b.ParseRevision, 200)) != 1 {
		t.Fatal("both sides should be searchable")
	}
}
