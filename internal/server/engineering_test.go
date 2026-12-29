package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bookpress/internal/storage"
	"bookpress/internal/translator"
)

func fixture(t testing.TB) *Server {
	t.Helper()
	st := storage.NewStore(t.TempDir())
	return &Server{store: st, engine: translator.NewEngine(st, nil), ocrJobs: make(map[string]*ocrJob)}
}

func postJSON(t *testing.T, handler http.HandlerFunc, payload any, expected int) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	handler(rec, httptest.NewRequest("POST", "/", bytes.NewReader(body)))
	if rec.Code != expected {
		t.Fatalf("status %d, wanted %d: %s", rec.Code, expected, rec.Body.String())
	}
	return rec
}

func TestReparsePreservesRepeatedTextAndRecoversFromFailures(t *testing.T) {
	s := fixture(t)
	bk := &storage.BookProject{ID: "bk_pdf", SourceFormat: "pdf", TitleOrig: "Book", PageCount: 32}
	repeated := func(zh string) storage.Block {
		return storage.Block{Type: "paragraph", Orig: "An identical sentence.", Zh: zh, Status: "edited"}
	}
	old := []storage.Chapter{
		{TitleOrig: "One", TitleZh: "第一章", TitleEdited: true, Blocks: []storage.Block{repeated("甲"), repeated("乙"), {Type: "paragraph", Orig: "Removed sentence.", Zh: "待找回", Status: "edited"}}},
		{TitleOrig: "Two", TitleZh: "第二章", Blocks: []storage.Block{repeated("丙")}},
	}
	if err := s.store.SaveAllChapters(bk, old); err != nil {
		t.Fatal(err)
	}
	dir := s.store.BookDir(bk.ID)
	if err := os.WriteFile(filepath.Join(dir, "source.pdf"), []byte("source"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cover.img"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	postJSON(t, s.handleReparseBook, map[string]any{"bookId": bk.ID}, 200)
	for _, req := range []map[string]any{
		{"bookId": bk.ID, "emptyScan": true, "pageCount": 1, "coverDataUrl": "data:image/jpeg;base64,bmV3"},
		{"bookId": bk.ID, "chapters": []any{map[string]any{"markdown": "  "}}},
		{"bookId": bk.ID, "failure": "aborted"},
	} {
		postJSON(t, s.handleFinalizeParse, req, 422)
		current, err := s.store.GetBook(bk.ID)
		if err != nil || current.ParseStatus != "ready" || current.PageCount != 32 || current.TranslatedCount != 4 || !current.UpdatedAt.Equal(bk.UpdatedAt) {
			t.Fatalf("failed parse changed old book: %+v %v", current, err)
		}
		raw, err := os.ReadFile(filepath.Join(dir, "cover.img"))
		if err != nil || string(raw) != "old" {
			t.Fatalf("cover was overwritten: %q %v", raw, err)
		}
	}
	first := bk.ParseRevision
	payload := map[string]any{"bookId": bk.ID, "parseRevision": first, "pageCount": 33, "coverDataUrl": "data:image/jpeg;base64,bmV3", "chapters": []any{
		map[string]any{"titleOrig": "New", "markdown": "An identical sentence."},
		map[string]any{"titleOrig": "Two", "markdown": "An identical sentence."},
		map[string]any{"titleOrig": "One", "markdown": "An identical sentence.\n\nAn identical sentence."},
	}}
	reply := postJSON(t, s.handleFinalizeParse, payload, 200)
	if !strings.Contains(reply.Body.String(), `"unmatched":1`) {
		t.Fatalf("missing recovery notice: %s", reply.Body.String())
	}
	for num, want := range map[int][]string{1: {""}, 2: {"丙"}, 3: {"甲", "乙"}} {
		ch, err := s.store.GetChapter(bk.ID, num)
		if err != nil || len(ch.Blocks) != len(want) {
			t.Fatalf("chapter %d: %+v %v", num, ch, err)
		}
		for i, zh := range want {
			if ch.Blocks[i].Zh != zh {
				t.Fatalf("chapter %d block %d: %q, want %q", num, i, ch.Blocks[i].Zh, zh)
			}
		}
		if num == 3 && (!ch.TitleEdited || ch.TitleZh != "第一章") {
			t.Fatalf("manual title lost: %+v", ch)
		}
	}
	saved, err := os.ReadFile(filepath.Join(dir, "previous-parse", "chapters", "ch-001.json"))
	if err != nil || !bytes.Contains(saved, []byte("待找回")) {
		t.Fatalf("unmatched edit not backed up: %s %v", saved, err)
	}
	postJSON(t, s.handleFinalizeParse, payload, 409)
	postJSON(t, s.handleRetranslateBlock, map[string]any{"bookId": bk.ID, "chapterNum": 1, "blockId": "c1-b1", "parseRevision": first}, 409)
	postJSON(t, s.handleStartTranslate, map[string]any{"bookId": bk.ID, "chapterNum": 1, "parseRevision": first, "force": true}, 409)
	postJSON(t, s.handleSaveBlock, map[string]any{"bookId": bk.ID, "chapterNum": 1, "blockId": "c1-b1", "parseRevision": first, "zh": "wrong"}, 409)
	postJSON(t, s.handleSaveBlock, map[string]any{"bookId": bk.ID, "chapterNum": 1, "blockId": "missing", "zh": "wrong"}, 404)
}

func TestInitialScanKeepsCoverWhenAwaitingOCR(t *testing.T) {
	s := fixture(t)
	bk := &storage.BookProject{ID: "bk_scan", SourceFormat: "pdf", ParseStatus: "parsing_local"}
	if err := s.store.SaveBook(bk); err != nil {
		t.Fatal(err)
	}
	for _, cover := range []string{"c2Nhbg==", "bmV3", "invalid*"} {
		postJSON(t, s.handleFinalizeParse, map[string]any{
			"bookId": bk.ID, "emptyScan": true, "pageCount": 42,
			"coverDataUrl": "data:image/jpeg;base64," + cover,
		}, 200)
		current, err := s.store.GetBook(bk.ID)
		if err != nil || current.ParseStatus != "error" || !current.HasCover || current.PageCount != 42 || len(current.Chapters) != 0 {
			t.Fatalf("missing OCR fallback information: %+v %v", current, err)
		}
		raw, err := os.ReadFile(filepath.Join(s.store.BookDir(bk.ID), "cover.img"))
		if err != nil || string(raw) != "scan" {
			t.Fatalf("missing or replaced scan thumbnail: %q %v", raw, err)
		}
	}
}

func TestStartupAndGlossaryUpdates(t *testing.T) {
	s := fixture(t)
	bk := &storage.BookProject{ID: "bk_incomplete", SourceFormat: "pdf", ParseStatus: "parsing_local", Glossary: []storage.GlossaryEntry{{Source: "old", Target: "旧"}}}
	if err := s.store.SaveBook(bk); err != nil {
		t.Fatal(err)
	}
	s.prepareLibrary()
	got, err := s.store.GetBook(bk.ID)
	if err != nil || got.ParseStatus != "error" || got.ParseMessage == "" {
		t.Fatalf("stale parsing state: %+v %v", got, err)
	}
	if _, _, err := s.store.MergeGlossary(bk.ID, []storage.GlossaryEntry{{Source: "new", Target: "新"}}); err != nil {
		t.Fatal(err)
	}
	postJSON(t, s.handleSaveGlossary, map[string]any{"bookId": bk.ID, "rawText": "manual → 人工", "baseSources": []string{"old"}}, 200)
	got, err = s.store.GetBook(bk.ID)
	if err != nil || len(got.Glossary) != 2 || got.Glossary[0].Source != "manual" || got.Glossary[1].Source != "new" {
		t.Fatalf("stale glossary: %+v %v", got, err)
	}
}

func statusRequests(t testing.TB) (*Server, *http.Request, *http.Request) {
	t.Helper()
	s := fixture(t)
	b := &storage.BookProject{ID: "bk_poll", ParseStatus: "ready"}
	for i := range 2000 {
		b.Glossary = append(b.Glossary, storage.GlossaryEntry{Source: fmt.Sprintf("term %d", i), Target: "标准译名"})
	}
	for i := range 100 {
		b.Chapters = append(b.Chapters, storage.ChapterSummary{Number: i + 1, TitleOrig: fmt.Sprintf("Chapter %d", i+1)})
	}
	if err := s.store.SaveBook(b); err != nil {
		t.Fatal(err)
	}
	path := "/api/translate/status?bookId=" + b.ID
	return s, httptest.NewRequest("GET", path, nil), httptest.NewRequest("GET", path+"&since="+url.QueryEscape(b.UpdatedAt.Format(time.RFC3339Nano)), nil)
}

func TestStatusOnlyReturnsChangedBooks(t *testing.T) {
	s, full, since := statusRequests(t)
	get := func(r *http.Request) string {
		rec := httptest.NewRecorder()
		s.handleTranslateStatus(rec, r)
		if rec.Code != 200 {
			t.Fatalf("status: %d %s", rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}
	all, delta := get(full), get(since)
	t.Logf("100 chapters + 2,000 terms: full %d bytes, unchanged %d bytes", len(all), len(delta))
	if len(delta) > len(all)/50 || !strings.Contains(delta, `"book":null`) || !strings.Contains(delta, `"jobStatus"`) {
		t.Fatal("unnecessary full book poll")
	}
	if _, err := s.store.UpdateBook("bk_poll", func(b *storage.BookProject) error { b.TitleZh = "新书名"; return nil }); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(get(since), "新书名") {
		t.Fatal("cache not invalidated after commit")
	}
}

func BenchmarkTranslateStatus(b *testing.B) {
	s, full, since := statusRequests(b)
	for _, tc := range []struct {
		name string
		req  *http.Request
	}{{"full", full}, {"unchanged", since}} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				rec := httptest.NewRecorder()
				s.handleTranslateStatus(rec, tc.req)
				if rec.Code != 200 {
					b.Fatal(rec.Code)
				}
			}
		})
	}
}
