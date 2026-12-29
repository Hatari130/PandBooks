package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"bookpress/internal/catalog"
	"bookpress/internal/storage"
)

// A shelf action identifies one edition. The client cannot send a download
// address, filesystem name, account, cloud OCR option or script.
func (s *Server) handleCatalogImport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if s.baseURL == "" || r.Header.Get("Origin") != s.baseURL || r.Header.Get("X-PandBooks-Action") != "zlibrary-import" {
		writeErr(w, http.StatusForbidden, errors.New("请在阅读器中操作"))
		return
	}
	var req struct {
		Site   string `json:"site"`
		Path   string `json:"path"`
		Format string `json:"format"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF || !slices.Contains(storage.ZLibrarySites(), req.Site) ||
		req.Path == "" || zDetailPath(req.Path, req.Site) != req.Path || (req.Format != "pdf" && req.Format != "epub") {
		writeErr(w, http.StatusBadRequest, errors.New("请选择有书目详情的 PDF 或 EPUB 版本"))
		return
	}
	if s.downloadCatalog == nil {
		writeErr(w, http.StatusServiceUnavailable, catalog.ErrWindow)
		return
	}
	if !s.catalogImport.TryLock() {
		writeErr(w, http.StatusConflict, errors.New("已有一本书正在导入，请稍后再试"))
		return
	}
	defer s.catalogImport.Unlock()
	// The catalog ID is shared by the supported sites. Check before asking
	// the website for a file, including after a restart or changed title slug.
	edition, _ := catalog.ParseDetail(req.Path) // canonical path checked above
	remoteID := edition.Key()
	books, err := s.store.ListBooks()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, errors.New("无法检查书架，请稍后重试"))
		return
	}
	for i := range books {
		if books[i].ZLibraryID == remoteID {
			writeJSON(w, http.StatusOK, map[string]any{"book": books[i], "alreadyImported": true, "needsLocalPdfParse": false})
			return
		}
	}
	id := storage.NewID("bk")
	dir := s.store.BookDir(id)
	if err := os.Mkdir(dir, 0700); err != nil {
		writeErr(w, http.StatusInternalServerError, errors.New("无法在书库内创建临时目录，请检查可用空间和权限"))
		return
	}
	published := false
	defer func() {
		if !published {
			// A cancelled WebView2 transfer may briefly hold the partial file.
			for attempt := 0; attempt < 6; attempt++ {
				if os.RemoveAll(dir) == nil {
					break
				}
				time.Sleep(time.Duration(attempt+1) * 50 * time.Millisecond)
			}
		}
	}()
	temp := filepath.Join(dir, "incoming."+req.Format)
	detail, err := s.downloadCatalog(r.Context(), "https://"+req.Site+req.Path, req.Format, temp)
	if r.Context().Err() != nil {
		return
	}
	if err != nil {
		writeCatalogError(w, err)
		return
	}
	if err := checkCatalogFile(temp, req.Format); err != nil {
		writeCatalogError(w, err)
		return
	}
	title := catalogLabel(detail.Title, 240)
	if title == "" {
		writeCatalogError(w, catalog.ErrPage)
		return
	}
	src := filepath.Join(dir, "source."+req.Format)
	if err := os.Rename(temp, src); err != nil {
		writeErr(w, http.StatusInternalServerError, errors.New("保存文件失败，请检查书库空间并重试"))
		return
	}
	now := time.Now()
	book := &storage.BookProject{
		ID: id, ZLibraryID: remoteID, TitleOrig: title, Author: catalogLabel(detail.Author, 200),
		SourceFileName: "book-" + remoteID + "." + req.Format, SourceFormat: req.Format,
		ExtractMode: "pdf_local", CreatedAt: now, UpdatedAt: now,
	}
	published = s.publishBookSource(w, r, book, src)
}

// Never accept a login page, challenge, error body or a partial transfer
// as a source. Keep archive expansion bounded before invoking the parser.
func checkCatalogFile(path, format string) error {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() < 16 {
		return catalog.ErrInvalidFile
	}
	if info.Size() > catalog.MaxSourceBytes {
		return catalog.ErrTooLarge
	}
	f, err := os.Open(path)
	if err != nil {
		return catalog.ErrInvalidFile
	}
	defer f.Close()
	var header [8]byte
	if _, err := io.ReadFull(f, header[:]); err != nil {
		return catalog.ErrInvalidFile
	}
	if format == "pdf" {
		if !bytes.HasPrefix(header[:], []byte("%PDF-")) {
			return catalog.ErrInvalidFile
		}
		tail := make([]byte, min(info.Size(), 8192))
		if _, err := f.ReadAt(tail, info.Size()-int64(len(tail))); err != nil || !bytes.Contains(tail, []byte("%%EOF")) || !bytes.Contains(tail, []byte("startxref")) {
			return catalog.ErrInvalidFile
		}
		return nil
	}
	if format != "epub" || string(header[:4]) != "PK\x03\x04" {
		return catalog.ErrInvalidFile
	}
	z, err := zip.NewReader(f, info.Size())
	if err != nil || len(z.File) > 30000 {
		return catalog.ErrInvalidFile
	}
	var container, opf bool
	var size uint64
	for _, entry := range z.File {
		if entry.Flags&1 != 0 || entry.UncompressedSize64 > 128<<20 {
			return catalog.ErrInvalidFile
		}
		size += entry.UncompressedSize64
		if size > 900<<20 {
			return catalog.ErrInvalidFile
		}
		if entry.Name == "META-INF/container.xml" {
			container = true
		}
		if strings.HasSuffix(strings.ToLower(entry.Name), ".opf") {
			opf = true
		}
		if entry.Name == "mimetype" {
			rc, err := entry.Open()
			if err != nil {
				return catalog.ErrInvalidFile
			}
			data, err := io.ReadAll(io.LimitReader(rc, 64))
			rc.Close()
			if err != nil || strings.TrimSpace(string(data)) != "application/epub+zip" {
				return catalog.ErrInvalidFile
			}
		}
	}
	if !container || !opf {
		return catalog.ErrInvalidFile
	}
	return nil
}
