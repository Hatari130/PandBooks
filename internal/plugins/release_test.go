package plugins

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bookpress/internal/storage"
)

func packageFixture(t *testing.T, p release) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("../../plugin-packages/v1", p.File))
	if err != nil || !p.matches(raw) {
		t.Fatalf("package %s: %v, check pinned directory", p.ID, err)
	}
	return raw
}

func installTestModules(t *testing.T, st *storage.Store) {
	t.Helper()
	for _, id := range []string{PluginAIAssistant, PluginVocabBook} {
		p, _ := approved(id)
		if err := os.WriteFile(filepath.Join(st.PluginsDir(), id+".pbpack"), packageFixture(t, p), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func testResponse(body []byte) *http.Response {
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(body))}
}

func TestCloudPackageLifecycle(t *testing.T) {
	root := t.TempDir()
	st := storage.NewStore(root)
	m := NewManager(st)
	requests := 0
	fixture := roundTrip(func(r *http.Request) (*http.Response, error) {
		requests++
		if r.Method != "GET" || r.URL.Scheme != "https" || r.URL.Host != "raw.githubusercontent.com" || r.URL.RawQuery != "" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Body != nil {
			t.Fatal("unexpected request")
		}
		for _, p := range releases {
			if r.URL.Path == "/Hatari130/PandBooks/"+releaseRef+"/v1/"+p.File {
				return testResponse(packageFixture(t, p)), nil
			}
		}
		t.Fatal("unexpected asset", r.URL.Path)
		return nil, nil
	})
	m.SetDownloadTransport(fixture)
	if len(m.Catalog()) != 5 || len(m.List()) != 0 || requests > 0 {
		t.Fatal("new shelf must be offline and empty")
	}
	for _, pkg := range releases {
		if err := m.Install(t.Context(), pkg.ID); err != nil {
			t.Fatal(err)
		}
		if !m.IsEnabled(pkg.ID) {
			t.Fatal("not installed", pkg.ID)
		}
		if err := m.Install(t.Context(), pkg.ID); err != nil {
			t.Fatal(err)
		}
	}
	if requests != len(releases) || len(m.Prompts()) != 4 {
		t.Fatal("unexpected downloads or prompts", requests)
	}
	if _, err := m.Chat.savePair(t.Context(), AskRequest{Question: "saved locally"}, "preserved", "test", "fixture", 0); err != nil {
		t.Fatal(err)
	}
	item, err := m.LookupAndAdd(t.Context(), AddVocabRequest{Word: "Long  Take", AutoLookup: true})
	if err != nil || !strings.Contains(item.Meaning, "长镜头") {
		t.Fatal(err, item)
	}
	for _, p := range releases {
		if _, err := m.SetEnabled(p.ID, false); err != nil {
			t.Fatal(err)
		}
		if m.IsEnabled(p.ID) || !m.fileExists(p.ID) {
			t.Fatal("toggle removed file")
		}
		if err := m.Uninstall(p.ID); err != nil {
			t.Fatal(err)
		}
		if m.IsEnabled(p.ID) || m.fileExists(p.ID) {
			t.Fatal("uninstalled package present")
		}
	}
	if entries, err := os.ReadDir(st.PluginsDir()); err != nil || len(entries) != 0 {
		t.Fatal("package remnants", err, entries)
	}
	m = NewManager(storage.NewStore(root))
	m.SetDownloadTransport(fixture)
	if len(m.List()) != 0 || len(m.Prompts()) != 0 || requests != len(releases) {
		t.Fatal("uninstalled module returned")
	}
	for _, p := range m.Catalog() {
		if p.HasData != (p.ID == PluginAIAssistant || p.ID == PluginVocabBook) {
			t.Fatalf("record status %+v", p)
		}
		if err := m.Install(t.Context(), p.ID); err != nil {
			t.Fatal(err)
		}
	}
	hist, err := m.Chat.History("")
	if err != nil || len(hist) != 2 || hist[1].Content != "preserved" || m.Vocab.Count() != 1 || requests != 2*len(releases) {
		t.Fatal("data lost or did not redownload", err, len(hist), requests)
	}
}

func TestCloudPackageRejection(t *testing.T) {
	st := storage.NewStore(t.TempDir())
	m := NewManager(st)
	p, _ := approved(PluginAIAssistant)
	raw := packageFixture(t, p)
	attempts := 0
	for _, bad := range [][]byte{nil, []byte("<html>blocked</html>"), append(bytes.Clone(raw), '!'), append([]byte{'X'}, raw[1:]...)} {
		m.SetDownloadTransport(roundTrip(func(*http.Request) (*http.Response, error) { attempts++; return testResponse(bad), nil }))
		if err := m.Install(t.Context(), p.ID); !errors.Is(err, errDigest) || m.fileExists(p.ID) {
			t.Fatal("accepted altered package", err)
		}
	}
	for _, id := range []string{"", "../settings.json", "C:/tmp", "unlisted", "vocab-notebook/../ai-assistant"} {
		if m.Install(t.Context(), id) == nil || m.Uninstall(id) == nil {
			t.Fatal("unsafe plugin name", id)
		}
	}
	if attempts != 4 {
		t.Fatalf("unexpected network calls %d", attempts)
	}
	m.SetDownloadTransport(roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "raw.githubusercontent.com" {
			res := testResponse(nil)
			res.StatusCode = 302
			res.Header.Set("Location", "https://unrelated.invalid/name")
			return res, nil
		}
		if r.URL.Host != "api.github.com" || r.Header.Get("Accept") != "application/vnd.github.raw+json" {
			t.Fatal("followed untrusted redirect")
		}
		return testResponse(raw), nil
	}))
	if err := m.Install(t.Context(), p.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Module(p.ID, "untrusted"); ok {
		t.Fatal("wrong digest served")
	}
	path, _ := m.location(p.ID)
	if err := os.WriteFile(path, []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Module(p.ID, p.SHA256); ok || m.IsEnabled(p.ID) {
		t.Fatal("modified module served")
	}
	if err := m.Uninstall(p.ID); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := m.Uninstall(p.ID); err == nil {
		t.Fatal("deleted directory")
	}
}

func TestCloudCancelAndConflict(t *testing.T) {
	st := storage.NewStore(t.TempDir())
	m := NewManager(st)
	entered := make(chan struct{})
	m.SetDownloadTransport(roundTrip(func(r *http.Request) (*http.Response, error) {
		close(entered)
		<-r.Context().Done()
		return nil, r.Context().Err()
	}))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- m.Install(ctx, PluginVocabBook) }()
	<-entered
	if !errors.Is(m.Install(t.Context(), PluginVocabBook), errPluginBusy) {
		t.Fatal("duplicate install accepted")
	}
	cancel()
	if err := <-done; err == nil || m.fileExists(PluginVocabBook) {
		t.Fatal("canceled install persisted")
	}
}
