package acceptance

import (
	"net/http"
	"net/url"
	"testing"
	"time"
)

// AC-16: an action after 29 idle minutes works and restarts the idle timer; 30 more idle minutes end the session.
func TestAdminIdleTimeout(t *testing.T) {
	s := newServer(t, opts{})
	b := adminIn(t, s, s.env.SharedAdmin(t))
	b.idle(29 * time.Minute)
	wantStatus(t, b.get("/admin/landlords/new"), http.StatusOK)
	b.idle(29*time.Minute + 59*time.Second)
	wantStatus(t, b.get("/admin/landlords/new"), http.StatusOK)
	b.idle(30 * time.Minute)
	wantRedirect(t, b.get("/admin"), "/login")
	wantRedirect(t, b.get("/admin/landlords/new"), "/login")
}

// AC-16, DEC-11: 12 hours after sign-in the session ends, however active it was.
func TestAdminOverallLimit(t *testing.T) {
	s := newServer(t, opts{})
	b := adminIn(t, s, s.env.SharedAdmin(t))
	age := func(d time.Duration) { // sign-in moves back; the last activity stays now
		b.t.Helper()
		_, err := s.env.Super.Exec(t.Context(), `UPDATE admin_sessions SET created_at = created_at - $2::interval,
			expires_at = expires_at - $2::interval WHERE token_hash = $1`, tokenHash(t, b.session()), d.String())
		if err != nil {
			t.Fatal(err)
		}
	}
	age(11*time.Hour + 59*time.Minute)
	wantStatus(t, b.get("/admin/landlords/new"), http.StatusOK)
	age(time.Minute)
	wantRedirect(t, b.get("/admin/landlords/new"), "/login")
}

// AC-16: a landlord session has no idle limit.
func TestLandlordSurvivesAdminIdle(t *testing.T) {
	s := newServer(t, opts{})
	_, b := signedIn(t, s)
	s.clock.Advance(31 * time.Minute)
	wantStatus(t, b.get("/"), http.StatusOK)
	s.clock.Advance(12 * time.Hour)
	wantStatus(t, b.get("/"), http.StatusOK)
}

// AC-16, FR-11: static files and /lang are not Admin activity.
func TestStaticAndLangDontExtend(t *testing.T) {
	s := newServer(t, opts{})
	b := adminIn(t, s, s.env.SharedAdmin(t))
	b.idle(20 * time.Minute)
	wantStatus(t, b.get("/static/app.css"), http.StatusOK)
	wantRedirect(t, b.post("/lang", url.Values{"lang": {"vi"}, "back": {"/admin"}}), "/admin")
	b.idle(10 * time.Minute)
	wantRedirect(t, b.get("/admin"), "/login")
}

// AC-16, FR-11, review of C-01-006: a GET to an /admin URL that doesn't exist is not activity.
func TestUnknownAdminURLDoesntExtend(t *testing.T) {
	s := newServer(t, opts{})
	b := adminIn(t, s, s.env.SharedAdmin(t))
	b.idle(20 * time.Minute)
	b.get("/admin/missing")
	b.idle(10 * time.Minute)
	wantRedirect(t, b.get("/admin"), "/login")
}
