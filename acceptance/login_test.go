package acceptance

import (
	"net/http"
	"strings"
	"testing"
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
		{"unknown number", "0912345670", "some-long-password-here"},
		{"malformed number", "12345", "some-long-password-here"},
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
