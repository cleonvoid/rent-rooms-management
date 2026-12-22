package acceptance

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

const sessionLifetime = 30 * 24 * time.Hour // DEC-3

// AC-2
func TestSessionSurvivesRestart(t *testing.T) {
	s := newServer(t, opts{})
	l := s.env.NewLandlord(t)
	b := s.browser(t)
	r := b.login(l.Phone, l.Password)
	wantRedirect(t, r, "/")
	var c *http.Cookie
	for _, sc := range r.Cookies() {
		if sc.Name == sessionCookie {
			c = sc
		}
	}
	if c == nil {
		t.Fatal("no session cookie set")
	}
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.MaxAge != int(sessionLifetime.Seconds()) {
		t.Errorf("cookie = HttpOnly %v Secure %v SameSite %v Path %q MaxAge %d; want true true Lax / %d",
			c.HttpOnly, c.Secure, c.SameSite, c.Path, c.MaxAge, int(sessionLifetime.Seconds()))
	}
	restarted := newServer(t, opts{clock: s.clock})
	r = restarted.withCookie(t, c).get("/")
	wantStatus(t, r, http.StatusOK)
	if !strings.Contains(r.body, l.Name) {
		t.Error("after a restart and a new browser, Home does not show her landlord")
	}
}

// AC-2
func TestSessionExpiresAfter30Days(t *testing.T) {
	s := newServer(t, opts{})
	_, b := signedIn(t, s)
	s.clock.Advance(sessionLifetime - time.Second)
	wantStatus(t, b.get("/"), http.StatusOK)
	s.clock.Advance(time.Second)
	wantRedirect(t, b.get("/"), "/login")
}

// AC-2
func TestSignOutEndsSession(t *testing.T) {
	s := newServer(t, opts{})
	_, b := signedIn(t, s)
	old := b.session()
	if old == nil {
		t.Fatal("no session cookie")
	}
	wantRedirect(t, b.post("/logout", nil), "/login")
	if b.session() != nil {
		t.Error("sign-out did not clear the cookie")
	}
	wantRedirect(t, s.withCookie(t, old).get("/"), "/login")
}

// AC-2
func TestNoStoreOnSignedInPages(t *testing.T) {
	s := newServer(t, opts{})
	_, b := signedIn(t, s)
	r := b.get("/")
	wantStatus(t, r, http.StatusOK)
	if !strings.Contains(r.Header.Get("Cache-Control"), "no-store") {
		t.Errorf("Cache-Control = %q, want no-store", r.Header.Get("Cache-Control"))
	}
}
