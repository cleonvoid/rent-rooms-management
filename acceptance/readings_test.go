package acceptance

// SPEC-05 acceptance tests (C-05-001). Each test function belongs to the card that turns it green (PLAN-05 §1): 003 the
// migration and the database, 004 the list, months and usage from SQL fixtures, 005 the save, 006 the routes and pages.
// Database tests run as app with a landlord set, in a transaction rolled back at the end, except the races and the migration,
// which commit. Invented people and numbers only.
//
// Contract the pages and the route keep for these tests:
//   - GET /readings[?month=YYYY-MM]: the page carries data-month="YYYY-MM" (the month shown), one data-building="{id}" per
//     building when there are two or more, each row data-row="{contract id}" in the order shown, data-read-only on a read-only
//     row, each cell data-cell="{contract id} {kind}", and data-missing on a cell missing its new reading that can be saved.
//   - Home, after setup: data-readings-month="YYYY-MM" (the month /readings opens) and data-readings-missing="N", or "none"
//     when no contract needs readings that month.
//   - Contract and Room pages: each start reading data-start="{kind} {YYYY-MM}", ordered by kind then month.
//   - POST /readings: form fields contract, kind, month (YYYY-MM), version, edit_id, value, start, old_final, new_start, accept.
//     JSON {status, reason, field, version, edit_id, value, start, old_final, new_start, accepted_usage, previous, usage,
//     warnings}, warnings in readings.Problem names; 200 saved, 409 stale|read_only|locked, 422 with field, 404, 401.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/cleonvoid/rent-rooms-management/internal/billing"
	"github.com/cleonvoid/rent-rooms-management/internal/db"
	"github.com/cleonvoid/rent-rooms-management/internal/readings"
	"github.com/cleonvoid/rent-rooms-management/internal/rental"
	"github.com/cleonvoid/rent-rooms-management/internal/testdb"
)

// ---- fixtures ----

// at moves the server's clock to noon of a day in Asia/Ho_Chi_Minh. Call it after signing in.
func (s *server) at(y int, m time.Month, d int) {
	s.clock.mu.Lock()
	defer s.clock.mu.Unlock()
	s.clock.t = time.Date(y, m, d, 12, 0, 0, 0, billing.VN)
}

// meteredHouse does the setup (first period 2027-01, app) and a building with electricity metered_flat and water per_person
// from 2027-01; it returns the building and the water fee, for room rules that meter water.
func meteredHouse(t *testing.T, tx pgx.Tx, l testdb.Landlord) (b, water string) {
	t.Helper()
	setupRow(t, tx, l, "2027-01-01", "app")
	b = building(t, tx, l, "Nhà Ghi Số")
	rule(t, tx, l, b, fee(t, tx, l, b, "Điện", "electricity"), "", "metered_flat", vnd(3500), "2027-01-01", "")
	water = fee(t, tx, l, b, "Nước", "water")
	rule(t, tx, l, b, water, "", "per_person", vnd(60000), "2027-01-01", "")
	return b, water
}

func meterRow(t *testing.T, tx pgx.Tx, l testdb.Landlord, b, r, kind string) string {
	t.Helper()
	return insertID(t, tx, `INSERT INTO meters (landlord_id, building_id, room_id, kind) VALUES ($1, $2, $3, $4) RETURNING id`, l.ID, b, r, kind)
}

func startRow(t *testing.T, tx pgx.Tx, l testdb.Landlord, r, c, m string, value int64, readOn, period string) string {
	t.Helper()
	return insertID(t, tx, `INSERT INTO readings (landlord_id, room_id, contract_id, meter_id, type, value, read_on, period)
		VALUES ($1, $2, $3, $4, 'start', $5, $6::date, $7::date) RETURNING id`, l.ID, r, c, m, value, readOn, period)
}

// monthlyRow inserts a saved monthly reading (version 1) directly; nil is empty.
func monthlyRow(t *testing.T, tx pgx.Tx, l testdb.Landlord, r, c, m, period string, value, oldFinal, newStart, accepted *int64) string {
	t.Helper()
	return insertID(t, tx, `INSERT INTO readings (landlord_id, room_id, contract_id, meter_id, type, period, value, version, edit_id,
		read_on, old_final, new_start, accepted_usage)
		VALUES ($1, $2, $3, $4, 'monthly', $5::date, $6, 1, gen_random_uuid(), $5::date + 35, $7, $8, $9) RETURNING id`,
		l.ID, r, c, m, period, value, oldFinal, newStart, accepted)
}

func occupant(t *testing.T, tx pgx.Tx, l testdb.Landlord, c, name, from, to string) {
	t.Helper()
	fixture(t, tx, `INSERT INTO contract_occupants (landlord_id, contract_id, tenant_id, valid_from, valid_to, representative)
		VALUES ($1, $2, $3, $4::date, nullif($5, '')::date, true)`, l.ID, c, tenantRow(t, tx, l, name), from, to)
}

// cellRef is a contract on its own room with an electricity meter and that meter's start reading.
type cellRef struct{ room, contract, meter, start string }

// existingRoom lets a new room of b to an existing contract (moved in 2025-06-10) with an electricity start of 2027-01.
func existingRoom(t *testing.T, tx pgx.Tx, l testdb.Landlord, b, name string, start int64) cellRef {
	t.Helper()
	r := room(t, tx, l, b, name)
	m := meterRow(t, tx, l, b, r, "electricity")
	c := contractRow(t, tx, l, b, r, "2025-06-10", "", true)
	occupant(t, tx, l, c, "Người Thuê "+name, "2025-06-10", "")
	return cellRef{r, c, m, startRow(t, tx, l, r, c, m, start, "2027-01-01", "2027-01-01")}
}

// mon inserts c's electricity reading of a month.
func mon(t *testing.T, tx pgx.Tx, l testdb.Landlord, c cellRef, period string, value int64) string {
	t.Helper()
	return monthlyRow(t, tx, l, c.room, c.contract, c.meter, period, i64(value), nil, nil, nil)
}

func settleOn(t *testing.T, tx pgx.Tx, c string, on time.Time) {
	t.Helper()
	st := must[rental.DepositState](t, "deposit state")(rental.LoadDeposit(t.Context(), tx, c))
	must[string](t, "settle")(rental.Settle(t.Context(), tx, rental.Settlement{RequestID: newUUID(t, tx), ContractID: c, MoveOut: on,
		SeenHeld: st.Held, SeenLastEntry: st.LastEntryID}))
}

var (
	jan = month(2027, 1)
	feb = month(2027, 2)
	mar = month(2027, 3)
	apr = month(2027, 4)
)

func num(p *int64) string {
	if p == nil {
		return "empty"
	}
	return strconv.FormatInt(*p, 10)
}

func same(a, b *int64) bool { return num(a) == num(b) }

func cellIn(t *testing.T, list []readings.Row, contract, kind string) readings.Cell {
	t.Helper()
	for _, r := range list {
		for _, c := range r.Cells {
			if r.ContractID == contract && c.Kind == kind {
				return c
			}
		}
	}
	t.Fatalf("no %s cell for contract %s", kind, contract)
	return readings.Cell{}
}

func hasCell(list []readings.Row, contract, kind string) bool {
	for _, r := range list {
		for _, c := range r.Cells {
			if r.ContractID == contract && c.Kind == kind {
				return true
			}
		}
	}
	return false
}

func listOf(t *testing.T, tx pgx.Tx, m time.Time) []readings.Row {
	t.Helper()
	return must[[]readings.Row](t, "list "+m.Format("2006-01"))(readings.List(t.Context(), tx, m))
}

func contractIDs(list []readings.Row) []string {
	var ids []string
	for _, r := range list {
		ids = append(ids, r.ContractID)
	}
	return ids
}

func wantBill(t *testing.T, tx pgx.Tx, contract, kind string, m time.Time, usage int64, problem readings.Problem) readings.Bill {
	t.Helper()
	b := must[readings.Bill](t, "usage")(readings.Usage(t.Context(), tx, contract, kind, m))
	if b.Problem != problem || (problem == "" && b.Usage != usage) {
		t.Errorf("%s %s: usage %d problem %q, want %d %q", kind, m.Format("2006-01"), b.Usage, b.Problem, usage, problem)
	}
	return b
}

// edit is a save of c's cell by a device that last saw version v, typed on 2027-03-03.
func edit(c cellRef, kind string, m time.Time, v int, value *int64) readings.Edit {
	return readings.Edit{ContractID: c.contract, Kind: kind, Month: m, Version: v, EditID: newUUID(nil, nil), Value: value, Today: day(2027, 3, 3)}
}

func save(t *testing.T, tx pgx.Tx, e readings.Edit) readings.Result {
	t.Helper()
	r, err := readings.Save(t.Context(), tx, e)
	if err != nil {
		t.Fatalf("save %s %s v%d value %s: %v", e.Kind, e.Month.Format("2006-01"), e.Version, num(e.Value), err)
	}
	return r
}

func wantStatusOf(t *testing.T, r readings.Result, want readings.Status) {
	t.Helper()
	if r.Status != want {
		t.Fatalf("save: %s (%s), want %s", r.Status, r.Reason, want)
	}
}

func wantReadingsError(t *testing.T, what string, err error, reason, field string) {
	t.Helper()
	var re *readings.Error
	if !errors.As(err, &re) || re.Reason != reason || re.Field != field {
		t.Errorf("%s: got %v, want %s %s", what, err, reason, field)
	}
}

func logCount(t *testing.T, tx pgx.Tx, l testdb.Landlord, entity string) int {
	t.Helper()
	return count(t, tx, `SELECT count(*) FROM activity_log WHERE landlord_id = $1 AND entity = $2`, l.ID, entity)
}

// inOrder runs first in a transaction as app for l and keeps it open until second, in its own transaction, waits on a lock
// or finishes; then it ends first (commit, or rollback on error) and returns both errors (AC-10: both orders).
func inOrder(t *testing.T, env *testdb.Env, l testdb.Landlord, first, second func(pgx.Tx) error) (error, error) {
	t.Helper()
	ctx := t.Context()
	tx, err := env.App.Begin(ctx)
	if err != nil {
		t.Fatalf("blocked: begin: %v", err)
	}
	actAs(t, tx, l)
	firstErr := first(tx)
	pid, done := make(chan int, 1), make(chan error, 1)
	go func() {
		done <- db.InTx(ctx, env.App, l.ID, l.UserID, func(tx pgx.Tx) error {
			var p int
			if err := tx.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&p); err != nil {
				return err
			}
			pid <- p
			return second(tx)
		})
	}()
	end := func() {
		if firstErr == nil {
			if err := tx.Commit(ctx); err != nil {
				firstErr = err
			}
		} else {
			_ = tx.Rollback(ctx)
		}
	}
	var p int
	select {
	case p = <-pid:
	case err := <-done:
		end()
		return firstErr, err
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		select {
		case err := <-done: // second finished without waiting
			end()
			return firstErr, err
		default:
		}
		var waiting bool
		if err := env.Super.QueryRow(ctx, `SELECT coalesce(wait_event_type = 'Lock', false) FROM pg_stat_activity WHERE pid = $1`, p).Scan(&waiting); err == nil && waiting {
			break
		}
	}
	end()
	return firstErr, <-done
}

// lockReadings redefines reading_locked() in tx, as owner, to return true for ids; the rollback at the end of the test puts
// it back. Only on testdb.Solo (PLAN-05 §1).
func lockReadings(t *testing.T, tx pgx.Tx, l testdb.Landlord, ids ...string) {
	t.Helper()
	setRole(t, tx, "owner")
	fixture(t, tx, fmt.Sprintf(`CREATE OR REPLACE FUNCTION reading_locked(r uuid) RETURNS boolean LANGUAGE sql STABLE
		AS $$ SELECT r IN ('%s') $$`, strings.Join(ids, "','")))
	setRole(t, tx, "app")
	actAs(t, tx, l)
}

// ---- C-05-003: the migration and the database alone ----

// AC-15: migration 9 backfills period per landlord with a log entry each, keeps RLS forced, and its Down works only while
// migration 8 can hold the rows.
func TestMigration9(t *testing.T) {
	env := testdb.Throwaway(t)
	ctx := t.Context()
	ok(t, "migrate to 8", db.MigrateTo(ctx, env.Owner, 8))
	var first testdb.Landlord
	var firstContract, firstRoom, firstMeter string
	for i := range 2 {
		l := env.NewLandlord(t)
		committed(t, env, l, func(tx pgx.Tx) {
			setupRow(t, tx, l, "2027-01-01", "app")
			b := building(t, tx, l, "Nhà Chuyển")
			r1, r2 := room(t, tx, l, b, "P1"), room(t, tx, l, b, "P2")
			m1, m2 := meterRow(t, tx, l, b, r1, "electricity"), meterRow(t, tx, l, b, r2, "electricity")
			c1 := contractRow(t, tx, l, b, r1, "2025-06-10", "", true)
			c2 := contractRow(t, tx, l, b, r2, "2027-02-14", "", false)
			fixture(t, tx, `INSERT INTO readings (landlord_id, room_id, contract_id, meter_id, type, value, read_on)
				VALUES ($1, $2, $3, $4, 'start', 1250, '2027-01-01'), ($1, $5, $6, $7, 'start', 340, '2027-02-14')`, l.ID, r1, c1, m1, r2, c2, m2)
			if i == 0 {
				first, firstContract, firstRoom, firstMeter = l, c1, r1, m1
			}
		})
	}
	values := func() string {
		return one(t, env, `SELECT string_agg(id::text || ':' || value || ':' || read_on, ',' ORDER BY id) FROM readings`)
	}
	before := values()

	ok(t, "migrate to 9", db.MigrateTo(ctx, env.Owner, 9))
	if got := one(t, env, `SELECT count(*)::text FROM readings WHERE period IS DISTINCT FROM date_trunc('month', read_on)::date`); got != "0" {
		t.Errorf("%s start readings without the month of their read_on as period", got)
	}
	if got := values(); got != before {
		t.Errorf("values changed by the migration:\n%s\nwant\n%s", got, before)
	}
	if got := one(t, env, `SELECT count(*)::text FROM activity_log a JOIN readings r ON r.id = a.entity_id
		WHERE a.entity = 'readings' AND a.action = 'update' AND a.landlord_id = r.landlord_id AND a.user_id IS NULL`); got != "4" {
		t.Errorf("%s backfill log entries under the row's landlord, want 4", got)
	}
	forced := func() string {
		return one(t, env, `SELECT relforcerowsecurity::text FROM pg_class WHERE oid = 'readings'::regclass`)
	}
	if forced() != "true" {
		t.Error("RLS is not forced on readings after migration 9")
	}

	ok(t, "down to 8 with start readings only", db.MigrateTo(ctx, env.Owner, 8))
	if one(t, env, `SELECT count(*)::text FROM information_schema.columns WHERE table_name = 'readings' AND column_name = 'period'`) != "0" {
		t.Error("period still there after down")
	}
	if forced() != "true" || values() != before {
		t.Error("down lost the start readings or left RLS unforced")
	}
	ok(t, "up to 9 again", db.MigrateTo(ctx, env.Owner, 9))

	refused := func(what string) {
		t.Helper()
		snapshot := one(t, env, `SELECT string_agg(to_jsonb(r)::text, '|' ORDER BY id) FROM readings r`)
		if err := db.MigrateTo(ctx, env.Owner, 8); err == nil {
			t.Fatalf("down with %s: done, want refused", what)
		}
		if one(t, env, `SELECT max(version_id)::text FROM goose_db_version WHERE is_applied`) != "9" || forced() != "true" ||
			one(t, env, `SELECT string_agg(to_jsonb(r)::text, '|' ORDER BY id) FROM readings r`) != snapshot {
			t.Errorf("refused down with %s changed something", what)
		}
	}
	committed(t, env, first, func(tx pgx.Tx) { // a metering restart: a second start, no monthly row
		startRow(t, tx, first, firstRoom, firstContract, firstMeter, 1400, "2027-03-01", "2027-03-01")
	})
	refused("two starts for one contract and meter")
	if _, err := env.Super.Exec(ctx, `DELETE FROM readings WHERE period = '2027-03-01'`); err != nil {
		t.Fatalf("blocked: remove the second start: %v", err)
	}
	committed(t, env, first, func(tx pgx.Tx) {
		monthlyRow(t, tx, first, firstRoom, firstContract, firstMeter, "2027-01-01", i64(1300), nil, nil, nil)
	})
	refused("a monthly reading")
}

// AC-10, AC-12, FR-8, DEC-2: the trigger refuses writes to a cancelled or settled contract's readings and changes of what a
// reading is; the checks tie the new columns to monthly rows; one monthly row per cell.
func TestReadingTriggers(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	tx := settingsTx(t, env, l)
	ctx := t.Context()
	b, _ := meteredHouse(t, tx, l)
	p := existingRoom(t, tx, l, b, "P1", 1200)
	id := mon(t, tx, l, p, "2027-01-01", 1250)
	fixture(t, tx, `UPDATE readings SET value = 1260, version = 2, edit_id = gen_random_uuid() WHERE id = $1`, id)
	fixture(t, tx, `UPDATE readings SET value = NULL, version = 3 WHERE id = $1`, id) // cleared, kept (DEC-2)
	sqlRefused(t, tx, "23505", `INSERT INTO readings (landlord_id, room_id, contract_id, meter_id, type, period, value, version, edit_id, read_on)
		VALUES ($1, $2, $3, $4, 'monthly', '2027-01-01', 1, 1, gen_random_uuid(), '2027-02-03')`, l.ID, p.room, p.contract, p.meter)
	sqlRefused(t, tx, "23514", `INSERT INTO readings (landlord_id, room_id, contract_id, meter_id, type, period, value, version, edit_id, read_on)
		VALUES ($1, $2, $3, $4, 'monthly', '2027-02-15', 1, 1, gen_random_uuid(), '2027-02-03')`, l.ID, p.room, p.contract, p.meter)
	sqlRefused(t, tx, "23514", `INSERT INTO readings (landlord_id, room_id, contract_id, meter_id, type, period, value, version, edit_id, read_on)
		VALUES ($1, $2, $3, $4, 'monthly', '2027-02-01', 1, 0, gen_random_uuid(), '2027-02-03')`, l.ID, p.room, p.contract, p.meter)
	sqlRefused(t, tx, "23514", `INSERT INTO readings (landlord_id, room_id, contract_id, meter_id, type, period, value, version, edit_id, read_on)
		VALUES ($1, $2, $3, $4, 'monthly', '2027-02-01', 1, NULL, gen_random_uuid(), '2027-02-03')`, l.ID, p.room, p.contract, p.meter)
	sqlRefused(t, tx, "23514", `UPDATE readings SET old_final = 5 WHERE id = $1`, p.start)
	sqlRefused(t, tx, "P0001", `UPDATE readings SET read_on = '2027-01-02' WHERE id = $1`, p.start)
	sqlRefused(t, tx, "42501", `UPDATE readings SET period = '2027-02-01' WHERE id = $1`, id)
	sqlRefused(t, tx, "42501", `UPDATE readings SET type = 'start' WHERE id = $1`, id)

	q := existingRoom(t, tx, l, b, "P2", 800)
	ok(t, "cancel", rental.CancelContract(ctx, tx, q.contract, rental.CancelDuplicate))
	sqlRefused(t, tx, "P0001", `INSERT INTO readings (landlord_id, room_id, contract_id, meter_id, type, period, value, version, edit_id, read_on)
		VALUES ($1, $2, $3, $4, 'monthly', '2027-01-01', 900, 1, gen_random_uuid(), '2027-02-03')`, l.ID, q.room, q.contract, q.meter)
	sqlRefused(t, tx, "P0001", `UPDATE readings SET value = 801 WHERE id = $1`, q.start)

	r := existingRoom(t, tx, l, b, "P3", 500)
	settleOn(t, tx, r.contract, day(2027, 2, 10))
	sqlRefused(t, tx, "P0001", `INSERT INTO readings (landlord_id, room_id, contract_id, meter_id, type, period, value, version, edit_id, read_on)
		VALUES ($1, $2, $3, $4, 'monthly', '2027-01-01', 600, 1, gen_random_uuid(), '2027-02-03')`, l.ID, r.room, r.contract, r.meter)
	sqlRefused(t, tx, "P0001", `UPDATE readings SET value = 501 WHERE id = $1`, r.start)
}

// AC-17: a monthly reading on another room's meter of the same landlord fails on the foreign key.
func TestReadingForeignMeter(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	tx := settingsTx(t, env, l)
	b, _ := meteredHouse(t, tx, l)
	p, q := existingRoom(t, tx, l, b, "P1", 1200), existingRoom(t, tx, l, b, "P2", 800)
	sqlRefused(t, tx, "23503", `INSERT INTO readings (landlord_id, room_id, contract_id, meter_id, type, period, value, version, edit_id, read_on)
		VALUES ($1, $2, $3, $4, 'monthly', '2027-01-01', 1300, 1, gen_random_uuid(), '2027-02-03')`, l.ID, q.room, q.contract, p.meter)
}

// ---- C-05-004: list, months and usage, from SQL fixtures ----

// AC-1: which contracts and cells a month lists, the representative on the month's last covered day, and the order.
func TestReadingsList(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	tx := settingsTx(t, env, l)
	ctx := t.Context()
	b, water := meteredHouse(t, tx, l)

	old := existingRoom(t, tx, l, b, "P1", 1200)
	fixture(t, tx, `UPDATE contract_occupants SET valid_to = '2027-01-20' WHERE contract_id = $1`, old.contract)
	occupant(t, tx, l, old.contract, "Người Đại Diện Mới", "2027-01-20", "")
	rule(t, tx, l, b, water, old.room, "metered_flat", vnd(18000), "2027-01-01", "") // P1 meters its water
	oldWater := meterRow(t, tx, l, b, old.room, "water")
	startRow(t, tx, l, old.room, old.contract, oldWater, 300, "2027-01-01", "2027-01-01")

	p2 := room(t, tx, l, b, "P2")
	m2 := meterRow(t, tx, l, b, p2, "electricity")
	moving := contractRow(t, tx, l, b, p2, "2027-01-15", "", false)
	occupant(t, tx, l, moving, "Người Dọn Đến", "2027-01-15", "")
	startRow(t, tx, l, p2, moving, m2, 500, "2027-01-15", "2027-01-01")

	settled := existingRoom(t, tx, l, b, "P3", 700)
	settleOn(t, tx, settled.contract, day(2027, 1, 15))
	cancelled := existingRoom(t, tx, l, b, "P4", 900)
	ok(t, "cancel", rental.CancelContract(ctx, tx, cancelled.contract, rental.CancelDuplicate))
	flat := building(t, tx, l, "Nhà Khoán")
	k1 := room(t, tx, l, flat, "K1")
	rule(t, tx, l, flat, fee(t, tx, l, flat, "Nước", "water"), "", "per_room", vnd(100000), "2027-01-01", "")
	flatContract := contractRow(t, tx, l, flat, k1, "2025-06-10", "", true)

	list := listOf(t, tx, jan)
	if got, want := contractIDs(list), []string{old.contract, moving}; !slices.Equal(got, want) {
		t.Errorf("01/2027 lists %q, want P1 then P2 (all missing, by room name); not settled %s, cancelled %s or flat %s",
			got, settled.contract, cancelled.contract, flatContract)
	}
	if hasCell(list, moving, "water") || !hasCell(list, old.contract, "water") {
		t.Error("water cells: want P1's own metered water and none for P2's per_person water")
	}
	if c := cellIn(t, list, moving, "electricity"); !c.NeedsStart || !same(c.Previous, i64(500)) || !c.Missing {
		t.Errorf("P2 starts from its move-in reading: needs start %v, previous %s, missing %v", c.NeedsStart, num(c.Previous), c.Missing)
	}
	if c := cellIn(t, list, old.contract, "electricity"); !same(c.Previous, i64(1200)) {
		t.Errorf("P1 previous %s, want its start 1200", num(c.Previous))
	}
	if list[0].Representative != "Người Đại Diện Mới" {
		t.Errorf("P1 representative %q, want the one on 31/01", list[0].Representative)
	}

	mon(t, tx, l, old, "2027-01-01", 1250)
	monthlyRow(t, tx, l, old.room, old.contract, oldWater, "2027-01-01", i64(310), nil, nil, nil)
	if got, want := contractIDs(listOf(t, tx, jan)), []string{moving, old.contract}; !slices.Equal(got, want) {
		t.Errorf("with P1 complete: %q, want P2 (missing) first", got)
	}
	_, err := readings.List(ctx, tx, month(2026, 12))
	wantReadingsError(t, "12/2026", err, readings.NotFound, "")
}

// AC-2: the range of months and which one opens, read-only cells not counting, and a first period still ahead.
func TestReadingsMonth(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	tx := settingsTx(t, env, l)
	ctx := t.Context()
	months := func(today time.Time) readings.Range {
		t.Helper()
		r, ok, err := readings.Months(ctx, tx, today)
		if err != nil || !ok {
			t.Fatalf("months on %s: ok %v, %v", today.Format(time.DateOnly), ok, err)
		}
		return r
	}
	want := func(r readings.Range, first, last, open time.Time) {
		t.Helper()
		if !r.First.Equal(first) || !r.Last.Equal(last) || !r.Open.Equal(open) {
			t.Errorf("range %s to %s opening %s, want %s to %s opening %s", r.First.Format("2006-01"), r.Last.Format("2006-01"),
				r.Open.Format("2006-01"), first.Format("2006-01"), last.Format("2006-01"), open.Format("2006-01"))
		}
	}
	if _, ok, err := readings.Months(ctx, tx, day(2027, 2, 3)); ok || err != nil {
		t.Errorf("before setup: ok %v, %v; want not ok", ok, err)
	}
	b, _ := meteredHouse(t, tx, l)
	want(months(day(2026, 12, 10)), jan, jan, jan) // first period next month

	p := existingRoom(t, tx, l, b, "P1", 1200)
	want(months(day(2027, 2, 3)), jan, feb, jan)
	mon(t, tx, l, p, "2027-01-01", 1250)
	want(months(day(2027, 2, 3)), jan, feb, feb)

	q := existingRoom(t, tx, l, b, "P2", 800)
	want(months(day(2027, 2, 3)), jan, feb, jan)
	settleOn(t, tx, q.contract, day(2027, 2, 10))
	want(months(day(2027, 2, 11)), jan, feb, feb) // Jan of P2 is read only now
	list := listOf(t, tx, jan)
	for _, r := range list {
		if r.ContractID == q.contract && (r.ReadOnly != readings.ReadOnly || cellIn(t, list, q.contract, "electricity").Missing) {
			t.Errorf("P2 in 01/2027: read only %q, missing %v; want read only, not missing", r.ReadOnly, cellIn(t, list, q.contract, "electricity").Missing)
		}
	}
	if !slices.Contains(contractIDs(list), q.contract) {
		t.Error("P2, settled after 01/2027, is not listed in 01/2027")
	}
}

// AC-4: the warnings from stored rows, and whether a stored acceptance still matches the usage.
func TestReadingWarnings(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	tx := settingsTx(t, env, l)
	b, _ := meteredHouse(t, tx, l)
	warns := func(m time.Time, c cellRef) []readings.Problem {
		t.Helper()
		return cellIn(t, listOf(t, tx, m), c.contract, "electricity").Warnings
	}

	a := existingRoom(t, tx, l, b, "P1", 1000)
	aJan := mon(t, tx, l, a, "2027-01-01", 1050)
	aFeb := mon(t, tx, l, a, "2027-02-01", 1170)
	if w := warns(feb, a); !slices.Contains(w, readings.HighUnaccepted) {
		t.Errorf("usage 120 after 50: warnings %q, want high", w)
	}
	fixture(t, tx, `UPDATE readings SET accepted_usage = 120 WHERE id = $1`, aFeb)
	if w := warns(feb, a); len(w) != 0 {
		t.Errorf("accepted 120: warnings %q, want none", w)
	}
	fixture(t, tx, `UPDATE readings SET value = 1171 WHERE id = $1`, aFeb)
	if w := warns(feb, a); !slices.Contains(w, readings.HighUnaccepted) {
		t.Errorf("usage 121 with 120 accepted: warnings %q, want high back", w)
	}
	fixture(t, tx, `UPDATE readings SET value = 1170 WHERE id = $1`, aFeb)
	fixture(t, tx, `UPDATE readings SET value = 1040 WHERE id = $1`, aJan) // M−1 changed: M's usage becomes 130
	if w := warns(feb, a); !slices.Contains(w, readings.HighUnaccepted) {
		t.Errorf("usage 130 with 120 accepted: warnings %q, want high back", w)
	}

	below := existingRoom(t, tx, l, b, "P2", 1200)
	mon(t, tx, l, below, "2027-01-01", 1150)
	if w := warns(jan, below); !slices.Contains(w, readings.BelowPrevious) {
		t.Errorf("1150 under 1200: warnings %q, want below_previous", w)
	}

	zero := existingRoom(t, tx, l, b, "P3", 1000)
	mon(t, tx, l, zero, "2027-01-01", 1000)
	mon(t, tx, l, zero, "2027-02-01", 1500)
	if w := warns(feb, zero); slices.Contains(w, readings.HighUnaccepted) {
		t.Errorf("after a month of 0: warnings %q, want no high", w)
	}

	chain := existingRoom(t, tx, l, b, "P4", 1000)
	mon(t, tx, l, chain, "2027-01-01", 1050) // 50
	mon(t, tx, l, chain, "2027-02-01", 1170) // 120, high, not accepted
	mon(t, tx, l, chain, "2027-03-01", 1420) // 250 > 2 × 120
	if w := warns(mar, chain); !slices.Contains(w, readings.HighUnaccepted) {
		t.Errorf("after a month whose own high is unaccepted: warnings %q, want high still checked", w)
	}
}

// AC-5: usage across a meter replacement from stored rows, a half-entered one, an end below its start, and the next month.
func TestMeterReplacementUsage(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	tx := settingsTx(t, env, l)
	b, _ := meteredHouse(t, tx, l)
	swap := func(name string, newValue int64, oldFinal, newStart *int64) cellRef {
		c := existingRoom(t, tx, l, b, name, 1100)
		mon(t, tx, l, c, "2027-01-01", 1200)
		monthlyRow(t, tx, l, c.room, c.contract, c.meter, "2027-02-01", i64(newValue), oldFinal, newStart, nil)
		return c
	}
	lower := swap("P1", 40, i64(1260), i64(5))
	wantBill(t, tx, lower.contract, "electricity", feb, 95, "")
	higher := swap("P2", 1350, i64(1260), i64(1300))
	wantBill(t, tx, higher.contract, "electricity", feb, 110, "")
	half := swap("P3", 1350, nil, i64(1300))
	wantBill(t, tx, half.contract, "electricity", feb, 0, readings.ReplacementIncomplete)
	finalBelow := swap("P4", 40, i64(1100), i64(5))
	wantBill(t, tx, finalBelow.contract, "electricity", feb, 0, readings.BelowPrevious)
	newBelow := swap("P5", 40, i64(1260), i64(50))
	wantBill(t, tx, newBelow.contract, "electricity", feb, 0, readings.BelowPrevious)

	mon(t, tx, l, lower, "2027-03-01", 50)
	if bill := wantBill(t, tx, lower.contract, "electricity", mar, 10, ""); !same(bill.Previous, i64(40)) {
		t.Errorf("03/2027 previous %s, want the new meter's 40", num(bill.Previous))
	}
}

// AC-6: metering that starts or resumes asks a start, and no usage spans a month that wasn't metered.
func TestMeterRestart(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	tx := settingsTx(t, env, l)
	b, water := meteredHouse(t, tx, l)
	p := existingRoom(t, tx, l, b, "P1", 1000)
	rule(t, tx, l, b, water, p.room, "metered_flat", vnd(18000), "2027-02-01", "2027-03-01")
	rule(t, tx, l, b, water, p.room, "metered_flat", vnd(18000), "2027-04-01", "")

	wantBill(t, tx, p.contract, "water", jan, 0, readings.NotMetered)
	if c := cellIn(t, listOf(t, tx, feb), p.contract, "water"); !c.NeedsStart || c.Previous != nil {
		t.Errorf("02/2027 water: needs start %v, previous %s; want a start asked, no earlier previous", c.NeedsStart, num(c.Previous))
	}
	wantBill(t, tx, p.contract, "water", feb, 0, readings.StartMissing)
	mw := meterRow(t, tx, l, b, p.room, "water")
	startRow(t, tx, l, p.room, p.contract, mw, 300, "2027-02-01", "2027-02-01")
	monthlyRow(t, tx, l, p.room, p.contract, mw, "2027-02-01", i64(310), nil, nil, nil)
	wantBill(t, tx, p.contract, "water", feb, 10, "")

	if hasCell(listOf(t, tx, mar), p.contract, "water") {
		t.Error("03/2027 lists water, which isn't metered that month")
	}
	wantBill(t, tx, p.contract, "water", mar, 0, readings.NotMetered)
	if c := cellIn(t, listOf(t, tx, apr), p.contract, "water"); !c.NeedsStart || c.Previous != nil {
		t.Errorf("04/2027 water: needs start %v, previous %s; want a new start, nothing from 02/2027", c.NeedsStart, num(c.Previous))
	}
	wantBill(t, tx, p.contract, "water", apr, 0, readings.StartMissing)

	// A metered rule added for a contract's first month after the contract was made.
	q := room(t, tx, l, b, "P2")
	qm := meterRow(t, tx, l, b, q, "electricity")
	qc := contractRow(t, tx, l, b, q, "2027-02-10", "", false)
	startRow(t, tx, l, q, qc, qm, 50, "2027-02-10", "2027-02-01")
	rule(t, tx, l, b, water, q, "metered_flat", vnd(18000), "2027-02-01", "")
	if c := cellIn(t, listOf(t, tx, feb), qc, "water"); !c.NeedsStart {
		t.Error("P2's water metered from its first month: no start asked")
	}
	wantBill(t, tx, qc, "water", feb, 0, readings.StartMissing)
}

// AC-7: a missing month shows the latest earlier reading with its month and stops the next bill; a first month never does.
func TestPreviousMissing(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	tx := settingsTx(t, env, l)
	b, _ := meteredHouse(t, tx, l)
	p := existingRoom(t, tx, l, b, "P1", 1000)
	mon(t, tx, l, p, "2027-01-01", 1100)
	mon(t, tx, l, p, "2027-03-01", 1300)
	c := cellIn(t, listOf(t, tx, mar), p.contract, "electricity")
	if !same(c.Previous, i64(1100)) || !c.PreviousMonth.Equal(jan) || !slices.Contains(c.Warnings, readings.PreviousMissing) {
		t.Errorf("03/2027: previous %s of %s, warnings %q; want 1100 of 2027-01, previous_missing", num(c.Previous),
			c.PreviousMonth.Format("2006-01"), c.Warnings)
	}
	wantBill(t, tx, p.contract, "electricity", mar, 0, readings.PreviousMissing)
	wantBill(t, tx, p.contract, "electricity", jan, 100, "")
}

// AC-13: the row 6 function gives every FR-13 problem, and a clean usage across a replacement and a restart.
func TestUsageProblems(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	tx := settingsTx(t, env, l)
	ctx := t.Context()
	b, water := meteredHouse(t, tx, l)

	clean := existingRoom(t, tx, l, b, "P1", 1000)
	mon(t, tx, l, clean, "2027-01-01", 1050)
	cancelled := existingRoom(t, tx, l, b, "P2", 1000)
	mon(t, tx, l, cancelled, "2027-01-01", 1050)
	ok(t, "cancel", rental.CancelContract(ctx, tx, cancelled.contract, rental.CancelDuplicate))
	empty := existingRoom(t, tx, l, b, "P3", 1000)
	gap := existingRoom(t, tx, l, b, "P4", 1000)
	mon(t, tx, l, gap, "2027-01-01", 1050)
	mon(t, tx, l, gap, "2027-03-01", 1100)
	below := existingRoom(t, tx, l, b, "P5", 1000)
	mon(t, tx, l, below, "2027-01-01", 900)
	half := existingRoom(t, tx, l, b, "P6", 1000)
	monthlyRow(t, tx, l, half.room, half.contract, half.meter, "2027-01-01", i64(40), i64(1060), nil, nil)
	swapped := existingRoom(t, tx, l, b, "P7", 1000)
	monthlyRow(t, tx, l, swapped.room, swapped.contract, swapped.meter, "2027-01-01", i64(40), i64(1060), i64(5), nil)
	high := existingRoom(t, tx, l, b, "P8", 1000)
	mon(t, tx, l, high, "2027-01-01", 1050)
	mon(t, tx, l, high, "2027-02-01", 1170)
	accepted := existingRoom(t, tx, l, b, "P9", 1000)
	mon(t, tx, l, accepted, "2027-01-01", 1050)
	monthlyRow(t, tx, l, accepted.room, accepted.contract, accepted.meter, "2027-02-01", i64(1170), nil, nil, i64(120))
	restart := existingRoom(t, tx, l, b, "P10", 1000)
	rule(t, tx, l, b, water, restart.room, "metered_flat", vnd(18000), "2027-02-01", "")
	mw := meterRow(t, tx, l, b, restart.room, "water")
	startRow(t, tx, l, restart.room, restart.contract, mw, 300, "2027-02-01", "2027-02-01")
	monthlyRow(t, tx, l, restart.room, restart.contract, mw, "2027-02-01", i64(330), nil, nil, nil)
	noStart := existingRoom(t, tx, l, b, "P11", 1000)
	rule(t, tx, l, b, water, noStart.room, "metered_flat", vnd(18000), "2027-02-01", "")

	for _, c := range []struct {
		name, contract, kind string
		month                time.Time
		usage                int64
		problem              readings.Problem
	}{
		{"clean", clean.contract, "electricity", jan, 50, ""},
		{"not metered", clean.contract, "water", jan, 0, readings.NotMetered},
		{"read only", cancelled.contract, "electricity", jan, 0, readings.ReadOnly},
		{"missing", empty.contract, "electricity", jan, 0, readings.Missing},
		{"start missing", noStart.contract, "water", feb, 0, readings.StartMissing},
		{"previous missing", gap.contract, "electricity", mar, 0, readings.PreviousMissing},
		{"below previous", below.contract, "electricity", jan, 0, readings.BelowPrevious},
		{"replacement incomplete", half.contract, "electricity", jan, 0, readings.ReplacementIncomplete},
		{"replacement", swapped.contract, "electricity", jan, 95, ""},
		{"high unaccepted", high.contract, "electricity", feb, 0, readings.HighUnaccepted},
		{"high accepted", accepted.contract, "electricity", feb, 120, ""},
		{"restart", restart.contract, "water", feb, 30, ""},
	} {
		t.Run(c.name, func(t *testing.T) { wantBill(t, tx, c.contract, c.kind, c.month, c.usage, c.problem) })
	}
}

// ---- C-05-005: the save ----

// AC-3, AC-4: insert, clear, a late first save; values out of range; accepting a high usage and losing it on a new reading.
func TestSaveReading(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	tx := settingsTx(t, env, l)
	b, _ := meteredHouse(t, tx, l)
	p := existingRoom(t, tx, l, b, "P1", 1100)
	mon(t, tx, l, p, "2027-01-01", 1200)
	logs := logCount(t, tx, l, "readings")

	late := edit(p, "electricity", feb, 0, i64(1250))
	r := save(t, tx, late)
	wantStatusOf(t, r, readings.Saved)
	if r.Cell.Version != 1 || !same(r.Cell.Value, i64(1250)) || !same(r.Cell.Usage, i64(50)) || r.Cell.EditID != late.EditID {
		t.Errorf("saved: version %d value %s usage %s, want 1, 1250, 50", r.Cell.Version, num(r.Cell.Value), num(r.Cell.Usage))
	}
	if n := logCount(t, tx, l, "readings"); n != logs+1 {
		t.Errorf("%d log entries for the save, want 1", n-logs)
	}
	if got := rows(t, tx, `SELECT period::text || ' ' || read_on::text FROM readings WHERE contract_id = $1 AND type = 'monthly' AND period = '2027-02-01'`,
		p.contract); !slices.Equal(got, []string{"2027-02-01 2027-03-03"}) {
		t.Errorf("stored period and read_on %q, want 2027-02-01 and the day of the save", got)
	}

	r = save(t, tx, edit(p, "electricity", feb, 1, nil))
	wantStatusOf(t, r, readings.Saved)
	if r.Cell.Version != 2 || r.Cell.Value != nil || !r.Cell.Missing {
		t.Errorf("cleared: version %d value %s missing %v, want 2, empty, missing", r.Cell.Version, num(r.Cell.Value), r.Cell.Missing)
	}
	if n := logCount(t, tx, l, "readings"); n != logs+2 {
		t.Errorf("%d log entries after the clear, want 2", n-logs)
	}
	late.EditID = newUUID(t, tx)
	r = save(t, tx, late)
	wantStatusOf(t, r, readings.Stale)
	if r.Cell.Version != 2 || r.Cell.Value != nil {
		t.Errorf("late first save: current version %d value %s, want 2, empty", r.Cell.Version, num(r.Cell.Value))
	}
	if n := logCount(t, tx, l, "readings"); n != logs+2 {
		t.Errorf("the late save wrote %d log entries", n-logs-2)
	}
	for _, v := range []int64{-3, 100_000_001} {
		_, err := readings.Save(t.Context(), tx, edit(p, "electricity", feb, 2, i64(v)))
		wantReadingsError(t, fmt.Sprintf("value %d", v), err, readings.InvalidInput, "value")
	}

	q := existingRoom(t, tx, l, b, "P2", 1000)
	mon(t, tx, l, q, "2027-01-01", 1050)
	r = save(t, tx, edit(q, "electricity", feb, 0, i64(1170)))
	if !slices.Contains(r.Cell.Warnings, readings.HighUnaccepted) || !same(r.Cell.Usage, i64(120)) {
		t.Errorf("usage %s warnings %q, want 120 and high", num(r.Cell.Usage), r.Cell.Warnings)
	}
	wrong := edit(q, "electricity", feb, 1, i64(1170))
	wrong.Accept = i64(119)
	_, err := readings.Save(t.Context(), tx, wrong)
	wantReadingsError(t, "accepting 119 for a usage of 120", err, readings.InvalidInput, "accept")
	accept := edit(q, "electricity", feb, 1, i64(1170))
	accept.Accept = i64(120)
	r = save(t, tx, accept)
	if r.Status != readings.Saved || !same(r.Cell.AcceptedUsage, i64(120)) || len(r.Cell.Warnings) != 0 {
		t.Errorf("accepted: %s, accepted usage %s, warnings %q; want saved, 120, none", r.Status, num(r.Cell.AcceptedUsage), r.Cell.Warnings)
	}
	r = save(t, tx, edit(q, "electricity", feb, 2, i64(1171)))
	if r.Cell.AcceptedUsage != nil || !slices.Contains(r.Cell.Warnings, readings.HighUnaccepted) {
		t.Errorf("new reading after accepting: accepted usage %s, warnings %q; want cleared and high back", num(r.Cell.AcceptedUsage), r.Cell.Warnings)
	}
}

// AC-8, FR-6: a start typo corrected with the cell, its read_on kept, one log entry per row changed; a start asked for a
// restart is created with its meter, dated day 1.
func TestStartCorrection(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	tx := settingsTx(t, env, l)
	b, water := meteredHouse(t, tx, l)
	p := existingRoom(t, tx, l, b, "P1", 1250)
	logs := logCount(t, tx, l, "readings")

	first := edit(p, "electricity", jan, 0, i64(1300))
	first.Start, first.Today = i64(1250), day(2027, 2, 3)
	if r := save(t, tx, first); r.Status != readings.Saved || !same(r.Cell.Usage, i64(50)) {
		t.Fatalf("first save: %s usage %s, want saved 50", r.Status, num(r.Cell.Usage))
	}
	if n := logCount(t, tx, l, "readings"); n != logs+1 {
		t.Errorf("%d log entries, want 1: the start didn't change", n-logs)
	}
	fix := edit(p, "electricity", jan, 1, i64(1300))
	fix.Start, fix.Today = i64(1205), day(2027, 2, 3)
	r := save(t, tx, fix)
	if r.Status != readings.Saved || r.Cell.Version != 2 || !same(r.Cell.Usage, i64(95)) || !same(r.Cell.Start, i64(1205)) {
		t.Errorf("corrected: %s version %d usage %s start %s, want saved, 2, 95, 1205", r.Status, r.Cell.Version, num(r.Cell.Usage), num(r.Cell.Start))
	}
	if n := logCount(t, tx, l, "readings"); n != logs+3 {
		t.Errorf("%d log entries for the correction, want 2 (start and monthly row)", n-logs-1)
	}
	if got := rows(t, tx, `SELECT value || ' ' || read_on FROM readings WHERE id = $1`, p.start); !slices.Equal(got, []string{"1205 2027-01-01"}) {
		t.Errorf("start row %q, want 1205 read on 2027-01-01", got)
	}

	rule(t, tx, l, b, water, p.room, "metered_flat", vnd(18000), "2027-02-01", "")
	restart := edit(p, "water", feb, 0, i64(310))
	restart.Start = i64(300)
	if r := save(t, tx, restart); r.Status != readings.Saved || !same(r.Cell.Usage, i64(10)) {
		t.Errorf("restart: %s usage %s, want saved 10", r.Status, num(r.Cell.Usage))
	}
	if got := rows(t, tx, `SELECT r.value || ' ' || r.read_on || ' ' || r.period FROM readings r JOIN meters m ON m.id = r.meter_id
		WHERE r.contract_id = $1 AND m.kind = 'water' AND r.type = 'start'`, p.contract); !slices.Equal(got, []string{"300 2027-02-01 2027-02-01"}) {
		t.Errorf("restart start %q, want 300 dated 2027-02-01", got)
	}
}

// AC-9 (database): a repeat after a lost response, the same edit id with another value, and an older edit arriving last.
func TestSaveRetries(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	tx := settingsTx(t, env, l)
	b, _ := meteredHouse(t, tx, l)
	p := existingRoom(t, tx, l, b, "P1", 1100)
	mon(t, tx, l, p, "2027-01-01", 1200)

	e := edit(p, "electricity", feb, 0, i64(1250))
	wantStatusOf(t, save(t, tx, e), readings.Saved)
	logs := logCount(t, tx, l, "readings")
	r := save(t, tx, e)
	if r.Status != readings.Saved || r.Cell.Version != 1 || r.Cell.EditID != e.EditID {
		t.Errorf("repeat: %s version %d, want saved, still 1", r.Status, r.Cell.Version)
	}
	if n := logCount(t, tx, l, "readings"); n != logs {
		t.Errorf("the repeat wrote %d log entries", n-logs)
	}
	other := e
	other.Value = i64(1251)
	r = save(t, tx, other)
	if r.Status != readings.Stale || !same(r.Cell.Value, i64(1250)) || r.Cell.Version != 1 || r.Cell.EditID != e.EditID {
		t.Errorf("same edit id, other value: %s value %s version %d, want stale with 1250, 1 and its edit id", r.Status, num(r.Cell.Value), r.Cell.Version)
	}

	q := existingRoom(t, tx, l, b, "P2", 1100)
	mon(t, tx, l, q, "2027-01-01", 1200)
	older, newer := edit(q, "electricity", feb, 0, i64(1250)), edit(q, "electricity", feb, 0, i64(1280))
	wantStatusOf(t, save(t, tx, newer), readings.Saved)
	r = save(t, tx, older)
	if r.Status != readings.Stale || !same(r.Cell.Value, i64(1280)) {
		t.Errorf("1250 arriving after 1280: %s value %s, want stale, 1280 kept", r.Status, num(r.Cell.Value))
	}
}

// raceFixture commits a fresh landlord with P1 (start 1100, 01/2027 1200) and returns it.
func raceFixture(t *testing.T, env *testdb.Env) (testdb.Landlord, cellRef) {
	t.Helper()
	l := env.NewLandlord(t)
	var p cellRef
	committed(t, env, l, func(tx pgx.Tx) {
		b, _ := meteredHouse(t, tx, l)
		p = existingRoom(t, tx, l, b, "P1", 1100)
		mon(t, tx, l, p, "2027-01-01", 1200)
	})
	return l, p
}

// AC-9: two first saves of one cell at once make one row; the loser is stale with the winner's values.
func TestFirstSaveRace(t *testing.T) {
	env := testdb.Open(t)
	l, p := raceFixture(t, env)
	edits := []readings.Edit{edit(p, "electricity", feb, 0, i64(1250)), edit(p, "electricity", feb, 0, i64(1280))}
	results := make([]readings.Result, 2)
	errs := race(t, env, l, func(tx pgx.Tx) (err error) {
		results[0], err = readings.Save(t.Context(), tx, edits[0])
		return err
	}, func(tx pgx.Tx) (err error) {
		results[1], err = readings.Save(t.Context(), tx, edits[1])
		return err
	})
	if wins(errs) != 2 {
		t.Fatalf("errors %v, want none", errs)
	}
	statuses := []readings.Status{results[0].Status, results[1].Status}
	slices.Sort(statuses)
	if !slices.Equal(statuses, []readings.Status{readings.Saved, readings.Stale}) {
		t.Fatalf("outcomes %q, want one saved and one stale", statuses)
	}
	winner, loser := results[0], results[1]
	if loser.Status == readings.Saved {
		winner, loser = loser, winner
	}
	if !same(loser.Cell.Value, winner.Cell.Value) || loser.Cell.EditID != winner.Cell.EditID {
		t.Errorf("the loser sees %s, want the winner's %s", num(loser.Cell.Value), num(winner.Cell.Value))
	}
	if n := readOne[int](t, env, l, `SELECT count(*)::int FROM readings WHERE contract_id = $1 AND type = 'monthly' AND period = '2027-02-01'`, p.contract); n != 1 {
		t.Errorf("%d monthly rows, want 1", n)
	}
}

func saveIn(t *testing.T, res *readings.Result, e readings.Edit) func(pgx.Tx) error {
	return func(tx pgx.Tx) (err error) {
		*res, err = readings.Save(t.Context(), tx, e)
		return err
	}
}

// AC-10: a save and a cancel, either first; the second sees the first.
func TestSaveCancelRace(t *testing.T) {
	env := testdb.Open(t)
	cancel := func(c string) func(pgx.Tx) error {
		return func(tx pgx.Tx) error { return rental.CancelContract(t.Context(), tx, c, rental.CancelDuplicate) }
	}
	t.Run("save first", func(t *testing.T) {
		l, p := raceFixture(t, env)
		var res readings.Result
		e1, e2 := inOrder(t, env, l, saveIn(t, &res, edit(p, "electricity", feb, 0, i64(1250))), cancel(p.contract))
		if e1 != nil || e2 != nil || res.Status != readings.Saved {
			t.Fatalf("save %v (%s), cancel %v; want both done", e1, res.Status, e2)
		}
		res = readings.Result{}
		committed(t, env, l, func(tx pgx.Tx) { res = save(t, tx, edit(p, "electricity", feb, 1, i64(1260))) })
		wantStatusOf(t, res, readings.ReadOnlyCell)
	})
	t.Run("cancel first", func(t *testing.T) {
		l, p := raceFixture(t, env)
		var res readings.Result
		e1, e2 := inOrder(t, env, l, cancel(p.contract), saveIn(t, &res, edit(p, "electricity", feb, 0, i64(1250))))
		if e1 != nil || e2 != nil || res.Status != readings.ReadOnlyCell {
			t.Errorf("cancel %v, save %v (%s); want the save read only", e1, e2, res.Status)
		}
		if n := readOne[int](t, env, l, `SELECT count(*)::int FROM readings WHERE contract_id = $1 AND type = 'monthly' AND period = '2027-02-01'`, p.contract); n != 0 {
			t.Errorf("%d monthly rows after a cancel, want 0", n)
		}
	})
}

// AC-10: a save and a paper settlement, either first.
func TestSaveSettleRace(t *testing.T) {
	env := testdb.Open(t)
	settle := func(c string) func(pgx.Tx) error {
		return func(tx pgx.Tx) error {
			st, err := rental.LoadDeposit(t.Context(), tx, c)
			if err != nil {
				return err
			}
			_, err = rental.Settle(t.Context(), tx, rental.Settlement{RequestID: newUUID(t, tx), ContractID: c, MoveOut: day(2027, 2, 10),
				SeenHeld: st.Held, SeenLastEntry: st.LastEntryID})
			return err
		}
	}
	t.Run("save first", func(t *testing.T) {
		l, p := raceFixture(t, env)
		var res readings.Result
		e1, e2 := inOrder(t, env, l, saveIn(t, &res, edit(p, "electricity", feb, 0, i64(1250))), settle(p.contract))
		if e1 != nil || e2 != nil || res.Status != readings.Saved {
			t.Errorf("save %v (%s), settle %v; want both done", e1, res.Status, e2)
		}
	})
	t.Run("settle first", func(t *testing.T) {
		l, p := raceFixture(t, env)
		var res readings.Result
		e1, e2 := inOrder(t, env, l, settle(p.contract), saveIn(t, &res, edit(p, "electricity", feb, 0, i64(1250))))
		if e1 != nil || e2 != nil || res.Status != readings.ReadOnlyCell {
			t.Errorf("settle %v, save %v (%s); want the save read only", e1, e2, res.Status)
		}
	})
}

// AC-10: a save and a contract delete, either first: a saved monthly reading blocks the delete; a deleted contract is gone.
func TestSaveDeleteRace(t *testing.T) {
	env := testdb.Open(t)
	fresh := func(t *testing.T) (testdb.Landlord, cellRef) { // no monthly reading, so the contract can be deleted
		l := env.NewLandlord(t)
		var p cellRef
		committed(t, env, l, func(tx pgx.Tx) {
			b, _ := meteredHouse(t, tx, l)
			p = existingRoom(t, tx, l, b, "P1", 1100)
		})
		return l, p
	}
	janEdit := func(p cellRef) readings.Edit {
		e := edit(p, "electricity", jan, 0, i64(1250))
		e.Start = i64(1100)
		return e
	}
	del := func(c string) func(pgx.Tx) error {
		return func(tx pgx.Tx) error { return rental.DeleteContract(t.Context(), tx, c) }
	}
	t.Run("save first", func(t *testing.T) {
		l, p := fresh(t)
		var res readings.Result
		e1, e2 := inOrder(t, env, l, saveIn(t, &res, janEdit(p)), del(p.contract))
		if e1 != nil || res.Status != readings.Saved {
			t.Fatalf("save %v (%s), want saved", e1, res.Status)
		}
		wantRental(t, "delete after the save", e2, rental.HasHistory)
	})
	t.Run("delete first", func(t *testing.T) {
		l, p := fresh(t)
		var res readings.Result
		e1, e2 := inOrder(t, env, l, del(p.contract), saveIn(t, &res, janEdit(p)))
		ok(t, "delete", e1)
		wantReadingsError(t, "save after the delete", e2, readings.NotFound, "")
	})
}

// AC-10, FR-11, §3 A save: a late retry on a read-only cell gets read_only, not stale; what isn't on the month's list is
// NotFound; a refused save leaves no meter, row or log entry.
func TestCheckOrder(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	tx := settingsTx(t, env, l)
	ctx := t.Context()
	b, water := meteredHouse(t, tx, l)
	p := existingRoom(t, tx, l, b, "P1", 1100)
	mon(t, tx, l, p, "2027-01-01", 1200)
	retry := edit(p, "electricity", feb, 0, i64(1250))
	wantStatusOf(t, save(t, tx, edit(p, "electricity", feb, 0, i64(1250))), readings.Saved)
	ok(t, "cancel", rental.CancelContract(ctx, tx, p.contract, rental.CancelDuplicate))
	logs := logCount(t, tx, l, "readings")
	if r := save(t, tx, retry); r.Status != readings.ReadOnlyCell || r.Reason == "" {
		t.Errorf("late retry on a cancelled contract: %s (%q), want read_only with a reason", r.Status, r.Reason)
	}
	q := existingRoom(t, tx, l, b, "P2", 1100)
	mon(t, tx, l, q, "2027-01-01", 1200)
	wantStatusOf(t, save(t, tx, edit(q, "electricity", feb, 0, i64(1250))), readings.Saved)
	if n := logCount(t, tx, l, "readings"); n != logs+3 { // P2's start, its 01/2027 and its 02/2027 save
		t.Errorf("the refused retry wrote %d log entries", n-logs-3)
	}
	settleOn(t, tx, q.contract, day(2027, 2, 20))
	logs = logCount(t, tx, l, "readings")
	wantStatusOf(t, save(t, tx, edit(q, "electricity", feb, 0, i64(1260))), readings.ReadOnlyCell)
	if n := logCount(t, tx, l, "readings"); n != logs {
		t.Errorf("refused saves wrote %d log entries", n-logs)
	}

	open := existingRoom(t, tx, l, b, "P3", 1100)
	later := room(t, tx, l, b, "P4")
	laterContract := contractRow(t, tx, l, b, later, "2027-03-05", "", false)
	for _, c := range []struct {
		what string
		e    readings.Edit
	}{
		{"unknown contract", readings.Edit{ContractID: newUUID(t, tx), Kind: "electricity", Month: feb, EditID: newUUID(t, tx), Value: i64(1), Today: day(2027, 3, 3)}},
		{"before the first period", edit(open, "electricity", month(2026, 12), 0, i64(1))},
		{"a kind not metered that month", edit(open, "water", feb, 0, i64(1))},
		{"a contract with no day in the month", readings.Edit{ContractID: laterContract, Kind: "electricity", Month: feb, EditID: newUUID(t, tx), Value: i64(1), Today: day(2027, 3, 3)}},
	} {
		_, err := readings.Save(ctx, tx, c.e)
		wantReadingsError(t, c.what, err, readings.NotFound, "")
	}

	rule(t, tx, l, b, water, open.room, "metered_flat", vnd(18000), "2027-02-01", "")
	meters, logged := logCount(t, tx, l, "meters"), logCount(t, tx, l, "readings")
	bad := edit(open, "water", feb, 0, i64(-1))
	bad.Start = i64(300)
	_, err := readings.Save(ctx, tx, bad)
	wantReadingsError(t, "a negative water reading", err, readings.InvalidInput, "value")
	if n := count(t, tx, `SELECT count(*) FROM meters WHERE room_id = $1 AND kind = 'water'`, open.room); n != 0 {
		t.Errorf("the refused save left %d water meters", n)
	}
	if logCount(t, tx, l, "meters") != meters || logCount(t, tx, l, "readings") != logged {
		t.Error("the refused save left log entries")
	}
}

// AC-12, FR-11: a locked start or monthly row refuses the save, a late retry included, before the version; nothing is
// written, a first save included; the trigger refuses a direct update.
func TestReadingLocked(t *testing.T) {
	env := testdb.Solo(t)
	l := env.NewLandlord(t)
	tx := settingsTx(t, env, l)
	b, _ := meteredHouse(t, tx, l)
	p := existingRoom(t, tx, l, b, "P1", 1100)
	mon(t, tx, l, p, "2027-01-01", 1200)
	retry := edit(p, "electricity", feb, 0, i64(1250))
	wantStatusOf(t, save(t, tx, edit(p, "electricity", feb, 0, i64(1250))), readings.Saved)
	monthly := rows(t, tx, `SELECT id::text FROM readings WHERE contract_id = $1 AND period = '2027-02-01'`, p.contract)[0]
	q := existingRoom(t, tx, l, b, "P2", 800)

	lockReadings(t, tx, l, monthly, q.start)
	logs := logCount(t, tx, l, "readings")
	for _, e := range []readings.Edit{edit(p, "electricity", feb, 1, i64(1260)), retry} {
		if r := save(t, tx, e); r.Status != readings.LockedCell || r.Reason == "" {
			t.Errorf("locked monthly row, version %d: %s (%q), want locked with a reason", e.Version, r.Status, r.Reason)
		}
	}
	first := edit(q, "electricity", jan, 0, i64(900))
	first.Start = i64(800)
	if r := save(t, tx, first); r.Status != readings.LockedCell {
		t.Errorf("first save on a cell with a locked start: %s, want locked", r.Status)
	}
	if n := count(t, tx, `SELECT count(*) FROM readings WHERE contract_id = $1 AND type = 'monthly'`, q.contract); n != 0 {
		t.Errorf("the locked first save left %d monthly rows", n)
	}
	if n := logCount(t, tx, l, "readings"); n != logs {
		t.Errorf("locked saves wrote %d log entries", n-logs)
	}
	sqlRefused(t, tx, "P0001", `UPDATE readings SET value = 1300 WHERE id = $1`, monthly)
	sqlRefused(t, tx, "P0001", `UPDATE readings SET value = 801 WHERE id = $1`, q.start)
}

// AC-5: saving a replacement, a half-entered one, and undoing it.
func TestSaveMeterReplacement(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	tx := settingsTx(t, env, l)
	b, _ := meteredHouse(t, tx, l)
	swap := func(c cellRef, v int, value int64, oldFinal, newStart *int64) readings.Result {
		e := edit(c, "electricity", feb, v, i64(value))
		e.OldFinal, e.NewStart = oldFinal, newStart
		return save(t, tx, e)
	}
	p := existingRoom(t, tx, l, b, "P1", 1100)
	mon(t, tx, l, p, "2027-01-01", 1200)
	if r := swap(p, 0, 40, i64(1260), i64(5)); r.Status != readings.Saved || !same(r.Cell.Usage, i64(95)) {
		t.Errorf("replacement: %s usage %s, want saved 95", r.Status, num(r.Cell.Usage))
	}
	q := existingRoom(t, tx, l, b, "P2", 1100)
	mon(t, tx, l, q, "2027-01-01", 1200)
	r := swap(q, 0, 1350, nil, i64(1300))
	if r.Status != readings.Saved || !same(r.Cell.NewStart, i64(1300)) || !slices.Contains(r.Cell.Warnings, readings.ReplacementIncomplete) {
		t.Errorf("only the new start: %s new start %s warnings %q, want kept and replacement_incomplete", r.Status, num(r.Cell.NewStart), r.Cell.Warnings)
	}
	if r := swap(q, 1, 1350, i64(1260), i64(1300)); !same(r.Cell.Usage, i64(110)) {
		t.Errorf("completed: usage %s, want 110", num(r.Cell.Usage))
	}
	logs := logCount(t, tx, l, "readings")
	r = swap(q, 2, 1350, nil, nil)
	if r.Status != readings.Saved || r.Cell.OldFinal != nil || r.Cell.NewStart != nil || !same(r.Cell.Usage, i64(150)) {
		t.Errorf("undo: %s old final %s new start %s usage %s, want both cleared and the plain 150", r.Status, num(r.Cell.OldFinal),
			num(r.Cell.NewStart), num(r.Cell.Usage))
	}
	if n := logCount(t, tx, l, "readings"); n != logs+1 {
		t.Errorf("undo wrote %d log entries, want 1", n-logs)
	}
}

// ---- C-05-006: routes and pages ----

// saveJSON is POST /readings' answer.
type saveJSON struct {
	Status        string   `json:"status"`
	Reason        string   `json:"reason"`
	Field         string   `json:"field"`
	Version       int      `json:"version"`
	EditID        string   `json:"edit_id"`
	Value         *int64   `json:"value"`
	Start         *int64   `json:"start"`
	OldFinal      *int64   `json:"old_final"`
	NewStart      *int64   `json:"new_start"`
	AcceptedUsage *int64   `json:"accepted_usage"`
	Previous      *int64   `json:"previous"`
	Usage         *int64   `json:"usage"`
	Warnings      []string `json:"warnings"`
}

// cellForm is a save of one cell; extra adds or overrides fields.
func cellForm(contract, kind, m string, version int, value string, extra url.Values) url.Values {
	f := url.Values{"contract": {contract}, "kind": {kind}, "month": {m}, "version": {strconv.Itoa(version)},
		"edit_id": {newUUID(nil, nil)}, "value": {value}}
	for k, v := range extra {
		f[k] = v
	}
	return f
}

func (b *browser) saveCell(f url.Values) (resp, saveJSON) {
	b.t.Helper()
	r := b.send("/readings", f)
	var j saveJSON
	_ = json.Unmarshal([]byte(r.body), &j)
	return r, j
}

// savedCell posts a save that must answer 200 saved.
func (b *browser) savedCell(f url.Values) saveJSON {
	b.t.Helper()
	r, j := b.saveCell(f)
	wantStatus(b.t, r, http.StatusOK)
	if j.Status != "saved" {
		b.t.Fatalf("save %s %s: %q, want saved", f.Get("kind"), f.Get("month"), j.Status)
	}
	return j
}

var (
	rowAttr      = regexp.MustCompile(`data-row="([^"]+)"`)
	startAttr    = regexp.MustCompile(`data-start="([^"]+)"`)
	buildingAttr = regexp.MustCompile(`data-building="([^"]+)"`)
)

func allOf(re *regexp.Regexp, body string) []string {
	var got []string
	for _, m := range re.FindAllStringSubmatch(body, -1) {
		got = append(got, m[1])
	}
	return got
}

// readingsLog counts the landlord's activity_log entries for readings.
func readingsLog(t *testing.T, env *testdb.Env, l testdb.Landlord) string {
	return one(t, env, `SELECT count(*)::text FROM activity_log WHERE landlord_id = $1 AND entity = 'readings'`, l.ID)
}

// AC-1: the page lists the month's rows in order with the representative, groups by building only when there are two, and
// puts rows with a missing value first after a reload.
func TestReadingsPage(t *testing.T) {
	s := newServer(t, opts{})
	h := newHouse(t, s, "notebook")
	s.at(2027, 1, 20)
	old := h.let(t, h.p1, h.letForm(t, h.p1, "2025-06-10", url.Values{"tenant_name_0": {"Người Ở Lâu"}}))
	moving := h.let(t, h.p2, h.letForm(t, h.p2, "2027-01-15", url.Values{"tenant_name_0": {"Người Mới Đến"}}))

	r := h.b.get("/readings?month=2027-01")
	wantStatus(t, r, http.StatusOK)
	if got := allOf(rowAttr, r.body); !slices.Equal(got, []string{old, moving}) {
		t.Errorf("rows %q, want P1 then P2", got)
	}
	wantIn(t, r, "Người Ở Lâu", "Người Mới Đến", `data-cell="`+old+` electricity"`, `data-cell="`+moving+` water"`, `data-month="2027-01"`)
	if got := allOf(buildingAttr, r.body); len(got) != 0 {
		t.Errorf("one building: headings %q, want none", got)
	}

	for _, kind := range []string{"electricity", "water"} {
		start := map[string]string{"electricity": "1250", "water": "340"}[kind]
		h.b.savedCell(cellForm(old, kind, "2027-01", 0, start, url.Values{"start": {start}}))
	}
	if got := allOf(rowAttr, h.b.get("/readings?month=2027-01").body); !slices.Equal(got, []string{moving, old}) {
		t.Errorf("after P1 is complete: rows %q, want P2 (missing) first", got)
	}

	h.b.sent("/buildings", url.Values{"name": {"Nhà Thứ Hai"}})
	second := buildingID(t, s.env, h.l, "Nhà Thứ Hai")
	h.b.sent("/buildings/"+second+"/rooms", url.Values{"name": {"A1"}})
	h.b.sent("/buildings/"+second+"/fees", url.Values{"name": {"Điện"}, "kind": {"electricity"}, "method": {"metered_flat"}, "price": {"3.500"}, "from": {"2027-01"}})
	a1 := roomID(t, s.env, second, "A1")
	h.let(t, a1, h.letForm(t, a1, "2025-06-10", url.Values{"reading_water": nil}))
	if got := allOf(buildingAttr, h.b.get("/readings?month=2027-01").body); !slices.Equal(got, []string{h.bid, second}) {
		t.Errorf("two buildings: headings %q, want both, by name", got)
	}
}

// AC-2: which month opens on 2027-02-03, period and read_on of a save, Home's line, a settlement turning a month read only,
// and a first period still ahead.
func TestReadingsHome(t *testing.T) {
	s := newServer(t, opts{})
	h := newHouse(t, s, "notebook")
	s.at(2027, 2, 3)
	home := func(month, missing string) {
		t.Helper()
		r := h.b.get("/")
		wantIn(t, r, `data-readings-month="`+month+`"`, `data-readings-missing="`+missing+`"`, `href="/readings"`)
	}
	opens := func(b *browser, month string) {
		t.Helper()
		r := b.get("/readings")
		wantStatus(t, r, http.StatusOK)
		wantIn(t, r, `data-month="`+month+`"`)
	}
	c := h.let(t, h.p1, h.letForm(t, h.p1, "2025-06-10", nil))
	home("2027-01", "1")
	opens(h.b, "2027-01")
	h.b.savedCell(cellForm(c, "electricity", "2027-01", 0, "1300", url.Values{"start": {"1250"}}))
	if got := one(t, s.env, `SELECT period || ' ' || read_on FROM readings WHERE contract_id = $1 AND type = 'monthly'`, c); got != "2027-01-01 2027-02-03" {
		t.Errorf("saved period and read_on %q, want 2027-01-01 2027-02-03", got)
	}
	h.b.savedCell(cellForm(c, "water", "2027-01", 0, "350", url.Values{"start": {"340"}}))
	home("2027-02", "1")
	opens(h.b, "2027-02")
	h.b.savedCell(cellForm(c, "electricity", "2027-02", 0, "1350", nil))
	h.b.savedCell(cellForm(c, "water", "2027-02", 0, "360", nil))
	home("2027-02", "0")

	c2 := h.let(t, h.p2, h.letForm(t, h.p2, "2025-06-10", url.Values{"tenant_name_0": {"Người Dọn Đi"}}))
	home("2027-01", "1")
	s.at(2027, 2, 11)
	ok(t, "settle on paper", h.settleOnPaper(t, s.env, c2, "2027-02-10"))
	home("2027-02", "0")
	opens(h.b, "2027-02")
	wantIn(t, h.b.get("/readings?month=2027-01"), `data-read-only`)

	n := newHouse(t, s, "notebook")
	s.at(2026, 12, 10)
	wantIn(t, n.b.get("/"), `data-readings-month="2027-01"`, `data-readings-missing="none"`)
	n.let(t, n.p1, n.letForm(t, n.p1, "2025-06-10", nil))
	opens(n.b, "2027-01")
	for _, m := range []string{"2026-12", "2027-02", "2027-13", "x"} {
		wantStatus(t, n.b.get("/readings?month="+m), http.StatusNotFound)
	}
}

// AC-3, FR-11: what the route accepts as a number, its JSON, read_only, and 404 for what isn't on the month's list.
func TestReadingsSaveRoute(t *testing.T) {
	s := newServer(t, opts{})
	h := newHouse(t, s, "notebook")
	s.at(2027, 2, 3)
	c := h.let(t, h.p1, h.letForm(t, h.p1, "2025-06-10", nil))
	f := cellForm(c, "electricity", "2027-01", 0, "1.300", url.Values{"start": {"1250"}})
	r, j := h.b.saveCell(f)
	wantStatus(t, r, http.StatusOK)
	if j.Status != "saved" || j.Version != 1 || j.EditID != f.Get("edit_id") || !same(j.Value, i64(1300)) || !same(j.Previous, i64(1250)) || !same(j.Usage, i64(50)) {
		t.Errorf("JSON %+v, want saved, version 1, its edit id, 1300, previous 1250, usage 50", j)
	}
	if r.Header.Get("Cache-Control") != "no-store" || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		t.Errorf("headers %q %q, want no-store JSON", r.Header.Get("Cache-Control"), r.Header.Get("Content-Type"))
	}
	if j := h.b.savedCell(cellForm(c, "water", "2027-01", 0, "12.500.000", url.Values{"start": {"340"}})); !same(j.Value, i64(12_500_000)) {
		t.Errorf("12.500.000 saved as %s", num(j.Value))
	}
	if j := h.b.savedCell(cellForm(c, "electricity", "2027-02", 0, " 1350 ", nil)); !same(j.Value, i64(1350)) {
		t.Errorf("' 1350 ' saved as %s", num(j.Value))
	}
	for _, v := range []string{"12.5", "1.25", "-3", "abc", "1,350", "100.000.001"} {
		r, j := h.b.saveCell(cellForm(c, "water", "2027-02", 0, v, nil))
		if r.StatusCode != http.StatusUnprocessableEntity || j.Field != "value" {
			t.Errorf("%q: %d field %q, want 422 value", v, r.StatusCode, j.Field)
		}
	}

	later := h.let(t, h.p2, h.letForm(t, h.p2, "2027-02-10", nil))
	for what, f := range map[string]url.Values{
		"unknown contract":    cellForm(newUUID(nil, nil), "electricity", "2027-02", 0, "1", nil),
		"before first period": cellForm(c, "electricity", "2026-12", 0, "1", nil),
		"after this month":    cellForm(c, "electricity", "2027-03", 0, "1", nil),
		"unknown kind":        cellForm(c, "gas", "2027-02", 0, "1", nil),
		"no day in the month": cellForm(later, "electricity", "2027-01", 0, "1", nil),
		"not a month":         cellForm(c, "electricity", "2027-2", 0, "1", nil),
		"not a contract id":   cellForm("x", "electricity", "2027-02", 0, "1", nil),
	} {
		if r, _ := h.b.saveCell(f); r.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", what, r.StatusCode)
		}
	}

	gone := h.let(t, h.p3, h.letForm(t, h.p3, "2025-06-10", nil))
	h.b.sent("/contracts/"+gone+"/cancel", url.Values{"reason": {"duplicate"}})
	r, j = h.b.saveCell(cellForm(gone, "electricity", "2027-01", 0, "1300", url.Values{"start": {"1250"}}))
	if r.StatusCode != http.StatusConflict || j.Status != "read_only" || j.Reason == "" {
		t.Errorf("cancelled contract: %d %q %q, want 409 read_only with a reason", r.StatusCode, j.Status, j.Reason)
	}
}

// AC-9 over HTTP: a repeat after a lost response, the same edit id with another value, an older edit arriving last, and two
// first saves at once through the route.
func TestReadingsSaveRetriesHTTP(t *testing.T) {
	s := newServer(t, opts{})
	h := newHouse(t, s, "notebook")
	s.at(2027, 3, 3)
	c := h.let(t, h.p1, h.letForm(t, h.p1, "2025-06-10", nil))
	f := cellForm(c, "electricity", "2027-02", 0, "1300", nil)
	h.b.savedCell(f)
	logs := readingsLog(t, s.env, h.l)
	if j := h.b.savedCell(f); j.Version != 1 || j.EditID != f.Get("edit_id") {
		t.Errorf("repeat: version %d, want 1 with the same edit id", j.Version)
	}
	if readingsLog(t, s.env, h.l) != logs {
		t.Error("the repeat wrote a log entry")
	}
	other := cellForm(c, "electricity", "2027-02", 0, "1301", url.Values{"edit_id": {f.Get("edit_id")}})
	if r, j := h.b.saveCell(other); r.StatusCode != http.StatusConflict || j.Status != "stale" || !same(j.Value, i64(1300)) || j.Version != 1 {
		t.Errorf("same edit id, other value: %d %q %s v%d, want 409 stale 1300 v1", r.StatusCode, j.Status, num(j.Value), j.Version)
	}

	older, newer := cellForm(c, "water", "2027-02", 0, "1250", nil), cellForm(c, "water", "2027-02", 0, "1280", nil)
	h.b.savedCell(newer)
	if r, j := h.b.saveCell(older); r.StatusCode != http.StatusConflict || j.Status != "stale" || !same(j.Value, i64(1280)) {
		t.Errorf("1250 after 1280: %d %q %s, want 409 stale 1280", r.StatusCode, j.Status, num(j.Value))
	}

	var wg sync.WaitGroup
	codes := make([]int, 2)
	for i, v := range []string{"1400", "1450"} {
		req := route{"POST", "/readings", cellForm(c, "electricity", "2027-03", 0, v, nil)}.request(t, s)
		wg.Go(func() {
			if r, err := h.b.c.Do(req); err == nil {
				codes[i] = r.StatusCode
				r.Body.Close()
			}
		})
	}
	wg.Wait()
	slices.Sort(codes)
	if !slices.Equal(codes, []int{http.StatusOK, http.StatusConflict}) {
		t.Errorf("two first saves at once: %v, want 200 and 409", codes)
	}
	if n := one(t, s.env, `SELECT count(*)::text FROM readings WHERE contract_id = $1 AND type = 'monthly' AND period = '2027-03-01'`, c); n != "1" {
		t.Errorf("%s monthly rows for 03/2027, want 1", n)
	}
}

// AC-6, FR-14: the Room and Contract pages list every start with its month, a restart as its own line.
func TestStartReadingPages(t *testing.T) {
	s := newServer(t, opts{})
	h := newHouse(t, s, "notebook")
	s.at(2027, 4, 3)
	c := h.let(t, h.p1, h.letForm(t, h.p1, "2025-06-10", nil))
	mw := one(t, s.env, `SELECT id::text FROM meters WHERE room_id = $1 AND kind = 'water'`, h.p1)
	committed(t, s.env, h.l, func(tx pgx.Tx) {
		startRow(t, tx, h.l, h.p1, c, mw, 410, "2027-04-01", "2027-04-01")
	})
	want := []string{"electricity 2027-01", "water 2027-01", "water 2027-04"}
	for _, path := range []string{"/contracts/" + c, "/rooms/" + h.p1} {
		r := h.b.get(path)
		wantStatus(t, r, http.StatusOK)
		if got := allOf(startAttr, r.body); !slices.Equal(got, want) {
			t.Errorf("%s: starts %q, want %q", path, got, want)
		}
	}
}

// AC-14: after a monthly reading the Contract page still lists only the starts, and the contract can't be deleted.
func TestContractPageStartsOnly(t *testing.T) {
	s := newServer(t, opts{})
	h := newHouse(t, s, "notebook")
	s.at(2027, 2, 3)
	c := h.let(t, h.p1, h.letForm(t, h.p1, "2025-06-10", nil))
	h.b.savedCell(cellForm(c, "electricity", "2027-01", 0, "1.987", url.Values{"start": {"1250"}}))
	r := h.b.get("/contracts/" + c)
	if got := allOf(startAttr, r.body); !slices.Equal(got, []string{"electricity 2027-01", "water 2027-01"}) {
		t.Errorf("starts %q, want the two of 2027-01", got)
	}
	wantNotIn(t, r, "1.987")
	wantStatus(t, h.b.send("/contracts/"+c+"/delete", nil), http.StatusConflict)
	if one(t, s.env, `SELECT count(*)::text FROM contracts WHERE id = $1`, c) != "1" {
		t.Error("the contract was deleted")
	}
}

// AC-16: after saves, a repeat, a stale save and refusals, the server log and activity_log hold no tenant name or phone, and
// only applied saves are logged, one entry per changed row.
func TestReadingsNoPersonalData(t *testing.T) {
	s := newServer(t, opts{})
	h := newHouse(t, s, "notebook")
	s.at(2027, 2, 3)
	c := h.let(t, h.p1, h.letForm(t, h.p1, "2025-06-10", url.Values{"tenant_name_0": {"Người Kín Đáo"}, "tenant_phone_0": {"0900000077"}}))
	logs, _ := strconv.Atoi(readingsLog(t, s.env, h.l))
	f := cellForm(c, "electricity", "2027-01", 0, "1300", url.Values{"start": {"1250"}})
	h.b.savedCell(f)                                                                                                               // 1: the monthly row
	h.b.savedCell(f)                                                                                                               // repeat: none
	h.b.saveCell(cellForm(c, "electricity", "2027-01", 0, "1310", url.Values{"start": {"1250"}}))                                  // stale: none
	h.b.saveCell(cellForm(c, "water", "2027-01", 0, "12.5", url.Values{"start": {"340"}}))                                         // 422: none
	h.b.savedCell(cellForm(c, "electricity", "2027-01", 1, "1300", url.Values{"start": {"1205"}, "edit_id": {newUUID(nil, nil)}})) // 2: start and monthly
	if got, _ := strconv.Atoi(readingsLog(t, s.env, h.l)); got != logs+3 {
		t.Errorf("%d readings log entries, want 3", got-logs)
	}
	for _, secret := range []string{"Người Kín Đáo", "0900000077"} {
		if strings.Contains(s.logs.String(), secret) {
			t.Errorf("the server log holds %q", secret)
		}
		if n := one(t, s.env, `SELECT count(*)::text FROM activity_log WHERE landlord_id = $1 AND entity IN ('readings', 'meters')
			AND (before::text LIKE '%' || $2 || '%' OR after::text LIKE '%' || $2 || '%')`, h.l.ID, secret); n != "0" {
			t.Errorf("activity_log holds %q in %s entries", secret, n)
		}
	}
}

// AC-17: landlord A can't save on or list landlord B's contract.
func TestReadingsIsolation(t *testing.T) {
	s := newServer(t, opts{})
	a, b := newHouse(t, s, "notebook"), newHouse(t, s, "notebook")
	s.at(2027, 2, 3)
	ac := a.let(t, a.p1, a.letForm(t, a.p1, "2025-06-10", nil))
	bc := b.let(t, b.p1, b.letForm(t, b.p1, "2025-06-10", url.Values{"tenant_name_0": {"Người Nhà Khác"}}))
	b.b.savedCell(cellForm(bc, "electricity", "2027-01", 0, "1300", url.Values{"start": {"1250"}}))
	snapshot := contractData(t, s.env, b.l.ID)
	for _, f := range []url.Values{
		cellForm(bc, "electricity", "2027-01", 1, "1400", url.Values{"start": {"1250"}}),
		cellForm(bc, "water", "2027-01", 0, "400", url.Values{"start": {"340"}}),
	} {
		testdb.AssertOtherLandlord404(t, a.b.c, route{"POST", "/readings", f}.request(t, s), snapshot)
	}
	r := a.b.get("/readings?month=2027-01")
	wantStatus(t, r, http.StatusOK)
	if got := allOf(rowAttr, r.body); !slices.Equal(got, []string{ac}) {
		t.Errorf("A's list: %q, want only A's contract", got)
	}
	wantNotIn(t, r, bc, "Người Nhà Khác")
}

// AC-18: signed out → /login for the page and 401 for the save; Admin → 404; a cross-site save → 403; nothing changes.
func TestReadingsNeedLandlord(t *testing.T) {
	s := newServer(t, opts{})
	h := newHouse(t, s, "notebook")
	s.at(2027, 2, 3)
	c := h.let(t, h.p1, h.letForm(t, h.p1, "2025-06-10", nil))
	f := cellForm(c, "electricity", "2027-01", 0, "1300", url.Values{"start": {"1250"}})
	snapshot := contractData(t, s.env, h.l.ID)
	before := snapshot()
	out := s.browser(t)
	wantRedirect(t, out.get("/readings"), "/login")
	wantStatus(t, out.send("/readings", f), http.StatusUnauthorized)
	admin := adminIn(t, s, s.env.SharedAdmin(t))
	wantStatus(t, admin.get("/readings"), http.StatusNotFound)
	wantStatus(t, admin.send("/readings", f), http.StatusNotFound)
	wantStatus(t, h.b.do("POST", "/readings", f, map[string]string{"Sec-Fetch-Site": "cross-site"}), http.StatusForbidden)
	if snapshot() != before {
		t.Error("a refused request changed the landlord's data")
	}
}

// AC-12 over HTTP: a locked cell answers 409 locked with a reason, a late retry included. Solo: reading_locked is redefined
// and committed for the server's connections, and put back when the test ends.
func TestReadingsLockedHTTP(t *testing.T) {
	env := testdb.Solo(t)
	s := newServer(t, opts{env: env})
	h := newHouse(t, s, "notebook")
	s.at(2027, 2, 3)
	c := h.let(t, h.p1, h.letForm(t, h.p1, "2025-06-10", nil))
	retry := cellForm(c, "electricity", "2027-01", 0, "1300", url.Values{"start": {"1250"}})
	h.b.savedCell(cellForm(c, "electricity", "2027-01", 0, "1300", url.Values{"start": {"1250"}}))
	start := one(t, env, `SELECT r.id::text FROM readings r JOIN meters m ON m.id = r.meter_id WHERE r.contract_id = $1
		AND r.type = 'start' AND m.kind = 'electricity'`, c)

	var def string
	if err := env.Owner.QueryRow(t.Context(), `SELECT pg_get_functiondef('reading_locked(uuid)'::regprocedure)`).Scan(&def); err != nil {
		t.Fatalf("blocked: read reading_locked: %v", err)
	}
	t.Cleanup(func() {
		if _, err := env.Owner.Exec(context.Background(), def); err != nil { // t.Context() is cancelled before Cleanup
			t.Errorf("put reading_locked back: %v", err)
		}
	})
	if _, err := env.Owner.Exec(t.Context(), fmt.Sprintf(`CREATE OR REPLACE FUNCTION reading_locked(r uuid) RETURNS boolean
		LANGUAGE sql STABLE AS $$ SELECT r = '%s'::uuid $$`, start)); err != nil {
		t.Fatalf("blocked: lock the start: %v", err)
	}
	for _, f := range []url.Values{cellForm(c, "electricity", "2027-01", 1, "1310", url.Values{"start": {"1250"}}), retry} {
		r, j := h.b.saveCell(f)
		if r.StatusCode != http.StatusConflict || j.Status != "locked" || j.Reason == "" {
			t.Errorf("version %s on a locked cell: %d %q %q, want 409 locked with a reason", f.Get("version"), r.StatusCode, j.Status, j.Reason)
		}
	}
	if got := one(t, env, `SELECT value::text FROM readings WHERE contract_id = $1 AND type = 'monthly'`, c); got != "1300" {
		t.Errorf("locked cell now %s, want 1300", got)
	}
}
