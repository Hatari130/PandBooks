package ui

import (
	"context"
	_ "embed"
	"encoding/json"
	"net/url"
	"strings"
	"time"

	"bookpress/internal/catalog"
)

//go:embed catalog_page.js
var catalogPageScript string

//go:embed catalog_account.js
var catalogAccountScript string

func catalogSnapshotFor(arg string, activate bool) string {
	flag := "false"
	if activate {
		flag = "true"
	}
	return "((wanted,allowTitleClick) => ({account:" + catalogAccountScript + ",...(" + catalogPageScript + ")}))(" + arg + "," + flag + ")"
}

var catalogSnapshotScript = catalogSnapshotFor("null", false)

const (
	catalogPollTimer     = 2
	catalogIdleTimer     = 3
	catalogLoadTimeout   = 30 * time.Second
	catalogVerifyTimeout = 5 * time.Minute
)

type catalogReply struct {
	page catalog.Page
	err  error
}

// After dispatch only the native UI thread mutates these fields. The HTTP
// handler can cancel through ctx, and receives exactly one buffered reply.
type catalogRead struct {
	ctx                         context.Context
	target                      string
	download                    *catalogDownload
	choice                      *catalogChoice
	reply                       chan catalogReply
	until, loaded, next         time.Time
	probing, verifying, resumed bool
	navigation, serial          uint64
}

func newCatalogRead(ctx context.Context, target string) *catalogRead {
	return &catalogRead{ctx: ctx, target: target, reply: make(chan catalogReply, 1)}
}

// ReadCatalog navigates in the separate website profile, hidden by default.
// No cookie ever passes through the server, its settings or the shelf.
func (a *DesktopApp) ReadCatalog(ctx context.Context, target string) (catalog.Page, error) {
	return a.readCatalog(ctx, target, nil)
}

func (a *DesktopApp) readCatalog(ctx context.Context, target string, choice *catalogChoice) (catalog.Page, error) {
	ctx, cancel := context.WithTimeout(ctx, catalogVerifyTimeout+2*catalogLoadTimeout)
	defer cancel()
	r := newCatalogRead(ctx, target)
	r.choice = choice
	if err := a.dispatchCatalog(target, r); err != nil {
		return catalog.Page{}, catalog.ErrWindow
	}
	select {
	case reply := <-r.reply:
		return reply.page, reply.err
	case <-ctx.Done():
		return catalog.Page{}, catalog.ErrTimeout
	}
}

func (w *catalogWindow) finishRead(page catalog.Page, err error) {
	r := w.read
	if r == nil {
		return
	}
	w.read = nil
	if r.download != nil {
		r.download.close()
	}
	_, _, _ = procKillTimer.Call(w.hwnd, catalogPollTimer)
	w.resting = true
	w.hide()
	w.target, w.search, w.next = "", "", ""
	r.reply <- catalogReply{page: page, err: err}
	// Leave callbacks before stopping navigation or discarding the page.
	w.post(wmCatalogRest)
}

// Keep the browser session briefly for paging and opening details. Unload
// the website straight away. The idle view cannot open popups or navigate.
func (w *catalogWindow) rest() {
	if !w.resting || w.read != nil || w.presented || w.hwnd == 0 {
		return
	}
	if w.browser == nil {
		_, _, _ = procDestroyWindow.Call(w.hwnd)
		return
	}
	_ = w.browser.call(43) // Stop
	_ = w.browser.navigate("about:blank")
	if ok, _, _ := procSetTimer.Call(w.hwnd, catalogIdleTimer, 90000, 0); ok == 0 {
		w.post(wmClose)
	}
}

// Compare the page with the user's original intent after redirects. A
// different query, old page, recommendation or another book must not replace it.
func matchesCatalogTarget(expected, source string) bool {
	want, err := url.Parse(expected)
	if err != nil {
		return false
	}
	got, err := url.Parse(source)
	if err != nil || want.User != nil || want.Scheme != got.Scheme || want.Host != got.Host || got.User != nil {
		return false
	}
	if strings.HasPrefix(want.Path, "/book/") {
		selected, valid := catalog.ParseDetail(want.EscapedPath())
		actual, ok := catalog.ParseDetail(got.EscapedPath())
		return valid && ok && selected == actual
	}
	if want.Path != "/s/" || want.Query().Get("q") == "" {
		return false
	}
	q := want.Query().Get("q")
	path := strings.TrimSuffix(got.Path, "/")
	if !((path == "/s" && got.Query().Get("q") == q) || path == "/s/"+q) {
		return false
	}
	page := func(u *url.URL) string {
		p := u.Query().Get("page")
		if p == "" {
			return "1"
		}
		return p
	}
	return page(want) == page(got)
}

// NavigationCompleted can precede client-side rendering. Poll only while
// waiting for one explicitly requested page, with at most one script in flight.
func (w *catalogWindow) pollCatalog() {
	r := w.read
	if r == nil || w.clearing {
		return
	}
	now := time.Now()
	if r.ctx.Err() != nil {
		w.finishRead(catalog.Page{}, catalog.ErrClosed)
		return
	}
	if now.After(r.until) {
		w.finishRead(catalog.Page{}, catalog.ErrTimeout)
		return
	}
	if r.download != nil && r.download.op != nil {
		w.pollDownload()
		return
	}
	if d := r.download; d != nil && !d.retryAt.IsZero() {
		if !now.Before(d.retryAt) {
			d.retryAt = time.Time{}
			w.navigate(r.target)
		}
		return
	}
	if w.browser == nil || r.loaded.IsZero() || r.probing || now.Before(r.next) {
		return
	}
	source := w.browser.stringProperty(4)
	if w.origin(source) == "" {
		w.finishRead(catalog.Page{}, r.connectionError())
		return
	}
	script := catalogSnapshotScript
	if c := r.choice; c != nil {
		if w.captureCatalogChoice(source) {
			return
		}
		if !c.clicked.IsZero() && now.Sub(c.clicked) > 4*time.Second {
			w.finishRead(catalog.Page{}, catalog.ErrNoLink)
			return
		}
		if w.httpStatus < 400 && matchesCatalogTarget(r.target, source) && now.Sub(r.loaded) >= 900*time.Millisecond {
			c.active = true
			script = c.observe
			if c.clicked.IsZero() {
				script = c.activate
			}
		}
	}
	serial := r.serial
	r.probing = true
	err := w.browser.runCatalogScript(script, func(raw string) {
		if w.read != r || r.serial != serial || w.browser == nil || (r.download != nil && r.download.op != nil) {
			return
		}
		r.probing = false
		if r.ctx.Err() != nil {
			w.finishRead(catalog.Page{}, catalog.ErrClosed)
			return
		}
		if source != w.browser.stringProperty(4) {
			return
		}
		w.handleCatalogPage(source, raw)
	})
	if err != nil {
		w.finishRead(catalog.Page{}, catalog.ErrWindow)
	}
}

// Network failures before and after opening the file link have different
// implications for the user's download quota.
func (r *catalogRead) connectionError() error {
	if r == nil || r.download == nil {
		return catalog.ErrNetwork
	}
	if r.download.armed {
		return catalog.ErrFileNetwork
	}
	return catalog.ErrDetailNetwork
}

// Only a failed, read-only detail GET can be retried. Once a file link is
// selected the server may count it, even if no attachment has arrived.
func (r *catalogRead) retryDetail() bool {
	d := r.download
	if d == nil || d.retried || d.armed || d.offered != "" || d.op != nil || d.continued ||
		r.verifying || r.ctx.Err() != nil || !strings.Contains(r.target, "/book/") {
		return false
	}
	d.retried = true
	d.retryAt = time.Now().Add(800 * time.Millisecond)
	r.loaded = time.Time{}
	r.navigation = 0
	r.until = d.retryAt.Add(catalogLoadTimeout)
	if activeApp != nil {
		activeApp.postReaderMessage("catalog-progress:retry-detail")
	}
	return true
}

// COREWEBVIEW2_WEB_ERROR_STATUS. Never retry authentication, certificate,
// cancellation, policy or redirect failures.
func transientCatalogConnection(code int32) bool {
	switch code {
	case 6, 7, 9, 10, 11, 12, 13: // unreachable, timeout, connection loss or DNS
		return true
	default:
		return false
	}
}

func (w *catalogWindow) requireVerification() {
	r := w.read
	if d := r.download; d != nil && d.armed {
		if d.continued {
			w.finishRead(catalog.Page{}, catalog.ErrVerify)
			return
		}
		d.interruptedByGate = true
	}
	if !w.presented {
		r.verifying = true
		r.until = time.Now().Add(catalogVerifyTimeout)
		w.caption("请在网页完成登录或验证，完成后自动返回书架")
		w.present()
		if activeApp != nil {
			activeApp.postReaderMessage("catalog-progress:verify")
		}
	}
	r.next = time.Now().Add(800 * time.Millisecond)

}

type catalogSnapshot struct {
	State   string `json:"state"`
	Account string `json:"account"`
	Quota   bool   `json:"quota"`
	catalog.Page
}

func (w *catalogWindow) handleCatalogPage(source, raw string) {
	r := w.read
	var view catalogSnapshot
	if len(raw) > 4<<20 {
		w.finishRead(catalog.Page{}, catalog.ErrPage)
		return
	}
	if json.Unmarshal([]byte(raw), &view) != nil {
		view.State = "unknown"
	}
	if w.httpStatus == 401 {
		w.reportAccount(source, "guest")
	} else if w.httpStatus < 400 {
		w.reportAccount(source, view.Account)
	}
	r.next = time.Now().Add(280 * time.Millisecond)
	if view.State == "denied" {
		w.finishRead(catalog.Page{}, catalog.ErrDenied)
		return
	}
	if view.Quota && r.download != nil {
		w.finishRead(catalog.Page{}, catalog.ErrQuota)
		return
	}
	if w.httpStatus == 429 {
		w.finishRead(catalog.Page{}, catalog.ErrLimited)
		return
	}
	// HTTP 403/503 alone may just mean an unavailable site. Show a window
	// only for an actual login/verification page or an authentication request.
	if view.State == "verify" || (w.httpStatus == 401 && (r.download != nil || (view.State != "ready" && view.State != "empty"))) {
		if r.choice != nil {
			r.choice.active = false
		}
		w.requireVerification()
		return
	}
	match := matchesCatalogTarget(r.target, source)
	if r.choice != nil && match && w.httpStatus < 400 {
		w.handleCatalogChoice(view)
		return
	}
	if r.download != nil && match && view.State == "ready" && len(view.Items) == 1 && w.httpStatus < 400 {
		d := r.download
		if d.interruptedByGate {
			// A login page replaced the response before any attachment existed.
			// Resume on the same verified detail once, never after a transfer.
			if d.continued {
				w.finishRead(catalog.Page{}, catalog.ErrVerify)
				return
			}
			d.armed, d.interruptedByGate, d.continued = false, false, true
			d.offered = ""
			d.delivery = catalogDelivery{}
			r.loaded = time.Now()
			r.until = r.loaded.Add(catalogLoadTimeout)
			w.hide()
		}
		if d.armed {
			// The document remains in place when the link starts an attachment.
			// Never request the file again while waiting for DownloadStarting.
			if time.Since(r.loaded) > 10*time.Second {
				reason := catalog.ErrFileNetwork
				if d.delivery.navigation == 0 {
					reason = catalog.ErrNoNavigation
				}
				w.finishRead(catalog.Page{}, reason)
			}
			return
		}
		w.requestFile(view.Items[0])
		return
	}
	if r.download == nil && r.choice == nil && match && (view.State == "ready" || view.State == "empty") {
		if view.State == "empty" && len(view.Items) == 0 && !strings.Contains(r.target, "/book/") {
			w.finishRead(catalog.Page{Items: []catalog.Book{}}, nil)
		} else if view.State == "ready" && len(view.Items) > 0 && len(view.Items) <= 100 {
			w.finishRead(view.Page, nil)
		} else {
			w.finishRead(catalog.Page{}, catalog.ErrPage)
		}
		return
	}
	// Some sites finish login at their account/home screen. Resume the exact
	// pending page once. Do not submit forms, click challenges or retry in a loop.
	if r.verifying && !r.resumed && !match && view.State == "other" && w.httpStatus < 400 && time.Since(r.loaded) > 650*time.Millisecond {
		r.resumed = true
		w.hide()
		r.loaded = time.Time{}
		r.until = time.Now().Add(catalogLoadTimeout)
		w.next = r.target
		w.post(wmCatalogFollow)
		return
	}
	// A transient 503 can be an interstitial that completes its own
	// navigation. Wait for that navigation without reloading or clicking.
	if w.httpStatus == 503 && time.Since(r.loaded) < 10*time.Second {
		return
	}
	if w.httpStatus >= 400 && time.Since(r.loaded) > 1200*time.Millisecond {
		if (w.httpStatus == 502 || w.httpStatus == 504) && match && r.retryDetail() {
			return
		}
		w.finishRead(catalog.Page{}, catalog.HTTPError(w.httpStatus))
		return
	}
	if time.Since(r.loaded) > 5*time.Second {
		if r.download != nil && r.download.armed {
			w.finishRead(catalog.Page{}, catalog.ErrFilePage)
		} else if r.verifying && !match {
			w.finishRead(catalog.Page{}, catalog.ErrVerify)
		} else {
			w.finishRead(catalog.Page{}, catalog.ErrPage)
		}
	}
}
