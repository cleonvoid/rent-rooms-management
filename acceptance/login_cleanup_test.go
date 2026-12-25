package acceptance

import (
	"testing"
	"time"

	"github.com/cleonvoid/rent-rooms-management/internal/db"
	"github.com/cleonvoid/rent-rooms-management/internal/testdb"
)

// FIX-05: a sign-in removes expired sessions and attempts older than the window, and nothing still in use.
func TestSignInRemovesOldRows(t *testing.T) {
	env := testdb.Throwaway(t)
	ok(t, "migrate", db.Migrate(t.Context(), env.Owner))
	s := newServer(t, opts{env: env, clock: &clock{t: time.Now().AddDate(-2, 0, 0)}})
	l, _ := signedIn(t, s)
	s.browser(t).login("0900000001", "wrong password")
	s.clock.Advance(time.Until(time.Now().AddDate(2, 0, 0)))
	other := s.env.NewLandlord(t)
	b := s.browser(t)
	wantRedirect(t, b.login(other.Phone, other.Password), "/")
	s.browser(t).login("0900000002", "wrong password")
	wantRedirect(t, s.browser(t).login(l.Phone, l.Password), "/")
	for table, want := range map[string]int{"sessions": 2, "login_attempts": 1} {
		var n int
		ok(t, table, env.Super.QueryRow(t.Context(), "SELECT count(*) FROM "+table).Scan(&n))
		if n != want {
			t.Errorf("%d rows in %s, want %d", n, table, want)
		}
	}
	if r := b.get("/buildings"); r.StatusCode != 200 {
		t.Errorf("the session still in use: status %d", r.StatusCode)
	}
}
