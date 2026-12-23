package acceptance

// Regression tests from the C-01-012 reviews. Solo database: they send Admin passwords (PLAN-01 §1).

import (
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cleonvoid/rent-rooms-management/internal/testdb"
)

// FR-11, PLAN-01 §1: an Admin session that expires while a wrong password is being checked goes to /login, for create and
// for a confirmation alike, and nothing changes.
func TestAdminExpiresDuringFailedConfirmation(t *testing.T) {
	var during atomic.Pointer[func()]
	s, a, ab := solo(t, opts{hook: func() {
		if f := during.Swap(nil); f != nil {
			(*f)()
		}
	}})
	l := s.env.NewLandlord(t)
	expire := func() { ab.idle(31 * time.Minute) }
	path := "/admin/landlords/" + l.ID + "/reset-password"
	rid := ab.requestID(path)
	before := account(t, s.env, l.UserID)
	during.Store(&expire)
	wantRedirect(t, ab.post(path, url.Values{"admin_password": {a.Password + "x"}, "request_id": {rid}}), "/login")
	if account(t, s.env, l.UserID) != before {
		t.Error("the account changed")
	}

	ab = adminIn(t, s, a)
	rid = ab.requestID("/admin/landlords/new")
	during.Store(&expire)
	wantRedirect(t, ab.post("/admin/landlords", url.Values{"name": {"Nhà trọ Hết Giờ"}, "phone": {testdb.Phone()},
		"admin_password": {a.Password + "x"}, "request_id": {rid}}), "/login")
}

// FR-11: a failed confirmation is activity like any Admin POST, for create and for a confirmation alike.
func TestFailedConfirmationIsActivity(t *testing.T) {
	s, a, ab := solo(t, opts{})
	l := s.env.NewLandlord(t)
	cases := []struct{ form, post string }{{"/admin/landlords/new", "/admin/landlords"},
		{"/admin/landlords/" + l.ID + "/disable", "/admin/landlords/" + l.ID + "/disable"}}
	for _, c := range cases {
		rid := ab.requestID(c.form) // the form's GET is activity too, so it comes before the idle time
		ab.idle(29 * time.Minute)
		wantStatus(t, ab.post(c.post, url.Values{"name": {"Nhà trọ Hoạt Động"}, "phone": {testdb.Phone()},
			"admin_password": {a.Password + "x"}, "request_id": {rid}}), http.StatusUnauthorized)
		ab.idle(29 * time.Minute)
		wantStatus(t, ab.get("/admin"), http.StatusOK)
	}
}

// SPEC-01 §3 Login, applied to Admin: an empty Admin password gets 401 and an audit entry, but no hash and no wait.
func TestEmptyAdminPasswordNotCounted(t *testing.T) {
	s, a, ab := solo(t, opts{})
	l := s.env.NewLandlord(t)
	for range 6 {
		wantStatus(t, ab.confirm(l.ID, "disable", ""), http.StatusUnauthorized)
	}
	if n := countRows(t, s.env, `SELECT count(*) FROM login_waits`); n != 0 {
		t.Errorf("%d login_waits rows after empty passwords, want 0", n)
	}
	wantStatus(t, ab.confirm(l.ID, "disable", a.Password), http.StatusOK)
	if n := len(audits(t, s.env, `target_landlord_id = $1 AND reason = 'no_password'`, l.ID)); n != 6 {
		t.Errorf("%d no_password entries, want 6", n)
	}
}

// FR-12: a missing or malformed request_id is a refused action, audited.
func TestBadRequestIDAudited(t *testing.T) {
	s, a, ab := solo(t, opts{})
	l := s.env.NewLandlord(t)
	for _, rid := range []string{"", "not-a-uuid"} {
		wantStatus(t, ab.post("/admin/landlords/"+l.ID+"/disable", url.Values{"admin_password": {a.Password}, "request_id": {rid}}),
			http.StatusBadRequest)
	}
	if n := len(audits(t, s.env, `target_landlord_id = $1 AND reason = 'bad_request' AND outcome = 'refused'`, l.ID)); n != 2 {
		t.Errorf("%d bad_request entries, want 2", n)
	}
}

// A NUL byte or invalid UTF-8 in the create form is refused with 422, not a database error.
func TestCreateOddInput(t *testing.T) {
	s, a, ab := solo(t, opts{})
	for _, f := range [][2]string{{"Nhà trọ\x00Lạ", testdb.Phone()}, {"Nhà trọ Lạ", "09\xff12345678"}, {"Nhà trọ \xff", testdb.Phone()}} {
		wantStatus(t, ab.createLandlord(f[0], f[1], a.Password), http.StatusUnprocessableEntity)
	}
	if n := countRows(t, s.env, `SELECT count(*) FROM memberships`); n != 0 {
		t.Errorf("%d landlords created from odd input, want 0", n)
	}
}

// DEC-4: an Admin 429 says when to retry, like Login's.
func TestAdminWaitHasRetryAfter(t *testing.T) {
	s, a, ab := solo(t, opts{})
	l := s.env.NewLandlord(t)
	for range 5 {
		wantStatus(t, ab.confirm(l.ID, "disable", a.Password+"x"), http.StatusUnauthorized)
	}
	r := ab.confirm(l.ID, "disable", a.Password)
	wantStatus(t, r, http.StatusTooManyRequests)
	if r.Header.Get("Retry-After") == "" {
		t.Error("429 without Retry-After")
	}
}

// The created result shows the account code, as in the mock-up.
func TestCreateShowsAccountCode(t *testing.T) {
	s, a, ab := solo(t, opts{})
	phone := testdb.Phone()
	r := ab.createLandlord("Nhà trọ Có Mã", phone, a.Password)
	wantStatus(t, r, http.StatusOK)
	var code string
	s.env.Super.QueryRow(t.Context(), `SELECT upper(right(m.landlord_id::text, 6)) FROM users u JOIN memberships m
		ON m.user_id = u.id WHERE u.phone = $1`, phone).Scan(&code)
	if code == "" || !strings.Contains(r.body, code) {
		t.Errorf("the result page lacks the account code %q", code)
	}
}

// SPEC-01 §3 Routes (approved 2026-12-23): after the Admin password and confirmation that the target exists, a previously
// successful request_id gets 409 before the status is checked. The action is never applied twice and no password is shown again.
func TestRepeatPrecedence(t *testing.T) {
	s, a, ab := solo(t, opts{})
	l, other := s.env.NewLandlord(t), s.env.NewLandlord(t)
	path := "/admin/landlords/" + l.ID + "/reset-password"
	rid := ab.requestID(path)
	post := func(path, password string) resp {
		return ab.post(path, url.Values{"admin_password": {password}, "request_id": {rid}})
	}
	wantStatus(t, post(path, a.Password), http.StatusOK)

	wantStatus(t, post(path, ""), http.StatusUnauthorized) // authentication comes first
	wantStatus(t, post(path, a.Password+"x"), http.StatusUnauthorized)
	wantStatus(t, post("/admin/landlords/00000000-0000-7000-8000-00000000beef/reset-password", a.Password), http.StatusNotFound) // then the target
	before := account(t, s.env, other.UserID)
	wantStatus(t, post("/admin/landlords/"+other.ID+"/disable", a.Password), http.StatusConflict) // an existing target: 409
	if account(t, s.env, other.UserID) != before {
		t.Error("a used request_id changed another landlord")
	}
	wantStatus(t, ab.confirm(l.ID, "disable", a.Password), http.StatusOK)
	r := post(path, a.Password) // 409, even though the status changed since
	wantStatus(t, r, http.StatusConflict)
	if hasNewPassword(r) {
		t.Error("the repeat showed a password")
	}
	if n := len(audits(t, s.env, `request_id = $1 AND outcome = 'ok'`, rid)); n != 1 {
		t.Errorf("%d success entries for the request_id, want 1", n)
	}
}
