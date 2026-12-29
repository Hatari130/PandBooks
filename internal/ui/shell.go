package ui

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"bookpress/internal/brand"
	"bookpress/internal/storage"
	"bookpress/internal/translator"
	"github.com/jchv/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"
)

const (
	WindowClassName = "PandBooksWindowClass"

	defaultWidth  = 1240
	defaultHeight = 800
	minWidth      = 900
	minHeight     = 600

	wmDestroy       = 0x0002
	wmMove          = 0x0003
	wmSize          = 0x0005
	wmClose         = 0x0010
	wmGetMinMaxInfo = 0x0024
	wmRButtonUp     = 0x0205
	wmLButtonUp     = 0x0202
	wmLButtonDblClk = 0x0203
	wmTrayCallback  = 0x8000 + 101
	wmAppWakeup     = 0x8000 + 202
	wmAppTrayUpdate = 0x8000 + 203
	wmAppThemeSync  = 0x8000 + 204
	wmAppCatalog    = 0x8000 + 205

	wsOverlappedWindow = 0x00CF0000
	wsClipChildren     = 0x02000000

	swHide    = 0
	swShow    = 5
	swRestore = 9

	spiGetWorkArea = 0x0030

	dwmwaUseImmersiveDarkMode   = 20
	dwmwaWindowCornerPreference = 33
	dwmwaCaptionColor           = 35
	dwmwcpRound                 = 2

	nimAdd    = 0x00000000
	nimModify = 0x00000001
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004

	imageIcon      = 1
	lrLoadFromFile = 0x00000010

	mfString       = 0x00000000
	mfGrayed       = 0x00000001
	mfSeparator    = 0x00000800
	tpmRightButton = 0x0002
	tpmBottomAlign = 0x0020
	tpmRightAlign  = 0x0008
	tpmReturnCmd   = 0x0100

	menuShowWindow  = 2001
	menuPauseJob    = 2002
	menuOpenExports = 2003
	menuQuitApp     = 2004
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")
	shell32  = windows.NewLazySystemDLL("shell32.dll")
	dwmapi   = windows.NewLazySystemDLL("dwmapi.dll")
	uxtheme  = windows.NewLazySystemDLL("uxtheme.dll")

	procMoveMemory                = kernel32.NewProc("RtlMoveMemory")
	procRegisterClassExW          = user32.NewProc("RegisterClassExW")
	procCreateWindowExW           = user32.NewProc("CreateWindowExW")
	procDefWindowProcW            = user32.NewProc("DefWindowProcW")
	procDestroyWindow             = user32.NewProc("DestroyWindow")
	procPostQuitMessage           = user32.NewProc("PostQuitMessage")
	procGetMessageW               = user32.NewProc("GetMessageW")
	procTranslateMessage          = user32.NewProc("TranslateMessage")
	procDispatchMessageW          = user32.NewProc("DispatchMessageW")
	procShowWindow                = user32.NewProc("ShowWindow")
	procUpdateWindow              = user32.NewProc("UpdateWindow")
	procSetForegroundWindow       = user32.NewProc("SetForegroundWindow")
	procIsWindowVisible           = user32.NewProc("IsWindowVisible")
	procIsIconic                  = user32.NewProc("IsIconic")
	procFindWindowW               = user32.NewProc("FindWindowW")
	procSystemParametersInfoW     = user32.NewProc("SystemParametersInfoW")
	procGetDpiForSystem           = user32.NewProc("GetDpiForSystem")
	procSetProcessDpiAwarenessCtx = user32.NewProc("SetProcessDpiAwarenessContext")
	procLoadImageW                = user32.NewProc("LoadImageW")
	procLoadCursorW               = user32.NewProc("LoadCursorW")
	procDestroyIcon               = user32.NewProc("DestroyIcon")
	procCreatePopupMenu           = user32.NewProc("CreatePopupMenu")
	procAppendMenuW               = user32.NewProc("AppendMenuW")
	procTrackPopupMenuEx          = user32.NewProc("TrackPopupMenuEx")
	procDestroyMenu               = user32.NewProc("DestroyMenu")
	procGetCursorPos              = user32.NewProc("GetCursorPos")
	procPostMessageW              = user32.NewProc("PostMessageW")

	procGetModuleHandleW = kernel32.NewProc("GetModuleHandleW")
	procCreateSolidBrush = gdi32.NewProc("CreateSolidBrush")
	procShellNotifyIconW = shell32.NewProc("Shell_NotifyIconW")

	procDwmSetWindowAttribute = dwmapi.NewProc("DwmSetWindowAttribute")
)

type wndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type rect struct {
	Left, Top, Right, Bottom int32
}

type point struct {
	X, Y int32
}

type minMaxInfo struct {
	Reserved     point
	MaxSize      point
	MaxPosition  point
	MinTrackSize point
	MaxTrackSize point
}

type msg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
}

type notifyIconData struct {
	Size             uint32
	Hwnd             uintptr
	ID               uint32
	Flags            uint32
	CallbackMessage  uint32
	Icon             uintptr
	Tip              [128]uint16
	State            uint32
	StateMask        uint32
	Info             [256]uint16
	TimeoutOrVersion uint32
	InfoTitle        [64]uint16
	InfoFlags        uint32
	GuidItem         [16]byte
	BalloonIcon      uintptr
}

type DesktopApp struct {
	startupCheck chan error
	catalog      *catalogWindow  // UI thread only
	catalogJob   *catalogRequest // guarded by notifyMu
	closing      bool
	notifyMu     sync.Mutex
	baseURL      string
	appDataDir   string
	store        *storage.Store
	engine       *translator.Engine
	hwnd         uintptr
	chromium     *edge.Chromium
	idleIcon     uintptr
	smallIcon    uintptr
	workIcon     uintptr
	dpiScale     float64
	isWorking    bool
	trayTip      string
}

var activeApp *DesktopApp

func WakeExistingInstance() {
	cls, _ := syscall.UTF16PtrFromString(WindowClassName)
	hwnd, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(cls)), 0)
	if hwnd != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, wmAppWakeup, 0, 0)
	}
}

func NewDesktopApp(store *storage.Store, engine *translator.Engine, appDataDir string) *DesktopApp {
	return &DesktopApp{
		store:      store,
		engine:     engine,
		appDataDir: appDataDir,
		dpiScale:   1.0,
		trayTip:    brand.Name,
	}
}

func (a *DesktopApp) NotifyThemeAsync(isDark bool) {
	a.notifyMu.Lock()
	hwnd := a.hwnd
	a.notifyMu.Unlock()
	if hwnd == 0 {
		return
	}
	var flag uintptr
	if isDark {
		flag = 1
	}
	_, _, _ = procPostMessageW.Call(hwnd, wmAppThemeSync, flag, 0)
}

func (a *DesktopApp) NotifyTrayAsync(working bool, tip string) {
	a.notifyMu.Lock()
	a.isWorking = working
	a.trayTip = tip
	hwnd := a.hwnd
	a.notifyMu.Unlock()
	if hwnd != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, wmAppTrayUpdate, 0, 0)
	}
}

func (a *DesktopApp) trayStatus() (bool, string) {
	a.notifyMu.Lock()
	defer a.notifyMu.Unlock()
	return a.isWorking, a.trayTip
}

func (a *DesktopApp) Run(baseURL string, idleICO, workingICO []byte) {
	runtime.LockOSThread()
	a.baseURL = baseURL
	activeApp = a

	// Enable Per-Monitor V2 DPI awareness
	_, _, _ = procSetProcessDpiAwarenessCtx.Call(^uintptr(3))
	enableDarkModeMenus()

	_ = os.Setenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", "--disk-cache-size=20971520 --disable-component-update")

	sysDpi, _, _ := procGetDpiForSystem.Call()
	if sysDpi == 0 {
		sysDpi = 96
	}
	a.dpiScale = float64(sysDpi) / 96.0

	// Load the compact artwork for the title bar and notification area
	// directly, rather than shrinking the large taskbar image a second time.
	small := (16*sysDpi + 48) / 96
	a.idleIcon = loadIconFromBytes(idleICO, (32*sysDpi+48)/96)
	a.smallIcon = loadIconFromBytes(idleICO, small)
	a.workIcon = loadIconFromBytes(workingICO, small)

	hInst, _, _ := procGetModuleHandleW.Call(0)
	className, _ := syscall.UTF16PtrFromString(WindowClassName)
	title, _ := syscall.UTF16PtrFromString(brand.Name)

	isDark := a.store.GetSettings().Theme == "dark"
	bgColor := uintptr(windowSurfaceColor(isDark))
	bgBrush, _, _ := procCreateSolidBrush.Call(bgColor)
	hCursor, _, _ := procLoadCursorW.Call(0, 32512) // IDC_ARROW

	wc := wndClassEx{
		Size:       uint32(unsafe.Sizeof(wndClassEx{})),
		WndProc:    syscall.NewCallback(wndProc),
		Instance:   hInst,
		Icon:       a.idleIcon,
		IconSm:     a.smallIcon,
		Cursor:     hCursor,
		Background: bgBrush,
		ClassName:  className,
	}
	_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	var wa rect
	_, _, _ = procSystemParametersInfoW.Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&wa)), 0)
	workW := wa.Right - wa.Left
	workH := wa.Bottom - wa.Top

	winW := min(int32(float64(defaultWidth)*a.dpiScale), workW-int32(40*a.dpiScale))
	winH := min(int32(float64(defaultHeight)*a.dpiScale), workH-int32(40*a.dpiScale))
	winX := wa.Left + (workW-winW)/2
	winY := wa.Top + (workH-winH)/2

	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(title)),
		wsOverlappedWindow|wsClipChildren,
		uintptr(winX), uintptr(winY), uintptr(winW), uintptr(winH),
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		return
	}
	a.notifyMu.Lock()
	a.hwnd = hwnd
	a.notifyMu.Unlock()

	applyWindowTheme(hwnd, isDark)
	if a.startupCheck == nil {
		a.addTrayIcon()
	}

	// Must show parent HWND BEFORE embedding WebView2 so WebView2 controller initializes visible with valid client rect
	if a.startupCheck == nil {
		_, _, _ = procShowWindow.Call(hwnd, swShow)
		_, _, _ = procSetForegroundWindow.Call(hwnd)
	}
	_, _, _ = procUpdateWindow.Call(hwnd)

	a.initWebView()
	if a.chromium != nil {
		_ = a.chromium.Show()
		a.chromium.Resize()
	}

	var m msg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}

	a.cleanup()
}

func (a *DesktopApp) initWebView() {
	ch := edge.NewChromium()
	ch.DataPath = a.appDataDir
	ch.MessageCallback = func(msg string) {
		log.Printf("[WebView2 JS] %s", msg)
		if a.startupCheck != nil {
			a.checkMessage(msg)
		}
	}
	ch.NavigationCompletedCallback = func(_ *edge.ICoreWebView2, _ *edge.ICoreWebView2NavigationCompletedEventArgs) {
		_ = ch.Show()
		ch.Resize()
		if ctrl := ch.GetController(); ctrl != nil {
			if b, err := ctrl.GetBounds(); err == nil && b != nil {
				log.Printf("[WebView2] NavigationCompleted bounds=%dx%d", b.Right-b.Left, b.Bottom-b.Top)
			}
		}
	}
	if !ch.Embed(a.hwnd) {
		log.Println("Failed to embed WebView2")
		if a.startupCheck != nil {
			a.finishCheck(fmt.Errorf("WebView2 initialization failed"))
		}
		return
	}
	if settings, err := ch.GetSettings(); err == nil && settings != nil {
		_ = settings.PutIsStatusBarEnabled(false)
	}
	_ = ch.Show()
	ch.Resize()
	ch.Navigate(a.baseURL + "/")
	a.chromium = ch
}

func (a *DesktopApp) restoreWindow() {
	if a.hwnd == 0 {
		return
	}
	iconic, _, _ := procIsIconic.Call(a.hwnd)
	if iconic != 0 {
		_, _, _ = procShowWindow.Call(a.hwnd, swRestore)
	} else {
		_, _, _ = procShowWindow.Call(a.hwnd, swShow)
	}
	_, _, _ = procSetForegroundWindow.Call(a.hwnd)
	if a.chromium != nil {
		_ = a.chromium.Show()
		a.chromium.Resize()
	}
}

func (a *DesktopApp) hideToTray() {
	if a.hwnd != 0 {
		_, _, _ = procShowWindow.Call(a.hwnd, swHide)
	}
}

func (a *DesktopApp) addTrayIcon() {
	var nid notifyIconData
	nid.Size = uint32(unsafe.Sizeof(nid))
	nid.Hwnd = a.hwnd
	nid.ID = 1
	nid.Flags = nifMessage | nifIcon | nifTip
	nid.CallbackMessage = wmTrayCallback
	nid.Icon = a.smallIcon
	copyUTF16(nid.Tip[:], brand.Name)
	_, _, _ = procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
}

func (a *DesktopApp) syncTrayIcon() {
	var nid notifyIconData
	nid.Size = uint32(unsafe.Sizeof(nid))
	nid.Hwnd = a.hwnd
	nid.ID = 1
	nid.Flags = nifIcon | nifTip
	working, tip := a.trayStatus()
	if working && a.workIcon != 0 {
		nid.Icon = a.workIcon
	} else {
		nid.Icon = a.smallIcon
	}
	runes := []rune(tip)
	if len(runes) > 60 {
		tip = string(runes[:57]) + "..."
	}
	copyUTF16(nid.Tip[:], tip)
	_, _, _ = procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

func (a *DesktopApp) showTrayMenu() {
	hMenu, _, _ := procCreatePopupMenu.Call()
	if hMenu == 0 {
		return
	}
	defer procDestroyMenu.Call(hMenu)

	appendMenuItem(hMenu, mfString, menuShowWindow, "打开"+brand.Name)
	if a.engine.IsRunning() {
		appendMenuItem(hMenu, mfString, menuPauseJob, "暂停后台翻译")
	} else {
		appendMenuItem(hMenu, mfString|mfGrayed, menuPauseJob, "当前无后台翻译任务")
	}
	appendMenuItem(hMenu, mfString, menuOpenExports, "打开导出书库目录")
	appendMenuItem(hMenu, mfSeparator, 0, "")
	appendMenuItem(hMenu, mfString, menuQuitApp, "退出程序")

	var pt point
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	_, _, _ = procSetForegroundWindow.Call(a.hwnd)

	cmd, _, _ := procTrackPopupMenuEx.Call(
		hMenu,
		tpmRightButton|tpmBottomAlign|tpmRightAlign|tpmReturnCmd,
		uintptr(pt.X), uintptr(pt.Y),
		a.hwnd, 0,
	)
	_, _, _ = procPostMessageW.Call(a.hwnd, 0, 0, 0)

	switch cmd {
	case menuShowWindow:
		a.restoreWindow()
	case menuPauseJob:
		a.engine.Stop()
	case menuOpenExports:
		_ = exec.Command("explorer.exe", a.store.ExportsDir()).Start()
	case menuQuitApp:
		a.engine.Stop()
		_, _, _ = procDestroyWindow.Call(a.hwnd)
	}
}

func (a *DesktopApp) cleanup() {
	var nid notifyIconData
	nid.Size = uint32(unsafe.Sizeof(nid))
	nid.Hwnd = a.hwnd
	nid.ID = 1
	_, _, _ = procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
	for _, icon := range []uintptr{a.idleIcon, a.smallIcon, a.workIcon} {
		if icon != 0 {
			_, _, _ = procDestroyIcon.Call(icon)
		}
	}
}

func wndProc(hwnd uintptr, message uint32, wParam, lParam uintptr) uintptr {
	defer func() {
		if r := recover(); r != nil {
			logCrash(r)
		}
	}()
	a := activeApp
	switch message {
	case wmMove:
		if a != nil && a.chromium != nil {
			_ = a.chromium.NotifyParentWindowPositionChanged()
		}
		return 0
	case wmSize:
		if a != nil && a.chromium != nil {
			a.chromium.Resize()
		}
		return 0
	case wmGetMinMaxInfo:
		if a != nil && lParam != 0 {
			// LPARAM is an integer for other messages. Keep the native address
			// out of Go's pointer graph and copy just the two requested fields.
			size := point{int32(float64(minWidth) * a.dpiScale), int32(float64(minHeight) * a.dpiScale)}
			_, _, _ = procMoveMemory.Call(lParam+unsafe.Offsetof(minMaxInfo{}.MinTrackSize),
				uintptr(unsafe.Pointer(&size)), unsafe.Sizeof(size))
		}
		return 0
	case wmAppWakeup:
		if a != nil {
			a.restoreWindow()
		}
		return 0
	case wmAppTrayUpdate:
		if a != nil {
			a.syncTrayIcon()
		}
		return 0
	case wmAppCatalog:
		if a != nil {
			a.handleCatalog()
		}
		return 0
	case wmAppThemeSync:
		applyWindowTheme(hwnd, wParam != 0)
		if a != nil && a.catalog != nil {
			applyWindowTheme(a.catalog.hwnd, wParam != 0)
		}
		return 0
	case wmTrayCallback:
		if a != nil {
			switch lParam {
			case wmLButtonUp, wmLButtonDblClk:
				vis, _, _ := procIsWindowVisible.Call(a.hwnd)
				iconic, _, _ := procIsIconic.Call(a.hwnd)
				if vis == 0 || iconic != 0 {
					a.restoreWindow()
				} else {
					a.restoreWindow()
				}
			case wmRButtonUp:
				a.showTrayMenu()
			}
		}
		return 0
	case wmClose:
		if a != nil && a.engine.IsRunning() && a.store.GetSettings().MinimizeToTray {
			a.hideToTray()
			return 0
		}
		if a != nil && a.catalog != nil {
			_, _, _ = procDestroyWindow.Call(a.catalog.hwnd)
		}
		_, _, _ = procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		if a != nil {
			a.notifyMu.Lock()
			a.closing = true
			a.notifyMu.Unlock()
		}
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(message), wParam, lParam)
	return ret
}

// Match the WebView background and caption during startup and theme changes.
func windowSurfaceColor(isDark bool) uint32 {
	if isDark {
		return 0x00101010
	}
	return 0x00EDEDED
}

func applyWindowTheme(hwnd uintptr, isDark bool) {
	var darkFlag int32
	captionColor := windowSurfaceColor(isDark)
	if isDark {
		darkFlag = 1
	}
	_, _, _ = procDwmSetWindowAttribute.Call(hwnd, dwmwaUseImmersiveDarkMode, uintptr(unsafe.Pointer(&darkFlag)), unsafe.Sizeof(darkFlag))
	_, _, _ = procDwmSetWindowAttribute.Call(hwnd, dwmwaCaptionColor, uintptr(unsafe.Pointer(&captionColor)), unsafe.Sizeof(captionColor))
	corner := int32(dwmwcpRound)
	_, _, _ = procDwmSetWindowAttribute.Call(hwnd, dwmwaWindowCornerPreference, uintptr(unsafe.Pointer(&corner)), unsafe.Sizeof(corner))
}

func enableDarkModeMenus() {
	if err := uxtheme.Load(); err != nil {
		return
	}
	h := windows.Handle(uxtheme.Handle())
	if addr, err := windows.GetProcAddressByOrdinal(h, 135); err == nil && addr != 0 {
		_, _, _ = syscall.SyscallN(addr, 1)
	}
	if addr, err := windows.GetProcAddressByOrdinal(h, 136); err == nil && addr != 0 {
		_, _, _ = syscall.SyscallN(addr)
	}
}

func appendMenuItem(hMenu uintptr, flags uint32, id uintptr, text string) {
	if text == "" {
		_, _, _ = procAppendMenuW.Call(hMenu, uintptr(flags), id, 0)
		return
	}
	p, _ := syscall.UTF16PtrFromString(text)
	_, _, _ = procAppendMenuW.Call(hMenu, uintptr(flags), id, uintptr(unsafe.Pointer(p)))
}

func loadIconFromBytes(data []byte, size uintptr) uintptr {
	tmp, err := os.CreateTemp("", "pandbooks_ico_*.ico")
	if err != nil {
		return 0
	}
	path := tmp.Name()
	_, _ = tmp.Write(data)
	_ = tmp.Close()
	defer os.Remove(path)

	p, _ := syscall.UTF16PtrFromString(path)
	h, _, _ := procLoadImageW.Call(0, uintptr(unsafe.Pointer(p)), imageIcon, size, size, lrLoadFromFile)
	return h
}

func copyUTF16(dst []uint16, s string) {
	u, err := syscall.UTF16FromString(s)
	if err != nil {
		return
	}
	n := len(u)
	if n > len(dst) {
		n = len(dst)
		u[n-1] = 0
	}
	copy(dst, u[:n])
}

func logCrash(r any) {
	p := filepath.Join(storage.AppDataDir(), "crash.log")
	content := fmt.Sprintf("[%s] PANIC: %v\n%s\n\n", time.Now().Format(time.RFC3339), r, string(debug.Stack()))
	if f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
		_, _ = f.WriteString(content)
		_ = f.Close()
	}
}
