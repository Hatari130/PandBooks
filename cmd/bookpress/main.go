package main

import (
	"log"
	"os"
	"path/filepath"
	"syscall"

	"bookpress"
	"bookpress/internal/server"
	"bookpress/internal/storage"
	"bookpress/internal/translator"
	"bookpress/internal/ui"
	"golang.org/x/sys/windows"
)

func main() {
	cacheDir := storage.LocalCacheDir()
	logPath := filepath.Join(cacheDir, "app.log")
	if lf, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644); err == nil {
		log.SetOutput(lf)
		defer lf.Close()
	}
	errPath := filepath.Join(cacheDir, "stderr.log")
	if ef, err := os.OpenFile(errPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644); err == nil {
		_ = windows.SetStdHandle(windows.STD_ERROR_HANDLE, windows.Handle(ef.Fd()))
		os.Stderr = ef
		defer ef.Close()
	}

	mutexName, _ := syscall.UTF16PtrFromString("PandBooks_SingleInstance_Mutex_v1")
	hMutex, err := windows.CreateMutex(nil, true, mutexName)
	if err == windows.ERROR_ALREADY_EXISTS {
		ui.WakeExistingInstance()
		if hMutex != 0 {
			_ = windows.CloseHandle(hMutex)
		}
		return
	}
	if hMutex != 0 {
		defer windows.CloseHandle(hMutex)
	}

	// Trim oversized WebView2 cache in LocalAppData & clean legacy Roaming WebView2 before launching Chromium
	storage.TrimWebViewCache()

	dataDir, mode := storage.ResolveDataDir()
	log.Printf("PandBooks dataDir=%s (mode=%s) webviewCache=%s", dataDir, mode, storage.WebViewCacheDir())

	store := storage.NewStore(dataDir)
	engine := translator.NewEngine(store, nil)
	desktop := ui.NewDesktopApp(store, engine, storage.WebViewCacheDir())
	engine.SetTrayCallback(desktop.NotifyTrayAsync)

	srv, err := server.Start(store, engine, bookpress.WebFS, desktop.NotifyThemeAsync)
	if err != nil {
		log.Printf("Failed to start local HTTP server: %v", err)
		return
	}
	defer srv.Close()

	log.Printf("PandBooks local server ready at %s", srv.BaseURL())
	desktop.Run(srv.BaseURL(), bookpress.PandaIdleICO, bookpress.PandaWorkingICO)
	log.Println("PandBooks exited cleanly.")
}
