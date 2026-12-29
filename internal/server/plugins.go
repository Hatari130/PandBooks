package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"

	"bookpress/internal/plugins"
	"bookpress/internal/storage"
)

// Optional transport for deterministic integration tests. The package IDs,
// remote locations, sizes and SHA-256 digests remain fixed by the executable.
func WithPluginTransport(transport http.RoundTripper) Option {
	return func(s *Server) { s.plugins.SetDownloadTransport(transport) }
}

// guardStorage holds the feature lock through the response and local save.
func pluginForRoute(path string) string {
	switch {
	case strings.HasPrefix(path, "/api/zlibrary/"):
		return plugins.PluginZLibrary
	case strings.HasPrefix(path, "/api/plugins/ai-assistant/"):
		return plugins.PluginAIAssistant
	case strings.HasPrefix(path, "/api/plugins/vocab/"):
		return plugins.PluginVocabBook
	}
	return ""
}

// An unrelated lookup must not stop the user from managing the catalog.
func (s *Server) pluginLock(id string) *sync.RWMutex {
	if id == plugins.PluginZLibrary {
		return &s.catalogUse
	}
	return &s.pluginUse
}

func (s *Server) pluginVocabCount() int {
	if !s.plugins.IsEnabled(plugins.PluginVocabBook) {
		return 0
	}
	return s.plugins.Vocab.Count()
}
func (s *Server) handlePluginsList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	s.writePlugins(w)
}
func (s *Server) writePlugins(w http.ResponseWriter) {
	out := map[string]any{"pluginsDir": s.store.PluginsDir()}
	s.addPluginState(out)
	writeJSON(w, http.StatusOK, out)
}

// Boot and in-place changes must expose the same capabilities. In particular,
// do not read a catalog login hint when the extension isn't enabled.
func (s *Server) addPluginState(out map[string]any) {
	items := s.plugins.Catalog()
	out["plugins"] = items
	out["prompts"] = s.plugins.Prompts()
	out["vocabCount"] = s.pluginVocabCount()
	for _, item := range items {
		if item.ID != plugins.PluginZLibrary || !item.Enabled || !item.Managed {
			continue
		}
		out["zLibrarySites"] = storage.ZLibrarySites()
		out["zLibraryImport"] = s.downloadCatalog != nil
		out["zLibraryDesktop"] = s.openCatalog != nil && s.readCatalog != nil
		if s.catalogAccounts != nil {
			out["zLibrarySignedIn"] = s.catalogAccounts()
		}
	}
}
func (s *Server) handlePluginModule(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/plugins/runtime/")
	id, ok := strings.CutSuffix(path, ".mjs")
	raw, enabled := s.plugins.Module(id, r.URL.Query().Get("v"))
	if !ok || !enabled {
		writeErr(w, http.StatusNotFound, errors.New("未安装此版本或插件校验失败"))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(raw)
}
func (s *Server) handlePluginChange(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if s.baseURL == "" || r.Header.Get("Origin") != s.baseURL || r.Header.Get("X-PandBooks-Action") != "manage-plugin" {
		writeErr(w, http.StatusForbidden, errors.New("请从阅读器管理插件"))
		return
	}
	var req struct {
		ID      string `json:"id"`
		Enabled *bool  `json:"enabled"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512))
	dec.DisallowUnknownFields()
	action := strings.TrimPrefix(r.URL.Path, "/api/plugins/")
	if dec.Decode(&req) != nil || req.ID == "" || req.ID != strings.TrimSpace(req.ID) || dec.Decode(new(any)) != io.EOF || (action == "toggle") != (req.Enabled != nil) {
		writeErr(w, http.StatusBadRequest, errors.New("无效的插件操作"))
		return
	}
	if action != "install" {
		lock := s.pluginLock(req.ID)
		if !lock.TryLock() {
			note := "插件正在使用，请先结束当前问答或查词"
			if req.ID == plugins.PluginZLibrary {
				note = "书目请求正在进行，请先取消搜索或等待导入完成"
			}
			writeErr(w, http.StatusConflict, errors.New(note))
			return
		}
		defer lock.Unlock()
		stopping := action == "uninstall" || (action == "toggle" && !*req.Enabled)
		if req.ID == plugins.PluginZLibrary && stopping && s.closeCatalog != nil {
			if err := s.closeCatalog(); err != nil {
				writeErr(w, http.StatusConflict, errors.New("书目窗口正在使用，请稍后重试"))
				return
			}
		}
	}
	var err error
	switch action {
	case "install":
		err = s.plugins.Install(r.Context(), req.ID)
	case "uninstall":
		err = s.plugins.Uninstall(req.ID)
	case "toggle":
		_, err = s.plugins.SetEnabled(req.ID, *req.Enabled)
	default:
		err = errors.New("不支持的插件操作")
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.writePlugins(w)
}
