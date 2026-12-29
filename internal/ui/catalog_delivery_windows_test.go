package ui

import (
	"context"
	"testing"

	"bookpress/internal/catalog"
)

func TestCatalogFileEndpoints(t *testing.T) {
	for _, raw := range []string{"https://files.example.org/epub", "https://cdn.example.net/one?a=1", "https://download.z-library.sk/files/one"} {
		if !catalogFileEndpoint(raw) {
			t.Errorf("rejected HTTPS file endpoint %s", raw)
		}
	}
	for _, raw := range []string{
		"http://files.example.net/file", "https://files.example.net:8000/file", "file:///book.epub",
		"https://127.0.0.1/book", "https://[::1]/book", "https://10.0.0.1/book", "https://host.local/book",
		"https://localhost/book", "https://intranet/book", "https://a..net/book", "https://-bad.com/book",
		"https://test@example.org/book", "data:text/plain,book", "javascript:void(0)", "https://bad.example.invalid/file",
	} {
		if catalogFileEndpoint(raw) {
			t.Errorf("unsafe file endpoint %q", raw)
		}
	}
}

func TestCatalogDeliveryPinnedToSelectedNavigation(t *testing.T) {
	const site = "https://z-library.sk"
	const page = site + "/book/Ab12Xy34Cd/city.html"
	const entry = "/dl/Other12345"
	const middle = site + "/delivery/abc"
	const end = "https://files.example.org/public.epub?demo=1"
	d := &catalogDownload{armed: true, offered: entry}
	c := &d.delivery
	if c.advance(page, entry, end, 3, true, true) || c.advance(page, entry, end, 3, false, true) ||
		c.advance(page, entry, site+"/dl/Wrong00001", 3, false, true) {
		t.Fatal("unselected navigation was trusted")
	}
	begin := func() {
		if !c.advance(page, entry, site+entry, 3, false, true) || !c.advance(page, entry, middle, 3, true, true) {
			t.Fatal("valid initial transfer refused")
		}
	}
	begin()
	if c.advance(page, entry, end, 4, true, true) || c.redirected(middle) {
		t.Fatal("redirect used an unrelated navigation")
	}
	begin()
	if c.advance(page, entry, end, 3, false, true) {
		t.Fatal("script navigation accepted as a redirect")
	}
	begin()
	if c.advance(page, entry, end, 3, true, false) {
		t.Fatal("unapproved endpoint allowed")
	}
	begin()
	if !c.advance(page, entry, end, 3, true, true) || !d.accepts(page, end) {
		t.Fatal("delivery did not match")
	}
	for _, raw := range []string{site + entry, middle, end + "0", "https://files.example.org/other.epub"} {
		if d.accepts(page, raw) {
			t.Errorf("accepted different URL %s", raw)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	w := &catalogWindow{read: &catalogRead{ctx: ctx, download: d}}
	if !w.allowFileRequest(end) || w.allowFileRequest(end+"0") {
		t.Fatal("file request scope")
	}
	cancel()
	if w.allowFileRequest(end) {
		t.Fatal("cancelled transfer retained permission")
	}
	d.close()
	if d.delivery.current != "" || d.offered != "" || d.armed {
		t.Fatal("path retained after operation")
	}
	begin()
	for i := 0; i < 5; i++ {
		if !c.advance(page, entry, middle, 3, true, true) {
			t.Fatal("premature redirect limit")
		}
	}
	if c.advance(page, entry, end, 3, true, true) || c.redirected(middle) {
		t.Fatal("loop not stopped")
	}
}

func TestCatalogOnlyRetryUnsentDetails(t *testing.T) {
	r := newCatalogRead(t.Context(), "https://z-library.sk/book/Ab12Xy34Cd/city.html")
	r.download = &catalogDownload{}
	if !r.retryDetail() || r.retryDetail() || r.connectionError() != catalog.ErrDetailNetwork {
		t.Fatal("expected exactly one preflight retry")
	}
	r.download = &catalogDownload{armed: true}
	if r.retryDetail() || r.connectionError() != catalog.ErrFileNetwork {
		t.Fatal("a file operation must not retry")
	}
	r.download = &catalogDownload{continued: true}
	if r.retryDetail() {
		t.Fatal("repeated a verified request")
	}
	r.download = &catalogDownload{}
	r.verifying = true
	if r.retryDetail() {
		t.Fatal("repeated an interactive verification")
	}
	for _, code := range []int32{0, 1, 2, 3, 4, 5, 8, 14, 15, 16, 17, 18} {
		if transientCatalogConnection(code) {
			t.Errorf("unexpected retry for WebView2 error %d", code)
		}
	}
}
