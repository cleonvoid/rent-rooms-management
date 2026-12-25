package acceptance

// SPEC-10 acceptance tests (C-10-001). Each test function belongs to the card that turns it green (PLAN-10 §1): 002 the
// migration and the database rules, 004 the settlement calculation, 005 the move-out and its undo, 006 the refund and the
// credit return; 007's HTTP tests are in moveout_web_test.go. Invented people and numbers only.
//
// Fixtures are bills_test.go's house (newBillHouse: first app month 2027-01, notebook mode, building 1 "Nhà Phiếu" with
// electricity metered_flat 2.000, water 15.000, "Rác" per_room 20.000, "Wifi" per_person 50.000, "Xe" per_vehicle 100.000;
// building 2 "Nhà Không Điện" with only "Rác" 30.000). Row 10 adds leases:
//   - M, P5: a new contract from 2027-01-05 (so no notebook deposit), rent 2.800.000, 2 people, 1 vehicle, students declared 4,
//     no direct supplier; electricity 1000 → 1100 (01) → 1150 (02), water 100 → 108 → 112. January is billed (a seeded bill of
//     120.000). Moving out on 2027-02-16 (15 days of February's 28):
//       rent 2.800.000 × 15 / 28 = 1.500.000; Điện 50 × 2.000 = 100.000; Nước 4 × 15.000 = 60.000; Rác 20.000 (full, Q-64);
//       Wifi 2 × 50.000 = 100.000; Xe 1 × 100.000 = 100.000; total 1.880.000. Balance with January: 2.000.000.
//     SPEC-10 AC-1 describes the same case one month earlier (December billed, 16 January); the fixtures start in 2027-01, so
//     the tests use February, whose 28 days make 15 days exactly 1.500.000.
//   - F, P9: as M but a family (category "family"): an unclear charge for the invoice check (DEC-5).
//   - O, P6: an open existing student contract with February readings (3000 → 3010 → 3020, water 300 → 301 → 302), whose
//     February monthly bill is pending: it shows what a later invoice does to the other rooms (FR-7).
//   - Q2 in building 2: an existing contract (notebook deposit, FR-15), rent 2.000.000, 1 person, no meters.
//
// "Today" is passed in (moToday, 2027-02-20), never the database clock. Database tests run as app in a rolled-back
// transaction; races, the rollback probe, reissue and the migration commit on a fresh landlord.

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/cleonvoid/rent-rooms-management/internal/billing"
	"github.com/cleonvoid/rent-rooms-management/internal/bills"
	"github.com/cleonvoid/rent-rooms-management/internal/db"
	"github.com/cleonvoid/rent-rooms-management/internal/moveouts"
	"github.com/cleonvoid/rent-rooms-management/internal/payments"
	"github.com/cleonvoid/rent-rooms-management/internal/readings"
	"github.com/cleonvoid/rent-rooms-management/internal/rental"
	"github.com/cleonvoid/rent-rooms-management/internal/testdb"
)

var (
	moDay   = day(2027, 2, 16) // M's move-out
	moToday = day(2027, 2, 20)
	moMonth = month(2027, 2)

	leaseM = lease{room: "P5", start: "2027-01-05", rent: 2_800_000, people: 2, vehicles: 1, category: "student", declared: 4,
		elec: []int64{1000, 1100, 1150}, water: []int64{100, 108, 112}, representName: "Đỗ Thử M"}
	leaseF = lease{room: "P9", start: "2027-01-05", rent: 2_800_000, people: 2, vehicles: 1, category: "family", declared: 2,
		elec: []int64{4000, 4100, 4150}, water: []int64{400, 408, 412}, representName: "Hồ Thử F"}
	leaseO = lease{room: "P6", start: "2025-06-10", rent: 2_500_000, people: 1, vehicles: 0, category: "student", declared: 1,
		elec: []int64{3000, 3010, 3020}, water: []int64{300, 301, 302}, representName: "Lý Thử O"}
	leaseQ2 = lease{room: "Q2", start: "2025-06-10", rent: 2_000_000, people: 1, vehicles: 0, representName: "Mai Thử Q"}
)

// Reasons rows before 10 don't have yet, named as strings so the skeleton needs no change there (as payments_test.go does).
const (
	billsMovedOut       = bills.Reason("moved_out")          // void or adjust a monthly bill of a moved-out contract (FR-12)
	billsSettlementBill = bills.Reason("settlement_bill")    // bills.Void on a settlement: use moveouts.VoidSettlement
	rentalMovedOut      = rental.Reason("moved_out")         // a rental change on a moved-out contract (FR-12)
	paymentsReturned    = payments.Reason("credit_returned") // a reversal that would leave net paid below 0 (FR-14)
)

// moHouse is the bill house with M (and extra leases) in a rolled-back transaction, M's January billed at 120.000.
func moHouse(t *testing.T, extra ...lease) (pgx.Tx, testdb.Landlord, *billHouse, leaseRef) {
	t.Helper()
	tx, l, h := payHouse(t, append([]lease{leaseM}, extra...)...)
	m := h.extra["P5"]
	seedBill(t, tx, l, m.id, "2027-01-01", rentLine(120_000))
	return tx, l, h, m
}

func moInput(c string, d time.Time) moveouts.Input {
	return moveouts.Input{ContractID: c, MoveOut: d, ElectricityUnchecked: true, Today: moToday}
}

func moPreview(t *testing.T, tx pgx.Tx, in moveouts.Input) moveouts.Settlement {
	t.Helper()
	return must[moveouts.Settlement](t, "move-out preview")(moveouts.Preview(t.Context(), tx, in))
}

// moRequest is a tap on Move out for in, carrying the fingerprint the page showed.
func moRequest(t *testing.T, tx pgx.Tx, l testdb.Landlord, in moveouts.Input) moveouts.Request {
	t.Helper()
	return moveouts.Request{Input: in, RequestID: newUUID(t, tx), Fingerprint: moPreview(t, tx, in).Fingerprint, UserID: l.UserID}
}

// moveOutNow moves c out on d as the page would and returns the result.
func moveOutNow(t *testing.T, tx pgx.Tx, l testdb.Landlord, in moveouts.Input) moveouts.Result {
	t.Helper()
	return must[moveouts.Result](t, "move out")(moveouts.MoveOut(t.Context(), tx, moRequest(t, tx, l, in)))
}

func wantMO(t *testing.T, what string, err error, reason moveouts.Reason) {
	t.Helper()
	var e *moveouts.Error
	if !errors.As(err, &e) || e.Reason != reason {
		t.Errorf("%s: got %v, want %s", what, err, reason)
	}
}

func wantMOField(t *testing.T, what string, err error, field string) {
	t.Helper()
	var e *moveouts.Error
	if !errors.As(err, &e) || e.Reason != moveouts.InvalidInput || e.Field != field {
		t.Errorf("%s: got %v, want invalid_input on %s", what, err, field)
	}
}

func hasMOProblem(s moveouts.Settlement, r bills.Reason) bool {
	return slices.ContainsFunc(s.Problems, func(p bills.Problem) bool { return p.Reason == r })
}

func hasUnchecked(s moveouts.Settlement, r bills.Reason) bool {
	return slices.ContainsFunc(s.Unchecked, func(p bills.Problem) bool { return p.Reason == r })
}

func movedOutOn(t *testing.T, tx pgx.Tx, c string) string {
	t.Helper()
	var on *time.Time
	if err := tx.QueryRow(t.Context(), `SELECT moved_out_on FROM contracts WHERE id = $1`, c).Scan(&on); err != nil {
		t.Fatalf("moved_out_on: %v", err)
	}
	if on == nil {
		return ""
	}
	return on.Format(time.DateOnly)
}

// movedOutRow records a move-out directly in SQL as app, as C-10-002's tests need before any Go code exists.
func movedOutRow(t *testing.T, tx pgx.Tx, l testdb.Landlord, c, on string) string {
	t.Helper()
	id := insertID(t, tx, `INSERT INTO move_outs (landlord_id, contract_id, moved_out_on, deductions, request_id, recorded_by)
		VALUES ($1, $2, $3::date, '{}', gen_random_uuid(), $4) RETURNING id`, l.ID, c, on, l.UserID)
	fixture(t, tx, `UPDATE contracts SET moved_out_on = $2::date WHERE id = $1`, c, on)
	return id
}

// allowed runs sql in a savepoint with the deferred checks fired, and fails if anything refuses it.
func allowed(t *testing.T, tx pgx.Tx, what, sql string, args ...any) {
	t.Helper()
	if err := inSavepoint(t, tx, func(sp pgx.Tx) error {
		if _, err := sp.Exec(t.Context(), sql, args...); err != nil {
			return err
		}
		_, err := sp.Exec(t.Context(), `SET CONSTRAINTS ALL IMMEDIATE`)
		return err
	}); err != nil {
		t.Errorf("%s: %v", what, err)
	}
}

// ---- C-10-002: migration 13 and the database rules ----

// AC-13: Down is refused while any move-out exists (a settlement bill, a refund and a credit return all need one, and move_outs
// is insert-only, so move_outs covers them); an empty database goes down and the table is gone.
func TestMigration13(t *testing.T) {
	env := testdb.Throwaway(t)
	ctx := t.Context()
	if err := db.Migrate(ctx, env.Owner); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	l := env.NewLandlord(t)
	h := committedHouse(t, env, l, leaseM)
	committedSuper(t, env, l, func(tx pgx.Tx) {
		seedBill(t, tx, l, h.extra["P5"].id, "2027-01-01", rentLine(120_000))
		movedOutRow(t, tx, l, h.extra["P5"].id, "2027-02-16")
	})
	if err := db.MigrateTo(ctx, env.Owner, 12); err == nil {
		t.Error("down to 12 with a move-out: no error")
	}
	if n := readOne[int](t, env, l, `SELECT count(*)::int FROM move_outs`); n != 1 {
		t.Errorf("after the refused down: %d move-outs, want 1", n)
	}
	empty := testdb.Throwaway(t)
	if err := db.Migrate(ctx, empty.Owner); err != nil {
		t.Fatalf("migrate the empty database: %v", err)
	}
	if err := db.MigrateTo(ctx, empty.Owner, 12); err != nil {
		t.Fatalf("down to 12 with nothing: %v", err)
	}
	if n := one(t, empty, `SELECT count(*)::text FROM pg_class WHERE relname = 'move_outs'`); n != "0" {
		t.Error("after down, move_outs remains")
	}
	if err := db.Migrate(ctx, empty.Owner); err != nil {
		t.Fatalf("up again: %v", err)
	}
}

// AC-11, §3 Data: as app, a moved-out contract refuses readings, received deposits, dated changes, cancel and delete, a monthly
// bill in or after its move-out month, voiding or adjusting its monthly bills, a second move-out and a paper settlement; it takes
// payments, a settlement bill, a refund up to what is held, and a credit return only in cash or transfer.
func TestMovedOutRules(t *testing.T) {
	tx, l, h, m := moHouse(t, leaseQ2)
	c := m.id
	jan := one2(t, tx, `SELECT id::text FROM bills WHERE contract_id = $1`, c)
	entryRow(t, tx, l, c, "received", 5_000_000, "")
	mo := movedOutRow(t, tx, l, c, "2027-02-16")

	deferredRefused(t, tx, "monthly reading in March", `INSERT INTO readings (landlord_id, room_id, contract_id, meter_id, type, period, value, version, edit_id, read_on)
		VALUES ($1, $2, $3, $4, 'monthly', '2027-03-01', 1200, 1, gen_random_uuid(), '2027-03-31')`, l.ID, m.room, c, m.elecMeter)
	deferredRefused(t, tx, "February reading changed", `UPDATE readings SET value = 1160 WHERE id = $1`, m.elec[2])
	deferredRefused(t, tx, "received deposit", `INSERT INTO deposit_entries (landlord_id, contract_id, type, amount, entry_date, request_id)
		VALUES ($1, $2, 'received', 100000, '2027-02-18', gen_random_uuid())`, l.ID, c)
	deferredRefused(t, tx, "rent change", `INSERT INTO contract_rents (landlord_id, contract_id, rent, valid_from) VALUES ($1, $2, 3000000, '2027-03-01')`, l.ID, c)
	deferredRefused(t, tx, "vehicles ended", `UPDATE contract_vehicles SET valid_to = '2027-03-01' WHERE contract_id = $1`, c)
	deferredRefused(t, tx, "occupant added", `INSERT INTO contract_occupants (landlord_id, contract_id, tenant_id, valid_from, representative)
		VALUES ($1, $2, $3, '2027-02-10', false)`, l.ID, c, tenantRow(t, tx, l, "Người Thử Mới"))
	deferredRefused(t, tx, "EVN facts deleted", `DELETE FROM contract_evn_facts WHERE contract_id = $1`, c)
	deferredRefused(t, tx, "cancel", `UPDATE contracts SET cancelled_at = now(), cancel_reason = 'entered_by_mistake' WHERE id = $1`, c)
	deferredRefused(t, tx, "monthly bill for February", `INSERT INTO bills (landlord_id, contract_id, period, type, total, snapshot, issued_by, request_id)
		VALUES ($1, $2, '2027-02-01', 'monthly', 0, '{}', $3, gen_random_uuid())`, l.ID, c, l.UserID)
	deferredRefused(t, tx, "void January", `UPDATE bills SET voided_at = now(), voided_by = $2, void_reason = 'wrong_terms' WHERE id = $1`, jan, l.UserID)
	deferredRefused(t, tx, "adjust January", `INSERT INTO adjustments (landlord_id, contract_id, bill_id, amount, reason, request_id, adjusted_by)
		VALUES ($1, $2, $3, -10000, 'discount', gen_random_uuid(), $4)`, l.ID, c, jan, l.UserID)
	deferredRefused(t, tx, "second move-out", `INSERT INTO move_outs (landlord_id, contract_id, moved_out_on, deductions, request_id, recorded_by)
		VALUES ($1, $2, '2027-02-17', '{}', gen_random_uuid(), $3)`, l.ID, c, l.UserID)
	deferredRefused(t, tx, "paper settlement", `INSERT INTO paper_settlements (landlord_id, contract_id, moved_out_on, request_id)
		VALUES ($1, $2, '2027-02-16', gen_random_uuid())`, l.ID, c)
	deferredRefused(t, tx, "move-out date cleared without an undo", `UPDATE contracts SET moved_out_on = NULL WHERE id = $1`, c)
	deferredRefused(t, tx, "move-out row deleted", `DELETE FROM move_outs WHERE id = $1`, mo)
	deferredRefused(t, tx, "refund above held", `INSERT INTO deposit_entries (landlord_id, contract_id, type, method, amount, entry_date, request_id)
		VALUES ($1, $2, 'refunded', 'cash', 5000001, '2027-02-18', gen_random_uuid())`, l.ID, c)
	deferredRefused(t, tx, "refund without a method", `INSERT INTO deposit_entries (landlord_id, contract_id, type, amount, entry_date, request_id)
		VALUES ($1, $2, 'refunded', 100000, '2027-02-18', gen_random_uuid())`, l.ID, c)
	deferredRefused(t, tx, "credit return by deposit", `INSERT INTO payments (landlord_id, contract_id, kind, amount, method, received_on, request_id, recorded_by)
		VALUES ($1, $2, 'credit_return', 1000, 'deposit', '2027-02-18', gen_random_uuid(), $3)`, l.ID, c, l.UserID)

	allowed(t, tx, "payment", `INSERT INTO payments (landlord_id, contract_id, amount, method, received_on, request_id, recorded_by)
		VALUES ($1, $2, 100000, 'cash', '2027-02-18', gen_random_uuid(), $3)`, l.ID, c, l.UserID)
	allowed(t, tx, "refund up to held", `INSERT INTO deposit_entries (landlord_id, contract_id, type, method, amount, entry_date, request_id)
		VALUES ($1, $2, 'refunded', 'transfer', 5000000, '2027-02-18', gen_random_uuid())`, l.ID, c)
	allowed(t, tx, "settlement bill", `WITH b AS (INSERT INTO bills (landlord_id, contract_id, period, type, total, snapshot, issued_by, request_id)
		VALUES ($1, $2, '2027-02-01', 'settlement', 300000, '{}', $3, gen_random_uuid()) RETURNING id)
		INSERT INTO bill_lines (landlord_id, bill_id, position, code, quantity, unit_price, before_vat, vat_bp, amount)
		SELECT $1, b.id, 1, 'deduction_cleaning', '1', 300000, 300000, 0, 300000 FROM b`, l.ID, c, l.UserID)

	// A moved-out contract with no bill can't be deleted (move_outs blocks it).
	q := h.extra["Q2"]
	movedOutRow(t, tx, l, q.id, "2027-01-01")
	deferredRefused(t, tx, "delete a moved-out contract with no bill", `DELETE FROM contracts WHERE id = $1`, q.id)

	// A settlement on a contract that hasn't moved out, and a credit return beyond the credit, are refused too.
	deferredRefused(t, tx, "settlement on an open contract", `WITH b AS (INSERT INTO bills (landlord_id, contract_id, period, type, total, snapshot, issued_by, request_id)
		VALUES ($1, $2, '2027-02-01', 'settlement', 300000, '{}', $3, gen_random_uuid()) RETURNING id)
		INSERT INTO bill_lines (landlord_id, bill_id, position, code, quantity, unit_price, before_vat, vat_bp, amount)
		SELECT $1, b.id, 1, 'deduction_cleaning', '1', 300000, 300000, 0, 300000 FROM b`, l.ID, h.a.id, l.UserID)
	deferredRefused(t, tx, "credit return with no credit", `INSERT INTO payments (landlord_id, contract_id, kind, amount, method, received_on, request_id, recorded_by)
		VALUES ($1, $2, 'credit_return', 1000, 'cash', '2027-02-18', gen_random_uuid(), $3)`, l.ID, c, l.UserID)
}

// AC-12: a paper-settled contract can't move out until its settlement is undone; a moved-out one can't be settled on paper.
func TestPaperThenMoveOutRules(t *testing.T) {
	tx, l, h, _ := moHouse(t)
	d := h.d.id
	deferredRefused(t, tx, "move-out of a paper-settled contract", `INSERT INTO move_outs (landlord_id, contract_id, moved_out_on, deductions, request_id, recorded_by)
		VALUES ($1, $2, '2027-01-20', '{}', gen_random_uuid(), $3)`, l.ID, d, l.UserID)
	sid := one2(t, tx, `SELECT id::text FROM paper_settlements WHERE contract_id = $1`, d)
	ok(t, "undo the paper settlement", rental.UndoSettlement(t.Context(), tx, newUUID(t, tx), d, sid))
	movedOutRow(t, tx, l, d, "2027-01-20")
	if got := movedOutOn(t, tx, d); got != "2027-01-20" {
		t.Errorf("moved_out_on %q after the app move-out", got)
	}
}

// one2 reads one text value in tx.
// FR-16 in the database: an undo waits for the settlement's void and for every refund and credit return to be reversed; a
// second reversal of a payment hits its unique key; a settlement never replaces a bill; a move-out applies the deposit once.
func TestUndoMoveOutRules(t *testing.T) {
	tx, l, _, m := moHouse(t)
	c := m.id
	entryRow(t, tx, l, c, "received", 1_000_000, "")
	mo := movedOutRow(t, tx, l, c, "2027-02-16")
	undo := `WITH u AS (INSERT INTO move_outs (landlord_id, contract_id, undoes_id, request_id, recorded_by)
		VALUES ($1, $2, $3, gen_random_uuid(), $4) RETURNING contract_id)
		UPDATE contracts SET moved_out_on = NULL FROM u WHERE id = u.contract_id`
	settle := `WITH b AS (INSERT INTO bills (landlord_id, contract_id, period, type, total, snapshot, issued_by, request_id, replaces_id)
		VALUES ($1, $2, '2027-02-01', 'settlement', 300000, '{}', $3, gen_random_uuid(), nullif($4, '')::uuid) RETURNING id)
		INSERT INTO bill_lines (landlord_id, bill_id, position, code, quantity, unit_price, before_vat, vat_bp, amount)
		SELECT $1, b.id, 1, 'deduction_cleaning', '1', 300000, 300000, 0, 300000 FROM b`

	fixture(t, tx, settle, l.ID, c, l.UserID, "")
	bill := one2(t, tx, `SELECT id::text FROM bills WHERE contract_id = $1 AND type = 'settlement'`, c)
	sqlRefused(t, tx, "P0001", undo, l.ID, c, mo, l.UserID) // live settlement
	fixture(t, tx, `UPDATE bills SET voided_at = now(), voided_by = $2, void_reason = 'wrong_terms' WHERE id = $1`, bill, l.UserID)
	sqlRefused(t, tx, "23514", settle, l.ID, c, l.UserID, bill) // a settlement replaces nothing

	refund := insertID(t, tx, `INSERT INTO deposit_entries (landlord_id, contract_id, type, method, amount, entry_date, request_id)
		VALUES ($1, $2, 'refunded', 'transfer', 100000, '2027-02-18', gen_random_uuid()) RETURNING id`, l.ID, c)
	sqlRefused(t, tx, "P0001", undo, l.ID, c, mo, l.UserID) // live refund
	entryRow(t, tx, l, c, "reversal", 100000, refund)

	fixture(t, tx, `INSERT INTO payments (landlord_id, contract_id, amount, method, received_on, request_id, recorded_by)
		VALUES ($1, $2, 121000, 'cash', '2027-02-18', gen_random_uuid(), $3)`, l.ID, c, l.UserID)
	ret := insertID(t, tx, `INSERT INTO payments (landlord_id, contract_id, kind, amount, method, received_on, request_id, recorded_by)
		VALUES ($1, $2, 'credit_return', 1000, 'cash', '2027-02-18', gen_random_uuid(), $3) RETURNING id`, l.ID, c, l.UserID)
	sqlRefused(t, tx, "P0001", undo, l.ID, c, mo, l.UserID) // live credit return
	reverse := `INSERT INTO payments (landlord_id, contract_id, kind, amount, method, received_on, reverses_id, request_id, recorded_by)
		VALUES ($1, $2, 'credit_return', 1000, 'cash', '2027-02-20', $3, gen_random_uuid(), $4)`
	fixture(t, tx, reverse, l.ID, c, ret, l.UserID)
	sqlRefused(t, tx, "23505", reverse, l.ID, c, ret, l.UserID) // reversed once

	allowed(t, tx, "undo once everything is reversed", undo, l.ID, c, mo, l.UserID)

	applied := `INSERT INTO deposit_entries (landlord_id, contract_id, type, amount, entry_date, move_out_id, request_id)
		VALUES ($1, $2, 'applied', 1000, '2027-02-20', $3, gen_random_uuid())`
	fixture(t, tx, applied, l.ID, c, mo)
	sqlRefused(t, tx, "23505", applied, l.ID, c, mo)
}

func one2(t *testing.T, tx pgx.Tx, sql string, args ...any) string {
	t.Helper()
	var v string
	if err := tx.QueryRow(t.Context(), sql, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return v
}

// ---- C-10-004: the settlement calculation ----

// AC-1, FR-2, Q-72: a mid-month move-out's lines; a rent override; a meter replacement on the final reading; a deduction.
func TestSettlementLines(t *testing.T) {
	tx, l, h, m := moHouse(t, lease{room: "P8", start: "2027-01-05", rent: 2_800_000, people: 1, vehicles: 0, category: "student",
		declared: 1, elec: []int64{2000, 2100, -1}, water: []int64{200, 210, 214}, representName: "Tô Thử R"})
	s := moPreview(t, tx, moInput(m.id, moDay))
	if !s.Month.Equal(moMonth) {
		t.Errorf("settlement month %v, want February", s.Month)
	}
	if s.Bill == nil {
		t.Fatal("no settlement bill")
	}
	wantLines(t, "16 February", s.Bill.Lines, map[string]int64{billing.CodeRent: 1_500_000, "Điện": 100_000, "Nước": 60_000,
		"Rác": 20_000, "Wifi": 100_000, "Xe": 100_000})
	if s.Bill.Total != 1_880_000 || !s.Bill.Period.From.Equal(moMonth) || !s.Bill.Period.To.Equal(moDay) {
		t.Errorf("total %d, period %v–%v; want 1.880.000 over 2027-02-01–2027-02-16", s.Bill.Total, s.Bill.Period.From, s.Bill.Period.To)
	}
	if !s.Ready() || s.Balance != 2_000_000 {
		t.Errorf("ready %v (%v), balance %d; want ready, 2.000.000", s.Ready(), s.Problems, s.Balance)
	}

	ok(t, "rent override", bills.SetOverride(t.Context(), tx, m.id, moMonth, 1_200_000, bills.OverridePartialMonth))
	s = moPreview(t, tx, moInput(m.id, moDay))
	rent := s.Bill.Lines[0]
	if rent.Code != billing.CodeRent || rent.Amount != 1_200_000 || rent.NormalRent != 1_500_000 {
		t.Errorf("overridden rent line %+v, want 1.200.000 beside 1.500.000", rent)
	}

	in := moInput(m.id, moDay)
	in.Deductions = moveouts.Deductions{Damage: 300_000}
	s = moPreview(t, tx, in)
	if got := lineAmounts(s.Bill.Lines)[moveouts.CodeDeductionDamage]; got != 300_000 {
		t.Errorf("damage deduction line %d, want 300.000", got)
	}

	// R's electricity meter was replaced in February: old meter 2100 → 2130, new meter 0 → 30: usage 60.
	r := h.extra["P8"]
	seedBill(t, tx, l, r.id, "2027-01-01", rentLine(1))
	monthlyRow(t, tx, l, r.room, r.id, r.elecMeter, "2027-02-01", i64(30), i64(2130), i64(0), nil)
	s = moPreview(t, tx, moInput(r.id, moDay))
	if got := lineAmounts(s.Bill.Lines)["Điện"]; got != 120_000 {
		t.Errorf("electricity across a replacement %d, want 120.000 (60 kWh)", got)
	}
}

// AC-2, FR-1, FR-9, Q-66: a day-1 move-out bills nothing but deductions; an earlier unbilled month stops the settlement.
func TestSettlementDay1(t *testing.T) {
	tx, l, _, m := moHouse(t)
	in := moInput(m.id, day(2027, 3, 1))
	in.Today = day(2027, 3, 1)
	s := moPreview(t, tx, in)
	if !hasMOProblem(s, moveouts.MonthsUnbilled) || len(s.UnbilledMonths) != 1 || !s.UnbilledMonths[0].Equal(moMonth) {
		t.Errorf("February unbilled: problems %v, months %v; want months_unbilled for February", s.Problems, s.UnbilledMonths)
	}
	seedBill(t, tx, l, m.id, "2027-02-01", rentLine(2_800_000))
	s = moPreview(t, tx, in)
	if !s.Month.IsZero() || s.Bill != nil || !s.Ready() {
		t.Errorf("day 1, nothing to charge: month %v, bill %v, problems %v; want no month, no bill, ready", s.Month, s.Bill, s.Problems)
	}
	in.Deductions = moveouts.Deductions{Cleaning: 200_000}
	s = moPreview(t, tx, in)
	if s.Bill == nil || len(s.Bill.Lines) != 1 || s.Bill.Lines[0].Code != moveouts.CodeDeductionCleaning || s.Bill.Total != 200_000 {
		t.Errorf("day 1 with cleaning: %+v, want one 200.000 cleaning line", s.Bill)
	}
}

// AC-5, FR-4, FR-15: an existing contract in notebook mode needs the tick; the app's own deposit is shown apart.
func TestNotebookMoveOutPreview(t *testing.T) {
	tx, l, h, _ := moHouse(t)
	q := h.let(t, h.b2, leaseQ2)
	seedBill(t, tx, l, q.id, "2027-01-01", rentLine(2_000_000))
	receive(t, tx, q.id, 500_000)
	s := moPreview(t, tx, moInput(q.id, moDay))
	if !s.Notebook || s.Held != 500_000 || !hasMOProblem(s, moveouts.NotebookUnchecked) {
		t.Errorf("notebook %v, held %d, problems %v; want notebook, 500.000, notebook_unchecked", s.Notebook, s.Held, s.Problems)
	}
	wantLines(t, "Q2 on 16 February", s.Bill.Lines, map[string]int64{billing.CodeRent: 1_071_429, "Rác": 30_000})
	in := moInput(q.id, moDay)
	in.NotebookChecked = true
	if s = moPreview(t, tx, in); !s.Ready() {
		t.Errorf("ticked: problems %v", s.Problems)
	}
	if s = moPreview(t, tx, moInput(h.extra["P5"].id, moDay)); s.Notebook {
		t.Error("a new contract shows a notebook deposit")
	}
}

// AC-6, FR-6: no invoice and a part-month comparison: "Not checked" with both reasons, released only by the box; a
// metered_tiered charge that can't be priced stays held and offers no box.
func TestSettlementElectricityUnchecked(t *testing.T) {
	tx, l, h, m := moHouse(t, lease{room: "P7", start: "2027-01-05", rent: 2_800_000, people: 1, vehicles: 0, category: "student",
		declared: 1, elec: []int64{5000, 5100, 5150}, representName: "Kiều Thử T"})
	in := moInput(m.id, moDay)
	in.ElectricityUnchecked = false
	s := moPreview(t, tx, in)
	if !hasUnchecked(s, bills.InvoiceMissing) || !hasUnchecked(s, bills.ComparisonHeld) {
		t.Errorf("unchecked %v, want invoice_missing and comparison_held", s.Unchecked)
	}
	if !hasMOProblem(s, moveouts.ElectricityUnconfirmed) || hasMOProblem(s, bills.InvoiceMissing) || hasMOProblem(s, bills.ComparisonHeld) {
		t.Errorf("problems %v, want electricity_unconfirmed only", s.Problems)
	}
	in.ElectricityUnchecked = true
	if s = moPreview(t, tx, in); !s.Ready() {
		t.Errorf("with the box: problems %v", s.Problems)
	}

	tr := h.extra["P7"]
	seedBill(t, tx, l, tr.id, "2027-01-01", rentLine(1))
	rule(t, tx, l, h.b1, h.elecFee, tr.room, "metered_tiered", nil, "2027-01-01", "")
	s = moPreview(t, tx, moInput(tr.id, moDay))
	if s.Ready() || len(s.Unchecked) != 0 || hasMOProblem(s, moveouts.ElectricityUnconfirmed) {
		t.Errorf("metered_tiered part month: ready %v, unchecked %v, problems %v; want held with no box", s.Ready(), s.Unchecked, s.Problems)
	}
}

// AC-7, DEC-5: with February's invoice entered, a covered excess blocks; a mixed excess is "Not checked" with the box.
func TestSettlementInvoiceEnteredPreview(t *testing.T) {
	t.Run("covered excess", func(t *testing.T) {
		tx, _, h, m := moHouse(t)
		invoice(t, tx, h.b1, moMonth, 99_999)
		if s := moPreview(t, tx, moInput(m.id, moDay)); !hasMOProblem(s, bills.InvoiceExcess) {
			t.Errorf("100.000 covered against 99.999: problems %v, want invoice_excess", s.Problems)
		}
	})
	t.Run("mixed excess", func(t *testing.T) {
		tx, l, h, _ := moHouse(t, leaseF)
		f := h.extra["P9"]
		seedBill(t, tx, l, f.id, "2027-01-01", rentLine(120_000))
		invoice(t, tx, h.b1, moMonth, 50_000)
		in := moInput(f.id, moDay)
		in.ElectricityUnchecked = false
		s := moPreview(t, tx, in)
		if !hasUnchecked(s, bills.InvoiceReviewNeeded) || hasMOProblem(s, bills.InvoiceReviewNeeded) || !hasMOProblem(s, moveouts.ElectricityUnconfirmed) {
			t.Errorf("family charge over the invoice: unchecked %v, problems %v", s.Unchecked, s.Problems)
		}
		in.ElectricityUnchecked = true
		if s = moPreview(t, tx, in); !s.Ready() {
			t.Errorf("with the box: problems %v", s.Problems)
		}
	})
}

// ---- C-10-005: move out once, and undo it ----

// AC-1, FR-8, FR-12: the move-out stores the settlement and frees the room from the move-out day; February has no monthly
// bill for M any more.
func TestMoveOutFreesRoom(t *testing.T) {
	tx, l, h, m := moHouse(t)
	res := moveOutNow(t, tx, l, moInput(m.id, moDay))
	if got := movedOutOn(t, tx, m.id); got != "2027-02-16" {
		t.Errorf("moved_out_on %q", got)
	}
	if got := one2(t, tx, `SELECT type || ' ' || period::text || ' ' || total::text FROM bills WHERE id = $1`, res.BillID); got != "settlement 2027-02-01 1880000" {
		t.Errorf("settlement bill %q", got)
	}
	if inPreview(preview(t, tx, moMonth), m.id) {
		t.Error("February's preview still lists M")
	}
	cur, found, err := moveouts.Load(t.Context(), tx, m.id)
	if err != nil || !found || cur.ID != res.MoveOutID || cur.BillID != res.BillID || !cur.On.Equal(moDay) {
		t.Errorf("Load: %+v %v %v", cur, found, err)
	}
	contractRow(t, tx, l, h.b1, m.room, "2027-02-16", "", false) // the next tenant on the move-out day
}

// AC-3, FR-8, DEC-6: the deposit is applied up to the balance; what is left of either shows as refund or debt.
func TestMoveOutDeposit(t *testing.T) {
	t.Run("refund", func(t *testing.T) {
		tx, l, _, m := moHouse(t)
		receive(t, tx, m.id, 5_000_000)
		s := moPreview(t, tx, moInput(m.id, moDay))
		if s.Apply != 2_000_000 || s.Refund != 3_000_000 || s.Owed != 0 {
			t.Errorf("preview apply %d refund %d owed %d; want 2.000.000, 3.000.000, 0", s.Apply, s.Refund, s.Owed)
		}
		res := moveOutNow(t, tx, l, moInput(m.id, moDay))
		if res.PaymentID == "" || heldOf(t, tx, m.id) != 3_000_000 || acctOf(t, tx, m.id).Balance != 0 {
			t.Errorf("after: payment %q, held %d, balance %d; want an application, 3.000.000, 0", res.PaymentID, heldOf(t, tx, m.id), acctOf(t, tx, m.id).Balance)
		}
	})
	t.Run("debt left", func(t *testing.T) {
		tx, l, _, m := moHouse(t)
		receive(t, tx, m.id, 1_000_000)
		moveOutNow(t, tx, l, moInput(m.id, moDay))
		if heldOf(t, tx, m.id) != 0 || acctOf(t, tx, m.id).Balance != 1_000_000 {
			t.Errorf("held %d, balance %d; want 0, 1.000.000", heldOf(t, tx, m.id), acctOf(t, tx, m.id).Balance)
		}
		owes := must[[]payments.Owing](t, "owes")(payments.Owes(t.Context(), tx, moToday))
		if !slices.ContainsFunc(owes, func(o payments.Owing) bool { return o.ContractID == m.id && o.Balance == 1_000_000 }) {
			t.Errorf("Who owes %v lacks M at 1.000.000", owes)
		}
	})
	t.Run("cap per entry", func(t *testing.T) {
		tx, _, _, m := moHouse(t)
		jan := one2(t, tx, `SELECT id::text FROM bills WHERE contract_id = $1`, m.id)
		must[string](t, "adjust January")(bills.Adjust(t.Context(), tx, bills.AdjustInput{RequestID: newUUID(t, tx), BillID: jan,
			Reason: bills.AdjustOtherFee, Amount: 1_000_000_000}))
		receive(t, tx, m.id, 1_000_000_000)
		receive(t, tx, m.id, 1_000_000_000)
		if s := moPreview(t, tx, moInput(m.id, moDay)); s.Apply != payments.MaxAmount {
			t.Errorf("apply %d with 2 billion held and more owed, want %d", s.Apply, payments.MaxAmount)
		}
	})
}

// AC-5: the notebook tick is stored on the move-out.
func TestNotebookMoveOutStored(t *testing.T) {
	tx, l, h, _ := moHouse(t)
	q := h.let(t, h.b2, leaseQ2)
	seedBill(t, tx, l, q.id, "2027-01-01", rentLine(2_000_000))
	in := moInput(q.id, moDay)
	in.NotebookChecked = true
	moveOutNow(t, tx, l, in)
	cur, found, err := moveouts.Load(t.Context(), tx, q.id)
	if err != nil || !found || !cur.NotebookChecked {
		t.Errorf("Load: %+v %v %v; want the tick stored", cur, found, err)
	}
}

// AC-6, FR-7: a settlement issued "not checked" counts when February's invoice arrives below it: the other rooms are blocked.
func TestLaterInvoiceCountsSettlement(t *testing.T) {
	tx, _, h, m := moHouse(t, leaseO)
	moveOutNow(t, tx, h.l, moInput(m.id, moDay))
	invoice(t, tx, h.b1, moMonth, 60_000)
	if c := capOf(t, preview(t, tx, moMonth), h.b1); c.Status != bills.InvoiceExcess || c.Covered < 100_000 {
		t.Errorf("February's cap after the invoice: %+v; want invoice_excess counting the settlement's 100.000", c)
	}
}

// AC-7, FR-7, DEC-5: a mixed excess issues "not checked"; the review on Check and issue counts it among the issued charges.
func TestSettlementInvoiceEnteredReview(t *testing.T) {
	tx, l, h, _ := moHouse(t, leaseF, leaseO)
	f := h.extra["P9"]
	seedBill(t, tx, l, f.id, "2027-01-01", rentLine(120_000))
	invoice(t, tx, h.b1, moMonth, 50_000)
	res := moveOutNow(t, tx, l, moInput(f.id, moDay))
	c := capOf(t, preview(t, tx, moMonth), h.b1)
	if !slices.ContainsFunc(c.Charges, func(ch bills.Charge) bool { return ch.BillID == res.BillID && !ch.Covered }) {
		t.Errorf("February's cap charges %v lack the settlement as an unclear issued charge", c.Charges)
	}
}

// AC-8, FR-11, §4: a retry returns the same; other input with the same id is refused; a reading saved after the page is
// "changed"; a late retry after an undo moves nothing out; a void retried reverses nothing twice.
func TestMoveOutOnce(t *testing.T) {
	tx, l, _, m := moHouse(t)
	receive(t, tx, m.id, 3_000_000)
	r := moRequest(t, tx, l, moInput(m.id, moDay))
	first := must[moveouts.Result](t, "move out")(moveouts.MoveOut(t.Context(), tx, r))
	if again := must[moveouts.Result](t, "retry")(moveouts.MoveOut(t.Context(), tx, r)); again != first {
		t.Errorf("retry %+v, want %+v", again, first)
	}
	other := r
	other.MoveOut = day(2027, 2, 17)
	_, err := moveouts.MoveOut(t.Context(), tx, other)
	wantMO(t, "same id, other date", err, moveouts.RequestReused)
	other = r
	other.Deductions.Cleaning = 1_000
	_, err = moveouts.MoveOut(t.Context(), tx, other)
	wantMO(t, "same id, a deduction", err, moveouts.RequestReused)
	other = r
	other.NotebookChecked = true
	_, err = moveouts.MoveOut(t.Context(), tx, other)
	wantMO(t, "same id, a box", err, moveouts.RequestReused)

	void := newUUID(t, tx)
	ok(t, "void the settlement", moveouts.VoidSettlement(t.Context(), tx, first.BillID, bills.VoidIssuedByMistake, void, moToday))
	ok(t, "void retried", moveouts.VoidSettlement(t.Context(), tx, first.BillID, bills.VoidIssuedByMistake, void, moToday))
	if n := count(t, tx, `SELECT count(*) FROM deposit_entries e JOIN deposit_entries t ON t.id = e.reverses_id WHERE t.type = 'applied' AND e.contract_id = $1`, m.id); n != 1 {
		t.Errorf("%d reversals of the application, want 1", n)
	}
	if late := must[moveouts.Result](t, "late retry")(moveouts.MoveOut(t.Context(), tx, r)); late != first || movedOutOn(t, tx, m.id) != "" {
		t.Errorf("late retry after the undo: %+v, moved_out_on %q; want the old result and still open", late, movedOutOn(t, tx, m.id))
	}

	// A reading saved after the page was shown.
	stale := moRequest(t, tx, l, moInput(m.id, moDay))
	res := must[readings.Result](t, "save reading")(readings.Save(t.Context(), tx, readings.Edit{ContractID: m.id, Kind: "electricity",
		Month: moMonth, Version: 1, EditID: newUUID(t, tx), Value: i64(1160), Today: moToday}))
	if res.Status != readings.Saved {
		t.Fatalf("reading save: %+v", res)
	}
	_, err = moveouts.MoveOut(t.Context(), tx, stale)
	wantMO(t, "a reading changed since the page", err, moveouts.Changed)
}

// AC-8: two taps from two sessions, with different and with the same request id → one move-out, one bill, one application.
func TestMoveOutOnceConcurrent(t *testing.T) {
	env := testdb.Open(t)
	for _, sameID := range []bool{false, true} {
		l := env.NewLandlord(t)
		h := committedHouse(t, env, l, leaseM)
		c := h.extra["P5"].id
		var r1, r2 moveouts.Request
		committedSuper(t, env, l, func(tx pgx.Tx) {
			seedBill(t, tx, l, c, "2027-01-01", rentLine(120_000))
			receive(t, tx, c, 3_000_000)
		})
		committed(t, env, l, func(tx pgx.Tx) {
			r1 = moRequest(t, tx, l, moInput(c, moDay))
			r2 = r1
			if !sameID {
				r2.RequestID = newUUID(t, tx)
			}
		})
		errs := race(t, env, l,
			func(tx pgx.Tx) error { _, err := moveouts.MoveOut(t.Context(), tx, r1); return err },
			func(tx pgx.Tx) error { _, err := moveouts.MoveOut(t.Context(), tx, r2); return err })
		if want := map[bool]int{false: 1, true: 2}[sameID]; wins(errs) != want {
			t.Errorf("same id %v: %d succeeded (%v), want %d", sameID, wins(errs), errs, want)
		}
		got := readOne[string](t, env, l, `SELECT (SELECT count(*) FROM move_outs WHERE contract_id = $1)::text || ' ' ||
			(SELECT count(*) FROM bills WHERE contract_id = $1 AND type = 'settlement')::text || ' ' ||
			(SELECT count(*) FROM deposit_entries WHERE contract_id = $1 AND type = 'applied')::text`, c)
		if got != "1 1 1" {
			t.Errorf("same id %v: move-outs, settlements, applications = %s, want 1 1 1", sameID, got)
		}
	}
}

// AC-8, FR-8: the move-out is one transaction: a failure in its last step leaves nothing.
func TestMoveOutRollback(t *testing.T) {
	env := vatEnv(t)
	l := env.NewLandlord(t)
	h := committedHouse(t, env, l, leaseM)
	c := h.extra["P5"].id
	committedSuper(t, env, l, func(tx pgx.Tx) {
		seedBill(t, tx, l, c, "2027-01-01", rentLine(120_000))
		receive(t, tx, c, 3_000_000)
	})
	for _, sql := range []string{
		`CREATE FUNCTION test_fail_application() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'test failure'; END $$`,
		`CREATE TRIGGER test_fail_application BEFORE INSERT ON deposit_entries FOR EACH ROW WHEN (NEW.type = 'applied') EXECUTE FUNCTION test_fail_application()`,
	} {
		if _, err := env.Super.Exec(t.Context(), sql); err != nil {
			t.Fatalf("blocked: %v", err)
		}
	}
	err := inTx(t, env, l, func(tx pgx.Tx) error {
		_, err := moveouts.MoveOut(t.Context(), tx, moRequest(t, tx, l, moInput(c, moDay)))
		return err
	})
	if err == nil {
		t.Fatal("the move-out succeeded with the application failing")
	}
	got := readOne[string](t, env, l, `SELECT (SELECT count(*) FROM move_outs)::text || ' ' || (SELECT count(*) FROM bills WHERE type = 'settlement')::text
		|| ' ' || coalesce((SELECT moved_out_on::text FROM contracts WHERE id = $1), 'open')`, c)
	if got != "0 0 open" {
		t.Errorf("after the failure: move-outs, settlements, contract = %s, want 0 0 open", got)
	}
}

// §4 Two at once: a move-out against a payment, a reading save, a monthly issue and the first invoice save: each pair ends in
// a valid state and nothing deadlocks.
func TestMoveOutRaces(t *testing.T) {
	env := vatEnv(t)
	setup := func(t *testing.T) (testdb.Landlord, *billHouse, string, moveouts.Request) {
		l := env.NewLandlord(t)
		h := committedHouse(t, env, l, leaseM)
		c := h.extra["P5"].id
		var r moveouts.Request
		committedSuper(t, env, l, func(tx pgx.Tx) { seedBill(t, tx, l, c, "2027-01-01", rentLine(120_000)) })
		committed(t, env, l, func(tx pgx.Tx) { r = moRequest(t, tx, l, moInput(c, moDay)) })
		return l, h, c, r
	}
	moveOut := func(r moveouts.Request) func(tx pgx.Tx) error {
		return func(tx pgx.Tx) error { _, err := moveouts.MoveOut(t.Context(), tx, r); return err }
	}
	changed := func(err error) bool {
		var e *moveouts.Error
		return errors.As(err, &e) && (e.Reason == moveouts.Changed || e.Reason == moveouts.BillLive)
	}

	t.Run("payment", func(t *testing.T) {
		l, _, c, r := setup(t)
		p := cash(c, 100_000)
		p.ReceivedOn, p.Today = moToday, moToday
		errs := race(t, env, l, moveOut(r), func(tx pgx.Tx) error { _, err := payments.Record(t.Context(), tx, p); return err })
		if errs[1] != nil || (errs[0] != nil && !changed(errs[0])) {
			t.Errorf("move-out %v, payment %v; want the payment saved and the move-out saved or changed", errs[0], errs[1])
		}
	})
	t.Run("reading save", func(t *testing.T) {
		l, _, c, r := setup(t)
		var saved readings.Result
		errs := race(t, env, l, moveOut(r), func(tx pgx.Tx) error {
			var err error
			saved, err = readings.Save(t.Context(), tx, readings.Edit{ContractID: c, Kind: "electricity", Month: moMonth, Version: 1,
				EditID: newUUID(t, tx), Value: i64(1160), Today: moToday})
			return err
		})
		moved := errs[0] == nil
		if errs[1] != nil || moved == (saved.Status == readings.Saved) || (!moved && !changed(errs[0])) {
			t.Errorf("move-out %v, save %v %+v; want exactly one of them to take effect", errs[0], errs[1], saved.Status)
		}
	})
	t.Run("monthly issue", func(t *testing.T) {
		l, c, r := noElecSetup(t, env)
		seenFeb := seen(previewAs(t, env, l, moMonth), c)
		var wg sync.WaitGroup
		start := make(chan struct{})
		var issueErr error
		wg.Go(func() {
			<-start
			_, issueErr = bills.Issue(t.Context(), env.App, l.ID, l.UserID, bills.IssueRequest{RequestID: newUUID(t, nil), Month: moMonth,
				Bills: seenFeb, Now: moToday})
		})
		var moErr error
		wg.Go(func() { <-start; moErr = inTx(t, env, l, moveOut(r)) })
		close(start)
		wg.Wait()
		monthly := readOne[int](t, env, l, `SELECT count(*)::int FROM bills WHERE contract_id = $1 AND type = 'monthly' AND period = '2027-02-01' AND voided_at IS NULL`, c)
		moved := readOne[int](t, env, l, `SELECT count(*)::int FROM contracts WHERE id = $1 AND moved_out_on IS NOT NULL`, c)
		if issueErr != nil || monthly+moved != 1 || (moErr != nil && !changed(moErr)) {
			t.Errorf("issue %v, move-out %v: %d February monthly bills, %d move-outs; want exactly one", issueErr, moErr, monthly, moved)
		}
	})
	t.Run("first invoice", func(t *testing.T) {
		l, h, _, r := setup(t)
		errs := race(t, env, l, moveOut(r), func(tx pgx.Tx) error {
			_, err := bills.SaveInvoice(t.Context(), tx, bills.InvoiceEdit{BuildingID: h.b1, Month: moMonth, KWh: 500, Amount: 10_000_000})
			return err
		})
		// Either order is valid (PLAN-10 §4): invoice first → the move-out sees it (no excess here) or is "changed".
		if errs[1] != nil || (errs[0] != nil && !changed(errs[0])) {
			t.Errorf("move-out %v, invoice %v", errs[0], errs[1])
		}
	})
}

// noElecSetup is a committed landlord with Q3, a new contract in building 2 (rent and "Rác" only, so its monthly bill needs no
// invoice), January billed, and a move-out request for 16 February.
func noElecSetup(t *testing.T, env *testdb.Env) (testdb.Landlord, string, moveouts.Request) {
	t.Helper()
	l := env.NewLandlord(t)
	h := committedHouse(t, env, l)
	var c string
	committedSuper(t, env, l, func(tx pgx.Tx) {
		h.tx = tx
		c = h.let(t, h.b2, lease{room: "Q3", start: "2027-01-05", rent: 2_800_000, people: 1, vehicles: 0, representName: "Đinh Thử Q"}).id
		h.tx = nil
		seedBill(t, tx, l, c, "2027-01-01", rentLine(120_000))
	})
	var r moveouts.Request
	committed(t, env, l, func(tx pgx.Tx) { r = moRequest(t, tx, l, moInput(c, moDay)) })
	return l, c, r
}

// AC-9, FR-10: the date rules.
func TestMoveOutDate(t *testing.T) {
	tx, l, _, m := moHouse(t)
	try := func(d time.Time) error {
		in := moInput(m.id, d)
		_, err := moveouts.MoveOut(t.Context(), tx, moveouts.Request{Input: in, RequestID: newUUID(t, tx), UserID: l.UserID})
		return err
	}
	wantMOField(t, "tomorrow", try(moToday.AddDate(0, 0, 1)), "moved_out_on")
	wantMOField(t, "the start date", try(day(2027, 1, 5)), "moved_out_on")
	feb := seedBill(t, tx, l, m.id, "2027-02-01", rentLine(2_800_000))
	wantMO(t, "inside a billed February", try(moDay), moveouts.BillLive)
	ok(t, "void February", bills.Void(t.Context(), tx, feb, bills.VoidWrongTerms))
	fixture(t, tx, `UPDATE contract_rents SET valid_to = '2027-03-01' WHERE contract_id = $1`, m.id)
	fixture(t, tx, `INSERT INTO contract_rents (landlord_id, contract_id, rent, valid_from) VALUES ($1, $2, 3000000, '2027-03-01')`, l.ID, m.id)
	wantMO(t, "before a scheduled rent change", try(moDay), moveouts.ChangesAfter)
}

// AC-10, FR-16: the undo through a void, with its refusals; the undo of a move-out with no bill.
func TestUndoMoveOut(t *testing.T) {
	t.Run("void", func(t *testing.T) {
		tx, l, h, m := moHouse(t)
		receive(t, tx, m.id, 5_000_000)
		res := moveOutNow(t, tx, l, moInput(m.id, moDay))
		refund := insertID(t, tx, `INSERT INTO deposit_entries (landlord_id, contract_id, type, method, amount, entry_date, request_id)
			VALUES ($1, $2, 'refunded', 'cash', 3000000, '2027-02-18', gen_random_uuid()) RETURNING id`, l.ID, m.id)
		err := moveouts.VoidSettlement(t.Context(), tx, res.BillID, bills.VoidWrongReading, newUUID(t, tx), moToday)
		wantMO(t, "void with a refund live", err, moveouts.ReturnLive)
		fixture(t, tx, `INSERT INTO deposit_entries (landlord_id, contract_id, type, amount, entry_date, reverses_id, request_id)
			VALUES ($1, $2, 'reversal', 3000000, '2027-02-19', $3, gen_random_uuid())`, l.ID, m.id, refund)
		ok(t, "void", moveouts.VoidSettlement(t.Context(), tx, res.BillID, bills.VoidWrongReading, newUUID(t, tx), moToday))
		if heldOf(t, tx, m.id) != 5_000_000 || movedOutOn(t, tx, m.id) != "" {
			t.Errorf("after the undo: held %d, moved_out_on %q; want 5.000.000, open", heldOf(t, tx, m.id), movedOutOn(t, tx, m.id))
		}
		if locked := one2(t, tx, `SELECT reading_locked($1)::text`, m.elec[2]); locked != "false" {
			t.Error("February's reading still locked after the undo")
		}
		if _, found, _ := moveouts.Load(t.Context(), tx, m.id); found {
			t.Error("a live move-out after the undo")
		}

		// Moved out again; a later contract, started or booked, then blocks the undo.
		for _, start := range []string{"2027-02-18", "2027-03-10"} {
			again := moveOutNow(t, tx, l, moInput(m.id, moDay))
			err := inSavepoint(t, tx, func(sp pgx.Tx) error {
				contractRow(t, sp, l, h.b1, m.room, start, "", false)
				return moveouts.VoidSettlement(t.Context(), sp, again.BillID, bills.VoidWrongReading, newUUID(t, sp), moToday)
			})
			wantMO(t, "undo with a later contract from "+start, err, moveouts.LaterContract)
			ok(t, "undo", moveouts.VoidSettlement(t.Context(), tx, again.BillID, bills.VoidWrongReading, newUUID(t, tx), moToday))
		}
	})
	t.Run("archived room", func(t *testing.T) {
		tx, l, _, m := moHouse(t)
		res := moveOutNow(t, tx, l, moInput(m.id, moDay))
		// The archive rule reads the real clock, to which a 2027 move-out is still to come: set it past that rule, as setup.
		fixture(t, tx, `RESET ROLE`)
		fixture(t, tx, `SET LOCAL session_replication_role = replica`)
		fixture(t, tx, `UPDATE rooms SET archived_at = now() WHERE id = $1`, m.room)
		fixture(t, tx, `SET LOCAL session_replication_role = origin`)
		setRole(t, tx, "app")
		wantMO(t, "undo after archiving", moveouts.VoidSettlement(t.Context(), tx, res.BillID, bills.VoidWrongReading, newUUID(t, tx), moToday), moveouts.RoomArchived)
	})
	t.Run("no bill", func(t *testing.T) {
		tx, l, _, m := moHouse(t)
		seedBill(t, tx, l, m.id, "2027-02-01", rentLine(2_800_000))
		in := moInput(m.id, day(2027, 3, 1))
		in.Today = day(2027, 3, 1)
		res := moveOutNow(t, tx, l, in)
		if res.BillID != "" {
			t.Errorf("day-1 move-out made bill %s", res.BillID)
		}
		ok(t, "undo", moveouts.Undo(t.Context(), tx, newUUID(t, tx), m.id, res.MoveOutID, in.Today))
		if movedOutOn(t, tx, m.id) != "" {
			t.Error("still moved out after the undo")
		}
		wantMO(t, "undo again", moveouts.Undo(t.Context(), tx, newUUID(t, tx), m.id, res.MoveOutID, in.Today), moveouts.NotCurrent)
	})
}

// FR-16: an undo's request id replays only the undo of the move-out it named; on the next move-out it is RequestReused.
func TestUndoRequestReuse(t *testing.T) {
	t.Run("void", func(t *testing.T) {
		tx, l, _, m := moHouse(t)
		first := moveOutNow(t, tx, l, moInput(m.id, moDay))
		r1 := newUUID(t, tx)
		ok(t, "void", moveouts.VoidSettlement(t.Context(), tx, first.BillID, bills.VoidWrongReading, r1, moToday))
		second := moveOutNow(t, tx, l, moInput(m.id, moDay))
		wantMO(t, "R1 on the second settlement", moveouts.VoidSettlement(t.Context(), tx, second.BillID, bills.VoidWrongReading, r1, moToday), moveouts.RequestReused)
		ok(t, "R1 retried on the first", moveouts.VoidSettlement(t.Context(), tx, first.BillID, bills.VoidWrongReading, r1, moToday))
		if movedOutOn(t, tx, m.id) != "2027-02-16" {
			t.Error("the second move-out was undone")
		}
	})
	t.Run("no bill", func(t *testing.T) {
		tx, l, _, m := moHouse(t)
		seedBill(t, tx, l, m.id, "2027-02-01", rentLine(2_800_000))
		in := moInput(m.id, day(2027, 3, 1))
		in.Today = day(2027, 3, 1)
		first := moveOutNow(t, tx, l, in)
		r1 := newUUID(t, tx)
		ok(t, "undo", moveouts.Undo(t.Context(), tx, r1, m.id, first.MoveOutID, in.Today))
		second := moveOutNow(t, tx, l, in)
		wantMO(t, "R1 on the second move-out", moveouts.Undo(t.Context(), tx, r1, m.id, second.MoveOutID, in.Today), moveouts.RequestReused)
		ok(t, "R1 retried on the first", moveouts.Undo(t.Context(), tx, r1, m.id, first.MoveOutID, in.Today))
		if movedOutOn(t, tx, m.id) != "2027-03-01" {
			t.Error("the second move-out was undone")
		}
	})
}

// FR-12: after the move-out, bills.Void refuses the settlement (moveouts voids it) and M's monthly bills; adjustments on the
// monthly bills are refused and on the settlement allowed.
func TestBillsAfterMoveOut(t *testing.T) {
	tx, l, _, m := moHouse(t)
	jan := one2(t, tx, `SELECT id::text FROM bills WHERE contract_id = $1`, m.id)
	res := moveOutNow(t, tx, l, moInput(m.id, moDay))
	wantBills(t, "bills.Void on the settlement", bills.Void(t.Context(), tx, res.BillID, bills.VoidWrongTerms), billsSettlementBill)
	wantBills(t, "void January", bills.Void(t.Context(), tx, jan, bills.VoidWrongTerms), billsMovedOut)
	_, err := bills.Adjust(t.Context(), tx, bills.AdjustInput{RequestID: newUUID(t, tx), BillID: jan, Reason: bills.AdjustDiscount, Amount: -10_000})
	wantBills(t, "adjust January", err, billsMovedOut)
	must[string](t, "adjust the settlement")(bills.Adjust(t.Context(), tx, bills.AdjustInput{RequestID: newUUID(t, tx), BillID: res.BillID,
		Reason: bills.AdjustOtherFee, Amount: 50_000}))
}

// AC-10, FR-12 (§3 Data replaces_id): a settlement voided, then the month issued as a monthly bill, with no replacement link.
func TestReissueMonthlyAfterUndo(t *testing.T) {
	env := vatEnv(t)
	l, c, r := noElecSetup(t, env)
	var settlement string
	committed(t, env, l, func(tx pgx.Tx) {
		settlement = must[moveouts.Result](t, "move out")(moveouts.MoveOut(t.Context(), tx, r)).BillID
	})
	committed(t, env, l, func(tx pgx.Tx) {
		ok(t, "void", moveouts.VoidSettlement(t.Context(), tx, settlement, bills.VoidWrongReading, newUUID(t, tx), moToday))
	})
	res := issue(t, env, l, bills.IssueRequest{RequestID: newUUID(t, nil), Month: moMonth, Bills: seen(previewAs(t, env, l, moMonth), c), Now: moToday})
	if r := skipped(res, c); r != "" {
		t.Fatalf("February monthly skipped: %s", r)
	}
	if got := readOne[string](t, env, l, `SELECT coalesce(replaces_id::text, 'none') FROM bills WHERE contract_id = $1 AND type = 'monthly' AND period = '2027-02-01' AND voided_at IS NULL`, c); got != "none" {
		t.Errorf("monthly bill replaces %s, want none", got)
	}
}

// AC-13, FR-18: the move-out logs its rows in the transaction, with no name.
func TestMoveOutLog(t *testing.T) {
	tx, l, _, m := moHouse(t)
	receive(t, tx, m.id, 3_000_000)
	res := moveOutNow(t, tx, l, moInput(m.id, moDay))
	for what, q := range map[string]struct{ sql, arg string }{
		"move-out":    {`SELECT count(*) FROM activity_log WHERE entity = 'move_outs' AND entity_id = $1`, res.MoveOutID},
		"settlement":  {`SELECT count(*) FROM activity_log WHERE entity = 'bills' AND entity_id = $1`, res.BillID},
		"application": {`SELECT count(*) FROM activity_log WHERE entity = 'deposit_entries' AND entity_id = (SELECT id FROM deposit_entries WHERE move_out_id = $1)`, res.MoveOutID},
		"payment":     {`SELECT count(*) FROM activity_log WHERE entity = 'payments' AND entity_id = $1`, res.PaymentID},
	} {
		if n := count(t, tx, q.sql, q.arg); n == 0 {
			t.Errorf("no log entry for the %s", what)
		}
	}
	logged := one2(t, tx, `SELECT coalesce(string_agg(coalesce(before::text, '') || coalesce(after::text, ''), '|'), '') FROM activity_log`)
	snap := one2(t, tx, `SELECT snapshot::text FROM bills WHERE contract_id = $1 AND type = 'settlement'`, m.id)
	for _, name := range []string{leaseM.representName, leaseM.representName + " bạn"} {
		if strings.Contains(logged, name) || strings.Contains(snap, name) {
			t.Errorf("%q is in the log or the snapshot", name)
		}
	}
}

// ---- C-10-006: refund and credit return ----

func refundOf(c string, amount int64) moveouts.Money {
	return moveouts.Money{RequestID: newUUID(nil, nil), ContractID: c, Method: payments.MethodCash, Amount: amount, On: moToday, Today: moToday}
}

// AC-3, FR-13: the refund, its bounds and dates, its reversal, a retry; two refunds and a refund against an apply at once.
func TestRefund(t *testing.T) {
	tx, l, h, m := moHouse(t)
	receive(t, tx, m.id, 5_000_000)
	_, err := moveouts.Refund(t.Context(), tx, refundOf(m.id, 1))
	wantMO(t, "refund before the move-out", err, moveouts.NotMovedOut)
	extra := receive(t, tx, m.id, 1_000)
	plain := newUUID(t, tx) // a plain deposit reversal's request id, replayed below as a refund reversal
	must[string](t, "reverse a received deposit")(rental.ReverseDeposit(t.Context(), tx, plain, m.id, extra, day(2027, 1, 6)))
	moveOutNow(t, tx, l, moInput(m.id, moDay))
	_, err = moveouts.ReverseRefund(t.Context(), tx, plain, m.id, extra, moToday)
	wantMO(t, "a deposit reversal's request id as a refund reversal", err, moveouts.RequestReused)
	early := refundOf(m.id, 1_000)
	early.On = day(2027, 2, 15)
	_, err = moveouts.Refund(t.Context(), tx, early)
	wantMOField(t, "refund dated before the move-out", err, "on")
	late := refundOf(m.id, 1_000)
	late.On = moToday.AddDate(0, 0, 1)
	_, err = moveouts.Refund(t.Context(), tx, late)
	wantMOField(t, "refund dated tomorrow", err, "on")
	_, err = moveouts.Refund(t.Context(), tx, refundOf(m.id, 3_000_001))
	wantMO(t, "1 đ above held", err, moveouts.AboveHeld)
	r := refundOf(m.id, 3_000_000)
	id := must[string](t, "refund")(moveouts.Refund(t.Context(), tx, r))
	if again := must[string](t, "retry")(moveouts.Refund(t.Context(), tx, r)); again != id || heldOf(t, tx, m.id) != 0 {
		t.Errorf("retry %s (want %s), held %d (want 0)", again, id, heldOf(t, tx, m.id))
	}
	if got := one2(t, tx, `SELECT type || ' ' || method FROM deposit_entries WHERE id = $1`, id); got != "refunded cash" {
		t.Errorf("stored %q", got)
	}
	must[string](t, "reverse")(moveouts.ReverseRefund(t.Context(), tx, newUUID(t, tx), m.id, id, moToday))
	if heldOf(t, tx, m.id) != 3_000_000 {
		t.Errorf("held %d after the reversal, want 3.000.000", heldOf(t, tx, m.id))
	}
	_, err = moveouts.ReverseRefund(t.Context(), tx, newUUID(t, tx), m.id, id, moToday)
	wantMO(t, "reverse twice", err, moveouts.Reversed)
	_, err = moveouts.Refund(t.Context(), tx, refundOf(h.a.id, 1))
	wantMO(t, "refund on an open contract", err, moveouts.NotMovedOut)

	env := testdb.Open(t)
	for _, against := range []string{"refund", "apply"} {
		l := env.NewLandlord(t)
		hh := committedHouse(t, env, l, leaseM)
		c := hh.extra["P5"].id
		var settlement string
		committedSuper(t, env, l, func(tx pgx.Tx) {
			seedBill(t, tx, l, c, "2027-01-01", rentLine(120_000))
			receive(t, tx, c, 5_000_000)
		})
		committed(t, env, l, func(tx pgx.Tx) { settlement = moveOutNow(t, tx, l, moInput(c, moDay)).BillID }) // held 3.000.000
		committed(t, env, l, func(tx pgx.Tx) {
			must[string](t, "adjust")(bills.Adjust(t.Context(), tx, bills.AdjustInput{RequestID: newUUID(t, tx), BillID: settlement, Reason: bills.AdjustOtherFee, Amount: 500_000}))
		})
		var app payments.Application
		committed(t, env, l, func(tx pgx.Tx) { app = application(t, tx, c, 500_000); app.Today = moToday })
		second := func(tx pgx.Tx) error { _, err := moveouts.Refund(t.Context(), tx, refundOf(c, 2_000_000)); return err }
		if against == "apply" {
			second = func(tx pgx.Tx) error { _, err := payments.ApplyDeposit(t.Context(), tx, app); return err }
		}
		errs := race(t, env, l, func(tx pgx.Tx) error { _, err := moveouts.Refund(t.Context(), tx, refundOf(c, 2_600_000)); return err }, second)
		if wins(errs) != 1 {
			t.Errorf("refund against %s: %d succeeded (%v), want 1", against, wins(errs), errs)
		}
		if held := readOne[int64](t, env, l, `SELECT deposit_held($1)`, c); held < 0 {
			t.Errorf("held %d", held)
		}
	}
}

// AC-4, FR-14: credit paid ahead comes back with a credit return, bounded by the credit, reversible once.
func TestCreditReturn(t *testing.T) {
	tx, l, h, m := moHouse(t)
	payCredit(t, tx, cash(m.id, 2_300_000)) // 120.000 for January, 2.180.000 ahead
	_, err := moveouts.ReturnCredit(t.Context(), tx, refundOf(m.id, 1))
	wantMO(t, "credit return before the move-out", err, moveouts.NotMovedOut)
	small := payCredit(t, tx, cash(m.id, 1_000))
	plain := newUUID(t, tx) // a payment reversal's request id, replayed below as a credit-return reversal
	must[string](t, "reverse a payment")(payments.Reverse(t.Context(), tx, plain, small, moToday))
	s := moPreview(t, tx, moInput(m.id, moDay))
	if s.Credit != 300_000 || s.Balance != -300_000 {
		t.Errorf("preview credit %d, balance %d; want 300.000, −300.000", s.Credit, s.Balance)
	}
	moveOutNow(t, tx, l, moInput(m.id, moDay))
	_, err = moveouts.ReturnCredit(t.Context(), tx, refundOf(m.id, 300_001))
	wantMO(t, "1 đ above the credit", err, moveouts.AboveCredit)
	id := must[string](t, "credit return")(moveouts.ReturnCredit(t.Context(), tx, refundOf(m.id, 300_000)))
	wantBalance(t, "after the return", acctOf(t, tx, m.id), 0)
	if got := one2(t, tx, `SELECT kind || ' ' || method FROM payments WHERE id = $1`, id); got != "credit_return cash" {
		t.Errorf("stored %q", got)
	}
	must[string](t, "reverse")(moveouts.ReverseCreditReturn(t.Context(), tx, newUUID(t, tx), m.id, id, moToday))
	wantBalance(t, "after the reversal", acctOf(t, tx, m.id), -300_000)
	_, err = moveouts.ReverseCreditReturn(t.Context(), tx, newUUID(t, tx), m.id, id, moToday)
	wantMO(t, "reverse twice", err, moveouts.Reversed)
	_, err = moveouts.ReverseCreditReturn(t.Context(), tx, plain, m.id, small, moToday)
	wantMO(t, "a payment reversal's request id as a credit-return reversal", err, moveouts.RequestReused)
	_, err = moveouts.ReturnCredit(t.Context(), tx, refundOf(h.a.id, 1))
	wantMO(t, "credit return on an open contract", err, moveouts.NotMovedOut)
}

// AC-11, FR-12, FR-14: a moved-out contract still takes payments and stays on Who owes with its representative; once credit
// is returned, the payment that made it can't be reversed, and no bill shows a negative paid amount.
func TestMovedOutAllowed(t *testing.T) {
	t.Run("owes", func(t *testing.T) {
		tx, l, _, m := moHouse(t)
		moveOutNow(t, tx, l, moInput(m.id, moDay))
		later := day(2027, 2, 25)
		owes := must[[]payments.Owing](t, "owes")(payments.Owes(t.Context(), tx, later))
		if !slices.ContainsFunc(owes, func(o payments.Owing) bool { return o.ContractID == m.id && o.Representative == leaseM.representName }) {
			t.Errorf("Who owes on 25 February %v lacks M with its representative", owes)
		}
		p := cash(m.id, 500_000)
		p.ReceivedOn, p.Today = later, later
		pay(t, tx, p)
		wantBalance(t, "after a payment", acctOf(t, tx, m.id), 1_500_000)
	})
	t.Run("returned credit", func(t *testing.T) {
		tx, l, _, m := moHouse(t)
		paid := payCredit(t, tx, cash(m.id, 2_300_000))
		moveOutNow(t, tx, l, moInput(m.id, moDay))
		must[string](t, "credit return")(moveouts.ReturnCredit(t.Context(), tx, refundOf(m.id, 300_000)))
		_, err := payments.Reverse(t.Context(), tx, newUUID(t, tx), paid, moToday)
		wantPay(t, "reverse the payment behind returned credit", err, paymentsReturned)
		for _, b := range acctOf(t, tx, m.id).Bills {
			if b.Paid < 0 {
				t.Errorf("bill %s paid %d", b.BillID, b.Paid)
			}
		}
	})
}

// AC-11, FR-12: rental and readings refuse a moved-out contract with their own reasons, never a raw database error.
func TestMovedOutGo(t *testing.T) {
	tx, l, _, m := moHouse(t)
	moveOutNow(t, tx, l, moInput(m.id, moDay))
	try := func(what string, fn func(sp pgx.Tx) error) {
		t.Helper()
		wantRental(t, what, inSavepoint(t, tx, fn), rentalMovedOut)
	}
	try("received deposit", func(sp pgx.Tx) error {
		_, err := rental.AddDeposit(t.Context(), sp, rental.NewDeposit{RequestID: newUUID(t, sp), ContractID: m.id, Type: "received", Amount: 1_000, On: moToday})
		return err
	})
	try("rent change", func(sp pgx.Tx) error { return rental.ChangeRent(t.Context(), sp, m.id, day(2027, 3, 1), 3_000_000) })
	try("vehicles change", func(sp pgx.Tx) error { return rental.ChangeVehicles(t.Context(), sp, m.id, day(2027, 2, 10), 2) })
	try("facts change", func(sp pgx.Tx) error {
		return rental.ChangeFacts(t.Context(), sp, m.id, day(2027, 2, 10), rental.Facts{})
	})
	try("cancel", func(sp pgx.Tx) error { return rental.CancelContract(t.Context(), sp, m.id, "entered_by_mistake") })
	try("delete", func(sp pgx.Tx) error { return rental.DeleteContract(t.Context(), sp, m.id) })
	var res readings.Result
	err := inSavepoint(t, tx, func(sp pgx.Tx) error {
		var err error
		res, err = readings.Save(t.Context(), sp, readings.Edit{ContractID: m.id, Kind: "electricity", Month: moMonth, Version: 1,
			EditID: newUUID(t, sp), Value: i64(1160), Today: moToday})
		return err
	})
	if err != nil || (res.Status != readings.ReadOnlyCell && res.Status != readings.LockedCell) {
		t.Errorf("reading save on a moved-out contract: %v %+v; want read_only or locked", err, res)
	}
}

// FR-12: a move-out is history, so a contract with nothing else is not deletable while moved out, nor after the undo.
func TestMoveOutKeepsContract(t *testing.T) {
	tx, l, h := payHouse(t, leaseQ2) // Q2 has no readings, bills, deposits or payments
	q := h.extra["Q2"].id
	mo := movedOutRow(t, tx, l, q, "2027-03-01")
	if must[bool](t, "deletable")(rental.Deletable(t.Context(), tx, q)) {
		t.Error("deletable while moved out")
	}
	ok(t, "undo", moveouts.Undo(t.Context(), tx, newUUID(t, tx), q, mo, moToday))
	if must[bool](t, "deletable")(rental.Deletable(t.Context(), tx, q)) {
		t.Error("deletable after the undo")
	}
	wantRental(t, "delete after the undo", inSavepoint(t, tx, func(sp pgx.Tx) error { return rental.DeleteContract(t.Context(), sp, q) }), rental.HasHistory)
}

// AC-13, FR-18: refunds and credit returns are logged with their reversals.
func TestRefundLog(t *testing.T) {
	tx, l, _, m := moHouse(t)
	receive(t, tx, m.id, 5_000_000)
	moveOutNow(t, tx, l, moInput(m.id, moDay))
	id := must[string](t, "refund")(moveouts.Refund(t.Context(), tx, refundOf(m.id, 3_000_000)))
	must[string](t, "reverse")(moveouts.ReverseRefund(t.Context(), tx, newUUID(t, tx), m.id, id, moToday))
	if n := count(t, tx, `SELECT count(*) FROM activity_log WHERE entity = 'deposit_entries' AND (after->>'type' IN ('refunded', 'reversal'))`); n < 2 {
		t.Errorf("%d refund log entries, want the refund and its reversal", n)
	}
}

// tier2All makes c a student on a lease under 12 months who isn't fully declared: the comparison has no tier limits, so a part
// month is priced.
func tier2All(t *testing.T, tx pgx.Tx, c string) {
	t.Helper()
	setRole(t, tx, "owner")
	defer setRole(t, tx, "app")
	fixture(t, tx, `DELETE FROM contract_evn_facts WHERE contract_id = $1`, c)
	fixture(t, tx, `INSERT INTO contract_evn_facts (landlord_id, contract_id, valid_from, category, fully_declared, direct_supplier, lease_end)
		SELECT landlord_id, id, start_date, 'student', false, false, '2027-06-01' FROM contracts WHERE id = $1`, c)
}

// FIX-06: a settlement above its comparison can be acknowledged itself, also when the full month's comparison is held because
// the VAT rate after it isn't known.
func TestSettlementRoomCheckAck(t *testing.T) {
	dear := leaseM
	dear.ownElecPrice = 5000
	tx, l, h := payHouse(t, dear)
	m := h.extra["P5"].id
	seedBill(t, tx, l, m, "2027-01-01", rentLine(120_000))
	tier2All(t, tx, m)
	withVAT(t, tx, "2027-01-01", "2027-03-01")
	in := moInput(m, moDay)
	s := moPreview(t, tx, in)
	if !hasMOProblem(s, bills.RoomCheckUnacked) || s.Bill.RoomCheck.Flat != 250_000 {
		t.Fatalf("problems %v, want room_check_unacknowledged at 250.000", s.Problems)
	}
	rc := *s.Bill.RoomCheck
	wantMO(t, "other amounts", moveouts.Acknowledge(t.Context(), tx, in, rc.Flat, rc.Comparison+1), moveouts.Changed)
	for range 2 { // a double tap stores one
		ok(t, "acknowledge", moveouts.Acknowledge(t.Context(), tx, in, rc.Flat, rc.Comparison))
	}
	if n := count(t, tx, `SELECT count(*) FROM room_check_acks WHERE contract_id = $1`, m); n != 1 {
		t.Errorf("%d acknowledgements, want 1", n)
	}
	moveOutNow(t, tx, l, in)
	wantMO(t, "already moved out", moveouts.Acknowledge(t.Context(), tx, in, rc.Flat, rc.Comparison), moveouts.MovedOut)
}

// FIX-10: a mixed excess never holds a settlement, tiered electricity included (SPEC-10 DEC-5): no review can count it.
func TestSettlementTieredMixedExcess(t *testing.T) {
	tx, l, h := payHouse(t, leaseM, leaseF)
	m, f := h.extra["P5"], h.extra["P9"]
	seedBill(t, tx, l, m.id, "2027-01-01", rentLine(120_000))
	seedBill(t, tx, l, f.id, "2027-02-01", rentLine(1000), h.elecLine(300_000))
	tier2All(t, tx, m.id)
	rule(t, tx, l, h.b1, h.elecFee, m.room, "metered_tiered", nil, "2027-01-01", "")
	withVAT(t, tx, "2027-01-01", "2027-04-01")
	inv := invoice(t, tx, h.b1, moMonth, 180_000)
	if s := moPreview(t, tx, moInput(m.id, moDay)); !s.Ready() || !hasUnchecked(s, bills.InvoiceReviewNeeded) {
		t.Errorf("mixed excess: problems %v, unchecked %v; want released by the box", s.Problems, s.Unchecked)
	}
	must[bills.Invoice](t, "lower invoice")(bills.SaveInvoice(t.Context(), tx, bills.InvoiceEdit{BuildingID: h.b1, Month: moMonth, KWh: 500,
		Amount: 100_000, Version: inv.Version}))
	if s := moPreview(t, tx, moInput(m.id, moDay)); !hasMOProblem(s, bills.InvoiceExcess) {
		t.Errorf("a covered excess: problems %v, want invoice_excess", s.Problems)
	}
}

// FIX-09: a move-out not committed yet, the building's first invoice and an issue under it: the issue waits and counts the
// settlement.
func TestMoveOutThenInvoiceThenIssue(t *testing.T) {
	env := vatEnv(t)
	l := env.NewLandlord(t)
	twin := leaseM
	twin.room, twin.representName = "P9", "Đỗ Thử Sinh Đôi"
	h := committedHouse(t, env, l, leaseM, twin)
	m, other := h.extra["P5"].id, h.extra["P9"].id
	var r moveouts.Request
	committedSuper(t, env, l, func(tx pgx.Tx) { seedBill(t, tx, l, m, "2027-01-01", rentLine(120_000)) })
	committed(t, env, l, func(tx pgx.Tx) { r = moRequest(t, tx, l, moInput(m, moDay)) })
	see := seen(previewAs(t, env, l, moMonth), other)
	var res bills.IssueResult
	issued := make(chan error, 1)
	ok(t, "move out", inTx(t, env, l, func(tx pgx.Tx) error {
		if _, err := moveouts.MoveOut(t.Context(), tx, r); err != nil {
			return err
		}
		ok(t, "first invoice", inTx(t, env, l, func(tx pgx.Tx) error { invoice(t, tx, h.b1, moMonth, 150_000); return nil }))
		go func() {
			var err error
			res, err = bills.Issue(t.Context(), env.App, l.ID, l.UserID, bills.IssueRequest{RequestID: newUUID(t, nil), Month: moMonth, Bills: see})
			issued <- err
		}()
		select { // the issue waits for this commit, or has finished without it
		case err := <-issued:
			issued <- err
		case <-time.After(500 * time.Millisecond):
		}
		return nil
	}))
	ok(t, "issue", <-issued)
	if len(res.Issued) != 0 || skipped(res, other) != bills.InvoiceExcess {
		t.Errorf("issued %d, skipped %v; want invoice_excess: 100.000 settled and 100.000 more under a 150.000 invoice", len(res.Issued), res.Skipped)
	}
}

// FIX-11: an undo's request id is never a move-out's, and a retry never names another contract's payment.
func TestMoveOutReplay(t *testing.T) {
	tx, l, h, m := moHouse(t)
	seedBill(t, tx, l, h.c.id, "2027-01-01", rentLine(1_000))
	p := cash(h.c.id, 1_000)
	pay(t, tx, p)
	r := moRequest(t, tx, l, moInput(m.id, moDay))
	r.RequestID = p.RequestID // nothing is held, so the move-out itself writes no payment
	first := must[moveouts.Result](t, "move out")(moveouts.MoveOut(t.Context(), tx, r))
	if again := must[moveouts.Result](t, "retry")(moveouts.MoveOut(t.Context(), tx, r)); again != first || again.PaymentID != "" {
		t.Errorf("retry %+v, want %+v with no payment", again, first)
	}
	undo := newUUID(t, tx)
	ok(t, "void", moveouts.VoidSettlement(t.Context(), tx, first.BillID, bills.VoidIssuedByMistake, undo, moToday))
	moveOutNow(t, tx, l, moInput(m.id, moDay))
	r.RequestID = undo
	_, err := moveouts.MoveOut(t.Context(), tx, r)
	wantMO(t, "an undo's request id", err, moveouts.RequestReused)
}

// FIX-25: a move-out isn't undone, in the app or on paper, while someone of the contract is in another one.
func TestUndoTenantElsewhere(t *testing.T) {
	joinC := func(t *testing.T, tx pgx.Tx, h *billHouse, from string) (occupant string) {
		t.Helper()
		tid := one1(t, tx, `SELECT tenant_id::text FROM contract_occupants WHERE contract_id = $1 LIMIT 1`, from)
		must[string](t, "joins C")(rental.AddOccupant(t.Context(), tx, testKey(t), newUUID(t, tx), h.c.id, moToday, rental.Occupant{TenantID: tid}))
		return one1(t, tx, `SELECT id::text FROM contract_occupants WHERE contract_id = $1 AND tenant_id = $2`, h.c.id, tid)
	}
	t.Run("app", func(t *testing.T) {
		tx, l, h, m := moHouse(t)
		res := moveOutNow(t, tx, l, moInput(m.id, moDay))
		occ := joinC(t, tx, h, m.id)
		undo := func(tx pgx.Tx) error {
			return moveouts.VoidSettlement(t.Context(), tx, res.BillID, bills.VoidIssuedByMistake, newUUID(t, tx), moToday)
		}
		wantMO(t, "undo while in C", inSavepoint(t, tx, undo), moveouts.TenantElsewhere)
		ok(t, "leaves C", rental.EndOccupant(t.Context(), tx, h.c.id, occ, moToday, ""))
		ok(t, "undo", undo(tx))
	})
	t.Run("paper", func(t *testing.T) {
		tx, _, h, m := moHouse(t)
		settleOn(t, tx, m.id, moDay)
		sid := one1(t, tx, `SELECT id::text FROM paper_settlements WHERE contract_id = $1`, m.id)
		occ := joinC(t, tx, h, m.id)
		undo := func(tx pgx.Tx) error { return rental.UndoSettlement(t.Context(), tx, newUUID(t, tx), m.id, sid) }
		wantRental(t, "undo while in C", inSavepoint(t, tx, undo), rental.TenantElsewhere)
		ok(t, "leaves C", rental.EndOccupant(t.Context(), tx, h.c.id, occ, moToday, ""))
		ok(t, "undo", undo(tx))
	})
}

// FIX-28: a settlement bill's request id never answers for a monthly bill, in its own month too.
func TestIssueRefusesSettlementRequestID(t *testing.T) {
	env := vatEnv(t)
	l := env.NewLandlord(t)
	h := committedHouse(t, env, l, leaseM)
	m := h.extra["P5"].id
	var r moveouts.Request
	committedSuper(t, env, l, func(tx pgx.Tx) { seedBill(t, tx, l, m, "2027-01-01", rentLine(120_000)) })
	committed(t, env, l, func(tx pgx.Tx) {
		r = moRequest(t, tx, l, moInput(m, moDay))
		must[moveouts.Result](t, "move out")(moveouts.MoveOut(t.Context(), tx, r))
	})
	res, err := bills.Issue(t.Context(), env.App, l.ID, l.UserID, bills.IssueRequest{RequestID: r.RequestID, Month: moMonth,
		Bills: []bills.Seen{{ContractID: m, Fingerprint: "x"}}})
	if e, ok := errors.AsType[*bills.Error](err); !ok || e.Reason != bills.RequestReused {
		t.Errorf("got %+v, %v; want request_reused", res, err)
	}
}

// FIX-29: the database itself refuses what the app already does: taking back a deposit once she has moved out, and undoing a
// move-out while the deposit it used is still applied.
func TestMoveOutDepositGuards(t *testing.T) {
	tx, l, _, m := moHouse(t)
	c := m.id
	received := entryRow(t, tx, l, c, "received", 1_000_000, "")
	other := entryRow(t, tx, l, c, "received", 500_000, "")
	entryRow(t, tx, l, c, "reversal", 500_000, other) // fine before the move-out
	mo := movedOutRow(t, tx, l, c, "2027-02-16")
	reverse := `INSERT INTO deposit_entries (landlord_id, contract_id, type, amount, entry_date, reverses_id, request_id)
		VALUES ($1, $2, 'reversal', $3, '2027-02-20', $4, gen_random_uuid())`
	sqlRefused(t, tx, "P0001", reverse, l.ID, c, 1_000_000, received)

	applied := insertID(t, tx, `INSERT INTO deposit_entries (landlord_id, contract_id, type, amount, entry_date, move_out_id, request_id)
		VALUES ($1, $2, 'applied', 1000, '2027-02-20', $3, gen_random_uuid()) RETURNING id`, l.ID, c, mo)
	undo := `WITH u AS (INSERT INTO move_outs (landlord_id, contract_id, undoes_id, request_id, recorded_by)
		VALUES ($1, $2, $3, gen_random_uuid(), $4) RETURNING contract_id)
		UPDATE contracts SET moved_out_on = NULL FROM u WHERE id = u.contract_id`
	sqlRefused(t, tx, "P0001", undo, l.ID, c, mo, l.UserID)
	fixture(t, tx, reverse, l.ID, c, 1000, applied)
	fixture(t, tx, undo, l.ID, c, mo, l.UserID)
	fixture(t, tx, reverse, l.ID, c, 1_000_000, received) // the contract is open again
}

// FIX-29: migration 14 goes down to 13's rules and up again with a move-out in place.
func TestMigration14(t *testing.T) {
	env := testdb.Throwaway(t)
	ctx := t.Context()
	ok(t, "up to 13", db.MigrateTo(ctx, env.Owner, 13))
	l := env.NewLandlord(t)
	h := committedHouse(t, env, l, leaseM)
	committedSuper(t, env, l, func(tx pgx.Tx) {
		seedBill(t, tx, l, h.extra["P5"].id, "2027-01-01", rentLine(120_000))
		movedOutRow(t, tx, l, h.extra["P5"].id, "2027-02-16")
	})
	const shape = `SELECT md5(string_agg(d, E'\n' ORDER BY d)) FROM (
		SELECT pg_get_functiondef(p.oid) || coalesce(p.proacl::text, '') AS d FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
			WHERE n.nspname = 'public' AND p.proname IN ('move_outs_rules', 'moved_out_rules')
		UNION ALL SELECT indexdef FROM pg_indexes WHERE tablename = 'adjustments') x`
	before := one(t, env, shape)
	ok(t, "up to 14", db.MigrateTo(ctx, env.Owner, 14))
	after := one(t, env, shape)
	if after == before {
		t.Error("migration 14 changed nothing")
	}
	ok(t, "down to 13", db.MigrateTo(ctx, env.Owner, 13))
	if one(t, env, shape) != before {
		t.Error("down doesn't give back migration 13's rules")
	}
	ok(t, "up again", db.MigrateTo(ctx, env.Owner, 14))
	if one(t, env, shape) != after {
		t.Error("up again differs")
	}
}
