package ui

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
	"unsafe"

	"bookpress/internal/catalog"
	"bookpress/internal/storage"
	"golang.org/x/sys/windows"
)

// Keep top-level login/navigation on exact HTTPS origins. This is separate
// from the server's stricter set of initial home/search/book addresses.
func catalogOrigin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Opaque != "" ||
		!slices.Contains(storage.ZLibrarySites(), u.Host) || strings.Contains(raw, `\`) {
		return ""
	}
	return "https://" + u.Host
}

func (w *catalogWindow) createBrowser(dir string) error {
	w.dataDir = dir
	return createWVEnvironment(dir, func(hr uintptr, env *wvObject) {
		if w.hwnd == 0 {
			return
		}
		if int32(hr) < 0 || env == nil || env.createController(w.hwnd, w.controllerReady) != nil {
			w.post(wmCatalogFailed)
		}
	})
}

func (w *catalogWindow) controllerReady(hr uintptr, controller *wvObject) {
	if w.hwnd == 0 {
		if controller != nil {
			_ = controller.call(24)
		}
		return
	}
	if int32(hr) < 0 || controller == nil {
		w.post(wmCatalogFailed)
		return
	}
	_ = controller.call(1) // AddRef the borrowed controller until WM_DESTROY.
	w.controller = controller
	var err error
	w.browser, err = controller.get(25) // get_CoreWebView2
	if err != nil || w.protectBrowser() != nil {
		w.post(wmCatalogFailed)
		return
	}
	w.resize()
	_ = controller.call(4, 1) // IsVisible
	w.navigate(w.target)
}

const (
	wvNavigationHandler = "9adbe429-f36d-432b-9ddc-f8881fbd76e3"
	wvNewWindowHandler  = "d4c185fe-c81c-4989-97af-2d3fa7ab5651"
)

func (w *catalogWindow) protectBrowser() error {
	profile, err := w.browser.catalogProfile(w.dataDir)
	if err != nil {
		return err
	}
	profile.release()
	settings, err := w.browser.get(3)
	if err != nil {
		return err
	}
	defer settings.release()
	ext, err := settings.query("cb56846c-4168-4d53-b04f-03b6d6796ff2") // ICoreWebView2Settings4
	if err != nil {
		return err
	}
	defer ext.release()
	// Disable web messages, script dialogs, DevTools, context menus, host
	// objects, browser shortcuts, password saving and general autofill.
	// The website never gets access to a host API.
	for _, slot := range []uintptr{6, 8, 12, 14, 16, 24, 26, 28} {
		if err := ext.call(slot, 0); err != nil {
			return err
		}
	}
	ctrl, err := w.controller.query("97d418d5-a426-4e49-a151-e1a10f327d9e") // ICoreWebView2Controller4
	if err != nil {
		return err
	}
	defer ctrl.release()
	if err := ctrl.call(37, 0); err != nil {
		return err
	} // AllowExternalDrop
	core, err := w.browser.query("7a626017-28be-49b2-b865-3ba2b3522d90") // ICoreWebView2_18
	if err != nil {
		return err
	}
	defer core.release()
	// NavigationStarting may run after Chromium has started a redirected
	// GET. Intercept document requests as well, before sending any bytes.
	// Also intercept all cleartext resources, including loopback APIs.
	for pattern, context := range map[string]uintptr{"*": 1, "http://*": 0} {
		filter := windows.StringToUTF16Ptr(pattern)
		if err := core.call(57, uintptr(unsafe.Pointer(filter)), context); err != nil {
			return err
		}
	}
	events := []struct {
		slot uintptr
		id   string
		fn   func(*wvObject)
	}{
		{7, wvNavigationHandler, w.starting},
		{15, "d33a35bf-1c49-4f98-93ab-006e0533fe1c", w.completed},
		{23, "15e1c6a3-c72a-4df3-91d7-d097fbec6bfd", func(args *wvObject) {
			_ = args.call(7, 2) // PermissionState = Deny
		}},
		{44, wvNewWindowHandler, w.newWindow},
		{55, "ab00b74c-15f1-4646-80e8-e76341d25d71", w.resourceRequested},
		{75, "efedc989-c396-41ca-83f7-07f845a55724", w.downloadStarting},
		{106, "969b3a26-d85e-4795-8199-fef57344da22", func(args *wvObject) {
			_ = args.call(7, 1) // ServerCertificateErrorAction = Cancel
			w.caption("证书无效，已停止连接")
		}},
		{117, "74f712e0-8165-43a9-a13f-0cce597e75df", func(args *wvObject) {
			_ = args.call(7, 1) // LaunchingExternalUriScheme.Cancel
			w.caption("已阻止启动外部应用")
		}},
	}
	for _, event := range events {
		if err := core.on(event.slot, event.id, event.fn); err != nil {
			return err
		}
	}
	return nil
}

func (w *catalogWindow) resourceRequested(args *wvObject) {
	req, err := args.get(3) // WebResourceRequestedEventArgs.Request
	if err == nil {
		defer req.release()
		raw := req.stringProperty(3)
		if w.origin(raw) != "" || w.allowFileRequest(raw) || ((w.clearing || w.resting) && raw == "about:blank") {
			return
		}
		// Browser-supplied fetch metadata distinguishes HTTPS verification
		// frames from top-level navigation. No form, cookie or auth reads.
		if strings.HasPrefix(raw, "https://") && isCatalogFrame(req) {
			return
		}
	}
	if w.browser == nil {
		return
	}
	core, err := w.browser.query("7a626017-28be-49b2-b865-3ba2b3522d90")
	if err != nil {
		return
	}
	defer core.release()
	env, err := core.get(67) // get_Environment
	if err != nil {
		return
	}
	defer env.release()
	reason := windows.StringToUTF16Ptr("Forbidden")
	headers := windows.StringToUTF16Ptr("Cache-Control: no-store")
	var res *wvObject
	if env.call(4, 0, 403, uintptr(unsafe.Pointer(reason)), uintptr(unsafe.Pointer(headers)), uintptr(unsafe.Pointer(&res))) == nil && res != nil {
		defer res.release()
		_ = args.call(5, uintptr(unsafe.Pointer(res))) // put_Response
	}
}

func isCatalogFrame(req *wvObject) bool {
	headers, err := req.get(9)
	if err != nil {
		return false
	}
	defer headers.release()
	name := windows.StringToUTF16Ptr("Sec-Fetch-Dest")
	var value *uint16
	if headers.call(3, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&value))) != nil || value == nil {
		return false
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(value))
	return windows.UTF16PtrToString(value) == "iframe"
}

func (w *catalogWindow) starting(args *wvObject) {
	target := args.stringProperty(3)
	if target == "about:blank" {
		// A just-finished read can queue a blank navigation before another
		// arrives. Cancel that stale unload without failing the new query.
		if !w.clearing && !w.resting {
			_ = args.call(8, 1)
		}
		return
	}
	if w.captureCatalogChoice(target) {
		_ = args.call(8, 1)
		return
	}
	var navigation uint64
	_ = args.call(9, uintptr(unsafe.Pointer(&navigation))) // NavigationId
	trusted := w.origin(target) != ""
	inTransfer := false
	if r := w.read; r != nil && r.download != nil && r.download.armed && r.download.op == nil && r.ctx.Err() == nil {
		d := r.download
		redirected := args.flag(5) // NavigationStartingEventArgs.IsRedirected
		eligible := trusted || (redirected && w.fileEndpoint != nil && w.fileEndpoint(target))
		inTransfer = d.delivery.advance(r.target, d.offered, target, navigation, redirected, eligible)
		if inTransfer && activeApp != nil {
			if !redirected {
				activeApp.postReaderMessage("catalog-progress:file")
			} else if d.delivery.hops == 1 {
				activeApp.postReaderMessage("catalog-progress:delivery")
			}
		}
	}
	if w.hwnd == 0 || w.clearing || w.resting || (!trusted && !inTransfer) {
		_ = args.call(8, 1) // NavigationStarting.Cancel
		w.caption("已拦截站外跳转")
		if r := w.read; r != nil {
			reason := r.connectionError()
			if r.download != nil && r.download.armed {
				reason = catalog.ErrAttachment
			}
			w.finishRead(catalog.Page{}, reason)
		}
		return
	}
	if r := w.read; r != nil {
		r.serial++
		r.probing = false
		r.loaded = time.Time{}
		r.navigation = navigation
		if r.download != nil {
			r.download.retryAt = time.Time{}
		}
	}
	w.httpStatus = 0
	w.caption("正在加载…")
}

func (w *catalogWindow) newWindow(args *wvObject) {
	_ = args.call(6, 1) // NewWindowRequested.Handled
	target := args.stringProperty(3)
	if w.captureCatalogChoice(target) {
		return
	}
	if w.hwnd == 0 || w.clearing || !w.presented || !args.flag(8) || w.origin(target) == "" {
		w.caption("已拦截弹窗")
		return
	}
	// Reuse this view after Invoke returns so target=_blank book links
	// keep the current session and never create unmanaged windows.
	w.next = target
	w.post(wmCatalogFollow)
}

func (w *catalogWindow) completed(args *wvObject) {
	if w.hwnd == 0 || w.browser == nil {
		return
	}
	if w.resting {
		return
	}
	source := w.browser.stringProperty(4)
	if w.clearing {
		if source == "about:blank" && args.flag(3) && !w.clearStarted {
			w.clearStarted = true
			if w.browser.clearProfile(w.dataDir, w.cleared) != nil {
				w.cleared(false)
			}
		}
		return
	}
	if r := w.read; r != nil {
		var nav uint64
		if r.navigation == 0 || args.call(5, uintptr(unsafe.Pointer(&nav))) != nil || nav != r.navigation {
			return
		}
	}
	if event, err := args.query("fdf8b738-ee1e-4db2-a329-8d7d7b74d792"); err == nil {
		defer event.release()
		_ = event.call(6, uintptr(unsafe.Pointer(&w.httpStatus))) // NavigationCompletedEventArgs2.HttpStatusCode
	}
	if r := w.read; r != nil {
		// WebView2 also reports a document connection abort when it hands
		// off a successful attachment. Only interpret this as a failed GET
		// before the file navigation has been armed.
		if r.download != nil && !r.download.armed && !args.flag(3) && w.httpStatus == 0 {
			var code int32
			_ = args.call(4, uintptr(unsafe.Pointer(&code))) // WebErrorStatus
			if transientCatalogConnection(code) {
				if !r.retryDetail() {
					w.finishRead(catalog.Page{}, r.connectionError())
				}
				return
			}
		}
		if r.download != nil && r.download.armed {
			// Attachments normally cancel a document navigation. Their terminal
			// state is reported by DownloadOperation instead.
			if r.download.op != nil {
				return
			}
			if !args.flag(3) && w.httpStatus == 0 {
				r.loaded = time.Now()
				r.next = time.Now().Add(750 * time.Millisecond)
				return
			}
		}
		if w.origin(source) == "" || (!args.flag(3) && w.httpStatus == 0) {
			w.finishRead(catalog.Page{}, r.connectionError())
			return
		}
		w.current = w.origin(source)
		r.loaded = time.Now()
		r.next = time.Time{}
		w.post(wmCatalogProbe)
	}
	if w.read == nil && args.flag(3) {
		w.pollAccount()
	}
	// Chromium can report IsSuccess=false even when a 403/503 page
	// contains an interactive verification prompt. Leave the page intact.
	if origin := w.origin(source); origin != "" && w.httpStatus >= 400 && w.status == "正在加载…" {
		w.current = origin
		w.caption(fmt.Sprintf("HTTP %d · 请查看页面提示，或用「切换站点」重试", w.httpStatus))
		return
	}
	if !args.flag(3) {
		if w.status == "正在加载…" {
			w.caption("连接未完成，请刷新或切换站点")
		}
		return
	}
	if origin := w.origin(source); origin != "" {
		w.current = origin
		w.caption("")
	}
}

func (w *catalogWindow) navigate(target string) {
	if w.hwnd == 0 || w.clearing || w.origin(target) == "" {
		return
	}
	w.target = target
	if w.browser != nil && w.browser.navigate(target) != nil {
		w.caption("无法打开页面，请刷新重试")
		w.finishRead(catalog.Page{}, w.read.connectionError())
	}
}

func (w *catalogWindow) beginClear() error {
	if w.browser == nil || w.clearing {
		return errors.New("窗口尚未就绪")
	}
	// First unload all website scripts, so they cannot recreate storage
	// while the profile is being cleared.
	if w.read != nil {
		w.finishRead(catalog.Page{}, catalog.ErrClosed)
		w.resting = false
		w.present()
	}
	w.clearing = true
	w.caption("正在清除本机登录…")
	_ = w.browser.call(43) // Stop
	_ = w.controller.call(4, 0)
	if err := w.browser.navigate("about:blank"); err != nil {
		w.cleared(false)
		return err
	}
	return nil
}

func (w *catalogWindow) cleared(ok bool) {
	if w.hwnd == 0 {
		return
	}
	if ok {
		w.post(wmCatalogCleared)
	} else {
		w.post(wmCatalogClearError)
	}
}

func (w *catalogWindow) resize() {
	if w.controller == nil || w.hwnd == 0 {
		return
	}
	var bounds rect
	if ok, _, _ := procGetClientRect.Call(w.hwnd, uintptr(unsafe.Pointer(&bounds))); ok != 0 {
		_ = w.controller.call(6, uintptr(unsafe.Pointer(&bounds))) // put_Bounds (Windows x64)
	}
}

func (w *catalogWindow) release() {
	w.hwnd = 0
	if w.controller != nil {
		_ = w.controller.call(24) // Close releases the registered event handlers.
		w.controller.release()
		w.controller = nil
	}
	if w.browser != nil {
		w.browser.release()
		w.browser = nil
	}
}
