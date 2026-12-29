package ui

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"bookpress/internal/storage"
)

func TestOnlyClearDedicatedCatalogProfile(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "ZLibrary")
	for _, name := range []string{"ZLibrary", "WebView2", "ZLibrary-backup", "Other"} {
		actual := filepath.Join(base, name, "EBWebView", "Default")
		if err := os.MkdirAll(actual, 0700); err != nil {
			t.Fatal(err)
		}
		if isolatedCatalogProfile(dir, actual) != (name == "ZLibrary") {
			t.Fatalf("unexpected profile scope: %s", name)
		}
	}
	if isolatedCatalogProfile(dir, dir) || isolatedCatalogProfile(dir, "") || isolatedCatalogProfile(dir, base) {
		t.Fatal("invalid catalog directory accepted")
	}
}

func TestMatchCatalogRedirects(t *testing.T) {
	const site = "https://z-library.sk"
	for _, tt := range []struct {
		want, got string
		ok        bool
	}{
		{"/s/?q=two+words", "/s/two%20words", true},
		{"/s/?q=Austen&page=2", "/s/Austen/?page=2", true},
		{"/s/?q=Jane", "/s/?q=Jane&page=1&session=ignored", true},
		{"/s/?q=other", "/s/?q=Jane", false},
		{"/s/?q=Jane&page=2", "/s/?q=Jane", false},
		{"/s/?q=Jane", "/account", false},
		{"/book/1/abc/item", "/book/1/abc/renamed?secret=drop", true},
		{"/book/1/abc/item", "/book/2/abc/item", false},
		{"/book/1/abc", "/book/1/other", false},
		{"/book/Ab12Xy34Cd/city.html", "/book/Ab12Xy34Cd/%E5%9F%8E.html?tracking=0", true},
		{"/book/Ab12Xy34Cd/city.html", "/book/ab12Xy34Cd/city.html", false},
		{"/book/Ab12Xy34Cd/city.html", "/book/Ab12Xy34Cd/extra/page.html", false},
		{"/book/1234567890/city.html", "/book/1234567890/old/city.html", false},
	} {
		if matchesCatalogTarget(site+tt.want, site+tt.got) != tt.ok {
			t.Errorf("unexpected match %s -> %s", tt.want, tt.got)
		}
	}
	if matchesCatalogTarget(site+"/s/?q=Jane", "https://other.example/s/?q=Jane") {
		t.Fatal("cross-origin redirect accepted")
	}
}

func TestCatalogAttachmentMatchesEdition(t *testing.T) {
	const page = "https://z-library.sk/book/123/hash/title"
	for _, link := range []string{"https://z-library.sk/dl/123/file?once=1", "https://z-library.sk/download/123"} {
		u, _ := url.Parse(link)
		if !matchesCatalogFile(page, link, u.EscapedPath()) {
			t.Errorf("rejected selected book: %s", link)
		}
	}
	for _, link := range []string{
		"https://z-library.sk/dl/1234/file", "https://z-library.sk/dl/124/file",
		"https://z-library.sk/download/123/../124/file", "https://z-library.sk/download/123/%2e%2e/name",
		"https://z-library.sk/dl/123/file%5c..", "https://z-library.sk/download",
		"https://z-library.sk/book/123/hash", "https://z-lib.sk/dl/123/file",
		"http://z-library.sk/dl/123/file", "https://other@z-library.sk/dl/123/file",
		"https://unlisted.invalid/dl/123/file", "file:///dl/123/book", "blob:https://z-library.sk/dl/123/file",
	} {
		u, _ := url.Parse(link)
		if matchesCatalogFile(page, link, u.EscapedPath()) {
			t.Errorf("accepted unselected file: %s", link)
		}
	}
}

func TestCatalogBoundOffer(t *testing.T) {
	const origin = "https://z-library.sk"
	const page = origin + "/book/Ab12Xy34Cd/city.html"
	const pinned = "/dl/Other12345"
	if !matchesCatalogFile(page, origin+pinned, pinned) {
		t.Fatal("rejected the matching action with a distinct file code")
	}
	for _, link := range []string{
		origin + "/dl/Ab12Xy34Cd", origin + "/dl/Other12346", origin + "/dl/other12345", origin + pinned + "/wrong",
		"https://z-lib.sk" + pinned, "https://guest@z-library.sk" + pinned, "http://z-library.sk" + pinned,
	} {
		if matchesCatalogFile(page, link, pinned) {
			t.Errorf("accepted mismatched attachment %s", link)
		}
	}
	for _, bad := range []string{"", "/dl/abc", "/dl/Other12345/sub", "/dl/Other12345?x=1", "/read/Other12345", "/dl/..%2Fhidden", "https://z-library.sk" + pinned} {
		if validCatalogOffer(page, bad) {
			t.Errorf("accepted invalid offer %q", bad)
		}
	}
	if matchesCatalogFile(page, origin+pinned, "") || matchesCatalogFile(origin+"/book/123/hash/title", origin+pinned, pinned) {
		t.Fatal("unbound attachment")
	}
}

func TestCatalogOrigin(t *testing.T) {
	for _, host := range storage.ZLibrarySites() {
		base := "https://" + host
		for _, path := range []string{"/", "/s/?q=%E4%B9%A6", "/book/12/abc#preview", "/login?next=%2Fs%2F"} {
			if origin := catalogOrigin(base + path); origin != base {
				t.Errorf("origin %q for %q", origin, base+path)
			}
		}
	}
	for _, raw := range []string{
		"https://z-library.sk.invalid", "https://z-library.sk:12345/", "https://z-library.sk./", "https://user@z-lib.sk/",
		"http://z-lib.sk/", "//z-library.sk", "file:///books", "about:blank", "javascript:void(0)",
		"https://127.0.0.1/", "https://z-lib.sk@127.0.0.1", "https://z-lib.sk\\@example.org", "https://a.z-library.gy/",
	} {
		if got := catalogOrigin(raw); got != "" {
			t.Errorf("permitted %q: %s", raw, got)
		}
	}
}
