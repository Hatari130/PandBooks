package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"bookpress"
	"bookpress/internal/catalog"
	"bookpress/internal/server"
	"bookpress/internal/storage"
	"bookpress/internal/testbook"
	"bookpress/internal/translator"
)

func TestCatalogSingleImport(t *testing.T) {
	root := t.TempDir()
	store := storage.NewStore(root)
	fixturePlugins(t, store, "z-library")
	var calls atomic.Int32
	download := func(ctx context.Context, detail, format, dst string) (catalog.Book, error) {
		calls.Add(1)
		if !strings.HasPrefix(detail, "https://z-library.sk/book/") || !filepath.IsLocal(strings.TrimPrefix(dst, root+string(os.PathSeparator))) || filepath.Base(dst) != "incoming."+format {
			t.Errorf("unexpected file request %s %s", detail, dst)
		}
		data := testbook.CatalogSample(format)
		switch {
		case strings.HasSuffix(detail, "/removed"):
			return catalog.Book{}, catalog.ErrRemoved
		case strings.HasSuffix(detail, "/unavailable"):
			return catalog.Book{}, catalog.ErrUnavailable
		case strings.HasSuffix(detail, "/quota"):
			return catalog.Book{}, catalog.ErrQuota
		case strings.HasSuffix(detail, "/aborted"):
			_ = os.WriteFile(dst+".crdownload", []byte("partial"), 0600)
			return catalog.Book{}, catalog.ErrClosed
		case strings.HasSuffix(detail, "/invalid"):
			data = []byte("<html>login required</html>")
		case strings.HasSuffix(detail, "/wrong"):
			data = testbook.CatalogSample("pdf")
		case strings.HasSuffix(detail, "/broken"):
			data = data[:len(data)/2]
		case strings.HasSuffix(detail, "/private"):
			return catalog.Book{}, errors.New("never-return-private-info")
		}
		return catalog.Book{Title: "临时书目", Author: "测试作者"}, os.WriteFile(dst, data, 0600)
	}
	start := func() *server.Server {
		srv, err := server.Start(store, translator.NewEngine(store, nil), bookpress.WebFS, nil, server.WithCatalogImport(download))
		if err != nil {
			t.Fatal(err)
		}
		return srv
	}
	srv := start()
	defer func() { srv.Close() }()
	post := func(input, action string, status int) storage.BookProject {
		t.Helper()
		request, _ := http.NewRequest("POST", srv.BaseURL()+"/api/zlibrary/import", strings.NewReader(input))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Origin", srv.BaseURL())
		request.Header.Set("X-PandBooks-Action", action)
		res, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != status || bytes.Contains(data, []byte("never-return-private-info")) || bytes.Contains(data, []byte("/dl/")) {
			t.Fatalf("status=%d, want %d: %s", res.StatusCode, status, data)
		}
		var out struct {
			Book storage.BookProject `json:"book"`
		}
		if status == 200 && (json.Unmarshal(data, &out) != nil || out.Book.ID == "") {
			t.Fatal("invalid import response")
		}
		return out.Book
	}
	const valid = `{"site":"z-library.sk","path":"/book/123/abc/title","format":"epub"}`
	const action = "zlibrary-import"
	post(valid, "zlibrary-search", 403)
	for _, body := range []string{
		strings.Replace(valid, "epub", "exe", 1), strings.Replace(valid, "z-library.sk", "outside.invalid", 1),
		strings.Replace(valid, "/book/", "/dl/", 1), strings.Replace(valid, "/title", "/title?a=b", 1),
		strings.Replace(valid, "/title", "/..", 1), valid + "{}", valid[:len(valid)-1] + `,"url":"https://bad.invalid"}`,
		valid[:len(valid)-1] + `,"extractMode":"paddle_ocr"}`,
	} {
		post(body, action, 400)
	}
	if calls.Load() != 0 {
		t.Fatal("invalid request caused a transfer")
	}
	for name, status := range map[string]int{"removed": 410, "unavailable": 409, "quota": 429, "invalid": 502, "broken": 502, "private": 503, "wrong": 502, "aborted": 409} {
		post(strings.Replace(valid, "title", name, 1), action, status)
	}
	if leftovers, err := os.ReadDir(filepath.Join(root, "books")); err != nil || len(leftovers) != 0 {
		t.Fatalf("leftover files: %v %v", leftovers, err)
	}
	book := post(valid, action, 200)
	if book.ZLibraryID != "123" || book.ExtractMode != "epub" || book.Author != "Jane Austen" || len(book.Chapters) != 1 {
		t.Fatalf("missing EPUB data: %+v", book)
	}
	before := calls.Load()
	srv.Close()
	srv = start()
	same := post(strings.NewReplacer("z-library.sk", "z-lib.sk", "title", "other").Replace(valid), action, 200)
	if same.ID != book.ID || calls.Load() != before {
		t.Fatal("second transfer for same edition")
	}
	if err := store.DeleteBook(book.ID); err != nil {
		t.Fatal(err)
	}
	other := post(valid, action, 200)
	if other.ID == book.ID || calls.Load() != before+1 {
		t.Fatal("could not add after removal")
	}
	pdf := post(strings.NewReplacer("epub", "pdf", "123", "456").Replace(valid), action, 200)
	if pdf.ExtractMode != "pdf_local" || pdf.ForceScan || pdf.SpreadSplit || pdf.ParseStatus != "parsing_local" || pdf.TitleOrig != "临时书目" {
		t.Fatalf("unexpected PDF options: %v", pdf)
	}
	const modern = `{"site":"z-library.sk","path":"/book/Aa0019zw9Y/first.html","format":"epub"}`
	entry := post(modern, action, 200)
	before = calls.Load()
	srv.Close()
	srv = start()
	again := post(strings.NewReplacer("z-library.sk", "z-lib.sk", "first.html", "second.html").Replace(modern), action, 200)
	if entry.ZLibraryID != "code-Aa0019zw9Y" || again.ID != entry.ID || calls.Load() != before {
		t.Fatal("a renamed modern edition was downloaded twice")
	}
	for _, book := range []storage.BookProject{other, pdf, entry} {
		src, err := os.ReadFile(filepath.Join(store.BookDir(book.ID), "source."+book.SourceFormat))
		if err != nil || !bytes.Equal(src, testbook.CatalogSample(book.SourceFormat)) {
			t.Fatal("source was modified")
		}
	}
}
