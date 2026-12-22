package acceptance

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/cleonvoid/rent-rooms-management/internal/db"
	"github.com/cleonvoid/rent-rooms-management/internal/testdb"
)

// loginTables are the named exceptions to forced RLS (docs/database.md §1, SPEC-01 §3).
var loginTables = []string{"users", "memberships", "sessions", "login_attempts", "login_waits"}

// AC-6
func TestHomeShowsOnlyOwnLandlord(t *testing.T) {
	s := newServer(t, opts{})
	a, ba := signedIn(t, s)
	b := s.env.NewLandlord(t)
	r := ba.get("/")
	wantStatus(t, r, http.StatusOK)
	if !strings.Contains(r.body, a.Name) || strings.Contains(r.body, b.Name) {
		t.Errorf("A's Home: shows A = %v, shows B = %v; want true, false", strings.Contains(r.body, a.Name), strings.Contains(r.body, b.Name))
	}
}

// AC-6
func TestNoContextNoRows(t *testing.T) {
	env := testdb.Open(t)
	var n int
	err := env.App.QueryRow(t.Context(), `SELECT count(*) FROM landlords`).Scan(&n)
	if err != nil {
		t.Fatalf("app role reads landlords: %v", err)
	}
	if n != 0 {
		t.Errorf("app role without a landlord sees %d landlords, want 0", n)
	}
}

func landlordNames(t *testing.T, pool *pgxpool.Pool, id string) []string {
	t.Helper()
	var names []string
	err := db.InLandlordTx(t.Context(), pool, id, func(tx pgx.Tx) error {
		rows, _ := tx.Query(t.Context(), `SELECT name FROM landlords`)
		var err error
		names, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	if err != nil {
		t.Fatalf("InLandlordTx: %v", err)
	}
	return names
}

// AC-6: the landlord setting never survives its transaction on a reused connection.
func TestPooledConnectionAfterCommitAndRollback(t *testing.T) {
	env := testdb.Open(t)
	a, b := env.NewLandlord(t), env.NewLandlord(t)
	cfg, err := pgxpool.ParseConfig(env.AppURL)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 1 // every step below reuses the same connection
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	if got := landlordNames(t, pool, a.ID); !slices.Equal(got, []string{a.Name}) {
		t.Errorf("A sees %v, want only A", got)
	}
	boom := errors.New("boom")
	if err := db.InLandlordTx(t.Context(), pool, a.ID, func(pgx.Tx) error { return boom }); !errors.Is(err, boom) {
		t.Errorf("rolled-back transaction returned %v, want boom", err)
	}
	var n int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM landlords`).Scan(&n); err != nil || n != 0 {
		t.Errorf("after commit and rollback, no landlord set: %d rows, err %v; want 0", n, err)
	}
	if got := landlordNames(t, pool, b.ID); !slices.Equal(got, []string{b.Name}) {
		t.Errorf("B on the reused connection sees %v, want only B", got)
	}
}

// AC-6
func TestEveryLandlordTableHasForcedPolicy(t *testing.T) {
	env := testdb.Open(t)
	rows, err := env.Owner.Query(t.Context(), `
		SELECT c.relname, c.relrowsecurity, c.relforcerowsecurity, (SELECT count(*) FROM pg_policy p WHERE p.polrelid = c.oid)
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'public' AND c.relkind = 'r'
		  AND (c.relname = 'landlords' OR EXISTS (
		       SELECT FROM pg_attribute a WHERE a.attrelid = c.oid AND a.attname = 'landlord_id' AND NOT a.attisdropped))`)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for rows.Next() {
		var name string
		var enabled, forced bool
		var policies int
		if err := rows.Scan(&name, &enabled, &forced, &policies); err != nil {
			t.Fatal(err)
		}
		found = found || name == "landlords"
		if slices.Contains(loginTables, name) {
			continue
		}
		if !enabled || !forced || policies == 0 {
			t.Errorf("%s: RLS enabled %v, forced %v, %d policies; want true, true, at least 1", name, enabled, forced, policies)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Error("table landlords does not exist")
	}
}

// AC-6: the app role has exactly the grants of SPEC-01 §3.
func TestLoginTableGrants(t *testing.T) {
	env := testdb.Open(t)
	var bypass, super bool
	if err := env.Owner.QueryRow(t.Context(), `SELECT rolbypassrls, rolsuper FROM pg_roles WHERE rolname = 'app'`).Scan(&bypass, &super); err != nil {
		t.Fatal(err)
	}
	if bypass || super {
		t.Errorf("app role: bypassrls %v, superuser %v; want false, false", bypass, super)
	}
	rows, _ := env.Owner.Query(t.Context(), `
		SELECT table_name || ' ' || string_agg(privilege_type, ',' ORDER BY privilege_type)
		FROM information_schema.table_privileges WHERE grantee = 'app' AND table_schema = 'public'
		GROUP BY table_name ORDER BY table_name`)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"landlords SELECT",
		"login_attempts DELETE,INSERT,SELECT",
		"login_waits DELETE,INSERT,SELECT,UPDATE",
		"memberships SELECT",
		"sessions DELETE,INSERT,SELECT",
		"users SELECT",
	}
	if !slices.Equal(got, want) {
		t.Errorf("app table grants:\n got %q\nwant %q", got, want)
	}
	rows, _ = env.Owner.Query(t.Context(), `
		SELECT table_name || '.' || column_name FROM information_schema.column_privileges
		WHERE grantee = 'app' AND table_schema = 'public' AND table_name = 'users' AND privilege_type = 'UPDATE' ORDER BY 1`)
	got, err = pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	want = []string{"users.language"}
	if !slices.Equal(got, want) {
		t.Errorf("app UPDATE grants on users: got %q, want %q", got, want)
	}
	var owned int
	if err := env.Owner.QueryRow(t.Context(), `SELECT count(*) FROM pg_tables WHERE tableowner = 'app'`).Scan(&owned); err != nil || owned != 0 {
		t.Errorf("app owns %d tables (err %v), want 0", owned, err)
	}
}

// AC-6: the database, not only the code, stops a user changing another user's row.
func TestCannotChangeOtherUsersLanguage(t *testing.T) {
	env := testdb.Open(t)
	a, b := env.NewLandlord(t), env.NewLandlord(t)
	tx, err := env.App.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context())
	if _, err := tx.Exec(t.Context(), `SELECT set_config('app.user_id', $1, true)`, a.UserID); err != nil {
		t.Fatal(err)
	}
	other, err := tx.Exec(t.Context(), `UPDATE users SET language = 'en' WHERE id = $1`, b.UserID)
	if err != nil {
		t.Fatal(err)
	}
	own, err := tx.Exec(t.Context(), `UPDATE users SET language = 'en' WHERE id = $1`, a.UserID)
	if err != nil {
		t.Fatal(err)
	}
	if other.RowsAffected() != 0 || own.RowsAffected() != 1 {
		t.Errorf("as A: changed %d of B's rows and %d of A's; want 0 and 1", other.RowsAffected(), own.RowsAffected())
	}
}

// AC-6
func TestSignOutLeavesOtherSessions(t *testing.T) {
	s := newServer(t, opts{})
	_, ba := signedIn(t, s)
	b, bb := signedIn(t, s)
	wantRedirect(t, ba.post("/logout", nil), "/login")
	r := bb.get("/")
	wantStatus(t, r, http.StatusOK)
	if !strings.Contains(r.body, b.Name) {
		t.Error("B's Home lost B after A signed out")
	}
}

// AC-6
func TestPublicRoutesShowNoLandlordData(t *testing.T) {
	s := newServer(t, opts{})
	a, _ := signedIn(t, s)
	b, _ := signedIn(t, s)
	anon := s.browser(t)
	for _, path := range []string{"/login", "/static/app.css"} {
		r := anon.get(path)
		wantStatus(t, r, http.StatusOK)
		for _, l := range []testdb.Landlord{a, b} {
			if strings.Contains(r.body, l.Name) || strings.Contains(r.body, l.Phone) {
				t.Errorf("%s shows a landlord's data", path)
			}
		}
	}
	wantRedirect(t, anon.get("/"), "/login")
}
