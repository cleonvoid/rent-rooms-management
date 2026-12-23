package acceptance

// Web Admin (C-01-012). Every test here sends Admin passwords, some of them wrong, so all run in the solo database
// (PLAN-01 §1): wrong passwords count against the Admin's number and would throttle a shared Admin.

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cleonvoid/rent-rooms-management/internal/testdb"
)

// solo starts a server on the solo database with a new Admin signed in.
func solo(t *testing.T, o opts) (*server, testdb.Admin, *browser) {
	t.Helper()
	o.env = testdb.Solo(t)
	s := newServer(t, o)
	a := s.env.NewAdmin(t)
	return s, a, adminIn(t, s, a)
}

func disabled(t *testing.T, env *testdb.Env, userID string) bool {
	t.Helper()
	var d bool
	if err := env.Super.QueryRow(t.Context(), `SELECT disabled_at IS NOT NULL FROM users WHERE id = $1`, userID).Scan(&d); err != nil {
		t.Fatal(err)
	}
	return d
}

func countRows(t *testing.T, env *testdb.Env, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := env.Super.QueryRow(t.Context(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// AC-12: the Admin list shows every landlord's name, masked phone, status and code, and never a full number.
func TestAdminSignInShowsList(t *testing.T) {
	s, a, ab := solo(t, opts{})
	l1, l2 := s.env.NewLandlord(t), s.env.NewLandlord(t)
	wantStatus(t, ab.confirm(l2.ID, "disable", a.Password), http.StatusOK)
	r := ab.get("/admin")
	wantStatus(t, r, http.StatusOK)
	if !strings.Contains(r.Header.Get("Cache-Control"), "no-store") {
		t.Error("Admin list is not no-store")
	}
	if !strings.Contains(r.body, "Admin") {
		t.Error("no Admin badge")
	}
	for _, c := range []struct {
		l      testdb.Landlord
		status string
	}{{l1, "enabled"}, {l2, "disabled"}} {
		if !strings.Contains(r.body, c.l.Name) || !strings.Contains(r.body, c.l.Phone[7:]) {
			t.Errorf("list lacks %s's name or the last 3 digits of the number", c.l.Name)
		}
		if strings.Contains(r.body, c.l.Phone) || strings.Contains(r.body, c.l.Phone[1:]) {
			t.Errorf("list shows %s's full number", c.l.Name)
		}
		if !strings.Contains(strings.ToLower(r.body), c.l.ID[len(c.l.ID)-6:]) {
			t.Errorf("list lacks %s's account code", c.l.Name)
		}
		// Each row carries data-landlord and data-status for tests (C-01-012); the page shows the status in words and an icon.
		row := regexp.MustCompile(`data-landlord="` + c.l.ID + `"[^>]*data-status="(\w+)"`).FindStringSubmatch(r.body)
		if row == nil || row[1] != c.status {
			t.Errorf("%s: status %v, want %s", c.l.Name, row, c.status)
		}
	}
	if strings.Contains(r.body, a.Phone) {
		t.Error("list shows the Admin's number")
	}
}

// AC-12: a landlord's Home carries the landlord badge.
func TestLandlordHomeHasBadge(t *testing.T) {
	s := newServer(t, opts{})
	_, b := signedIn(t, s)
	if r := b.get("/"); !strings.Contains(r.body, "Chủ trọ") {
		t.Error(`Home has no "Chủ trọ" badge`)
	}
}

// AC-14: a missing or wrong Admin password creates nothing and shows no password.
func TestCreateNeedsAdminPassword(t *testing.T) {
	s, a, ab := solo(t, opts{})
	phone := testdb.Phone()
	for _, pw := range []string{"", a.Password + "x"} {
		r := ab.createLandlord("Nhà trọ Chưa Tạo", phone, pw)
		wantStatus(t, r, http.StatusUnauthorized)
		if hasNewPassword(r) {
			t.Error("a refused create shows a password")
		}
	}
	if n := countRows(t, s.env, `SELECT (SELECT count(*) FROM landlords WHERE name = 'Nhà trọ Chưa Tạo') +
		(SELECT count(*) FROM users WHERE phone = $1)`, phone); n != 0 {
		t.Errorf("refused creates left %d rows, want 0", n)
	}
	if n := countRows(t, s.env, `SELECT count(*) FROM memberships`); n != 0 {
		t.Errorf("refused creates left %d memberships, want 0", n)
	}
}

// AC-14: with the right password the new landlord's password is shown once, not cached, and works.
func TestCreateShowsPasswordOnce(t *testing.T) {
	s, a, ab := solo(t, opts{})
	phone := testdb.Phone()
	r := ab.createLandlord("Nhà trọ Mới Tạo", phone, a.Password)
	wantStatus(t, r, http.StatusOK)
	if !strings.Contains(r.Header.Get("Cache-Control"), "no-store") {
		t.Error("result page is not no-store")
	}
	pw := newPassword(t, r)
	lb := s.browser(t)
	wantRedirect(t, lb.login(phone, pw), "/")
	if !strings.Contains(lb.get("/").body, "Nhà trọ Mới Tạo") {
		t.Error("the new landlord's Home does not show her name")
	}
}

// AC-14, DEC-13: the same request_id again is "already done": 409, no password, still one landlord.
func TestCreateRepeatGives409(t *testing.T) {
	s, a, ab := solo(t, opts{})
	rid := ab.requestID("/admin/landlords/new")
	form := url.Values{"name": {"Nhà trọ Bấm Hai Lần"}, "phone": {testdb.Phone()}, "admin_password": {a.Password}, "request_id": {rid}}
	wantStatus(t, ab.post("/admin/landlords", form), http.StatusOK)
	r := ab.post("/admin/landlords", form)
	wantStatus(t, r, http.StatusConflict)
	if hasNewPassword(r) {
		t.Error("the repeat shows a password")
	}
	if n := countRows(t, s.env, `SELECT count(*) FROM landlords WHERE name = 'Nhà trọ Bấm Hai Lần'`); n != 1 {
		t.Errorf("%d landlords, want 1", n)
	}
}

// AC-14, SPEC-01 §4: a number that exists, the Admin's included, creates nothing.
func TestCreateExistingPhone(t *testing.T) {
	s, a, ab := solo(t, opts{})
	l := s.env.NewLandlord(t)
	for _, phone := range []string{"+84 " + l.Phone[1:], a.Phone} {
		wantStatus(t, ab.createLandlord("Nhà trọ Trùng Số", phone, a.Password), http.StatusUnprocessableEntity)
	}
	if n := countRows(t, s.env, `SELECT count(*) FROM landlords WHERE name = 'Nhà trọ Trùng Số'`); n != 0 {
		t.Errorf("%d duplicate landlords, want 0", n)
	}
}

// AC-14, AC-15: one confirmation covers one action on one landlord; the next one needs the password again.
func TestEachActionNeedsItsOwnPassword(t *testing.T) {
	s, a, ab := solo(t, opts{})
	l1, l2 := s.env.NewLandlord(t), s.env.NewLandlord(t)
	wantStatus(t, ab.createLandlord("Nhà trọ Một", testdb.Phone(), a.Password), http.StatusOK)
	wantStatus(t, ab.createLandlord("Nhà trọ Hai", testdb.Phone(), ""), http.StatusUnauthorized)
	wantStatus(t, ab.confirm(l1.ID, "disable", a.Password), http.StatusOK)
	wantStatus(t, ab.confirm(l1.ID, "enable", ""), http.StatusUnauthorized)
	if !disabled(t, s.env, l1.UserID) {
		t.Error("re-enabled without the password")
	}
	before := account(t, s.env, l2.UserID)
	wantStatus(t, ab.confirm(l2.ID, "reset-password", ""), http.StatusUnauthorized)
	if account(t, s.env, l2.UserID) != before {
		t.Error("another landlord changed without the password")
	}
	if n := countRows(t, s.env, `SELECT count(*) FROM landlords WHERE name = 'Nhà trọ Hai'`); n != 0 {
		t.Error("created a second landlord without the password")
	}
}

// AC-15: reset ends her sessions, the old password fails, the new one works, and disabled status stays as it was.
func TestAdminResetKeepsStatus(t *testing.T) {
	s, a, ab := solo(t, opts{})
	l, lb := signedIn(t, s)
	pw := newPassword(t, ab.confirm(l.ID, "reset-password", a.Password))
	wantRedirect(t, lb.get("/"), "/login")
	wantStatus(t, s.browser(t).login(l.Phone, l.Password), http.StatusUnauthorized)
	wantRedirect(t, s.browser(t).login(l.Phone, pw), "/")

	d := s.env.NewLandlord(t)
	wantStatus(t, ab.confirm(d.ID, "disable", a.Password), http.StatusOK)
	pw = newPassword(t, ab.confirm(d.ID, "reset-password", a.Password))
	if !disabled(t, s.env, d.UserID) {
		t.Error("a reset re-enabled a disabled landlord")
	}
	wantStatus(t, s.browser(t).login(d.Phone, pw), http.StatusUnauthorized)
}

// AC-15: disable ends her sessions at once and she can't sign in.
func TestDisableEndsSessions(t *testing.T) {
	s, a, ab := solo(t, opts{})
	l, lb := signedIn(t, s)
	r := ab.confirm(l.ID, "disable", a.Password)
	wantStatus(t, r, http.StatusOK)
	if hasNewPassword(r) {
		t.Error("disable shows a password")
	}
	wantRedirect(t, lb.get("/"), "/login")
	wantStatus(t, s.browser(t).login(l.Phone, l.Password), http.StatusUnauthorized)
}

// raceServer starts a solo server whose next landlord sign-in runs during, between its password check and its session,
// whatever during does.
func raceServer(t *testing.T) (s *server, a testdb.Admin, ab *browser, arm func(during func())) {
	t.Helper()
	var armed atomic.Pointer[func()]
	s, a, ab = solo(t, opts{hook: func() {
		if f := armed.Swap(nil); f != nil {
			(*f)()
		}
	}})
	return s, a, ab, func(during func()) { armed.Store(&during) }
}

// AC-15: a sign-in racing a disable (forced order) leaves no session.
func TestDisableRacesSignIn(t *testing.T) {
	s, a, ab, arm := raceServer(t)
	l := s.env.NewLandlord(t)
	ran := false
	arm(func() { ran = true; wantStatus(t, ab.confirm(l.ID, "disable", a.Password), http.StatusOK) })
	wantStatus(t, s.browser(t).login(l.Phone, l.Password), http.StatusUnauthorized)
	if !ran {
		t.Fatal("the disable did not run between the password check and the session")
	}
	if n := countRows(t, s.env, `SELECT count(*) FROM sessions WHERE user_id = $1`, l.UserID); n != 0 {
		t.Errorf("%d sessions survive the disable, want 0", n)
	}
}

// AC-15, FR-4: a sign-in that started before a disable stays without a session even if the account is re-enabled before it ends.
func TestSignInStartedBeforeDisableThenEnable(t *testing.T) {
	s, a, ab, arm := raceServer(t)
	l := s.env.NewLandlord(t)
	arm(func() {
		wantStatus(t, ab.confirm(l.ID, "disable", a.Password), http.StatusOK)
		wantStatus(t, ab.confirm(l.ID, "enable", a.Password), http.StatusOK)
	})
	wantStatus(t, s.browser(t).login(l.Phone, l.Password), http.StatusUnauthorized)
	if n := countRows(t, s.env, `SELECT count(*) FROM sessions WHERE user_id = $1`, l.UserID); n != 0 {
		t.Errorf("%d sessions, want 0", n)
	}
	wantRedirect(t, s.browser(t).login(l.Phone, l.Password), "/")
}

// AC-15: re-enabling lets her sign in again but never brings back the old cookie.
func TestEnableDoesNotRestoreOldCookie(t *testing.T) {
	s, a, ab := solo(t, opts{})
	l, lb := signedIn(t, s)
	old := lb.session()
	wantStatus(t, ab.confirm(l.ID, "disable", a.Password), http.StatusOK)
	wantStatus(t, ab.confirm(l.ID, "enable", a.Password), http.StatusOK)
	wantRedirect(t, s.withCookie(t, old).get("/"), "/login")
	wantRedirect(t, s.browser(t).login(l.Phone, l.Password), "/")
}

// AC-15: a wrong Admin password leaves the account and its sessions as they were.
func TestWrongPasswordChangesNothing(t *testing.T) {
	s, a, ab := solo(t, opts{})
	l, _ := signedIn(t, s)
	d := s.env.NewLandlord(t)
	wantStatus(t, ab.confirm(d.ID, "disable", a.Password), http.StatusOK)
	for _, c := range []struct {
		l      testdb.Landlord
		action string
	}{{l, "reset-password"}, {l, "disable"}, {d, "enable"}} {
		before := account(t, s.env, c.l.UserID)
		r := ab.confirm(c.l.ID, c.action, a.Password+"x")
		wantStatus(t, r, http.StatusUnauthorized)
		if hasNewPassword(r) || account(t, s.env, c.l.UserID) != before {
			t.Errorf("%s with a wrong password changed the account or showed a password", c.action)
		}
	}
}

// AC-15, FR-10: no route can target the Admin user.
func TestNoRouteTargetsAdmin(t *testing.T) {
	s, a, ab := solo(t, opts{})
	l := s.env.NewLandlord(t)
	rid := ab.requestID("/admin/landlords/" + l.ID + "/reset-password")
	before := account(t, s.env, a.UserID)
	for _, action := range []string{"reset-password", "disable", "enable"} {
		path := "/admin/landlords/" + a.UserID + "/" + action
		wantStatus(t, ab.get(path), http.StatusNotFound)
		wantStatus(t, ab.post(path, url.Values{"admin_password": {a.Password}, "request_id": {rid}}), http.StatusNotFound)
	}
	if account(t, s.env, a.UserID) != before {
		t.Error("an Admin route changed the Admin's account")
	}
}

// AC-15, SPEC-01 §3 Routes: an action that doesn't fit the status, or an unknown id, gets 404 on GET and POST and changes
// nothing. A used request_id gets 409 before the status is checked (SPEC-01 §3 Routes; the full order is TestRepeatPrecedence).
func TestInvalidTransitionGives404(t *testing.T) {
	s, a, ab := solo(t, opts{})
	l := s.env.NewLandlord(t)
	fresh := func() string { return ab.requestID("/admin/landlords/" + l.ID + "/reset-password") }
	post := func(id, action, rid string) resp {
		return ab.post("/admin/landlords/"+id+"/"+action, url.Values{"admin_password": {a.Password}, "request_id": {rid}})
	}
	before := account(t, s.env, l.UserID)
	wantStatus(t, ab.get("/admin/landlords/"+l.ID+"/enable"), http.StatusNotFound)
	wantStatus(t, post(l.ID, "enable", fresh()), http.StatusNotFound)
	if account(t, s.env, l.UserID) != before {
		t.Error("enabling an enabled landlord changed the account")
	}
	rid := ab.requestID("/admin/landlords/" + l.ID + "/disable")
	wantStatus(t, post(l.ID, "disable", rid), http.StatusOK)
	wantStatus(t, post(l.ID, "disable", rid), http.StatusConflict)
	wantStatus(t, ab.get("/admin/landlords/"+l.ID+"/disable"), http.StatusNotFound)
	before = account(t, s.env, l.UserID)
	wantStatus(t, post(l.ID, "disable", fresh()), http.StatusNotFound)
	if account(t, s.env, l.UserID) != before {
		t.Error("disabling a disabled landlord changed the account")
	}
	unknown := "00000000-0000-7000-8000-00000000abcd"
	wantStatus(t, ab.get("/admin/landlords/"+unknown+"/disable"), http.StatusNotFound)
	wantStatus(t, post(unknown, "disable", fresh()), http.StatusNotFound)
}

// AC-16, SPEC-01 §4: a confirmation page left open past 30 idle minutes, then submitted with the right password, goes to
// /login, changes nothing and leaves a refusal.
func TestExpiredConfirmationChangesNothing(t *testing.T) {
	s, a, ab := solo(t, opts{})
	l := s.env.NewLandlord(t)
	path := "/admin/landlords/" + l.ID + "/reset-password"
	rid := ab.requestID(path)
	before := account(t, s.env, l.UserID)
	ab.idle(30 * time.Minute)
	wantRedirect(t, ab.post(path, url.Values{"admin_password": {a.Password}, "request_id": {rid}}), "/login")
	if account(t, s.env, l.UserID) != before {
		t.Error("an expired confirmation changed the account")
	}
	got := audits(t, s.env, `target_landlord_id = $1 AND channel = 'web'`, l.ID) // NewLandlord left a cli entry
	if len(got) != 1 || got[0].Outcome != "refused" || got[0].Action != "reset_password" {
		t.Errorf("audit entries %+v, want one refused reset_password", got)
	}
}
