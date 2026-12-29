package ui

import (
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"bookpress/internal/brand"
	"bookpress/internal/catalog"
	"bookpress/internal/storage"
	"golang.org/x/sys/windows"
)

const (
	wmCatalogFailed = 0x8000 + 211 + iota
	wmCatalogFollow
	wmCatalogCleared
	wmCatalogClearError
	wmCatalogProbe
	wmCatalogRest
)

const (
	catalogBack = 3101 + iota
	catalogForward
	catalogReload
	catalogHome
	catalogSearch
	catalogForget
	catalogClose
	catalogChooseSite = 3200
)

var (
	procCreateMenu    = user32.NewProc("CreateMenu")
	procSetWindowText = user32.NewProc("SetWindowTextW")
	procGetClientRect = user32.NewProc("GetClientRect")
	procGetWindowRect = user32.NewProc("GetWindowRect")
	procMessageBox    = user32.NewProc("MessageBoxW")
	procSetTimer      = user32.NewProc("SetTimer")
	procKillTimer     = user32.NewProc("KillTimer")
	catalogClass      sync.Once
	errCatalogBusy    = errors.New("Z-Library window unavailable")
)

type catalogRequest struct {
	closeWindow bool
	read        *catalogRead
	target      string
	done        chan error
}

// OpenCatalog is called by a loopback HTTP handler. Pass no Go pointers, book
// titles or account data through Windows messages. Only the UI thread uses COM.
func (a *DesktopApp) OpenCatalog(target string) error {
	return a.dispatchCatalog(target, nil)
}

func (a *DesktopApp) dispatchCatalog(target string, read *catalogRead) error {
	if catalogOrigin(target) == "" {
		return errors.New("invalid Z-Library address")
	}
	return a.queueCatalog(&catalogRequest{target: target, read: read})
}

// CloseCatalog detaches the native website when its extension is disabled.
// Keep the profile, local books and edition identifiers intact.
func (a *DesktopApp) CloseCatalog() error {
	return a.queueCatalog(&catalogRequest{closeWindow: true})
}

func (a *DesktopApp) queueCatalog(job *catalogRequest) error {
	job.done = make(chan error, 1)
	a.notifyMu.Lock()
	if a.hwnd == 0 || a.closing || a.catalogJob != nil {
		a.notifyMu.Unlock()
		return errCatalogBusy
	}
	a.catalogJob = job
	ok, _, _ := procPostMessageW.Call(a.hwnd, wmAppCatalog, 0, 0)
	if ok == 0 {
		a.catalogJob = nil
	}
	a.notifyMu.Unlock()
	if ok == 0 {
		return errCatalogBusy
	}
	select {
	case err := <-job.done:
		return err
	case <-time.After(5 * time.Second):
		a.notifyMu.Lock()
		if a.catalogJob == job {
			a.catalogJob = nil
		}
		a.notifyMu.Unlock()
		return errCatalogBusy
	}
}

func (a *DesktopApp) handleCatalog() {
	a.notifyMu.Lock()
	job := a.catalogJob
	a.catalogJob = nil
	a.notifyMu.Unlock()
	if job == nil {
		return
	}
	if job.closeWindow {
		job.done <- a.releaseCatalog()
		return
	}
	job.done <- a.startCatalog(job.target, catalogOrigin, job.read)
}

// Only the UI thread can destroy this Win32 window. wmDestroy also releases
// its browser, callbacks and timers. Do not interrupt a clear or an import.
func (a *DesktopApp) releaseCatalog() error {
	w := a.catalog
	if w == nil {
		return nil
	}
	if w.clearing || (w.read != nil && w.read.ctx.Err() == nil) {
		return errCatalogBusy
	}
	if ok, _, _ := procDestroyWindow.Call(w.hwnd); ok == 0 || a.catalog != nil {
		return errCatalogBusy
	}
	return nil
}

type catalogWindow struct {
	read                                        *catalogRead
	accountPending                              bool
	accountSite, accountState                   string
	presented, resting                          bool
	httpStatus                                  int32
	hwnd                                        uintptr
	controller, browser                         *wvObject
	origin                                      func(string) string
	fileEndpoint                                func(string) bool
	home, current, target, search, next, status string
	clearing, clearStarted                      bool
	hidden                                      bool
	dataDir                                     string
}

func (a *DesktopApp) showCatalog(target string, origin func(string) string) error {
	return a.startCatalog(target, origin, nil)
}

func (a *DesktopApp) startCatalog(target string, origin func(string) string, read *catalogRead) error {
	if read != nil && read.ctx.Err() != nil {
		return read.ctx.Err()
	}
	host := origin(target)
	if host == "" {
		return errCatalogBusy
	}
	w := a.catalog
	if w != nil && (w.clearing || (w.read != nil && w.read.download != nil && w.read.ctx.Err() == nil)) {
		return errCatalogBusy
	}
	if w == nil {
		w = &catalogWindow{origin: origin, fileEndpoint: catalogFileEndpoint, hidden: a.startupCheck != nil}
		a.catalog = w
		if err := w.create(a); err != nil {
			a.catalog = nil
			return err
		}
		w.current = host
		w.caption("正在打开…")
		// Independent of the reader's profile, the library path, the EXE's
		// filename, and the random port of the local server.
		dir := filepath.Join(filepath.Dir(a.appDataDir), "ZLibrary")
		if err := w.createBrowser(dir); err != nil {
			_, _, _ = procDestroyWindow.Call(w.hwnd)
			return err
		}
	}
	if w.read != nil {
		w.finishRead(catalog.Page{}, catalog.ErrClosed)
	}
	w.resting = false
	_, _, _ = procKillTimer.Call(w.hwnd, catalogAccountTimer)
	_, _, _ = procKillTimer.Call(w.hwnd, catalogIdleTimer)
	w.next = ""
	if read != nil {
		w.hide()
		w.read = read
		read.until = time.Now().Add(catalogLoadTimeout)
		if ok, _, _ := procSetTimer.Call(w.hwnd, catalogPollTimer, 220, 0); ok == 0 {
			w.read = nil
			_, _, _ = procDestroyWindow.Call(w.hwnd)
			return errCatalogBusy
		}
	}
	if w.home != host+"/" {
		w.search = ""
	}
	w.home = host + "/"
	if strings.HasPrefix(target, host+"/s/") {
		w.search = target
	}
	w.navigate(target)
	if read == nil {
		w.present()
		_, _, _ = procSetTimer.Call(w.hwnd, catalogAccountTimer, 1100, 0)
	}
	return nil
}

func (w *catalogWindow) hide() {
	if w.presented && !w.hidden {
		_, _, _ = procShowWindow.Call(w.hwnd, swHide)
	}
	w.presented = false
}

func (w *catalogWindow) present() {
	if w.presented || w.hwnd == 0 {
		return
	}
	w.presented = true
	if !w.hidden {
		show := uintptr(swShow)
		if iconic, _, _ := procIsIconic.Call(w.hwnd); iconic != 0 {
			show = swRestore
		}
		_, _, _ = procShowWindow.Call(w.hwnd, show)
		_, _, _ = procSetForegroundWindow.Call(w.hwnd)
	}
}

func (w *catalogWindow) create(a *DesktopApp) error {
	instance, _, _ := procGetModuleHandleW.Call(0)
	class := windows.StringToUTF16Ptr("PandBooksCatalogWindow")
	catalogClass.Do(func() {
		cursor, _, _ := procLoadCursorW.Call(0, 32512)
		wc := wndClassEx{Size: uint32(unsafe.Sizeof(wndClassEx{})), WndProc: syscall.NewCallback(catalogProc),
			Instance: instance, Icon: a.idleIcon, IconSm: a.smallIcon, Cursor: cursor, Background: 6, ClassName: class}
		_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	})
	menu, _, _ := procCreateMenu.Call()
	if menu == 0 {
		return errCatalogBusy
	}
	for i, label := range []string{"后退", "前进", "刷新", "首页 / 登录", "返回搜索"} {
		appendMenuItem(menu, mfString, uintptr(catalogBack+i), label)
	}
	sites, _, _ := procCreatePopupMenu.Call()
	if sites != 0 {
		for i, host := range storage.ZLibrarySites() {
			appendMenuItem(sites, mfString, uintptr(catalogChooseSite+i), host)
		}
		appendMenuItem(menu, 0x10, sites, "切换站点") // MF_POPUP
	}
	appendMenuItem(menu, mfString, catalogForget, "清除本机登录…")
	appendMenuItem(menu, mfString, catalogClose, "回到书架")
	var r rect
	_, _, _ = procGetWindowRect.Call(a.hwnd, uintptr(unsafe.Pointer(&r)))
	width := min(r.Right-r.Left, int32(1120*a.dpiScale))
	height := min(r.Bottom-r.Top, int32(800*a.dpiScale))
	x, y := r.Left+(r.Right-r.Left-width)/2, r.Top+(r.Bottom-r.Top-height)/2
	title := windows.StringToUTF16Ptr(brand.Name + " · Z-Library")
	hwnd, _, err := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)),
		wsOverlappedWindow|wsClipChildren, uintptr(x), uintptr(y), uintptr(width), uintptr(height), a.hwnd, menu, instance, 0)
	if hwnd == 0 {
		_, _, _ = procDestroyMenu.Call(menu)
		return err
	}
	w.hwnd = hwnd
	applyWindowTheme(hwnd, a.store.GetSettings().Theme == "dark")
	return nil
}

func (w *catalogWindow) caption(info string) {
	if w.hwnd == 0 {
		return
	}
	w.status = info
	text := w.current + "    ·    Z-Library    |    " + brand.Name
	if info != "" {
		text = info + "    ·    " + text
	}
	title := windows.StringToUTF16Ptr(text)
	_, _, _ = procSetWindowText.Call(w.hwnd, uintptr(unsafe.Pointer(title)))
}

func (w *catalogWindow) post(msg uintptr) {
	if w.hwnd != 0 {
		_, _, _ = procPostMessageW.Call(w.hwnd, msg, 0, 0)
	}
}

func (w *catalogWindow) notice(text string, flags uintptr) uintptr {
	if w.hidden {
		return 0
	}
	message, title := windows.StringToUTF16Ptr(text), windows.StringToUTF16Ptr(brand.Name+" · Z-Library")
	ret, _, _ := procMessageBox.Call(w.hwnd, uintptr(unsafe.Pointer(message)), uintptr(unsafe.Pointer(title)), flags)
	return ret
}

// Only send a constant host selected in the native menu to the main
// reader. No browser state and no previously entered query are forwarded.
func (a *DesktopApp) chooseCatalogSite(index uintptr) {
	sites := storage.ZLibrarySites()
	if a.catalog == nil || a.catalog.clearing || index >= uintptr(len(sites)) {
		return
	}
	host := sites[index]
	if a.showCatalog("https://"+host+"/", catalogOrigin) == nil {
		a.notifyCatalogSite(host)
	}
}

func (a *DesktopApp) notifyCatalogSite(host string) {
	a.postReaderMessage("catalog-site:" + host)
}

func (a *DesktopApp) postReaderMessage(payload string) {
	if a.chromium == nil {
		return
	}
	ctrl := a.chromium.GetController()
	if ctrl == nil {
		return
	}
	reader, err := (*wvObject)(unsafe.Pointer(ctrl)).get(25)
	if err != nil {
		return
	}
	defer reader.release()
	if strings.HasPrefix(reader.stringProperty(4), a.baseURL+"/") {
		message := windows.StringToUTF16Ptr(payload)
		_ = reader.call(33, uintptr(unsafe.Pointer(message))) // PostWebMessageAsString
	}
}

func (w *catalogWindow) command(id uintptr) {
	if w.clearing {
		return
	}
	if id == catalogClose {
		w.post(wmClose)
		return
	}
	if w.browser == nil {
		return
	}
	switch id {
	case catalogBack:
		if w.browser.flag(38) {
			_ = w.browser.call(40)
		}
	case catalogForward:
		if w.browser.flag(39) {
			_ = w.browser.call(41)
		}
	case catalogReload:
		_ = w.browser.call(31)
	case catalogHome:
		w.navigate(w.home)
	case catalogSearch:
		if w.search != "" {
			w.navigate(w.search)
		} else {
			w.navigate(w.home)
		}
	case catalogForget:
		// MB_YESNO | MB_ICONWARNING | MB_DEFBUTTON2
		if w.notice("清除"+brand.Name+"内所有 Z-Library 站点的登录、缓存和浏览记录？\n\n下次使用需要重新登录。书库和系统浏览器不受影响。", 0x134) == 6 && w.hwnd != 0 {
			if w.beginClear() == nil {
				_, _, _ = procSetTimer.Call(w.hwnd, 1, 30000, 0)
			}
		}
	}
}

func catalogProc(hwnd uintptr, message uint32, wp, lp uintptr) uintptr {
	a := activeApp
	if a != nil && a.catalog != nil && a.catalog.hwnd == hwnd {
		w := a.catalog
		switch message {
		case wmSize:
			w.resize()
			return 0
		case wmMove:
			if w.controller != nil {
				_ = w.controller.call(23)
			}
			return 0
		case 0x0007: // WM_SETFOCUS
			if w.controller != nil && !w.clearing {
				_ = w.controller.call(12, 0)
			}
			return 0
		case 0x0111: // WM_COMMAND
			if cmd := wp & 0xffff; cmd >= catalogChooseSite {
				a.chooseCatalogSite(cmd - catalogChooseSite)
			} else {
				w.command(cmd)
			}
			return 0
		case wmCatalogProbe:
			w.pollCatalog()
			return 0
		case wmCatalogRest:
			w.rest()
			return 0
		case wmCatalogFollow:
			link := w.next
			w.next = ""
			if link != "" {
				w.navigate(link)
			}
			return 0
		case wmCatalogFailed:
			if w.read != nil || w.resting {
				w.finishRead(catalog.Page{}, catalog.ErrWindow)
				_, _, _ = procDestroyWindow.Call(hwnd)
				return 0
			}
			w.notice("无法启动内置窗口。请检查 WebView2 运行时和独立数据目录后重试。", 0x10)
			if w.hwnd != 0 {
				_, _, _ = procDestroyWindow.Call(hwnd)
			}
			return 0
		case wmCatalogCleared:
			a.clearCatalogHints()
			_, _, _ = procKillTimer.Call(hwnd, 1)
			w.notice("已清除内置窗口的登录和浏览数据。", 0x40)
			if w.hwnd != 0 {
				_, _, _ = procDestroyWindow.Call(hwnd)
			}
			return 0
		case 0x0113, wmCatalogClearError: // WM_TIMER
			if message == 0x0113 && wp == catalogPollTimer {
				w.pollCatalog()
				return 0
			}
			if message == 0x0113 && wp == catalogAccountTimer {
				w.pollAccount()
				return 0
			}
			if message == 0x0113 && wp == catalogIdleTimer {
				if w.resting && w.read == nil && !w.presented {
					_, _, _ = procDestroyWindow.Call(hwnd)
				}
				return 0
			}
			if !w.clearing || (message == 0x0113 && wp != 1) {
				break
			}
			_, _, _ = procKillTimer.Call(hwnd, 1)
			w.clearing = false
			w.clearStarted = false
			w.notice("未能确认登录已清除，请重试或在网站内退出登录。", 0x30)
			if w.controller != nil {
				_ = w.controller.call(4, 1)
				w.navigate(w.home)
			}
			return 0
		case wmClose:
			if !w.clearing {
				_, _, _ = procDestroyWindow.Call(hwnd)
			}
			return 0
		case wmDestroy:
			w.finishRead(catalog.Page{}, catalog.ErrClosed)
			a.catalog = nil
			w.release()
			return 0
		}
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(message), wp, lp)
	return r
}
