package ui

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"time"

	"bookpress/internal/catalog"
)

// A normal search only reads metadata. Only a user-initiated lookup may
// activate the title of a unique matching edition on the same search page.
type catalogChoice struct {
	activate, observe string
	active            bool
	clicked           time.Time
}

func newCatalogChoice(selection catalog.Selection) *catalogChoice {
	// The argument is a closed struct of strings, JSON escaped by encoding/json.
	// No raw website source, query, selector or link is interpolated as code.
	arg, _ := json.Marshal(selection)
	return &catalogChoice{activate: catalogSnapshotFor(string(arg), true), observe: catalogSnapshotFor(string(arg), false)}
}

func (a *DesktopApp) ResolveCatalog(ctx context.Context, search string, choice catalog.Selection) (string, error) {
	if choice.Title == "" || !strings.HasPrefix(search, catalogOrigin(search)+"/s/") {
		return "", catalog.ErrNoLink
	}
	page, err := a.readCatalog(ctx, search, newCatalogChoice(choice))
	if err != nil {
		return "", err
	}
	if len(page.Items) != 1 || page.Items[0].Path == "" {
		return "", catalog.ErrNoLink
	}
	return page.Items[0].Path, nil
}

// Intercept the title link before navigating or opening a popup. The
// HTTP handler validates the path again on the user's selected origin.
func (w *catalogWindow) captureCatalogChoice(raw string) bool {
	r := w.read
	if r == nil || r.choice == nil || !r.choice.active || w.clearing || w.resting || r.ctx.Err() != nil {
		return false
	}
	if w.origin(raw) == "" || w.origin(raw) != w.origin(r.target) {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.Contains(u.Path, "/book/") {
		return false
	}
	w.finishRead(catalog.Page{Items: []catalog.Book{{Path: u.EscapedPath()}}}, nil)
	return true
}

func (w *catalogWindow) handleCatalogChoice(view catalogSnapshot) {
	r := w.read
	c := r.choice
	switch view.State {
	case "located":
		if len(view.Items) == 1 && view.Items[0].Path != "" {
			w.finishRead(catalog.Page{Items: []catalog.Book{{Path: view.Items[0].Path}}}, nil)
		} else {
			w.finishRead(catalog.Page{}, catalog.ErrNoLink)
		}
	case "opening":
		if c.clicked.IsZero() {
			c.clicked = time.Now()
		}
	case "ambiguous":
		w.finishRead(catalog.Page{}, catalog.ErrAmbiguous)
	default:
		c.active = false
		if time.Since(r.loaded) > 4*time.Second {
			reason := catalog.ErrNoLink
			if view.State == "pending" && c.clicked.IsZero() {
				reason = catalog.ErrNoMatch
			}
			w.finishRead(catalog.Page{}, reason)
		}
	}
}
