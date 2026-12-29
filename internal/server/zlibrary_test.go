package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type catalogRoundTrip func(*http.Request) (*http.Response, error)

func (rt catalogRoundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return rt(req) }

const catalogSample = `<!doctype html><html><head>
<title>Books</title><script>window.bad=true</script>
<link rel="next" href="/s/?q=Jane&amp;page=2"></head><body>
<z-bookcard title="outside results"></z-bookcard>
<div id="searchResultBox"><div class="resItemBoxBooks">
<z-bookcard href="/book/123/ab71/pride-and-prejudice.html?ref=1#part" isbn="978-0-14-143951-8"
 year="1813" language="English" extension="epub" filesize="2 MB" publisher="A &amp; B">
 <div slot="title"><a href="#">Pride <em>and</em> Prejudice</a><script>never</script></div>
 <span slot="author"><a>Jane Austen</a></span><img src="https://images.invalid/a.jpg">
</z-bookcard></div>
<z-bookcard href="/book/123/ab71/pride-and-prejudice.html" title="Duplicate"></z-bookcard>
<z-bookcard href="https://other.example/book/111/t6/title.html" extension="pdf" author="张三" title="公版汉译"></z-bookcard>
</div></body></html>`

func catalogResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func TestCatalogCardAddressVariants(t *testing.T) {
	const site = "z-library.sk"
	data := `<div id="searchResultBox">
 <a href="/zh/book/1/aaa/title.html?s=ref"><z-bookcard title="外层"></z-bookcard></a>
 <z-bookcard book-id="2" book-hash="b_b" title="编号"></z-bookcard>
 <z-bookcard data-href="https://zh.z-library.sk/book/3/cc/one/" title="语言"></z-bookcard>
 <z-bookcard id="book_4" hash="d-d" title="属性"></z-bookcard>
 <z-bookcard title="内部"><a href="/author/8"></a><a href="/book/5/ee/b"></a></z-bookcard>
 <z-bookcard title="无链接" extension="pdf"></z-bookcard>
 <z-bookcard title="保留元数据" data-url="https://foreign.example/book/6/ff/title"></z-bookcard>
 <z-bookcard title="不接受下载地址" data-href="/dl/7/a" id="7" hash="../dl"></z-bookcard>
 </div>`
	out, err := parseZResults([]byte(data), site, 1)
	expected := []string{"/book/1/aaa/title.html", "/book/2/b_b", "/book/3/cc/one", "/book/4/d-d", "/book/5/ee/b", "", "", ""}
	if err != nil || len(out.Items) != len(expected) {
		t.Fatalf("page: %v %v", out, err)
	}
	for i, row := range out.Items {
		if row.Path != expected[i] {
			t.Errorf("item %d path %q", i, row.Path)
		}
	}
	if long := zDetailPath("/book/18/ff/"+strings.Repeat("书", 180)+".html", site); long != "/book/18/ff" {
		t.Errorf("long title: %s", long)
	}
	for _, raw := range []string{"https://user@zh.z-library.sk/book/1/h", "https://zh.z-library.sk.evil/book/1/h", "http://zh.z-library.sk/book/1/h", "https://zh.z-library.sk:9999/book/1/h", "/zh/book/1/a/../", "/dl/1/b", "/book/1/b/%2e%2e"} {
		if zDetailPath(raw, site) != "" {
			t.Errorf("rejected link was accepted: %s", raw)
		}
	}
}

func TestCatalogPublicCodeRoutes(t *testing.T) {
	const site = "z-library.sk"
	const path = "/book/Ab12Xy34Cd/%E5%9F%8E.html"
	for _, link := range []string{path, "/zh" + path, "https://zh." + site + path + "?tracking=1#part", "/book/Ab12Xy34Cd/城.html"} {
		if got := zDetailPath(link, site); got != path {
			t.Errorf("incorrect public path %q", got)
		}
	}
	long := "/book/Ab12Xy34Cd/" + strings.Repeat("城", 150) + ".html"
	if got := zDetailPath(long, site); !strings.HasSuffix(got, ".html") || len(got) < 1200 || zDetailPath(got, site) != got {
		t.Fatal("lost the localized part of the public path")
	}
	for _, bad := range []string{
		"https://user@z-library.sk" + path, "https://other.example" + path, "http://z-library.sk" + path,
		"/book/Ab12Xy34Cd/", "/book/Ab12Xy34Cd/title", "/book/Ab12Xy34Cd/hidden/index.html",
		"/book/Ab12Xy34C/title.html", "/book/Ab12Xy34Cd1/title.html", "/book/Ab12Xy34Cd/..%2fhidden.html",
		"/book/Ab12Xy34Cd/name%5Cfile.html", "/book/Ab12Xy34Cd/bad%3Fquery.html", "/book/Ab12Xy34Cd/bad%23part.html",
		"/book/Ab12Xy34Cd/bad%0Aline.html", "/dl/Ab12Xy34Cd", "/book/Ab12Xy34Cd/" + strings.Repeat("书", 400) + ".html",
	} {
		if zDetailPath(bad, site) != "" {
			t.Errorf("accepted invalid link %.80s", bad)
		}
	}
	html := `<div id="searchResultBox"><z-bookcard href="` + path + `" id="1789" download="/dl/Other12345" extension="epub">
		<div slot="title">城市样书</div></z-bookcard></div>`
	out, err := parseZResults([]byte(html), site, 1)
	if err != nil || len(out.Items) != 1 || out.Items[0].Path != path {
		t.Fatal("card path was lost")
	}
	data, _ := json.Marshal(out)
	if strings.Contains(string(data), "Other12345") {
		t.Fatal("file address reached the shelf")
	}
}

func TestRemovedEditionMetadata(t *testing.T) {
	html := `<div id="searchResultBox">
	<z-bookcard href="/book/Ab12Xy34Cd/gone.html" title="Film Style" extension="pdf" download="/dl/ShouldStay" deleted="1"></z-bookcard>
	<z-bookcard href="/book/Ab12Xy34Ce/kept.html" title="Removed from display" extension="pdf" deleted="false"></z-bookcard>
	<z-bookcard href="/book/Ab12Xy34Cf/zero.html" title="正常版本" extension="epub" deleted="0"></z-bookcard>
	<z-bookcard href="/book/Ab12Xy34Cg/old.html" title="旧版" extension="epub" data-deleted="True"></z-bookcard>
	<div class="book-item" deleted="true"><div><z-bookcard href="/book/Ab12Xy34Ch/title.html" title="嵌套书目"></z-bookcard></div></div>
	<div deleted="true"><z-bookcard href="/book/Ab12Xy34Ci/title.html" title="无关标记"></z-bookcard></div>
	</div>`
	got, err := parseZResults([]byte(html), "z-library.sk", 1)
	if err != nil || len(got.Items) != 6 {
		t.Fatalf("metadata: %v", err)
	}
	for i, want := range []string{"removed", "", "", "removed", "removed", ""} {
		if got.Items[i].Availability != want || got.Items[i].Path == "" {
			t.Errorf("availability at %d", i)
		}
	}
	if body, _ := json.Marshal(got); strings.Contains(string(body), "ShouldStay") {
		t.Fatal("file attribute was exported")
	}
}

func TestRemovedEditionWithOnlyTitleLinks(t *testing.T) {
	got, err := parseZResults([]byte(`<div id="searchResultBox"><a href="/book/Ab12Xy34Cd/gone.html" data-deleted="1">Film Style</a></div>`), "z-library.sk", 1)
	if err != nil || len(got.Items) != 1 || got.Items[0].Availability != "removed" {
		t.Fatalf("availability missing from title links: %+v, %v", got, err)
	}
}

func TestZLibraryInlineSearch(t *testing.T) {
	s := &Server{baseURL: "http://127.0.0.1:12345"}
	queries := 0
	client := zHTTPClient(catalogRoundTrip(func(r *http.Request) (*http.Response, error) {
		queries++
		if r.Method != "GET" || r.URL.String() != "https://z-library.sk/s/?q=Jane+%26+%E7%AE%80" {
			t.Fatalf("wrong outgoing search %s %s", r.Method, r.URL)
		}
		for _, h := range []string{"Authorization", "Cookie", "Origin", "Referer", "X-PandBooks-Action"} {
			if r.Header.Get(h) != "" {
				t.Fatalf("shared %s with catalog", h)
			}
		}
		return catalogResponse(200, catalogSample), nil
	}))
	handler := s.catalogHandler(client)
	r := catalogRequest(s, `{"action":"search","site":"z-library.sk","query":"Jane & 简","page":1}`)
	r.Header.Set("Authorization", "Bearer test-secret")
	r.Header.Set("Cookie", "local=dummy")
	w := httptest.NewRecorder()
	handler(w, r)
	var got catalogResults
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 200 || len(got.Items) != 2 || !got.Next || queries != 1 {
		t.Fatalf("unexpected catalog %d %s, %v", w.Code, w.Body, err)
	}
	want := catalogBook{Title: "Pride and Prejudice", Author: "Jane Austen", Language: "English",
		Year: "1813", Format: "EPUB", Size: "2 MB", ISBN: "978-0-14-143951-8", Publisher: "A & B", Path: "/book/123/ab71/pride-and-prejudice.html"}
	if got.Items[0] != want || got.Items[1].Path != "" || got.Items[1].Title != "公版汉译" {
		t.Fatalf("unexpected records %#v", got)
	}
}

func TestZLibrarySameSiteCookieLastsOnlyOneSearch(t *testing.T) {
	const site = "z-library.sk"
	visits := 0
	client := zHTTPClient(catalogRoundTrip(func(r *http.Request) (*http.Response, error) {
		visits++
		if visits%2 == 1 {
			if len(r.Cookies()) != 0 {
				t.Fatal("reused an earlier search session")
			}
			resp := catalogResponse(307, "")
			resp.Header.Set("Location", "/s/?q=Austen")
			resp.Header.Add("Set-Cookie", "anonymous=test; Secure; Path=/")
			return resp, nil
		}
		cookie, err := r.Cookie("anonymous")
		if err != nil || cookie.Value != "test" {
			t.Fatal("lost same-site session on redirect")
		}
		return catalogResponse(200, catalogSample), nil
	}))
	for i := 0; i < 2; i++ {
		if _, err := fetchZResults(t.Context(), client, zSearchURL(site, "Austen", 1), site, 1); err != nil {
			t.Fatal(err)
		}
	}
	if visits != 4 || client.Jar != nil {
		t.Fatal("unexpected shared session")
	}
}

func TestZLibraryUnavailableIsNotAnEmptyShelf(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		want   error
	}{
		{503, "<title>Checking your browser ...</title>", errZVerify},
		{200, "<title>Just a moment...</title>", errZVerify},
		{403, "", errZVerify},
		{401, "", errZVerify},
		{429, "", errZLimit},
		{503, "unavailable", errZNetwork},
		{200, "<main>new site design</main>", errZPage},
		{200, `<div id="searchResultBox"></div><z-bookcard title="Popular"></z-bookcard>`, errZPage},
		{200, `<div id="searchResultBox">No results found.</div>`, nil},
		{200, `<div id="searchResultBox">没有找到相关书籍</div>`, nil},
		{200, strings.Repeat("x", (3<<20)+1), errZPage},
	} {
		client := zHTTPClient(catalogRoundTrip(func(r *http.Request) (*http.Response, error) {
			return catalogResponse(tc.status, tc.body), nil
		}))
		data, err := fetchZResults(t.Context(), client, "https://z-lib.sk/s/?q=x", "z-lib.sk", 1)
		if err != tc.want || len(data.Items) > 0 || (err == nil && data.Items == nil) {
			t.Fatalf("status=%d got %#v %v, expected %v", tc.status, data, err, tc.want)
		}
	}
}

func TestZLibraryNoOffsiteRedirects(t *testing.T) {
	for _, dest := range []string{"https://other.example/s/?q=x", "http://z-lib.sk/s/?q=x", "/login", "/challenge", "/download/2", "https://z-lib.sk:8443/s/", "https://user@z-lib.sk/s/"} {
		calls := 0
		client := zHTTPClient(catalogRoundTrip(func(r *http.Request) (*http.Response, error) {
			calls++
			response := catalogResponse(307, "")
			response.Header.Set("Location", dest)
			return response, nil
		}))
		_, err := fetchZResults(t.Context(), client, "https://z-lib.sk/s/?q=x", "z-lib.sk", 1)
		if !errors.Is(err, errZVerify) || calls != 1 {
			t.Errorf("dest=%s calls=%d err=%v", dest, calls, err)
		}
	}
}

func TestZLibraryDetailAndPage(t *testing.T) {
	for _, path := range []string{
		"/book/243/aaaa/name.html", "/download/123", "/book/243/aaaa/..", "/book/243/aaaa/%2e%2e",
		"/book/243/aaaa/..%2F", "/book/243/aaaa/%00", "/book/243/aaaa/name.html?target=foo",
		"https://untrusted.example/book/456/bbbb/name.html", "//bad.example",
	} {
		if valid := zDetailPath(path, "z-lib.sk") == path; valid != (path == "/book/243/aaaa/name.html") {
			t.Errorf("unexpected path validation %q", path)
		}
	}
	if got := zSearchURL("z-library.sk", "简 & Jane", 2); got != "https://z-library.sk/s/?page=2&q=%E7%AE%80+%26+Jane" {
		t.Fatal(got)
	}
}

func TestZLibrarySearchDeadlineAndCancellation(t *testing.T) {
	client := zHTTPClient(catalogRoundTrip(func(r *http.Request) (*http.Response, error) {
		<-r.Context().Done()
		return nil, r.Context().Err()
	}))
	client.Timeout = 10 * time.Millisecond
	_, err := fetchZResults(t.Context(), client, "https://z-lib.sk/s/?q=x", "z-lib.sk", 1)
	if err != errZTimeout {
		t.Fatalf("expected timeout, got %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = fetchZResults(ctx, client, "https://z-lib.sk/s/?q=x", "z-lib.sk", 1)
	if err == nil || err == errZTimeout {
		t.Fatalf("unexpected cancellation: %v", err)
	}
}
