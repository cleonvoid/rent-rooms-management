package acceptance

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/cleonvoid/rent-rooms-management/internal/admin"
	"github.com/cleonvoid/rent-rooms-management/internal/testdb"
)

// failAudit makes the next 'ok' audit entry for key (a request_id or a target landlord id) fail, for this test only
// (PLAN-01 §4): it drops a leftover trigger of the same name first, and its own trigger when the test ends.
func failAudit(t *testing.T, env *testdb.Env, key string) {
	t.Helper()
	name := pgx.Identifier{"test_fail_audit_" + strings.ReplaceAll(key, "-", "")}.Sanitize()
	stmts := []string{
		`CREATE OR REPLACE FUNCTION test_fail_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
			IF NEW.outcome = 'ok' AND (NEW.request_id::text = TG_ARGV[0] OR NEW.target_landlord_id::text = TG_ARGV[0]) THEN
				RAISE EXCEPTION 'test: the audit write fails';
			END IF;
			RETURN NEW; END $$`,
		`DROP TRIGGER IF EXISTS ` + name + ` ON account_audit`,
		`CREATE TRIGGER ` + name + ` BEFORE INSERT ON account_audit FOR EACH ROW EXECUTE FUNCTION test_fail_audit('` + key + `')`,
	}
	for _, q := range stmts {
		if _, err := env.Super.Exec(t.Context(), q); err != nil {
			t.Fatalf("blocked: %v", err)
		}
	}
	t.Cleanup(func() { // t.Context() is already cancelled when cleanups run
		if _, err := env.Super.Exec(context.Background(), `DROP TRIGGER IF EXISTS `+name+` ON account_audit`); err != nil {
			t.Errorf("drop %s: %v", name, err)
		}
	})
}

// tour runs every Admin action once on a new landlord, plus one wrong password, and returns what was made.
func tour(t *testing.T, s *server, a testdb.Admin, ab *browser) (l testdb.Landlord, passwords []string) {
	t.Helper()
	wantStatus(t, ab.get("/admin"), http.StatusOK)
	l.Name, l.Phone = "Nhà trọ Đi Một Vòng", testdb.Phone()
	r := ab.createLandlord(l.Name, l.Phone, a.Password)
	wantStatus(t, r, http.StatusOK)
	passwords = append(passwords, newPassword(t, r))
	if err := s.env.Super.QueryRow(t.Context(), `SELECT u.id::text, m.landlord_id::text FROM users u JOIN memberships m
		ON m.user_id = u.id WHERE u.phone = $1`, l.Phone).Scan(&l.UserID, &l.ID); err != nil {
		t.Fatal(err)
	}
	passwords = append(passwords, newPassword(t, ab.confirm(l.ID, "reset-password", a.Password)))
	wantStatus(t, ab.confirm(l.ID, "disable", a.Password), http.StatusOK)
	wantStatus(t, ab.confirm(l.ID, "enable", a.Password), http.StatusOK)
	wantStatus(t, ab.confirm(l.ID, "reset-password", a.Password+"x"), http.StatusUnauthorized)
	return l, passwords
}

// AC-18: each list view, success and failure leaves one entry with the FR-12 fields; a repeated submission one success.
func TestEveryActionAuditedOnce(t *testing.T) {
	s, a, ab := solo(t, opts{})
	l, _ := tour(t, s, a, ab)
	rid := ab.requestID("/admin/landlords/" + l.ID + "/disable")
	form := url.Values{"admin_password": {a.Password}, "request_id": {rid}}
	wantStatus(t, ab.post("/admin/landlords/"+l.ID+"/disable", form), http.StatusOK)
	wantStatus(t, ab.post("/admin/landlords/"+l.ID+"/disable", form), http.StatusConflict)

	got := audits(t, s.env, `target_landlord_id = $1`, l.ID)
	var steps []string
	for _, e := range got {
		if e.Actor != a.UserID || e.Channel != "web" || e.Reason == "" {
			t.Errorf("entry %+v: want actor %s, channel web and a reason code", e, a.UserID)
		}
		steps = append(steps, e.Action+" "+e.Outcome)
	}
	want := []string{"create_landlord ok", "reset_password ok", "disable ok", "enable ok", "reset_password failed", "disable ok", "disable refused"}
	if !slices.Equal(steps, want) {
		t.Errorf("entries for the landlord:\n got %q\nwant %q", steps, want)
	}
	if n := len(audits(t, s.env, `request_id = $1 AND outcome = 'ok'`, rid)); n != 1 {
		t.Errorf("%d success entries for one request_id, want 1", n)
	}
	if n := len(audits(t, s.env, `action = 'list' AND actor_user_id = $1`, a.UserID)); n != 1 {
		t.Errorf("%d list-view entries, want 1", n)
	}
}

// AC-18: with the audit write failing, the change rolls back, no password is shown, the old password and session still
// work, and refusals written before it remain.
func TestAuditFailureRollsBack(t *testing.T) {
	s, a, ab := solo(t, opts{})
	l, lb := signedIn(t, s)
	wantStatus(t, ab.confirm(l.ID, "reset-password", a.Password+"x"), http.StatusUnauthorized)
	path := "/admin/landlords/" + l.ID + "/reset-password"
	rid := ab.requestID(path)
	failAudit(t, s.env, rid)
	r := ab.post(path, url.Values{"admin_password": {a.Password}, "request_id": {rid}})
	if r.StatusCode == http.StatusOK || hasNewPassword(r) {
		t.Errorf("status %d, password shown %v; want a failure and no password", r.StatusCode, hasNewPassword(r))
	}
	wantStatus(t, lb.get("/"), http.StatusOK)
	wantRedirect(t, s.browser(t).login(l.Phone, l.Password), "/")
	if n := len(audits(t, s.env, `target_landlord_id = $1 AND outcome <> 'ok'`, l.ID)); n < 1 {
		t.Error("the refusal written before the failure is gone")
	}
}

// AC-18, FR-12: the command's changes are audited with channel cli and no actor; its refusals too.
func TestCommandActionsAudited(t *testing.T) {
	env := testdb.Open(t)
	var start time.Time
	env.Super.QueryRow(t.Context(), `SELECT now()`).Scan(&start)
	l := env.NewLandlord(t)
	if _, err := admin.ResetPassword(t.Context(), env.Owner, testdb.LoginKey, l.Phone); err != nil {
		t.Fatal(err)
	}
	var steps []string
	for _, e := range audits(t, env, `target_landlord_id = $1`, l.ID) {
		if e.Actor != "" || e.Channel != "cli" {
			t.Errorf("entry %+v: want no actor and channel cli", e)
		}
		steps = append(steps, e.Action+" "+e.Outcome)
	}
	if want := []string{"create_landlord ok", "reset_password ok"}; !slices.Equal(steps, want) {
		t.Errorf("command entries %q, want %q", steps, want)
	}
	if _, err := admin.CreateLandlord(t.Context(), env.Owner, "Nhà trọ Trùng Số Lệnh", l.Phone); err == nil {
		t.Fatal("created a landlord with an existing number")
	}
	cliRefusals := audits(t, env, `channel = 'cli' AND action = 'create_landlord' AND outcome <> 'ok' AND at >= $1`, start)
	if len(cliRefusals) == 0 {
		t.Error("the command's refused create left no entry")
	}
}

// AC-18, FR-4: when the command's audit entry can't be written, the reset rolls back: hash and sessions stay, no password.
func TestCommandAuditFailureRollsBack(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	if _, err := env.Super.Exec(t.Context(), `INSERT INTO sessions (token_hash, user_id, landlord_id, created_at, expires_at)
		VALUES (sha256(gen_random_uuid()::text::bytea), $1, $2, now(), now() + interval '30 days')`, l.UserID, l.ID); err != nil {
		t.Fatal(err)
	}
	before := account(t, env, l.UserID)
	failAudit(t, env, l.ID) // the command makes its own request_id, so the trigger matches the target
	pw, err := admin.ResetPassword(t.Context(), env.Owner, testdb.LoginKey, l.Phone)
	if err == nil || pw != "" {
		t.Errorf("reset with a failing audit: password %q, err %v; want no password and an error", pw, err)
	}
	if account(t, env, l.UserID) != before {
		t.Error("the reset changed the account although its audit entry failed")
	}
}

// AC-18, DEC-13: two confirmations with one request_id at once make one change and one success entry.
func TestConcurrentResetsChangeOnce(t *testing.T) {
	s, a, ab := solo(t, opts{})
	l := s.env.NewLandlord(t)
	path := "/admin/landlords/" + l.ID + "/reset-password"
	rid := ab.requestID(path)
	var epoch0, epoch1 int
	s.env.Super.QueryRow(t.Context(), `SELECT auth_epoch FROM users WHERE id = $1`, l.UserID).Scan(&epoch0)
	var wg sync.WaitGroup
	statuses := make([]int, 2)
	for i := range 2 {
		wg.Go(func() {
			statuses[i] = ab.post(path, url.Values{"admin_password": {a.Password}, "request_id": {rid}}).StatusCode
		})
	}
	wg.Wait()
	slices.Sort(statuses)
	if !slices.Equal(statuses, []int{http.StatusOK, http.StatusConflict}) {
		t.Errorf("statuses %v, want [200 409]", statuses)
	}
	s.env.Super.QueryRow(t.Context(), `SELECT auth_epoch FROM users WHERE id = $1`, l.UserID).Scan(&epoch1)
	if epoch1 != epoch0+1 {
		t.Errorf("auth_epoch went from %d to %d, want one change", epoch0, epoch1)
	}
	if n := len(audits(t, s.env, `request_id = $1 AND outcome = 'ok'`, rid)); n != 1 {
		t.Errorf("%d success entries, want 1", n)
	}
}

// AC-18, FR-12: a landlord's or a signed-out request to /admin leaves a refusal with no actor.
func TestAnonymousAdminRequestAudited(t *testing.T) {
	s := newServer(t, opts{})
	l, lb := signedIn(t, s)
	path := "/admin/landlords/" + l.ID + "/disable"
	wantStatus(t, lb.post(path, url.Values{"admin_password": {l.Password}}), http.StatusNotFound)
	wantRedirect(t, s.browser(t).post(path, url.Values{"admin_password": {"x"}}), "/login")
	got := audits(t, s.env, `target_landlord_id = $1`, l.ID)
	refusals := 0
	for _, e := range got {
		if e.Outcome == "refused" && e.Actor == "" && e.Channel == "web" {
			refusals++
		}
	}
	if refusals != 2 {
		t.Errorf("entries %+v: want 2 web refusals with no actor", got)
	}
}

// AC-18: no audit entry holds a name, phone, address, password, hash or token.
func TestAuditHoldsNoPersonalData(t *testing.T) {
	s, a, ab := solo(t, opts{})
	l, passwords := tour(t, s, a, ab)
	secrets := append([]string{l.Name, l.Phone, l.Phone[1:], a.Phone, a.Password, ab.addr, ab.session().Value}, passwords...)
	var hash string
	s.env.Super.QueryRow(t.Context(), `SELECT password_hash FROM users WHERE id = $1`, l.UserID).Scan(&hash)
	secrets = append(secrets, hash)
	for _, v := range secrets {
		if n := countRows(t, s.env, `SELECT count(*) FROM account_audit a WHERE strpos(a::text, $1) > 0`, v); n > 0 {
			t.Errorf("%d audit entries hold a secret (%.4s…)", n, v)
		}
	}
}
