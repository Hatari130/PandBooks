package server

import (
	"bytes"
	"encoding/base64"
	"image/jpeg"
	"net/http"
	"strings"
	"unicode"

	"bookpress/internal/catalog"
)

// A website is untrusted even after the user has signed in. Return just
// validated text, canonical book paths and small, inline JPEG thumbnails.
// In particular the reader never fetches a remote image or renders site HTML.
func (s *Server) readCatalogPage(w http.ResponseWriter, r *http.Request, link, site, path string, page int) {
	if s.readCatalog == nil {
		writeErr(w, http.StatusServiceUnavailable, catalog.ErrWindow)
		return
	}
	reply, err := s.readCatalog(r.Context(), link)
	if r.Context().Err() != nil {
		return
	}
	if err != nil {
		writeCatalogError(w, err)
		return
	}
	out := catalog.Page{Items: []catalog.Book{}, Next: reply.Next && path == "" && page < 100}
	seen := map[string]bool{}
	for _, item := range reply.Items {
		item.Title = catalogLabel(item.Title, 350)
		item.Author = catalogLabel(item.Author, 220)
		item.Year = catalogLabel(item.Year, 20)
		item.Publisher = catalogLabel(item.Publisher, 180)
		item.Language = catalogLabel(item.Language, 45)
		item.Format = strings.ToUpper(catalogLabel(item.Format, 15))
		item.Size = catalogLabel(item.Size, 36)
		item.ISBN = catalogLabel(item.ISBN, 80)
		if item.Availability != catalog.Removed && item.Availability != catalog.Unavailable {
			item.Availability = ""
		}
		item.Path = zDetailPath(item.Path, site)
		if path != "" {
			// A detail page cannot send a second link back to the shelf.
			item.Path = path
			item.Description = catalogLabel(item.Description, 2200)
		} else {
			item.Description = ""
		}
		if item.Title == "" || (item.Path != "" && seen[item.Path]) {
			continue
		}
		seen[item.Path] = true
		item.Cover = catalogThumbnail(item.Cover)
		out.Items = append(out.Items, item)
		if path != "" || len(out.Items) == 100 {
			break
		}
	}
	if len(out.Items) == 0 {
		out.Next = false
		if len(reply.Items) > 0 || path != "" {
			writeErr(w, http.StatusBadGateway, catalog.ErrPage)
			return
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) resolveCatalogPath(w http.ResponseWriter, r *http.Request, link, site string, choice catalog.Selection) {
	if s.resolveCatalog == nil {
		writeCatalogError(w, catalog.ErrNoLink)
		return
	}
	choice.Title = catalogLabel(choice.Title, 350)
	choice.Author = catalogLabel(choice.Author, 220)
	choice.Year = catalogLabel(choice.Year, 20)
	choice.Publisher = catalogLabel(choice.Publisher, 180)
	choice.Language = catalogLabel(choice.Language, 45)
	choice.Format = strings.ToUpper(catalogLabel(choice.Format, 15))
	choice.Size = catalogLabel(choice.Size, 36)
	choice.ISBN = catalogLabel(choice.ISBN, 80)
	if choice.Title == "" {
		writeErr(w, http.StatusBadRequest, catalog.ErrNoLink)
		return
	}
	raw, err := s.resolveCatalog(r.Context(), link, choice)
	if r.Context().Err() != nil {
		return
	}
	if err != nil {
		writeCatalogError(w, err)
		return
	}
	path := zDetailPath(raw, site)
	if path == "" {
		writeCatalogError(w, catalog.ErrNoLink)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"path": path})
}

func writeCatalogError(w http.ResponseWriter, err error) {
	status := http.StatusBadGateway
	switch err {
	case catalog.ErrRemoved, catalog.ErrUnavailable:
		code := "catalog_unavailable"
		status = http.StatusConflict
		if err == catalog.ErrRemoved {
			status = http.StatusGone
			code = "catalog_removed"
		}
		writeJSON(w, status, map[string]any{"error": true, "code": code, "message": err.Error()})
		return
	case catalog.ErrClosed:
		status = http.StatusConflict
	case catalog.ErrWindow:
		status = http.StatusServiceUnavailable
	case catalog.ErrTimeout:
		status = http.StatusGatewayTimeout
	case catalog.ErrLimited:
		status = http.StatusTooManyRequests
	case catalog.ErrTooLarge:
		status = http.StatusRequestEntityTooLarge
	case catalog.ErrQuota:
		status = http.StatusTooManyRequests
	case catalog.ErrNetwork, catalog.ErrVerify, catalog.ErrPage, catalog.ErrDenied,
		catalog.ErrDetailNetwork, catalog.ErrFileNetwork, catalog.ErrNoNavigation, catalog.ErrFilePage,
		catalog.ErrOffer, catalog.ErrAttachment, catalog.ErrTransfer, catalog.ErrInvalidFile,
		catalog.ErrNoLink, catalog.ErrNoMatch, catalog.ErrAmbiguous:
	default:
		if code, ok := err.(catalog.HTTPError); !ok || code < 400 || code > 599 {
			status = http.StatusServiceUnavailable
			err = catalog.ErrWindow
		}
	}
	writeErr(w, status, err)
}

func catalogLabel(s string, limit int) string {
	s = strings.Join(strings.Fields(s), " ")
	var b strings.Builder
	for _, r := range s {
		if unicode.IsControl(r) || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) {
			continue
		}
		if limit == 0 {
			break
		}
		b.WriteRune(r)
		limit--
	}
	return b.String()
}

func catalogThumbnail(value string) string {
	const prefix = "data:image/jpeg;base64,"
	payload, ok := strings.CutPrefix(value, prefix)
	if !ok || len(payload) > 32<<10 {
		return ""
	}
	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return ""
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 160 || cfg.Height > 240 {
		return ""
	}
	return prefix + base64.StdEncoding.EncodeToString(data)
}
