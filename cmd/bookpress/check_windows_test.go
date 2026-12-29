//go:build integration

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"golang.org/x/sys/windows"
)

// Run the native message loop only in an interactive Windows test session.
func TestDesktopStartup(t *testing.T) {
	// The WebView2 package initialized the program's main thread. Go's test
	// runner executes each test on a separate goroutine and needs its own STA.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && err != windows.Errno(1) {
		t.Fatal(err)
	}
	defer windows.CoUninitialize()
	root := t.TempDir()
	t.Setenv("TEMP", root)
	t.Setenv("TMP", root)
	t.Setenv("APPDATA", filepath.Join(root, "Roaming"))
	t.Setenv("LOCALAPPDATA", filepath.Join(root, "Local"))
	// The shipping --self-test covers the empty shelf. Exercise the same
	// native WebView with the reviewed module installed on an isolated shelf.
	pack, err := os.ReadFile("../../plugin-packages/v1/z-library-1.1.0.mjs")
	if err != nil {
		t.Fatal(err)
	}
	if err := checkDesktopWithCatalog(pack); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "Roaming", "PandBooks")); !os.IsNotExist(err) {
		t.Fatal("self-test must not initialize the default library")
	}
}
