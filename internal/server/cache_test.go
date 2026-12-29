package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"bookpress/internal/storage"
)

func TestCachePlanOnlyAcceptsReaderActions(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	s := &Server{baseURL: "http://127.0.0.1:34002", store: storage.NewStore(t.TempDir())}
	for _, c := range []struct {
		origin, action, body string
		code                 int
		queued               bool
	}{
		{"", "cache-plan", `{"enabled":true}`, 403, false},
		{s.baseURL, "", `{"enabled":true}`, 403, false},
		{s.baseURL, "cache-plan", `{"enabled":true,"path":"anything"}`, 400, false},
		{s.baseURL, "cache-plan", `{"enabled":true}{}`, 400, false},
		{s.baseURL, "cache-plan", `{"enabled":true}`, 200, true},
		{s.baseURL, "cache-plan", `{}`, 400, true},
		{s.baseURL, "cache-plan", `{"enabled":false}`, 200, false},
	} {
		r := httptest.NewRequest(http.MethodPost, s.baseURL+"/api/storage/cache", strings.NewReader(c.body))
		r.Header.Set("Origin", c.origin)
		r.Header.Set("X-PandBooks-Action", c.action)
		w := httptest.NewRecorder()
		s.handleCachePlan(w, r)
		if w.Code != c.code || s.store.GetStorageInfo().CacheQueued != c.queued {
			t.Fatalf("%#v: %d", c, w.Code)
		}
	}
}
