package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bookpress/internal/catalog"
	"bookpress/internal/plugins"
	"bookpress/internal/storage"
)

func catalogRequest(s *Server, body string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, s.baseURL+"/api/zlibrary/search", strings.NewReader(body))
	r.Header.Set("Origin", s.baseURL)
	r.Header.Set("X-PandBooks-Action", "zlibrary-search")
	r.Header.Set("Content-Type", "application/json")
	return r
}

func TestCatalogURLRestrictsHostAndEncodesQuery(t *testing.T) {
	for _, site := range storage.ZLibrarySites() {
		for _, q := range []string{"红楼梦 曹雪芹", "Jane Austen", "978-0-14-143951-8", "C++ / 100% & ?q=1 #附录", "https://other.example/..", strings.Repeat("书", 160)} {
			copied := zSearchURL(site, q, 1)
			u, err := url.Parse(copied)
			if err != nil || u.Scheme != "https" || u.Host != site || u.User != nil || u.Path != "/s/" ||
				u.Fragment != "" || len(u.Query()) != 1 || len(u.Query()["q"]) != 1 || u.Query().Get("q") != q {
				t.Fatalf("invalid search link for %q: %q", q, copied)
			}
		}
	}
}

func TestZLibrarySearchRejectsInvalidRequests(t *testing.T) {
	s := &Server{baseURL: "http://127.0.0.1:12345"}
	handler := s.catalogHandler(zHTTPClient(nil))
	valid := `{"action":"browse","site":"z-library.sk","query":"Austen"}`
	for _, tt := range []struct {
		name string
		body string
		code int
	}{
		{"get", valid, 405},
		{"foreign origin", valid, 403},
		{"no header", valid, 403},
		{"unknown action", strings.Replace(valid, "browse", "arbitrary", 1), 400},
		{"URL supplied", strings.TrimSuffix(valid, "}") + `,"url":"file:///C:/"}`, 400},
		{"suffix", strings.Replace(valid, ".sk", ".sk.example", 1), 400},
		{"credentials", strings.Replace(valid, ".sk", ".sk@other.example", 1), 400},
		{"path", strings.Replace(valid, ".sk", ".sk/file", 1), 400},
		{"blank", strings.Replace(valid, "Austen", "　", 1), 400},
		{"control", strings.Replace(valid, "Austen", `A\u0000B`, 1), 400},
		{"long", strings.Replace(valid, "Austen", strings.Repeat("书", 161), 1), 400},
		{"multiple objects", valid + "{}", 400},
		{"oversized body", valid + strings.Repeat(" ", 4096), 400},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := catalogRequest(s, tt.body)
			switch tt.name {
			case "get":
				r.Method = http.MethodGet
			case "foreign origin":
				r.Header.Set("Origin", "https://example.org")
			case "no header":
				r.Header.Del("X-PandBooks-Action")
			}
			w := httptest.NewRecorder()
			handler(w, r)
			if w.Code != tt.code {
				t.Fatalf("got %d want %d", w.Code, tt.code)
			}
		})
	}
}

func TestZLibraryRejectsRetiredTransfers(t *testing.T) {
	s := &Server{baseURL: "http://127.0.0.1:12345"}
	handler := s.catalogHandler(zHTTPClient(nil))
	for _, body := range []string{
		`{"action":"open","site":"z-lib.sk","query":"Austen"}`,
		`{"action":"link","site":"z-lib.sk","query":"Austen"}`,
		`{"action":"book","site":"z-lib.sk","path":"/book/123/abcd/test.html"}`,
	} {
		w := httptest.NewRecorder()
		handler(w, catalogRequest(s, body))
		if w.Code != 400 || strings.Contains(w.Body.String(), "Austen") {
			t.Fatalf("retired action accepted: %d", w.Code)
		}
	}
}

func TestResolveOnlySelectedCatalogEdition(t *testing.T) {
	s := &Server{baseURL: "http://127.0.0.1:12345"}
	const valid = `{"action":"resolve","site":"z-library.sk","query":"城市","page":2,"selection":{"title":"城市","format":"pdf","year":"2005","isbn":"9787806578575"}}`
	var calls int
	var result string
	s.resolveCatalog = func(_ context.Context, search string, choice catalog.Selection) (string, error) {
		calls++
		if search != zSearchURL("z-library.sk", "城市", 2) || choice.Title != "城市" || choice.Format != "PDF" || choice.Year != "2005" || choice.ISBN != "9787806578575" {
			t.Fatalf("incorrect selection: %q %+v", search, choice)
		}
		return result, nil
	}
	handler := s.catalogHandler(zHTTPClient(nil))
	send := func(data string, status int) string {
		t.Helper()
		w := httptest.NewRecorder()
		handler(w, catalogRequest(s, data))
		if w.Code != status {
			t.Fatalf("%s: %d %s", data, w.Code, w.Body)
		}
		return w.Body.String()
	}
	for _, bad := range []string{
		strings.Replace(valid, `"resolve"`, `"browse"`, 1),
		strings.Replace(valid, `"selection":`, `"path":"/book/999/b", "selection":`, 1),
		strings.Replace(valid, `"title":"城市"`, `"title":" "`, 1),
		strings.Replace(valid, `"format":"pdf"`, `"url":"https://outside.example"`, 1),
		`{"site":"z-library.sk","query":"a","action":"resolve"}`,
	} {
		send(bad, 400)
	}
	if calls != 0 {
		t.Fatal("invalid lookup reached native browser")
	}
	for _, unsafe := range []string{"", "/dl/1/url", "https://other.example/book/88/link", "/book/2/b/../a"} {
		result = unsafe
		send(valid, 502)
	}
	result = "/book/45/abc/title?private=1"
	body := send(valid, 200)
	if strings.TrimSpace(body) != `{"path":"/book/45/abc/title"}` {
		t.Errorf("expected just the canonical path, got %q", body)
	}
}

func TestCatalogImportGuard(t *testing.T) {
	s := &Server{baseURL: "http://127.0.0.1:12345"}
	s.downloadCatalog = func(context.Context, string, string, string) (catalog.Book, error) {
		t.Fatal("unexpected native transfer")
		return catalog.Book{}, nil
	}
	s.catalogImport.Lock()
	defer s.catalogImport.Unlock()
	for _, tc := range []struct {
		origin string
		status int
	}{
		{"", 403}, {"https://z-library.sk", 403}, {s.baseURL, 409},
	} {
		r := catalogRequest(s, `{"site":"z-library.sk","path":"/book/42/abc/one","format":"epub"}`)
		r.Header.Set("Origin", tc.origin)
		r.Header.Set("X-PandBooks-Action", "zlibrary-import")
		w := httptest.NewRecorder()
		s.handleCatalogImport(w, r)
		if w.Code != tc.status {
			t.Fatalf("got status %d, want %d", w.Code, tc.status)
		}
	}
}

func TestCatalogDesktopActions(t *testing.T) {
	s := &Server{baseURL: "http://127.0.0.1:12345"}
	handler := s.guardStorage(s.catalogHandler(zHTTPClient(nil)))
	call := func(body string, status int) {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, catalogRequest(s, body))
		if w.Code != status {
			t.Fatalf("got %d want %d: %s", w.Code, status, w.Body)
		}
		if strings.Contains(w.Body.String(), "private") {
			t.Fatal("response disclosed request data")
		}
	}
	login := `{"action":"login","site":"z-library.sk"}`
	browse := `{"action":"browse","site":"z-lib.sk","query":"private # 书 & 5"}`
	call(login, 403) // No manager or installed package.
	s.store = storage.NewStore(t.TempDir())
	s.plugins = plugins.NewManager(s.store)
	call(login, 403)
	pack, err := os.ReadFile("../../plugin-packages/v1/z-library-1.1.0.mjs")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(s.store.PluginsDir(), "z-library.pbpack"), pack, 0600); err != nil {
		t.Fatal(err)
	}
	call(login, 503) // Installed, but no native host registered yet.
	var opened string
	WithCatalogWindow(func(link string) error {
		if link != "https://z-library.sk/" {
			t.Fatal("a book/search opened the login window")
		}
		opened = link
		return nil
	}, func(_ context.Context, link string) (catalog.Page, error) {
		opened = link
		return catalog.Page{Items: []catalog.Book{{Title: "Example"}}}, nil
	}, nil)(s)
	for _, tt := range []struct{ body, link string }{
		{login, "https://z-library.sk/"},
		{browse, "https://z-lib.sk/s/?q=private+%23+%E4%B9%A6+%26+5"},
		{`{"action":"detail","site":"z-library.gy","path":"/book/12/abc/jane.html"}`, "https://z-library.gy/book/12/abc/jane.html"},
	} {
		call(tt.body, 200)
		if opened != tt.link {
			t.Fatalf("got %q want %q", opened, tt.link)
		}
		opened = ""
	}
	for _, body := range []string{
		`{"action":"login","site":"z-library.sk","query":"private"}`,
		`{"action":"login","site":"z-library.sk.evil.example"}`,
		`{"action":"login","site":"z-library.sk","path":"/book/5/hash"}`,
		`{"action":"login","site":"z-library.sk","password":"private"}`,
		`{"action":"browse","site":"z-lib.sk","query":""}`,
		`{"action":"detail","site":"z-library.sk","path":"https://example.org/book/5/hash"}`,
		`{"action":"detail","site":"z-library.sk","path":"/dl/12/abc"}`,
		`{"action":"detail","site":"z-library.sk","path":"/book/12/hash/foo?key=private"}`,
		`{"action":"clear","site":"z-library.sk"}`,
	} {
		call(body, 400)
		if opened != "" {
			t.Fatal("invalid command dispatched")
		}
	}
	WithCatalogWindow(func(link string) error { return errors.New("private " + link) }, func(context.Context, string) (catalog.Page, error) { return catalog.Page{}, errors.New("private") }, nil)(s)
	call(browse, 503)
}

func TestReaderRejectsCrossOriginPages(t *testing.T) {
	s := &Server{baseURL: "http://127.0.0.1:12345"}
	handler := s.guardStorage(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
	for _, tc := range []struct {
		origin, site string
		status       int
	}{
		{"", "", 204}, {s.baseURL, "same-origin", 204}, {"", "none", 204}, {"https://z-library.sk", "cross-site", 403},
		{"http://127.0.0.1:5050", "same-site", 403}, {"", "cross-site", 403}, {"null", "", 403},
	} {
		req := httptest.NewRequest(http.MethodGet, s.baseURL+"/api/bootstrap", nil)
		req.Header.Set("Origin", tc.origin)
		req.Header.Set("Sec-Fetch-Site", tc.site)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != tc.status || w.Header().Get("X-Frame-Options") != "SAMEORIGIN" {
			t.Errorf("case %+v got %d", tc, w.Code)
		}
	}
}
