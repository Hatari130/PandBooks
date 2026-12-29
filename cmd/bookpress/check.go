package main

import (
	"log"
	"os"
	"path/filepath"
	"time"

	"bookpress"
	"bookpress/internal/brand"
	"bookpress/internal/server"
	"bookpress/internal/storage"
	"bookpress/internal/translator"
	"bookpress/internal/ui"
)

// checkDesktop exercises the packaged assets, native window and WebView2.
// Never resolve the user's real library, cache, settings or single-instance mutex.
func checkDesktop() error { return checkDesktopWithCatalog(nil) }

func checkDesktopWithCatalog(fixture []byte) error {
	root, err := os.MkdirTemp("", "PandBooks-desktop-check-")
	if err != nil {
		return err
	}
	defer func() {
		// The WebView2 process can briefly hold the last profile handles
		// after the message loop closes.
		for range 20 {
			if err := os.RemoveAll(root); err == nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		log.Printf("WebView2 cache still in use: %s", root)
	}()
	st := storage.NewStore(filepath.Join(root, "library"))
	if len(fixture) > 0 {
		if err := os.WriteFile(filepath.Join(st.PluginsDir(), "z-library.pbpack"), fixture, 0600); err != nil {
			return err
		}
	}
	if err := st.SaveSettings(storage.AppSettings{EngineMode: "api", BaseURL: "http://127.0.0.1:1", Model: "offline-check"}); err != nil {
		return err
	}
	sample := &storage.BookProject{ID: "bk_selftest", TitleOrig: brand.Name, SourceFormat: "pdf"}
	chapters := []storage.Chapter{{TitleOrig: "Preview", StartPage: 1, EndPage: 1, Blocks: []storage.Block{{Type: "paragraph", Orig: "Local reader check."}}}}
	if err := st.SaveAllChapters(sample, chapters); err != nil {
		return err
	}
	engine := translator.NewEngine(st, nil)
	desktop := ui.NewDesktopApp(st, engine, filepath.Join(root, "WebView2"))
	srv, err := server.Start(st, engine, bookpress.WebFS, nil,
		server.WithCatalogWindow(desktop.OpenCatalog, desktop.ReadCatalog, desktop.ResolveCatalog),
		server.WithCatalogAccounts(desktop.CatalogAccounts), server.WithCatalogImport(desktop.DownloadCatalog),
		server.WithCatalogClose(desktop.CloseCatalog))
	if err != nil {
		return err
	}
	defer srv.Close()
	return desktop.CheckStartup(srv.BaseURL(), bookpress.IdleICO, bookpress.WorkingICO)
}
