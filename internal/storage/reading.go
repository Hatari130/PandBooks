package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Reading state lives beside the book. A scroll event must not change a
// manuscript revision, overwrite edits, or invalidate a translation poll.
type ReadPosition struct {
	Chapter  int     `json:"chapter"`
	Block    string  `json:"block,omitempty"`
	Fraction float64 `json:"fraction,omitempty"`
	Progress float64 `json:"progress"`
	Anchor   string  `json:"anchor,omitempty"`
	Page     int     `json:"page,omitempty"`
}

type ReadingStyle struct {
	Font    string  `json:"font,omitempty"`
	Size    int     `json:"size,omitempty"`
	Leading float64 `json:"leading,omitempty"`
	Measure int     `json:"measure,omitempty"`
	Tone    string  `json:"tone,omitempty"`
}

type ReadingRecord struct {
	Position      ReadPosition   `json:"position"`
	Bookmarks     []ReadPosition `json:"bookmarks"`
	Style         ReadingStyle   `json:"style"`
	Mode          string         `json:"mode,omitempty"`
	ReadView      string         `json:"readView,omitempty"`
	TranslateView string         `json:"translateView,omitempty"`
	Updated       int64          `json:"updated"`
}

var ErrInvalidReading = errors.New("无效的阅读记录")

func (p ReadPosition) valid() bool {
	return p.Chapter > 0 && p.Page >= 0 && p.Progress >= 0 && p.Progress <= 1 && p.Fraction >= 0 && p.Fraction <= 1
}

func (r ReadingRecord) valid() bool {
	if r.Updated <= 0 || !r.Position.valid() {
		return false
	}
	for _, m := range r.Bookmarks {
		if !m.valid() {
			return false
		}
	}
	return true
}

func (s *Store) readingUnlocked(id string) (*ReadingRecord, error) {
	raw, err := os.ReadFile(filepath.Join(s.bookDirUnlocked(id), "reading.json"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var record ReadingRecord
	if err := json.Unmarshal(raw, &record); err != nil {
		return nil, fmt.Errorf("无法读取阅读记录，保留原文件: %w", err)
	}
	// Valid JSON such as null or {} is not a usable record. Do not overwrite
	// it on the next scroll, even if the manuscript can still be opened.
	if !record.valid() {
		return nil, errors.New("阅读记录不完整，保留原文件")
	}
	return &record, nil
}

func (s *Store) ReadingHistory(books []BookProject) (map[string]*ReadingRecord, []string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]*ReadingRecord)
	var warnings []string
	for _, book := range books {
		if err := s.validateBookID(book.ID); err != nil {
			continue
		}
		rec, err := s.readingUnlocked(book.ID)
		if err != nil {
			warnings = append(warnings, book.TitleOrig+" · "+err.Error())
		} else if rec != nil {
			out[book.ID] = rec
		}
	}
	return out, warnings
}

func (s *Store) SaveReading(id, revision string, next ReadingRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	book, err := s.readBookUnlocked(id)
	if err != nil {
		return err
	}
	if book.ParseRevision != revision {
		return ErrConflict
	}
	if !next.valid() || next.Position.Chapter > len(book.Chapters) {
		return ErrInvalidReading
	}
	before, err := s.readingUnlocked(id)
	if err != nil {
		return err
	}
	if before != nil && before.Updated >= next.Updated {
		return nil
	}
	return writeJSONAtomic(filepath.Join(s.bookDirUnlocked(id), "reading.json"), &next)
}
