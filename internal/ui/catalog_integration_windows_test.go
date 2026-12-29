//go:build integration && windows

package ui

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"bookpress/internal/catalog"
	"bookpress/internal/storage"
	"bookpress/internal/testbook"
	"golang.org/x/sys/windows"
)

// The only HTTP origin a catalog can use is injected here in the test
// binary. The real app only accepts the fixed list of HTTPS sites.
func TestCatalogProfile(t *testing.T) {
	if phase := os.Getenv("PANDBOOKS_TEST_CATALOG_PHASE"); phase != "" {
		checkCatalogProcess(t, phase, os.Getenv("PANDBOOKS_TEST_CATALOG_ROOT"), os.Getenv("PANDBOOKS_TEST_CATALOG_SITE"))
		return
	}
	var forbidden, signins, transfers, pdfReads atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/static/selected.pdf" && r.URL.Query().Get("fixture") == "1" {
			transfers.Add(1)
			w.Header().Set("Content-Type", "application/pdf")
			w.Header().Set("Content-Disposition", "attachment; filename=synthetic.pdf")
			w.Write(testbook.CatalogSample("pdf"))
			return
		}
		t.Logf("unexpected mock request %s %s, dest=%s", r.Method, r.URL.Path, r.Header.Get("Sec-Fetch-Dest"))
		forbidden.Add(1)
	}))
	defer other.Close()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.URL.Path {
		case "/login":
			signins.Add(1)
			http.SetCookie(w, &http.Cookie{Name: "test_login", Value: "ok", Path: "/", MaxAge: 1800, HttpOnly: true, SameSite: http.SameSiteLaxMode})
			io.WriteString(w, `<script>localStorage.mock="kept";location.replace("/s/?q=first")</script>`)
		case "/result/true/true/first", "/result/true/true/second", "/result/true/true/reopened":
			io.WriteString(w, `<header><div hidden><a href="/users/logout">Log out</a></div></header>`)
		case "/result/false/false/new":
			io.WriteString(w, `<header><a href="/login">Sign in</a></header><article><a href="/logout">Log out</a></article>`)
		case "/account/guest":
			io.WriteString(w, `<header><button data-action="login">登录</button></header>`)
		case "/accepted":
			http.SetCookie(w, &http.Cookie{Name: "test_verified", Value: "yes", Path: "/", HttpOnly: true})
			http.Redirect(w, r, "/", 302)
		case "/book/122/xyz/book":
			io.WriteString(w, `<h1 id="bookTitle">城市与街道</h1><div class="authors">作者甲</div><div id="bookDescriptionBox">一段仅供测试的书目简介。</div><a href="/download">unrelated</a>`)
		case "/book/Ct00000001/edition.html", "/book/Ct00000002/" + strings.Repeat("城", 150) + ".html", "/book/Ct00000003/edition.html", "/book/Ct00000004/edition.html":
			code := strings.Split(r.URL.Path, "/")[2]
			format := "EPUB"
			if code == "Ct00000001" {
				// The first visit is a preview. Fail the import's first read
				// before an attachment exists, then allow one detail retry.
				if pdfReads.Add(1) == 2 {
					w.WriteHeader(http.StatusBadGateway)
					io.WriteString(w, "temporary gateway failure")
					return
				}
				format = "PDF"
			}
			fmt.Fprintf(w, `<h1>模拟账册</h1><div class="authors">合成作者</div>
			<div class="bookProperty property_file"><div class="property_value">%s, 2 MB</div></div>
			<div id="bookDescriptionBox">A sample text about deleted scenes. This book is not available.</div>
			<div class="recommendations"><div class="book-details-button"><a class="dlButton" href="/dl/Wrong00001">%s</a>
			<a class="dlButton disabled" href="#">已下架</a></div></div>
			<div class="book-details-button"><button class="dlButton" disabled>Loading…</button></div>
			<div class="book-actions-buttons"><div class="book-details-button"><div class="btn-group">
			<a class="dlButton" href="%s/dl/Foreign001">%s</a>
			<a class="dlButton" hidden href="/dl/Hidden0001">%s</a>
			<a class="dlButton" href="/dl/Paid000001">Premium %s</a>
			<a class="dlButton" href="/dl/Wrong00002">MOBI</a>
			<a href="/dl/Decoy00001">%s</a>`, format, format, other.URL, format, format, format, format)
			if code == "Ct00000003" {
				return
			}
			if code == "Ct00000004" {
				io.WriteString(w, `<a class="dlButton" href="/dl/Other00001">EPUB</a>`)
			}
			// A delegated handler can consume a synthetic link click without
			// starting a navigation or yielding a native download event.
			fmt.Fprintf(w, `<a class="btn btn-default dlButton addDownloadedBook" href="/dl/Dw%s" rel="nofollow">%s, 2 MB</a></div></div></div>
			<script>document.addEventListener('click',e=>{if(e.target.closest('.dlButton'))e.preventDefault()})</script>`, code[2:], format)
		case "/book/Ct00000007/edition.html", "/book/Ct00000008/edition.html":
			note := "This book is not available."
			if strings.Contains(r.URL.Path, "00000008") {
				note = "此版本已下架。"
			}
			fmt.Fprintf(w, `<h1>模拟账册</h1><div class="bookProperty property_file"><div class="property_value">PDF, 2.34 MB</div></div>
			<div class="book-actions-buttons"><div class="book-details-button">
				<a class="btn btn-primary dlButton disabled" href="#">Download</a><span>%s</span>
			</div></div>`, note)
		case "/book/Ct00000005/edition.html":
			io.WriteString(w, `<h1>模拟账册</h1><div class="authors">合成作者</div>
			<div class="book-details-button"><a class="dlButton" href="/dl/Dw00000005">EPUB, 1 MB</a></div>`)
		case "/dl/Dw00000005":
			io.WriteString(w, `<script>location.href='/dl/Changed005'</script>`)
		case "/dl/Changed005":
			w.Header().Set("Content-Type", "application/epub+zip")
			w.Header().Set("Content-Disposition", "attachment; filename=unexpected.epub")
			w.Write(testbook.CatalogSample("epub"))
		case "/dl/Dw00000002":
			http.Redirect(w, r, "/delivery/epub?fixture=1", http.StatusFound)
		case "/delivery/epub":
			http.Redirect(w, r, "/files/selected.epub?fixture=2", http.StatusTemporaryRedirect)
		case "/dl/Dw00000001":
			http.Redirect(w, r, other.URL+"/static/selected.pdf?fixture=1", http.StatusFound)
		case "/files/selected.epub":
			if _, err := r.Cookie("test_login"); err != nil {
				w.WriteHeader(401)
				return
			}
			transfers.Add(1)
			w.Header().Set("Content-Type", "application/epub+zip")
			w.Header().Set("Content-Disposition", "attachment; filename=synthetic.epub")
			w.Write(testbook.CatalogSample("epub"))
		case "/s/":
			_, err := r.Cookie("test_login")
			switch r.URL.Query().Get("q") {
			case "delayed":
				time.Sleep(180 * time.Millisecond)
				io.WriteString(w, "<div id=searchResultBox><z-bookcard title='Old page'></z-bookcard></div>")
				return
			case "slow":
				io.WriteString(w, "<main>loading</main>")
				return
			case "missing":
				io.WriteString(w, "<div id=searchResultBox>No books found.</div>")
				return
			case "denied":
				w.WriteHeader(517)
				io.WriteString(w, "<title>Access Denied | Test</title><a href='/login'>登录</a>")
				return
			case "label":
				io.WriteString(w, "<title>安全验证</title><div id=searchResultBox><z-bookcard title='安全验证'></z-bookcard></div>")
				return
			case "offline":
				w.WriteHeader(503)
				io.WriteString(w, "<title>Service unavailable</title><input hidden type=password />")
				return
			case "signin":
				io.WriteString(w, "<form><input type=password value='not-a-book'></form>")
				return
			case "checkpoint":
				if _, err := r.Cookie("test_verified"); err != nil {
					w.WriteHeader(503)
					io.WriteString(w, `<title>Just a moment...</title><form id="challenge-form">Verify you are human</form>`)
					return
				}
				io.WriteString(w, "<div id=searchResultBox><z-bookcard title='After verification' extension=pdf></z-bookcard></div>")
				return
			case "modern":
				if r.URL.Query().Get("loaded") == "" {
					w.WriteHeader(503)
					io.WriteString(w, `<title>Loading</title><script>setTimeout(()=>location.replace("/s/?q=modern&loaded=1"),1650)</script>`)
					return
				}
				io.WriteString(w, `<div id="searchResultBox">`)
				for i := 1; i <= 51; i++ {
					format, slug := "epub", "edition"
					if i == 1 {
						format = "pdf"
					}
					if i == 2 {
						slug = strings.Repeat("城", 150)
					}
					fmt.Fprintf(w, `<div class="resItemBoxBooks"><z-bookcard id="%d" href="/book/Ct%08d/%s.html" download="/dl/Dw%08d" deleted="%t" extension="%s" filesize="2 MB" year="2021" publisher="本机样书">
						<div slot="title">模拟账册 %d</div><div slot="author">合成作者</div></z-bookcard></div>`, 1000+i, i, slug, i, i == 7, format, i)
				}
				io.WriteString(w, `</div>`)
				return
			case "cards":
				io.WriteString(w, `<div id="searchResultBox">
    <z-bookcard id="123" hash="abc" title="编号" extension="pdf"></z-bookcard>
    <div class="resItemBoxBooks"><a href="/zh/book/124/def/zh.html?source=a"><z-bookcard title="外层"></z-bookcard></a></div>
    <z-bookcard id="shadowcard" title="内部" extension="epub"></z-bookcard>
    <z-bookcard data-book-id="126" data-book-hash="gh_2" title="数据"></z-bookcard>
    <z-bookcard data-href="/book/127/title/long" title="属性"></z-bookcard>
    <z-bookcard href="/book/128/abc/`+strings.Repeat("字", 220)+`.html" title="长标题"></z-bookcard>
    <z-bookcard id="property-card" title="运行时链接"></z-bookcard>
    <z-bookcard href="https://bad.invalid/book/129/ignored" title="站外"></z-bookcard>
    <z-bookcard extension="pdf" year="2005" isbn="121" author="甲" onclick="location.href='/book/400/h/pdf?drop=ref'"><span slot="title">城市</span></z-bookcard>
    <z-bookcard extension="epub" year="2020" isbn="123" author="甲" onclick="window.open('/book/401/h/epub','_blank')"><span slot="title">城市</span></z-bookcard>
    <z-bookcard extension="pdf" year="2021" isbn="126" author="甲" onclick="location.href='/book/419/h/wrong'"><span slot="title">城市</span></z-bookcard>
    </div><script>document.querySelector("#property-card").bookUrl="book/130/property";document.querySelector('#shadowcard').attachShadow({mode:'open'}).innerHTML='<a href="/book/125/inside/name">Read</a>';</script>`)
				return
			case "lazy-links":
				io.WriteString(w, `<div id="searchResultBox"><z-bookcard id="b" title="迟到的链接" extension="PDF"></z-bookcard></div><script>setTimeout(()=>document.querySelector("#b").setAttribute("href","/book/404/k/late"),1450)</script>`)
				return
			case "inline":
				if err != nil {
					w.WriteHeader(401)
					return
				}
				io.WriteString(w, `<div id="searchResultBox"></div>
				<z-bookcard title="not a result"></z-bookcard>
				<template><div class=resItemBoxBooks><z-bookcard href="/book/122/xyz/book?private=never" extension="epub" isbn="123" publisher="测试出版" filesize="2 MB" language="中文" year="2020">
				 <span slot=title>城市与街道</span><span slot=author>作者甲</span>
				 <img width=48 height=72 src="data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='48' height='72'%3E%3Crect width='48' height='72' fill='blue'/%3E%3C/svg%3E">
				</z-bookcard></div></template><a href="/s/?q=inline&amp;page=2">Next</a>
				<script>setTimeout(()=>{if(localStorage.mock==="kept")document.querySelector('#searchResultBox').append(document.querySelector('template').content)},350)</script>`)
				return
			}
			fmt.Fprintf(w, `<script>location.replace("/result/%t/"+(localStorage.mock==="kept")+"/%s")</script>`, err == nil, r.URL.Query().Get("q"))
		case "/unavailable":
			w.WriteHeader(503)
			io.WriteString(w, "<title>Verification</title>Try again later")
		case "/outside":
			http.Redirect(w, r, other.URL+"/blocked", http.StatusFound)
		case "/book/400/h/pdf", "/book/401/h/epub", "/book/402/h/blocked", "/book/403/h/quota", "/book/404/h/type", "/book/405/h/slow", "/book/406/h/auth", "/book/407/h/huge", "/book/408/h/auth":
			id := strings.Split(r.URL.Path, "/")[2]
			if id == "406" {
				if _, err := r.Cookie("test_download_gate"); err != nil {
					io.WriteString(w, `<form id="challenge-form">Confirm to continue</form>`)
					return
				}
			}
			io.WriteString(w, `<h1 id="bookTitle">模拟账册</h1><div class="authors">作者乙</div>`)
			fmt.Fprintf(w, `<a href="%s/dl/%s/key">outside</a><a href="/dl/911/key">wrong book</a><a hidden href="/dl/%s/wrong">hidden</a>`, other.URL, id, id)
			if id == "402" {
				return
			}
			if id == "403" {
				io.WriteString(w, `<div role="alert">Daily download limit reached</div>`)
			}
			fmt.Fprintf(w, `<a target="_blank" href="/dl/%s/key?single=1">Download</a>`, id)
		case "/accept-download":
			http.SetCookie(w, &http.Cookie{Name: "test_download_gate", Value: "yes", Path: "/", HttpOnly: true})
			http.Redirect(w, r, "/", 302)
		case "/confirm-attachment":
			http.SetCookie(w, &http.Cookie{Name: "test_attachment_gate", Value: "yes", Path: "/", HttpOnly: true})
			http.Redirect(w, r, "/", 302)
		case "/dl/400/key", "/dl/401/key", "/dl/404/key", "/dl/405/key", "/dl/406/key", "/dl/407/key", "/dl/408/key":
			if _, err := r.Cookie("test_attachment_gate"); err != nil && r.URL.Path == "/dl/408/key" {
				io.WriteString(w, `<form id="challenge-form">Confirm attachment</form>`)
				return
			}
			if _, err := r.Cookie("test_login"); err != nil || r.URL.Query().Get("single") != "1" {
				w.WriteHeader(401)
				return
			}
			transfers.Add(1)
			id := strings.Split(r.URL.Path, "/")[2]
			w.Header().Set("Content-Type", "application/pdf")
			w.Header().Set("Content-Disposition", "attachment; filename=ignore-me.pdf")
			if id == "401" {
				w.Header().Set("Content-Type", "application/epub+zip")
				w.Header().Set("Content-Disposition", "attachment; filename=ignore-me.epub")
			}
			if id == "404" {
				w.Header().Set("Content-Type", "text/html")
			}
			if id == "407" {
				w.Header().Set("Content-Length", "314572801")
			}
			io.WriteString(w, "only this synthetic attachment")
			if id == "405" || id == "407" {
				w.(http.Flusher).Flush()
				select {
				case <-r.Context().Done():
				case <-time.After(10 * time.Second):
				}
			}
		case "/download":
			w.Header().Set("Content-Disposition", "attachment; filename=mock.txt")
			io.WriteString(w, "test")
		default:
			if strings.HasPrefix(r.URL.Path, "/dl/") {
				forbidden.Add(1)
			}
			io.WriteString(w, "<title>Mock catalog</title>Book list")
		}
	}))
	defer site.Close()
	root := t.TempDir()
	for _, phase := range []string{"login", "resume", "guest"} {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestCatalogProfile$", "-test.v", "-test.timeout=110s")
		cmd.Env = append(os.Environ(), "PANDBOOKS_TEST_CATALOG_PHASE="+phase, "PANDBOOKS_TEST_CATALOG_ROOT="+root,
			"PANDBOOKS_TEST_CATALOG_SITE="+site.URL, "PANDBOOKS_TEST_CATALOG_DELIVERY="+other.URL, "LOCALAPPDATA="+filepath.Join(root, "Local"), "APPDATA="+filepath.Join(root, "Roaming"))
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("phase %s: %v\n%.1700s", phase, err, out)
		}
		t.Logf("isolated WebView2 process %s passed", phase)
	}
	if pdfReads.Load() != 4 {
		t.Fatalf("detail retries: %d", pdfReads.Load())
	}
	if transfers.Load() != 9 {
		t.Fatalf("unexpected number of file requests: %d", transfers.Load())
	}
	if signins.Load() != 1 || forbidden.Load() != 0 {
		t.Fatalf("logins=%d external requests=%d", signins.Load(), forbidden.Load())
	}
}

// Explicit public-homepage check only. Do not search, log in or attempt to
// solve a website challenge. Use a disposable, independent profile.
func TestCatalogPublicWindow(t *testing.T) {
	checkPublicSite(t, "public")
}

// An additional explicit opt-in. Stop at the first login/verification
// prompt, without interacting with it. Never use a user's query or profile.
func TestCatalogPublicShelf(t *testing.T) {
	checkPublicSite(t, "publicShelf")
}

func checkPublicSite(t *testing.T, phase string) {
	host := os.Getenv("PANDBOOKS_CATALOG_PROBE")
	if host == "" {
		t.Skip("no public site selected")
	}
	site := "https://" + host
	if catalogOrigin(site) != site {
		t.Fatal("unlisted site")
	}
	root := t.TempDir()
	t.Setenv("LOCALAPPDATA", filepath.Join(root, "Local"))
	t.Setenv("APPDATA", filepath.Join(root, "Roaming"))
	checkCatalogProcess(t, phase, root, site)
}

func checkCatalogProcess(t *testing.T, phase, root, site string) {
	public := phase == "public" || phase == "publicShelf"
	if !filepath.IsAbs(root) || (public && catalogOrigin(site) != site) ||
		(!public && !strings.HasPrefix(site, "http://127.0.0.1:")) {
		t.Fatal("invalid fixture")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && err != windows.Errno(1) {
		t.Fatal(err)
	}
	defer windows.CoUninitialize()
	class := windows.StringToUTF16Ptr("STATIC")
	hwnd, _, _ := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(class)), 0, wsOverlappedWindow, 0, 0, 1000, 740, 0, 0, 0, 0)
	if hwnd == 0 {
		t.Fatal("no hidden owner window")
	}
	defer procDestroyWindow.Call(hwnd)
	app := NewDesktopApp(storage.NewStore(filepath.Join(root, "books")), nil, filepath.Join(root, "WebView2"))
	app.hwnd = hwnd
	app.startupCheck = make(chan error, 1)
	activeApp = app
	defer func() { activeApp = nil }()
	origin := func(raw string) string {
		if strings.HasPrefix(raw, site+"/") {
			return site
		}
		return ""
	}
	timer, _, _ := procSetTimer.Call(0, 0, 25, 0)
	defer procKillTimer.Call(0, timer)
	pump := func(label string, done func() bool) {
		t.Helper()
		deadline := time.Now().Add(30 * time.Second)
		for !done() {
			if time.Now().After(deadline) {
				status := "no window"
				if w := app.catalog; w != nil {
					status = w.status
					if w.browser != nil && !public {
						status += " " + w.browser.stringProperty(4)
					}
				}
				t.Fatalf("timeout %s (%s)", label, status)
			}
			var m msg
			if ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0); int32(ret) <= 0 {
				t.Fatal("unexpected quit")
			}
			if m.Message == wmAppCatalog && m.Hwnd == app.hwnd {
				if public {
					wndProc(m.Hwnd, m.Message, m.WParam, m.LParam)
				} else {
					// Route the real loopback API's native dispatch to this fixture
					// before any browser navigation. No public request is made.
					app.notifyMu.Lock()
					job := app.catalogJob
					app.catalogJob = nil
					app.notifyMu.Unlock()
					if job != nil && job.closeWindow {
						job.done <- app.releaseCatalog()
						continue
					}
					if job == nil || job.read == nil || !strings.HasPrefix(job.target, "https://z-library.sk/") {
						t.Fatal("unexpected catalog job")
					}
					job.read.target = site + strings.TrimPrefix(job.target, "https://z-library.sk")
					job.done <- app.startCatalog(job.read.target, origin, job.read)
				}
				continue
			}
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}
	}
	var browser windows.Handle
	show := func(path, want string) {
		t.Helper()
		if phase == "public" {
			done := make(chan error, 1)
			go func() { done <- app.OpenCatalog(site + "/") }()
			pump("catalog command", func() bool { return len(done) > 0 })
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		} else if err := app.showCatalog(site+path, origin); err != nil {
			t.Fatal(err)
		}
		w := app.catalog
		pump(path, func() bool {
			if app.catalog == nil {
				t.Fatalf("window failed to start for %s", path)
			}
			if phase == "public" {
				return w.browser != nil && w.status != "正在打开…" && w.status != "正在加载…"
			}
			return w.browser != nil && w.browser.stringProperty(4) == site+want && w.status == ""
		})
		if visible, _, _ := procIsWindowVisible.Call(w.hwnd); visible != 0 {
			t.Fatal("test window was visible")
		}
		if browser != 0 {
			windows.CloseHandle(browser)
		}
		var pid uint32
		if err := w.browser.call(37, uintptr(unsafe.Pointer(&pid))); err != nil {
			t.Fatal(err)
		}
		browser, _ = windows.OpenProcess(windows.SYNCHRONIZE, false, pid)
	}
	read := func(path, action string, choice ...catalog.Selection) catalogReply {
		t.Helper()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		r := newCatalogRead(ctx, site+path)
		if len(choice) > 0 {
			r.choice = newCatalogChoice(choice[0])
		}
		if err := app.startCatalog(r.target, origin, r); err != nil {
			t.Fatal(err)
		}
		w := app.catalog
		if w.presented {
			t.Fatal("read displayed a window before navigation")
		}
		interacted := false
		pump("inline "+path, func() bool {
			if len(r.reply) > 0 {
				return true
			}
			if w.presented && !interacted {
				interacted = true
				switch action {
				case "verify":
					w.navigate(site + "/accepted")
				case "close":
					w.post(wmClose)
				default:
					t.Fatalf("unexpected verification for %s", path)
				}
			}
			if action == "cancel" && !r.loaded.IsZero() {
				cancel()
			}
			return false
		})
		if (action == "verify" || action == "close") && !interacted {
			t.Fatal("missing verification")
		}
		if w.presented {
			t.Fatal("website remained visible after inline search")
		}
		return <-r.reply
	}
	transfer := func(path, format string, want error) {
		t.Helper()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		file := filepath.Join(t.TempDir(), "incoming."+format)
		r := newCatalogRead(ctx, site+path)
		r.download = &catalogDownload{format: format, file: file, percent: -1}
		if err := app.startCatalog(r.target, origin, r); err != nil {
			t.Fatal(err)
		}
		w := app.catalog
		verified := false
		pump("attachment "+path, func() bool {
			if w.presented && !verified {
				if !strings.HasSuffix(path, "/auth") {
					t.Fatal("unexpected window during transfer")
				}
				verified = true
				if strings.Contains(path, "/408/") {
					w.navigate(site + "/confirm-attachment")
				} else {
					w.navigate(site + "/accept-download")
				}
			}
			if r.download.op != nil && strings.HasSuffix(path, "/slow") {
				cancel()
			}
			return len(r.reply) > 0
		})
		reply := <-r.reply
		if got := reply.err; got != want {
			t.Fatalf("%s: got %v, want %v, armed=%v status=%d", path, got, want, r.download.armed, w.httpStatus)
		}
		if w.presented || r.download.op != nil {
			t.Fatal("operation retained")
		}
		if want == nil {
			data, err := os.ReadFile(file)
			if err != nil || string(data) != "only this synthetic attachment" || len(reply.page.Items) != 1 || reply.page.Items[0].Title != "模拟账册" {
				t.Fatalf("wrong attachment %q, %v", data, err)
			}
		} else {
			// WebView2 can keep an empty placeholder until the cancellation event
			// is processed. Never publish a completed file for a rejected transfer.
			until := time.Now().Add(1500 * time.Millisecond)
			pump("cancelled transfer", func() bool {
				fi, err := os.Stat(file)
				if os.IsNotExist(err) {
					return true
				}
				if time.Now().After(until) {
					t.Fatalf("%s: file after cancellation %v %v", path, fi, err)
				}
				return false
			})
		}
	}
	closeWindow := func() {
		t.Helper()
		app.catalog.post(wmClose)
		pump("close", func() bool { return app.catalog == nil })
	}
	switch phase {
	case "publicShelf":
		end := make(chan catalogReply, 1)
		ctx, cancel := context.WithTimeout(t.Context(), 24*time.Second)
		defer cancel()
		go func() {
			page, err := app.ReadCatalog(ctx, site+"/s/?q=Pride+and+Prejudice")
			end <- catalogReply{page: page, err: err}
		}()
		var httpStatus int32
		var prompted bool
		pump("public shelf", func() bool {
			if w := app.catalog; w != nil && w.browser != nil {
				if browser == 0 {
					var pid uint32
					if w.browser.call(37, uintptr(unsafe.Pointer(&pid))) == nil {
						browser, _ = windows.OpenProcess(windows.SYNCHRONIZE, false, pid)
					}
				}
				if w.httpStatus > 0 {
					httpStatus = w.httpStatus
				}
				if w.presented && !prompted {
					prompted = true
					w.post(wmClose)
				}
			}
			return len(end) > 0
		})
		reply := <-end
		if app.catalog != nil {
			closeWindow()
		}
		t.Logf("public host=%s HTTP=%d verification=%t records=%d status=%v", site, httpStatus, prompted, len(reply.page.Items), reply.err)
		if !prompted && reply.err != nil {
			t.Errorf("catalog unavailable without a verification page")
		}
	case "public":
		show("/", "")
		w := app.catalog
		t.Logf("public host=%s, status=%q, http=%d", w.current, w.status, w.httpStatus)
		if w.httpStatus == 0 {
			t.Error("no HTTP response")
		}
		closeWindow()
	case "login":
		show("/login", "/result/true/true/first")
		pump("confirm account", func() bool { return app.catalog.accountState == "in" && len(app.CatalogSignedIn()) == 1 })
		show("/account/guest", "/account/guest")
		pump("logout", func() bool { return app.catalog.accountState == "guest" && len(app.CatalogSignedIn()) == 0 })
		closeWindow()
		show("/s/?q=second", "/result/true/true/second")
		pump("sign back in", func() bool { return len(app.CatalogSignedIn()) == 1 })
		w := app.catalog
		show("/book/123/abc/title", "/book/123/abc/title")
		if app.catalog != w {
			t.Fatal("opened a second window")
		}
		w.command(catalogBack)
		pump("back", func() bool { return w.browser.stringProperty(4) == site+"/result/true/true/second" })
		w.command(catalogForward)
		pump("forward", func() bool { return w.browser.stringProperty(4) == site+"/book/123/abc/title" })
		w.command(catalogSearch)
		pump("return to search", func() bool { return w.browser.stringProperty(4) == site+"/result/true/true/second" && w.status == "" })
		w.navigate(site + "/unavailable")
		pump("HTTP error page", func() bool {
			return w.httpStatus == 503 && strings.Contains(w.status, "HTTP 503") && w.browser.stringProperty(4) == site+"/unavailable"
		})
		w.navigate(site + "/outside")
		pump("blocked redirect", func() bool { return w.status == "已拦截站外跳转" })
		w.navigate(site + "/download")
		pump("blocked download", func() bool { return w.status == "仅浏览书目，已取消下载" })
		// A plugin can be removed with an account window still open. The
		// browser must close, but the next process must retain the profile.
		closed := make(chan error, 1)
		go func() { closed <- app.CloseCatalog() }()
		pump("detach shelf plugin", func() bool { return len(closed) > 0 })
		if err := <-closed; err != nil || app.catalog != nil || len(app.CatalogSignedIn()) != 1 {
			t.Fatalf("catalog detach did not preserve login: %v", err)
		}
	case "resume":
		if len(app.CatalogSignedIn()) != 1 {
			t.Fatal("missing account indicator after restart")
		}
		show("/s/?q=reopened", "/result/true/true/reopened")
		inline := read("/s/?q=inline", "")
		if inline.err != nil || !inline.page.Next || len(inline.page.Items) != 1 {
			t.Fatalf("failed session search %v, %d items", inline.err, len(inline.page.Items))
		}
		book := inline.page.Items[0]
		if book.Title != "城市与街道" || book.Author != "作者甲" || book.Format != "epub" || book.Path != "/book/122/xyz/book" || !strings.HasPrefix(book.Cover, "data:image/jpeg;base64,") {
			t.Fatalf("incorrect inline metadata title=%q, path=%q, cover length=%d", book.Title, book.Path, len(book.Cover))
		}
		cards := read("/s/?q=cards", "")
		expected := []string{"/book/123/abc", "/book/124/def/zh.html", "/book/125/inside/name", "/book/126/gh_2", "/book/127/title/long", "/book/128/abc", "/book/130/property", "", "", "", ""}
		if cards.err != nil || len(cards.page.Items) != len(expected) {
			t.Fatalf("expected %d cards, got %d: %v", len(expected), len(cards.page.Items), cards.err)
		}
		for i, path := range expected {
			if cards.page.Items[i].Path != path {
				t.Fatalf("card %d path=%q want %q", i, cards.page.Items[i].Path, path)
			}
		}
		for _, tc := range []struct {
			query  string
			choice catalog.Selection
			path   string
		}{
			{"cards", catalog.Selection{Title: "编号", Format: "PDF"}, "/book/123/abc"},
			{"cards", catalog.Selection{Title: "城市", Author: "甲", Format: "PDF", Year: "2005", ISBN: "121"}, "/book/400/h/pdf"},
			{"cards", catalog.Selection{Title: "城市", Author: "甲", Format: "EPUB", Year: "2020", ISBN: "123"}, "/book/401/h/epub"},
			{"lazy-links", catalog.Selection{Title: "迟到的链接", Format: "PDF"}, "/book/404/k/late"},
		} {
			resolved := read("/s/?q="+tc.query, "", tc.choice)
			if resolved.err != nil || len(resolved.page.Items) != 1 || resolved.page.Items[0].Path != tc.path {
				t.Fatalf("resolve %s: %v, %v", tc.path, resolved.err, resolved.page.Items)
			}
		}
		if a := read("/s/?q=cards", "", catalog.Selection{Title: "城市", Author: "甲", Format: "PDF"}); a.err != catalog.ErrAmbiguous {
			t.Fatalf("ambiguous edition: %v", a.err)
		}
		detail := read(book.Path, "")
		if detail.err != nil || len(detail.page.Items) != 1 || !strings.Contains(detail.page.Items[0].Description, "书目简介") {
			t.Fatalf("inline detail failed: %v", detail.err)
		}
		if reply := read("/s/?q=label", ""); reply.err != nil || len(reply.page.Items) != 1 {
			t.Fatalf("false verification %v", reply.err)
		}
		if reply := read("/s/?q=denied", ""); reply.err != catalog.ErrDenied {
			t.Fatalf("denied %v", reply.err)
		}
		if reply := read("/s/?q=offline", ""); reply.err != catalog.HTTPError(503) {
			t.Fatalf("offline %v", reply.err)
		}
		if reply := read("/s/?q=slow", "cancel"); reply.err != catalog.ErrClosed {
			t.Fatalf("cancel %v", reply.err)
		}
		pump("unload idle page", func() bool {
			w := app.catalog
			return w != nil && w.resting && !w.presented && w.browser.stringProperty(4) == "about:blank"
		})
		old := newCatalogRead(t.Context(), site+"/s/?q=delayed")
		if err := app.startCatalog(old.target, origin, old); err != nil {
			t.Fatal(err)
		}
		pump("earlier navigation started", func() bool { return old.navigation != 0 })
		if reply := read("/s/?q=missing", ""); reply.err != nil || len(reply.page.Items) != 0 {
			t.Fatalf("no results %v", reply.err)
		}
		if len(old.reply) != 1 || (<-old.reply).err != catalog.ErrClosed {
			t.Fatal("a superseded request was not cancelled")
		}
		if reply := read("/s/?q=checkpoint", "verify"); reply.err != nil || len(reply.page.Items) != 1 || reply.page.Items[0].Title != "After verification" {
			t.Fatalf("resume verification %v", reply.err)
		}
		if reply := read("/s/?q=checkpoint", ""); reply.err != nil || len(reply.page.Items) != 1 {
			t.Fatalf("repeat after verification %v", reply.err)
		}
		// A second local origin stands in for an HTTPS file host. Only a
		// redirect in the selected attachment's navigation may reach it.
		extra := os.Getenv("PANDBOOKS_TEST_CATALOG_DELIVERY")
		if !strings.HasPrefix(extra, "http://127.0.0.1:") {
			t.Fatal("invalid file host fixture")
		}
		app.catalog.fileEndpoint = func(raw string) bool { return strings.HasPrefix(raw, extra+"/") }
		checkCatalogShelfImport(t, app, pump)
		transfer("/book/Ct00000003/edition.html", "epub", catalog.ErrOffer)
		transfer("/book/Ct00000004/edition.html", "epub", catalog.ErrAmbiguous)
		transfer("/book/Ct00000005/edition.html", "epub", catalog.ErrAttachment)
		transfer("/book/Ct00000007/edition.html", "pdf", catalog.ErrUnavailable)
		transfer("/book/Ct00000008/edition.html", "pdf", catalog.ErrRemoved)
		transfer("/book/Ct00000001/edition.html", "epub", catalog.ErrInvalidFile)
		transfer("/book/400/h/pdf", "pdf", nil)
		transfer("/book/401/h/epub", "epub", nil)
		transfer("/book/402/h/blocked", "pdf", catalog.ErrOffer)
		if preview := read("/book/403/h/quota", ""); preview.err != nil || len(preview.page.Items) != 1 {
			t.Fatalf("quota blocked details: %v", preview.err)
		}
		transfer("/book/403/h/quota", "pdf", catalog.ErrQuota)
		transfer("/book/404/h/type", "pdf", catalog.ErrInvalidFile)
		transfer("/book/405/h/slow", "pdf", catalog.ErrClosed)
		transfer("/book/406/h/auth", "pdf", nil)
		transfer("/book/407/h/huge", "pdf", catalog.ErrTooLarge)
		transfer("/book/408/h/auth", "pdf", nil)
		show("/s/?q=reopened", "/result/true/true/reopened")
		if err := app.catalog.beginClear(); err != nil {
			t.Fatal(err)
		}
		pump("forget local session", func() bool { return app.catalog == nil })
	case "guest":
		if len(app.CatalogSignedIn()) != 0 {
			t.Fatal("account indicator survived clear")
		}
		if reply := read("/s/?q=signin", "close"); reply.err != catalog.ErrClosed {
			t.Fatalf("close verification %v", reply.err)
		}
		show("/s/?q=new", "/result/false/false/new")
		pump("guest", func() bool { return app.catalog.accountState == "guest" })
		closeWindow()
	default:
		t.Fatal("unknown test phase")
	}
	if browser != 0 {
		defer windows.CloseHandle(browser)
		pump("WebView2 profile flush", func() bool {
			state, _ := windows.WaitForSingleObject(browser, 0)
			return state == windows.WAIT_OBJECT_0
		})
	}
	pump("COM callback cleanup", func() bool {
		empty := true
		wvHandlers.Range(func(_, _ any) bool { empty = false; return false })
		return empty
	})
}
