package acceptance

import (
	"fmt"
	mrand "math/rand/v2"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cleonvoid/rent-rooms-management/internal/testdb"
)

// AC-1
func TestSignInShowsOwnHome(t *testing.T) {
	s := newServer(t, opts{})
	l, b := signedIn(t, s)
	r := b.get("/")
	wantStatus(t, r, http.StatusOK)
	if !strings.Contains(r.body, l.Name) {
		t.Errorf("Home does not show the landlord name %q", l.Name)
	}
	if !strings.Contains(r.body, `lang="vi"`) {
		t.Error(`Home is not in Vietnamese (no lang="vi")`)
	}
}

// AC-3
func TestEveryFailureLooksTheSame(t *testing.T) {
	s := newServer(t, opts{})
	l := s.env.NewLandlord(t)
	disabled := s.env.NewLandlord(t)
	if _, err := s.env.Owner.Exec(t.Context(), `UPDATE users SET disabled_at = now() WHERE phone = $1`, disabled.Phone); err != nil {
		t.Fatal(err)
	}
	cases := []struct{ name, phone, password string }{
		{"wrong password", l.Phone, l.Password + "x"},
		{"unknown number", testdb.Phone(), "some-long-password-here"},                             // random: waits persist between runs (PLAN-01 §1)
		{"malformed number", fmt.Sprintf("1%04d", mrand.IntN(10_000)), "some-long-password-here"}, // random too: its wait persists
		{"disabled account", disabled.Phone, disabled.Password},
	}
	var first string
	for _, c := range cases {
		r := s.browser(t).login(c.phone, c.password)
		wantStatus(t, r, http.StatusUnauthorized)
		// The page may show back the number its own user typed; everything else must be identical.
		page := strings.ReplaceAll(r.body, c.phone, "")
		if first == "" {
			first = page
		} else if page != first {
			t.Errorf("%s: page differs from %s", c.name, cases[0].name)
		}
	}
}

// AC-3
func TestDisabledUserSessionEnds(t *testing.T) {
	s := newServer(t, opts{})
	l, b := signedIn(t, s)
	if _, err := s.env.Owner.Exec(t.Context(), `UPDATE users SET disabled_at = now() WHERE phone = $1`, l.Phone); err != nil {
		t.Fatal(err)
	}
	wantRedirect(t, b.get("/"), "/login")
}

// AC-3, SPEC-01 §3 Login: an empty field is refused before any password check or throttle, with its own message, and is never
// counted: 60 empty submits from one address leave the address and the number free.
func TestEmptyFieldsRecordNothing(t *testing.T) {
	var checks atomic.Int32
	s := newServer(t, opts{hook: func() { checks.Add(1) }})
	l := s.env.NewLandlord(t)
	b := s.browser(t)
	failure := b.login(l.Phone, l.Password+"x").body
	checks.Store(0)
	for i := range 60 {
		form := url.Values{"phone": {l.Phone}, "password": {""}}
		if i%2 == 1 {
			form = url.Values{"phone": {""}, "password": {l.Password}}
		}
		r := b.post("/login", form)
		wantStatus(t, r, http.StatusBadRequest)
		if strings.ReplaceAll(r.body, l.Phone, "") == strings.ReplaceAll(failure, l.Phone, "") {
			t.Fatal("an empty field shows the wrong-password page, want its own message")
		}
	}
	if n := checks.Load(); n != 0 {
		t.Errorf("%d password checks for empty fields, want 0", n)
	}
	wantRedirect(t, b.login(l.Phone, l.Password), "/")
}

// AC-3, review of C-01-005: odd input in the phone field (a NUL byte, invalid UTF-8, letters) is an ordinary failure: the
// same 401 page as an unknown number and one dummy password check, never a 503.
func TestMalformedNumbersLookTheSame(t *testing.T) {
	var checks atomic.Int32
	s := newServer(t, opts{hook: func() { checks.Add(1) }})
	want := withoutPhone(s.browser(t).login(testdb.Phone(), "some-long-password-here").body)
	for _, phone := range []string{"0912\x00" + testdb.Phone()[4:], "09\xff\xfe" + testdb.Phone()[4:], "abc" + testdb.Phone()[3:]} { // random: waits persist
		checks.Store(0)
		r := s.browser(t).login(phone, "some-long-password-here")
		wantStatus(t, r, http.StatusUnauthorized)
		if n := checks.Load(); n != 1 {
			t.Errorf("%q: %d password checks, want 1", phone, n)
		}
		if withoutPhone(r.body) != want {
			t.Errorf("%q: page differs from an unknown number's", phone)
		}
	}
}

// withoutPhone blanks the phone field's value, which shows back what its own user typed (escaped).
var phoneValue = regexp.MustCompile(`(id="phone"[^>]*value=")[^"]*"`)

func withoutPhone(body string) string { return phoneValue.ReplaceAllString(body, `$1"`) }
