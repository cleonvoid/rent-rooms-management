package acceptance

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// FIX-15: every response tells the browser to run only the app's own files and never to show the app inside another site.
func TestSecurityHeaders(t *testing.T) {
	s := newServer(t, opts{})
	_, b := signedIn(t, s)
	for _, path := range []string{"/", "/login", "/static/app.css", "/no-such-page", "/b/unknown"} {
		h := b.get(path).Header
		if csp := h.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") || !strings.Contains(csp, "frame-ancestors 'none'") {
			t.Errorf("%s: Content-Security-Policy %q", path, csp)
		}
		if h.Get("X-Content-Type-Options") != "nosniff" || h.Get("X-Frame-Options") != "DENY" {
			t.Errorf("%s: nosniff %q, frame %q", path, h.Get("X-Content-Type-Options"), h.Get("X-Frame-Options"))
		}
	}
}

// FIX-12: with no room to read, the page has no fields and doesn't run their script, which would stop with an error.
func TestEmptyReadingsPageHasNoScript(t *testing.T) {
	s := newServer(t, opts{})
	l, b := signedIn(t, s)
	committed(t, s.env, l, func(tx pgx.Tx) { setupRow(t, tx, l, "2027-01-01", "notebook") })
	r := b.get("/readings?month=2027-01")
	wantIn(t, r, `data-month="2027-01"`)
	if strings.Contains(r.body, "readings.js") {
		t.Error("readings.js runs on a page with no field")
	}
}
