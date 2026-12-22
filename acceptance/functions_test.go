package acceptance

// The account functions of C-01-010, called directly. Fixtures are made with SQL as owner and the inner functions, so these
// tests run before the owner command (C-01-004) exists. Function names and results: docs/plan/cards/C-01-010.md.

import (
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	mrand "math/rand/v2"
	"slices"
	"strings"
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/cleonvoid/rent-rooms-management/internal/testdb"
)

// dummyHash is a well-formed Argon2id PHC string no password matches; function tests never sign in.
const dummyHash = "$argon2id$v=19$m=19456,t=2,p=1$c2FsdHNhbHRzYWx0c2FsdA$aGFzaGhhc2hoYXNoaGFzaGhhc2hoYXNoaGFzaGhhc2g"

type fnLandlord struct{ ID, UserID, Name, Phone string }

// innerLandlord creates a landlord with the command's inner function, as owner.
func innerLandlord(t *testing.T, env *testdb.Env) fnLandlord {
	t.Helper()
	l := fnLandlord{Name: fmt.Sprintf("Nhà trọ Hàm %06d", mrand.IntN(1_000_000)), Phone: testdb.Phone()}
	if _, err := env.Owner.Exec(t.Context(), `SELECT account_create_landlord($1, $2, $3, $4)`,
		uuid.New().String(), l.Name, l.Phone, dummyHash); err != nil {
		t.Fatalf("blocked: account_create_landlord: %v", err)
	}
	err := env.Super.QueryRow(t.Context(), `SELECT u.id::text, m.landlord_id::text FROM users u JOIN memberships m
		ON m.user_id = u.id WHERE u.phone = $1`, l.Phone).Scan(&l.UserID, &l.ID)
	if err != nil {
		t.Fatalf("find landlord: %v", err)
	}
	return l
}

func randomToken(t *testing.T) []byte {
	t.Helper()
	raw := make([]byte, 32)
	rand.Read(raw)
	h := sha256.Sum256(raw)
	return h[:]
}

// adminToken returns the hash of a fresh session for the database's Admin, created with the inner function if there is none.
// idle and age move the session back, as in browser.idle.
func adminToken(t *testing.T, env *testdb.Env, idle, age string) []byte {
	t.Helper()
	var id string
	err := env.Super.QueryRow(t.Context(), `SELECT id::text FROM users WHERE is_admin`).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		if _, err := env.Owner.Exec(t.Context(), `SELECT account_create_admin($1, $2, $3)`, uuid.New().String(), testdb.Phone(), dummyHash); err != nil {
			t.Fatalf("blocked: account_create_admin: %v", err)
		}
		err = env.Super.QueryRow(t.Context(), `SELECT id::text FROM users WHERE is_admin`).Scan(&id)
	}
	if err != nil {
		t.Fatalf("find Admin: %v", err)
	}
	tok := randomToken(t)
	_, err = env.Super.Exec(t.Context(), `INSERT INTO admin_sessions (token_hash, user_id, created_at, last_seen_at, expires_at)
		VALUES ($1, $2, now() - $4::interval, now() - $3::interval, now() - $4::interval + interval '12 hours')`, tok, id, idle, age)
	if err != nil {
		t.Fatalf("blocked: insert Admin session: %v", err)
	}
	return tok
}

// landlordToken returns the hash of a fresh session for a landlord's user.
func landlordToken(t *testing.T, env *testdb.Env, l fnLandlord) []byte {
	t.Helper()
	tok := randomToken(t)
	_, err := env.Super.Exec(t.Context(), `INSERT INTO sessions (token_hash, user_id, landlord_id, created_at, expires_at)
		VALUES ($1, $2, $3, now(), now() + interval '30 days')`, tok, l.UserID, l.ID)
	if err != nil {
		t.Fatalf("blocked: insert landlord session: %v", err)
	}
	return tok
}

// call runs a function as app and returns every result row as text; a change function returns one row:
// 'ok', 'already_done' or a refusal reason (C-01-010).
func call(t *testing.T, env *testdb.Env, sql string, args ...any) ([]string, error) {
	t.Helper()
	rows, _ := env.App.Query(t.Context(), `SELECT r::text FROM `+sql+` AS r`, args...)
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// refused reports whether a change function refused properly: no SQL error, one row, a reason other than ok or already_done.
// An error is not a refusal: a missing function or broken SQL must fail the test (C-01-010: refusals never raise).
func refused(t *testing.T, what string, got []string, err error) {
	t.Helper()
	if err != nil || len(got) != 1 || got[0] == "ok" || got[0] == "already_done" || got[0] == "" {
		t.Errorf("%s: result %q, err %v; want one refusal reason and no error", what, got, err)
	}
}

// noRows reports whether a read refused properly: no SQL error and no rows.
func noRows(t *testing.T, what string, got []string, err error) {
	t.Helper()
	if err != nil || len(got) != 0 {
		t.Errorf("%s: %d rows, err %v; want no rows and no error", what, len(got), err)
	}
}

// AC-13: no token, a landlord's token, an expired and an idle-expired Admin token: every web function refuses and changes
// no account data or sessions.
func TestWebFunctionsRefuseBadTokens(t *testing.T) {
	env := testdb.Open(t)
	l := innerLandlord(t, env)
	tokens := map[string][]byte{
		"no token":           nil,
		"unknown token":      randomToken(t),
		"landlord token":     landlordToken(t, env, l),
		"expired Admin":      adminToken(t, env, "1 minute", "12 hours"),
		"idle-expired Admin": adminToken(t, env, "30 minutes", "1 hour"),
	}
	key := randomToken(t)
	for what, tok := range tokens {
		before := account(t, env, l.UserID)
		newName := "Nhà trọ Không Được Tạo " + uuid.New().String()[:8]
		checks := []struct {
			name, sql string
			args      []any
		}{
			{"list", `admin_list_landlords($1)`, []any{tok}},
			{"get", `admin_get_landlord($1, $2)`, []any{tok, l.ID}},
			{"create", `admin_create_landlord($1, $2, $3, $4, $5)`, []any{tok, uuid.New().String(), newName, testdb.Phone(), dummyHash}},
			{"reset", `admin_reset_password($1, $2, $3, $4, $5)`, []any{tok, uuid.New().String(), l.ID, dummyHash, key}},
			{"disable", `admin_disable($1, $2, $3)`, []any{tok, uuid.New().String(), l.ID}},
			{"enable", `admin_enable($1, $2, $3)`, []any{tok, uuid.New().String(), l.ID}},
		}
		for _, c := range checks {
			got, err := call(t, env, c.sql, c.args...)
			if c.name == "list" || c.name == "get" {
				noRows(t, c.name+" with "+what, got, err)
				continue
			}
			refused(t, c.name+" with "+what, got, err)
		}
		if after := account(t, env, l.UserID); after != before {
			t.Errorf("%s changed the landlord's account or sessions", what)
		}
		var created int
		env.Super.QueryRow(t.Context(), `SELECT count(*) FROM landlords WHERE name = $1`, newName).Scan(&created)
		if created != 0 {
			t.Errorf("create with %s made a landlord", what)
		}
	}
}

// AC-13, FR-10: web functions can't target the Admin: not by a create with its number, not by its id in place of a landlord's.
func TestWebFunctionsCannotTargetAdmin(t *testing.T) {
	env := testdb.Open(t)
	tok := adminToken(t, env, "0", "0")
	var adminID, adminPhone string
	if err := env.Super.QueryRow(t.Context(), `SELECT id::text, phone FROM users WHERE is_admin`).Scan(&adminID, &adminPhone); err != nil {
		t.Fatal(err)
	}
	before := account(t, env, adminID)
	got, err := call(t, env, `admin_create_landlord($1, $2, $3, $4, $5)`, tok, uuid.New().String(), "Nhà trọ Số Admin", adminPhone, dummyHash)
	refused(t, "create with the Admin's number", got, err)
	for _, fn := range []string{"admin_disable", "admin_enable"} {
		got, err := call(t, env, fn+`($1, $2, $3)`, tok, uuid.New().String(), adminID)
		refused(t, fn+" with the Admin's id", got, err)
	}
	got, err = call(t, env, `admin_reset_password($1, $2, $3, $4, $5)`, tok, uuid.New().String(), adminID, dummyHash, randomToken(t))
	refused(t, "reset with the Admin's id", got, err)
	got, err = call(t, env, `admin_get_landlord($1, $2)`, tok, adminID)
	noRows(t, "admin_get_landlord with the Admin's id", got, err)
	if after := account(t, env, adminID); after != before {
		t.Error("a web function changed the Admin's account")
	}
}

// AC-13, AC-15: the confirmation page's read returns one landlord with only the masked phone and the code, and no audit entry.
func TestGetLandlordShowsOneMaskedRow(t *testing.T) {
	env := testdb.Open(t)
	tok := adminToken(t, env, "0", "0")
	l := innerLandlord(t, env)
	before := len(audits(t, env, `target_landlord_id = $1`, l.ID))
	rows, _ := env.App.Query(t.Context(), `SELECT * FROM admin_get_landlord($1, $2)`, tok, l.ID)
	got, err := pgx.CollectRows(rows, pgx.RowToMap)
	if err != nil || len(got) != 1 {
		t.Fatalf("admin_get_landlord: %d rows, %v; want 1", len(got), err)
	}
	row := fmt.Sprint(got[0])
	if fmt.Sprint(got[0]["name"]) != l.Name || !strings.Contains(fmt.Sprint(got[0]["masked_phone"]), l.Phone[7:]) {
		t.Errorf("row %s: want name %q and the last 3 digits %s", row, l.Name, l.Phone[7:])
	}
	if strings.Contains(row, l.Phone) || strings.Contains(row, l.Phone[1:]) {
		t.Errorf("row holds the full phone number: %s", row)
	}
	if !strings.EqualFold(fmt.Sprint(got[0]["code"]), l.ID[len(l.ID)-6:]) {
		t.Errorf("code %v, want the last 6 characters of %s", got[0]["code"], l.ID)
	}
	if after := len(audits(t, env, `target_landlord_id = $1`, l.ID)); after != before {
		t.Errorf("a successful read added %d audit entries, want 0", after-before)
	}
}

// AC-13, AC-18: app can't touch account_audit or call the command's inner functions.
func TestAppCannotReachAuditOrInnerFunctions(t *testing.T) {
	env := testdb.Open(t)
	denied := func(what, sql string, args ...any) {
		t.Helper()
		_, err := env.App.Exec(t.Context(), sql, args...)
		pgErr, ok := errors.AsType[*pgconn.PgError](err)
		if !ok || pgErr.Code != "42501" {
			t.Errorf("app %s: %v, want permission denied (42501)", what, err)
		}
	}
	denied("reads account_audit", `SELECT count(*) FROM account_audit`)
	denied("inserts into account_audit", `INSERT INTO account_audit (channel, action, outcome, reason) VALUES ('web', 'list', 'ok', 'ok')`)
	denied("updates account_audit", `UPDATE account_audit SET reason = 'x'`)
	denied("deletes from account_audit", `DELETE FROM account_audit`)
	denied("calls account_create_admin", `SELECT account_create_admin($1, $2, $3)`, uuid.New().String(), testdb.Phone(), dummyHash)
	denied("calls account_create_landlord", `SELECT account_create_landlord($1, $2, $3, $4)`, uuid.New().String(), "x", testdb.Phone(), dummyHash)
	denied("calls account_reset_password", `SELECT account_reset_password($1, $2, $3, $4)`, uuid.New().String(), testdb.Phone(), dummyHash, randomToken(t))
	denied("calls account_record_cli_refusal", `SELECT account_record_cli_refusal($1, $2, $3, $4)`, "create_landlord", nil, "refused", "phone_exists")
}

// AC-18, FR-12: the refusal writer adds only refused or failed web entries, naming the Admin only for a live Admin session, and
// commits on its own: a change rolled back after it leaves the refusal in place.
func TestRefusalsSurviveRollback(t *testing.T) {
	env := testdb.Open(t)
	l := innerLandlord(t, env)
	tok := adminToken(t, env, "0", "0")
	if _, err := env.App.Exec(t.Context(), `SELECT admin_record_refusal($1, $2, $3, $4, $5)`, nil, "disable", l.ID, "refused", "no_session"); err != nil {
		t.Fatalf("anonymous refusal: %v", err)
	}
	if _, err := env.App.Exec(t.Context(), `SELECT admin_record_refusal($1, $2, $3, $4, $5)`, tok, "disable", l.ID, "failed", "bad_password"); err != nil {
		t.Fatalf("Admin refusal: %v", err)
	}
	if _, err := env.App.Exec(t.Context(), `SELECT admin_record_refusal($1, $2, $3, $4, $5)`, tok, "disable", l.ID, "ok", "ok"); err == nil {
		t.Error("the refusal writer accepted an 'ok' entry")
	}
	tx, err := env.App.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(t.Context(), `SELECT admin_disable($1, $2, $3)`, tok, uuid.New().String(), l.ID); err != nil {
		t.Fatalf("admin_disable: %v", err)
	}
	tx.Rollback(t.Context())

	var adminID string
	env.Super.QueryRow(t.Context(), `SELECT id::text FROM users WHERE is_admin`).Scan(&adminID)
	got := audits(t, env, `target_landlord_id = $1 AND channel = 'web'`, l.ID) // innerLandlord left a cli entry
	want := []audit{
		{Actor: "", Channel: "web", Action: "disable", Target: l.ID, Outcome: "refused", Reason: "no_session"},
		{Actor: adminID, Channel: "web", Action: "disable", Target: l.ID, Outcome: "failed", Reason: "bad_password"},
	}
	for i := range got {
		got[i].RequestID = ""
	}
	if !slices.Equal(got, want) {
		t.Errorf("audit entries:\n got %+v\nwant %+v", got, want)
	}
}
