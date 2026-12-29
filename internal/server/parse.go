package server

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"bookpress/internal/atomicfile"
	"bookpress/internal/parser"
	"bookpress/internal/storage"
)

// Keep file consumers (including upload, export and plugin handlers) on a
// single data root for their whole operation. Background jobs are checked by
// handleMigrateDataDir while holding the exclusive lock.
func (s *Server) guardStorage(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			// A website opened in another browser or in the catalog view must
			// not be able to read or operate the local library.
			origin, site := r.Header.Get("Origin"), r.Header.Get("Sec-Fetch-Site")
			if s.baseURL != "" && ("http://"+r.Host != s.baseURL ||
				(origin != "" && origin != s.baseURL) || (site != "" && site != "none" && site != "same-origin")) {
				writeErr(w, http.StatusForbidden, errors.New("请通过阅读器访问本机书库"))
				return
			}
			if r.URL.Path == "/api/storage/migrate" {
				if !s.operations.TryLock() {
					writeErr(w, http.StatusConflict, errors.New("书库正在使用，请稍后重试迁移"))
					return
				}
				defer s.operations.Unlock()
			} else {
				if !s.operations.TryRLock() {
					writeErr(w, http.StatusConflict, errors.New("书库正在迁移，请稍后重试"))
					return
				}
				defer s.operations.RUnlock()
			}
			if id := pluginForRoute(r.URL.Path); id != "" {
				use := s.pluginLock(id)
				use.RLock()
				defer use.RUnlock()
				if s.plugins == nil || !s.plugins.IsEnabled(id) {
					writeErr(w, http.StatusForbidden, errors.New("请先在设置里安装并启用此插件"))
					return
				}
			}
			switch r.URL.Path {
			case "/api/books/delete", "/api/books/reparse", "/api/books/finalize-parse", "/api/books/start-ocr", "/api/translate/start":
				s.bookOps.Lock()
				defer s.bookOps.Unlock()
			}
		}
		next.ServeHTTP(w, r)
	})
}

// Interrupted browser parses and OCR jobs have no running worker after restart.
// Keep existing content readable and allow the user to retry explicitly.
func (s *Server) prepareLibrary() {
	books, err := s.store.ListBooks()
	if err != nil {
		log.Printf("读取书库失败: %v", err)
		return
	}
	for i := range books {
		b := &books[i]
		if b.ParseStatus == "parsing_local" || b.ParseStatus == "ocr_running" {
			if _, err := s.parseFailed(b, "上次解析已中断，可重新识别或重试 OCR。"); err != nil {
				log.Printf("恢复解析状态失败: %v", err)
			}
			continue
		}
		if b.SourceFormat == "epub" && b.ParserVersion < storage.CurrentEPUBParserVersion {
			if _, _, err := s.reparseEPUB(b); err != nil {
				log.Printf("升级 EPUB 解析失败，已保留旧稿: %v", err)
			}
		}
	}
}

func (s *Server) parseFailed(book *storage.BookProject, message string) (*storage.BookProject, error) {
	return s.store.UpdateBook(book.ID, func(cur *storage.BookProject) error {
		if cur.ParseRevision != book.ParseRevision {
			return storage.ErrConflict
		}
		cur.ParseStatus, cur.ParseMessage = "error", message
		if len(cur.Chapters) > 0 {
			cur.ParseStatus = "ready"
		}
		return nil
	})
}

func (s *Server) reparseEPUB(book *storage.BookProject) (*storage.BookProject, int, error) {
	dir := s.store.BookDir(book.ID)
	assets, err := os.MkdirTemp(dir, ".pandbooks-epub-")
	if err != nil {
		return nil, 0, err
	}
	defer os.RemoveAll(assets)
	meta, chapters, err := parser.ParseEPUBFile(filepath.Join(dir, "source.epub"), assets)
	if err != nil {
		return nil, 0, err
	}
	return s.publishParse(book, chapters, assets, func(b *storage.BookProject) {
		if b.TitleOrig == "" {
			b.TitleOrig = meta.Title
		}
		if b.Author == "" {
			b.Author = meta.Author
		}
		if meta.Language != "" {
			b.SourceLang = meta.Language
		}
		b.HasCover = b.HasCover || meta.HasCover
		b.ParserVersion = storage.CurrentEPUBParserVersion
	})
}

func (s *Server) handleReparseBook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		BookID string `json:"bookId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	book, err := s.store.GetBook(req.BookID)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if _, err := os.Stat(filepath.Join(s.store.BookDir(book.ID), "source."+book.SourceFormat)); err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("未找到原始书籍文件，无法重新识别目录"))
		return
	}
	if s.ocrActive(book.ID) {
		writeErr(w, http.StatusConflict, errors.New("请等待当前 OCR 完成"))
		return
	}
	if err := s.engine.StopBook(r.Context(), book.ID); err != nil {
		writeErr(w, http.StatusConflict, err)
		return
	}
	unmatched := 0
	if book.SourceFormat == "epub" {
		book, unmatched, err = s.reparseEPUB(book)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	}
	// PDF extraction runs in the WebView. Never persist an intermediate
	// "parsing" state over the last readable manuscript.
	writeJSON(w, http.StatusOK, map[string]any{"book": book, "needsLocalPdfParse": book.SourceFormat == "pdf", "unmatched": unmatched})
}

type pdfRequest struct {
	BookID        string  `json:"bookId"`
	ParseRevision *string `json:"parseRevision"`
	TitleOrig     string  `json:"titleOrig"`
	Author        string  `json:"author"`
	PageCount     int     `json:"pageCount"`
	OCRPages      int     `json:"ocrPages"`
	ForceScan     bool    `json:"forceScan"`
	PageLayout    string  `json:"pageLayout"`
	UnreadPages   []int   `json:"unreadPages"`
	CoverDataURL  string  `json:"coverDataUrl"`
	EmptyScan     bool    `json:"emptyScan"`
	Failure       string  `json:"failure"`
	Chapters      []struct {
		TitleOrig  string `json:"titleOrig"`
		StartPage  int    `json:"startPage"`
		EndPage    int    `json:"endPage"`
		Markdown   string `json:"markdown"`
		Paragraphs []struct {
			Text    string               `json:"text"`
			Kind    string               `json:"kind"`
			Page    int                  `json:"page"`
			EndPage int                  `json:"endPage"`
			Rects   []storage.SourceRect `json:"rects"`
		} `json:"paragraphs"`
	} `json:"chapters"`
}

// Cover rendering is optional. A malformed thumbnail should not discard text.
func (p *pdfRequest) cover() []byte {
	header, encoded, ok := strings.Cut(p.CoverDataURL, ",")
	if !ok || !strings.HasPrefix(header, "data:image/") || !strings.HasSuffix(header, ";base64") {
		return nil
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil
	}
	return raw
}

func (p *pdfRequest) content() ([]storage.Chapter, string) {
	var chapters []storage.Chapter
	var sample strings.Builder
	textFound := false
	for _, item := range p.Chapters {
		var blocks []storage.Block
		if len(item.Paragraphs) > 0 {
			for _, para := range item.Paragraphs {
				line := strings.TrimSpace(para.Text)
				if line == "" {
					continue
				}
				blk := storage.Block{Type: "paragraph", Orig: line, SourcePage: para.Page, SourceEnd: para.EndPage}
				for _, rect := range para.Rects {
					if rect.Page >= para.Page && rect.Page <= para.EndPage &&
						0 <= rect.Left && rect.Left < rect.Right && rect.Right <= 10000 &&
						0 <= rect.Top && rect.Top < rect.Bottom && rect.Bottom <= 10000 {
						blk.SourceRects = append(blk.SourceRects, rect)
					}
				}
				switch para.Kind {
				case "heading":
					blk.Type, blk.Level = "heading", 2
				case "footnote", "blockquote":
					blk.Type = para.Kind
				}
				blocks = append(blocks, blk)
				if sample.Len() < 6000 {
					sample.WriteString(line)
				}
			}
		} else {
			blocks = parser.MarkdownToBlocks(item.Markdown, len(chapters)+1)
		}
		if len(blocks) == 0 {
			continue
		}
		for _, blk := range blocks {
			if storage.IsTranslatableBlock(blk) {
				textFound = true
				break
			}
		}
		if sample.Len() < 3000 {
			sample.WriteString(item.Markdown)
		}
		chapters = append(chapters, storage.Chapter{Number: len(chapters) + 1, TitleOrig: strings.TrimSpace(item.TitleOrig), StartPage: item.StartPage, EndPage: item.EndPage, Blocks: blocks})
	}
	if !textFound {
		return nil, ""
	}
	return chapters, parser.DetectLanguage(sample.String())
}

func (s *Server) handleFinalizeParse(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 120*1024*1024)
	var req pdfRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	book, err := s.store.GetBook(req.BookID)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if book.SourceFormat != "pdf" {
		writeErr(w, http.StatusBadRequest, errors.New("仅 PDF 使用本地解析接口"))
		return
	}
	if s.ocrActive(book.ID) || (req.ParseRevision != nil && *req.ParseRevision != book.ParseRevision) {
		writeErr(w, http.StatusConflict, storage.ErrConflict)
		return
	}
	chapters, lang := req.content()
	if req.EmptyScan || len(chapters) == 0 || req.Failure != "" {
		msg := "未提取到有效正文，可重试本机扫描识别或选择云端 OCR。"
		if req.EmptyScan {
			msg = "没有识别出可阅读的文字，请检查扫描清晰度和系统识别语言。"
		}
		if req.Failure != "" {
			msg = req.Failure
		}
		if len(book.Chapters) > 0 {
			writeErr(w, http.StatusUnprocessableEntity, fmt.Errorf("%s 已保留上次的章节和校订。", msg))
			return
		}
		// A first-time scan may still have a usable thumbnail and page count.
		// Never replace an existing cover with a failed extraction.
		cover := req.cover()
		coverPath := filepath.Join(s.store.BookDir(book.ID), "cover.img")
		book, err = s.store.UpdateBook(book.ID, func(cur *storage.BookProject) error {
			if len(cur.Chapters) > 0 || cur.ParseRevision != book.ParseRevision {
				return storage.ErrConflict
			}
			if !cur.HasCover && len(cover) > 0 {
				if err := atomicfile.WriteBytes(coverPath, cover); err != nil {
					return err
				}
				cur.HasCover = true
			}
			cur.ParseStatus, cur.ParseMessage = "error", msg
			if req.PageCount > 0 {
				cur.PageCount = req.PageCount
			}
			return nil
		})
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"book": book, "emptyScan": true})
		return
	}

	assets := ""
	if raw := req.cover(); len(raw) > 0 {
		assets, err = os.MkdirTemp(s.store.BookDir(book.ID), ".pandbooks-cover-")
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		defer os.RemoveAll(assets)
		if err := atomicfile.WriteBytes(filepath.Join(assets, "cover.img"), raw); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
	}
	if err := s.engine.StopBook(r.Context(), book.ID); err != nil {
		writeErr(w, http.StatusConflict, err)
		return
	}
	fresh, unmatched, err := s.publishParse(book, chapters, assets, func(cur *storage.BookProject) {
		if req.PageCount > 0 {
			cur.PageCount = req.PageCount
		}
		if cur.TitleOrig == "" {
			cur.TitleOrig = strings.TrimSpace(req.TitleOrig)
		}
		if cur.Author == "" {
			cur.Author = strings.TrimSpace(req.Author)
		}
		cur.HasCover = cur.HasCover || assets != ""
		cur.SourceLang, cur.ExtractMode = lang, "pdf_local"
		cur.OCRPages, cur.UnreadPages = req.OCRPages, req.UnreadPages
		cur.ForceScan = req.ForceScan
		switch req.PageLayout {
		case "auto", "single", "spread":
			cur.SinglePage = req.PageLayout == "single"
			cur.SpreadSplit = req.PageLayout == "spread"
		}
		if req.OCRPages > 0 {
			cur.ExtractMode = "scan_local"
		}
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"book": fresh, "unmatched": unmatched})
}
