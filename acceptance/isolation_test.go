package acceptance

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/cleonvoid/rent-rooms-management/internal/db"
	"github.com/cleonvoid/rent-rooms-management/internal/testdb"
)

// loginTables are the named exceptions to forced RLS (docs/database.md §1, SPEC-01 §3).
var loginTables = []string{"users", "memberships", "sessions", "login_attempts", "login_waits", "admin_sessions", "account_audit"}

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
	// SPEC-03 AC-6 and SPEC-04 AC-13: the same for every settings and contract table, with rows of a real landlord present.
	l := env.NewLandlord(t)
	if err := db.InTx(t.Context(), env.App, l.ID, l.UserID, func(tx pgx.Tx) error {
		_, err := tx.Exec(t.Context(), `
			WITH b AS (INSERT INTO buildings (landlord_id, name) VALUES ($1, 'Nhà Ẩn') RETURNING id),
			     r AS (INSERT INTO rooms (landlord_id, building_id, name) SELECT $1, id, 'P1' FROM b RETURNING id, building_id),
			     s AS (INSERT INTO rental_setup (landlord_id, first_period, deposit_mode) VALUES ($1, '2027-01-01', 'app')),
			     t AS (INSERT INTO tenants (landlord_id, full_name) VALUES ($1, 'Người Ẩn')),
			     c AS (INSERT INTO contracts (landlord_id, building_id, room_id, start_date, existing, request_id)
			           SELECT $1, building_id, id, '2027-02-01', false, gen_random_uuid() FROM r RETURNING id, room_id),
			     m AS (INSERT INTO meters (landlord_id, building_id, room_id, kind) SELECT $1, building_id, id, 'electricity' FROM r RETURNING id)
			INSERT INTO readings (landlord_id, room_id, contract_id, meter_id, type, period, value, version, edit_id, read_on)
			SELECT $1, c.room_id, c.id, m.id, 'monthly', '2027-02-01', 1300, 1, gen_random_uuid(), '2027-03-03' FROM c, m`, l.ID)
		if err != nil {
			return err
		}
		// SPEC-06 AC-19: a real row in each of the ten bills tables.
		_, err = tx.Exec(t.Context(), `
			WITH c AS (SELECT id, building_id FROM contracts LIMIT 1),
			     rd AS (SELECT id FROM readings LIMIT 1),
			     i AS (INSERT INTO evn_invoices (landlord_id, building_id, period, kwh, amount) SELECT $1, building_id, '2027-02-01', 10, 100 FROM c RETURNING id),
			     b AS (INSERT INTO bills (landlord_id, contract_id, period, type, total, snapshot, issued_by, request_id)
			           SELECT $1, id, '2027-02-01', 'monthly', 0, '{}', $2, gen_random_uuid() FROM c RETURNING id, contract_id),
			     bl AS (INSERT INTO bill_lines (landlord_id, bill_id, position, code, quantity, unit_price, before_vat, vat_bp, amount)
			           SELECT $1, id, 1, 'rent', '0', 0, 0, 0, 0 FROM b),
			     br AS (INSERT INTO bill_readings (landlord_id, bill_id, contract_id, reading_id, role) SELECT $1, b.id, b.contract_id, rd.id, 'new' FROM b, rd),
			     a AS (INSERT INTO adjustments (landlord_id, contract_id, bill_id, amount, reason, request_id, adjusted_by)
			           SELECT $1, contract_id, id, 1, 'other_fee', gen_random_uuid(), $2 FROM b),
			     o AS (INSERT INTO rent_overrides (landlord_id, contract_id, period, amount, reason) SELECT $1, id, '2027-03-01', 1, 'other' FROM c),
			     k AS (INSERT INTO room_check_acks (landlord_id, contract_id, period, flat_amount, comparison_amount, acked_by) SELECT $1, id, '2027-03-01', 2, 1, $2 FROM c),
			     v AS (INSERT INTO invoice_reviews (landlord_id, invoice_id, invoice_version, basis, reviewed_by) SELECT $1, id, 1, 'other_checked', $2 FROM i RETURNING id),
			     vi AS (INSERT INTO invoice_review_items (landlord_id, review_id, contract_id, amount, covered) SELECT $1, v.id, c.id, 0, false FROM v, c)
			INSERT INTO reconciliation_dates (landlord_id, contract_id, period, agreed_on, entered_by) SELECT $1, id, '2027-02-01', '2027-03-03', $2 FROM c`, l.ID, l.UserID)
		if err != nil {
			return err
		}
		// SPEC-07 AC-19: a real row in payments.
		_, err = tx.Exec(t.Context(), `INSERT INTO payments (landlord_id, contract_id, amount, method, received_on, request_id, recorded_by)
			SELECT $1, id, 1000, 'cash', '2027-03-03', gen_random_uuid(), $2 FROM contracts LIMIT 1`, l.ID, l.UserID)
		if err != nil {
			return err
		}
		// SPEC-09 AC-13: a real row in bill_links.
		_, err = tx.Exec(t.Context(), `INSERT INTO bill_links (landlord_id, bill_id, token, request_id)
			SELECT $1, id, left(replace(gen_random_uuid()::text || gen_random_uuid()::text, '-', ''), 43), gen_random_uuid() FROM bills LIMIT 1`, l.ID)
		if err != nil {
			return err
		}
		// SPEC-10 AC-13: a real row in move_outs, after the February bill.
		_, err = tx.Exec(t.Context(), `WITH m AS (INSERT INTO move_outs (landlord_id, contract_id, moved_out_on, request_id, recorded_by)
			SELECT $1, id, '2027-03-01', gen_random_uuid(), $2 FROM contracts LIMIT 1 RETURNING contract_id)
			UPDATE contracts SET moved_out_on = '2027-03-01' FROM m WHERE id = m.contract_id`, l.ID, l.UserID)
		return err
	}); err != nil {
		t.Fatalf("blocked setup: %v", err)
	}
	for _, table := range []string{"buildings", "rooms", "fees", "charge_rules", "activity_log", "rental_setup", "tenants",
		"contracts", "paper_settlements", "contract_rents", "contract_vehicles", "contract_occupants", "contract_evn_facts",
		"meters", "readings", "deposit_entries", "evn_invoices", "bills", "bill_lines", "bill_readings", "adjustments", "rent_overrides",
		"room_check_acks", "invoice_reviews", "invoice_review_items", "reconciliation_dates", "payments", "bill_links", "move_outs"} {
		if err := env.App.QueryRow(t.Context(), `SELECT count(*) FROM `+table).Scan(&n); err != nil || n != 0 {
			t.Errorf("app role without a landlord sees %d rows of %s (err %v), want 0", n, table, err)
		}
	}
	if _, err := env.App.Exec(t.Context(), `INSERT INTO buildings (landlord_id, name) VALUES ($1, 'Nhà Lạ')`, l.ID); err == nil {
		t.Error("app role without a landlord inserted a building")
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
		"activity_log INSERT,SELECT",
		"adjustments INSERT,SELECT",
		"admin_sessions DELETE,INSERT,SELECT",
		"banks SELECT",
		"bill_lines INSERT,SELECT",
		"bill_links INSERT,SELECT",
		"bill_readings INSERT,SELECT",
		"bills INSERT,SELECT",
		"buildings DELETE,INSERT,SELECT",
		"charge_rules DELETE,INSERT,SELECT",
		"contract_evn_facts DELETE,INSERT,SELECT",
		"contract_occupants DELETE,INSERT,SELECT",
		"contract_rents DELETE,INSERT,SELECT",
		"contract_vehicles DELETE,INSERT,SELECT",
		"contracts DELETE,INSERT,SELECT",
		"deposit_entries INSERT,SELECT",
		"evn_invoices INSERT,SELECT",
		"fees DELETE,INSERT,SELECT",
		"invoice_review_items INSERT,SELECT",
		"invoice_reviews INSERT,SELECT",
		"landlords SELECT",
		"login_attempts DELETE,INSERT,SELECT",
		"login_waits DELETE,INSERT,SELECT,UPDATE",
		"memberships SELECT",
		"meters INSERT,SELECT",
		"move_outs INSERT,SELECT",
		"paper_settlements INSERT,SELECT",
		"payments INSERT,SELECT",
		"readings INSERT,SELECT",
		"reconciliation_dates INSERT,SELECT",
		"rent_overrides DELETE,INSERT,SELECT",
		"rental_setup INSERT,SELECT",
		"room_check_acks INSERT,SELECT",
		"rooms DELETE,INSERT,SELECT",
		"sessions DELETE,INSERT,SELECT",
		"tariff_tiers SELECT",
		"tariffs SELECT",
		"tenants DELETE,INSERT,SELECT",
		"users SELECT",
		"vat_rates SELECT",
	}
	if !slices.Equal(got, want) {
		t.Errorf("app table grants:\n got %q\nwant %q", got, want)
	}
	// Column UPDATE grants on every table. A table-wide grant (login_waits) shows up as one row per column.
	rows, _ = env.Owner.Query(t.Context(), `
		SELECT table_name || '.' || column_name FROM information_schema.column_privileges
		WHERE grantee = 'app' AND table_schema = 'public' AND privilege_type = 'UPDATE'
		EXCEPT SELECT 'login_waits.' || column_name FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = 'login_waits' ORDER BY 1`)
	got, err = pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	want = []string{"admin_sessions.last_seen_at", "bill_links.revoked_at", "bills.void_reason", "bills.voided_at", "bills.voided_by",
		"buildings.address", "buildings.bank_account", "buildings.bank_code", "buildings.bank_holder", "buildings.name", "charge_rules.valid_to",
		"contract_evn_facts.valid_to", "contract_occupants.valid_to", "contract_rents.valid_to", "contract_vehicles.valid_to",
		"contracts.cancel_reason", "contracts.cancelled_at", "contracts.moved_out_on", "contracts.opening_confirmed",
		"evn_invoices.amount", "evn_invoices.kwh", "evn_invoices.version",
		"readings.accepted_usage", "readings.edit_id", "readings.new_start", "readings.old_final", "readings.read_on",
		"readings.value", "readings.version",
		"rental_setup.deposit_mode", "rental_setup.first_period",
		"rooms.archived_at", "rooms.list_rent", "rooms.name", "rooms.under_repair",
		"tenants.full_name", "tenants.id_number", "tenants.phone", "users.language"}
	if !slices.Equal(got, want) {
		t.Errorf("app column UPDATE grants (besides login_waits): got %q, want %q", got, want)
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

// AC-18, DEC-9: the no-login accounts role has exactly its SPEC-01 §3 grants, its one landlords policy is TO accounts only,
// and owner doesn't pick that policy up through its membership (INHERIT FALSE).
func TestAccountsRoleGrants(t *testing.T) {
	env := testdb.Open(t)
	var login, bypass, super bool
	if err := env.Owner.QueryRow(t.Context(), `SELECT rolcanlogin, rolbypassrls, rolsuper FROM pg_roles WHERE rolname = 'accounts'`).Scan(&login, &bypass, &super); err != nil {
		t.Fatalf("role accounts: %v", err)
	}
	if login || bypass || super {
		t.Errorf("accounts: login %v, bypassrls %v, superuser %v; want all false", login, bypass, super)
	}
	var inherit, set bool
	if err := env.Super.QueryRow(t.Context(), `SELECT inherit_option, set_option FROM pg_auth_members
		WHERE roleid = 'accounts'::regrole AND member = 'owner'::regrole`).Scan(&inherit, &set); err != nil || inherit || !set {
		t.Errorf("accounts granted to owner: inherit %v, set %v, err %v; want false, true", inherit, set, err)
	}
	rows, _ := env.Owner.Query(t.Context(), `
		SELECT table_name || ' ' || string_agg(privilege_type, ',' ORDER BY privilege_type)
		FROM information_schema.table_privileges WHERE grantee = 'accounts' AND table_schema = 'public'
		GROUP BY table_name ORDER BY table_name`)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"account_audit INSERT",
		"admin_sessions DELETE,SELECT",
		"landlords INSERT,SELECT",
		"login_waits DELETE",
		"memberships INSERT,SELECT",
		"sessions DELETE,SELECT",
		"users INSERT,SELECT",
	}
	if !slices.Equal(got, want) {
		t.Errorf("accounts table grants:\n got %q\nwant %q", got, want)
	}
	rows, _ = env.Owner.Query(t.Context(), `
		SELECT privilege_type || ' ' || table_name || '.' || column_name FROM information_schema.column_privileges
		WHERE grantee = 'accounts' AND table_schema = 'public'
		  AND (privilege_type = 'UPDATE' OR (privilege_type = 'SELECT' AND table_name = 'login_waits')) ORDER BY 1`)
	got, err = pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	want = []string{"SELECT login_waits.phone_key", "UPDATE admin_sessions.last_seen_at", "UPDATE users.auth_epoch",
		"UPDATE users.disabled_at", "UPDATE users.password_hash"}
	if !slices.Equal(got, want) {
		t.Errorf("accounts column grants:\n got %q\nwant %q", got, want)
	}
	var policies int
	if err := env.Owner.QueryRow(t.Context(), `SELECT count(*) FROM pg_policies
		WHERE tablename = 'landlords' AND roles = '{accounts}'`).Scan(&policies); err != nil || policies != 1 {
		t.Errorf("landlords policies TO accounts: %d (err %v), want 1", policies, err)
	}
	// A landlord exists, so "sees 0" means the policy didn't apply, not that the table was empty.
	var id string
	if err := env.Super.QueryRow(t.Context(), `INSERT INTO landlords (name) VALUES ('Nhà trọ Chính Sách') RETURNING id::text`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { // t.Context() is already cancelled when cleanups run
		if _, err := env.Super.Exec(context.Background(), `DELETE FROM landlords WHERE id = $1`, id); err != nil {
			t.Errorf("remove the test landlord: %v", err)
		}
	})
	var seen int
	if err := env.Owner.QueryRow(t.Context(), `SELECT count(*) FROM landlords WHERE id = $1`, id).Scan(&seen); err != nil || seen != 0 {
		t.Errorf("owner with no landlord set sees the landlord (%d rows, err %v), want 0", seen, err)
	}
	tx, err := env.Super.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context())
	if _, err := tx.Exec(t.Context(), `SET LOCAL ROLE accounts`); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(t.Context(), `SELECT count(*) FROM landlords WHERE id = $1`, id).Scan(&seen); err != nil || seen != 1 {
		t.Errorf("accounts sees %d rows of the landlord (err %v), want 1", seen, err)
	}
}

// recorder catches the helper's reports, so the self-test can see it fail.
type recorder struct {
	testing.TB
	failed bool
}

func (r *recorder) Errorf(string, ...any) { r.failed = true }
func (r *recorder) Helper()               {}

// AC-6, FR-6: AssertOtherLandlord404 passes when B's row is hidden and fails when it leaks or changes. Row 1 has no route
// with a landlord id, so it is proven on two test-only routes; row 2 uses it on real ones.
func TestOtherLandlordHelper(t *testing.T) {
	data := "B's row"
	mux := http.NewServeMux()
	mux.HandleFunc("/hide/{id}", func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	mux.HandleFunc("/leak/{id}", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(data)) })
	mux.HandleFunc("/change/{id}", func(w http.ResponseWriter, r *http.Request) { data = "changed"; http.NotFound(w, r) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	snapshot := func() string { return data }
	for path, wantFail := range map[string]bool{"/hide/b": false, "/leak/b": true, "/change/b": true} {
		req, _ := http.NewRequestWithContext(t.Context(), "GET", srv.URL+path, nil)
		r := &recorder{TB: t}
		testdb.AssertOtherLandlord404(r, srv.Client(), req, snapshot)
		if r.failed != wantFail {
			t.Errorf("%s: helper failed = %v, want %v", path, r.failed, wantFail)
		}
	}
}
