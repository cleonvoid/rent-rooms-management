package acceptance

import (
	"net/http"
	"net/url"
	"testing"
)

// AC-7
func TestCrossSitePostsRejected(t *testing.T) {
	b := newServer(t, opts{}).browser(t) // CrossOriginProtection runs before any session check
	for _, path := range []string{"/login", "/logout", "/lang"} {
		for _, h := range []map[string]string{
			{"Sec-Fetch-Site": "cross-site"},
			{"Origin": "https://evil.example"},
		} {
			r := b.do("POST", path, url.Values{"lang": {"en"}}, h)
			if r.StatusCode != http.StatusForbidden {
				t.Errorf("POST %s with %v: status %d, want 403", path, h, r.StatusCode)
			}
		}
	}
}

// AC-7
func TestLangOpenRedirect(t *testing.T) {
	s := newServer(t, opts{})
	b := s.browser(t)
	for _, back := range []string{"https://evil.example", "//evil.example", "/\\evil.example"} {
		wantRedirect(t, b.post("/lang", url.Values{"lang": {"en"}, "back": {back}}), "/")
	}
	wantRedirect(t, b.post("/lang", url.Values{"lang": {"en"}, "back": {"/login"}}), "/login")
	wantStatus(t, b.post("/lang", url.Values{"lang": {"fr"}, "back": {"/login"}}), http.StatusBadRequest)
}
