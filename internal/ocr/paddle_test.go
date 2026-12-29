package ocr

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestOCRPollingResults(t *testing.T) {
	for _, tc := range []struct {
		code int
		body string
		want string
		gone bool
	}{
		{200, `{"data":{"state":"done","extractProgress":{"totalPages":23},"resultUrl":{"jsonUrl":"mock-url"}}}`, "mock-url", false},
		{200, `{"data":{"state":"failed","errorMsg":"not readable"}}`, "", true},
		{200, `{"data":{"state":"done"}}`, "", false},
		{404, "", "", true},
		{401, "", "", false},
	} {
		client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: tc.code, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
		})}
		url, n, err := pollJob(t.Context(), client, "local-id", "test", func(string) {})
		if url != tc.want || (tc.want == "") != (err != nil) || errors.Is(err, ErrJobGone) != tc.gone || (url != "" && n != 23) {
			t.Fatalf("%+v -> %s, %d, %v", tc, url, n, err)
		}
	}
}

func TestDownloadRejectsIncompleteResults(t *testing.T) {
	const page = `{"result":{"layoutParsingResults":[{"markdown":{"text":"A page of text."}}]}}`
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/bad":
			fmt.Fprintln(w, page)
			fmt.Fprint(w, `{"result":`)
		case "/empty":
			fmt.Fprint(w, `{"result":{}}`)
		case "/truncated":
			w.Header().Set("Content-Length", "2000")
			fmt.Fprintln(w, page)
		case "/valid":
			fmt.Fprintln(w, page)
			fmt.Fprintln(w, page)
		case "/img", "/noimg":
			fmt.Fprintf(w, `{"result":{"layoutParsingResults":[{"markdown":{"text":"![](foo.png)","images":{"foo.png":"http://%s%s/file"}}}]}}`, r.Host, r.URL.Path)
		case "/img/file":
			fmt.Fprint(w, "image bytes")
		default:
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()
	for _, path := range []string{"/bad", "/empty", "/missing", "/truncated", "/noimg", "/img", "/valid"} {
		t.Run(strings.TrimPrefix(path, "/"), func(t *testing.T) {
			dir := t.TempDir()
			pages, err := downloadPagesAndImages(t.Context(), mock.Client(), mock.URL+path, dir, func(string) {})
			switch path {
			case "/valid":
				if err != nil || len(pages) != 2 {
					t.Fatalf("expected two pages: %v %v", pages, err)
				}
			case "/img":
				data, readErr := os.ReadFile(filepath.Join(dir, "p0000_foo.png"))
				if err != nil || readErr != nil || string(data) != "image bytes" || len(pages) != 1 || pages[0].MD != "![](imgs/p0000_foo.png)" {
					t.Fatalf("missing image: %v %v %v", pages, readErr, err)
				}
			default:
				if err == nil || len(pages) != 0 {
					t.Fatalf("unexpected partial success: %+v %v", pages, err)
				}
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := downloadImages(ctx, mock.Client(), []imgTask{{URL: mock.URL + "/img/file", Dst: filepath.Join(t.TempDir(), "img")}}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
}

func TestOCRPageRangesWithBlankAndJoinedPages(t *testing.T) {
	makePage := func(n int, text string) pageResult {
		return pageResult{PageNum: n, MD: text, Blocks: []layoutBlock{{Label: "text", Text: text}}}
	}
	var pages []pageResult
	for i := 1; i <= 44; i++ {
		line := fmt.Sprintf("Here is the body on page %d.", i)
		if i == 1 || i == 5 || i == 22 {
			line = ""
		}
		if i == 7 {
			line = "This phrase ends with a hyphen-"
		}
		if i == 8 {
			line = "ated word."
		}
		pages = append(pages, makePage(i, line))
	}
	ch, _ := assemblePagesToChapters(pages, "Example")
	if len(ch) != 3 || ch[0].StartPage != 2 || ch[0].EndPage != 22 || ch[1].StartPage != 23 || ch[1].EndPage != 42 || ch[2].EndPage != 44 {
		t.Fatalf("wrong physical page ranges: %+v", ch)
	}
	body := fmt.Sprint(ch[0].Blocks)
	if !strings.Contains(body, "hyphenated word.") {
		t.Fatalf("cross-page join: %s", body)
	}
	chinese, _ := assemblePagesToChapters([]pageResult{
		makePage(1, "# 第一章 开始\n\n电影的叙事"),
		makePage(2, "方式有很多种。"),
		makePage(3, "# 第二章 结尾\n\n电影的结尾。"),
	}, "Sample")
	if len(chinese) != 2 || chinese[0].TitleOrig != "第一章 开始" || !strings.Contains(fmt.Sprint(chinese[0].Blocks), "叙事方式") {
		t.Fatalf("CJK: %+v", chinese)
	}
}
