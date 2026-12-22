package acceptance

import (
	"net/http"
	"sync"
	"testing"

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
