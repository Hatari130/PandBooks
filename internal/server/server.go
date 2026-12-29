package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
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

	"bookpress/internal/atomicfile"
	"bookpress/internal/brand"
	"bookpress/internal/catalog"
	"bookpress/internal/exporter"
	"bookpress/internal/parser"
	"bookpress/internal/plugins"
	"bookpress/internal/storage"
	"bookpress/internal/translator"
)

type ThemeChangeFunc func(isDark bool)

type Option func(*Server)

// WithCatalogWindow is installed only by the native shell, before serving.
func WithCatalogWindow(open func(string) error, read catalog.ReadFunc, resolve catalog.ResolveFunc) Option {
	return func(s *Server) { s.openCatalog, s.readCatalog, s.resolveCatalog = open, read, resolve }
}

// WithCatalogClose lets a plugin transition release the native controller
// on its UI thread without deleting the user's separate browser profile.
func WithCatalogClose(closeWindow func() error) Option {
	return func(s *Server) { s.closeCatalog = closeWindow }
}

func WithCatalogAccounts(accounts func() []string) Option {
	return func(s *Server) { s.catalogAccounts = accounts }
}

func WithCatalogImport(download catalog.DownloadFunc) Option {
	return func(s *Server) { s.downloadCatalog = download }
}

type Server struct {
	store           *storage.Store
	engine          *translator.Engine
	plugins         *plugins.Manager
	pluginUse       sync.RWMutex
	catalogUse      sync.RWMutex
	closeCatalog    func() error
	httpSrv         *http.Server
	stopRequests    context.CancelFunc
	baseURL         string
	onTheme         ThemeChangeFunc
	openCatalog     func(string) error
	readCatalog     catalog.ReadFunc
	resolveCatalog  catalog.ResolveFunc
	catalogAccounts func() []string
	downloadCatalog catalog.DownloadFunc
	catalogImport   sync.Mutex
	ocrMu           sync.Mutex
	ocrJobs         map[string]*ocrJob
	operations      sync.RWMutex
	bookOps         sync.Mutex
}

func Start(store *storage.Store, engine *translator.Engine, webFS fs.FS, onTheme ThemeChangeFunc, options ...Option) (*Server, error) {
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
		store:   store,
		engine:  engine,
		plugins: plugins.NewManager(store),
		baseURL: "http://127.0.0.1:" + strconv.Itoa(port),
		onTheme: onTheme,
		ocrJobs: make(map[string]*ocrJob),
	}
	for _, opt := range options {
		opt(s)
	}
	s.prepareLibrary()

	mux := http.NewServeMux()
	mux.HandleFunc("/api/bootstrap", s.handleBootstrap)
	mux.HandleFunc("/api/agents/scan", s.handleAgentsScan)
	mux.HandleFunc("/api/settings", s.handleSettings)
	mux.HandleFunc("/api/settings/test", s.handleTestLLM)
	mux.HandleFunc("/api/settings/models", s.handleFetchAPIModels)
	mux.HandleFunc("/api/books/upload", s.handleUploadBook)
	mux.HandleFunc("/api/books/source", s.handleBookSource)
	mux.HandleFunc("/api/books/finalize-parse", s.handleFinalizeParse)
	mux.HandleFunc("/api/books/reparse", s.handleReparseBook)
	mux.HandleFunc("/api/books/start-ocr", s.handleStartOCR)
	mux.HandleFunc("/api/ocr/languages", s.handleOCRLanguages)
	mux.HandleFunc("/api/ocr/page", s.handleLocalPage)
	mux.HandleFunc("/api/reader/record", s.handleReading)
	mux.HandleFunc("/api/reader/search", s.handleReaderSearch)
	mux.HandleFunc("/api/reader/correct", s.handleCorrectSource)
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
	mux.HandleFunc("/api/translate/selection", s.handleTranslateSelection)
	mux.HandleFunc("/api/translate/start", s.handleStartTranslate)
	mux.HandleFunc("/api/translate/stop", s.handleStopTranslate)
	mux.HandleFunc("/api/translate/status", s.handleTranslateStatus)
	mux.HandleFunc("/api/qa", s.handleQA)
	mux.HandleFunc("/api/export", s.handleExport)
	mux.HandleFunc("/api/open-exports", s.handleOpenExportsDir)
	mux.HandleFunc("/api/open-url", s.handleOpenURL)
	mux.HandleFunc("/api/zlibrary/search", s.catalogHandler(zHTTPClient(nil)))
	mux.HandleFunc("/api/zlibrary/import", s.handleCatalogImport)
	mux.HandleFunc("/api/storage/info", s.handleStorageInfo)
	mux.HandleFunc("/api/storage/cache", s.handleCachePlan)
	mux.HandleFunc("/api/storage/open-dir", s.handleOpenDataDir)
	mux.HandleFunc("/api/storage/pick-dir", s.handlePickDir)
	mux.HandleFunc("/api/storage/migrate", s.handleMigrateDataDir)
	mux.HandleFunc("/api/plugins", s.handlePluginsList)
	mux.HandleFunc("/api/plugins/toggle", s.handlePluginChange)
	mux.HandleFunc("/api/plugins/install", s.handlePluginChange)
	mux.HandleFunc("/api/plugins/uninstall", s.handlePluginChange)
	mux.HandleFunc("/api/plugins/runtime/", s.handlePluginModule)
	mux.HandleFunc("/api/plugins/open-dir", s.handleOpenPluginsDir)
	mux.HandleFunc("/api/plugins/ai-assistant/history", s.handleAssistantHistory)
	mux.HandleFunc("/api/plugins/ai-assistant/clear", s.handleAssistantClear)
	mux.HandleFunc("/api/plugins/ai-assistant/ask", s.handleAssistantAsk)
	mux.HandleFunc("/api/plugins/vocab/list", s.handleVocabList)
	mux.HandleFunc("/api/plugins/vocab/add", s.handleVocabAdd)
	mux.HandleFunc("/api/plugins/vocab/master", s.handleVocabMaster)
	mux.HandleFunc("/api/plugins/vocab/delete", s.handleVocabDelete)
	mux.HandleFunc("/api/plugins/vocab/export", s.handleVocabExport)

	subFS, err := fs.Sub(webFS, "web")
	if err != nil {
		return nil, err
	}
	fileSrv := http.FileServer(http.FS(subFS))
	mux.Handle("/", fileSrv)

	requests, stopRequests := context.WithCancel(context.Background())
	s.stopRequests = stopRequests
	s.httpSrv = &http.Server{
		Handler:           http.NewCrossOriginProtection().Handler(s.guardStorage(mux)),
		ReadHeaderTimeout: 10 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return requests },
	}
	go func() {
		_ = s.httpSrv.Serve(ln)
	}()
	return s, nil
}

func (s *Server) BaseURL() string { return s.baseURL }

func (s *Server) Close() {
	// Let active companion and connection-test handlers reap their CLI job
	// and temporary files before the desktop process exits.
	if s.stopRequests != nil {
		s.stopRequests()
	}
	if s.httpSrv != nil {
		drain, done := context.WithTimeout(context.Background(), 3*time.Second)
		if err := s.httpSrv.Shutdown(drain); err != nil {
			_ = s.httpSrv.Close()
		}
		done()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var jobs []*ocrJob
	s.ocrMu.Lock()
	for _, job := range s.ocrJobs {
		job.cancel()
		jobs = append(jobs, job)
	}
	s.ocrMu.Unlock()
	if err := s.engine.StopBook(ctx, ""); err != nil {
		log.Printf("等待翻译任务结束: %v", err)
	}
	for _, job := range jobs {
		select {
		case <-job.done:
		case <-ctx.Done():
			log.Printf("等待 OCR 任务结束: %v", ctx.Err())
			return
		}
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	if errors.Is(err, storage.ErrConflict) {
		code = http.StatusConflict
	}
	if code == http.StatusInternalServerError && errors.Is(err, os.ErrNotExist) {
		code = http.StatusNotFound
	}
	msg := "未知错误"
	if err != nil {
		msg = err.Error()
	}
	writeJSON(w, code, map[string]any{"error": true, "message": msg})
}

func (s *Server) handleBootstrap(w http.ResponseWriter, r *http.Request) {
	books, warnings, err := s.store.Library()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	var info *storage.StorageInfo
	if r.URL.Query().Get("light") != "1" {
		current := s.store.GetStorageInfo()
		info = &current
	}
	clis := translator.DetectInstalledCLIs()
	st := s.store.GetSettings()
	reading, readWarnings := s.store.ReadingHistory(books)
	out := map[string]any{
		"reading":         reading,
		"readingWarnings": readWarnings,
		"settings":        st.ForUI(),
		"presets":         storage.DefaultPresets(),
		"clis":            clis,
		"connection":      connectionInfo(st),
		"libraryWarnings": warnings,
		"books":           books,
		"jobStatus":       s.engine.GetStatus(),
		"exportsDir":      s.store.ExportsDir(),
		"storage":         info,
	}
	s.addPluginState(out)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, s.store.GetSettings().ForUI())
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
	// The plugin switch is persisted by its own endpoint. A settings drawer
	// opened earlier must not restore a stale copy of the plugin list.
	if err := s.store.UpdateSettings(func(cur *storage.AppSettings) {
		st.DisabledPlugins = cur.DisabledPlugins
		*cur = st
	}); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	saved := s.store.GetSettings()
	if s.onTheme != nil {
		s.onTheme(saved.Theme == "dark")
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "settings": saved.ForUI(), "connection": connectionInfo(saved)})
}

func (s *Server) handleAgentsScan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	scan := translator.ScanLocalModels
	if r.URL.Query().Get("programs") == "1" {
		scan = translator.DetectInstalledCLIs
	}
	clis := scan()
	writeJSON(w, http.StatusOK, map[string]any{"clis": clis, "connection": connectionInfo(s.store.GetSettings())})
}

func (s *Server) handleFetchAPIModels(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req storage.AppSettings
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("接口设置格式不正确"))
		return
	}
	if err := req.ResolveAPIKey(s.store.GetSettings()); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if p, _ := storage.Provider(req.Provider); p.TranslationOnly || req.Provider == "claude" || req.Provider == "azure-openai" {
		writeErr(w, http.StatusBadRequest, errors.New("此服务不支持通用模型列表"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	models, err := translator.FetchAPIModels(ctx, req.BaseURL, req.APIKey)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": models})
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
	if st.EngineMode == "api" {
		if err := st.ResolveAPIKey(s.store.GetSettings()); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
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
		"channel":   plugins.ChatChannel(st),
	})
}

func (s *Server) handleUploadBook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	// Stream multipart up to 300 MB
	r.Body = http.MaxBytesReader(w, r.Body, catalog.MaxSourceBytes)
	mr, err := r.MultipartReader()
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("读取上传表单失败: %w", err))
		return
	}

	bookID := storage.NewID("bk")
	bookDir := s.store.BookDir(bookID)
	if err := os.Mkdir(bookDir, 0o755); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	published := false
	defer func() {
		if !published {
			_ = os.RemoveAll(bookDir)
		}
	}()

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
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		switch part.FormName() {
		case "extractMode":
			b, _ := io.ReadAll(io.LimitReader(part, 64))
			if strings.TrimSpace(string(b)) == "paddle_ocr" {
				extractMode = "paddle_ocr"
			} else if strings.TrimSpace(string(b)) == "scan_local" {
				extractMode = "scan_local"
			}
		case "spreadSplit":
			b, _ := io.ReadAll(io.LimitReader(part, 32))
			v := strings.TrimSpace(string(b))
			spreadSplit = (v == "true" || v == "1")
		case "file":
			if savedPath != "" {
				writeErr(w, http.StatusBadRequest, errors.New("每次只能上传一本书"))
				return
			}
			origFilename = filepath.Base(part.FileName())
			ext := strings.ToLower(filepath.Ext(origFilename))
			if ext != ".pdf" && ext != ".epub" {
				_ = part.Close()
				writeErr(w, http.StatusBadRequest, errors.New("仅支持上传 .pdf 或 .epub 格式电子书"))
				return
			}
			savedPath = filepath.Join(bookDir, "source"+ext)
			f, err := os.Create(savedPath)
			if err != nil {
				_ = part.Close()
				writeErr(w, http.StatusInternalServerError, err)
				return
			}
			_, copyErr := io.Copy(f, part)
			copyErr = errors.Join(copyErr, f.Close())
			_ = part.Close()
			if copyErr != nil {
				writeErr(w, http.StatusInternalServerError, copyErr)
				return
			}
		default:
			_ = part.Close()
		}
	}

	if savedPath == "" {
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

	book.ExtractMode = extractMode
	published = s.publishBookSource(w, r, book, savedPath)
}

// The same publication boundary is used by local uploads and one-book
// imports. The caller owns the unpublished directory until this returns true.
func (s *Server) publishBookSource(w http.ResponseWriter, r *http.Request, book *storage.BookProject, savedPath string) bool {
	if r.Context().Err() != nil {
		return false
	}
	var saveErr error
	switch {
	case book.SourceFormat == "epub":
		book.ExtractMode = "epub"
		book.ParserVersion = storage.CurrentEPUBParserVersion
		meta, chapters, err := parser.ParseEPUBFile(savedPath, filepath.Dir(savedPath))
		if err != nil || len(chapters) == 0 {
			if book.ZLibraryID != "" {
				err = catalog.ErrInvalidFile
			} else if err == nil {
				err = errors.New("EPUB 中没有可读取的章节")
			}
			writeErr(w, http.StatusBadRequest, err)
			return false
		}
		if meta.Title != "" {
			book.TitleOrig = meta.Title
		}
		if meta.Author != "" {
			book.Author = meta.Author
		}
		book.SourceLang, book.HasCover = meta.Language, meta.HasCover
		if r.Context().Err() != nil {
			return false
		}
		saveErr = s.store.SaveAllChapters(book, chapters)
	case book.ExtractMode == "paddle_ocr":
		book.ParseStatus = "ocr_running"
		book.ParseMessage = "正在初始化 PaddleOCR-VL 云端版面识别…"
		saveErr = s.store.SaveBook(book)
	default:
		book.ForceScan = book.ExtractMode == "scan_local"
		book.ParseStatus = "parsing_local"
		book.ParseMessage = "正在提取本地 PDF 文本层与目录…"
		saveErr = s.store.SaveBook(book)
	}
	if saveErr != nil {
		writeErr(w, http.StatusInternalServerError, saveErr)
		return false
	}
	if book.ExtractMode == "paddle_ocr" {
		s.launchOCRBackground(book, savedPath)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"book":               book,
		"needsLocalPdfParse": book.ParseStatus == "parsing_local",
	})
	return true
}

func (s *Server) handleBookSource(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	book, err := s.store.GetBook(id)
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	p := filepath.Join(s.store.BookDir(book.ID), "source."+book.SourceFormat)
	protectBookAsset(w)
	http.ServeFile(w, r, p)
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
		BookID     string  `json:"bookId"`
		TitleZh    *string `json:"titleZh"`
		TitleOrig  *string `json:"titleOrig"`
		Author     *string `json:"author"`
		SourceLang *string `json:"sourceLang"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	book, err := s.store.UpdateBook(req.BookID, func(book *storage.BookProject) error {
		if req.TitleZh != nil {
			book.TitleZh = strings.TrimSpace(*req.TitleZh)
		}
		if req.TitleOrig != nil && strings.TrimSpace(*req.TitleOrig) != "" {
			book.TitleOrig = strings.TrimSpace(*req.TitleOrig)
		}
		if req.Author != nil {
			book.Author = strings.TrimSpace(*req.Author)
		}
		if req.SourceLang != nil && *req.SourceLang != "" {
			book.SourceLang = *req.SourceLang
		}
		return nil
	})
	if err != nil {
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
		BookID    string `json:"bookId"`
		ClearChat bool   `json:"clearChat"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	// Only remove a thread when the reader confirmed that scope in the UI.
	// Older clients did not mention chat history in their delete dialog.
	if req.ClearChat {
		book, err := s.store.GetBook(req.BookID)
		if err != nil || book.ID != req.BookID {
			writeErr(w, http.StatusNotFound, errors.New("找不到要移除的书籍"))
			return
		}
	}
	if err := s.engine.StopBook(r.Context(), req.BookID); err != nil {
		writeErr(w, http.StatusConflict, err)
		return
	}
	if err := s.stopOCR(r.Context(), req.BookID); err != nil {
		writeErr(w, http.StatusConflict, err)
		return
	}
	if err := s.store.DeleteBook(req.BookID); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	var warning string
	if req.ClearChat {
		if err := s.plugins.Chat.Clear(req.BookID); err != nil {
			warning = "书籍已移除，但未能清除本书的本地伴读记录"
		}
	}
	books, _ := s.store.ListBooks()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "books": books, "warning": warning})
}

// Treat book assets as untrusted content even if opened as a document.
func protectBookAsset(w http.ResponseWriter) {
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
}

func (s *Server) handleBookCover(w http.ResponseWriter, r *http.Request) {
	protectBookAsset(w)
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
	protectBookAsset(w)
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
		BookID        string  `json:"bookId"`
		ChapterNum    int     `json:"chapterNum"`
		BlockID       string  `json:"blockId"`
		Zh            string  `json:"zh"`
		TitleZh       *string `json:"titleZh,omitempty"`
		ParseRevision *string `json:"parseRevision,omitempty"`
		Original      *string `json:"original,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.BlockID == "" && req.TitleZh == nil {
		writeErr(w, http.StatusBadRequest, errors.New("未指定要保存的段落或章节标题"))
		return
	}
	var updatedBlock *storage.Block
	var ch *storage.Chapter
	book, err := s.store.UpdateChapter(req.BookID, req.ChapterNum, func(cur *storage.Chapter, b *storage.BookProject) error {
		if req.ParseRevision != nil && *req.ParseRevision != b.ParseRevision {
			return storage.ErrConflict
		}
		ch = cur
		if req.TitleZh != nil {
			ch.TitleZh = strings.TrimSpace(*req.TitleZh)
			ch.TitleEdited = ch.TitleZh != ""
		}
		if req.BlockID == "" {
			return nil
		}
		for i := range ch.Blocks {
			blk := &ch.Blocks[i]
			if blk.ID != req.BlockID {
				continue
			}
			if req.Original != nil && blk.Orig != *req.Original {
				return storage.ErrConflict
			}
			blk.Zh, blk.Status, blk.Error = strings.TrimSpace(req.Zh), "edited", ""
			if blk.Zh == "" {
				blk.Status = "pending"
			}
			updatedBlock = blk
			return nil
		}
		return fmt.Errorf("段落不存在: %w", os.ErrNotExist)
	})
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
		BookID        string  `json:"bookId"`
		ChapterNum    int     `json:"chapterNum"`
		BlockID       string  `json:"blockId"`
		ParseRevision *string `json:"parseRevision,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	blk, book, err := s.engine.TranslateSingleBlock(r.Context(), req.BookID, req.ChapterNum, req.BlockID, req.ParseRevision)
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
		BookID      string   `json:"bookId"`
		RawText     string   `json:"rawText"`
		BaseSources []string `json:"baseSources,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	edited := translator.ParseGlossaryText(req.RawText)
	book, err := s.store.UpdateBook(req.BookID, func(cur *storage.BookProject) error {
		previous := cur.Glossary
		cur.Glossary = edited
		// Keep terms discovered while the glossary editor was open. A user
		// may still explicitly remove any terms from the original list.
		if req.BaseSources != nil {
			seen := make(map[string]bool, len(req.BaseSources))
			for _, key := range req.BaseSources {
				seen[strings.ToLower(strings.TrimSpace(key))] = true
			}
			var extra []storage.GlossaryEntry
			for _, g := range previous {
				if !seen[strings.ToLower(strings.TrimSpace(g.Source))] {
					extra = append(extra, g)
				}
			}
			cur.MergeGlossary(extra)
		}
		return nil
	})
	if err != nil {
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
		BookID        string  `json:"bookId"`
		ChapterNum    int     `json:"chapterNum"`
		Force         bool    `json:"force"`
		FailedOnly    bool    `json:"failedOnly"`
		ParseRevision *string `json:"parseRevision,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	options := translator.JobOptions{Force: req.Force, FailedOnly: req.FailedOnly}
	if err := s.engine.StartJob(req.BookID, req.ChapterNum, options, req.ParseRevision); err != nil {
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
	if bookID == "" {
		bookID = js.BookID
	}
	if bookID != "" {
		var err error
		book, err = s.store.GetBookIfChanged(bookID, r.URL.Query().Get("since"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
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

	var outPath string
	var size int64
	var err error
	switch req.Format {
	case "epub_orig", "md_orig":
		outPath, size, err = exporter.ExportOriginalFile(s.store, req.BookID, req.Format == "md_orig")
	case "epub_zh", "epub_bi", "md_zh", "md_bi":
		outPath, size, err = exporter.ExportFile(s.store, req.BookID, strings.HasSuffix(req.Format, "_bi"), strings.HasPrefix(req.Format, "md_"))
	default:
		writeErr(w, http.StatusBadRequest, errors.New("未知导出格式"))
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	fname := filepath.Base(outPath)
	if req.Reveal {
		_ = exec.Command("explorer.exe", "/select,", outPath).Start()
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"fileName": fname,
		"fullPath": outPath,
		"sizeKB":   size / 1024,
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
	allowed := strings.HasPrefix(u, "https://aistudio.baidu.com/")
	for _, p := range storage.DefaultPresets() {
		if p.Guide != "" && u == p.Guide {
			allowed = true
			break
		}
	}
	if !allowed {
		writeErr(w, http.StatusBadRequest, errors.New("不支持的外部链接"))
		return
	}
	cmd := exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", u)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000,
	}
	if err := cmd.Start(); err != nil {
		writeErr(w, http.StatusInternalServerError, errors.New("系统未能打开链接"))
		return
	}
	go cmd.Wait()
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
$dlg.Description = '选择` + brand.Name + `书库与导出存储目录（推荐 E 盘等非系统盘）'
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
	if s.engine.IsRunning() || s.ocrActive("") {
		writeErr(w, http.StatusConflict, errors.New("请先暂停翻译并等待 OCR 完成后再迁移存储目录"))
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
		"settings": s.store.GetSettings().ForUI(),
	})
}

/* ==================== Plugin System & Built-in Plugins ==================== */

func (s *Server) handleOpenPluginsDir(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	_ = exec.Command("explorer.exe", s.store.PluginsDir()).Start()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAssistantHistory(w http.ResponseWriter, r *http.Request) {
	bookID := r.URL.Query().Get("bookId")
	messages, err := s.plugins.Chat.History(bookID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"messages": messages,
	})
}

func (s *Server) handleAssistantClear(w http.ResponseWriter, r *http.Request) {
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
	if err := s.plugins.Chat.Clear(req.BookID); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAssistantAsk(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !s.plugins.IsEnabled(plugins.PluginAIAssistant) {
		writeErr(w, http.StatusForbidden, errors.New("AI 伴读助手插件未启用"))
		return
	}
	var req plugins.AskRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	flusher, _ := w.(http.Flusher)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	emit := func(payload map[string]any) {
		raw, err := json.Marshal(payload)
		if err != nil {
			return
		}
		if _, err := fmt.Fprintf(w, "data: %s\n\n", raw); err != nil {
			cancel()
			return
		}
		if flusher != nil {
			flusher.Flush()
		}
	}

	msg, err := s.plugins.Chat.Ask(ctx, req, func(accum string) {
		emit(map[string]any{"accum": accum})
	})
	if err != nil {
		emit(map[string]any{"error": err.Error()})
		return
	}
	emit(map[string]any{"done": true, "message": msg})
}

func (s *Server) handleVocabList(w http.ResponseWriter, r *http.Request) {
	bookID := r.URL.Query().Get("bookId")
	items, err := s.plugins.Vocab.List(bookID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":      items,
		"totalCount": s.plugins.Vocab.Count(),
	})
}

func (s *Server) handleVocabAdd(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !s.plugins.IsEnabled(plugins.PluginVocabBook) {
		writeErr(w, http.StatusForbidden, errors.New("生词本插件未启用"))
		return
	}
	var req plugins.AddVocabRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	item, err := s.plugins.LookupAndAdd(r.Context(), req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"item":       item,
		"totalCount": s.plugins.Vocab.Count(),
	})
}

func (s *Server) handleVocabMaster(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		ID       string `json:"id"`
		Mastered bool   `json:"mastered"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	items, err := s.plugins.Vocab.SetMastered(req.ID, req.Mastered)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":      items,
		"totalCount": len(items),
	})
}

func (s *Server) handleVocabDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	items, err := s.plugins.Vocab.Delete(req.ID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":      items,
		"totalCount": len(items),
	})
}

func (s *Server) handleVocabExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		BookID string `json:"bookId"`
		Format string `json:"format"` // "anki" | "md"
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	var content, ext string
	var err error
	if req.Format == "anki" {
		content, err = s.plugins.Vocab.ExportAnkiTSV(req.BookID)
		ext = "tsv"
	} else {
		content, err = s.plugins.Vocab.ExportMarkdown(req.BookID)
		ext = "md"
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	fname := fmt.Sprintf("%s_生词本_%s.%s", brand.Name, time.Now().Format("20060102_1504"), ext)
	outPath := filepath.Join(s.store.ExportsDir(), fname)
	if err := atomicfile.WriteBytes(outPath, []byte(content)); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	_ = exec.Command("explorer.exe", "/select,", outPath).Start()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"fileName": fname,
		"fullPath": outPath,
	})
}
