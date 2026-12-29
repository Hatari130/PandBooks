//go:build integration

package server_test

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"bookpress/internal/server"
	"bookpress/internal/storage"
)

type pluginTestSource struct {
	live  bool
	count atomic.Int32
}

func (src *pluginTestSource) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method != "GET" || r.URL.Scheme != "https" || r.Body != nil || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" ||
		(r.URL.Host != "raw.githubusercontent.com" && r.URL.Host != "api.github.com") {
		return nil, os.ErrPermission
	}
	file := filepath.Base(r.URL.Path)
	if src.live {
		res, err := http.DefaultTransport.RoundTrip(r)
		if err == nil && res.StatusCode == 200 {
			src.count.Add(1)
		}
		return res, err
	}
	data, err := os.ReadFile(filepath.Join("../../plugin-packages/v1", file))
	if err != nil {
		return nil, err
	}
	src.count.Add(1)
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(data))}, nil
}

func TestEdgePluginPackages(t *testing.T) { verifyShelfPlugins(t, false) }

// Live reads are opt-in. No credentials and no browser-owned account data.
// This never publishes, writes to GitHub, or calls any AI provider.
func TestLiveGitHubPluginShelf(t *testing.T) {
	if os.Getenv("PANDBOOKS_GITHUB_CHECK") != "1" {
		t.Skip("opt-in public package download")
	}
	verifyShelfPlugins(t, true)
}

func verifyShelfPlugins(t *testing.T, live bool) {
	t.Helper()
	t.Setenv("LOCALAPPDATA", t.TempDir())
	root := t.TempDir()
	st := storage.NewStore(root)
	book := &storage.BookProject{ID: "bk_old", TitleOrig: "长镜头与场面调度", SourceFormat: "epub", ParserVersion: storage.CurrentEPUBParserVersion, ExtractMode: "epub"}
	if err := st.SaveAllChapters(book, []storage.Chapter{{TitleOrig: "第一章", Blocks: []storage.Block{
		{Type: "paragraph", Orig: "A long take can connect gestures and glances in a single shot."},
	}}}); err != nil {
		t.Fatal(err)
	}
	// Old shelves may contain data but no separately installed runtime.
	history := filepath.Join(st.PluginDataDir("ai-assistant"), "bk_old.json")
	old := `[{"role":"user","content":"保留下来的问题"},{"role":"assistant","content":"这是旧版保存的回答。"}]`
	if err := os.WriteFile(history, []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	vocab := filepath.Join(st.PluginDataDir("vocab-notebook"), "vocab.json")
	if err := os.WriteFile(vocab, []byte(`[{"id":"voc_demo","word":"gesture","meaning":"旧版手势释义","bookId":"bk_old"}]`), 0600); err != nil {
		t.Fatal(err)
	}
	src := &pluginTestSource{live: live}
	option := server.WithPluginTransport(src)
	runEdge(t, st, "plugins", "", option)
	if entries, err := os.ReadDir(st.PluginsDir()); err != nil || len(entries) != 0 {
		t.Fatal("uninstall left files", err, entries)
	}
	if src.count.Load() != 5 {
		t.Fatalf("expected five explicit downloads, got %d", src.count.Load())
	}
	if b, err := os.ReadFile(history); err != nil || !strings.Contains(string(b), "旧版保存的回答") {
		t.Fatal("history was removed", err)
	}
	if b, err := os.ReadFile(vocab); err != nil || !strings.Contains(string(b), "长镜头") || !strings.Contains(string(b), "旧版手势释义") {
		t.Fatal("personal word list was removed", err)
	}
	runEdge(t, storage.NewStore(root), "plugin-restart", "", option)
	if src.count.Load() != 8 {
		t.Fatalf("expected three explicit reinstalls, got %d downloads total", src.count.Load())
	}
	t.Logf("verified %d explicit package downloads on isolated shelf; live=%t", src.count.Load(), live)
}
