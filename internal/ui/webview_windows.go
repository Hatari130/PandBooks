package ui

import (
	"fmt"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"github.com/jchv/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

// The reader's high-level Chromium wrapper does not expose cancellable
// navigation, profile clearing or Close. Use the same bundled loader, and
// only the required Win32 WebView2 interfaces (WebView2.h, SDK 1.0.2903.40).
// All calls are on the window's STA. Never wait or pump messages in Invoke.
type wvObject struct{ vtable *uintptr }

//go:uintptrescapes
func (o *wvObject) call(slot uintptr, args ...uintptr) error {
	entry := *(*uintptr)(unsafe.Add(unsafe.Pointer(o.vtable), slot*unsafe.Sizeof(uintptr(0))))
	hr, _, _ := syscall.SyscallN(entry, append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	if int32(hr) < 0 {
		return fmt.Errorf("WebView2 method %d: HRESULT 0x%08x", slot, uint32(hr))
	}
	return nil
}

func (o *wvObject) release() { _ = o.call(2) }

func (o *wvObject) get(slot uintptr) (*wvObject, error) {
	var out *wvObject
	err := o.call(slot, uintptr(unsafe.Pointer(&out)))
	if out == nil && err == nil {
		err = fmt.Errorf("WebView2 method %d returned nil", slot)
	}
	return out, err
}

func (o *wvObject) query(id string) (*wvObject, error) {
	iid, err := windows.GUIDFromString("{" + id + "}")
	if err != nil {
		return nil, err
	}
	var out *wvObject
	err = o.call(0, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&out)))
	if out == nil && err == nil {
		err = fmt.Errorf("missing WebView2 interface %s", id)
	}
	return out, err
}

func (o *wvObject) stringProperty(slot uintptr) string {
	var s *uint16
	if o.call(slot, uintptr(unsafe.Pointer(&s))) != nil || s == nil {
		return ""
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(s))
	return windows.UTF16PtrToString(s)
}

func (o *wvObject) flag(slot uintptr) bool {
	var value int32
	return o.call(slot, uintptr(unsafe.Pointer(&value))) == nil && value != 0
}

// ExecuteScript returns a borrowed UTF-16 JSON string, not a COM object.
// Only run bundled scripts, never code composed from a search or a URL.
func (o *wvObject) runCatalogScript(code string, done func(string)) error {
	script, err := windows.UTF16PtrFromString(code)
	if err != nil {
		return err
	}
	h := newWVHandler("49511172-cc67-4bca-9923-137112f4c4cc", func(hr uintptr, raw *wvObject) {
		if int32(hr) < 0 || raw == nil {
			done("")
			return
		}
		done(windows.UTF16PtrToString((*uint16)(unsafe.Pointer(raw))))
	})
	defer h.release()
	return o.call(29, uintptr(unsafe.Pointer(script)), uintptr(unsafe.Pointer(h)))
}

func (o *wvObject) navigate(target string) error {
	s, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	return o.call(5, uintptr(unsafe.Pointer(s))) // ICoreWebView2.Navigate
}

// COM retains callbacks beyond the syscall. Keep one Go root per live
// interface and drop it at the final Release, including cancelled startups.
// The vtables and native callback thunks are shared by all windows.
type wvHandler struct {
	table  *[4]uintptr
	iid    windows.GUID
	refs   atomic.Int32
	invoke func(uintptr, *wvObject)
}

var (
	wvHandlers sync.Map
	unknownIID = windows.GUID{Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	wvTable    = [4]uintptr{
		syscall.NewCallback(func(h *wvHandler, iid *windows.GUID, out **wvHandler) uintptr {
			if out == nil {
				return 0x80004003
			}
			*out = nil
			if iid == nil || (*iid != unknownIID && *iid != h.iid) {
				return 0x80004002
			}
			*out = h
			h.refs.Add(1)
			return 0
		}),
		syscall.NewCallback(func(h *wvHandler) uintptr { return uintptr(h.refs.Add(1)) }),
		syscall.NewCallback((*wvHandler).release),
		syscall.NewCallback(func(h *wvHandler, senderOrResult uintptr, obj *wvObject) uintptr {
			h.invoke(senderOrResult, obj)
			return 0
		}),
	}
	// ClearBrowsingDataCompleted has only an HRESULT after "this".
	wvResultTable = [4]uintptr{wvTable[0], wvTable[1], wvTable[2],
		syscall.NewCallback(func(h *wvHandler, hr uintptr) uintptr {
			h.invoke(hr, nil)
			return 0
		}),
	}
)

const clearDataHandlerID = "e9710a06-1d1d-49b2-8234-226f35846ae5"

func newWVHandler(id string, fn func(uintptr, *wvObject)) *wvHandler {
	iid, err := windows.GUIDFromString("{" + id + "}")
	if err != nil {
		panic(err)
	} // SDK constants only
	h := &wvHandler{table: &wvTable, iid: iid, invoke: fn}
	if id == clearDataHandlerID {
		h.table = &wvResultTable
	}
	h.refs.Store(1)
	wvHandlers.Store(h, struct{}{})
	return h
}

func (h *wvHandler) release() uintptr {
	n := h.refs.Add(-1)
	if n == 0 {
		wvHandlers.Delete(h)
	}
	return uintptr(n)
}

func (o *wvObject) on(slot uintptr, id string, event func(*wvObject)) error {
	var token int64
	h := newWVHandler(id, func(_ uintptr, args *wvObject) { event(args) })
	defer h.release()
	return o.call(slot, uintptr(unsafe.Pointer(h)), uintptr(unsafe.Pointer(&token)))
}

func createWVEnvironment(dir string, ready func(uintptr, *wvObject)) error {
	path, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	h := newWVHandler("4e8a3389-c9d8-4bd2-b6b5-124fee6cc14d", ready)
	defer h.release()
	hr, err := webviewloader.CreateCoreWebView2EnvironmentWithOptions(nil, path, 0, uintptr(unsafe.Pointer(h)))
	runtime.KeepAlive(path)
	if err != nil {
		return err
	}
	if int32(hr) < 0 {
		return fmt.Errorf("WebView2 environment: HRESULT 0x%08x", uint32(hr))
	}
	return nil
}

func (o *wvObject) createController(hwnd uintptr, ready func(uintptr, *wvObject)) error {
	h := newWVHandler("6c4819f3-c9b7-4260-8127-c9f5bde7f68c", ready)
	defer h.release()
	return o.call(3, hwnd, uintptr(unsafe.Pointer(h)))
}

// Browser policy or WEBVIEW2_USER_DATA_FOLDER can override the directory
// supplied to the loader. Do not use (or clear) a redirected shared profile.
func isolatedCatalogProfile(dir, actual string) bool {
	if filepath.Base(dir) != "ZLibrary" || !filepath.IsAbs(dir) || !filepath.IsAbs(actual) {
		return false
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(dir))
	if err != nil {
		return false
	}
	resolved, err := filepath.EvalSymlinks(actual)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(filepath.Join(parent, "ZLibrary"), resolved)
	return err == nil && rel != "." && filepath.IsLocal(rel)
}

func (o *wvObject) catalogProfile(dir string) (*wvObject, error) {
	core, err := o.query("f75f09a8-667e-4983-88d6-c8773f315e84") // ICoreWebView2_13
	if err != nil {
		return nil, err
	}
	defer core.release()
	profile, err := core.get(105) // get_Profile
	if err != nil {
		return nil, err
	}
	if !isolatedCatalogProfile(dir, profile.stringProperty(5)) { // get_ProfilePath
		profile.release()
		return nil, fmt.Errorf("expected a separate catalog profile")
	}
	return profile, nil
}

// Clearing never involves reading cookies or deleting folders.
func (o *wvObject) clearProfile(dir string, done func(bool)) error {
	profile, err := o.catalogProfile(dir)
	if err != nil {
		return err
	}
	defer profile.release()
	cleaner, err := profile.query("fa740d4b-5eae-4344-a8ad-74be31925397") // ICoreWebView2Profile2
	if err != nil {
		return err
	}
	defer cleaner.release()
	h := newWVHandler(clearDataHandlerID, func(hr uintptr, _ *wvObject) { done(int32(hr) >= 0) })
	defer h.release()
	return cleaner.call(12, uintptr(unsafe.Pointer(h))) // ClearBrowsingDataAll
}
