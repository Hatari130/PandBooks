package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"bookpress/internal/plugins"
	"bookpress/internal/storage"
)

// CheckStartup follows the normal WebView2 message loop without displaying
// the window or claiming focus. The page signals readiness after binding UI events.
func (a *DesktopApp) CheckStartup(url string, idle, working []byte) error {
	a.startupCheck = make(chan error, 1)
	timeout := time.AfterFunc(45*time.Second, func() { a.finishCheck(errors.New("timeout waiting for the reader")) })
	defer timeout.Stop()
	a.Run(url, idle, working)
	select {
	case err := <-a.startupCheck:
		return err
	default:
		return errors.New("reader closed before initialization")
	}
}

func (a *DesktopApp) checkMessage(raw string) {
	var msg struct {
		Type, Message string
		Books, Blocks int
		Workspace     string
		ReaderRows    int
		CatalogUI     bool
	}
	if json.Unmarshal([]byte(raw), &msg) != nil {
		return
	}
	switch msg.Type {
	case "js_error", "js_rejection":
		a.finishCheck(fmt.Errorf("WebView2: %s", msg.Message))
	case "ui_ready":
		if a.idleIcon == 0 || a.smallIcon == 0 || a.workIcon == 0 {
			a.finishCheck(errors.New("failed to load the window or notification icons"))
			return
		}
		if msg.Books != 1 || msg.Blocks != 1 || msg.Workspace != "read" || msg.ReaderRows != 1 {
			a.finishCheck(errors.New("reader did not display the sample manuscript"))
			return
		}
		enabled := plugins.NewManager(a.store).IsEnabled(plugins.PluginZLibrary)
		if msg.CatalogUI != enabled {
			a.finishCheck(errors.New("catalog UI does not match installed plugins"))
			return
		}
		if !enabled {
			a.finishCheck(nil)
			return
		}
		// Exercise the real native menu -> local web app -> temporary
		// settings round trip without opening a website.
		sites := storage.ZLibrarySites()
		target := sites[len(sites)-1]
		a.notifyCatalogSite(target)
		go func() {
			for range 200 {
				if a.store.GetSettings().ZLibrarySite == target {
					a.finishCheck(nil)
					return
				}
				time.Sleep(40 * time.Millisecond)
			}
			a.finishCheck(errors.New("reader did not persist the native catalog selection"))
		}()
	}
}

func (a *DesktopApp) finishCheck(result error) {
	select {
	case a.startupCheck <- result:
		a.notifyMu.Lock()
		hwnd := a.hwnd
		a.notifyMu.Unlock()
		if hwnd != 0 {
			_, _, _ = procPostMessageW.Call(hwnd, wmClose, 0, 0)
		}
	default:
	}
}
