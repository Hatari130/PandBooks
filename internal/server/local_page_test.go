package server

import (
	"bytes"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Exercise cache keys and request rejection without requiring any OS OCR pack.
func TestLocalPageCacheBoundToBookAndSource(t *testing.T) {
	s, b := readerFixture(t)
	dir := s.store.BookDir(b.ID)
	file := filepath.Join(dir, "source.pdf")
	if err := os.WriteFile(file, []byte("local-only sample"), 0600); err != nil {
		t.Fatal(err)
	}
	src, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(dir, "ocr-pages")
	if err := os.Mkdir(cache, 0700); err != nil {
		t.Fatal(err)
	}
	saved := filepath.Join(cache, fmt.Sprintf("v1-%x-%x-1-2-300x420.json", src.Size(), src.ModTime().UnixNano()))
	write := func(value string) {
		t.Helper()
		if err := os.WriteFile(saved, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	call := func(method, rev, query, ct string, body []byte, want int) string {
		t.Helper()
		path := "/api/ocr/page?bookId=" + b.ID + "&revision=" + rev + "&" + query
		req := httptest.NewRequest(method, path, bytes.NewReader(body))
		req.Header.Set("Content-Type", ct)
		rec := httptest.NewRecorder()
		s.handleLocalPage(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %d, expected %d: %s", path, rec.Code, want, rec.Body)
		}
		return strings.TrimSpace(rec.Body.String())
	}
	const right = "page=1&side=2&width=300&height=420"
	const imageType = "application/octet-stream"
	const content = `{"width":300,"height":420,"language":"zh-Hans","lines":[[{"x":11,"y":22,"w":14,"h":16,"text":"复用"}]]}`
	read := func(q string) string { return call("GET", b.ParseRevision, q, "", nil, 200) }
	if read(right) != "null" {
		t.Fatal("unexpected cache hit")
	}
	write(content)
	if !strings.Contains(read(right), "复用") {
		t.Fatal("missed cached scan")
	}
	for _, other := range []string{"page=1&side=1&width=300&height=420", "page=2&side=2&width=300&height=420", "page=1&side=2&width=301&height=420"} {
		if read(other) != "null" {
			t.Fatal("scan cache reused on different page or geometry")
		}
	}
	call("GET", "old", right, "", nil, 409)
	call("POST", b.ParseRevision, right, "application/json", nil, 415)
	call("POST", b.ParseRevision, right, imageType, []byte{42}, 400)
	call("POST", b.ParseRevision, right, imageType, make([]byte, 300*420+1), 400)
	call("GET", b.ParseRevision, "page=1&side=invalid&width=300&height=420", "", nil, 400)
	call("GET", b.ParseRevision, "page=1&side=2&width=4096&height=4096", "", nil, 400)
	write("{malformed")
	if read(right) != "null" {
		t.Fatal("damaged cache was trusted")
	}
	write(content)
	if err := os.WriteFile(file, []byte("new local sample content"), 0600); err != nil {
		t.Fatal(err)
	}
	if read(right) != "null" {
		t.Fatal("reused cache for replaced source")
	}
}
