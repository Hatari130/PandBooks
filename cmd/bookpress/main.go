package main

import (
	"log"
	"os"
	"path/filepath"
	"syscall"

	"bookpress"
	"bookpress/internal/brand"
	"bookpress/internal/server"
	"bookpress/internal/storage"
	"bookpress/internal/translator"
	"bookpress/internal/ui"
	"golang.org/x/sys/windows"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--self-test" {
		if err := checkDesktop(); err != nil {
			log.Printf("Desktop self-test failed: %v", err)
			os.Exit(1)
		}
		return
	}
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

	// Keep older readers from opening the same library concurrently.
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

	dataDir, mode := storage.ResolveDataDir()
	log.Printf("%s dataDir=%s (mode=%s) webviewCache=%s", brand.Name, dataDir, mode, storage.WebViewCacheDir())

	store := storage.NewStore(dataDir)
	// Both WebView2 profiles must be closed during maintenance.
	if err := store.TrimWebViewCache(); err != nil {
		log.Printf("浏览器缓存清理未完成: %v", err)
	}
	engine := translator.NewEngine(store, nil)
	desktop := ui.NewDesktopApp(store, engine, storage.WebViewCacheDir())
	engine.SetTrayCallback(desktop.NotifyTrayAsync)

	srv, err := server.Start(store, engine, bookpress.WebFS, desktop.NotifyThemeAsync,
		server.WithCatalogWindow(desktop.OpenCatalog, desktop.ReadCatalog, desktop.ResolveCatalog),
		server.WithCatalogAccounts(desktop.CatalogAccounts), server.WithCatalogImport(desktop.DownloadCatalog),
		server.WithCatalogClose(desktop.CloseCatalog))
	if err != nil {
		log.Printf("Failed to start local HTTP server: %v", err)
		return
	}
	defer srv.Close()

	log.Printf("%s local server ready at %s", brand.Name, srv.BaseURL())
	desktop.Run(srv.BaseURL(), bookpress.IdleICO, bookpress.WorkingICO)
	log.Println(brand.Name, "exited cleanly.")
}
