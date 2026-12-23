package acceptance

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// AC-10
func TestDatabaseDownShowsErrorPage(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), "postgres://app:x@127.0.0.1:1/rentrooms_test?connect_timeout=1&sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	s := newServer(t, opts{pool: pool})
	phone := "0912000111"
	r := s.browser(t).login(phone, "some-long-password-here")
	wantStatus(t, r, http.StatusServiceUnavailable)
	if !pageIn(r.body, "vi") {
		t.Error("error page is not in her language")
	}
	for _, leak := range []string{"127.0.0.1", "dial", "goroutine", "pgx", "panic"} {
		if strings.Contains(r.body, leak) {
			t.Errorf("error page shows %q", leak)
		}
	}
	if strings.Contains(s.logs.String(), phone[1:]) {
		t.Error("log contains the phone number")
	}
}

// AC-10 (C-01-006 review): the error page follows the lang cookie, which needs no database.
func TestDatabaseDownFollowsLangCookie(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), "postgres://app:x@127.0.0.1:1/rentrooms_test?connect_timeout=1&sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	s := newServer(t, opts{pool: pool})
	b := s.browser(t)
	wantRedirect(t, b.post("/lang", url.Values{"lang": {"en"}, "back": {"/login"}}), "/login")
	r := b.login("0912000111", "some-long-password-here")
	wantStatus(t, r, http.StatusServiceUnavailable)
	if !pageIn(r.body, "en") {
		t.Error(`error page is not in English after choosing English`)
	}
}

// The switch still works on the error page when the browser holds a session cookie, which needs the database to check.
func TestDatabaseDownLangSwitchWithSession(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), "postgres://app:x@127.0.0.1:1/rentrooms_test?connect_timeout=1&sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	s := newServer(t, opts{pool: pool})
	b := s.withCookie(t, &http.Cookie{Name: "__Host-session", Value: strings.Repeat("A", 43)}) // well-formed: 32 bytes
	wantRedirect(t, b.post("/lang", url.Values{"lang": {"en"}, "back": {"/"}}), "/")
	r := b.get("/")
	wantStatus(t, r, http.StatusServiceUnavailable)
	if !pageIn(r.body, "en") {
		t.Error("the error page did not switch to English")
	}
}

// The error page's language switch leads to a page that exists, also after a failed POST (/logout has no GET).
func TestDatabaseDownSwitchAfterFailedPost(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), "postgres://app:x@127.0.0.1:1/rentrooms_test?connect_timeout=1&sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	s := newServer(t, opts{pool: pool})
	b := s.withCookie(t, &http.Cookie{Name: "__Host-session", Value: strings.Repeat("A", 43)}) // well-formed, so it is looked up
	for _, path := range []string{"/logout", "/login"} {
		r := b.post(path, url.Values{"phone": {"0912000111"}, "password": {"some-long-password-here"}})
		wantStatus(t, r, http.StatusServiceUnavailable)
		m := regexp.MustCompile(`name="back" value="([^"]*)"`).FindStringSubmatch(r.body)
		if m == nil {
			t.Fatalf("POST %s: error page has no language switch", path)
		}
		sw := b.post("/lang", url.Values{"lang": {"en"}, "back": {m[1]}})
		wantStatus(t, sw, http.StatusSeeOther)
		next := b.get(sw.Header.Get("Location"))
		if next.StatusCode != http.StatusServiceUnavailable || !pageIn(next.body, "en") {
			t.Errorf("after a failed POST %s the switch led to %s: status %d, want the English error page", path,
				sw.Header.Get("Location"), next.StatusCode)
		}
	}
}
