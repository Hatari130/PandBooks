package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"

	"bookpress/internal/atomicfile"
	"bookpress/internal/localocr"
	"bookpress/internal/storage"
)

func (s *Server) handleOCRLanguages(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	tags, err := localocr.Languages()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"languages": tags})
}

// Render one physical page (or half of a scanned spread) in PDF.js. The page
// bitmap is never stored. Cache recognized boxes so interruption and reparse
// do not require recognizing hundreds of pages a second time.
func (s *Server) handleLocalPage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	book, err := s.store.GetBook(q.Get("bookId"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if book.ParseRevision != q.Get("revision") || s.ocrActive(book.ID) {
		writeErr(w, http.StatusConflict, storage.ErrConflict)
		return
	}
	num, _ := strconv.Atoi(q.Get("page"))
	side, sideErr := strconv.Atoi(q.Get("side"))
	width, _ := strconv.Atoi(q.Get("width"))
	height, _ := strconv.Atoi(q.Get("height"))
	if book.SourceFormat != "pdf" || num < 1 || num > 100000 || sideErr != nil || side < 0 || side > 2 || width < 1 || height < 1 || width > localocr.MaxSide || height > localocr.MaxSide || width*height > localocr.MaxPixels {
		writeErr(w, http.StatusBadRequest, errors.New("扫描页参数无效"))
		return
	}
	dir := s.store.BookDir(book.ID)
	src, err := os.Stat(filepath.Join(dir, "source.pdf"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	// Version the cache by source, render geometry and recognition algorithm.
	key := fmt.Sprintf("v1-%x-%x-%d-%d-%dx%d.json", src.Size(), src.ModTime().UnixNano(), num, side, width, height)
	file := filepath.Join(dir, "ocr-pages", key)
	if r.Method == http.MethodGet {
		var page localocr.Page
		if raw, e := os.ReadFile(file); e == nil && json.Unmarshal(raw, &page) == nil && page.Width == width && page.Height == height && page.Lines != nil {
			writeJSON(w, http.StatusOK, &page)
			return
		}
		writeJSON(w, http.StatusOK, nil)
		return
	}
	if r.Header.Get("Content-Type") != "application/octet-stream" {
		writeErr(w, http.StatusUnsupportedMediaType, errors.New("需要灰度扫描页"))
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, int64(width*height)))
	if err != nil || len(raw) != width*height {
		writeErr(w, http.StatusBadRequest, errors.New("扫描页传输不完整"))
		return
	}
	page, err := localocr.Recognize(r.Context(), raw, width, height, "")
	if err != nil {
		writeErr(w, http.StatusUnprocessableEntity, err)
		return
	}
	// A delete or competing reparse can finish while recognition is running.
	s.bookOps.Lock()
	current, err := s.store.GetBook(book.ID)
	if err == nil && current.ParseRevision != book.ParseRevision {
		err = storage.ErrConflict
	}
	if err == nil && os.MkdirAll(filepath.Dir(file), 0o755) == nil {
		if bytes, e := json.Marshal(page); e == nil {
			_ = atomicfile.WriteBytes(file, bytes)
		}
	}
	s.bookOps.Unlock()
	if err != nil {
		writeErr(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}
