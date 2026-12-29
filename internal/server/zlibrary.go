package server

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"bookpress/internal/catalog"
	"golang.org/x/net/html"
)

const maxCatalogHTML = 3 << 20

type catalogBook = catalog.Book
type catalogResults = catalog.Page

var (
	errZVerify  = errors.New("网站需要登录或验证，请在内置窗口完成后重试。")
	errZNetwork = errors.New("暂时无法连接 Z-Library。请稍后重试或更换站点。")
	errZTimeout = errors.New("连接 Z-Library 超时。请重试或更换站点。")
	errZPage    = errors.New("未能读取书目，请稍后重试或更换站点。")
	errZLimit   = errors.New("网站暂时限制了搜索频率。请稍后再试。")
	zLanguage   = regexp.MustCompile(`(?i)^[a-z]{2}(-[a-z]{2,4})?$`)
	zCardID     = regexp.MustCompile(`(?i)^(?:book(?:card)?[-_]?)?([0-9]{1,24})$`)
	zCardHash   = regexp.MustCompile(`^[0-9A-Za-z_-]{1,80}$`)
)

func zSearchURL(site, query string, page int) string {
	params := url.Values{"q": {query}}
	if page > 1 {
		params.Set("page", strconv.Itoa(page))
	}
	return "https://" + site + "/s/?" + params.Encode()
}

// Never read browser state or follow redirects away from this site's search.
// Interactive verification belongs in the user's browser.
func zHTTPClient(rt http.RoundTripper) *http.Client {
	return &http.Client{
		Transport: rt,
		Timeout:   12 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			u := req.URL
			if len(via) > 3 || u.Scheme != "https" || u.User != nil || u.Host != via[0].URL.Host ||
				(u.Path != "/s" && !strings.HasPrefix(u.Path, "/s/")) {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
}

func fetchZResults(ctx context.Context, client *http.Client, link, site string, page int) (catalogResults, error) {
	var zero catalogResults
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return zero, errZNetwork
	}
	req.Header.Set("Accept", "text/html, application/xhtml+xml")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
	req.Header.Set("User-Agent", "PandBooks/1.0 (book search)")
	// Anonymous session cookies can be required for a same-site redirect.
	// The jar lives for this one search only, including its redirects.
	session := *client
	session.Jar, _ = cookiejar.New(nil)
	resp, err := session.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return zero, errZTimeout
		}
		return zero, errZNetwork
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		return zero, errZLimit
	case resp.StatusCode == 401 || resp.StatusCode == 403 || resp.StatusCode/100 == 3:
		return zero, errZVerify
	case resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusServiceUnavailable:
		return zero, errZNetwork
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxCatalogHTML+1))
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return zero, errZTimeout
		}
		return zero, errZNetwork
	}
	if len(data) > maxCatalogHTML {
		return zero, errZPage
	}
	results, err := parseZResults(data, site, page)
	if resp.StatusCode != http.StatusOK && !errors.Is(err, errZVerify) {
		return zero, errZNetwork
	}
	return results, err
}

func catalogAttr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return strings.TrimSpace(a.Val)
		}
	}
	return ""
}

func catalogText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(el *html.Node) {
		if el.Type == html.TextNode {
			b.WriteString(el.Data)
			return
		}
		switch el.Data {
		case "script", "style", "template", "noscript":
			return
		case "br":
			b.WriteByte(' ')
		}
		for child := range el.ChildNodes() {
			walk(child)
		}
	}
	walk(n)
	return strings.Join(strings.Fields(b.String()), " ")
}

// Detail links are always rebuilt against the chosen site. No arbitrary
// URL, resource, tracking parameter, or download action crosses into the UI.
func zDetailPath(raw, site string) string {
	if raw == "" || len(raw) > 8192 || strings.Contains(raw, "\\") {
		return ""
	}
	if strings.HasPrefix(raw, "book/") {
		raw = "/" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Opaque != "" || (u.Scheme != "" && u.Scheme != "https") || strings.IndexFunc(u.Path, unicode.IsControl) >= 0 {
		return ""
	}
	if host := strings.ToLower(u.Host); host != "" && host != site {
		// Localized website links sometimes point to a language subdomain.
		// Only reuse the public detail path on the user's selected origin.
		lang, ok := strings.CutSuffix(host, "."+site)
		if !ok || (lang != "www" && !zLanguage.MatchString(lang)) {
			return ""
		}
	}
	path := u.EscapedPath()
	if prefix, rest, ok := strings.Cut(strings.TrimPrefix(path, "/"), "/"); ok && strings.HasPrefix(rest, "book/") && zLanguage.MatchString(prefix) {
		path = "/" + rest
	}
	if strings.HasSuffix(path, "/") && strings.Count(path, "/") == 5 {
		path = strings.TrimSuffix(path, "/")
	}
	edition, ok := catalog.ParseDetail(path)
	if !ok {
		return ""
	}
	decoded, _ := url.PathUnescape(path)
	escaped := (&url.URL{Path: decoded}).EscapedPath()
	if edition.Hash != "" && len(escaped) > 1200 {
		return "/book/" + edition.ID + "/" + edition.Hash
	}
	if len(escaped) > catalog.MaxDetailPath {
		return ""
	}
	return escaped
}

func zNodePath(n *html.Node, site string) string {
	for _, key := range []string{"href", "data-href", "book-url", "data-book-url", "data-url", "url", "data-link", "book-link", "link"} {
		if path := zDetailPath(catalogAttr(n, key), site); path != "" {
			return path
		}
	}
	return ""
}

func zCardIdentity(n *html.Node) string {
	field := func(names ...string) string {
		for _, key := range names {
			if val := catalogAttr(n, key); val != "" {
				return val
			}
		}
		return ""
	}
	id := zCardID.FindStringSubmatch(field("book-id", "data-book-id", "data-bookid", "bookid", "book_id", "data-id", "id"))
	hash := field("book-hash", "data-book-hash", "data-bookhash", "bookhash", "book_hash", "data-hash", "hash")
	if id == nil || !zCardHash.MatchString(hash) {
		return ""
	}
	return "/book/" + id[1] + "/" + hash
}

func catalogRemoved(node *html.Node) bool {
	for _, key := range []string{"deleted", "data-deleted"} {
		v := strings.TrimSpace(catalogAttr(node, key))
		if v == "1" || strings.EqualFold(v, "true") {
			return true
		}
	}
	return false
}

func catalogResultRow(n *html.Node) bool {
	return slices.ContainsFunc(strings.Fields(catalogAttr(n, "class")), func(c string) bool {
		return c == "resItemBoxBooks" || c == "book-item"
	})
}

// A flag belongs to the edition only on the result itself, its link or
// its result row. An unrelated container may wrap many different editions.
func catalogAvailability(node *html.Node) string {
	if catalogRemoved(node) {
		return catalog.Removed
	}
	for el := node.Parent; el != nil && el.Type == html.ElementNode; el = el.Parent {
		if el.Data == "body" || catalogAttr(el, "id") == "searchResultBox" {
			break
		}
		row := catalogResultRow(el)
		if (row || el.Data == "a") && catalogRemoved(el) {
			return catalog.Removed
		}
		if row {
			break
		}
	}
	return ""
}

func readCatalogBook(node *html.Node, site string) catalogBook {
	book := catalogBook{
		Title: catalogAttr(node, "title"), Author: catalogAttr(node, "author"),
		Year: catalogAttr(node, "year"), Language: catalogAttr(node, "language"),
		Publisher: catalogAttr(node, "publisher"), Format: strings.ToUpper(catalogAttr(node, "extension")),
		Size: catalogAttr(node, "filesize"), ISBN: catalogAttr(node, "isbn"),
		Path: zNodePath(node, site),
	}
	book.Availability = catalogAvailability(node)
	for el := node.Parent; book.Path == "" && el != nil && el.Type == html.ElementNode; el = el.Parent {
		if el.Data == "body" || catalogAttr(el, "id") == "searchResultBox" {
			break
		}
		if el.Data == "a" {
			book.Path = zNodePath(el, site)
			break
		}
		if catalogResultRow(el) {
			book.Path = zNodePath(el, site)
			if book.Path == "" {
				book.Path = zCardIdentity(el)
			}
			break
		}
	}
	for child := range node.Descendants() {
		if child.Type != html.ElementNode {
			continue
		}
		switch catalogAttr(child, "slot") {
		case "title":
			if text := catalogText(child); text != "" {
				book.Title = text
			}
		case "author":
			book.Author = catalogText(child)
		}
		if book.Path == "" {
			book.Path = zNodePath(child, site)
		}
		if book.Path == "" && child.Data == "z-cover" {
			book.Path = zCardIdentity(child)
		}
	}
	if book.Path == "" {
		book.Path = zCardIdentity(node)
	}
	return book
}

func parseZResults(data []byte, site string, page int) (catalogResults, error) {
	results := catalogResults{Items: []catalogBook{}}
	doc, err := html.Parse(bytes.NewReader(data))
	if err != nil {
		return results, errZPage
	}
	var scope *html.Node
	empty := false
	for node := range doc.Descendants() {
		if node.Type != html.ElementNode {
			continue
		}
		id := catalogAttr(node, "id")
		if id == "searchResultBox" {
			scope = node
		}
		if id == "challenge-form" || id == "challenge-running" || id == "cf-challenge-running" {
			return results, errZVerify
		}
		if node.Data == "title" || node.Data == "h1" {
			title := strings.ToLower(catalogText(node))
			for _, word := range []string{"checking your browser", "just a moment", "security verification", "captcha", "verify you are human", "浏览器验证", "人机验证", "sign in to z-library"} {
				if strings.Contains(title, word) {
					return results, errZVerify
				}
			}
		}
		if node.Data == "a" || node.Data == "link" {
			u, err := url.Parse(catalogAttr(node, "href"))
			if err == nil && (u.Host == "" || u.Host == site) && (u.Path == "" || strings.HasPrefix(u.Path, "/s/")) && u.Query().Get("page") == strconv.Itoa(page+1) {
				results.Next = page < 100
			}
		}
	}
	// A page of recommendations or a changed site template must not look
	// like a successful query. Require an explicit results area or empty state.
	if scope == nil {
		scope = doc
	}
	seen := make(map[string]bool)
	for n := range scope.Descendants() {
		if n.Type == html.TextNode {
			switch strings.ToLower(strings.Trim(strings.TrimSpace(n.Data), ".!。！")) {
			case "nothing found", "no books found", "no results found", "your search did not match any documents", "未找到相关书籍", "没有找到相关书籍", "未找到结果", "没有找到结果", "未找到任何书籍":
				empty = true
			}
			continue
		}
		if n.Type != html.ElementNode || n.Data != "z-bookcard" {
			continue
		}
		// On layouts without a results id, accept only marked result rows.
		if scope == doc && (n.Parent == nil || !catalogResultRow(n.Parent)) {
			continue
		}
		book := readCatalogBook(n, site)
		if book.Title == "" || len(book.Title) > 2048 || (book.Path != "" && seen[book.Path]) {
			continue
		}
		seen[book.Path] = true
		results.Items = append(results.Items, book)
		if len(results.Items) == 100 {
			break
		}
	}
	// Older result pages may provide title links without custom card elements.
	if len(results.Items) == 0 && scope != doc && !empty {
		for n := range scope.Descendants() {
			if n.Type != html.ElementNode || n.Data != "a" {
				continue
			}
			link := zDetailPath(catalogAttr(n, "href"), site)
			if link == "" || seen[link] {
				continue
			}
			title := catalogText(n)
			if title == "" || len(title) > 2048 {
				continue
			}
			seen[link] = true
			results.Items = append(results.Items, catalogBook{Title: title, Path: link, Availability: catalogAvailability(n)})
			if len(results.Items) == 100 {
				break
			}
		}
	}
	if len(results.Items) == 0 {
		results.Next = false
		if !empty {
			return results, errZPage
		}
	}
	return results, nil
}
