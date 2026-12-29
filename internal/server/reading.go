package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"unicode/utf8"

	"bookpress/internal/storage"
)

func (s *Server) handleReading(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		BookID        string                `json:"bookId"`
		ParseRevision string                `json:"parseRevision"`
		Record        storage.ReadingRecord `json:"record"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.SaveReading(req.BookID, req.ParseRevision, req.Record); err != nil {
		if errors.Is(err, storage.ErrInvalidReading) {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// Correct the source rather than writing a translation. Keep the extraction
// for "restore" and for matching the same paragraph on the next recognition.
func (s *Server) handleCorrectSource(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		BookID        string `json:"bookId"`
		Chapter       int    `json:"chapter"`
		Block         string `json:"block"`
		Title         bool   `json:"title"`
		Original      string `json:"original"`
		Text          string `json:"text"`
		ParseRevision string `json:"parseRevision"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	req.Text = strings.TrimSpace(req.Text)
	if req.Text == "" {
		writeErr(w, http.StatusBadRequest, errors.New("校正后的原文不能为空"))
		return
	}
	if req.Title && (req.Block != "" || strings.ContainsAny(req.Text, "\r\n") || utf8.RuneCountInString(req.Text) > 256) {
		writeErr(w, http.StatusBadRequest, errors.New("章名应为单行，最多 256 个字符"))
		return
	}
	var chapter *storage.Chapter
	book, err := s.store.UpdateChapter(req.BookID, req.Chapter, func(ch *storage.Chapter, b *storage.BookProject) error {
		if req.ParseRevision != b.ParseRevision {
			return storage.ErrConflict
		}
		if req.Title {
			if ch.TitleOrig != req.Original {
				return storage.ErrConflict
			}
			if ch.ExtractedTitle == "" {
				ch.ExtractedTitle = ch.TitleOrig
			}
			ch.TitleOrig = req.Text
			if ch.TitleOrig == ch.ExtractedTitle {
				ch.ExtractedTitle = ""
			}
			chapter = ch
			return nil
		}
		for i := range ch.Blocks {
			blk := &ch.Blocks[i]
			if blk.ID != req.Block || !storage.IsTranslatableBlock(*blk) {
				continue
			}
			if blk.Orig != req.Original {
				return storage.ErrConflict
			}
			if blk.Extracted == "" {
				blk.Extracted = blk.Orig
			}
			blk.Orig = req.Text
			if blk.Orig == blk.Extracted {
				blk.Extracted = ""
			}
			chapter = ch
			return nil
		}
		return fmt.Errorf("正文段落不存在: %w", os.ErrNotExist)
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"book": book, "chapter": chapter})
}

type readerHit struct {
	Chapter    int    `json:"chapter"`
	Block      string `json:"block"`
	Title      string `json:"title"`
	Text       string `json:"text"`
	Page       int    `json:"page,omitempty"`
	Translated bool   `json:"translated,omitempty"`
}

// Keep long books in the local service and return small excerpts. Search
// results always refer to one committed revision of the current manuscript.
func (s *Server) handleReaderSearch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	term := strings.ToLower(strings.TrimSpace(q.Get("q")))
	if term == "" || utf8.RuneCountInString(term) > 128 {
		writeErr(w, http.StatusBadRequest, errors.New("请输入 1 至 128 个字符"))
		return
	}
	book, chapters, err := s.store.Snapshot(q.Get("bookId"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if q.Get("revision") != book.ParseRevision {
		writeErr(w, http.StatusConflict, storage.ErrConflict)
		return
	}
	const limit = 150
	view := q.Get("view")
	count := 0
	hits := make([]readerHit, 0)
	for _, ch := range chapters {
		if r.Context().Err() != nil {
			return
		}
		for _, blk := range ch.Blocks {
			if !storage.IsTranslatableBlock(blk) {
				continue
			}
			body, title := blk.Orig, ch.TitleOrig
			translated := false
			if (view == "zh_focus" || view == "bilingual") && strings.TrimSpace(ch.TitleZh) != "" {
				title = ch.TitleZh
			}
			// One result per paragraph. Prefer the source in parallel view, and
			// search the source in translated view only where it fills a gap.
			if view == "zh_focus" && strings.TrimSpace(blk.Zh) != "" {
				body, translated = blk.Zh, true
			}
			lower := strings.ToLower(body)
			start := strings.Index(lower, term)
			if start < 0 && view == "bilingual" && strings.TrimSpace(blk.Zh) != "" {
				body, translated = blk.Zh, true
				lower = strings.ToLower(body)
				start = strings.Index(lower, term)
			}
			if start < 0 {
				continue
			}
			count++
			if len(hits) >= limit {
				continue
			}
			runes := []rune(body)
			pos := utf8.RuneCountInString(lower[:start])
			lo, hi := max(0, pos-22), min(len(runes), pos+utf8.RuneCountInString(term)+42)
			text := string(runes[lo:hi])
			if lo > 0 {
				text = "…" + text
			}
			if hi < len(runes) {
				text += "…"
			}
			hits = append(hits, readerHit{Chapter: ch.Number, Block: blk.ID, Title: title, Text: text, Page: blk.SourcePage, Translated: translated})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"hits": hits, "count": count})
}
