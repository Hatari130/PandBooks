package ui

import (
	"runtime"
	"sync"
	"syscall"
	"testing"
	"unsafe"
)

func TestMinTrackSizeCallback(t *testing.T) {
	previous := activeApp
	defer func() { activeApp = previous }()
	activeApp = &DesktopApp{dpiScale: 1.25}
	proc := syscall.NewCallback(wndProc)
	initial := minMaxInfo{MaxPosition: point{1, 2}, MaxTrackSize: point{10000, 12000}}
	got := initial
	// Windows owns MINMAXINFO for the duration of this callback. Simulate a
	// stable native address even if the callback grows the Go stack.
	var pin runtime.Pinner
	pin.Pin(&got)
	defer pin.Unpin()
	syscall.SyscallN(proc, 0, wmGetMinMaxInfo, 0, uintptr(unsafe.Pointer(&got)))
	want := initial
	want.MinTrackSize = point{1125, 750}
	if got != want {
		t.Fatalf("MINMAXINFO = %+v, want %+v", got, want)
	}
}

func TestConcurrentTrayNotifications(t *testing.T) {
	app := new(DesktopApp)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for range 100 {
				working := i%2 == 0
				tip := "idle"
				if working {
					tip = "working"
				}
				app.NotifyTrayAsync(working, tip)
				busy, display := app.trayStatus()
				if busy != (display == "working") {
					t.Errorf("inconsistent tray status: %v %q", busy, display)
					return
				}
			}
		})
	}
	wg.Wait()
}
