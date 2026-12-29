package server

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bookpress/internal/plugins"
	"bookpress/internal/storage"
)

type refuseNetwork struct{ t *testing.T }

func (n refuseNetwork) RoundTrip(r *http.Request) (*http.Response, error) {
	n.t.Errorf("unexpected request to %s", r.URL.Host)
	return nil, os.ErrPermission
}

func TestReaderPluginActions(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	st := storage.NewStore(t.TempDir())
	m := plugins.NewManager(st)
	m.SetDownloadTransport(refuseNetwork{t})
	s := &Server{baseURL: "http://127.0.0.1:34123", store: st, plugins: m}
	const action = "manage-plugin"
	const install = `{"id":"ai-assistant"}`
	change := func(path, origin, header, body string, want int) {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, s.baseURL+"/api/plugins/"+path, strings.NewReader(body))
		r.Header.Set("Origin", origin)
		r.Header.Set("X-PandBooks-Action", header)
		w := httptest.NewRecorder()
		s.guardStorage(http.HandlerFunc(s.handlePluginChange)).ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: status %d, want %d", path, w.Code, want)
		}
	}
	change("install", "", action, install, 403)
	change("install", "https://outside.invalid", action, install, 403)
	change("install", s.baseURL, "", install, 403)
	change("install", s.baseURL, action, `{"id":"ai-assistant","url":"https://outside.invalid/"}`, 400)
	change("install", s.baseURL, action, install+"{}", 400)
	change("install", s.baseURL, action, `{"id":"unknown"}`, 400)
	change("toggle", s.baseURL, action, install, 400)
	change("uninstall", s.baseURL, action, `{"id":"ai-assistant","enabled":true}`, 400)
	raw, err := os.ReadFile("../../plugin-packages/v1/ai-assistant-1.1.0.mjs")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(st.PluginsDir(), "ai-assistant.pbpack")
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	var hash string
	for _, p := range m.Catalog() {
		if p.ID == plugins.PluginAIAssistant {
			hash = p.SHA256
		}
	}
	module := func(v string, want int) {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, s.baseURL+"/api/plugins/runtime/ai-assistant.mjs?v="+v, nil)
		w := httptest.NewRecorder()
		s.guardStorage(http.HandlerFunc(s.handlePluginModule)).ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("module http %d want %d", w.Code, want)
		}
		if want == 200 && (w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Cross-Origin-Resource-Policy") != "same-origin" || !bytes.Equal(w.Body.Bytes(), raw)) {
			t.Fatal("unexpected runtime module or cache policy")
		}
	}
	module("wrong", 404)
	module(hash, 200)
	if bytes.Contains(raw, []byte("handoff")) || bytes.Contains(raw, []byte("ai-manual")) {
		t.Fatal("retired transfer controls in plugin")
	}
	s.pluginUse.RLock()
	change("uninstall", s.baseURL, action, install, 409)
	s.pluginUse.RUnlock()
	module(hash, 200)
	change("toggle", s.baseURL, action, `{"id":"ai-assistant","enabled":false}`, 200)
	module(hash, 404)
	// Saving an old preferences form cannot undo a plugin action.
	r := httptest.NewRequest(http.MethodPost, s.baseURL+"/api/settings", strings.NewReader(`{"engineMode":"manual","disabledPlugins":[]}`))
	w := httptest.NewRecorder()
	s.handleSettings(w, r)
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	module(hash, 404)
	change("toggle", s.baseURL, action, `{"id":"ai-assistant","enabled":true}`, 200)
	module(hash, 200)
	change("uninstall", s.baseURL, action, install, 200)
	module(hash, 404)
	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("uninstalled package present")
	}
}

// Simulate a library upgraded from a version with an always-present catalog.
// Neither suspension nor removal should touch a single file in the book.
func TestCatalogPluginBoundary(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	root := t.TempDir()
	st := storage.NewStore(root)
	book := &storage.BookProject{ID: "bk_saved", ZLibraryID: "123", SourceFormat: "epub", TitleOrig: "Saved"}
	if err := st.SaveAllChapters(book, []storage.Chapter{{TitleOrig: "One", Blocks: []storage.Block{{Type: "paragraph", Orig: "saved text"}}}}); err != nil {
		t.Fatal(err)
	}
	saved, err := st.GetBook(book.ID)
	if err != nil {
		t.Fatal(err)
	}
	mark := storage.ReadPosition{Chapter: 1, Progress: .58, Fraction: .36, Anchor: "saved text"}
	if err = st.SaveReading(book.ID, saved.ParseRevision, storage.ReadingRecord{Position: mark, Bookmarks: []storage.ReadPosition{mark}, Updated: 123}); err != nil {
		t.Fatal(err)
	}
	dir := st.BookDir(book.ID)
	if err = os.WriteFile(filepath.Join(dir, "source.epub"), []byte("book copy"), 0600); err != nil {
		t.Fatal(err)
	}
	before := map[string][]byte{}
	if err = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || !info.Mode().IsRegular() {
			return err
		}
		before[path], err = os.ReadFile(path)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(before) < 4 {
		t.Fatal("fixture missing chapters or source")
	}

	m := plugins.NewManager(st)
	m.SetDownloadTransport(refuseNetwork{t})
	s := &Server{baseURL: "http://127.0.0.1:33335", store: st, plugins: m}
	hints, closed := 0, 0
	var nativeErr error
	WithCatalogAccounts(func() []string { hints++; return []string{"z-library.sk"} })(s)
	WithCatalogClose(func() error { closed++; return nativeErr })(s)
	verify := func(enabled bool) {
		t.Helper()
		was := hints
		out := map[string]any{}
		s.addPluginState(out)
		_, hasSites := out["zLibrarySites"]
		_, hasHint := out["zLibrarySignedIn"]
		if hasSites != enabled || hasHint != enabled || (hints > was) != enabled {
			t.Fatal("wrong catalog metadata", enabled, hints, was)
		}
		for _, path := range []string{"search", "import"} {
			w := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodPost, s.baseURL+"/api/zlibrary/"+path, nil)
			s.guardStorage(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })).ServeHTTP(w, r)
			if (enabled && w.Code != 204) || (!enabled && w.Code != 403) {
				t.Fatalf("%s with catalog %v: %d", path, enabled, w.Code)
			}
		}
	}
	change := func(action, body string, want int) {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, s.baseURL+"/api/plugins/"+action, strings.NewReader(body))
		r.Header.Set("Origin", s.baseURL)
		r.Header.Set("X-PandBooks-Action", "manage-plugin")
		w := httptest.NewRecorder()
		s.guardStorage(http.HandlerFunc(s.handlePluginChange)).ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: status %d want %d", action, w.Code, want)
		}
	}
	verify(false)
	pack := filepath.Join(st.PluginsDir(), "z-library.pbpack")
	if err := os.WriteFile(pack, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	verify(false)
	raw, err := os.ReadFile("../../plugin-packages/v1/z-library-1.1.0.mjs")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(pack, raw, 0600); err != nil {
		t.Fatal(err)
	}
	verify(true)
	const remove = `{"id":"z-library"}`
	s.catalogUse.RLock()
	change("uninstall", remove, 409)
	change("toggle", `{"id":" z-library","enabled":false}`, 400)
	s.catalogUse.RUnlock()
	if closed != 0 {
		t.Fatal("interrupted an active catalog import")
	}
	nativeErr = os.ErrPermission
	change("uninstall", remove, 409)
	verify(true)
	nativeErr = nil
	change("toggle", `{"id":"z-library","enabled":false}`, 200)
	verify(false)
	if plugins.NewManager(storage.NewStore(root)).IsEnabled(plugins.PluginZLibrary) {
		t.Fatal("catalog enabled on restart")
	}
	change("toggle", `{"id":"z-library","enabled":true}`, 200)
	verify(true)
	change("uninstall", remove, 200)
	verify(false)
	if closed != 3 {
		t.Fatal("unexpected close calls", closed)
	}
	if _, err = os.Stat(pack); !os.IsNotExist(err) {
		t.Fatal("catalog still present")
	}
	reopened := storage.NewStore(root)
	if plugins.NewManager(reopened).IsEnabled(plugins.PluginZLibrary) {
		t.Fatal("catalog reinstalled itself")
	}
	for path, want := range before {
		if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, want) {
			t.Fatal("book changed", filepath.Base(path), err)
		}
	}
	books, err := reopened.ListBooks()
	if err != nil || len(books) != 1 || books[0].ZLibraryID != "123" {
		t.Fatal("lost catalog edition", err)
	}
	recs, warnings := reopened.ReadingHistory(books)
	rec := recs[book.ID]
	if len(warnings) != 0 || rec == nil || rec.Position != mark || len(rec.Bookmarks) != 1 || rec.Bookmarks[0] != mark {
		t.Fatal("lost progress or bookmark")
	}
}
