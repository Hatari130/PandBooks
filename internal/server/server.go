package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"bookpress/internal/exporter"
	"bookpress/internal/ocr"
	"bookpress/internal/parser"
	"bookpress/internal/storage"
	"bookpress/internal/translator"
)

type ThemeChangeFunc func(isDark bool)

type Server struct {
	store     *storage.Store
	engine    *translator.Engine
	httpSrv   *http.Server
	baseURL   string
	onTheme   ThemeChangeFunc
	ocrMu     sync.Mutex
	ocrCancel map[string]context.CancelFunc
}

func Start(store *storage.Store, engine *translator.Engine, webFS fs.FS, onTheme ThemeChangeFunc) (*Server, error) {
	_ = mime.AddExtensionType(".mjs", "application/javascript; charset=utf-8")
	_ = mime.AddExtensionType(".js", "application/javascript; charset=utf-8")
	_ = mime.AddExtensionType(".css", "text/css; charset=utf-8")
	_ = mime.AddExtensionType(".svg", "image/svg+xml")

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	port := ln.Addr().(*net.TCPAddr).Port

	s := &Server{
		store:     store,
		engine:    engine,
		baseURL:   "http://127.0.0.1:" + strconv.Itoa(port),
		onTheme:   onTheme,
		ocrCancel: make(map[string]context.CancelFunc),
	}
	s.upgradeLegacyEPUBs()

	mux := http.NewServeMux()
	mux.HandleFunc("/api/bootstrap", s.handleBootstrap)
	mux.HandleFunc("/api/settings", s.handleSettings)
	mux.HandleFunc("/api/settings/test", s.handleTestLLM)
	mux.HandleFunc("/api/books/upload", s.handleUploadBook)
	mux.HandleFunc("/api/books/source", s.handleBookSource)
	mux.HandleFunc("/api/books/finalize-parse", s.handleFinalizeParse)
	mux.HandleFunc("/api/books/reparse", s.handleReparseBook)
	mux.HandleFunc("/api/books/start-ocr", s.handleStartOCR)
	mux.HandleFunc("/api/books/detail", s.handleBookDetail)
	mux.HandleFunc("/api/books/update-meta", s.handleUpdateBookMeta)
	mux.HandleFunc("/api/books/delete", s.handleDeleteBook)
	mux.HandleFunc("/api/books/cover", s.handleBookCover)
	mux.HandleFunc("/api/books/img", s.handleBookImg)
	mux.HandleFunc("/api/chapters/get", s.handleGetChapter)
	mux.HandleFunc("/api/blocks/save", s.handleSaveBlock)
	mux.HandleFunc("/api/blocks/retranslate", s.handleRetranslateBlock)
	mux.HandleFunc("/api/glossary/save", s.handleSaveGlossary)
	mux.HandleFunc("/api/glossary/extract", s.handleExtractGlossary)
	mux.HandleFunc("/api/translate/start", s.handleStartTranslate)
	mux.HandleFunc("/api/translate/stop", s.handleStopTranslate)
	mux.HandleFunc("/api/translate/status", s.handleTranslateStatus)
	mux.HandleFunc("/api/qa", s.handleQA)
	mux.HandleFunc("/api/export", s.handleExport)
	mux.HandleFunc("/api/open-exports", s.handleOpenExportsDir)
	mux.HandleFunc("/api/open-url", s.handleOpenURL)
	mux.HandleFunc("/api/storage/info", s.handleStorageInfo)
	mux.HandleFunc("/api/storage/open-dir", s.handleOpenDataDir)
	mux.HandleFunc("/api/storage/pick-dir", s.handlePickDir)
	mux.HandleFunc("/api/storage/migrate", s.handleMigrateDataDir)

	subFS, err := fs.Sub(webFS, "web")
	if err != nil {
		return nil, err
	}
	fileSrv := http.FileServer(http.FS(subFS))
	mux.Handle("/", fileSrv)

	s.httpSrv = &http.Server{Handler: mux}
	go func() {
		_ = s.httpSrv.Serve(ln)
	}()
	return s, nil
}

func (s *Server) BaseURL() string { return s.baseURL }

func (s *Server) Close() {
	s.engine.Stop()
	s.ocrMu.Lock()
	for _, cancel := range s.ocrCancel {
		cancel()
	}
	s.ocrMu.Unlock()
	if s.httpSrv != nil {
		_ = s.httpSrv.Close()
	}
}

// collectExistingTranslations snapshots already-translated blocks keyed by
// trimmed original text so re-parsing a book's TOC never loses user translations.
func (s *Server) collectExistingTranslations(b *storage.BookProject) map[string]storage.Block {
	saved := make(map[string]storage.Block)
	for _, cs := range b.Chapters {
		ch, err := s.store.GetChapter(b.ID, cs.Number)
		if err != nil {
			continue
		}
		for _, blk := range ch.Blocks {
			key := strings.TrimSpace(blk.Orig)
			if key != "" && strings.TrimSpace(blk.Zh) != "" {
				saved[key] = blk
			}
		}
	}
	return saved
}

func applyPreservedTranslations(chapters []storage.Chapter, saved map[string]storage.Block) {
	if len(saved) == 0 {
		return
	}
	for ci := range chapters {
		for bi := range chapters[ci].Blocks {
			blk := &chapters[ci].Blocks[bi]
			if prev, ok := saved[strings.TrimSpace(blk.Orig)]; ok {
				blk.Zh = prev.Zh
				if prev.Status == "edited" || prev.Status == "done" {
					blk.Status = prev.Status
				} else {
					blk.Status = "done"
				}
			}
		}
	}
}

// upgradeLegacyEPUBs automatically re-parses EPUB projects created by older
// parser versions (preserving any existing translated paragraphs) so stale
// empty cover/front-matter chapters disappear immediately on launch.
func (s *Server) upgradeLegacyEPUBs() {
	books, err := s.store.ListBooks()
	if err != nil {
		return
	}
	for i := range books {
		b := &books[i]
		if b.SourceFormat != "epub" || b.ParserVersion >= storage.CurrentEPUBParserVersion {
			continue
		}
		bookDir := s.store.BookDir(b.ID)
		srcPath := filepath.Join(bookDir, "source.epub")
		if _, err := os.Stat(srcPath); err != nil {
			continue
		}
		saved := s.collectExistingTranslations(b)
		meta, chapters, err := parser.ParseEPUBFile(srcPath, bookDir)
		if err != nil || len(chapters) == 0 {
			continue
		}
		applyPreservedTranslations(chapters, saved)
		if meta.Title != "" && b.TitleOrig == "" {
			b.TitleOrig = meta.Title
		}
		if meta.Author != "" && b.Author == "" {
			b.Author = meta.Author
		}
		if meta.Language != "" {
			b.SourceLang = meta.Language
		}
		b.HasCover = b.HasCover || meta.HasCover
		b.ParserVersion = storage.CurrentEPUBParserVersion
		_ = s.store.SaveAllChapters(b, chapters)
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	msg := "未知错误"
	if err != nil {
		msg = err.Error()
	}
	writeJSON(w, code, map[string]any{"error": true, "message": msg})
}

func (s *Server) handleBootstrap(w http.ResponseWriter, _ *http.Request) {
	books, _ := s.store.ListBooks()
	clis := translator.DetectInstalledCLIs()
	st := s.store.GetSettings()
	// If default CLI isn't installed locally, gracefully point to the first installed CLI
	if st.EngineMode == "cli" && st.CLIProvider != "custom" {
		foundSelected := false
		for _, c := range clis {
			if c.Key == st.CLIProvider && c.Installed {
				foundSelected = true
				break
			}
		}
		if !foundSelected {
			st.CLIProvider = translator.PickBestDefaultCLI()
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"settings":   st,
		"presets":    storage.DefaultPresets(),
		"clis":       clis,
		"books":      books,
		"jobStatus":  s.engine.GetStatus(),
		"exportsDir": s.store.ExportsDir(),
		"storage":    s.store.GetStorageInfo(),
	})
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, s.store.GetSettings())
		return
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var st storage.AppSettings
	if err := json.NewDecoder(r.Body).Decode(&st); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.SaveSettings(st); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	saved := s.store.GetSettings()
	if s.onTheme != nil {
		s.onTheme(saved.Theme == "dark")
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "settings": saved})
}

func (s *Server) handleTestLLM(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var st storage.AppSettings
	if err := json.NewDecoder(r.Body).Decode(&st); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	reply, ms, err := translator.TestLLMConnection(ctx, st)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"reply":     reply,
		"latencyMs": ms,
	})
}

func (s *Server) handleUploadBook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	// Stream multipart up to 300 MB
	r.Body = http.MaxBytesReader(w, r.Body, 300*1024*1024)
	mr, err := r.MultipartReader()
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("读取上传表单失败: %w", err))
		return
	}

	bookID := storage.NewID("bk")
	bookDir := s.store.BookDir(bookID)
	if err := os.MkdirAll(bookDir, 0o755); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	extractMode := "pdf_local"
	spreadSplit := false
	var origFilename string
	var savedPath string

	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			_ = os.RemoveAll(bookDir)
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		switch part.FormName() {
		case "extractMode":
			b, _ := io.ReadAll(io.LimitReader(part, 64))
			if strings.TrimSpace(string(b)) == "paddle_ocr" {
				extractMode = "paddle_ocr"
			}
		case "spreadSplit":
			b, _ := io.ReadAll(io.LimitReader(part, 32))
			v := strings.TrimSpace(string(b))
			spreadSplit = (v == "true" || v == "1")
		case "file":
			origFilename = filepath.Base(part.FileName())
			ext := strings.ToLower(filepath.Ext(origFilename))
			if ext != ".pdf" && ext != ".epub" {
				_ = part.Close()
				_ = os.RemoveAll(bookDir)
				writeErr(w, http.StatusBadRequest, errors.New("仅支持上传 .pdf 或 .epub 格式电子书"))
				return
			}
			savedPath = filepath.Join(bookDir, "source"+ext)
			f, err := os.Create(savedPath)
			if err != nil {
				_ = part.Close()
				_ = os.RemoveAll(bookDir)
				writeErr(w, http.StatusInternalServerError, err)
				return
			}
			_, copyErr := io.Copy(f, part)
			_ = f.Close()
			_ = part.Close()
			if copyErr != nil {
				_ = os.RemoveAll(bookDir)
				writeErr(w, http.StatusInternalServerError, copyErr)
				return
			}
		default:
			_ = part.Close()
		}
	}

	if savedPath == "" {
		_ = os.RemoveAll(bookDir)
		writeErr(w, http.StatusBadRequest, errors.New("未收到书籍文件"))
		return
	}

	ext := strings.ToLower(filepath.Ext(origFilename))
	rawTitle := strings.TrimSuffix(origFilename, filepath.Ext(origFilename))
	// Clean common download suffixes like (z-library...)
	if idx := strings.Index(rawTitle, " (z-lib"); idx > 0 {
		rawTitle = strings.TrimSpace(rawTitle[:idx])
	} else if idx := strings.Index(rawTitle, " (Z-Lib"); idx > 0 {
		rawTitle = strings.TrimSpace(rawTitle[:idx])
	}

	now := time.Now()
	book := &storage.BookProject{
		ID:             bookID,
		TitleOrig:      rawTitle,
		SourceFormat:   strings.TrimPrefix(ext, "."),
		SourceFileName: origFilename,
		SpreadSplit:    spreadSplit,
		CreatedAt:      now,
		UpdatedAt:      now,
	}

	if ext == ".epub" {
		book.ExtractMode = "epub"
		book.ParserVersion = storage.CurrentEPUBParserVersion
		meta, chapters, err := parser.ParseEPUBFile(savedPath, bookDir)
		if err != nil {
			_ = os.RemoveAll(bookDir)
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if meta.Title != "" {
			book.TitleOrig = meta.Title
		}
		book.Author = meta.Author
		book.SourceLang = meta.Language
		book.HasCover = meta.HasCover
		if err := s.store.SaveBook(book); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		if err := s.store.SaveAllChapters(book, chapters); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		fresh, _ := s.store.GetBook(bookID)
		writeJSON(w, http.StatusOK, map[string]any{
			"book":               fresh,
			"needsLocalPdfParse": false,
		})
		return
	}

	// PDF path
	if extractMode == "paddle_ocr" {
		book.ExtractMode = "paddle_ocr"
		book.ParseStatus = "ocr_running"
		book.ParseMessage = "正在初始化 PaddleOCR-VL 云端版面识别…"
		if err := s.store.SaveBook(book); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		s.launchOCRBackground(bookID, savedPath)
		writeJSON(w, http.StatusOK, map[string]any{
			"book":               book,
			"needsLocalPdfParse": false,
		})
		return
	}

	// Default: instant offline PDF text-layer extraction in WebView2 via bundled PDF.js
	book.ExtractMode = "pdf_local"
	book.ParseStatus = "parsing_local"
	book.ParseMessage = "正在提取本地 PDF 文本层与目录…"
	if err := s.store.SaveBook(book); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"book":               book,
		"needsLocalPdfParse": true,
	})
}

func (s *Server) launchOCRBackground(bookID, pdfPath string) {
	s.ocrMu.Lock()
	if oldCancel, ok := s.ocrCancel[bookID]; ok {
		oldCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.ocrCancel[bookID] = cancel
	s.ocrMu.Unlock()

	go func() {
		defer func() {
			s.ocrMu.Lock()
			delete(s.ocrCancel, bookID)
			s.ocrMu.Unlock()
		}()

		st := s.store.GetSettings()
		b, err := s.store.GetBook(bookID)
		if err != nil {
			return
		}
		bookDir := s.store.BookDir(bookID)

		chapters, lang, err := ocr.RunPaddleOCRBook(
			ctx,
			pdfPath,
			bookDir,
			st.PaddleToken,
			st.PaddleModel,
			b.OCRJobID,
			b.TitleOrig,
			func(msg string) {
				if cur, err2 := s.store.GetBook(bookID); err2 == nil {
					cur.ParseStatus = "ocr_running"
					cur.ParseMessage = msg
					_ = s.store.SaveBook(cur)
				}
			},
			func(jobID string) {
				if cur, err2 := s.store.GetBook(bookID); err2 == nil {
					cur.OCRJobID = jobID
					_ = s.store.SaveBook(cur)
				}
			},
		)

		cur, err2 := s.store.GetBook(bookID)
		if err2 != nil {
			return
		}
		if err != nil {
			cur.ParseStatus = "error"
			cur.ParseMessage = err.Error()
			_ = s.store.SaveBook(cur)
			return
		}
		if lang != "" {
			cur.SourceLang = lang
		}
		_ = s.store.SaveAllChapters(cur, chapters)
	}()
}

func (s *Server) handleBookSource(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	book, err := s.store.GetBook(id)
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	p := filepath.Join(s.store.BookDir(book.ID), "source."+book.SourceFormat)
	http.ServeFile(w, r, p)
}

func (s *Server) handleFinalizeParse(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 120*1024*1024)
	var req struct {
		BookID       string `json:"bookId"`
		TitleOrig    string `json:"titleOrig"`
		Author       string `json:"author"`
		PageCount    int    `json:"pageCount"`
		CoverDataURL string `json:"coverDataUrl"`
		EmptyScan    bool   `json:"emptyScan"`
		Chapters     []struct {
			TitleOrig string `json:"titleOrig"`
			StartPage int    `json:"startPage"`
			EndPage   int    `json:"endPage"`
			Markdown  string `json:"markdown"`
		} `json:"chapters"`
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
	bookDir := s.store.BookDir(book.ID)

	if strings.HasPrefix(req.CoverDataURL, "data:image/") {
		if comma := strings.Index(req.CoverDataURL, ","); comma > 0 {
			if rawImg, err := base64.StdEncoding.DecodeString(req.CoverDataURL[comma+1:]); err == nil && len(rawImg) > 0 {
				_ = os.WriteFile(filepath.Join(bookDir, "cover.img"), rawImg, 0o644)
				book.HasCover = true
			}
		}
	}

	if req.PageCount > 0 {
		book.PageCount = req.PageCount
	}
	if strings.TrimSpace(req.TitleOrig) != "" && book.TitleOrig == "" {
		book.TitleOrig = strings.TrimSpace(req.TitleOrig)
	}
	if strings.TrimSpace(req.Author) != "" && book.Author == "" {
		book.Author = strings.TrimSpace(req.Author)
	}

	if req.EmptyScan || len(req.Chapters) == 0 {
		book.ParseStatus = "error"
		book.ParseMessage = "未检测到内嵌文字层（该 PDF 为纯图片扫描件）。可点击「使用 PaddleOCR-VL 云端识别」提取版面与插图。"
		_ = s.store.SaveBook(book)
		writeJSON(w, http.StatusOK, map[string]any{"book": book, "emptyScan": true})
		return
	}

	var chapters []storage.Chapter
	var sample strings.Builder
	for idx, c := range req.Chapters {
		blocks := parser.MarkdownToBlocks(c.Markdown, idx+1)
		if len(blocks) == 0 {
			continue
		}
		if sample.Len() < 3000 {
			sample.WriteString(c.Markdown)
		}
		chapters = append(chapters, storage.Chapter{
			Number:    len(chapters) + 1,
			TitleOrig: strings.TrimSpace(c.TitleOrig),
			StartPage: c.StartPage,
			EndPage:   c.EndPage,
			Blocks:    blocks,
		})
	}

	if len(chapters) == 0 {
		book.ParseStatus = "error"
		book.ParseMessage = "未提取到有效正文段落，建议切换至 PaddleOCR-VL 云端识别。"
		_ = s.store.SaveBook(book)
		writeJSON(w, http.StatusOK, map[string]any{"book": book, "emptyScan": true})
		return
	}

	book.SourceLang = parser.DetectLanguage(sample.String())
	if err := s.store.SaveAllChapters(book, chapters); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	fresh, _ := s.store.GetBook(book.ID)
	writeJSON(w, http.StatusOK, map[string]any{"book": fresh})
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
	js := s.engine.GetStatus()
	if js.Running && js.BookID == book.ID {
		s.engine.Stop()
	}

	bookDir := s.store.BookDir(book.ID)
	srcPath := filepath.Join(bookDir, "source."+book.SourceFormat)
	if _, err := os.Stat(srcPath); err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("未找到原始书籍文件，无法重新识别目录"))
		return
	}

	if book.SourceFormat == "epub" {
		saved := s.collectExistingTranslations(book)
		meta, chapters, err := parser.ParseEPUBFile(srcPath, bookDir)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		applyPreservedTranslations(chapters, saved)
		if meta.Title != "" && book.TitleOrig == "" {
			book.TitleOrig = meta.Title
		}
		if meta.Author != "" && book.Author == "" {
			book.Author = meta.Author
		}
		if meta.Language != "" {
			book.SourceLang = meta.Language
		}
		book.HasCover = book.HasCover || meta.HasCover
		book.ParserVersion = storage.CurrentEPUBParserVersion
		if err := s.store.SaveAllChapters(book, chapters); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		fresh, _ := s.store.GetBook(book.ID)
		writeJSON(w, http.StatusOK, map[string]any{
			"book":               fresh,
			"needsLocalPdfParse": false,
		})
		return
	}

	book.ParseStatus = "parsing_local"
	book.ParseMessage = "正在重新识别 PDF 目录与章节结构…"
	_ = s.store.SaveBook(book)
	writeJSON(w, http.StatusOK, map[string]any{
		"book":               book,
		"needsLocalPdfParse": true,
	})
}

func (s *Server) handleStartOCR(w http.ResponseWriter, r *http.Request) {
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
	st := s.store.GetSettings()
	if strings.TrimSpace(st.PaddleToken) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("请先在右上角「设置」中填入 PaddleOCR AI Studio Token"))
		return
	}
	book, err := s.store.GetBook(req.BookID)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	pdfPath := filepath.Join(s.store.BookDir(book.ID), "source.pdf")
	if _, err := os.Stat(pdfPath); err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("未找到源 PDF 文件"))
		return
	}
	book.ExtractMode = "paddle_ocr"
	book.ParseStatus = "ocr_running"
	book.ParseMessage = "正在提交 PaddleOCR-VL 云端版面识别…"
	_ = s.store.SaveBook(book)
	s.launchOCRBackground(book.ID, pdfPath)
	writeJSON(w, http.StatusOK, map[string]any{"book": book})
}

func (s *Server) handleBookDetail(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	book, err := s.store.GetBook(id)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"book":      book,
		"jobStatus": s.engine.GetStatus(),
	})
}

func (s *Server) handleUpdateBookMeta(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		BookID     string `json:"bookId"`
		TitleZh    string `json:"titleZh"`
		TitleOrig  string `json:"titleOrig"`
		Author     string `json:"author"`
		SourceLang string `json:"sourceLang"`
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
	book.TitleZh = strings.TrimSpace(req.TitleZh)
	if strings.TrimSpace(req.TitleOrig) != "" {
		book.TitleOrig = strings.TrimSpace(req.TitleOrig)
	}
	book.Author = strings.TrimSpace(req.Author)
	if req.SourceLang != "" {
		book.SourceLang = req.SourceLang
	}
	if err := s.store.SaveBook(book); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"book": book})
}

func (s *Server) handleDeleteBook(w http.ResponseWriter, r *http.Request) {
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
	js := s.engine.GetStatus()
	if js.Running && js.BookID == req.BookID {
		s.engine.Stop()
	}
	s.ocrMu.Lock()
	if c, ok := s.ocrCancel[req.BookID]; ok {
		c()
	}
	s.ocrMu.Unlock()

	if err := s.store.DeleteBook(req.BookID); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	books, _ := s.store.ListBooks()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "books": books})
}

func (s *Server) handleBookCover(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	p := filepath.Join(s.store.BookDir(id), "cover.img")
	raw, err := os.ReadFile(p)
	if err != nil || len(raw) == 0 {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", http.DetectContentType(raw))
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write(raw)
}

func (s *Server) handleBookImg(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	file := filepath.Base(r.URL.Query().Get("file"))
	if file == "" || file == "." || file == ".." {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	p := filepath.Join(s.store.BookDir(id), "imgs", file)
	http.ServeFile(w, r, p)
}

func (s *Server) handleGetChapter(w http.ResponseWriter, r *http.Request) {
	bookID := r.URL.Query().Get("bookId")
	num, _ := strconv.Atoi(r.URL.Query().Get("num"))
	ch, err := s.store.GetChapter(bookID, num)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"chapter": ch})
}

func (s *Server) handleSaveBlock(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		BookID     string  `json:"bookId"`
		ChapterNum int     `json:"chapterNum"`
		BlockID    string  `json:"blockId"`
		Zh         string  `json:"zh"`
		TitleZh    *string `json:"titleZh,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ch, err := s.store.GetChapter(req.BookID, req.ChapterNum)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var updatedBlock *storage.Block
	if req.TitleZh != nil {
		ch.TitleZh = strings.TrimSpace(*req.TitleZh)
	}
	if req.BlockID != "" {
		for i := range ch.Blocks {
			if ch.Blocks[i].ID == req.BlockID {
				ch.Blocks[i].Zh = strings.TrimSpace(req.Zh)
				if ch.Blocks[i].Zh != "" {
					ch.Blocks[i].Status = "edited"
					ch.Blocks[i].Error = ""
				} else {
					ch.Blocks[i].Status = "pending"
				}
				b := ch.Blocks[i]
				updatedBlock = &b
				break
			}
		}
	}
	book, err := s.store.SaveChapterAndRefreshStats(req.BookID, ch)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"block": updatedBlock, "book": book, "chapter": ch})
}

func (s *Server) handleRetranslateBlock(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		BookID     string `json:"bookId"`
		ChapterNum int    `json:"chapterNum"`
		BlockID    string `json:"blockId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	blk, book, err := s.engine.TranslateSingleBlock(r.Context(), req.BookID, req.ChapterNum, req.BlockID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"block": blk, "book": book})
}

func (s *Server) handleSaveGlossary(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		BookID  string `json:"bookId"`
		RawText string `json:"rawText"`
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
	book.Glossary = translator.ParseGlossaryText(req.RawText)
	if err := s.store.SaveBook(book); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"glossary": book.Glossary,
		"rawText":  translator.FormatGlossaryText(book.Glossary),
		"book":     book,
	})
}

func (s *Server) handleExtractGlossary(w http.ResponseWriter, r *http.Request) {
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
	entries, added, err := s.engine.ExtractGlossaryFromBook(r.Context(), req.BookID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	fresh, _ := s.store.GetBook(req.BookID)
	writeJSON(w, http.StatusOK, map[string]any{
		"glossary": entries,
		"added":    added,
		"rawText":  translator.FormatGlossaryText(entries),
		"book":     fresh,
	})
}

func (s *Server) handleStartTranslate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		BookID     string `json:"bookId"`
		ChapterNum int    `json:"chapterNum"`
		Force      bool   `json:"force"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.engine.StartTranslate(req.BookID, req.ChapterNum, req.Force); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "jobStatus": s.engine.GetStatus()})
}

func (s *Server) handleStopTranslate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	s.engine.Stop()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "jobStatus": s.engine.GetStatus()})
}

func (s *Server) handleTranslateStatus(w http.ResponseWriter, r *http.Request) {
	bookID := r.URL.Query().Get("bookId")
	js := s.engine.GetStatus()
	var book *storage.BookProject
	if bookID != "" {
		book, _ = s.store.GetBook(bookID)
	} else if js.BookID != "" {
		book, _ = s.store.GetBook(js.BookID)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"jobStatus": js,
		"book":      book,
	})
}

func (s *Server) handleQA(w http.ResponseWriter, r *http.Request) {
	bookID := r.URL.Query().Get("bookId")
	rep, err := translator.RunBookQA(s.store, bookID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		BookID string `json:"bookId"`
		Format string `json:"format"` // "epub_zh" | "epub_bi" | "md_zh" | "md_bi"
		Reveal bool   `json:"reveal"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	var data []byte
	var fname string
	var err error

	switch req.Format {
	case "epub_zh":
		data, fname, err = exporter.BuildEPUBBytes(s.store, req.BookID, false)
	case "epub_bi":
		data, fname, err = exporter.BuildEPUBBytes(s.store, req.BookID, true)
	case "md_zh":
		data, fname, err = exporter.BuildMarkdownZip(s.store, req.BookID, false)
	case "md_bi":
		data, fname, err = exporter.BuildMarkdownZip(s.store, req.BookID, true)
	default:
		writeErr(w, http.StatusBadRequest, errors.New("未知导出格式"))
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	outPath := filepath.Join(s.store.ExportsDir(), fname)
	if err := os.WriteFile(outPath, data, 0o644); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	if req.Reveal {
		_ = exec.Command("explorer.exe", "/select,", outPath).Start()
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"fileName": fname,
		"fullPath": outPath,
		"sizeKB":   len(data) / 1024,
	})
}

func (s *Server) handleOpenExportsDir(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	_ = exec.Command("explorer.exe", s.store.ExportsDir()).Start()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleOpenURL(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	u := strings.TrimSpace(req.URL)
	if !strings.HasPrefix(u, "https://aistudio.baidu.com/") {
		writeErr(w, http.StatusBadRequest, errors.New("不支持的外部链接"))
		return
	}
	cmd := exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", u)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000,
	}
	_ = cmd.Start()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleStorageInfo(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"storage": s.store.GetStorageInfo(),
	})
}

func (s *Server) handleOpenDataDir(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	_ = exec.Command("explorer.exe", s.store.RootDir()).Start()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handlePickDir(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	ps := `
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
Add-Type -AssemblyName System.Windows.Forms
$dlg = New-Object System.Windows.Forms.FolderBrowserDialog
$dlg.Description = '选择 PandBooks 书库与导出存储目录（推荐 E 盘等非系统盘）'
$dlg.UseDescriptionForTitle = $true
$dlg.ShowNewFolderButton = $true
if ($dlg.ShowDialog() -eq [System.Windows.Forms.DialogResult]::OK) {
    Write-Output $dlg.SelectedPath
}
`
	cmd := exec.CommandContext(r.Context(), "powershell.exe", "-NoProfile", "-STA", "-Command", ps)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000,
	}
	out, err := cmd.Output()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, fmt.Errorf("打开目录选择器失败: %w", err))
		return
	}
	chosen := strings.TrimSpace(string(out))
	writeJSON(w, http.StatusOK, map[string]any{
		"path":      chosen,
		"cancelled": chosen == "",
	})
}

func (s *Server) handleMigrateDataDir(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if s.engine.IsRunning() {
		writeErr(w, http.StatusConflict, errors.New("当前正在翻译，请先暂停翻译后再迁移存储目录"))
		return
	}
	var req struct {
		TargetDir string `json:"targetDir"`
		Portable  bool   `json:"portable"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	info, err := s.store.MigrateDataDir(req.TargetDir, req.Portable)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	books, _ := s.store.ListBooks()
	writeJSON(w, http.StatusOK, map[string]any{
		"storage":  info,
		"books":    books,
		"settings": s.store.GetSettings(),
	})
}
