package acceptance

// SPEC-04 database and Go tests: AC-1 (lock), AC-3, AC-4, AC-5, AC-6, AC-7, AC-8, AC-9, AC-10, AC-12 (tables). Each runs as app
// with a landlord set, in a transaction that is rolled back, except the races and the cascade probe, which commit on a fresh
// landlord (PLAN-04 §1). Invented people and numbers only.

import (
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/cleonvoid/rent-rooms-management/internal/billing"
	"github.com/cleonvoid/rent-rooms-management/internal/db"
	"github.com/cleonvoid/rent-rooms-management/internal/rental"
	"github.com/cleonvoid/rent-rooms-management/internal/testdb"
)

func day(y int, m time.Month, d int) time.Time { return billing.Date(y, m, d) }

func i64(v int64) *int64 { return &v }

// testKey is the ID key the Go tests seal with.
func testKey(t *testing.T) rental.Key {
	t.Helper()
	k, err := rental.ParseKey(testdb.IDKey)
	if err != nil {
		t.Fatalf("ID key: %v", err)
	}
	return k
}

func wantRental(t *testing.T, what string, err error, reason rental.Reason) {
	t.Helper()
	var re *rental.Error
	if !errors.As(err, &re) || re.Reason != reason {
		t.Errorf("%s: got %v, want %s", what, err, reason)
	}
}

func must[T any](t *testing.T, what string) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		return v
	}
}

func ok(t *testing.T, what string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
}

// setupRow inserts the landlord's setup directly.
func setupRow(t *testing.T, tx pgx.Tx, l testdb.Landlord, first, mode string) {
	t.Helper()
	fixture(t, tx, `INSERT INTO rental_setup (landlord_id, first_period, deposit_mode) VALUES ($1, $2::date, $3)`, l.ID, first, mode)
}

// contractRow inserts a bare contract; out "" is open.
func contractRow(t *testing.T, tx pgx.Tx, l testdb.Landlord, b, r, start, out string, existing bool) string {
	t.Helper()
	return insertID(t, tx, `INSERT INTO contracts (landlord_id, building_id, room_id, start_date, moved_out_on, existing, request_id)
		VALUES ($1, $2, $3, $4::date, nullif($5, '')::date, $6, gen_random_uuid()) RETURNING id`, l.ID, b, r, start, out, existing)
}

// entryRow inserts a deposit entry directly; reverses "" is none.
func entryRow(t *testing.T, tx pgx.Tx, l testdb.Landlord, c, typ string, amount int64, reverses string) string {
	t.Helper()
	return insertID(t, tx, `INSERT INTO deposit_entries (landlord_id, contract_id, type, amount, entry_date, reverses_id, request_id)
		VALUES ($1, $2, $3, $4, '2027-01-01', nullif($5, '')::uuid, gen_random_uuid()) RETURNING id`, l.ID, c, typ, amount, reverses)
}

func tenantRow(t *testing.T, tx pgx.Tx, l testdb.Landlord, name string) string {
	t.Helper()
	return insertID(t, tx, `INSERT INTO tenants (landlord_id, full_name) VALUES ($1, $2) RETURNING id`, l.ID, name)
}

// committed runs fn as app for l in its own committed transaction.
func committed(t *testing.T, env *testdb.Env, l testdb.Landlord, fn func(tx pgx.Tx)) {
	t.Helper()
	if err := db.InTx(t.Context(), env.App, l.ID, l.UserID, func(tx pgx.Tx) error { fn(tx); return nil }); err != nil {
		t.Fatalf("blocked setup: %v", err)
	}
}

// race runs each fn in its own transaction as app for l; all are open before any starts its work (PLAN-04 §1).
func race(t *testing.T, env *testdb.Env, l testdb.Landlord, fns ...func(tx pgx.Tx) error) []error {
	t.Helper()
	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make([]error, len(fns))
	var ready sync.WaitGroup // every transaction is open before any runs fn
	ready.Add(len(fns))
	for i, fn := range fns {
		wg.Go(func() {
			signalled := false
			errs[i] = db.InTx(t.Context(), env.App, l.ID, l.UserID, func(tx pgx.Tx) error {
				_, err := tx.Exec(t.Context(), `SELECT 1`)
				signalled = true
				ready.Done()
				if err != nil {
					return err
				}
				<-start
				return fn(tx)
			})
			if !signalled {
				ready.Done() // the transaction never opened
			}
		})
	}
	ready.Wait()
	close(start)
	wg.Wait()
	return errs
}

func wins(errs []error) int {
	n := 0
	for _, err := range errs {
		if err == nil {
			n++
		}
	}
	return n
}

// readOne reads one value as app for l in a fresh transaction.
func readOne[T any](t *testing.T, env *testdb.Env, l testdb.Landlord, sql string, args ...any) T {
	t.Helper()
	var v T
	if err := db.InTx(t.Context(), env.App, l.ID, l.UserID, func(tx pgx.Tx) error {
		return tx.QueryRow(t.Context(), sql, args...).Scan(&v)
	}); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return v
}

// lettable makes a building with electricity metered_flat and water per_person from 2027-01 and returns it and two rooms.
func lettable(t *testing.T, tx pgx.Tx, l testdb.Landlord) (b, r1, r2, water string) {
	t.Helper()
	b = building(t, tx, l, "Nhà Thuê")
	r1, r2 = room(t, tx, l, b, "P1"), room(t, tx, l, b, "P2")
	rule(t, tx, l, b, fee(t, tx, l, b, "Điện", "electricity"), "", "metered_flat", vnd(3500), "2027-01-01", "")
	water = fee(t, tx, l, b, "Nước", "water")
	rule(t, tx, l, b, water, "", "per_person", vnd(60000), "2027-01-01", "")
	return b, r1, r2, water
}

func oneTenant(name string) []rental.Occupant {
	return []rental.Occupant{{New: rental.NewTenant{FullName: name}, Representative: true}}
}

// newContract creates a contract through rental.CreateContract with an electricity reading.
func newContract(t *testing.T, tx pgx.Tx, roomID string, moveIn time.Time, opening *int64) string {
	t.Helper()
	return must[string](t, "create contract")(rental.CreateContract(t.Context(), tx, testKey(t), rental.NewContract{
		RequestID: newUUID(t, tx), RoomID: roomID, MoveIn: moveIn, Rent: 3_000_000, Tenants: oneTenant("Người Thử"),
		Readings: map[string]int64{"electricity": 1000}, Opening: opening,
	}))
}

// newUUID makes a request_id in Go, so race goroutines never call t.Fatal; tx is unused and kept for call-site symmetry.
func newUUID(_ *testing.T, _ pgx.Tx) string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func rows(t *testing.T, tx pgx.Tx, sql string, args ...any) []string {
	t.Helper()
	r, _ := tx.Query(t.Context(), sql, args...)
	got, err := pgx.CollectRows(r, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return got
}

// ---- C-04-003: the database alone ----

// AC-1: setup is one row per landlord, on a day 1, and locks for good once any contract exists, cancelled ones included.
func TestSetupLock(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	tx := settingsTx(t, env, l)
	sqlRefused(t, tx, "23514", `INSERT INTO rental_setup (landlord_id, first_period, deposit_mode) VALUES ($1, '2027-01-15', 'app')`, l.ID)
	sqlRefused(t, tx, "23514", `INSERT INTO rental_setup (landlord_id, first_period, deposit_mode) VALUES ($1, '2027-01-01', 'paper')`, l.ID)
	setupRow(t, tx, l, "2027-01-01", "app")
	sqlRefused(t, tx, "23505", `INSERT INTO rental_setup (landlord_id, first_period, deposit_mode) VALUES ($1, '2027-02-01', 'app')`, l.ID)
	fixture(t, tx, `UPDATE rental_setup SET first_period = '2027-02-01', deposit_mode = 'notebook'`)

	b, r1, _, _ := lettable(t, tx, l)
	c := contractRow(t, tx, l, b, r1, "2027-03-01", "", false)
	sqlRefused(t, tx, "P0001", `UPDATE rental_setup SET first_period = '2027-04-01'`)
	sqlRefused(t, tx, "P0001", `UPDATE rental_setup SET deposit_mode = 'app'`)
	fixture(t, tx, `UPDATE contracts SET cancelled_at = now(), cancel_reason = 'entered_by_mistake' WHERE id = $1`, c)
	sqlRefused(t, tx, "P0001", `UPDATE rental_setup SET first_period = '2027-04-01'`) // still fixed after a cancel
	fixture(t, tx, `DELETE FROM contracts WHERE id = $1`, c)
	fixture(t, tx, `UPDATE rental_setup SET first_period = '2027-04-01'`) // nothing depends on it any more
}

// AC-7, FR-7, FR-10: no two live contracts in a room on a day; the move-out day is free; a cancelled contract doesn't block;
// a room with a live or coming contract can't be archived.
func TestContractOverlap(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	tx := settingsTx(t, env, l)
	setupRow(t, tx, l, "2027-01-01", "app")
	b, r1, r2, _ := lettable(t, tx, l)
	ins := `INSERT INTO contracts (landlord_id, building_id, room_id, start_date, moved_out_on, existing, request_id)
		VALUES ($1, $2, $3, $4::date, $5::date, false, gen_random_uuid())`
	contractRow(t, tx, l, b, r1, "2027-01-01", "2027-03-10", false)
	sqlRefused(t, tx, "23P01", ins, l.ID, b, r1, "2027-03-09", nil)          // one day of overlap
	sqlRefused(t, tx, "23P01", ins, l.ID, b, r1, "2026-12-01", "2027-01-02") // ends inside
	contractRow(t, tx, l, b, r1, "2027-03-10", "", false)                    // starts on the move-out day
	sqlRefused(t, tx, "23514", ins, l.ID, b, r2, "2027-05-01", "2027-05-01") // move-out not after move-in
	sqlRefused(t, tx, "23514", `INSERT INTO contracts (landlord_id, building_id, room_id, start_date, existing, cancelled_at, request_id)
		VALUES ($1, $2, $3, '2027-01-01', false, now(), gen_random_uuid())`, l.ID, b, r2) // cancelled without a reason
	sqlRefused(t, tx, "23514", `INSERT INTO contracts (landlord_id, building_id, room_id, start_date, existing, cancelled_at, cancel_reason, request_id)
		VALUES ($1, $2, $3, '2027-01-01', false, now(), 'because', gen_random_uuid())`, l.ID, b, r2) // not a fixed reason
	fixture(t, tx, `INSERT INTO contracts (landlord_id, building_id, room_id, start_date, existing, cancelled_at, cancel_reason, request_id)
		VALUES ($1, $2, $3, '2027-01-01', false, now(), 'duplicate', gen_random_uuid())`, l.ID, b, r2)
	contractRow(t, tx, l, b, r2, "2027-01-01", "", false) // the cancelled one doesn't block

	// Archive eligibility (FR-7): live → refused; coming → refused; ended in the past → allowed.
	sqlRefused(t, tx, "P0001", `UPDATE rooms SET archived_at = now() WHERE id = $1`, r2)
	r3, r4 := room(t, tx, l, b, "P3"), room(t, tx, l, b, "P4")
	contractRow(t, tx, l, b, r3, "2099-01-01", "", false)
	sqlRefused(t, tx, "P0001", `UPDATE rooms SET archived_at = now() WHERE id = $1`, r3)
	contractRow(t, tx, l, b, r4, "2025-01-01", "2025-06-01", true)
	fixture(t, tx, `UPDATE rooms SET archived_at = now() WHERE id = $1`, r4)
}

// AC-10, risk 1: a contract delete as app cascades its start readings, terms and occupants under RLS; a direct reading delete
// is refused; a deposit entry blocks the delete. Commits on a fresh landlord, and stays as a regression test.
func TestContractCascadeProbe(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	var c, c2 string
	committed(t, env, l, func(tx pgx.Tx) {
		setupRow(t, tx, l, "2027-01-01", "app")
		b, r1, r2, _ := lettable(t, tx, l)
		m := insertID(t, tx, `INSERT INTO meters (landlord_id, building_id, room_id, kind) VALUES ($1, $2, $3, 'electricity') RETURNING id`, l.ID, b, r1)
		c = contractRow(t, tx, l, b, r1, "2027-02-01", "", false)
		fixture(t, tx, `INSERT INTO contract_rents (landlord_id, contract_id, rent, valid_from) VALUES ($1, $2, 3000000, '2027-02-01')`, l.ID, c)
		fixture(t, tx, `INSERT INTO contract_vehicles (landlord_id, contract_id, count, valid_from) VALUES ($1, $2, 1, '2027-02-01')`, l.ID, c)
		fixture(t, tx, `INSERT INTO contract_evn_facts (landlord_id, contract_id, valid_from) VALUES ($1, $2, '2027-02-01')`, l.ID, c)
		fixture(t, tx, `INSERT INTO contract_occupants (landlord_id, contract_id, tenant_id, valid_from, representative)
			VALUES ($1, $2, $3, '2027-02-01', true)`, l.ID, c, tenantRow(t, tx, l, "Người Thử Xóa"))
		fixture(t, tx, `INSERT INTO readings (landlord_id, room_id, contract_id, meter_id, type, value, read_on, period)
			VALUES ($1, $2, $3, $4, 'start', 1250, '2027-02-01', '2027-02-01')`, l.ID, r1, c, m)
		c2 = contractRow(t, tx, l, b, r2, "2027-02-01", "", false)
		entryRow(t, tx, l, c2, "received", 1_000_000, "")
	})
	committed(t, env, l, func(tx pgx.Tx) {
		fixture(t, tx, `DELETE FROM contracts WHERE id = $1`, c)
		for _, table := range []string{"contract_rents", "contract_vehicles", "contract_evn_facts", "contract_occupants", "readings"} {
			if n := count(t, tx, `SELECT count(*) FROM `+table+` WHERE contract_id = $1`, c); n != 0 {
				t.Errorf("%s: %d rows left after the contract delete", table, n)
			}
		}
	})
	committed(t, env, l, func(tx pgx.Tx) {
		sqlRefused(t, tx, "42501", `DELETE FROM readings`)
		sqlRefused(t, tx, "23503", `DELETE FROM contracts WHERE id = $1`, c2)
	})
}

// AC-12: one log entry per change with the user, none on a refusal; tenants has no log trigger; Solo still truncates.
func TestContractTablesLogged(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	tx := settingsTx(t, env, l)
	setupRow(t, tx, l, "2027-01-01", "app")
	b, r1, _, _ := lettable(t, tx, l)
	tn := tenantRow(t, tx, l, "Người Thử Nhật Ký")
	fixture(t, tx, `UPDATE tenants SET phone = '0900000001' WHERE id = $1`, tn)
	m := insertID(t, tx, `INSERT INTO meters (landlord_id, building_id, room_id, kind) VALUES ($1, $2, $3, 'electricity') RETURNING id`, l.ID, b, r1)
	c := contractRow(t, tx, l, b, r1, "2025-06-10", "", true)
	fixture(t, tx, `INSERT INTO contract_rents (landlord_id, contract_id, rent, valid_from) VALUES ($1, $2, 3000000, '2025-06-10')`, l.ID, c)
	fixture(t, tx, `INSERT INTO contract_vehicles (landlord_id, contract_id, count, valid_from) VALUES ($1, $2, 1, '2025-06-10')`, l.ID, c)
	fixture(t, tx, `INSERT INTO contract_evn_facts (landlord_id, contract_id, valid_from, category) VALUES ($1, $2, '2025-06-10', 'worker')`, l.ID, c)
	fixture(t, tx, `INSERT INTO contract_occupants (landlord_id, contract_id, tenant_id, valid_from, representative)
		VALUES ($1, $2, $3, '2025-06-10', true)`, l.ID, c, tn)
	fixture(t, tx, `INSERT INTO readings (landlord_id, room_id, contract_id, meter_id, type, value, read_on, period)
		VALUES ($1, $2, $3, $4, 'start', 1250, '2027-01-01', '2027-01-01')`, l.ID, r1, c, m)
	entryRow(t, tx, l, c, "opening", 2_000_000, "")
	fixture(t, tx, `UPDATE contracts SET moved_out_on = '2027-02-01' WHERE id = $1`, c)
	fixture(t, tx, `INSERT INTO paper_settlements (landlord_id, contract_id, moved_out_on, request_id)
		VALUES ($1, $2, '2027-02-01', gen_random_uuid())`, l.ID, c)
	sqlRefused(t, tx, "23P01", `INSERT INTO contracts (landlord_id, building_id, room_id, start_date, existing, request_id)
		VALUES ($1, $2, $3, '2027-01-15', false, gen_random_uuid())`, l.ID, b, r1) // refused: no entry

	want := map[string]int{"rental_setup": 1, "contracts": 2, "contract_rents": 1, "contract_vehicles": 1, "contract_evn_facts": 1,
		"contract_occupants": 1, "meters": 1, "readings": 1, "deposit_entries": 1, "paper_settlements": 1, "tenants": 0}
	for entity, n := range want {
		if got := count(t, tx, `SELECT count(*) FROM activity_log WHERE landlord_id = $1 AND entity = $2 AND user_id = $3`, l.ID, entity, l.UserID); got != n {
			t.Errorf("%s: %d log entries with the user, want %d", entity, got, n)
		}
	}
	if n := count(t, tx, `SELECT count(*) FROM pg_trigger WHERE tgrelid = 'tenants'::regclass AND NOT tgisinternal
		AND tgfoid = 'log_change'::regproc`); n != 0 {
		t.Errorf("tenants has %d log triggers, want none", n)
	}
	if n := count(t, tx, `SELECT count(*) FROM activity_log WHERE landlord_id = $1 AND (before::text LIKE '%Nhật Ký%'
		OR after::text LIKE '%Nhật Ký%' OR after::text LIKE '%0900000001%')`, l.ID); n != 0 {
		t.Errorf("activity_log holds the tenant's name or phone in %d entries", n)
	}

	// testdb.Solo truncates landlords … CASCADE: insert-only deposit and settlement rows must not stop it.
	var soloLandlord string
	t.Run("rows", func(t *testing.T) {
		env := testdb.Solo(t)
		l := env.NewLandlord(t)
		soloLandlord = l.ID
		committed(t, env, l, func(tx pgx.Tx) {
			setupRow(t, tx, l, "2027-01-01", "app")
			b, r1, _, _ := lettable(t, tx, l)
			c := contractRow(t, tx, l, b, r1, "2025-06-10", "2027-02-01", true)
			entryRow(t, tx, l, c, "opening", 1_000_000, "")
			fixture(t, tx, `INSERT INTO paper_settlements (landlord_id, contract_id, moved_out_on, request_id)
				VALUES ($1, $2, '2027-02-01', gen_random_uuid())`, l.ID, c)
		})
	})
	t.Run("solo again", func(t *testing.T) {
		env := testdb.Solo(t) // fails the test if the truncate is refused
		if n := countRows(t, env, `SELECT count(*) FROM deposit_entries WHERE landlord_id = $1`, soloLandlord); n != 0 {
			t.Errorf("deposit entries left after Solo: %d", n)
		}
	})
}

// ---- C-04-005: deposits, settlements, cancel and delete ----

// AC-4: the opening deposit by mode, confirm-0 and its correction, refusals on the wrong contract.
// AC-5, AC-12, FR-4, FR-11: database rules the code relies on, reached by direct inserts as app (review of C-04-003).
// PROOF-04 review (withdraw): a dated row clears its end only while that end is ahead and nothing follows it; nothing else
// about it ever changes.
func TestWithdrawEndRule(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	tx := settingsTx(t, env, l)
	setupRow(t, tx, l, "2027-01-01", "app")
	b, r1, _, _ := lettable(t, tx, l)
	c := contractRow(t, tx, l, b, r1, "2025-06-10", "", true)
	rent := func(from, to string) string {
		return insertID(t, tx, `INSERT INTO contract_rents (landlord_id, contract_id, rent, valid_from, valid_to)
			VALUES ($1, $2, 3000000, $3::date, nullif($4, '')::date) RETURNING id`, l.ID, c, from, to)
	}
	past, mid, future := rent("2025-06-10", "2026-01-01"), rent("2026-01-01", "2044-01-01"), rent("2044-01-01", "")
	clear := `UPDATE contract_rents SET valid_to = NULL WHERE id = $1`
	sqlRefused(t, tx, "P0001", clear, mid) // a later row follows
	fixture(t, tx, `DELETE FROM contract_rents WHERE id = $1`, future)
	fixture(t, tx, clear, mid)                                                          // ahead, nothing after: allowed
	sqlRefused(t, tx, "P0001", clear, past)                                             // an end already passed
	sqlRefused(t, tx, "42501", `UPDATE contract_rents SET rent = 1 WHERE id = $1`, mid) // values never change: app may update valid_to only
}

func TestContractIntegrity(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	tx := settingsTx(t, env, l)
	setupRow(t, tx, l, "2027-01-01", "app")
	b, r1, r2, _ := lettable(t, tx, l)
	c := contractRow(t, tx, l, b, r1, "2025-06-10", "", true)

	// A reversal naming its own id passes the foreign key; the trigger must refuse it (held would go negative).
	sqlRefused(t, tx, "P0001", `INSERT INTO deposit_entries (id, landlord_id, contract_id, type, amount, entry_date, reverses_id, request_id)
		VALUES ('0190a5e2-0000-7000-8000-000000000001', $1, $2, 'reversal', 3000000, '2027-01-01',
		'0190a5e2-0000-7000-8000-000000000001', gen_random_uuid())`, l.ID, c)
	sqlRefused(t, tx, "P0001", `INSERT INTO deposit_entries (landlord_id, contract_id, type, amount, entry_date, reverses_id, request_id)
		VALUES ($1, $2, 'reversal', 1, '2027-01-01', gen_random_uuid(), gen_random_uuid())`, l.ID, c) // no such entry

	// A confirmed 0 and a live opening entry exclude each other, both ways.
	open := entryRow(t, tx, l, c, "opening", 2_000_000, "")
	sqlRefused(t, tx, "P0001", `UPDATE contracts SET opening_confirmed = true WHERE id = $1`, c)
	entryRow(t, tx, l, c, "reversal", 2_000_000, open)
	fixture(t, tx, `UPDATE contracts SET opening_confirmed = true WHERE id = $1`, c)
	sqlRefused(t, tx, "P0001", `INSERT INTO deposit_entries (landlord_id, contract_id, type, amount, entry_date, request_id)
		VALUES ($1, $2, 'opening', 1000000, '2027-01-01', gen_random_uuid())`, l.ID, c)

	// A cancelled contract never changes again.
	cc := contractRow(t, tx, l, b, r2, "2027-02-01", "", false)
	fixture(t, tx, `UPDATE contracts SET cancelled_at = now(), cancel_reason = 'duplicate' WHERE id = $1`, cc)
	sqlRefused(t, tx, "P0001", `UPDATE contracts SET cancelled_at = NULL, cancel_reason = NULL WHERE id = $1`, cc)
	sqlRefused(t, tx, "P0001", `UPDATE contracts SET moved_out_on = '2027-03-01' WHERE id = $1`, cc)
	held := contractRow(t, tx, l, b, r2, "2027-03-01", "", false)
	entryRow(t, tx, l, held, "received", 3_000_000, "")
	sqlRefused(t, tx, "P0001", `UPDATE contracts SET cancelled_at = now(), cancel_reason = 'duplicate' WHERE id = $1`, held)

	// One live settlement at a time; after an undo a new one is allowed. moved_out_on follows it.
	settle := `INSERT INTO paper_settlements (landlord_id, contract_id, moved_out_on, request_id)
		VALUES ($1, $2, $3::date, gen_random_uuid()) RETURNING id`
	immediate := `SET CONSTRAINTS contracts_move_out_agrees, paper_settlements_move_out_agrees IMMEDIATE`
	fixture(t, tx, `UPDATE contracts SET moved_out_on = '2027-02-01' WHERE id = $1`, c)
	s1 := insertID(t, tx, settle, l.ID, c, "2027-02-01")
	sqlRefused(t, tx, "P0001", settle, l.ID, c, "2027-02-05")
	sqlRefused(t, tx, "P0001", `INSERT INTO paper_settlements (id, landlord_id, contract_id, undoes_id, request_id)
		VALUES ('0190a5e2-0000-7000-8000-000000000002', $1, $2, '0190a5e2-0000-7000-8000-000000000002', gen_random_uuid())`, l.ID, c) // undoes itself
	fixture(t, tx, immediate)
	fixture(t, tx, `SET CONSTRAINTS ALL DEFERRED`)
	fixture(t, tx, `INSERT INTO paper_settlements (landlord_id, contract_id, undoes_id, request_id) VALUES ($1, $2, $3, gen_random_uuid())`, l.ID, c, s1)
	fixture(t, tx, `UPDATE contracts SET moved_out_on = NULL WHERE id = $1`, c)
	fixture(t, tx, immediate)
	fixture(t, tx, `SET CONSTRAINTS ALL DEFERRED`)
	insertID(t, tx, settle, l.ID, c, "2027-02-05") // allowed after the undo, but the contract isn't moved out: refused at commit
	sqlRefused(t, tx, "23514", immediate)
}

func TestOpeningDeposit(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	tx := settingsTx(t, env, l)
	ctx := t.Context()
	setupRow(t, tx, l, "2027-01-01", "app")
	b, r1, r2, _ := lettable(t, tx, l)
	old := contractRow(t, tx, l, b, r1, "2025-06-10", "", true)
	fresh := contractRow(t, tx, l, b, r2, "2027-02-01", "", false)
	state := func(c string) rental.DepositState {
		t.Helper()
		return must[rental.DepositState](t, "deposit state")(rental.LoadDeposit(ctx, tx, c))
	}
	dep := func(c, typ string, amount int64) (string, error) {
		return rental.AddDeposit(ctx, tx, rental.NewDeposit{RequestID: newUUID(t, tx), ContractID: c, Type: typ, Amount: amount, On: day(2027, 1, 1)})
	}

	if s := state(old); s.Opening != rental.OpeningMissing || s.Held != 0 || s.Notebook {
		t.Errorf("existing app-mode contract before any entry: %+v", s)
	}
	open := must[string](t, "opening")(dep(old, "opening", 2_000_000))
	if s := state(old); s.Opening != rental.OpeningEntered || s.Held != 2_000_000 {
		t.Errorf("after the opening entry: %+v", s)
	}
	_, err := dep(old, "opening", 1_000_000)
	wantRental(t, "second live opening", err, rental.OpeningExists)
	must[string](t, "reverse opening")(rental.ReverseDeposit(ctx, tx, newUUID(t, tx), old, open, day(2027, 1, 2)))
	if s := state(old); s.Opening != rental.OpeningMissing || s.Held != 0 {
		t.Errorf("after reversing the opening entry: %+v, want missing and 0", s)
	}
	ok(t, "confirm zero", rental.ConfirmZeroOpening(ctx, tx, old))
	if s := state(old); s.Opening != rental.OpeningZero || s.Held != 0 {
		t.Errorf("after confirming 0: %+v", s)
	}
	must[string](t, "opening after a mistaken zero")(dep(old, "opening", 1_500_000))
	if s := state(old); s.Opening != rental.OpeningEntered || s.Held != 1_500_000 {
		t.Errorf("after correcting a mistaken zero: %+v", s)
	}
	if v := count(t, tx, `SELECT count(*) FROM contracts WHERE id = $1 AND opening_confirmed`, old); v != 0 {
		t.Error("opening_confirmed still set beside a live opening entry")
	}

	// A new contract takes no opening entry and no confirm-0, through the code or directly.
	_, err = dep(fresh, "opening", 1_000_000)
	wantRental(t, "opening on a new contract", err, rental.OpeningNotAllowed)
	wantRental(t, "confirm-0 on a new contract", rental.ConfirmZeroOpening(ctx, tx, fresh), rental.OpeningNotAllowed)
	sqlRefused(t, tx, "P0001", `INSERT INTO deposit_entries (landlord_id, contract_id, type, amount, entry_date, request_id)
		VALUES ($1, $2, 'opening', 1000000, '2027-02-01', gen_random_uuid())`, l.ID, fresh)
	sqlRefused(t, tx, "P0001", `UPDATE contracts SET opening_confirmed = true WHERE id = $1`, fresh)
	if s := state(fresh); s.Opening != "" {
		t.Errorf("new contract opening state %q, want none", s.Opening)
	}

	// Notebook mode: no opening, never a known zero; a received deposit still works.
	ln := env.NewLandlord(t)
	ntx := settingsTx(t, env, ln)
	setupRow(t, ntx, ln, "2027-01-01", "notebook")
	nb, nr, _, _ := lettable(t, ntx, ln)
	nc := contractRow(t, ntx, ln, nb, nr, "2025-06-10", "", true)
	_, err = rental.AddDeposit(ctx, ntx, rental.NewDeposit{RequestID: newUUID(t, ntx), ContractID: nc, Type: "opening", Amount: 1, On: day(2027, 1, 1)})
	wantRental(t, "opening in notebook mode", err, rental.OpeningNotAllowed)
	wantRental(t, "confirm-0 in notebook mode", rental.ConfirmZeroOpening(ctx, ntx, nc), rental.OpeningNotAllowed)
	must[string](t, "received in notebook mode")(rental.AddDeposit(ctx, ntx, rental.NewDeposit{RequestID: newUUID(t, ntx), ContractID: nc,
		Type: "received", Amount: 500_000, On: day(2027, 1, 5)}))
	if s := must[rental.DepositState](t, "state")(rental.LoadDeposit(ctx, ntx, nc)); !s.Notebook || s.Held != 500_000 || s.Opening != "" {
		t.Errorf("notebook contract: %+v, want notebook, 500.000 held, no opening state", s)
	}
}

// AC-5: request_id replay and mismatch, reversal rules in code and database, insert-only for app and owner.
func TestDepositEntries(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	tx := settingsTx(t, env, l)
	ctx := t.Context()
	setupRow(t, tx, l, "2027-01-01", "app")
	b, r1, r2, _ := lettable(t, tx, l)
	c := contractRow(t, tx, l, b, r1, "2027-02-01", "", false)
	other := contractRow(t, tx, l, b, r2, "2027-02-01", "", false)
	rid := newUUID(t, tx)
	d := rental.NewDeposit{RequestID: rid, ContractID: c, Type: "received", Amount: 3_000_000, On: day(2027, 2, 1)}
	first := must[string](t, "received")(rental.AddDeposit(ctx, tx, d))
	if again := must[string](t, "replay")(rental.AddDeposit(ctx, tx, d)); again != first {
		t.Errorf("replayed request_id gave %s, want the first entry %s", again, first)
	}
	if n := count(t, tx, `SELECT count(*) FROM deposit_entries WHERE contract_id = $1`, c); n != 1 {
		t.Errorf("%d entries after a replay, want 1", n)
	}
	d2 := d
	d2.Amount = 2_000_000
	_, err := rental.AddDeposit(ctx, tx, d2)
	wantRental(t, "same request_id, other amount", err, rental.RequestReused)
	d3 := d
	d3.ContractID = other
	_, err = rental.AddDeposit(ctx, tx, d3)
	wantRental(t, "same request_id, other contract", err, rental.RequestReused)
	_, err = rental.AddDeposit(ctx, tx, rental.NewDeposit{RequestID: newUUID(t, tx), ContractID: c, Type: "received", Amount: 0, On: day(2027, 2, 1)})
	wantRental(t, "amount 0", err, rental.InvalidInput)

	rrid := newUUID(t, tx)
	rev := must[string](t, "reverse")(rental.ReverseDeposit(ctx, tx, rrid, c, first, day(2027, 2, 2)))
	if again := must[string](t, "replayed reversal")(rental.ReverseDeposit(ctx, tx, rrid, c, first, day(2027, 2, 2))); again != rev {
		t.Errorf("replayed reversal gave %s, want %s", again, rev)
	}
	_, err = rental.ReverseDeposit(ctx, tx, newUUID(t, tx), c, first, day(2027, 2, 2))
	wantRental(t, "second reversal of one entry", err, rental.AlreadyReversed)
	_, err = rental.ReverseDeposit(ctx, tx, newUUID(t, tx), c, rev, day(2027, 2, 2))
	wantRental(t, "reversal of a reversal", err, rental.NotReversible)
	_, err = rental.ReverseDeposit(ctx, tx, newUUID(t, tx), other, first, day(2027, 2, 2))
	wantRental(t, "reversal under another contract", err, rental.NotFound)

	// The database refuses the same things directly.
	e2 := entryRow(t, tx, l, c, "received", 400_000, "")
	ins := `INSERT INTO deposit_entries (landlord_id, contract_id, type, amount, entry_date, reverses_id, request_id)
		VALUES ($1, $2, $3, $4, '2027-02-03', $5, gen_random_uuid())`
	sqlRefused(t, tx, "P0001", ins, l.ID, c, "reversal", 300_000, e2)      // not the entry's amount
	sqlRefused(t, tx, "P0001", ins, l.ID, other, "reversal", 400_000, e2)  // another contract's entry
	sqlRefused(t, tx, "P0001", ins, l.ID, c, "reversal", 3_000_000, rev)   // a reversal of a reversal
	sqlRefused(t, tx, "23505", ins, l.ID, c, "reversal", 3_000_000, first) // reversed already
	sqlRefused(t, tx, "23514", ins, l.ID, c, "reversal", 400_000, nil)     // a reversal names its entry
	sqlRefused(t, tx, "23514", ins, l.ID, c, "received", 400_000, e2)      // only a reversal names one
	sqlRefused(t, tx, "23514", ins, l.ID, c, "received", -1, nil)

	// Insert-only for every role: app has no grant, owner meets the trigger.
	s := insertID(t, tx, `INSERT INTO paper_settlements (landlord_id, contract_id, moved_out_on, request_id)
		VALUES ($1, $2, '2027-03-01', gen_random_uuid()) RETURNING id`, l.ID, other)
	sqlRefused(t, tx, "42501", `UPDATE deposit_entries SET amount = 1 WHERE id = $1`, first)
	sqlRefused(t, tx, "42501", `DELETE FROM deposit_entries WHERE id = $1`, first)
	sqlRefused(t, tx, "42501", `UPDATE paper_settlements SET moved_out_on = '2027-03-02' WHERE id = $1`, s)
	sqlRefused(t, tx, "42501", `DELETE FROM paper_settlements WHERE id = $1`, s)
	setRole(t, tx, "owner")
	sqlRefused(t, tx, "P0001", `UPDATE deposit_entries SET amount = 1 WHERE id = $1`, first)
	sqlRefused(t, tx, "P0001", `DELETE FROM deposit_entries WHERE id = $1`, first)
	sqlRefused(t, tx, "P0001", `UPDATE paper_settlements SET moved_out_on = '2027-03-02' WHERE id = $1`, s)
	sqlRefused(t, tx, "P0001", `DELETE FROM paper_settlements WHERE id = $1`, s)
}

// AC-5 race: two reversals of the same entry at once → one.
func TestReversalRace(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	var c, e string
	committed(t, env, l, func(tx pgx.Tx) {
		setupRow(t, tx, l, "2027-01-01", "app")
		b, r1, _, _ := lettable(t, tx, l)
		c = contractRow(t, tx, l, b, r1, "2027-02-01", "", false)
		e = entryRow(t, tx, l, c, "received", 1_000_000, "")
	})
	rev := func(tx pgx.Tx) error {
		_, err := rental.ReverseDeposit(t.Context(), tx, newUUID(t, tx), c, e, day(2027, 2, 2))
		return err
	}
	errs := race(t, env, l, rev, rev)
	if wins(errs) != 1 {
		t.Fatalf("reversals: %v, want exactly one success", errs)
	}
	for _, err := range errs {
		if err != nil {
			wantRental(t, "losing reversal", err, rental.AlreadyReversed)
		}
	}
	if n := readOne[int](t, env, l, `SELECT count(*) FROM deposit_entries WHERE contract_id = $1 AND type = 'reversal'`, c); n != 1 {
		t.Errorf("%d reversals, want 1", n)
	}
}

// AC-5, AC-9 race: a settlement and a reversal at once are serialized; nothing changes the deposit after a settlement.
func TestSettleReversalRace(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	var c, e string
	committed(t, env, l, func(tx pgx.Tx) {
		setupRow(t, tx, l, "2027-01-01", "app")
		b, r1, _, _ := lettable(t, tx, l)
		c = contractRow(t, tx, l, b, r1, "2027-02-01", "", false)
		e = entryRow(t, tx, l, c, "received", 1_000_000, "")
	})
	errs := race(t, env, l,
		func(tx pgx.Tx) error {
			_, err := rental.Settle(t.Context(), tx, rental.Settlement{RequestID: newUUID(t, tx), ContractID: c,
				MoveOut: day(2027, 3, 1), SeenHeld: 1_000_000, SeenLastEntry: e})
			return err
		},
		func(tx pgx.Tx) error {
			_, err := rental.ReverseDeposit(t.Context(), tx, newUUID(t, tx), c, e, day(2027, 2, 20))
			return err
		})
	if wins(errs) != 1 {
		t.Fatalf("settle, reverse: %v, want exactly one success", errs)
	}
	reversals := readOne[int](t, env, l, `SELECT count(*) FROM deposit_entries WHERE contract_id = $1 AND type = 'reversal'`, c)
	settled := readOne[int](t, env, l, `SELECT count(*) FROM paper_settlements WHERE contract_id = $1`, c)
	switch {
	case errs[0] == nil:
		wantRental(t, "reversal after the settlement", errs[1], rental.ContractClosed)
		if reversals != 0 || settled != 1 {
			t.Errorf("settlement won but reversals=%d settlements=%d", reversals, settled)
		}
	default:
		wantRental(t, "settlement after the reversal", errs[0], rental.AmountsChanged)
		if reversals != 1 || settled != 0 {
			t.Errorf("reversal won but reversals=%d settlements=%d", reversals, settled)
		}
	}
}

// AC-9 race: undoing a settlement and archiving the room at once never leave an archived room with a live contract.
func TestArchiveUndoRace(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	var r1, c, s string
	committed(t, env, l, func(tx pgx.Tx) {
		setupRow(t, tx, l, "2025-01-01", "app")
		var b string
		b, r1, _, _ = lettable(t, tx, l)
		c = contractRow(t, tx, l, b, r1, "2025-06-10", "", false)
	})
	committed(t, env, l, func(tx pgx.Tx) {
		st := must[rental.DepositState](t, "state")(rental.LoadDeposit(t.Context(), tx, c))
		s = must[string](t, "settle")(rental.Settle(t.Context(), tx, rental.Settlement{RequestID: newUUID(t, tx), ContractID: c,
			MoveOut: day(2026, 1, 10), SeenHeld: st.Held, SeenLastEntry: st.LastEntryID}))
	})
	errs := race(t, env, l,
		func(tx pgx.Tx) error { return rental.UndoSettlement(t.Context(), tx, newUUID(t, tx), c, s) },
		func(tx pgx.Tx) error {
			_, err := tx.Exec(t.Context(), `UPDATE rooms SET archived_at = now() WHERE id = $1`, r1)
			return err
		})
	if wins(errs) != 1 {
		t.Fatalf("undo, archive: %v, want exactly one success", errs)
	}
	if errs[0] != nil {
		wantRental(t, "undo after the archive", errs[0], rental.RoomArchived)
	}
	broken := readOne[int](t, env, l, `SELECT count(*) FROM rooms r JOIN contracts c ON c.room_id = r.id
		WHERE r.id = $1 AND r.archived_at IS NOT NULL AND c.cancelled_at IS NULL AND c.moved_out_on IS NULL`, r1)
	if broken != 0 {
		t.Error("an archived room has a live contract")
	}
}

// AC-9: the confirmation fingerprint, settled contracts take no change, undo rules, cancel and settle exclude each other.
func TestPaperSettlement(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	tx := settingsTx(t, env, l)
	ctx := t.Context()
	setupRow(t, tx, l, "2027-01-01", "notebook")
	b, r1, r2, _ := lettable(t, tx, l)
	c := contractRow(t, tx, l, b, r1, "2025-06-10", "", true)
	e := must[string](t, "received")(rental.AddDeposit(ctx, tx, rental.NewDeposit{RequestID: newUUID(t, tx), ContractID: c,
		Type: "received", Amount: 800_000, On: day(2027, 1, 5)}))
	cc0 := contractRow(t, tx, l, b, r2, "2025-06-10", "", true) // another contract, settled, for the 404 case
	cs := must[string](t, "settle the other contract")(rental.Settle(ctx, tx, rental.Settlement{RequestID: newUUID(t, tx), ContractID: cc0,
		MoveOut: day(2026, 1, 1)}))
	st := must[rental.DepositState](t, "state")(rental.LoadDeposit(ctx, tx, c))
	if st.Held != 800_000 || !st.Notebook || st.LastEntryID != e {
		t.Fatalf("before settling: %+v", st)
	}
	settle := func(rid string, out time.Time, held int64, last string) (string, error) {
		return rental.Settle(ctx, tx, rental.Settlement{RequestID: rid, ContractID: c, MoveOut: out, SeenHeld: held, SeenLastEntry: last})
	}

	_, err := settle(newUUID(t, tx), day(2027, 2, 15), 0, "")
	wantRental(t, "stale confirmation", err, rental.AmountsChanged)
	_, err = settle(newUUID(t, tx), day(2025, 6, 1), 800_000, e)
	wantRental(t, "move-out before move-in", err, rental.InvalidInput)
	rid := newUUID(t, tx)
	s1 := must[string](t, "settle")(settle(rid, day(2027, 2, 15), 800_000, e))
	if again := must[string](t, "replayed settle")(settle(rid, day(2027, 2, 15), 800_000, e)); again != s1 {
		t.Errorf("replayed settlement gave %s, want %s", again, s1)
	}
	st = must[rental.DepositState](t, "state")(rental.LoadDeposit(ctx, tx, c))
	if st.Settlement != s1 || !st.SettledOn.Equal(day(2027, 2, 15)) || st.Held != 800_000 {
		t.Errorf("after settling: %+v", st)
	}
	if out := count(t, tx, `SELECT count(*) FROM contracts WHERE id = $1 AND moved_out_on = '2027-02-15'`, c); out != 1 {
		t.Error("moved_out_on not set with the settlement")
	}
	_, err = rental.AddDeposit(ctx, tx, rental.NewDeposit{RequestID: newUUID(t, tx), ContractID: c, Type: "received", Amount: 1, On: day(2027, 2, 1)})
	wantRental(t, "deposit after settling", err, rental.ContractClosed)
	_, err = settle(newUUID(t, tx), day(2027, 2, 16), 800_000, e)
	wantRental(t, "second settlement", err, rental.AlreadySettled)
	wantRental(t, "cancel a settled contract", rental.CancelContract(ctx, tx, c, rental.CancelMistake), rental.AlreadySettled)
	sqlRefused(t, tx, "P0001", `UPDATE contracts SET cancelled_at = now(), cancel_reason = 'duplicate' WHERE id = $1`, c)

	urid := newUUID(t, tx)
	ok(t, "undo", rental.UndoSettlement(ctx, tx, urid, c, s1))
	wantRental(t, "replayed undo", rental.UndoSettlement(ctx, tx, urid, c, s1), rental.NotCurrent) // SPEC-04 §4: 409
	if st := must[rental.DepositState](t, "state")(rental.LoadDeposit(ctx, tx, c)); st.Settlement != "" {
		t.Errorf("after undo: still settled %+v", st)
	}
	if out := count(t, tx, `SELECT count(*) FROM contracts WHERE id = $1 AND moved_out_on IS NULL`, c); out != 1 {
		t.Error("moved_out_on not cleared by the undo")
	}
	wantRental(t, "undo of an undone settlement", rental.UndoSettlement(ctx, tx, newUUID(t, tx), c, s1), rental.NotCurrent)
	s2 := must[string](t, "settle again")(settle(newUUID(t, tx), day(2027, 2, 20), 800_000, e))
	wantRental(t, "undo naming the old settlement", rental.UndoSettlement(ctx, tx, newUUID(t, tx), c, s1), rental.NotCurrent)
	wantRental(t, "undo naming no settlement", rental.UndoSettlement(ctx, tx, newUUID(t, tx), c, newUUID(t, tx)), rental.NotFound)
	wantRental(t, "undo naming another contract's settlement", rental.UndoSettlement(ctx, tx, newUUID(t, tx), c, cs), rental.NotFound)
	contractRow(t, tx, l, b, r1, "2027-03-01", "", false) // a later contract scheduled in the room
	wantRental(t, "undo with a later contract", rental.UndoSettlement(ctx, tx, newUUID(t, tx), c, s2), rental.LaterContract)
	if n := count(t, tx, `SELECT count(*) FROM paper_settlements WHERE contract_id = $1`, c); n != 3 { // s1, its undo, s2
		t.Errorf("settlement entries: %d, want 3 (refusals add none)", n)
	}

	// A cancelled contract can't be settled, in code or directly.
	cc := contractRow(t, tx, l, b, r2, "2027-02-01", "", false)
	ok(t, "cancel", rental.CancelContract(ctx, tx, cc, rental.CancelWrongRoom))
	_, err = rental.Settle(ctx, tx, rental.Settlement{RequestID: newUUID(t, tx), ContractID: cc, MoveOut: day(2027, 3, 1)})
	wantRental(t, "settle a cancelled contract", err, rental.ContractClosed)
	sqlRefused(t, tx, "P0001", `INSERT INTO paper_settlements (landlord_id, contract_id, moved_out_on, request_id)
		VALUES ($1, $2, '2027-03-01', gen_random_uuid())`, l.ID, cc)
}

// AC-10: delete a fresh contract with its rows; one with deposit history cancels instead; cancel needs nothing held.
func TestContractDeleteCancel(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	tx := settingsTx(t, env, l)
	ctx := t.Context()
	setupRow(t, tx, l, "2027-01-01", "app")
	b, r1, r2, _ := lettable(t, tx, l)
	fresh := contractRow(t, tx, l, b, r1, "2027-02-01", "", false)
	fixture(t, tx, `INSERT INTO contract_rents (landlord_id, contract_id, rent, valid_from) VALUES ($1, $2, 3000000, '2027-02-01')`, l.ID, fresh)
	fixture(t, tx, `INSERT INTO contract_occupants (landlord_id, contract_id, tenant_id, valid_from, representative)
		VALUES ($1, $2, $3, '2027-02-01', true)`, l.ID, fresh, tenantRow(t, tx, l, "Người Thử Một"))
	ok(t, "delete a fresh contract", rental.DeleteContract(ctx, tx, fresh))
	if n := count(t, tx, `SELECT count(*) FROM contracts WHERE id = $1`, fresh); n != 0 {
		t.Error("fresh contract still there")
	}

	c := contractRow(t, tx, l, b, r2, "2027-02-01", "", false)
	e := must[string](t, "received")(rental.AddDeposit(ctx, tx, rental.NewDeposit{RequestID: newUUID(t, tx), ContractID: c,
		Type: "received", Amount: 1_000_000, On: day(2027, 2, 1)}))
	wantRental(t, "cancel with a deposit held", rental.CancelContract(ctx, tx, c, rental.CancelMistake), rental.DepositHeld)
	must[string](t, "reverse")(rental.ReverseDeposit(ctx, tx, newUUID(t, tx), c, e, day(2027, 2, 2)))
	wantRental(t, "delete with deposit history", rental.DeleteContract(ctx, tx, c), rental.HasHistory)
	wantRental(t, "cancel without a known reason", rental.CancelContract(ctx, tx, c, "because"), rental.InvalidInput)
	ok(t, "cancel", rental.CancelContract(ctx, tx, c, rental.CancelMistake))
	st := must[rental.DepositState](t, "state")(rental.LoadDeposit(ctx, tx, c))
	if !st.Cancelled {
		t.Error("contract not shown as cancelled")
	}
	if n := count(t, tx, `SELECT count(*) FROM deposit_entries WHERE contract_id = $1`, c); n != 2 {
		t.Errorf("cancelled contract kept %d entries, want 2", n)
	}
	contractRow(t, tx, l, b, r2, "2027-02-01", "", false) // the room is free again
	_, err := rental.AddDeposit(ctx, tx, rental.NewDeposit{RequestID: newUUID(t, tx), ContractID: c, Type: "received", Amount: 1, On: day(2027, 2, 3)})
	wantRental(t, "deposit on a cancelled contract", err, rental.ContractClosed)
}

// ---- C-04-006: setup, contracts and dated changes ----

// AC-3, FR-6: an existing contract keeps its move-in date, its readings follow the first period's rules and are dated its
// first day, and nothing about earlier money is created.
func TestExistingContract(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	tx := settingsTx(t, env, l)
	ctx := t.Context()
	key := testKey(t)
	ok(t, "setup", rental.SaveSetup(ctx, tx, rental.Setup{FirstPeriod: day(2027, 1, 1), DepositMode: "app"}))
	b, r1, r2, _ := lettable(t, tx, l) // building rules only from 2027-01

	if got := must[[]string](t, "needed")(rental.NeededReadings(ctx, tx, r1, day(2025, 6, 10))); !slices.Equal(got, []string{"electricity"}) {
		t.Errorf("readings asked for an existing contract: %q, want electricity (water is per person)", got)
	}
	base := rental.NewContract{RequestID: newUUID(t, tx), RoomID: r1, MoveIn: day(2025, 6, 10), Rent: 3_000_000,
		Tenants: oneTenant("Người Thử Cũ"), Readings: map[string]int64{"electricity": 1250}}
	_, err := rental.CreateContract(ctx, tx, key, base)
	wantRental(t, "existing app-mode contract without an opening amount", err, rental.InvalidInput)
	noReading := base
	noReading.Opening, noReading.Readings = i64(2_000_000), nil
	_, err = rental.CreateContract(ctx, tx, key, noReading)
	wantRental(t, "missing electricity reading", err, rental.ReadingMissing)
	base.Opening = i64(2_000_000)
	c := must[string](t, "create existing")(rental.CreateContract(ctx, tx, key, base))

	if got := rows(t, tx, `SELECT start_date::text || ' ' || existing FROM contracts WHERE id = $1`, c); !slices.Equal(got, []string{"2025-06-10 true"}) {
		t.Errorf("contract: %q", got)
	}
	if got := rows(t, tx, `SELECT m.kind || ' ' || r.value || ' ' || r.read_on || ' ' || r.type FROM readings r JOIN meters m ON m.id = r.meter_id
		WHERE r.contract_id = $1`, c); !slices.Equal(got, []string{"electricity 1250 2027-01-01 start"}) {
		t.Errorf("readings: %q", got)
	}
	if got := rows(t, tx, `SELECT type || ' ' || amount || ' ' || entry_date FROM deposit_entries WHERE contract_id = $1`, c); !slices.Equal(got, []string{"opening 2000000 2027-01-01"}) {
		t.Errorf("deposit entries: %q, want only the opening entry, dated the first period", got)
	}
	if got := rows(t, tx, `SELECT rent || ' ' || valid_from FROM contract_rents WHERE contract_id = $1`, c); !slices.Equal(got, []string{"3000000 2025-06-10"}) {
		t.Errorf("rents: %q", got)
	}
	for _, table := range []string{"bills", "adjustments", "payments"} { // rows 6-7 add them; none may exist for this contract
		if count(t, tx, `SELECT count(*) FROM pg_tables WHERE schemaname = 'public' AND tablename = $1`, table) == 1 &&
			count(t, tx, `SELECT count(*) FROM `+table+` WHERE contract_id = $1`, c) != 0 {
			t.Errorf("%s rows for an existing contract", table)
		}
	}

	// A new contract's readings follow its move-in month and are dated the move-in day.
	if got := must[[]string](t, "needed")(rental.NeededReadings(ctx, tx, r2, day(2027, 2, 1))); !slices.Equal(got, []string{"electricity"}) {
		t.Errorf("readings asked for a new contract: %q", got)
	}
	n := must[string](t, "create new")(rental.CreateContract(ctx, tx, key, rental.NewContract{RequestID: newUUID(t, tx), RoomID: r2,
		MoveIn: day(2027, 2, 1), Rent: 2_500_000, Tenants: oneTenant("Người Thử Mới"), Readings: map[string]int64{"electricity": 80}}))
	if got := rows(t, tx, `SELECT existing::text || ' ' || r.read_on FROM contracts c JOIN readings r ON r.contract_id = c.id WHERE c.id = $1`, n); !slices.Equal(got, []string{"false 2027-02-01"}) {
		t.Errorf("new contract: %q", got)
	}
	_, err = rental.CreateContract(ctx, tx, key, rental.NewContract{RequestID: newUUID(t, tx), RoomID: room(t, tx, l, b, "P3"), MoveIn: day(2027, 6, 1),
		Rent: 1, Tenants: oneTenant("Người Thử Ba"), Readings: map[string]int64{"electricity": 1}, Opening: i64(0)})
	wantRental(t, "opening amount on a new contract", err, rental.OpeningNotAllowed)
}

// AC-6: readings by the rule in force for the room, the room's own rule winning; one meter per room and kind; cross-room refused.
func TestStartReadings(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	tx := settingsTx(t, env, l)
	ctx := t.Context()
	key := testKey(t)
	ok(t, "setup", rental.SaveSetup(ctx, tx, rental.Setup{FirstPeriod: day(2027, 1, 1), DepositMode: "app"}))
	b, r1, r2, water := lettable(t, tx, l)
	rule(t, tx, l, b, water, r2, "metered_flat", vnd(18000), "2027-01-01", "") // P2's own metered water

	if got := must[[]string](t, "P1")(rental.NeededReadings(ctx, tx, r1, day(2027, 2, 1))); !slices.Equal(got, []string{"electricity"}) {
		t.Errorf("P1 readings: %q, want electricity only", got)
	}
	if got := must[[]string](t, "P2")(rental.NeededReadings(ctx, tx, r2, day(2027, 2, 1))); !slices.Equal(got, []string{"electricity", "water"}) {
		t.Errorf("P2 readings: %q, want electricity and water", got)
	}
	_, err := rental.CreateContract(ctx, tx, key, rental.NewContract{RequestID: newUUID(t, tx), RoomID: r2, MoveIn: day(2027, 2, 1),
		Rent: 1, Tenants: oneTenant("Người Thử"), Readings: map[string]int64{"electricity": 10, "water": -1}})
	wantRental(t, "negative reading", err, rental.InvalidInput)
	c1 := must[string](t, "P2 contract")(rental.CreateContract(ctx, tx, key, rental.NewContract{RequestID: newUUID(t, tx), RoomID: r2,
		MoveIn: day(2027, 2, 1), Rent: 1, Tenants: oneTenant("Người Thử"), Readings: map[string]int64{"electricity": 10, "water": 340}}))
	st := must[rental.DepositState](t, "state")(rental.LoadDeposit(ctx, tx, c1))
	must[string](t, "settle")(rental.Settle(ctx, tx, rental.Settlement{RequestID: newUUID(t, tx), ContractID: c1, MoveOut: day(2027, 5, 1),
		SeenHeld: st.Held, SeenLastEntry: st.LastEntryID}))
	c2 := must[string](t, "next contract")(rental.CreateContract(ctx, tx, key, rental.NewContract{RequestID: newUUID(t, tx), RoomID: r2,
		MoveIn: day(2027, 5, 1), Rent: 1, Tenants: oneTenant("Người Thử Sau"), Readings: map[string]int64{"electricity": 400, "water": 390}}))
	if got := rows(t, tx, `SELECT kind || ' ' || count(*) FROM meters WHERE room_id = $1 GROUP BY kind ORDER BY kind`, r2); !slices.Equal(got, []string{"electricity 1", "water 1"}) {
		t.Errorf("P2 meters: %q, want one per kind kept across contracts", got)
	}

	// A reading of a P2 contract on a P1 meter is refused, even for one landlord. The open contract: since row 5 the trigger
	// refuses any reading of the settled c1 before the foreign key is checked.
	m1 := insertID(t, tx, `INSERT INTO meters (landlord_id, building_id, room_id, kind) VALUES ($1, $2, $3, 'electricity') RETURNING id`, l.ID, b, r1)
	sqlRefused(t, tx, "23503", `INSERT INTO readings (landlord_id, room_id, contract_id, meter_id, type, value, read_on, period)
		VALUES ($1, $2, $3, $4, 'start', 1, '2027-05-01', '2027-05-01')`, l.ID, r2, c2, m1)
	sqlRefused(t, tx, "42501", `DELETE FROM readings WHERE contract_id = $1`, c1)
}

// AC-8: dated changes, counts for the per-person and per-vehicle lines, the representative handover and the lease extension.
func TestContractChanges(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	tx := settingsTx(t, env, l)
	ctx := t.Context()
	key := testKey(t)
	ok(t, "setup", rental.SaveSetup(ctx, tx, rental.Setup{FirstPeriod: day(2027, 1, 1), DepositMode: "app"}))
	_, r1, _, _ := lettable(t, tx, l)
	c := must[string](t, "create")(rental.CreateContract(ctx, tx, key, rental.NewContract{RequestID: newUUID(t, tx), RoomID: r1,
		MoveIn: day(2027, 1, 10), Rent: 3_000_000, Vehicles: 1,
		Tenants:  []rental.Occupant{{New: rental.NewTenant{FullName: "Người Thử A"}, Representative: true}, {New: rental.NewTenant{FullName: "Người Thử B"}}},
		Facts:    rental.Facts{Category: billing.Worker, DeclaredPeople: i64(1), LeaseEnd: day(2027, 7, 10)},
		Readings: map[string]int64{"electricity": 1000}}))
	tid := func(name string) string {
		return rows(t, tx, `SELECT id::text FROM tenants WHERE full_name = $1`, name)[0]
	}
	occ := func(name string) string {
		return rows(t, tx, `SELECT o.id::text FROM contract_occupants o JOIN tenants t ON t.id = o.tenant_id
			WHERE t.full_name = $1 AND o.contract_id = $2 AND o.valid_to IS NULL`, name, c)[0]
	}

	// Rent: a day 1 only; the old row ends; the same start replaces.
	wantRental(t, "rent from the 15th", rental.ChangeRent(ctx, tx, c, day(2027, 3, 15), 4_000_000), rental.InvalidInput)
	ok(t, "rent from March", rental.ChangeRent(ctx, tx, c, day(2027, 3, 1), 4_000_000))
	ok(t, "rent typo fix on the same start", rental.ChangeRent(ctx, tx, c, day(2027, 3, 1), 4_200_000))
	if got := rows(t, tx, `SELECT rent || ' ' || valid_from || '..' || coalesce(valid_to::text, 'open') FROM contract_rents
		WHERE contract_id = $1 ORDER BY valid_from`, c); !slices.Equal(got, []string{"3000000 2027-01-10..2027-03-01", "4200000 2027-03-01..open"}) {
		t.Errorf("rents: %q", got)
	}
	wantRental(t, "vehicles before move-in", rental.ChangeVehicles(ctx, tx, c, day(2027, 1, 1), 2), rental.DateOutside)

	// People and vehicles on any date; the line counts the period's last day.
	ok(t, "vehicles", rental.ChangeVehicles(ctx, tx, c, day(2027, 2, 20), 2))
	must[string](t, "add C")(rental.AddOccupant(ctx, tx, key, "", c, day(2027, 2, 5), rental.Occupant{New: rental.NewTenant{FullName: "Người Thử C"}}))
	_, err := rental.AddOccupant(ctx, tx, key, "", c, day(2027, 2, 6), rental.Occupant{TenantID: tid("Người Thử C")})
	wantRental(t, "same tenant twice", err, rental.OccupantExists)
	ok(t, "B leaves", rental.EndOccupant(ctx, tx, c, occ("Người Thử B"), day(2027, 2, 25), ""))
	people, vehicles, err := billing.LoadCounts(ctx, tx, c)
	ok(t, "counts", err)
	feb := billing.Period{From: day(2027, 2, 1), To: day(2027, 3, 1)}
	pl, err := billing.PerPersonLine(feb, 50_000, people)
	ok(t, "per person", err)
	vl, err := billing.PerVehicleLine(feb, 100_000, vehicles)
	ok(t, "per vehicle", err)
	if pl.Amount != 100_000 || vl.Amount != 200_000 {
		t.Errorf("February lines: per person %d (want 2 × 50.000), per vehicle %d (want 2 × 100.000); counts %v %v", pl.Amount, vl.Amount, people, vehicles)
	}

	// The representative leaves: the same step names who takes over; no zero-length row.
	wantRental(t, "representative leaves alone", rental.EndOccupant(ctx, tx, c, occ("Người Thử A"), day(2027, 3, 10), ""), rental.NoRepresentative)
	ok(t, "A leaves, C takes over", rental.EndOccupant(ctx, tx, c, occ("Người Thử A"), day(2027, 3, 10), tid("Người Thử C")))
	// Two steps on one day: D becomes representative on 04-05, C leaves the same day.
	must[string](t, "add D")(rental.AddOccupant(ctx, tx, key, "", c, day(2027, 4, 1), rental.Occupant{New: rental.NewTenant{FullName: "Người Thử D"}}))
	ok(t, "D representative", rental.ChangeRepresentative(ctx, tx, c, tid("Người Thử D"), day(2027, 4, 5)))
	ok(t, "C leaves the same day", rental.EndOccupant(ctx, tx, c, occ("Người Thử C"), day(2027, 4, 5), ""))
	if n := count(t, tx, `SELECT count(*) FROM contract_occupants WHERE contract_id = $1 AND valid_to <= valid_from`, c); n != 0 {
		t.Errorf("%d zero-length occupant rows", n)
	}
	for _, d := range []time.Time{day(2027, 1, 10), day(2027, 3, 9), day(2027, 3, 10), day(2027, 4, 4), day(2027, 4, 5), day(2027, 6, 1)} {
		if n := count(t, tx, `SELECT count(*) FROM contract_occupants WHERE contract_id = $1 AND representative
			AND valid_from <= $2::date AND (valid_to IS NULL OR valid_to > $2::date)`, c, d.Format(time.DateOnly)); n != 1 {
			t.Errorf("%s: %d representatives, want 1", d.Format(time.DateOnly), n)
		}
	}

	// EVN facts: the lease extension is a new row, so February keeps the old end; declared people changing in May holds May.
	ok(t, "extend the lease", rental.ChangeFacts(ctx, tx, c, day(2027, 4, 1), rental.Facts{Category: billing.Worker, DeclaredPeople: i64(1), LeaseEnd: day(2028, 1, 10)}))
	ok(t, "declared people", rental.ChangeFacts(ctx, tx, c, day(2027, 5, 15), rental.Facts{Category: billing.Worker, DeclaredPeople: i64(2), LeaseEnd: day(2028, 1, 10)}))
	roomFor := func(from, to time.Time) billing.Room {
		t.Helper()
		return must[billing.Room](t, "room facts")(billing.LoadRoom(ctx, tx, c, billing.Period{From: from, To: to}))
	}
	if r := roomFor(day(2027, 2, 1), day(2027, 3, 1)); !r.PlannedEnd.Equal(day(2027, 7, 10)) || !r.LeaseStart.Equal(day(2027, 1, 10)) ||
		r.Category != billing.Worker || r.FullyDeclared != nil {
		t.Errorf("February facts: %+v", r)
	}
	if r := roomFor(day(2027, 4, 1), day(2027, 5, 1)); !r.PlannedEnd.Equal(day(2028, 1, 10)) || r.DeclaredPeopleChanged {
		t.Errorf("April facts: %+v", r)
	}
	if r := roomFor(day(2027, 5, 1), day(2027, 6, 1)); !r.DeclaredPeopleChanged || r.DeclaredPeople != 2 {
		t.Errorf("May facts: %+v, want declared people changed and 2", r)
	}
	if r := roomFor(day(2027, 6, 1), day(2027, 7, 1)); r.DeclaredPeopleChanged || r.DeclaredPeople != 2 {
		t.Errorf("June facts: %+v", r)
	}
}

// AC-7 race: two New contracts for one room at once → one contract.
func TestNewContractRace(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	var r1 string
	committed(t, env, l, func(tx pgx.Tx) {
		setupRow(t, tx, l, "2027-01-01", "app")
		_, r1, _, _ = lettable(t, tx, l)
	})
	key := testKey(t)
	create := func(tx pgx.Tx) error {
		_, err := rental.CreateContract(t.Context(), tx, key, rental.NewContract{RequestID: newUUID(t, tx), RoomID: r1,
			MoveIn: day(2027, 2, 1), Rent: 1, Tenants: oneTenant("Người Thử Đua"), Readings: map[string]int64{"electricity": 1}})
		return err
	}
	errs := race(t, env, l, create, create)
	if wins(errs) != 1 {
		t.Fatalf("creates: %v, want exactly one success", errs)
	}
	for _, err := range errs {
		if err != nil {
			wantRental(t, "losing create", err, rental.Overlap)
		}
	}
	if n := readOne[int](t, env, l, `SELECT count(*) FROM contracts WHERE room_id = $1`, r1); n != 1 {
		t.Errorf("%d contracts, want 1", n)
	}
}

// PROOF-04 review race: two contracts in different rooms picking one tenant for the same day at once → one.
func TestPickTenantRace(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	var r1, r2, tid string
	committed(t, env, l, func(tx pgx.Tx) {
		setupRow(t, tx, l, "2027-01-01", "app")
		_, r1, r2, _ = lettable(t, tx, l)
		tid = tenantRow(t, tx, l, "Người Được Chọn")
	})
	key := testKey(t)
	create := func(room string) func(tx pgx.Tx) error {
		return func(tx pgx.Tx) error {
			_, err := rental.CreateContract(t.Context(), tx, key, rental.NewContract{RequestID: newUUID(t, tx), RoomID: room,
				MoveIn: day(2027, 2, 1), Rent: 1, Tenants: []rental.Occupant{{TenantID: tid, Representative: true}},
				Readings: map[string]int64{"electricity": 1}})
			return err
		}
	}
	errs := race(t, env, l, create(r1), create(r2))
	if wins(errs) != 1 {
		t.Fatalf("creates: %v, want exactly one success", errs)
	}
	for _, err := range errs {
		if err != nil {
			wantRental(t, "losing create", err, rental.OccupantExists)
		}
	}
	if n := readOne[int](t, env, l, `SELECT count(*) FROM contract_occupants WHERE tenant_id = $1`, tid); n != 1 {
		t.Errorf("the tenant is in %d contracts, want 1", n)
	}
}

// AC-7 race: archiving and letting one room at once never leave an archived room with a live contract.
func TestArchiveContractRace(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	var r1 string
	committed(t, env, l, func(tx pgx.Tx) {
		setupRow(t, tx, l, "2027-01-01", "app")
		_, r1, _, _ = lettable(t, tx, l)
	})
	key := testKey(t)
	errs := race(t, env, l,
		func(tx pgx.Tx) error {
			_, err := rental.CreateContract(t.Context(), tx, key, rental.NewContract{RequestID: newUUID(t, tx), RoomID: r1,
				MoveIn: day(2027, 2, 1), Rent: 1, Tenants: oneTenant("Người Thử Đua"), Readings: map[string]int64{"electricity": 1}})
			return err
		},
		func(tx pgx.Tx) error {
			_, err := tx.Exec(t.Context(), `UPDATE rooms SET archived_at = now() WHERE id = $1`, r1)
			return err
		})
	if wins(errs) != 1 {
		t.Fatalf("create, archive: %v, want exactly one success", errs)
	}
	if errs[0] != nil {
		wantRental(t, "create after the archive", errs[0], rental.RoomNotLettable)
	}
	broken := readOne[int](t, env, l, `SELECT count(*) FROM rooms r JOIN contracts c ON c.room_id = r.id
		WHERE r.id = $1 AND r.archived_at IS NOT NULL AND c.cancelled_at IS NULL`, r1)
	if broken != 0 {
		t.Error("an archived room has a live contract")
	}
}

// AC-1 race: a setup change and a first contract at once: the contract follows the setup that stands, or the change is refused.
func TestSetupContractRace(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	key := testKey(t)
	var r1 string
	committed(t, env, l, func(tx pgx.Tx) {
		setupRow(t, tx, l, "2027-01-01", "notebook") // notebook: the contract is valid whether it turns out new or existing
		_, r1, _, _ = lettable(t, tx, l)
	})
	errs := race(t, env, l,
		func(tx pgx.Tx) error {
			return rental.SaveSetup(t.Context(), tx, rental.Setup{FirstPeriod: day(2027, 3, 1), DepositMode: "notebook"})
		},
		func(tx pgx.Tx) error {
			_, err := rental.CreateContract(t.Context(), tx, key, rental.NewContract{RequestID: newUUID(t, tx), RoomID: r1,
				MoveIn: day(2027, 2, 10), Rent: 1, Tenants: oneTenant("Người Thử Đua"), Readings: map[string]int64{"electricity": 1}})
			return err
		})
	// The contract is valid under either setup, so it always succeeds; the setup change wins only if it commits first.
	if errs[1] != nil {
		t.Fatalf("contract: %v", errs[1])
	}
	if errs[0] != nil {
		wantRental(t, "setup change after the contract", errs[0], rental.SetupFixed)
	}
	agree := readOne[int](t, env, l, `SELECT count(*) FROM contracts c JOIN rental_setup s ON s.landlord_id = c.landlord_id
		WHERE c.room_id = $1 AND c.existing = (c.start_date < s.first_period)`, r1)
	total := readOne[int](t, env, l, `SELECT count(*) FROM contracts WHERE room_id = $1`, r1)
	if total != 1 || agree != 1 {
		t.Errorf("%d contracts, %d agreeing with the setup that stands; want exactly 1 and 1", total, agree)
	}
}

// FR-10, FR-11 race: an undo and a contract starting on the move-out day, at once → one wins; the loser gets a named refusal.
func TestUndoCreateRace(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	var r1, c, s string
	committed(t, env, l, func(tx pgx.Tx) {
		setupRow(t, tx, l, "2027-01-01", "app")
		_, r1, _, _ = lettable(t, tx, l)
		c = newContract(t, tx, r1, day(2027, 2, 1), nil)
		s = must[string](t, "settle")(rental.Settle(t.Context(), tx, rental.Settlement{RequestID: newUUID(t, tx), ContractID: c, MoveOut: day(2027, 4, 1)}))
	})
	key := testKey(t)
	errs := race(t, env, l,
		func(tx pgx.Tx) error { return rental.UndoSettlement(t.Context(), tx, newUUID(t, tx), c, s) },
		func(tx pgx.Tx) error {
			_, err := rental.CreateContract(t.Context(), tx, key, rental.NewContract{RequestID: newUUID(t, tx), RoomID: r1,
				MoveIn: day(2027, 4, 1), Rent: 1, Tenants: oneTenant("Người Thử Sau"), Readings: map[string]int64{"electricity": 1}})
			return err
		})
	if wins(errs) != 1 {
		t.Fatalf("undo, create: %v, want exactly one success", errs)
	}
	if errs[0] != nil {
		wantRental(t, "undo after the new contract", errs[0], rental.LaterContract)
	} else {
		wantRental(t, "new contract after the undo", errs[1], rental.Overlap)
	}
	if n := readOne[int](t, env, l, `SELECT count(*) FROM contracts WHERE room_id = $1 AND cancelled_at IS NULL AND moved_out_on IS NULL`, r1); n != 1 {
		t.Errorf("%d open contracts in the room, want 1", n)
	}
}

// DEC-6, FR-2 (C-04-006 review): a double tap returns the first contract, also at the same moment; an edited resubmission
// under the same request_id is refused; a picked tenant can't be in two live contracts; a received deposit is dated today.
func TestCreateContractRetry(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	var r1, r2 string
	committed(t, env, l, func(tx pgx.Tx) {
		setupRow(t, tx, l, "2027-01-01", "app")
		_, r1, r2, _ = lettable(t, tx, l)
	})
	key := testKey(t)
	form := rental.NewContract{RequestID: newUUID(nil, nil), RoomID: r1, MoveIn: day(2027, 2, 1), Rent: 1,
		Tenants:  []rental.Occupant{{New: rental.NewTenant{FullName: "Người Thử Bấm", IDNumber: "079300001234"}, Representative: true}},
		Readings: map[string]int64{"electricity": 1}, Deposit: 500_000}
	ids := make([]string, 2)
	create := func(i int) func(tx pgx.Tx) error {
		return func(tx pgx.Tx) error {
			f := form
			f.Tenants = slices.Clone(form.Tenants)
			var err error
			ids[i], err = rental.CreateContract(t.Context(), tx, key, f)
			return err
		}
	}
	errs := race(t, env, l, create(0), create(1))
	if errs[0] != nil || errs[1] != nil || ids[0] != ids[1] {
		t.Fatalf("double tap at once: %v %v, ids %q, want both the first contract", errs[0], errs[1], ids)
	}
	if n := readOne[int](t, env, l, `SELECT count(*) FROM deposit_entries WHERE contract_id = $1`, ids[0]); n != 1 {
		t.Errorf("%d deposit entries, want 1", n)
	}
	n := time.Now().In(billing.VN)
	if got := readOne[string](t, env, l, `SELECT entry_date::text FROM deposit_entries WHERE contract_id = $1`, ids[0]); got != n.Format(time.DateOnly) {
		t.Errorf("received deposit dated %s, want today %s", got, n.Format(time.DateOnly))
	}

	tx := settingsTx(t, env, l)
	ctx := t.Context()
	edited := form
	edited.Tenants = slices.Clone(form.Tenants)
	edited.Deposit = 800_000
	_, err := rental.CreateContract(ctx, tx, key, edited)
	wantRental(t, "edited resubmission", err, rental.RequestReused)
	edited.Deposit, edited.Tenants[0].New.IDNumber = 500_000, " 0793 0000 1234 " // the same form, typed with spaces
	if got := must[string](t, "retry with the ID typed differently")(rental.CreateContract(ctx, tx, key, edited)); got != ids[0] {
		t.Errorf("retry gave %s, want %s", got, ids[0])
	}

	big := form
	big.RequestID, big.RoomID, big.Readings = newUUID(nil, nil), r2, map[string]int64{"electricity": 100_000_001}
	_, err = rental.CreateContract(ctx, tx, key, big)
	wantRental(t, "reading over the limit", err, rental.InvalidInput)

	tenant := rows(t, tx, `SELECT tenant_id::text FROM contract_occupants WHERE contract_id = $1`, ids[0])[0]
	busy := rental.NewContract{RequestID: newUUID(nil, nil), RoomID: r2, MoveIn: day(2027, 3, 1), Rent: 1,
		Tenants: []rental.Occupant{{TenantID: tenant, Representative: true}}, Readings: map[string]int64{"electricity": 1}}
	_, err = rental.CreateContract(ctx, tx, key, busy)
	wantRental(t, "tenant in another live contract", err, rental.OccupantExists)

	// A blank ID number on edit keeps the stored one, spaces included.
	ok(t, "edit with a blank ID", rental.UpdateTenant(ctx, tx, key, tenant, rental.NewTenant{FullName: "Người Thử Bấm", IDNumber: "   "}, false))
	if got := must[string](t, "ID number")(rental.TenantIDNumber(ctx, tx, key, tenant)); got != "079300001234" {
		t.Errorf("ID number after a blank edit: %q", got)
	}
}

// FIX-07: a retried add of a new representative is the first add, not a second tenant.
func TestAddRepresentativeOnce(t *testing.T) {
	tx, _, h := payHouse(t)
	key := must[rental.Key](t, "key")(rental.ParseKey(testdb.IDKey))
	req := newUUID(t, tx)
	add := func() string {
		return must[string](t, "add")(rental.AddOccupant(t.Context(), tx, key, req, h.a.id, day(2027, 2, 5),
			rental.Occupant{New: rental.NewTenant{FullName: "Người Thử Đại Diện"}, Representative: true}))
	}
	if first, again := add(), add(); first != again {
		t.Errorf("the retry returned %s, want %s", again, first)
	}
	if n := count(t, tx, `SELECT count(*) FROM tenants WHERE full_name = 'Người Thử Đại Diện'`); n != 1 {
		t.Errorf("%d tenants after a retry, want 1", n)
	}
}

// FIX-07: the same request id with another person is refused, never answered as if that person was added; a retry after the
// person became the representative the same day is still the first add.
func TestAddOccupantRequestReuse(t *testing.T) {
	tx, _, h := payHouse(t)
	key := must[rental.Key](t, "key")(rental.ParseKey(testdb.IDKey))
	req, from := newUUID(t, tx), day(2027, 2, 5)
	add := func(o rental.Occupant) (string, error) {
		return rental.AddOccupant(t.Context(), tx, key, req, h.a.id, from, o)
	}
	one := rental.Occupant{New: rental.NewTenant{FullName: "Người Thử Một"}}
	must[string](t, "add")(add(one))
	_, err := add(rental.Occupant{New: rental.NewTenant{FullName: "Người Thử Hai"}})
	wantRental(t, "another name", err, rental.RequestReused)
	_, err = add(rental.Occupant{TenantID: one1(t, tx, `SELECT tenant_id::text FROM contract_occupants WHERE contract_id = $1 AND representative`, h.a.id)})
	wantRental(t, "another tenant picked", err, rental.RequestReused)
	asRep := one
	asRep.Representative = true
	_, err = add(asRep)
	wantRental(t, "now as representative", err, rental.RequestReused)
	tid := one1(t, tx, `SELECT id::text FROM tenants WHERE full_name = 'Người Thử Một'`)
	ok(t, "representative the same day", rental.ChangeRepresentative(t.Context(), tx, h.a.id, tid, from))
	must[string](t, "a late retry")(add(rental.Occupant{New: rental.NewTenant{FullName: " Người  Thử Một "}}))
	if n := count(t, tx, `SELECT count(*) FROM tenants WHERE full_name LIKE 'Người Thử %' AND full_name IN ('Người Thử Một', 'Người Thử Hai')`); n != 1 {
		t.Errorf("%d tenants, want 1", n)
	}
}

// FIX-18: a tenant is never in two contracts on one day, also when the other stay is still to come or comes back.
func TestTenantOneContractAtATime(t *testing.T) {
	tx, l, h := payHouse(t)
	key := testKey(t)
	tid := tenantRow(t, tx, l, "Người Thử Hai Nơi")
	join := func(c string, on time.Time) error {
		_, err := rental.AddOccupant(t.Context(), tx, key, newUUID(t, tx), c, on, rental.Occupant{TenantID: tid})
		return err
	}
	free := func(on time.Time) bool {
		return slices.ContainsFunc(must[[]rental.TenantName](t, "free")(rental.FreeTenants(t.Context(), tx, on)), func(n rental.TenantName) bool { return n.ID == tid })
	}
	ok(t, "joins A on 1 March", join(h.a.id, day(2027, 3, 1)))
	if free(day(2027, 2, 5)) {
		t.Error("offered for another contract from 5 February, though joining A on 1 March")
	}
	wantRental(t, "joins C before A", join(h.c.id, day(2027, 2, 5)), rental.OccupantExists)

	today := day(2027, 2, 3)
	ok(t, "withdraw A", rental.Withdraw(t.Context(), tx, h.a.id, "occupants", day(2027, 3, 1), today))
	ok(t, "joins A on 5 February", join(h.a.id, day(2027, 2, 5)))
	occ := one1(t, tx, `SELECT id::text FROM contract_occupants WHERE tenant_id = $1`, tid)
	ok(t, "leaves A on 1 March", rental.EndOccupant(t.Context(), tx, h.a.id, occ, day(2027, 3, 1), ""))
	ok(t, "joins C on 1 March", join(h.c.id, day(2027, 3, 1)))
	wantRental(t, "A's end withdrawn while in C", inSavepoint(t, tx, func(sp pgx.Tx) error {
		return rental.Withdraw(t.Context(), sp, h.a.id, "occupants", day(2027, 3, 1), today)
	}), rental.OccupantExists)
	if n := count(t, tx, `SELECT count(*) FROM contract_occupants WHERE tenant_id = $1 AND daterange(valid_from, valid_to) @> '2027-03-10'::date`, tid); n != 1 {
		t.Errorf("in %d contracts on 10 March, want 1", n)
	}
	ok(t, "withdraw C", rental.Withdraw(t.Context(), tx, h.c.id, "occupants", day(2027, 3, 1), today))
	ok(t, "A's end withdrawn", rental.Withdraw(t.Context(), tx, h.a.id, "occupants", day(2027, 3, 1), today))
}
