package ui

import (
	"context"
	_ "embed"
	"encoding/json"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"bookpress/internal/catalog"
	"golang.org/x/sys/windows"
)

//go:embed catalog_offer.js
var catalogOfferScript string

//go:embed catalog_import.js
var catalogImportScript string

type catalogDownload struct {
	format, file, offered               string
	book                                catalog.Book
	delivery                            catalogDelivery
	retryAt                             time.Time
	retried                             bool
	armed, interruptedByGate, continued bool
	op                                  *wvObject
	received                            int64
	percent                             int
}

func (a *DesktopApp) DownloadCatalog(ctx context.Context, detail, format, destination string) (catalog.Book, error) {
	if (format != "pdf" && format != "epub") || !filepath.IsAbs(destination) ||
		filepath.Base(destination) != "incoming."+format || !matchesCatalogTarget(detail, detail) || !strings.HasPrefix(detail, catalogOrigin(detail)+"/book/") {
		return catalog.Book{}, catalog.ErrOffer
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	r := newCatalogRead(ctx, detail)
	r.download = &catalogDownload{format: format, file: destination, percent: -1}
	if err := a.dispatchCatalog(detail, r); err != nil {
		return catalog.Book{}, catalog.ErrWindow
	}
	select {
	case reply := <-r.reply:
		if reply.err != nil {
			return catalog.Book{}, reply.err
		}
		if len(reply.page.Items) != 1 {
			return catalog.Book{}, catalog.ErrTransfer
		}
		return reply.page.Items[0], nil
	case <-ctx.Done():
		// Let the UI timer abort the native transfer before the caller cleans up.
		select {
		case <-r.reply:
		case <-time.After(2 * time.Second):
		}
		return catalog.Book{}, catalog.ErrClosed
	}
}

// Only a path observed on the verified book page may be armed. A new-style
// file code is independent of its detail code and cannot be reconstructed.
var codedAttachment = regexp.MustCompile(`^/dl/[0-9A-Za-z]{10}$`)

func validCatalogOffer(detail, path string) bool {
	target, err := url.Parse(detail)
	if err != nil || target.User != nil || target.Host == "" || len(path) > 2048 || strings.ContainsAny(path, "?#\\") {
		return false
	}
	edition, ok := catalog.ParseDetail(target.EscapedPath())
	if !ok {
		return false
	}
	if edition.Hash == "" {
		return codedAttachment.MatchString(path)
	}
	decoded, err := url.PathUnescape(path)
	if err != nil || strings.ContainsAny(decoded, "\\\x00?#") || strings.Count(decoded, "/") != strings.Count(path, "/") {
		return false
	}
	file := strings.Split(decoded, "/")
	if len(file) < 3 || file[0] != "" || (file[1] != "dl" && file[1] != "download") || file[2] != edition.ID {
		return false
	}
	for _, part := range file {
		if part == "." || part == ".." {
			return false
		}
	}
	return true
}

// The first request must be the same-origin link pinned before navigation.
func matchesCatalogFile(detail, raw, offered string) bool {
	if !validCatalogOffer(detail, offered) {
		return false
	}
	target, _ := url.Parse(detail)
	got, err := url.Parse(raw)
	return err == nil && got.Scheme == target.Scheme && got.Host == target.Host && got.User == nil &&
		got.Opaque == "" && got.EscapedPath() == offered
}

func catalogOfferFor(format string) string {
	arg, _ := json.Marshal(format)
	return "(" + catalogOfferScript + ")(" + string(arg) + ")"
}

// The probe has no click, form submission or navigation. Only the path (no
// query or fragment) is held in memory on the native UI thread until completion.
func catalogOfferProbe(format string) string {
	return "(({state,path})=>({state,path}))(" + catalogOfferFor(format) + ")"
}

func (w *catalogWindow) requestFile(book catalog.Book) {
	r := w.read
	d := r.download
	if d.armed || d.op != nil || r.ctx.Err() != nil {
		return
	}
	switch book.Availability {
	case catalog.Removed:
		w.finishRead(catalog.Page{}, catalog.ErrRemoved)
		return
	case catalog.Unavailable:
		w.finishRead(catalog.Page{}, catalog.ErrUnavailable)
		return
	}
	if book.Format != "" {
		format, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(book.Format)), ",")
		if format != d.format {
			w.finishRead(catalog.Page{}, catalog.ErrInvalidFile)
			return
		}
	}
	source := w.browser.stringProperty(4)
	if !matchesCatalogTarget(r.target, source) {
		w.finishRead(catalog.Page{}, catalog.ErrNoMatch)
		return
	}
	serial := r.serial
	r.probing = true
	err := w.browser.runCatalogScript(catalogOfferProbe(d.format), func(raw string) {
		if w.read != r || w.browser == nil || r.serial != serial || d.op != nil {
			return
		}
		r.probing = false
		if r.ctx.Err() != nil {
			w.finishRead(catalog.Page{}, catalog.ErrClosed)
			return
		}
		if w.browser.stringProperty(4) != source {
			return
		}
		var offer struct {
			State string `json:"state"`
			Path  string `json:"path"`
		}
		if json.Unmarshal([]byte(raw), &offer) != nil {
			w.finishRead(catalog.Page{}, catalog.ErrOffer)
			return
		}
		switch offer.State {
		case "login":
			w.requireVerification()
			return
		case "ambiguous":
			w.finishRead(catalog.Page{}, catalog.ErrAmbiguous)
			return
		case "ready":
			if !validCatalogOffer(r.target, offer.Path) {
				w.finishRead(catalog.Page{}, catalog.ErrOffer)
				return
			}
		default:
			// A site's download button may appear shortly after the book title.
			if time.Since(r.loaded) > 4*time.Second {
				w.finishRead(catalog.Page{}, catalog.ErrOffer)
			}
			return
		}
		d.book = catalog.Book{Title: book.Title, Author: book.Author}
		d.offered = offer.Path
		w.activateCatalogOffer(source)
	})
	if err != nil {
		w.finishRead(catalog.Page{}, catalog.ErrWindow)
	}
}

func (w *catalogWindow) activateCatalogOffer(source string) {
	r := w.read
	d := r.download
	u, err := url.Parse(source)
	if err != nil {
		w.finishRead(catalog.Page{}, catalog.ErrOffer)
		return
	}
	expected, _ := json.Marshal(map[string]string{"origin": u.Scheme + "://" + u.Host, "page": u.EscapedPath(), "path": d.offered})
	script := "(" + catalogImportScript + ")(" + catalogOfferFor(d.format) + "," + string(expected) + ")"
	serial := r.serial
	d.armed, r.probing = true, true
	r.until = time.Now().Add(60 * time.Second)
	err = w.browser.runCatalogScript(script, func(raw string) {
		if w.read != r || w.browser == nil || r.serial != serial || d.op != nil {
			return
		}
		r.probing = false
		if raw != `"started"` {
			w.finishRead(catalog.Page{}, catalog.ErrOffer)
		}
	})
	if err != nil {
		w.finishRead(catalog.Page{}, catalog.ErrWindow)
	}
}

func (w *catalogWindow) downloadStarting(args *wvObject) {
	r := w.read
	if r == nil || r.download == nil || !r.download.armed || r.download.op != nil ||
		w.clearing || w.resting || r.ctx.Err() != nil {
		_ = args.call(5, 1) // DownloadStarting.Cancel
		w.caption("仅浏览书目，已取消下载")
		return
	}
	op, err := args.get(3)
	if err != nil {
		_ = args.call(5, 1)
		w.finishRead(catalog.Page{}, catalog.ErrTransfer)
		return
	}
	reject := func(reason error) {
		_ = args.call(5, 1)
		op.release()
		w.finishRead(catalog.Page{}, reason)
	}
	if !r.download.accepts(r.target, op.stringProperty(9)) {
		reject(catalog.ErrAttachment)
		return
	}
	mime, _, _ := strings.Cut(strings.ToLower(op.stringProperty(11)), ";")
	switch strings.TrimSpace(mime) {
	case "application/pdf", "application/x-pdf":
		if r.download.format != "pdf" {
			reject(catalog.ErrInvalidFile)
			return
		}
	case "application/epub+zip", "application/epub", "application/zip", "application/x-zip-compressed":
		if r.download.format != "epub" {
			reject(catalog.ErrInvalidFile)
			return
		}
	case "application/octet-stream", "binary/octet-stream", "application/force-download", "application/download", "":
	default:
		reject(catalog.ErrInvalidFile)
		return
	}
	var total int64
	if op.call(12, uintptr(unsafe.Pointer(&total))) != nil {
		reject(catalog.ErrTransfer)
		return
	}
	if total > catalog.MaxSourceBytes {
		reject(catalog.ErrTooLarge)
		return
	}
	file, err := windows.UTF16PtrFromString(r.download.file)
	if err != nil || args.call(7, uintptr(unsafe.Pointer(file))) != nil || args.call(9, 1) != nil {
		reject(catalog.ErrTransfer)
		return
	}
	r.download.op = op
	r.until = time.Now().Add(90 * time.Second)
	w.hide()
}

// All ICoreWebView2DownloadOperation calls remain on the owning STA.
func (d *catalogDownload) close() {
	d.offered = ""
	d.delivery = catalogDelivery{}
	d.armed = false
	if d.op != nil {
		_ = d.op.call(18) // Cancel
		d.op.release()
		d.op = nil
	}
}

func (w *catalogWindow) pollDownload() {
	r := w.read
	d := r.download
	op := d.op
	var state int32
	var received, total int64
	if op.call(16, uintptr(unsafe.Pointer(&state))) != nil ||
		op.call(13, uintptr(unsafe.Pointer(&received))) != nil ||
		op.call(12, uintptr(unsafe.Pointer(&total))) != nil {
		w.finishRead(catalog.Page{}, catalog.ErrTransfer)
		return
	}
	if received > catalog.MaxSourceBytes || total > catalog.MaxSourceBytes {
		w.finishRead(catalog.Page{}, catalog.ErrTooLarge)
		return
	}
	switch state {
	case 0: // In progress
		if received > d.received {
			d.received = received
			r.until = time.Now().Add(90 * time.Second)
		}
		pct := 0
		if total > 0 {
			pct = int(min(99, received*100/total))
		}
		if pct != d.percent && activeApp != nil {
			d.percent = pct
			activeApp.postReaderMessage("catalog-download:" + strconv.Itoa(pct))
		}
	case 2: // Completed
		path := op.stringProperty(15)
		op.release()
		d.op = nil
		if received <= 0 || (total > 0 && received != total) || !strings.EqualFold(filepath.Clean(path), filepath.Clean(d.file)) {
			w.finishRead(catalog.Page{}, catalog.ErrTransfer)
			return
		}
		w.finishRead(catalog.Page{Items: []catalog.Book{d.book}}, nil)
	default:
		w.finishRead(catalog.Page{}, catalog.ErrTransfer)
	}
}
