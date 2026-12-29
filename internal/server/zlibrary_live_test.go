//go:build integration

package server

import (
	"net/http"
	"os"
	"slices"
	"testing"

	"bookpress/internal/storage"
)

// Opt in with one listed hostname. Ordinary desktop and web tests stay local.
// Never send a library title, access token or cookie in this availability check.
func TestZLibraryPublicCatalog(t *testing.T) {
	site := os.Getenv("PANDBOOKS_CATALOG_PROBE")
	if site == "" {
		t.Skip("no public site selected")
	}
	if !slices.Contains(storage.ZLibrarySites(), site) {
		t.Fatal("unknown site")
	}
	link := zSearchURL(site, "Pride and Prejudice", 1)
	client := zHTTPClient(catalogRoundTrip(func(r *http.Request) (*http.Response, error) {
		response, err := http.DefaultTransport.RoundTrip(r)
		if err == nil {
			t.Logf("HTTP %d", response.StatusCode)
			if dest, e := response.Location(); e == nil {
				t.Logf("redirect host %q, path is search=%t", dest.Hostname(), dest.Path == "/s/")
			}
		}
		return response, err
	}))
	results, err := fetchZResults(t.Context(), client, link, site, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(results.Items) == 0 {
		t.Fatal("expected at least one edition")
	}
	t.Logf("Received %d book records from %s", len(results.Items), site)
}
