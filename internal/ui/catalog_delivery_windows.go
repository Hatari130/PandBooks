package ui

import (
	"net/url"
	"strings"

	"golang.org/x/net/publicsuffix"
)

// The URL on the button identifies the start of a transfer. An attachment
// may arrive at the end of an HTTP redirect chain. WebView2 assigns the same
// navigation ID to those hops, unlike a script, popup or new user navigation.
// Keep only the current URL on the owning thread and discard it at completion.
type catalogDelivery struct {
	navigation uint64
	hops       int
	current    string
}

func withoutFragment(raw string) string {
	raw, _, _ = strings.Cut(raw, "#")
	return raw
}

// A non-catalog host is eligible only for the very next file response in
// an already pinned redirect. It never becomes a trusted browsing origin.
func catalogFileEndpoint(raw string) bool {
	if len(raw) > 16384 || strings.ContainsAny(raw, "\\\r\n\x00") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Opaque != "" || u.Host != u.Hostname() {
		return false
	}
	host := u.Hostname()
	if len(host) > 253 {
		return false
	}
	labels := strings.Split(host, ".")
	if len(labels) < 2 {
		return false
	}
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				return false
			}
		}
	}
	_, ok := publicsuffix.PublicSuffix(labels[len(labels)-1])
	return ok
}

func (c *catalogDelivery) advance(detail, offered, raw string, nav uint64, redirect, permitted bool) bool {
	if !permitted || nav == 0 || len(raw) > 16384 {
		*c = catalogDelivery{}
		return false
	}
	if !redirect {
		*c = catalogDelivery{}
		if !matchesCatalogFile(detail, raw, offered) {
			return false
		}
		c.navigation = nav
	} else {
		if c.navigation != nav || c.hops >= 6 || c.current == "" {
			*c = catalogDelivery{}
			return false
		}
		c.hops++
	}
	c.current = withoutFragment(raw)
	return true
}

func (c *catalogDelivery) redirected(raw string) bool {
	return c.navigation != 0 && c.hops > 0 && c.current != "" && withoutFragment(raw) == c.current
}

func (w *catalogWindow) allowFileRequest(raw string) bool {
	r := w.read
	return r != nil && r.download != nil && r.download.armed && r.download.op == nil && r.ctx.Err() == nil &&
		!w.resting && !w.clearing && r.download.delivery.redirected(raw)
}

func (d *catalogDownload) accepts(detail, raw string) bool {
	if d.delivery.hops > 0 {
		return d.delivery.redirected(raw)
	}
	return matchesCatalogFile(detail, raw, d.offered)
}
