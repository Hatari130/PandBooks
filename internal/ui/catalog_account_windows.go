package ui

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"slices"

	"bookpress/internal/atomicfile"
	"bookpress/internal/storage"
)

const catalogAccountTimer = 4

// The hint lives with this user's website profile, never in the portable
// library. It cannot authenticate requests or affect website permissions.
func (a *DesktopApp) catalogHintPath() string {
	return filepath.Join(filepath.Dir(a.appDataDir), "ZLibrary", "signed-in.json")
}

func (a *DesktopApp) CatalogSignedIn() []string {
	var sites []string
	data, err := os.ReadFile(a.catalogHintPath())
	if err != nil || len(data) > 1024 || json.Unmarshal(data, &sites) != nil {
		return nil
	}
	return sites
}

func (a *DesktopApp) clearCatalogHints() {
	_ = os.Remove(a.catalogHintPath())
	a.postReaderMessage("catalog-account:clear")
}

func (w *catalogWindow) reportAccount(source, state string) {
	if activeApp == nil || w.clearing || w.origin(source) == "" || (state != "in" && state != "guest") {
		return
	}
	u, err := url.Parse(source)
	if err != nil || u.Host == "" {
		return
	}
	if w.accountSite == u.Host && w.accountState == state {
		return
	}
	w.accountSite, w.accountState = u.Host, state
	a := activeApp
	sites := a.CatalogSignedIn()
	if slices.Contains(sites, u.Host) != (state == "in") {
		if state == "in" {
			sites = append(sites, u.Host)
		} else {
			sites = slices.DeleteFunc(sites, func(s string) bool { return s == u.Host })
		}
		if len(sites) == 0 {
			_ = os.Remove(a.catalogHintPath())
		} else {
			data, _ := json.Marshal(sites)
			_ = atomicfile.WriteBytes(a.catalogHintPath(), data)
		}
	}
	a.postReaderMessage("catalog-account:" + state + ":" + u.Host)
}

// The user can sign in or out without a page navigation. Only poll while
// the explicit account window is visible, on the native UI thread.
func (w *catalogWindow) pollAccount() {
	if w.read != nil || !w.presented || w.clearing || w.accountPending || w.browser == nil || w.httpStatus >= 400 {
		return
	}
	source := w.browser.stringProperty(4)
	if w.origin(source) == "" {
		return
	}
	w.accountPending = true
	err := w.browser.runCatalogScript(catalogAccountScript, func(raw string) {
		w.accountPending = false
		if w.browser == nil || w.read != nil || !w.presented || w.clearing || source != w.browser.stringProperty(4) {
			return
		}
		var status string
		if json.Unmarshal([]byte(raw), &status) == nil {
			w.reportAccount(source, status)
		}
	})
	if err != nil {
		w.accountPending = false
	}
}

// Keep bootstrap output bounded even if a local profile has been modified.
func (a *DesktopApp) CatalogAccounts() []string {
	sites := a.CatalogSignedIn()
	return slices.DeleteFunc(sites, func(s string) bool { return !slices.Contains(storage.ZLibrarySites(), s) })
}
