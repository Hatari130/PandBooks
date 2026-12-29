//go:build integration && windows

package ui

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bookpress"
	"bookpress/internal/catalog"
	"bookpress/internal/server"
	"bookpress/internal/storage"
	"bookpress/internal/testbook"
	"bookpress/internal/translator"
)

// Exercise the production shelf API, embedded page parser, native attachment
// event, file checks, EPUB parser and repeat-import guard in one operation.
// The calling test routes all Win32 dispatches to its local httptest.Server.
func checkCatalogShelfImport(t *testing.T, app *DesktopApp, pump func(string, func() bool)) {
	t.Helper()
	library := storage.NewStore(t.TempDir())
	pack, err := os.ReadFile("../../plugin-packages/v1/z-library-1.1.0.mjs")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(library.PluginsDir(), "z-library.pbpack"), pack, 0600); err != nil {
		t.Fatal(err)
	}
	srv, err := server.Start(library, translator.NewEngine(library, nil), bookpress.WebFS, nil,
		server.WithCatalogWindow(nil, app.ReadCatalog, app.ResolveCatalog),
		server.WithCatalogImport(app.DownloadCatalog))
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	client := &http.Client{Timeout: 25 * time.Second}
	defer client.CloseIdleConnections()
	post := func(action string, attrs map[string]string, out any) {
		t.Helper()
		attrs["site"] = "z-library.sk"
		data, _ := json.Marshal(attrs)
		req, err := http.NewRequestWithContext(t.Context(), "POST", srv.BaseURL()+"/api/zlibrary/"+action, bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", srv.BaseURL())
		req.Header.Set("X-PandBooks-Action", "zlibrary-"+action)
		req.Header.Set("Content-Type", "application/json")
		done := make(chan struct{})
		var result []byte
		var status int
		go func() {
			defer close(done)
			var res *http.Response
			res, err = client.Do(req)
			if err == nil {
				defer res.Body.Close()
				status = res.StatusCode
				result, err = io.ReadAll(res.Body)
			}
		}()
		pump("inline shelf "+action, func() bool {
			if app.catalog != nil && app.catalog.presented {
				t.Fatal("unexpected visible window")
			}
			select {
			case <-done:
				return true
			default:
				return false
			}
		})
		if err != nil || status != http.StatusOK || bytes.Contains(result, []byte("/dl/")) || bytes.Contains(result, []byte("Dw000000")) || json.Unmarshal(result, out) != nil {
			t.Fatalf("unexpected shelf response %d: %v %.350s", status, err, result)
		}
	}
	var page catalog.Page
	post("search", map[string]string{"action": "browse", "query": "modern"}, &page)
	if len(page.Items) != 51 {
		t.Fatalf("unexpected search length %d", len(page.Items))
	}
	for i, b := range page.Items {
		if b.Path == "" {
			t.Fatalf("missing detail path at row %d", i+1)
		}
	}
	if page.Items[6].Availability != catalog.Removed || page.Items[7].Availability != "" {
		t.Fatal("card availability lost")
	}
	var blocked catalog.Page
	post("search", map[string]string{"action": "detail", "path": page.Items[6].Path}, &blocked)
	if len(blocked.Items) != 1 || blocked.Items[0].Availability != catalog.Unavailable || blocked.Items[0].Format != "PDF" {
		t.Fatal("disabled detail was lost")
	}
	if len(page.Items[1].Path) < 1200 {
		t.Fatal("long localized filename was discarded")
	}
	for _, i := range []int{1, 0} {
		book := page.Items[i]
		var preview catalog.Page
		post("search", map[string]string{"action": "detail", "path": book.Path}, &preview)
		if len(preview.Items) != 1 || preview.Items[0].Format != book.Format || preview.Items[0].Size != "2 MB" || preview.Items[0].Availability != "" {
			t.Fatal("detail did not match selected edition")
		}
		format := strings.ToLower(book.Format)
		type reply struct {
			Book    storage.BookProject `json:"book"`
			Already bool                `json:"alreadyImported"`
		}
		var added, repeated reply
		post("import", map[string]string{"path": book.Path, "format": format}, &added)
		info := added.Book
		if info.ID == "" || info.SourceFormat != format || added.Already || info.ZLibraryID != "code-"+strings.Split(book.Path, "/")[2] {
			t.Fatal("wrong edition added")
		}
		src, err := os.ReadFile(filepath.Join(library.BookDir(info.ID), "source."+format))
		if err != nil || !bytes.Equal(src, testbook.CatalogSample(format)) {
			t.Fatal("wrong source on shelf")
		}
		if format == "epub" {
			ch, err := library.GetChapter(info.ID, 1)
			if err != nil || len(ch.Blocks) == 0 || !strings.Contains(ch.Blocks[len(ch.Blocks)-1].Orig, "a website") {
				t.Fatal("downloaded EPUB content missing")
			}
		} else if info.ParseStatus != "parsing_local" || info.ExtractMode != "pdf_local" {
			t.Fatal("not queued for local PDF parsing")
		}
		post("import", map[string]string{"path": book.Path, "format": format}, &repeated)
		if !repeated.Already || repeated.Book.ID != info.ID {
			t.Fatal("duplicate import")
		}
	}
	if books, err := library.ListBooks(); err != nil || len(books) != 2 {
		t.Fatal("unexpected library size")
	}
}
