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

// AC-7, SPEC-01 §3: every /admin POST is wrapped in the same cross-origin check.
func TestCrossSiteAdminPostsRejected(t *testing.T) {
	b := newServer(t, opts{}).browser(t)
	for _, r := range adminRoutes("00000000-0000-7000-8000-000000000001") {
		if r[0] != "POST" {
			continue
		}
		for _, h := range []map[string]string{{"Sec-Fetch-Site": "cross-site"}, {"Origin": "https://evil.example"}} {
			if got := b.do("POST", r[1], url.Values{"admin_password": {"x"}}, h); got.StatusCode != http.StatusForbidden {
				t.Errorf("POST %s with %v: status %d, want 403", r[1], h, got.StatusCode)
			}
		}
	}
}
