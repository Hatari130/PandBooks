package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/jpeg"
	"net/http/httptest"
	"strings"
	"testing"

	"bookpress/internal/catalog"
)

func TestSessionPageKeepsOnlyBookMetadata(t *testing.T) {
	jpg := func(width, height int) string {
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, image.NewGray(image.Rect(0, 0, width, height)), nil); err != nil {
			t.Fatal(err)
		}
		return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
	}
	small := jpg(48, 72)
	items := []catalog.Book{
		{Title: "书目 \u202e甲", Format: "epub", Path: "/book/1/abc/item?key=secret", Cover: small, Availability: catalog.Removed, Description: "not part of search"},
		{Title: "Duplicate", Path: "/book/1/abc/item"},
		{Title: "", Path: "/book/2/def/book"},
		{Title: "Untrusted", Availability: "bogus", Cover: "https://other.example/tracker", Path: "https://other.example/book/1/abc"},
		{Title: "Oversized", Cover: jpg(161, 240), Path: "/dl/1/abc"},
		{Title: strings.Repeat("字", 600), Cover: "data:image/svg+xml;base64,PHN2Zz4="},
	}
	server := &Server{baseURL: "http://127.0.0.1:12345", readCatalog: func(context.Context, string) (catalog.Page, error) {
		return catalog.Page{Items: items, Next: true}, nil
	}}
	handler := server.catalogHandler(zHTTPClient(nil))
	run := func(body string) catalog.Page {
		w := httptest.NewRecorder()
		handler(w, catalogRequest(server, body))
		var page catalog.Page
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &page) != nil || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("invalid response %d", w.Code)
		}
		if strings.Contains(w.Body.String(), "secret") || strings.Contains(w.Body.String(), "other.example") {
			t.Fatal("leaked URL or query")
		}
		return page
	}
	page := run(`{"action":"browse","site":"z-library.sk","query":"书目"}`)
	if !page.Next || len(page.Items) != 4 {
		t.Fatalf("expected 4 rows, got %d", len(page.Items))
	}
	first := page.Items[0]
	if first.Title != "书目 甲" || first.Path != "/book/1/abc/item" || first.Cover != small || first.Format != "EPUB" || first.Availability != catalog.Removed || first.Description != "" {
		t.Fatal("book metadata mismatch")
	}
	for _, book := range page.Items[1:] {
		if book.Path != "" || book.Cover != "" || book.Availability != "" || len([]rune(book.Title)) > 350 {
			t.Fatal("untrusted path, cover or oversized title")
		}
	}
	detail := run(`{"action":"detail","site":"z-library.sk","path":"/book/7/test"}`)
	if len(detail.Items) != 1 || detail.Items[0].Path != "/book/7/test" || detail.Items[0].Description == "" || detail.Next {
		t.Fatal("invalid detail payload")
	}
	last := run(`{"action":"browse","site":"z-library.sk","query":"书目","page":100}`)
	if last.Next {
		t.Fatal("page limit bypassed")
	}
}
