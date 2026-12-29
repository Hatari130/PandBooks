package catalog

import (
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const MaxDetailPath = 3072

var (
	legacyBook       = regexp.MustCompile(`^/book/([0-9]{1,24})/([0-9A-Za-z_-]{1,80})(?:/[^/?#\\]*)?$`)
	codedBook        = regexp.MustCompile(`^/book/([0-9A-Za-z]{10})/[^/?#\\]+\.html$`)
	encodedSeparator = regexp.MustCompile(`(?i)%(?:2f|5c)`)
)

// Edition identifies the public book page, independent of its translated title.
// Legacy pages use an ID and hash. Newer pages use a single case-sensitive code.
// Neither representation identifies a download URL.
type Edition struct {
	ID   string
	Hash string
}

// Key preserves older shelf entries and avoids collisions with numeric codes.
func (e Edition) Key() string {
	if e.Hash == "" && e.ID != "" {
		return "code-" + e.ID
	}
	return e.ID
}

// ParseDetail only accepts an escaped path without an origin, query or fragment.
func ParseDetail(escaped string) (Edition, bool) {
	if encodedSeparator.MatchString(escaped) {
		return Edition{}, false
	}
	path, err := url.PathUnescape(escaped)
	if err != nil || !utf8.ValidString(path) || strings.IndexFunc(path, unicode.IsControl) >= 0 ||
		strings.HasSuffix(path, "/..") || strings.HasSuffix(path, "/.") {
		return Edition{}, false
	}
	if m := legacyBook.FindStringSubmatch(path); m != nil {
		return Edition{ID: m[1], Hash: m[2]}, true
	}
	if m := codedBook.FindStringSubmatch(path); m != nil && len(escaped) <= MaxDetailPath {
		return Edition{ID: m[1]}, true
	}
	return Edition{}, false
}
