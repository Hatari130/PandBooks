//go:build integration

package server_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"bookpress"
	"bookpress/internal/catalog"
	"bookpress/internal/server"
	"bookpress/internal/storage"
	"bookpress/internal/testbook"
	"bookpress/internal/translator"
)

// Only the temporary store and local mock exist in this browser profile.
func runEdge(t *testing.T, store *storage.Store, test, mock string, options ...server.Option) {
	t.Helper()
	if test != "settings" && test != "translation" && test != "plugins" && test != "plugin-restart" {
		fixturePlugins(t, store, "ai-assistant", "vocab-notebook")
	}
	srv, err := server.Start(store, translator.NewEngine(store, nil), bookpress.WebFS, nil, options...)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	cmd := exec.CommandContext(t.Context(), "python", "../../tests/reader_integration.py", test, srv.BaseURL(), mock)
	cmd.Env = append(os.Environ(), "PYTHONUTF8=1", "PYTHONDONTWRITEBYTECODE=1")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
}

func TestEdgeCompanion(t *testing.T) {
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		input, err := io.ReadAll(r.Body)
		if err != nil {
			return
		}
		prompt := string(input)
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(text string) {
			part, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]string{"content": text}}}})
			fmt.Fprintf(w, "data: %s\n\n", part)
			w.(http.Flusher).Flush()
		}
		switch {
		case strings.Contains(prompt, "暂停测试"):
			send("临时回答")
			select {
			case <-r.Context().Done():
			case <-time.After(25 * time.Second):
				t.Error("request not cancelled")
			}
			return
		case strings.Contains(prompt, "This book is interesting."):
			send("这本书很有趣。")
		case strings.Contains(prompt, "截断测试"):
			send("不完整的回答")
			return
		case strings.Contains(prompt, "追问") && strings.Contains(prompt, "第一次回答"):
			send("记住了前文")
		case strings.Contains(prompt, "那天清晨"):
			send("收到了章节")
		default:
			send("第一次回答")
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer mock.Close()
	st := storage.NewStore(t.TempDir())
	if err := st.SaveSettings(storage.AppSettings{EngineMode: "api", BaseURL: mock.URL, Model: "local-fixture", Theme: "dark"}); err != nil {
		t.Fatal(err)
	}
	names := []string{"山海间的来信", "看不见的河流", "漫长的告别之前", "花园与石桥", "木匠手记"}
	authors := []string{"林远", "许舟", "程静", "苏遥", "周延"}
	for i, title := range names {
		id := fmt.Sprintf("bk_desk%d", i)
		b := &storage.BookProject{ID: id, TitleOrig: title, SourceFormat: "epub", ParserVersion: storage.CurrentEPUBParserVersion, Author: authors[i], ExtractMode: "epub"}
		chapters := []storage.Chapter{
			{TitleOrig: "第一章　沿海的路", Blocks: []storage.Block{
				{Type: "paragraph", Orig: "那天清晨，我们从小镇出发。太阳刚从山后升起，远处的海面泛着金色的光。"},
				{Type: "paragraph", Orig: "沿着海岸向北，旧灯塔的轮廓渐渐清晰。"},
			}},
			{TitleOrig: "第二章　故乡的花园", Blocks: []storage.Block{{Type: "paragraph", Orig: "三月的风吹过篱笆。"}}},
		}
		if err := st.SaveAllChapters(b, chapters); err != nil {
			t.Fatal(err)
		}
		if i < 3 {
			if err := st.SaveReading(id, b.ParseRevision, storage.ReadingRecord{
				Position: storage.ReadPosition{Chapter: 1, Progress: float64(i+1) * .13},
				Updated:  int64(2345 - i), Mode: "read",
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
	runEdge(t, st, "companion", mock.URL)
	ch, err := st.GetChapter("bk_desk0", 1)
	if err != nil || ch.Blocks[0].Zh != "人工确认后的译文" {
		t.Fatalf("saved correction: %v %#v", err, ch)
	}
}

func TestEdgeSettings(t *testing.T) {
	// Only the isolated local root can receive the one-shot cache marker.
	t.Setenv("LOCALAPPDATA", t.TempDir())
	st := storage.NewStore(filepath.Join(t.TempDir(), "PandBooks-Data"))
	book := &storage.BookProject{ID: "bk_settings", TitleOrig: "阅读练习", SourceFormat: "epub", ParserVersion: storage.CurrentEPUBParserVersion, ExtractMode: "epub"}
	if err := st.SaveAllChapters(book, []storage.Chapter{{TitleOrig: "第一章", Blocks: []storage.Block{
		{Type: "paragraph", Orig: "The long take places the subject in the frame."},
	}}}); err != nil {
		t.Fatal(err)
	}
	for path, n := range map[string]int{
		filepath.Join(st.BookDir(book.ID), "source.epub"):                                      327680,
		filepath.Join(st.ExportsDir(), "copy.epub"):                                            220160,
		filepath.Join(storage.WebViewCacheDir(), "EBWebView", "Default", "Cache", "demo"):      2 << 20,
		filepath.Join(storage.LocalCacheDir(), "ZLibrary", "EBWebView", "ShaderCache", "demo"): 1 << 20,
		filepath.Join(storage.LocalCacheDir(), "ZLibrary", "signed-in.json"):                   640,
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, make([]byte, n), 0600); err != nil {
			t.Fatal(err)
		}
	}
	runEdge(t, st, "settings", "")
	if st.GetStorageInfo().CacheQueued {
		t.Fatal("cleanup cancellation did not persist")
	}
}

func TestEdgeHome(t *testing.T) {
	st := storage.NewStore(t.TempDir())
	if err := st.SaveSettings(storage.AppSettings{
		EngineMode: "cli", CLIProvider: "claude", CLICommand: filepath.Join(t.TempDir(), "missing.exe"), Theme: "dark",
	}); err != nil {
		t.Fatal(err)
	}
	runEdge(t, st, "home", "")
}

func TestEdgeCatalog(t *testing.T) {
	st := storage.NewStore(t.TempDir())
	fixturePlugins(t, st, "z-library")
	if err := st.SaveSettings(storage.AppSettings{EngineMode: "off", HomeOnLaunch: true}); err != nil {
		t.Fatal(err)
	}
	b := &storage.BookProject{ID: "bk_catalog", TitleOrig: "傲慢与偏见", Author: "简·奥斯汀", SourceFormat: "epub", ParserVersion: storage.CurrentEPUBParserVersion, ExtractMode: "epub"}
	if err := st.SaveAllChapters(b, []storage.Chapter{{TitleOrig: "序章", Blocks: []storage.Block{{Type: "paragraph", Orig: "临时书库示例。"}}}}); err != nil {
		t.Fatal(err)
	}
	var attempts atomic.Int32
	source := func(ctx context.Context, link, format, file string) (catalog.Book, error) {
		if strings.Contains(link, "/book/Film000005/") {
			return catalog.Book{}, catalog.ErrRemoved
		}
		if strings.Contains(link, "/book/789/") {
			if attempts.Add(1) == 1 {
				select {
				case <-ctx.Done():
					return catalog.Book{}, catalog.ErrClosed
				case <-time.After(8 * time.Second):
					t.Error("cancel did not reach the catalog transfer")
				}
			}
			return catalog.Book{}, catalog.ErrQuota
		}
		return catalog.Book{Title: "傲慢与偏见", Author: "简·奥斯汀"}, os.WriteFile(file, testbook.CatalogSample(format), 0600)
	}
	runEdge(t, st, "catalog", "", server.WithCatalogImport(source), server.WithPluginTransport(&pluginTestSource{}))
}

func TestEdgeEditing(t *testing.T) {
	release := make(chan struct{})
	finish := sync.OnceFunc(func() { close(release) })
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/release" {
			finish()
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(text string) {
			part, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]string{"content": text}}}})
			fmt.Fprintf(w, "data: %s\n\n", part)
			w.(http.Flusher).Flush()
		}
		send(`<seg id="1">草稿`)
		select {
		case <-release:
		case <-r.Context().Done():
			return
		case <-time.After(60 * time.Second):
			return
		}
		send(`一</seg><seg id="2">第二段译文</seg>`)
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer mock.Close()
	defer finish()
	st := storage.NewStore(t.TempDir())
	if err := st.SaveSettings(storage.AppSettings{EngineMode: "api", BaseURL: mock.URL, Model: "local-fixture", Concurrency: 1}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"bk_other", "bk_main"} {
		book := &storage.BookProject{ID: id, TitleOrig: id, TitleZh: id, SourceFormat: "pdf", ExtractMode: "pdf_local"}
		var chapters []storage.Chapter
		for i := 1; i <= 2; i++ {
			title := fmt.Sprintf("%s chapter %d", id, i)
			chapters = append(chapters, storage.Chapter{TitleOrig: title, TitleZh: title, Blocks: []storage.Block{
				{Type: "paragraph", Orig: title + " A."}, {Type: "paragraph", Orig: title + " B."},
			}})
		}
		if err := st.SaveAllChapters(book, chapters); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(st.BookDir(id), "source.pdf"), []byte("intentionally unreadable"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	runEdge(t, st, "editing", mock.URL)
	ch, err := st.GetChapter("bk_main", 1)
	if err != nil || ch.Blocks[0].Zh != "人工定稿" || ch.Blocks[1].Zh != "第二段译文" {
		t.Fatalf("saved manuscript: %+v %v", ch, err)
	}
}

func TestEdgePDFs(t *testing.T) {
	if os.Getenv("PANDBOOKS_TEST_PDFS") == "" {
		t.Skip("set PANDBOOKS_TEST_PDFS to a semicolon-separated list of PDF paths")
	}
	st := storage.NewStore(t.TempDir())
	if err := st.SaveSettings(storage.AppSettings{EngineMode: "api", BaseURL: "http://127.0.0.1:1", Model: "offline"}); err != nil {
		t.Fatal(err)
	}
	runEdge(t, st, "pdfs", "")
}

func TestEdgeChineseScan(t *testing.T) {
	if os.Getenv("PANDBOOKS_TEST_SCAN") != "1" {
		t.Skip("use -Scan to test Windows Chinese OCR")
	}
	st := storage.NewStore(t.TempDir())
	if err := st.SaveSettings(storage.AppSettings{EngineMode: "api", BaseURL: "http://127.0.0.1:1", Model: "offline"}); err != nil {
		t.Fatal(err)
	}
	runEdge(t, st, "scan", t.TempDir())
}
