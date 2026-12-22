package acceptance

import (
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/cleonvoid/rent-rooms-management/internal/admin"
	"github.com/cleonvoid/rent-rooms-management/internal/testdb"
)

// AC-5
func TestResetEndsSessions(t *testing.T) {
	s := newServer(t, opts{})
	l, b := signedIn(t, s)
	pw, err := admin.ResetPassword(t.Context(), s.env.Owner, testdb.LoginKey, l.Phone)
	if err != nil {
		t.Fatal(err)
	}
	wantRedirect(t, b.get("/"), "/login")
	wantStatus(t, s.browser(t).login(l.Phone, l.Password), http.StatusUnauthorized)
	wantRedirect(t, s.browser(t).login(l.Phone, pw), "/")
}

// AC-5: a sign-in that verified the old password while a reset ran leaves no working session.
func TestResetRacesSignIn(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	var once sync.Once
	var newPassword string
	s := newServer(t, opts{hook: func() {
		once.Do(func() {
			var err error
			if newPassword, err = admin.ResetPassword(t.Context(), env.Owner, testdb.LoginKey, l.Phone); err != nil {
				t.Errorf("reset: %v", err)
			}
		})
	}})
	wantStatus(t, s.browser(t).login(l.Phone, l.Password), http.StatusUnauthorized)
	if newPassword == "" {
		t.Fatal("the reset did not run between the password check and the session")
	}
	wantStatus(t, s.browser(t).login(l.Phone, l.Password), http.StatusUnauthorized)
	var n int
	if err := env.Owner.QueryRow(t.Context(), `SELECT count(*) FROM sessions WHERE user_id = $1`, l.UserID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("%d sessions survive the reset, want 0", n)
	}
}

// AC-5: an existing number, written differently, creates nothing.
func TestCreateDuplicatePhone(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	if _, err := admin.CreateLandlord(t.Context(), env.Owner, "Nhà trọ Trùng Số", "+84 "+l.Phone[1:]); err == nil {
		t.Error("created a second landlord with an existing phone number")
	}
	var users, landlords int
	err := env.Super.QueryRow(t.Context(),
		`SELECT (SELECT count(*) FROM users WHERE phone = $1), (SELECT count(*) FROM landlords WHERE name = 'Nhà trọ Trùng Số')`,
		l.Phone).Scan(&users, &landlords)
	if err != nil {
		t.Fatal(err)
	}
	if users != 1 || landlords != 0 {
		t.Errorf("users with the number = %d, duplicate landlords = %d; want 1 and 0", users, landlords)
	}
}

// AC-5, FR-4: a reset never changes disabled status; the new password still can't sign in.
func TestResetKeepsDisabled(t *testing.T) {
	s := newServer(t, opts{})
	l := s.env.NewLandlord(t)
	var at time.Time
	if err := s.env.Owner.QueryRow(t.Context(), `UPDATE users SET disabled_at = now() WHERE id = $1 RETURNING disabled_at`, l.UserID).Scan(&at); err != nil {
		t.Fatal(err)
	}
	pw, err := admin.ResetPassword(t.Context(), s.env.Owner, testdb.LoginKey, l.Phone)
	if err != nil {
		t.Fatal(err)
	}
	var after time.Time
	s.env.Super.QueryRow(t.Context(), `SELECT disabled_at FROM users WHERE id = $1`, l.UserID).Scan(&after)
	if !after.Equal(at) {
		t.Errorf("disabled_at %v after the reset, want %v", after, at)
	}
	wantStatus(t, s.browser(t).login(l.Phone, pw), http.StatusUnauthorized)
}

// AC-12, FR-13: create-admin makes one Admin, also when two run at once; a third is refused.
func TestCreateAdminOnlyOnce(t *testing.T) {
	env := testdb.Solo(t)
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range 2 {
		wg.Go(func() { _, errs[i] = admin.CreateAdmin(t.Context(), env.Owner, testdb.Phone()) })
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) {
		t.Errorf("two create-admin at once: errors %v; want exactly one to succeed", errs)
	}
	if _, err := admin.CreateAdmin(t.Context(), env.Owner, testdb.Phone()); err == nil {
		t.Error("a third create-admin succeeded")
	}
	if n := countRows(t, env, `SELECT count(*) FROM users WHERE is_admin`); n != 1 {
		t.Errorf("%d Admins, want 1", n)
	}
}

// AC-12, FR-13: the command resets the Admin's password, who has no landlord: new hash, Admin sessions gone, audited.
func TestCommandResetsAdmin(t *testing.T) {
	env := testdb.Solo(t)
	a := env.NewAdmin(t)
	if _, err := env.Super.Exec(t.Context(), `INSERT INTO admin_sessions (token_hash, user_id, created_at, last_seen_at, expires_at)
		VALUES (sha256(gen_random_uuid()::text::bytea), $1, now(), now(), now() + interval '12 hours')`, a.UserID); err != nil {
		t.Fatal(err)
	}
	var before string
	env.Super.QueryRow(t.Context(), `SELECT password_hash FROM users WHERE id = $1`, a.UserID).Scan(&before)
	pw, err := admin.ResetPassword(t.Context(), env.Owner, testdb.LoginKey, a.Phone)
	if err != nil || pw == "" || pw == a.Password {
		t.Fatalf("reset the Admin: password %q, err %v", pw, err)
	}
	var after string
	env.Super.QueryRow(t.Context(), `SELECT password_hash FROM users WHERE id = $1`, a.UserID).Scan(&after)
	if after == before {
		t.Error("the Admin's hash did not change")
	}
	if n := countRows(t, env, `SELECT count(*) FROM admin_sessions WHERE user_id = $1`, a.UserID); n != 0 {
		t.Errorf("%d Admin sessions survive the reset, want 0", n)
	}
	var since time.Time
	env.Super.QueryRow(t.Context(), `SELECT now() - interval '1 minute'`).Scan(&since)
	got := audits(t, env, `channel = 'cli' AND action = 'reset_password' AND outcome = 'ok' AND target_landlord_id IS NULL AND at >= $1`, since)
	if len(got) != 1 {
		t.Errorf("%d audit entries for the Admin reset, want 1", len(got))
	}
}
