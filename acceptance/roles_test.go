package acceptance

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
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

// AC-13, FR-5: inside every transaction of an Admin request, with landlords in the database, the app role sees no landlord
// row and no landlord is set.
func TestAdminSeesNoLandlordRows(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	var record atomic.Bool
	s := newServer(t, opts{tx: func(tx pgx.Tx, id string) {
		if !record.Load() {
			return
		}
		var n int
		err := tx.QueryRow(context.Background(), `SELECT count(*) FROM landlords`).Scan(&n)
		mu.Lock()
		seen = append(seen, fmt.Sprintf("landlord=%q rows=%d err=%v", id, n, err))
		mu.Unlock()
	}})
	s.env.NewLandlord(t)
	s.env.NewLandlord(t)
	b := adminIn(t, s, s.env.SharedAdmin(t))
	record.Store(true)
	for _, p := range []string{"/", "/admin", "/admin/landlords/new"} {
		b.get(p)
	}
	record.Store(false)
	mu.Lock()
	defer mu.Unlock()
	if len(seen) == 0 {
		t.Fatal("no request transaction was reported (web.Config.LandlordTx)")
	}
	for _, got := range seen {
		if got != `landlord="" rows=0 err=<nil>` {
			t.Errorf("an Admin request transaction: %s; want no landlord and 0 rows", got)
		}
	}
}

// AC-13, FR-11, review of C-01-006: other methods on /admin itself are guarded too: 404 for a landlord, /login when signed out.
func TestAdminPathOtherMethodsGuarded(t *testing.T) {
	s := newServer(t, opts{})
	_, b := signedIn(t, s)
	if got := b.post("/admin", url.Values{}); got.StatusCode != http.StatusNotFound {
		t.Errorf("landlord POST /admin: status %d, want 404", got.StatusCode)
	}
	wantRedirect(t, s.browser(t).post("/admin", url.Values{}), "/login")
}
