package acceptance

import (
	"net/http"
	"net/url"
	"sync"
	"testing"
)

// adminRoutes are every /admin route of SPEC-01 §3, with id standing for a landlord id.
func adminRoutes(id string) [][2]string {
	r := [][2]string{{"GET", "/admin"}, {"GET", "/admin/landlords/new"}, {"POST", "/admin/landlords"}}
	for _, a := range []string{"reset-password", "disable", "enable"} {
		r = append(r, [2]string{"GET", "/admin/landlords/" + id + "/" + a}, [2]string{"POST", "/admin/landlords/" + id + "/" + a})
	}
	return r
}

// AC-13: a landlord gets 404 on every /admin route, GET and POST, and nothing changes.
func TestLandlordGets404OnEveryAdminRoute(t *testing.T) {
	s := newServer(t, opts{})
	l, b := signedIn(t, s)
	before := account(t, s.env, l.UserID)
	form := url.Values{"name": {"Nhà trọ Không Có"}, "phone": {l.Phone}, "admin_password": {l.Password}, "request_id": {"00000000-0000-7000-8000-000000000001"}}
	for _, r := range adminRoutes(l.ID) {
		got := b.get(r[1])
		if r[0] == "POST" {
			got = b.post(r[1], form)
		}
		if got.StatusCode != http.StatusNotFound {
			t.Errorf("landlord %s %s: status %d, want 404", r[0], r[1], got.StatusCode)
		}
	}
	if account(t, s.env, l.UserID) != before {
		t.Error("a landlord's /admin request changed her account or sessions")
	}
	wantStatus(t, b.get("/"), http.StatusOK)
}

// AC-13, FR-9, FR-11: the Admin signs in on the same Login page and is sent from / to /admin.
func TestAdminSentFromHomeToAdmin(t *testing.T) {
	s := newServer(t, opts{})
	b := adminIn(t, s, s.env.SharedAdmin(t)) // asserts / → /admin
	wantRedirect(t, b.get("/"), "/admin")
}

// AC-13, FR-5: no transaction of an Admin request sets a landlord, so the app role reads no landlord rows for it.
func TestAdminSeesNoLandlordRows(t *testing.T) {
	var mu sync.Mutex
	var set []string
	s := newServer(t, opts{tx: func(id string) { mu.Lock(); set = append(set, id); mu.Unlock() }})
	b := adminIn(t, s, s.env.SharedAdmin(t))
	mu.Lock()
	set = nil
	mu.Unlock()
	for _, p := range []string{"/", "/admin", "/admin/landlords/new"} {
		b.get(p)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(set) == 0 {
		t.Fatal("no request transaction was reported (web.Config.LandlordTx)")
	}
	for _, id := range set {
		if id != "" {
			t.Errorf("an Admin request set landlord %s", id)
		}
	}
}
