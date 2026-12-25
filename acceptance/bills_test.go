package acceptance

// SPEC-06 acceptance tests (C-06-001). Each test function belongs to the card that turns it green (PLAN-06 §1): 003 the
// migration and triggers, 004 the preview, 005 the invoice and cap, 006 issuing, 007 void and adjustments, 008 the routes and
// pages (bills_web_test.go). Database tests run as app with a landlord set, in a transaction rolled back at the end, except
// races, committed bills and the migration. Invented people and numbers only; VAT rows are invented fixtures, inserted as owner
// in a rolled-back transaction or, for a test that commits, in a throwaway database (vatEnv): the shared test database never
// gets a VAT row (SPEC-02 AC-6).
//
// The month in every test is 2027-01 (first app month), or 2027-02. The house (billHouse) is building "Nhà Phiếu" with
// electricity metered_flat 2.000, water metered_flat 15.000, "Rác" per_room 20.000, "Wifi" per_person 50.000 and "Xe"
// per_vehicle 100.000 from 2027-01; and building "Nhà Không Điện" with only "Rác" per_room 30.000. Contracts:
//   - A, P1: existing since 2025-06-10, rent 3.000.000, 2 people, 1 vehicle, students fully declared 4 people, no direct supplier;
//     electricity 1000 → 1120 (120 kWh), water 100 → 110 in 01. Bill: 3.000.000 + 240.000 + 150.000 + 20.000 + 100.000 + 100.000
//     = 3.610.000. Comparison 120 kWh at quota 1 with 8%: 254.750 ≥ 240.000, so the room check passes.
//   - B, P2: moved in 2027-01-10, rent 3.100.000, 1 person, 0 vehicles, a student declared 1; electricity 500 → 530, water 50 → 53.
//     Bill: 2.200.000 (22/31) + 60.000 + 45.000 + 20.000 (full, DEC-3) + 50.000 + 0 = 2.375.000. A move-in month isn't regular,
//     so its comparison is held period_not_regular (Q-19, Q-40).
//   - C, Q1 in "Nhà Không Điện": existing, rent 2.000.000, 1 person. Bill 2.030.000, no electricity: issues without an invoice.
//   - D, P3: existing, settled on paper with move-out 2027-01-20: no bill (FR-1, DEC-6).
//
// The invoice check in a preview counts the electricity of live issued bills plus every bill of the month that has no problem
// other than an invoice one (FR-11 "about to be issued"); at issue time, the issued bills plus the batch.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/cleonvoid/rent-rooms-management/internal/billing"
	"github.com/cleonvoid/rent-rooms-management/internal/bills"
	"github.com/cleonvoid/rent-rooms-management/internal/db"
	"github.com/cleonvoid/rent-rooms-management/internal/readings"
	"github.com/cleonvoid/rent-rooms-management/internal/rental"
	"github.com/cleonvoid/rent-rooms-management/internal/testdb"
)

// ---- fixtures ----

// lease is one contract of a fixture. Readings: [0] the start, [i] the monthly reading of month i (1 = 2027-01); -1 skips one.
type lease struct {
	room, start   string // start date
	rent          int64  // -1: no rent row
	people        int
	vehicles      int64 // -1: no vehicles row
	category      string
	declared      int64
	direct        bool
	elec, water   []int64
	ownElecPrice  int64 // > 0: the room's own electricity rule
	representName string
}

type leaseRef struct {
	id, room, elecMeter, waterMeter string
	elec, water                     []string // reading ids, as lease
}

type billHouse struct {
	l                         testdb.Landlord
	b1, b2, elecFee, waterFee string
	elecRule                  string
	a, bb, c, d               leaseRef
	extra                     map[string]leaseRef
	tx                        pgx.Tx
}

var (
	leaseA = lease{room: "P1", start: "2025-06-10", rent: 3_000_000, people: 2, vehicles: 1, category: "student", declared: 4,
		elec: []int64{1000, 1120}, water: []int64{100, 110}, representName: "Trần Thử A"}
	leaseB = lease{room: "P2", start: "2027-01-10", rent: 3_100_000, people: 1, vehicles: 0, category: "student", declared: 1,
		elec: []int64{500, 530}, water: []int64{50, 53}, representName: "Lê Thử B"}
	leaseC = lease{room: "Q1", start: "2025-03-01", rent: 2_000_000, people: 1, vehicles: 0, representName: "Phạm Thử C"}
	leaseD = lease{room: "P3", start: "2025-01-05", rent: 2_500_000, people: 1, vehicles: 0, category: "student", declared: 1,
		elec: []int64{700}, water: []int64{70}, representName: "Võ Thử D"}
)

// newBillHouse builds the house in tx (acting as app for l). extra leases go into building 1.
func newBillHouse(t *testing.T, tx pgx.Tx, l testdb.Landlord, extra ...lease) *billHouse {
	t.Helper()
	h := &billHouse{l: l, tx: tx, extra: map[string]leaseRef{}}
	setupRow(t, tx, l, "2027-01-01", "notebook")
	h.b1 = building(t, tx, l, "Nhà Phiếu")
	h.elecFee = fee(t, tx, l, h.b1, "Điện", "electricity")
	h.elecRule = rule(t, tx, l, h.b1, h.elecFee, "", "metered_flat", vnd(2000), "2027-01-01", "")
	h.waterFee = fee(t, tx, l, h.b1, "Nước", "water")
	rule(t, tx, l, h.b1, h.waterFee, "", "metered_flat", vnd(15000), "2027-01-01", "")
	rule(t, tx, l, h.b1, fee(t, tx, l, h.b1, "Rác", "other"), "", "per_room", vnd(20000), "2027-01-01", "")
	rule(t, tx, l, h.b1, fee(t, tx, l, h.b1, "Wifi", "other"), "", "per_person", vnd(50000), "2027-01-01", "")
	rule(t, tx, l, h.b1, fee(t, tx, l, h.b1, "Xe", "other"), "", "per_vehicle", vnd(100000), "2027-01-01", "")
	h.b2 = building(t, tx, l, "Nhà Không Điện")
	rule(t, tx, l, h.b2, fee(t, tx, l, h.b2, "Rác", "other"), "", "per_room", vnd(30000), "2027-01-01", "")
	h.a = h.let(t, h.b1, leaseA)
	h.bb = h.let(t, h.b1, leaseB)
	h.c = h.let(t, h.b2, leaseC)
	h.d = h.let(t, h.b1, leaseD)
	settleOn(t, tx, h.d.id, day(2027, 1, 20))
	for _, e := range extra {
		h.extra[e.room] = h.let(t, h.b1, e)
	}
	return h
}

// let makes a room in b and the contract of o.
func (h *billHouse) let(t *testing.T, b string, o lease) leaseRef {
	t.Helper()
	tx, l := h.tx, h.l
	r := leaseRef{room: room(t, tx, l, b, o.room)}
	r.id = contractRow(t, tx, l, b, r.room, o.start, "", o.start < "2027-01-01")
	if o.rent >= 0 {
		fixture(t, tx, `INSERT INTO contract_rents (landlord_id, contract_id, rent, valid_from) VALUES ($1, $2, $3, $4::date)`, l.ID, r.id, o.rent, o.start)
	}
	if o.vehicles >= 0 {
		fixture(t, tx, `INSERT INTO contract_vehicles (landlord_id, contract_id, count, valid_from) VALUES ($1, $2, $3, $4::date)`, l.ID, r.id, o.vehicles, o.start)
	}
	for i := range o.people {
		name := o.representName
		if i > 0 {
			name = o.representName + " bạn"
		}
		fixture(t, tx, `INSERT INTO contract_occupants (landlord_id, contract_id, tenant_id, valid_from, representative)
			VALUES ($1, $2, $3, $4::date, $5)`, l.ID, r.id, tenantRow(t, tx, l, name), o.start, i == 0)
	}
	if o.category != "" {
		fixture(t, tx, `INSERT INTO contract_evn_facts (landlord_id, contract_id, valid_from, category, fully_declared, declared_people, direct_supplier)
			VALUES ($1, $2, $3::date, $4, true, $5, $6)`, l.ID, r.id, o.start, o.category, o.declared, o.direct)
	}
	if o.ownElecPrice > 0 {
		rule(t, tx, l, b, h.elecFee, r.room, "metered_flat", vnd(o.ownElecPrice), "2027-01-01", "")
	}
	readOn := max(o.start, "2027-01-01")
	series := func(kind string, values []int64) (string, []string) {
		if values == nil {
			return "", nil
		}
		m := meterRow(t, tx, l, b, r.room, kind)
		ids := []string{startRow(t, tx, l, r.room, r.id, m, values[0], readOn, "2027-01-01")}
		for i, v := range values[1:] {
			if v < 0 {
				ids = append(ids, "")
				continue
			}
			ids = append(ids, monthlyRow(t, tx, l, r.room, r.id, m, month(2027, time.Month(i+1)).Format(time.DateOnly), i64(v), nil, nil, nil))
		}
		return m, ids
	}
	r.elecMeter, r.elec = series("electricity", o.elec)
	r.waterMeter, r.water = series("water", o.water)
	return r
}

// billsTx is a rolled-back transaction acting as app for a new landlord on the shared database.
func billsTx(t *testing.T) (pgx.Tx, testdb.Landlord) {
	t.Helper()
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	return settingsTx(t, env, l), l
}

// withVAT inserts an invented 8% rate [from, to) as owner and switches back to app; the rollback removes it.
func withVAT(t *testing.T, tx pgx.Tx, from, to string) {
	t.Helper()
	setRole(t, tx, "owner")
	addVAT(t, tx, 800, from, to)
	setRole(t, tx, "app")
}

// vatEnv is a migrated throwaway database with an invented 8% rate over 2026-12 to 2027-05, for tests that commit.
func vatEnv(t *testing.T) *testdb.Env {
	t.Helper()
	env := testdb.Throwaway(t)
	if err := db.Migrate(t.Context(), env.Owner); err != nil {
		t.Fatalf("blocked: migrate throwaway: %v", err)
	}
	if _, err := env.Super.Exec(t.Context(), `INSERT INTO vat_rates (rate_bp, valid_from, valid_to, source, confirmed_on)
		VALUES (800, '2026-12-01', '2027-06-01', $1, '2026-12-23')`, fixtureSource); err != nil {
		t.Fatalf("blocked: VAT fixture: %v", err)
	}
	return env
}

// committedHouse builds the house for l in env and commits it; h.tx is nil afterwards.
func committedHouse(t *testing.T, env *testdb.Env, l testdb.Landlord, extra ...lease) *billHouse {
	t.Helper()
	var h *billHouse
	committed(t, env, l, func(tx pgx.Tx) { h = newBillHouse(t, tx, l, extra...); h.tx = nil })
	return h
}

type seedLine struct {
	code, feeID, ruleID string
	amount              int64
}

// seedBill inserts an issued bill of c for period with lines, as owner in tx, and returns its id. Lines without a fee are rent.
func seedBill(t *testing.T, tx pgx.Tx, l testdb.Landlord, c, period string, lines ...seedLine) string {
	t.Helper()
	setRole(t, tx, "owner")
	defer setRole(t, tx, "app")
	var total int64
	for _, ln := range lines {
		total += ln.amount
	}
	id := insertID(t, tx, `INSERT INTO bills (landlord_id, contract_id, period, type, total, snapshot, issued_by, request_id)
		VALUES ($1, $2, $3::date, 'monthly', $4, '{}', $5, gen_random_uuid()) RETURNING id`, l.ID, c, period, total, l.UserID)
	for i, ln := range lines {
		fixture(t, tx, `INSERT INTO bill_lines (landlord_id, bill_id, position, code, fee_id, charge_rule_id, quantity, unit_price, before_vat, vat_bp, amount)
			VALUES ($1, $2, $3, $4, nullif($5, '')::uuid, nullif($6, '')::uuid, '1', $7, $7, 0, $7)`, l.ID, id, i+1, ln.code, ln.feeID, ln.ruleID, ln.amount)
	}
	return id
}

// elecLine is an electricity line of the house for seedBill.
func (h *billHouse) elecLine(amount int64) seedLine {
	return seedLine{billing.CodeMeteredFlat, h.elecFee, h.elecRule, amount}
}

func rentLine(amount int64) seedLine { return seedLine{billing.CodeRent, "", "", amount} }

func preview(t *testing.T, tx pgx.Tx, m time.Time) bills.Month {
	t.Helper()
	got, err := bills.Preview(t.Context(), tx, m)
	if err != nil {
		t.Fatalf("preview %s: %v", m.Format("2006-01"), err)
	}
	return got
}

func billOf(t *testing.T, m bills.Month, contract string) bills.Bill {
	t.Helper()
	for _, b := range m.Bills {
		if b.ContractID == contract {
			return b
		}
	}
	t.Fatalf("no bill for contract %s in %s", contract, m.Month.Format("2006-01"))
	return bills.Bill{}
}

func inPreview(m bills.Month, contract string) bool {
	return slices.ContainsFunc(m.Bills, func(b bills.Bill) bool { return b.ContractID == contract })
}

func capOf(t *testing.T, m bills.Month, building string) bills.Cap {
	t.Helper()
	for _, c := range m.Caps {
		if c.BuildingID == building {
			return c
		}
	}
	t.Fatalf("no invoice check for building %s", building)
	return bills.Cap{}
}

func hasProblem(b bills.Bill, r bills.Reason) bool {
	return slices.ContainsFunc(b.Problems, func(p bills.Problem) bool { return p.Reason == r })
}

func problemDetail(b bills.Bill, r bills.Reason) billing.Reason {
	for _, p := range b.Problems {
		if p.Reason == r {
			return p.Detail
		}
	}
	return ""
}

func wantProblem(t *testing.T, what string, b bills.Bill, r bills.Reason, detail billing.Reason) {
	t.Helper()
	if !hasProblem(b, r) || (detail != "" && problemDetail(b, r) != detail) {
		t.Errorf("%s: problems %+v, want %s %s", what, b.Problems, r, detail)
	}
}

func wantNoProblem(t *testing.T, what string, b bills.Bill, r ...bills.Reason) {
	t.Helper()
	for _, p := range b.Problems {
		if len(r) == 0 || slices.Contains(r, p.Reason) {
			t.Errorf("%s: unexpected problem %+v", what, p)
		}
	}
}

func wantBills(t *testing.T, what string, err error, reason bills.Reason) {
	t.Helper()
	var be *bills.Error
	if !errors.As(err, &be) || be.Reason != reason {
		t.Errorf("%s: got %v, want %s", what, err, reason)
	}
}

// lineAmounts maps each line's code (fee name for fees) to its amount.
func lineAmounts(lines []bills.Line) map[string]int64 {
	m := map[string]int64{}
	for _, ln := range lines {
		k := ln.Code
		if ln.FeeName != "" {
			k = ln.FeeName
		}
		m[k] += ln.Amount
	}
	return m
}

func wantLines(t *testing.T, what string, lines []bills.Line, want map[string]int64) {
	t.Helper()
	got := lineAmounts(lines)
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: line %s = %d, want %d (all: %v)", what, k, got[k], v, got)
		}
	}
	if len(got) != len(want) {
		t.Errorf("%s: lines %v, want %v", what, got, want)
	}
}

// invoice enters a first invoice for b and month.
func invoice(t *testing.T, tx pgx.Tx, b string, m time.Time, amount int64) bills.Invoice {
	t.Helper()
	return must[bills.Invoice](t, "save invoice")(bills.SaveInvoice(t.Context(), tx, bills.InvoiceEdit{BuildingID: b, Month: m, KWh: 500, Amount: amount}))
}

func seen(m bills.Month, contracts ...string) []bills.Seen {
	var s []bills.Seen
	for _, b := range m.Bills {
		if slices.Contains(contracts, b.ContractID) {
			s = append(s, bills.Seen{ContractID: b.ContractID, Fingerprint: b.Fingerprint})
		}
	}
	return s
}

// previewAs runs Preview as app for l in a fresh transaction of env.
func previewAs(t *testing.T, env *testdb.Env, l testdb.Landlord, m time.Time) bills.Month {
	t.Helper()
	var got bills.Month
	if err := db.InTx(t.Context(), env.App, l.ID, l.UserID, func(tx pgx.Tx) error {
		var err error
		got, err = bills.Preview(t.Context(), tx, m)
		return err
	}); err != nil {
		t.Fatalf("preview %s: %v", m.Format("2006-01"), err)
	}
	return got
}

func issue(t *testing.T, env *testdb.Env, l testdb.Landlord, r bills.IssueRequest) bills.IssueResult {
	t.Helper()
	res, err := bills.Issue(t.Context(), env.App, l.ID, l.UserID, r)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	return res
}

func liveBills(t *testing.T, env *testdb.Env, l testdb.Landlord, contract string) int {
	t.Helper()
	return readOne[int](t, env, l, `SELECT count(*)::int FROM bills WHERE contract_id = $1 AND voided_at IS NULL`, contract)
}

func skipped(res bills.IssueResult, contract string) bills.Reason {
	for _, s := range res.Skipped {
		if s.ContractID == contract {
			return s.Reason
		}
	}
	return ""
}

func inTx(t *testing.T, env *testdb.Env, l testdb.Landlord, fn func(tx pgx.Tx) error) error {
	t.Helper()
	return db.InTx(t.Context(), env.App, l.ID, l.UserID, fn)
}

// ---- C-06-003: migration and triggers ----

// AC-12: an issued bill, its lines and links never change; nothing is added later; a bill needs a live contract.
func TestBillTriggers(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	h := committedHouse(t, env, l)
	var bill string
	committedSuper(t, env, l, func(tx pgx.Tx) {
		bill = seedBill(t, tx, l, h.a.id, "2027-01-01", rentLine(3_000_000), h.elecLine(240_000))
	})

	tx := settingsTx(t, env, l)
	sqlRefused(t, tx, "42501", `UPDATE bills SET total = 1 WHERE id = $1`, bill)
	sqlRefused(t, tx, "42501", `DELETE FROM bills WHERE id = $1`, bill)
	sqlRefused(t, tx, "42501", `UPDATE bill_lines SET amount = 1 WHERE bill_id = $1`, bill)
	setRole(t, tx, "owner")
	sqlRefused(t, tx, "P0001", `UPDATE bills SET total = 1 WHERE id = $1`, bill)
	sqlRefused(t, tx, "P0001", `DELETE FROM bills WHERE id = $1`, bill)
	sqlRefused(t, tx, "P0001", `UPDATE bill_lines SET amount = 1 WHERE bill_id = $1`, bill)
	sqlRefused(t, tx, "P0001", `DELETE FROM bill_lines WHERE bill_id = $1`, bill)
	// A line or a reading link added in a later transaction than the bill's own.
	sqlRefused(t, tx, "P0001", `INSERT INTO bill_lines (landlord_id, bill_id, position, code, quantity, unit_price, before_vat, vat_bp, amount)
		VALUES ($1, $2, 9, 'rent', '1', 1, 1, 0, 1)`, l.ID, bill)
	sqlRefused(t, tx, "P0001", `INSERT INTO bill_readings (landlord_id, bill_id, contract_id, reading_id, role) VALUES ($1, $2, $3, $4, 'new')`,
		l.ID, bill, h.a.id, h.a.elec[1])
	setRole(t, tx, "app")
	// Voiding once is allowed; a line added in the void's transaction, or a second void, is not.
	fixture(t, tx, `UPDATE bills SET voided_at = now(), voided_by = $2, void_reason = 'wrong_terms' WHERE id = $1`, bill, l.UserID)
	sqlRefused(t, tx, "P0001", `INSERT INTO bill_lines (landlord_id, bill_id, position, code, quantity, unit_price, before_vat, vat_bp, amount)
		VALUES ($1, $2, 9, 'rent', '1', 1, 1, 0, 1)`, l.ID, bill)
	sqlRefused(t, tx, "P0001", `UPDATE bills SET void_reason = 'wrong_reading' WHERE id = $1`, bill)
	// A rule a line used can't be deleted.
	sqlRefused(t, tx, "23503", `DELETE FROM charge_rules WHERE id = $1`, h.elecRule)

	// A bill whose lines don't add up to its total fails at commit.
	err := inSuperTx(t, env, l, func(tx pgx.Tx) error {
		setRole(t, tx, "owner")
		var id string
		if err := tx.QueryRow(t.Context(), `INSERT INTO bills (landlord_id, contract_id, period, type, total, snapshot, issued_by, request_id)
			VALUES ($1, $2, '2027-03-01', 'monthly', 100, '{}', $3, gen_random_uuid()) RETURNING id`, l.ID, h.c.id, l.UserID).Scan(&id); err != nil {
			return err
		}
		_, err := tx.Exec(t.Context(), `INSERT INTO bill_lines (landlord_id, bill_id, position, code, quantity, unit_price, before_vat, vat_bp, amount)
			VALUES ($1, $2, 1, 'rent', '1', 90, 90, 0, 90)`, l.ID, id)
		return err
	})
	if err == nil {
		t.Error("a bill whose lines add up to 90 with a total of 100 committed")
	}
	// A bill for a cancelled or settled contract.
	tx2 := settingsTx(t, env, l)
	setRole(t, tx2, "owner")
	sqlRefused(t, tx2, "P0001", `INSERT INTO bills (landlord_id, contract_id, period, type, total, snapshot, issued_by, request_id)
		VALUES ($1, $2, '2027-01-01', 'monthly', 0, '{}', $3, gen_random_uuid())`, l.ID, h.d.id, l.UserID)
	// A link to another contract's reading.
	setRole(t, tx2, "app")
	other := seedBill(t, tx2, l, h.c.id, "2027-02-01", rentLine(1))
	setRole(t, tx2, "owner")
	sqlRefused(t, tx2, "23503", `INSERT INTO bill_readings (landlord_id, bill_id, contract_id, reading_id, role) VALUES ($1, $2, $3, $4, 'new')`,
		l.ID, other, h.c.id, h.bb.elec[1])
	// A review item names a contract of the invoice's building only, and is never removed, not even with its contract.
	var review string
	if err := tx2.QueryRow(t.Context(), `WITH i AS (INSERT INTO evn_invoices (landlord_id, building_id, period, kwh, amount) VALUES ($1, $2, '2027-01-01', 1, 1) RETURNING id)
		INSERT INTO invoice_reviews (landlord_id, invoice_id, invoice_version, basis, reviewed_by) SELECT $1, id, 1, 'other_checked', $3 FROM i RETURNING id`,
		l.ID, h.b1, l.UserID).Scan(&review); err != nil {
		t.Fatalf("blocked setup: %v", err)
	}
	sqlRefused(t, tx2, "P0001", `INSERT INTO invoice_review_items (landlord_id, review_id, contract_id, amount, covered) VALUES ($1, $2, $3, 0, false)`,
		l.ID, review, h.c.id)
	fixture(t, tx2, `INSERT INTO invoice_review_items (landlord_id, review_id, contract_id, amount, covered) VALUES ($1, $2, $3, 0, false)`,
		l.ID, review, h.bb.id)
	sqlRefused(t, tx2, "P0001", `DELETE FROM invoice_review_items WHERE review_id = $1`, review)
	if got := one1(t, tx2, `SELECT confdeltype::text FROM pg_constraint WHERE conrelid = 'invoice_review_items'::regclass AND confrelid = 'contracts'::regclass`); got != "r" {
		t.Errorf("review item to contract delete action %q, want r (restrict)", got)
	}
	// A reconciliation date outside the month's VAT window.
	sqlRefused(t, tx2, "23514", `INSERT INTO reconciliation_dates (landlord_id, contract_id, period, agreed_on, entered_by) VALUES ($1, $2, '2027-01-01', '2027-02-08', $3)`,
		l.ID, h.a.id, l.UserID)
}

// committedSuper runs fn on the superuser pool acting as app for l, and commits.
func committedSuper(t *testing.T, env *testdb.Env, l testdb.Landlord, fn func(tx pgx.Tx)) {
	t.Helper()
	if err := inSuperTx(t, env, l, func(tx pgx.Tx) error { fn(tx); return nil }); err != nil {
		t.Fatalf("blocked setup: %v", err)
	}
}

func inSuperTx(t *testing.T, env *testdb.Env, l testdb.Landlord, fn func(tx pgx.Tx) error) error {
	t.Helper()
	return pgx.BeginFunc(t.Context(), env.Super, func(tx pgx.Tx) error {
		setRole(t, tx, "app")
		actAs(t, tx, l)
		return fn(tx)
	})
}

// AC-12: migration 10 goes down and up; on 9 a reading save, a cancel and a settle still work; down is refused with a bill.
func TestMigration10(t *testing.T) {
	env := testdb.Throwaway(t)
	ctx := t.Context()
	// The house is built on the latest migration, because today's rental code needs it (bills, deposit_held), then goes down.
	if err := db.Migrate(ctx, env.Owner); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	l := env.NewLandlord(t)
	h := committedHouse(t, env, l)
	if err := db.MigrateTo(ctx, env.Owner, 9); err != nil {
		t.Fatalf("down to 9 with no bill: %v", err)
	}
	// Plain SQL: the restored migration 9 trigger bodies are under test, and today's Go code expects the bills tables and,
	// since row 10, contract_moved_out().
	ok(t, "save on 9", inTx(t, env, l, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE readings r SET value = 1121, version = r.version + 1, edit_id = gen_random_uuid()
			FROM meters m WHERE m.id = r.meter_id AND m.kind = 'electricity' AND r.contract_id = $1 AND r.type = 'monthly'
			AND r.period = '2027-01-01' AND r.version = 1`, h.a.id)
		if err == nil && tag.RowsAffected() != 1 {
			err = fmt.Errorf("%d readings saved, want 1", tag.RowsAffected())
		}
		return err
	}))
	ok(t, "cancel on 9", inTx(t, env, l, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE contracts SET cancelled_at = now(), cancel_reason = 'entered_by_mistake' WHERE id = $1`, h.c.id)
		return err
	}))
	ok(t, "settle on 9", inTx(t, env, l, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE contracts SET moved_out_on = '2027-02-15' WHERE id = $1`, h.bb.id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO paper_settlements (landlord_id, contract_id, moved_out_on, request_id)
			VALUES ($1, $2, '2027-02-15', gen_random_uuid())`, l.ID, h.bb.id)
		return err
	}))
	if err := db.MigrateTo(ctx, env.Owner, 10); err != nil {
		t.Fatalf("up to 10 again: %v", err)
	}
	committedSuper(t, env, l, func(tx pgx.Tx) { seedBill(t, tx, l, h.a.id, "2027-01-01", rentLine(3_000_000)) })
	if err := db.MigrateTo(ctx, env.Owner, 9); err == nil {
		t.Error("down to 9 with a bill: no error")
	}
	if n := readOne[int](t, env, l, `SELECT count(*)::int FROM bills`); n != 1 {
		t.Errorf("after the refused down: %d bills, want 1", n)
	}
}

// ---- C-06-004: preview ----

// AC-1: which contracts, their lines and totals; the preview writes nothing.
func TestBillPreview(t *testing.T) {
	tx, l := billsTx(t)
	h := newBillHouse(t, tx, l)
	withVAT(t, tx, "2027-01-01", "2027-03-01")
	logBefore := count(t, tx, `SELECT count(*)::int FROM activity_log`)
	m := preview(t, tx, jan)
	if inPreview(m, h.d.id) {
		t.Error("a contract settled on paper is in the preview")
	}
	if len(m.Bills) != 3 {
		t.Errorf("%d bills, want A, B and C", len(m.Bills))
	}
	a, b, c := billOf(t, m, h.a.id), billOf(t, m, h.bb.id), billOf(t, m, h.c.id)
	wantLines(t, "A", a.Lines, map[string]int64{billing.CodeRent: 3_000_000, "Điện": 240_000, "Nước": 150_000, "Rác": 20_000, "Wifi": 100_000, "Xe": 100_000})
	if !a.Priced || a.Total != 3_610_000 || !a.Electricity {
		t.Errorf("A: priced %v total %d electricity %v, want true 3.610.000 true", a.Priced, a.Total, a.Electricity)
	}
	if a.RoomCheck == nil || a.RoomCheck.Flat != 240_000 || a.RoomCheck.Comparison != 254_750 || a.RoomCheck.Higher {
		t.Errorf("A room check %+v, want 240.000 against 254.750, not higher", a.RoomCheck)
	}
	wantNoProblem(t, "A", a, bills.ComparisonHeld, bills.RoomCheckUnacked, bills.Rule, bills.Missing)
	wantLines(t, "B", b.Lines, map[string]int64{billing.CodeRent: 2_200_000, "Điện": 60_000, "Nước": 45_000, "Rác": 20_000, "Wifi": 50_000, "Xe": 0})
	if !b.Priced || b.Total != 2_375_000 {
		t.Errorf("B: priced %v total %d, want true 2.375.000", b.Priced, b.Total)
	}
	wantProblem(t, "B (move-in month)", b, bills.ComparisonHeld, billing.PeriodNotRegular)
	if !b.Period.From.Equal(day(2027, 1, 10)) || !b.Period.To.Equal(day(2027, 2, 1)) {
		t.Errorf("B period %v, want 2027-01-10 to 2027-02-01", b.Period)
	}
	wantLines(t, "C", c.Lines, map[string]int64{billing.CodeRent: 2_000_000, "Rác": 30_000})
	if !c.Ready() || c.Total != 2_030_000 || c.Electricity {
		t.Errorf("C: ready %v total %d electricity %v, want true 2.030.000 false", c.Ready(), c.Total, c.Electricity)
	}
	if a.Fingerprint == "" || a.Fingerprint == c.Fingerprint {
		t.Error("fingerprints missing or equal")
	}
	if again := preview(t, tx, jan); billOf(t, again, h.a.id).Fingerprint != a.Fingerprint {
		t.Error("the same preview twice gives another fingerprint")
	}
	if n := count(t, tx, `SELECT count(*)::int FROM activity_log`); n != logBefore {
		t.Errorf("the preview wrote %d log entries", n-logBefore)
	}
	if n := count(t, tx, `SELECT count(*)::int FROM bills`); n != 0 {
		t.Errorf("the preview stored %d bills", n)
	}
}

// AC-2: each problem of FR-4 except the invoice ones, from fixtures.
func TestBillProblems(t *testing.T) {
	tx, l := billsTx(t)
	noJan := lease{room: "E1", start: "2025-01-01", rent: 1_000_000, people: 1, vehicles: 0, category: "student", declared: 1,
		elec: []int64{10, -1, 30}, water: []int64{10, 12, 14}, representName: "Đỗ Thử E1"}
	noRent := lease{room: "E2", start: "2025-01-01", rent: -1, people: 1, vehicles: 0, category: "student", declared: 1,
		elec: []int64{10, 20}, water: []int64{10, 12}, representName: "Đỗ Thử E2"}
	noVehicles := lease{room: "E3", start: "2025-01-01", rent: 1_000_000, people: 1, vehicles: -1, category: "student", declared: 1,
		elec: []int64{10, 20}, water: []int64{10, 12}, representName: "Đỗ Thử E3"}
	noFacts := lease{room: "E4", start: "2025-01-01", rent: 1_000_000, people: 1, vehicles: 0,
		elec: []int64{10, 20}, water: []int64{10, 12}, representName: "Đỗ Thử E4"}
	below := lease{room: "E5", start: "2025-01-01", rent: 1_000_000, people: 1, vehicles: 0, category: "student", declared: 1,
		elec: []int64{100, 90}, water: []int64{10, 12}, representName: "Đỗ Thử E5"}
	high := lease{room: "E6", start: "2025-01-01", rent: 1_000_000, people: 1, vehicles: 0, category: "student", declared: 1,
		elec: []int64{100, 110, 200}, water: []int64{10, 12, 14}, representName: "Đỗ Thử E6"}
	h := newBillHouse(t, tx, l, noJan, noRent, noVehicles, noFacts, below, high)
	withVAT(t, tx, "2027-01-01", "2027-04-01")
	m := preview(t, tx, jan)
	e := func(room string) bills.Bill { return billOf(t, m, h.extra[room].id) }
	wantProblem(t, "missing January electricity", e("E1"), bills.Missing, "")
	if !slices.ContainsFunc(e("E1").Problems, func(p bills.Problem) bool { return p.Reason == bills.Missing && p.Kind == "electricity" }) {
		t.Errorf("missing: %+v, want kind electricity", e("E1").Problems)
	}
	wantProblem(t, "no rent", e("E2"), bills.NoRent, "")
	wantProblem(t, "no vehicles row", e("E3"), bills.Rule, billing.NoCount)
	wantProblem(t, "no EVN facts", e("E4"), bills.ComparisonHeld, billing.CategoryUnknown)
	wantProblem(t, "below previous", e("E5"), bills.BelowPrevious, "")
	if e("E2").Priced || e("E1").Priced {
		t.Error("a bill missing a line is priced")
	}
	febM := preview(t, tx, feb)
	wantProblem(t, "previous missing in February", billOf(t, febM, h.extra["E1"].id), bills.PreviousMissing, "")
	wantProblem(t, "high and not accepted", billOf(t, febM, h.extra["E6"].id), bills.HighUnaccepted, "")
	// No VAT for the window: the room check can't be priced.
	tx2, l2 := billsTx(t)
	h2 := newBillHouse(t, tx2, l2)
	wantProblem(t, "no VAT rate", billOf(t, preview(t, tx2, jan), h2.a.id), bills.ComparisonHeld, billing.NoVATRate)
}

// FIX-01: a flat electricity charge of 0 đ has nothing to compare, so a comparison that can't be priced doesn't hold the bill.
func TestZeroElectricityNotHeld(t *testing.T) {
	tx, l := billsTx(t)
	empty := lease{room: "Z1", start: "2025-06-10", rent: 1_000_000, people: 1, vehicles: 0, category: "student", declared: 1,
		elec: []int64{1000, 1000}, water: []int64{100, 101}, representName: "Trần Thử Z1"}
	used := empty
	used.room, used.elec, used.representName = "Z2", []int64{1000, 1001}, "Trần Thử Z2"
	h := newBillHouse(t, tx, l, empty, used) // no VAT rate: no comparison can be priced
	m := preview(t, tx, jan)
	b := billOf(t, m, h.extra["Z1"].id)
	wantNoProblem(t, "0 kWh", b)
	if !b.Ready() || b.Total != 1_085_000 || b.RoomCheck != nil {
		t.Errorf("0 kWh: ready %v total %d room check %+v, want true 1.085.000 none", b.Ready(), b.Total, b.RoomCheck)
	}
	wantLines(t, "0 kWh", b.Lines, map[string]int64{billing.CodeRent: 1_000_000, "Điện": 0, "Nước": 15_000, "Rác": 20_000, "Wifi": 50_000, "Xe": 0})
	wantProblem(t, "1 kWh", billOf(t, m, h.extra["Z2"].id), bills.ComparisonHeld, billing.NoVATRate) // Q-40 still holds a real charge
}

// AC-3 (preview half): a flat charge above its comparison is held until an acknowledgement with the same amounts.
func TestRoomCheckPreview(t *testing.T) {
	tx, l := billsTx(t)
	over := lease{room: "R1", start: "2025-01-01", rent: 1_000_000, people: 4, vehicles: 0, category: "student", declared: 4,
		elec: []int64{100, 101}, water: []int64{10, 10}, ownElecPrice: 2054, representName: "Hồ Thử R1"}
	h := newBillHouse(t, tx, l, over)
	withVAT(t, tx, "2027-01-01", "2027-03-01")
	r := h.extra["R1"]
	b := billOf(t, preview(t, tx, jan), r.id)
	if b.RoomCheck == nil || b.RoomCheck.Flat != 2054 || b.RoomCheck.Comparison != 2053 || b.RoomCheck.Excess != 1 || !b.RoomCheck.Higher {
		t.Fatalf("room check %+v, want 2.054 against 2.053, excess 1", b.RoomCheck)
	}
	wantProblem(t, "1 đ above", b, bills.RoomCheckUnacked, "")
	fixture(t, tx, `INSERT INTO room_check_acks (landlord_id, contract_id, period, flat_amount, comparison_amount, acked_by)
		VALUES ($1, $2, '2027-01-01', 2054, 2053, $3)`, l.ID, r.id, l.UserID)
	b = billOf(t, preview(t, tx, jan), r.id)
	wantNoProblem(t, "acknowledged", b, bills.RoomCheckUnacked)
	if !b.RoomCheck.Acknowledged {
		t.Error("the acknowledgement isn't shown")
	}
	fixture(t, tx, `UPDATE readings SET value = 102, version = version + 1, edit_id = gen_random_uuid() WHERE id = $1`, r.elec[1])
	wantProblem(t, "amounts changed after the acknowledgement", billOf(t, preview(t, tx, jan), r.id), bills.RoomCheckUnacked, "")
	// A comparison that can't be priced holds the bill; there is nothing to acknowledge.
	b = billOf(t, preview(t, tx, jan), h.bb.id)
	wantProblem(t, "held comparison", b, bills.ComparisonHeld, billing.PeriodNotRegular)
	wantNoProblem(t, "held comparison", b, bills.RoomCheckUnacked)
}

// AC-4 (preview half): a VAT window across a rate's end holds the bill and shows the amount at each confirmed rate.
func TestVATDateHeld(t *testing.T) {
	tx, l := billsTx(t)
	h := newBillHouse(t, tx, l)
	withVAT(t, tx, "2027-01-01", "2027-02-01") // January's window runs 2027-01-31 to 2027-02-07: February has no rate
	a := billOf(t, preview(t, tx, jan), h.a.id)
	wantProblem(t, "window across the rate's end", a, bills.ComparisonHeld, billing.VATDateUnconfirmed)
	if len(a.VATPreview) != 1 || a.VATPreview[0].VATBP != 800 || a.VATPreview[0].Amount != 254_750 {
		t.Errorf("VAT preview %+v, want one 8%% amount of 254.750", a.VATPreview)
	}
	if !a.VATUncovered.Equal(day(2027, 2, 1)) {
		t.Errorf("first day without a rate %v, want 2027-02-01", a.VATUncovered)
	}
}

// AC-1, AC-2: a metered_tiered room is charged its comparison, with no room check; held, the line is missing (FR-3, FR-7).
func TestTieredPreview(t *testing.T) {
	tx, l := billsTx(t)
	tiered := lease{room: "T1", start: "2025-01-01", rent: 3_000_000, people: 2, vehicles: 1, category: "student", declared: 4,
		elec: []int64{1000, 1120}, water: []int64{100, 110}, representName: "Bậc Thử T1"}
	moveIn := lease{room: "T2", start: "2027-01-10", rent: 3_100_000, people: 1, vehicles: 0, category: "student", declared: 1,
		elec: []int64{500, 530}, water: []int64{50, 53}, representName: "Bậc Thử T2"}
	h := newBillHouse(t, tx, l, tiered, moveIn)
	for _, r := range []string{"T1", "T2"} {
		rule(t, tx, l, h.b1, h.elecFee, h.extra[r].room, "metered_tiered", nil, "2027-01-01", "")
	}
	withVAT(t, tx, "2027-01-01", "2027-03-01")
	m := preview(t, tx, jan)
	// 100 × 1.901 + 20 × 2.289 = 235.880 before VAT, × 1,08 = 254.750,4 → 254.750.
	t1 := billOf(t, m, h.extra["T1"].id)
	wantLines(t, "T1", t1.Lines, map[string]int64{billing.CodeRent: 3_000_000, "Điện": 254_750, "Nước": 150_000, "Rác": 20_000, "Wifi": 100_000, "Xe": 100_000})
	if !t1.Priced || t1.Total != 3_624_750 || !t1.Electricity || t1.RoomCheck != nil {
		t.Errorf("T1: priced %v total %d electricity %v room check %+v, want true 3.624.750 true none", t1.Priced, t1.Total, t1.Electricity, t1.RoomCheck)
	}
	if len(t1.Problems) != 1 || t1.Problems[0].Reason != bills.InvoiceMissing {
		t.Errorf("T1 problems %+v, want only the missing invoice", t1.Problems)
	}
	for _, ln := range t1.Lines {
		if ln.FeeName == "Điện" && (ln.Code != billing.CodeMeteredTiered || ln.VATBP != 800 || ln.BeforeVAT != 235_880) {
			t.Errorf("T1 electricity line %+v, want metered_tiered, 8%%, 235.880 before VAT", ln)
		}
	}
	t2 := billOf(t, m, h.extra["T2"].id)
	wantProblem(t, "T2 (move-in month)", t2, bills.Rule, billing.PeriodNotRegular)
	wantNoProblem(t, "T2", t2, bills.ComparisonHeld, bills.RoomCheckUnacked)
	if t2.Priced || t2.RoomCheck != nil || lineAmounts(t2.Lines)["Điện"] != 0 {
		t.Errorf("T2: priced %v room check %+v lines %v, want unpriced with no electricity line", t2.Priced, t2.RoomCheck, lineAmounts(t2.Lines))
	}
}

// ---- C-06-005: invoice and cap ----

// AC-2 (invoice half): the four invoice codes on the bills and the cap.
func TestInvoiceProblems(t *testing.T) {
	tx, l := billsTx(t)
	fam := lease{room: "F1", start: "2025-01-01", rent: 1_000_000, people: 3, vehicles: 0, category: "family", declared: 3,
		elec: []int64{0, 100}, water: []int64{0, 1}, representName: "Gia Đình Thử"}
	h := newBillHouse(t, tx, l, fam)
	withVAT(t, tx, "2027-01-01", "2027-03-01")
	m := preview(t, tx, jan)
	wantProblem(t, "no invoice", billOf(t, m, h.a.id), bills.InvoiceMissing, "")
	if capOf(t, m, h.b1).Status != bills.InvoiceMissing {
		t.Error("cap status isn't invoice_missing")
	}
	inv := invoice(t, tx, h.b1, jan, 300_000) // covered 240.000 ≤ 300.000 < 440.000 with the family's 200.000
	m = preview(t, tx, jan)
	wantProblem(t, "review needed", billOf(t, m, h.a.id), bills.InvoiceReviewNeeded, "")
	must[string](t, "review")(bills.Review(t.Context(), tx, bills.ReviewInput{InvoiceID: inv.ID, Version: inv.Version,
		Covered: map[string]bool{h.extra["F1"].id: false}, Seen: map[string]int64{h.a.id: 240_000, h.extra["F1"].id: 200_000},
		Basis: bills.BasisFamilyPointB}))
	fixture(t, tx, `UPDATE readings SET value = 1125, version = version + 1, edit_id = gen_random_uuid() WHERE id = $1`, h.a.elec[1])
	wantProblem(t, "review stale", billOf(t, preview(t, tx, jan), h.a.id), bills.InvoiceReviewStale, "")
	must[bills.Invoice](t, "correct")(bills.SaveInvoice(t.Context(), tx, bills.InvoiceEdit{BuildingID: h.b1, Month: jan, KWh: 500,
		Amount: 200_000, Version: inv.Version}))
	wantProblem(t, "covered alone above", billOf(t, preview(t, tx, jan), h.a.id), bills.InvoiceExcess, "")
}

// AC-5: no invoice holds a bill with electricity; a bill with none doesn't wait.
func TestInvoiceMissing(t *testing.T) {
	tx, l := billsTx(t)
	h := newBillHouse(t, tx, l)
	withVAT(t, tx, "2027-01-01", "2027-03-01")
	m := preview(t, tx, jan)
	wantProblem(t, "A without an invoice", billOf(t, m, h.a.id), bills.InvoiceMissing, "")
	if c := billOf(t, m, h.c.id); !c.Ready() {
		t.Errorf("C (no electricity) isn't ready: %+v", c.Problems)
	}
	for _, c := range m.Caps {
		if c.BuildingID == h.b2 {
			t.Error("a building without electricity has an invoice check")
		}
	}
}

// AC-6: covered charges equal to the invoice pass; 1 đ over blocks the bills not yet issued.
func TestInvoiceCap(t *testing.T) {
	tx, l := billsTx(t)
	e := lease{room: "S1", start: "2025-01-01", rent: 1_000_000, people: 1, vehicles: 0, category: "worker", declared: 1,
		elec: []int64{0}, water: []int64{0}, representName: "Công Nhân Thử"}
	h := newBillHouse(t, tx, l, e)
	withVAT(t, tx, "2027-01-01", "2027-03-01")
	seedBill(t, tx, l, h.extra["S1"].id, "2027-01-01", rentLine(1_000_000), h.elecLine(100_000))
	inv := invoice(t, tx, h.b1, jan, 340_000) // A's 240.000 + the issued 100.000
	m := preview(t, tx, jan)
	wantNoProblem(t, "equal to the invoice", billOf(t, m, h.a.id), bills.InvoiceExcess, bills.InvoiceMissing, bills.InvoiceReviewNeeded)
	if c := capOf(t, m, h.b1); c.Covered != 340_000 || c.Status != "" {
		t.Errorf("cap %+v, want covered 340.000 passing", c)
	}
	must[bills.Invoice](t, "correct")(bills.SaveInvoice(t.Context(), tx, bills.InvoiceEdit{BuildingID: h.b1, Month: jan, KWh: 500,
		Amount: 339_999, Version: inv.Version}))
	m = preview(t, tx, jan)
	wantProblem(t, "1 đ over", billOf(t, m, h.a.id), bills.InvoiceExcess, "")
	if c := capOf(t, m, h.b1); c.Excess != 1 || c.Status != bills.InvoiceExcess || c.Total != 340_000 {
		t.Errorf("cap %+v, want total 340.000, excess 1", c)
	}
}

// AC-7: a review judges unclear charges only; it releases what it names and goes stale when anything changes.
func TestMixedReview(t *testing.T) {
	tx, l := billsTx(t)
	fam := lease{room: "F1", start: "2025-01-01", rent: 1_000_000, people: 3, vehicles: 0, category: "family", declared: 3,
		elec: []int64{0}, water: []int64{0}, representName: "Gia Đình Thử"}
	h := newBillHouse(t, tx, l, fam)
	withVAT(t, tx, "2027-01-01", "2027-03-01")
	f := h.extra["F1"].id
	seedBill(t, tx, l, f, "2027-01-01", rentLine(1_000_000), h.elecLine(200_000))
	inv := invoice(t, tx, h.b1, jan, 300_000)
	wantProblem(t, "excess with a family charge", billOf(t, preview(t, tx, jan), h.a.id), bills.InvoiceReviewNeeded, "")
	seenAll := map[string]int64{h.a.id: 240_000, f: 200_000}
	// Crafted: a covered student charge marked not covered; a contract outside the invoice.
	_, err := bills.Review(t.Context(), tx, bills.ReviewInput{InvoiceID: inv.ID, Version: inv.Version,
		Covered: map[string]bool{h.a.id: false, f: false}, Seen: seenAll, Basis: bills.BasisOtherChecked})
	wantBills(t, "a covered charge judged", err, bills.NotCovered)
	_, err = bills.Review(t.Context(), tx, bills.ReviewInput{InvoiceID: inv.ID, Version: inv.Version,
		Covered: map[string]bool{f: false, h.c.id: false}, Seen: seenAll, Basis: bills.BasisOtherChecked})
	wantBills(t, "a contract outside the invoice", err, bills.NotCovered)
	_, err = bills.Review(t.Context(), tx, bills.ReviewInput{InvoiceID: inv.ID, Version: inv.Version,
		Covered: map[string]bool{f: false}, Seen: seenAll, Basis: "free text"})
	wantBills(t, "a basis outside the list", err, bills.InvalidInput)
	id := must[string](t, "review")(bills.Review(t.Context(), tx, bills.ReviewInput{InvoiceID: inv.ID, Version: inv.Version,
		Covered: map[string]bool{f: false}, Seen: seenAll, Basis: bills.BasisFamilyPointB}))
	m := preview(t, tx, jan)
	wantNoProblem(t, "reviewed", billOf(t, m, h.a.id), bills.InvoiceReviewNeeded, bills.InvoiceReviewStale, bills.InvoiceExcess)
	if c := capOf(t, m, h.b1); c.ReviewID != id || c.Covered != 240_000 || c.Status != "" {
		t.Errorf("cap %+v, want review %s, covered 240.000, passing", c, id)
	}
	// Covered charges alone above the invoice: blocked, no review.
	must[bills.Invoice](t, "lower invoice")(bills.SaveInvoice(t.Context(), tx, bills.InvoiceEdit{BuildingID: h.b1, Month: jan, KWh: 500,
		Amount: 200_000, Version: inv.Version}))
	if c := capOf(t, preview(t, tx, jan), h.b1); c.Status != bills.InvoiceExcess {
		t.Errorf("covered alone above: status %s, want invoice_excess", c.Status)
	}
	// Each house adds a VAT rate in its own open transaction: the first must end before the second adds an overlapping one.
	_ = tx.Rollback(t.Context())
	// A family marked covered pushes the covered total over: blocked.
	tx2, l2 := billsTx(t)
	h2 := newBillHouse(t, tx2, l2, fam)
	withVAT(t, tx2, "2027-01-01", "2027-03-01")
	f2 := h2.extra["F1"].id
	seedBill(t, tx2, l2, f2, "2027-01-01", rentLine(1_000_000), h2.elecLine(200_000))
	inv2 := invoice(t, tx2, h2.b1, jan, 300_000)
	must[string](t, "review covered")(bills.Review(t.Context(), tx2, bills.ReviewInput{InvoiceID: inv2.ID, Version: inv2.Version,
		Covered: map[string]bool{f2: true}, Seen: map[string]int64{h2.a.id: 240_000, f2: 200_000}, Basis: bills.BasisCheckedWithEVN}))
	wantProblem(t, "covered after review above", billOf(t, preview(t, tx2, jan), h2.a.id), bills.InvoiceExcess, "")
}

// AC-7, AC-19: another landlord's building or a month before the start is not found; a review only where one is needed; only
// the latest review counts, so a superseded one never applies again.
func TestInvoiceReviewRules(t *testing.T) {
	other, l2 := billsTx(t)
	h2 := newBillHouse(t, other, l2)
	tx, l := billsTx(t)
	fam := lease{room: "F1", start: "2025-01-01", rent: 1_000_000, people: 3, vehicles: 0, category: "family", declared: 3,
		elec: []int64{0, 100}, water: []int64{0, 1}, representName: "Gia Đình Thử"}
	h := newBillHouse(t, tx, l, fam)
	withVAT(t, tx, "2027-01-01", "2027-03-01")
	for _, v := range []int{0, 1} {
		_, err := bills.SaveInvoice(t.Context(), tx, bills.InvoiceEdit{BuildingID: h2.b1, Month: jan, KWh: 1, Amount: 1, Version: v})
		wantBills(t, fmt.Sprintf("another landlord's building, version %d", v), err, bills.NotFound)
	}
	_, err := bills.SaveInvoice(t.Context(), tx, bills.InvoiceEdit{BuildingID: h.b1, Month: month(2026, 12), KWh: 1, Amount: 1})
	wantBills(t, "a month before the first period", err, bills.NotFound)

	f := h.extra["F1"].id
	inv := invoice(t, tx, h.b1, jan, 1_000_000) // 240.000 + 200.000 is below: no review
	_, err = bills.Review(t.Context(), tx, bills.ReviewInput{InvoiceID: inv.ID, Version: inv.Version, Covered: map[string]bool{f: false},
		Seen: map[string]int64{h.a.id: 240_000, f: 200_000}, Basis: bills.BasisFamilyPointB})
	wantBills(t, "a review nothing needs", err, bills.Changed)
	inv = must[bills.Invoice](t, "lower")(bills.SaveInvoice(t.Context(), tx, bills.InvoiceEdit{BuildingID: h.b1, Month: jan, KWh: 1, Amount: 300_000, Version: inv.Version}))
	must[string](t, "first review")(bills.Review(t.Context(), tx, bills.ReviewInput{InvoiceID: inv.ID, Version: inv.Version,
		Covered: map[string]bool{f: false}, Seen: map[string]int64{h.a.id: 240_000, f: 200_000}, Basis: bills.BasisFamilyPointB}))
	reading := func(v int) {
		fixture(t, tx, `UPDATE readings SET value = $2, version = version + 1, edit_id = gen_random_uuid() WHERE id = $1`, h.a.elec[1], v)
	}
	reading(1125) // A 250.000
	must[string](t, "second review")(bills.Review(t.Context(), tx, bills.ReviewInput{InvoiceID: inv.ID, Version: inv.Version,
		Covered: map[string]bool{f: true}, Seen: map[string]int64{h.a.id: 250_000, f: 200_000}, Basis: bills.BasisCheckedWithEVN}))
	reading(1120) // back to what the first review saw
	if c := capOf(t, preview(t, tx, jan), h.b1); c.Status != bills.InvoiceReviewStale {
		t.Errorf("cap %+v, want the superseded review not to apply (stale)", c)
	}
}

// AC-8: a stale version is refused with the current values; a correction below issued charges blocks; both are logged.
func TestInvoiceCorrection(t *testing.T) {
	tx, l := billsTx(t)
	h := newBillHouse(t, tx, l)
	withVAT(t, tx, "2027-01-01", "2027-03-01")
	inv := invoice(t, tx, h.b1, jan, 1_000_000)
	if inv.Version != 1 || inv.Amount != 1_000_000 {
		t.Errorf("first entry %+v, want version 1", inv)
	}
	cur, err := bills.SaveInvoice(t.Context(), tx, bills.InvoiceEdit{BuildingID: h.b1, Month: jan, KWh: 1, Amount: 5, Version: 0})
	wantBills(t, "a second first entry", err, bills.Stale)
	if cur.Amount != 1_000_000 || cur.Version != 1 {
		t.Errorf("stale: got %+v, want the current invoice", cur)
	}
	seedBill(t, tx, l, h.bb.id, "2027-01-01", rentLine(2_200_000), h.elecLine(60_000))
	inv = must[bills.Invoice](t, "correct")(bills.SaveInvoice(t.Context(), tx, bills.InvoiceEdit{BuildingID: h.b1, Month: jan, KWh: 20,
		Amount: 50_000, Version: 1}))
	if inv.Version != 2 {
		t.Errorf("corrected version %d, want 2", inv.Version)
	}
	m := preview(t, tx, jan)
	wantProblem(t, "issued charges above the corrected invoice", billOf(t, m, h.a.id), bills.InvoiceExcess, "")
	if c := capOf(t, m, h.b1); c.Status != bills.InvoiceExcess || c.Excess < 10_000 {
		t.Errorf("cap %+v, want the issued excess shown", c)
	}
	if n := count(t, tx, `SELECT count(*)::int FROM activity_log WHERE entity = 'evn_invoices'`); n != 2 {
		t.Errorf("%d invoice log entries, want 2", n)
	}
}

// AC-20: two first saves of one invoice at once: one row; the other is stale with its values.
func TestInvoiceFirstSaveRace(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	h := committedHouse(t, env, l)
	var mu sync.Mutex
	var got []bills.Invoice
	errs := race(t, env, l, func(tx pgx.Tx) error {
		inv, err := bills.SaveInvoice(t.Context(), tx, bills.InvoiceEdit{BuildingID: h.b1, Month: jan, KWh: 10, Amount: 100_000})
		mu.Lock()
		got = append(got, inv)
		mu.Unlock()
		return err
	}, func(tx pgx.Tx) error {
		inv, err := bills.SaveInvoice(t.Context(), tx, bills.InvoiceEdit{BuildingID: h.b1, Month: jan, KWh: 20, Amount: 200_000})
		mu.Lock()
		got = append(got, inv)
		mu.Unlock()
		return err
	})
	if wins(errs) != 1 {
		t.Fatalf("results %v, want one saved and one stale", errs)
	}
	for _, err := range errs {
		if err != nil {
			wantBills(t, "the second first save", err, bills.Stale)
		}
	}
	if n := readOne[int](t, env, l, `SELECT count(*)::int FROM evn_invoices`); n != 1 {
		t.Errorf("%d invoices, want 1", n)
	}
	_ = got
}

// ---- C-06-006: issue ----

// AC-9: one request issues once; retries and other sessions add nothing; a stopped batch finishes on retry; a request id is
// for one month.
func TestIssueOnce(t *testing.T) {
	env := vatEnv(t)
	l := env.NewLandlord(t)
	h := committedHouse(t, env, l)
	ok(t, "invoice", inTx(t, env, l, func(tx pgx.Tx) error { invoice(t, tx, h.b1, jan, 10_000_000); return nil }))
	m := previewAs(t, env, l, jan)
	ready := seen(m, h.a.id, h.c.id)
	if len(ready) != 2 {
		t.Fatalf("ready %v, want A and C", ready)
	}
	// A stopped batch: the request's first run got only C through; the retry issues A, not C again.
	req := bills.IssueRequest{RequestID: newUUID(t, nil), Month: jan}
	first := issue(t, env, l, bills.IssueRequest{RequestID: req.RequestID, Month: jan, Bills: seen(m, h.c.id)})
	req.Bills = ready
	all := issue(t, env, l, req)
	if len(all.Issued) != 2 || !slices.Contains(all.Issued, first.Issued[0]) {
		t.Errorf("retry issued %v, want A and the C of the first run %v", all.Issued, first.Issued)
	}
	again := issue(t, env, l, req)
	if !slices.Equal(slices.Sorted(slices.Values(again.Issued)), slices.Sorted(slices.Values(all.Issued))) {
		t.Errorf("a retry gives %v, want %v", again.Issued, all.Issued)
	}
	// Two sessions at once with their own request ids.
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := range 2 {
		wg.Go(func() {
			_, errs[i] = bills.Issue(context.Background(), env.App, l.ID, l.UserID, bills.IssueRequest{RequestID: newUUID(t, nil), Month: jan, Bills: ready})
		})
	}
	wg.Wait()
	for _, c := range []string{h.a.id, h.c.id} {
		if n := liveBills(t, env, l, c); n != 1 {
			t.Errorf("contract %s: %d live bills, want 1", c, n)
		}
	}
	_, err := bills.Issue(t.Context(), env.App, l.ID, l.UserID, bills.IssueRequest{RequestID: req.RequestID, Month: feb, Bills: ready})
	wantBills(t, "the request id for another month", err, bills.RequestReused)
}

// AC-9, AC-19: a double tap at once with one request id issues once and both get the same bills; another landlord's contract
// is not found; a contract listed twice is refused. The snapshot keeps the comparison and the fee names.
func TestIssueDoubleTap(t *testing.T) {
	env := vatEnv(t)
	l := env.NewLandlord(t)
	h := committedHouse(t, env, l)
	ok(t, "invoice", inTx(t, env, l, func(tx pgx.Tx) error { invoice(t, tx, h.b1, jan, 10_000_000); return nil }))
	ready := seen(previewAs(t, env, l, jan), h.a.id, h.c.id)
	req := bills.IssueRequest{RequestID: newUUID(t, nil), Month: jan, Bills: ready}
	results := make([]bills.IssueResult, 2)
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := range 2 {
		wg.Go(func() { results[i], errs[i] = bills.Issue(context.Background(), env.App, l.ID, l.UserID, req) })
	}
	wg.Wait()
	for i := range 2 {
		if errs[i] != nil || len(results[i].Issued) != 2 || len(results[i].Skipped) != 0 {
			t.Errorf("tap %d: %+v %v, want both bills and no skip", i, results[i], errs[i])
		}
	}
	if !slices.Equal(slices.Sorted(slices.Values(results[0].Issued)), slices.Sorted(slices.Values(results[1].Issued))) {
		t.Errorf("the two taps returned %v and %v, want the same bills", results[0].Issued, results[1].Issued)
	}
	for _, c := range []string{h.a.id, h.c.id} {
		if n := liveBills(t, env, l, c); n != 1 {
			t.Errorf("contract %s: %d live bills, want 1", c, n)
		}
	}
	if got := readOne[string](t, env, l, `SELECT jsonb_array_length(snapshot->'comparison') || ' ' || (snapshot->'lines'->1->>'fee_name')
		FROM bills WHERE contract_id = $1`, h.a.id); got != "1 Điện" {
		t.Errorf("A's snapshot: comparison lines and second line's fee %q, want 1 Điện", got)
	}
	l2 := env.NewLandlord(t)
	committedHouse(t, env, l2)
	_, err := bills.Issue(t.Context(), env.App, l2.ID, l2.UserID, bills.IssueRequest{RequestID: newUUID(t, nil), Month: jan,
		Bills: []bills.Seen{{ContractID: h.c.id, Fingerprint: "x"}}})
	wantBills(t, "another landlord's contract", err, bills.NotFound)
	_, err = bills.Issue(t.Context(), env.App, l.ID, l.UserID, bills.IssueRequest{RequestID: newUUID(t, nil), Month: jan,
		Bills: []bills.Seen{{ContractID: h.c.id, Fingerprint: "x"}, {ContractID: h.c.id, Fingerprint: "y"}}})
	wantBills(t, "a contract twice", err, bills.InvalidInput)
}

// AC-5: a bill with no electricity issues without an invoice.
func TestIssueNoElectricity(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	h := committedHouse(t, env, l)
	res := issue(t, env, l, bills.IssueRequest{RequestID: newUUID(t, nil), Month: jan, Bills: seen(previewAs(t, env, l, jan), h.c.id)})
	if len(res.Issued) != 1 {
		t.Fatalf("issued %v skipped %v, want C", res.Issued, res.Skipped)
	}
	if got := readOne[int64](t, env, l, `SELECT total FROM bills WHERE id = $1`, res.Issued[0]); got != 2_030_000 {
		t.Errorf("C's total %d, want 2.030.000", got)
	}
}

// AC-6: two batches that each pass alone but not together: exactly one passes.
func TestInvoiceCapRace(t *testing.T) {
	env := vatEnv(t)
	l := env.NewLandlord(t)
	twin := leaseA
	twin.room, twin.representName = "P9", "Trần Thử Sinh Đôi"
	h := committedHouse(t, env, l, twin)
	e := h.extra["P9"].id
	ok(t, "invoice", inTx(t, env, l, func(tx pgx.Tx) error { invoice(t, tx, h.b1, jan, 300_000); return nil }))
	m := previewAs(t, env, l, jan)
	results := make([]bills.IssueResult, 2)
	var wg sync.WaitGroup
	for i, c := range []string{h.a.id, e} {
		wg.Go(func() {
			results[i], _ = bills.Issue(context.Background(), env.App, l.ID, l.UserID, bills.IssueRequest{RequestID: newUUID(t, nil), Month: jan, Bills: seen(m, c)})
		})
	}
	wg.Wait()
	if n := len(results[0].Issued) + len(results[1].Issued); n != 1 {
		t.Errorf("%d bills issued, want exactly one under a 300.000 invoice", n)
	}
	if skipped(results[0], h.a.id) != bills.InvoiceExcess && skipped(results[1], e) != bills.InvoiceExcess {
		t.Errorf("skips %v %v, want one invoice_excess", results[0].Skipped, results[1].Skipped)
	}
}

// AC-10: what she saw changed, even with the same total: skipped, the others issue.
func TestIssueChanged(t *testing.T) {
	env := vatEnv(t)
	l := env.NewLandlord(t)
	h := committedHouse(t, env, l)
	ok(t, "invoice", inTx(t, env, l, func(tx pgx.Tx) error { invoice(t, tx, h.b1, jan, 10_000_000); return nil }))
	m := previewAs(t, env, l, jan)
	// +15 kWh (30.000) and −2 m³ (−30.000): the same total.
	committed(t, env, l, func(tx pgx.Tx) {
		fixture(t, tx, `UPDATE readings SET value = 1135, version = version + 1, edit_id = gen_random_uuid() WHERE id = $1`, h.a.elec[1])
		fixture(t, tx, `UPDATE readings SET value = 108, version = version + 1, edit_id = gen_random_uuid() WHERE id = $1`, h.a.water[1])
	})
	if billOf(t, previewAs(t, env, l, jan), h.a.id).Total != billOf(t, m, h.a.id).Total {
		t.Fatal("blocked: the fixture should keep A's total")
	}
	res := issue(t, env, l, bills.IssueRequest{RequestID: newUUID(t, nil), Month: jan, Bills: seen(m, h.a.id, h.c.id)})
	if skipped(res, h.a.id) != bills.Changed || len(res.Issued) != 1 {
		t.Errorf("issued %v skipped %v, want C issued and A changed", res.Issued, res.Skipped)
	}
}

// AC-10: issuing racing a reading save, a cancel and a settle: the later sees the earlier, no deadlock.
func TestIssueRaces(t *testing.T) {
	env := vatEnv(t)
	l := env.NewLandlord(t)
	twin := leaseA
	twin.room, twin.representName = "P9", "Trần Thử Sinh Đôi"
	third := leaseA
	third.room, third.representName = "P7", "Trần Thử Ba"
	h := committedHouse(t, env, l, twin, third)
	ok(t, "invoice", inTx(t, env, l, func(tx pgx.Tx) error { invoice(t, tx, h.b1, jan, 10_000_000); return nil }))
	// Issue and cancel truly at once: exactly one of them wins, whichever locks the contract first.
	p7 := h.extra["P7"].id
	sawP7 := seen(previewAs(t, env, l, jan), p7)
	var raced bills.IssueResult
	var cancelErr error
	var wg sync.WaitGroup
	wg.Go(func() {
		raced, _ = bills.Issue(context.Background(), env.App, l.ID, l.UserID, bills.IssueRequest{RequestID: newUUID(t, nil), Month: jan, Bills: sawP7})
	})
	wg.Go(func() {
		cancelErr = inTx(t, env, l, func(tx pgx.Tx) error {
			return rental.CancelContract(context.Background(), tx, p7, rental.CancelMistake)
		})
	})
	wg.Wait()
	if (len(raced.Issued) == 1) == (cancelErr == nil) {
		t.Errorf("issue %+v and cancel %v at once: want exactly one to win", raced, cancelErr)
	}
	var m bills.Month
	// holdThenIssue runs hold in an open transaction, starts the issue, waits, then commits hold.
	holdThenIssue := func(what string, hold func(tx pgx.Tx) error, contracts ...string) bills.IssueResult {
		t.Helper()
		ctx := t.Context()
		tx, err := env.App.Begin(ctx)
		if err != nil {
			t.Fatalf("begin: %v", err)
		}
		actAs(t, tx, l)
		if err := hold(tx); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatalf("%s: %v", what, err)
		}
		m = previewAs(t, env, l, jan)
		done := make(chan bills.IssueResult, 1)
		go func() {
			res, _ := bills.Issue(context.Background(), env.App, l.ID, l.UserID, bills.IssueRequest{RequestID: newUUID(t, nil), Month: jan, Bills: seen(m, contracts...)})
			done <- res
		}()
		time.Sleep(300 * time.Millisecond)
		if err := tx.Commit(ctx); err != nil {
			t.Fatalf("%s commit: %v", what, err)
		}
		select {
		case res := <-done:
			return res
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: the issue never finished", what)
		}
		return bills.IssueResult{}
	}
	res := holdThenIssue("reading save", func(tx pgx.Tx) error {
		_, err := readings.Save(t.Context(), tx, readings.Edit{ContractID: h.a.id, Kind: "electricity", Month: jan, Version: 1,
			EditID: newUUID(t, tx), Value: i64(1121), Today: day(2027, 2, 3)})
		return err
	}, h.a.id)
	if skipped(res, h.a.id) != bills.Changed {
		t.Errorf("after a reading save: %+v, want A changed", res)
	}
	res = holdThenIssue("cancel", func(tx pgx.Tx) error { return rental.CancelContract(t.Context(), tx, h.c.id, rental.CancelMistake) }, h.c.id)
	if len(res.Issued) != 0 {
		t.Errorf("a cancelled contract got a bill: %+v", res)
	}
	res = holdThenIssue("settle", func(tx pgx.Tx) error { settleOn(t, tx, h.a.id, day(2027, 1, 25)); return nil }, h.a.id)
	if len(res.Issued) != 0 {
		t.Errorf("a settled contract got a bill: %+v", res)
	}
	// The other order: an issued bill makes the save, cancel and settle wait and then refuse.
	p9 := h.extra["P9"].id
	res = issue(t, env, l, bills.IssueRequest{RequestID: newUUID(t, nil), Month: jan, Bills: seen(previewAs(t, env, l, jan), p9)})
	if len(res.Issued) != 1 {
		t.Fatalf("P9 not issued: %+v", res)
	}
	err := inTx(t, env, l, func(tx pgx.Tx) error { return rental.CancelContract(t.Context(), tx, p9, rental.CancelMistake) })
	if err == nil {
		t.Error("a contract with a live bill was cancelled")
	}
}

// AC-11: an issued bill locks its readings, through the save and the route; the month before is locked by the month after.
func TestReadingsLockedByBill(t *testing.T) {
	env := vatEnv(t)
	s := newServer(t, opts{env: env, clock: &clock{t: time.Date(2027, 3, 3, 12, 0, 0, 0, billing.VN)}})
	l, br := signedIn(t, s)
	two := leaseA
	two.room, two.elec, two.water, two.representName = "P8", []int64{1000, 1120, 1240}, []int64{100, 110, 120}, "Trần Thử Hai Tháng"
	h := committedHouse(t, env, l, two)
	c := h.extra["P8"]
	ok(t, "invoice", inTx(t, env, l, func(tx pgx.Tx) error { invoice(t, tx, h.b1, feb, 10_000_000); return nil }))
	res := issue(t, env, l, bills.IssueRequest{RequestID: newUUID(t, nil), Month: feb, Bills: seen(previewAs(t, env, l, feb), c.id)})
	if len(res.Issued) != 1 {
		t.Fatalf("February not issued: %+v", res)
	}
	save := func(m time.Time, v int, value int64) error {
		return inTx(t, env, l, func(tx pgx.Tx) error {
			r, err := readings.Save(t.Context(), tx, readings.Edit{ContractID: c.id, Kind: "electricity", Month: m, Version: v,
				EditID: newUUID(t, tx), Value: i64(value), Today: day(2027, 3, 3)})
			if err == nil && r.Status != readings.LockedCell {
				return errors.New("status " + string(r.Status))
			}
			return err
		})
	}
	ok(t, "February's new reading is locked", save(feb, 1, 1250))
	ok(t, "January's, February's previous, is locked", save(jan, 1, 1121))
	r, _ := br.saveCell(cellForm(c.id, "electricity", "2027-02", 1, "1250", nil))
	wantStatus(t, r, 409)
}

// AC-3 (store half): an acknowledgement is stored only with the current amounts.
func TestRoomCheckAck(t *testing.T) {
	tx, l := billsTx(t)
	over := lease{room: "R1", start: "2025-01-01", rent: 1_000_000, people: 4, vehicles: 0, category: "student", declared: 4,
		elec: []int64{100, 101}, water: []int64{10, 10}, ownElecPrice: 2054, representName: "Hồ Thử R1"}
	h := newBillHouse(t, tx, l, over)
	withVAT(t, tx, "2027-01-01", "2027-03-01")
	r := h.extra["R1"].id
	wantBills(t, "crafted amounts", bills.Acknowledge(t.Context(), tx, r, jan, 2000, 2053), bills.Changed)
	ok(t, "acknowledge", bills.Acknowledge(t.Context(), tx, r, jan, 2054, 2053))
	wantNoProblem(t, "acknowledged", billOf(t, preview(t, tx, jan), r), bills.RoomCheckUnacked)
	wantBills(t, "nothing to acknowledge", bills.Acknowledge(t.Context(), tx, h.a.id, jan, 240_000, 254_750), bills.Changed)
}

// AC-15: an override shows and is frozen with the normal rent; refused once the month has a live bill.
func TestRentOverride(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	h := committedHouse(t, env, l)
	ok(t, "override", inTx(t, env, l, func(tx pgx.Tx) error {
		return bills.SetOverride(t.Context(), tx, h.c.id, jan, 1_500_000, bills.OverrideAgreedDiscount)
	}))
	wantBills(t, "a reason outside the list", inTx(t, env, l, func(tx pgx.Tx) error {
		return bills.SetOverride(t.Context(), tx, h.c.id, jan, 1_500_000, "vì thương")
	}), bills.InvalidInput)
	c := billOf(t, previewAs(t, env, l, jan), h.c.id)
	if c.Total != 1_530_000 {
		t.Errorf("total with the override %d, want 1.530.000", c.Total)
	}
	res := issue(t, env, l, bills.IssueRequest{RequestID: newUUID(t, nil), Month: jan, Bills: []bills.Seen{{ContractID: c.ContractID, Fingerprint: c.Fingerprint}}})
	if len(res.Issued) != 1 {
		t.Fatalf("not issued: %+v", res)
	}
	var stored bills.Issued
	ok(t, "load", inTx(t, env, l, func(tx pgx.Tx) error {
		var err error
		stored, err = bills.Load(t.Context(), tx, res.Issued[0])
		return err
	}))
	for _, ln := range stored.Lines {
		if ln.Code == billing.CodeRent && (ln.Amount != 1_500_000 || ln.NormalRent != 2_000_000) {
			t.Errorf("rent line %+v, want 1.500.000 with the normal 2.000.000", ln)
		}
	}
	wantBills(t, "override with a live bill", inTx(t, env, l, func(tx pgx.Tx) error {
		return bills.SetOverride(t.Context(), tx, h.c.id, jan, 1_000_000, bills.OverrideOther)
	}), bills.BillLive)
}

// AC-4 (store half): a reconciliation date is stored and logged but never releases the bill; outside the window it is refused.
func TestReconciliationDate(t *testing.T) {
	tx, l := billsTx(t)
	h := newBillHouse(t, tx, l)
	withVAT(t, tx, "2027-01-01", "2027-02-01")
	ok(t, "date", bills.SetReconciliationDate(t.Context(), tx, h.a.id, jan, day(2027, 2, 3)))
	a := billOf(t, preview(t, tx, jan), h.a.id)
	wantProblem(t, "still held until Q-18", a, bills.ComparisonHeld, billing.VATDateUnconfirmed)
	if !a.ReconciliationDate.Equal(day(2027, 2, 3)) {
		t.Errorf("date shown %v, want 2027-02-03", a.ReconciliationDate)
	}
	wantBills(t, "outside the window", bills.SetReconciliationDate(t.Context(), tx, h.a.id, jan, day(2027, 2, 10)), bills.OutsideWindow)
	if n := count(t, tx, `SELECT count(*)::int FROM activity_log WHERE entity = 'reconciliation_dates'`); n != 1 {
		t.Errorf("%d log entries, want 1", n)
	}
}

// ---- C-06-007: void, adjustments, contract rules ----

func issueC(t *testing.T, env *testdb.Env, l testdb.Landlord, h *billHouse, m time.Time, req string) string {
	t.Helper()
	res := issue(t, env, l, bills.IssueRequest{RequestID: req, Month: m, Bills: seen(previewAs(t, env, l, m), h.c.id)})
	if len(res.Issued) != 1 {
		t.Fatalf("C not issued: %+v", res)
	}
	return res.Issued[0]
}

func loadBill(t *testing.T, env *testdb.Env, l testdb.Landlord, id string) bills.Issued {
	t.Helper()
	var b bills.Issued
	ok(t, "load bill", inTx(t, env, l, func(tx pgx.Tx) error { var err error; b, err = bills.Load(t.Context(), tx, id); return err }))
	return b
}

// AC-13: a voided bill stays with its adjustments listed; the reissue records what it replaces.
func TestVoid(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	h := committedHouse(t, env, l)
	id := issueC(t, env, l, h, jan, newUUID(t, nil))
	ok(t, "adjust", inTx(t, env, l, func(tx pgx.Tx) error {
		_, err := bills.Adjust(t.Context(), tx, bills.AdjustInput{RequestID: newUUID(t, tx), BillID: id, Reason: bills.AdjustDiscount, Amount: -50_000})
		return err
	}))
	wantBills(t, "a void reason outside the list", inTx(t, env, l, func(tx pgx.Tx) error { return bills.Void(t.Context(), tx, id, "vì sao") }), bills.InvalidInput)
	ok(t, "void", inTx(t, env, l, func(tx pgx.Tx) error { return bills.Void(t.Context(), tx, id, bills.VoidWrongTerms) }))
	wantBills(t, "void again", inTx(t, env, l, func(tx pgx.Tx) error { return bills.Void(t.Context(), tx, id, bills.VoidWrongTerms) }), bills.Voided)
	old := loadBill(t, env, l, id)
	if old.VoidedAt.IsZero() || old.VoidReason != bills.VoidWrongTerms || len(old.Adjustments) != 1 {
		t.Errorf("voided bill %+v, want voided with its one adjustment", old)
	}
	again := issueC(t, env, l, h, jan, newUUID(t, nil))
	if nb := loadBill(t, env, l, again); nb.ReplacesID != id || len(nb.Adjustments) != 0 {
		t.Errorf("reissue %+v, want replaces %s and no adjustment", nb, id)
	}
}

// AC-11 (void half): voiding unlocks a reading unless another live bill links it.
func TestVoidUnlocks(t *testing.T) {
	env := vatEnv(t)
	l := env.NewLandlord(t)
	two := leaseA
	two.room, two.elec, two.water, two.representName = "P8", []int64{1000, 1120, 1240}, []int64{100, 110, 120}, "Trần Thử Hai Tháng"
	h := committedHouse(t, env, l, two)
	c := h.extra["P8"]
	var ids []string
	for _, m := range []time.Time{jan, feb} {
		ok(t, "invoice", inTx(t, env, l, func(tx pgx.Tx) error { invoice(t, tx, h.b1, m, 10_000_000); return nil }))
		res := issue(t, env, l, bills.IssueRequest{RequestID: newUUID(t, nil), Month: m, Bills: seen(previewAs(t, env, l, m), c.id)})
		if len(res.Issued) != 1 {
			t.Fatalf("%s not issued: %+v", m.Format("2006-01"), res)
		}
		ids = append(ids, res.Issued[0])
	}
	locked := func(reading string) bool {
		return readOne[bool](t, env, l, `SELECT reading_locked($1)`, reading)
	}
	ok(t, "void January", inTx(t, env, l, func(tx pgx.Tx) error { return bills.Void(t.Context(), tx, ids[0], bills.VoidWrongReading) }))
	if locked(c.elec[0]) {
		t.Error("January's start is still locked after its only bill was voided")
	}
	if !locked(c.elec[1]) {
		t.Error("January's new reading, February's previous, was unlocked")
	}
	ok(t, "void February", inTx(t, env, l, func(tx pgx.Tx) error { return bills.Void(t.Context(), tx, ids[1], bills.VoidWrongReading) }))
	if locked(c.elec[1]) || locked(c.elec[2]) {
		t.Error("readings still locked with no live bill")
	}
}

// AC-9 (void half): an old request retried after a void doesn't reissue.
func TestVoidThenRetry(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	h := committedHouse(t, env, l)
	req := newUUID(t, nil)
	m := previewAs(t, env, l, jan)
	id := issueC(t, env, l, h, jan, req)
	ok(t, "void", inTx(t, env, l, func(tx pgx.Tx) error { return bills.Void(t.Context(), tx, id, bills.VoidIssuedByMistake) }))
	res := issue(t, env, l, bills.IssueRequest{RequestID: req, Month: jan, Bills: seen(m, h.c.id)})
	if liveBills(t, env, l, h.c.id) != 0 || skipped(res, h.c.id) != bills.Voided {
		t.Errorf("the old request after a void: %+v, want C skipped voided and no live bill", res)
	}
}

// AC-7 (void half): voiding a reviewed charge makes the review stale.
func TestReviewStaleAfterVoid(t *testing.T) {
	tx, l := billsTx(t)
	fam := lease{room: "F1", start: "2025-01-01", rent: 1_000_000, people: 3, vehicles: 0, category: "family", declared: 3,
		elec: []int64{0}, water: []int64{0}, representName: "Gia Đình Thử"}
	// A second family room keeps the total above the invoice after the void, so the review matters and must go stale.
	fam2 := lease{room: "F2", start: "2025-01-01", rent: 1_000_000, people: 2, vehicles: 0, category: "family", declared: 2,
		elec: []int64{0, 50}, water: []int64{0, 0}, representName: "Gia Đình Mẫu"}
	h := newBillHouse(t, tx, l, fam, fam2)
	withVAT(t, tx, "2027-01-01", "2027-03-01")
	f := h.extra["F1"].id
	f2 := h.extra["F2"].id
	fb := seedBill(t, tx, l, f, "2027-01-01", rentLine(1_000_000), h.elecLine(200_000))
	inv := invoice(t, tx, h.b1, jan, 300_000)
	must[string](t, "review")(bills.Review(t.Context(), tx, bills.ReviewInput{InvoiceID: inv.ID, Version: inv.Version,
		Covered: map[string]bool{f: false, f2: false}, Seen: map[string]int64{h.a.id: 240_000, f: 200_000, f2: 100_000}, Basis: bills.BasisFamilyPointB}))
	ok(t, "void", bills.Void(t.Context(), tx, fb, bills.VoidWrongReading))
	if c := capOf(t, preview(t, tx, jan), h.b1); c.Status != bills.InvoiceReviewStale {
		t.Errorf("cap %+v after a void, want %s", c, bills.InvoiceReviewStale)
	}
}

// AC-8 (void half): after a correction below issued charges, voiding and reissuing lower clears the block.
func TestCorrectionReissue(t *testing.T) {
	tx, l := billsTx(t)
	h := newBillHouse(t, tx, l)
	withVAT(t, tx, "2027-01-01", "2027-03-01")
	ab := seedBill(t, tx, l, h.a.id, "2027-01-01", rentLine(3_000_000), h.elecLine(240_000))
	inv := invoice(t, tx, h.b1, jan, 240_000)
	must[bills.Invoice](t, "correct")(bills.SaveInvoice(t.Context(), tx, bills.InvoiceEdit{BuildingID: h.b1, Month: jan, KWh: 100,
		Amount: 200_000, Version: inv.Version}))
	if c := capOf(t, preview(t, tx, jan), h.b1); c.Status != bills.InvoiceExcess {
		t.Fatalf("cap %+v, want blocked", c)
	}
	ok(t, "void", bills.Void(t.Context(), tx, ab, bills.VoidWrongReading))
	fixture(t, tx, `UPDATE readings SET value = 1100, version = version + 1, edit_id = gen_random_uuid() WHERE id = $1`, h.a.elec[1])
	m := preview(t, tx, jan)
	if c := capOf(t, m, h.b1); c.Status != "" {
		t.Errorf("cap %+v after void and a lower reading, want passing", c)
	}
	wantNoProblem(t, "A after the fix", billOf(t, m, h.a.id), bills.InvoiceExcess)
}

// AC-14: adjustments: retries count once, the bound holds, no electricity reason.
func TestAdjustments(t *testing.T) {
	tx, l := billsTx(t)
	h := newBillHouse(t, tx, l)
	id := seedBill(t, tx, l, h.c.id, "2027-01-01", rentLine(2_000_000), seedLine{"per_room", "", "", 30_000})
	adj := func(req, reason string, amount int64) (string, error) {
		return bills.Adjust(t.Context(), tx, bills.AdjustInput{RequestID: req, BillID: id, Reason: reason, Amount: amount})
	}
	req := newUUID(t, tx)
	first := must[string](t, "discount")(adj(req, bills.AdjustDiscount, -50_000))
	if again := must[string](t, "retry")(adj(req, bills.AdjustDiscount, -50_000)); again != first {
		t.Errorf("retry gave %s, want %s", again, first)
	}
	_, err := adj(req, bills.AdjustDiscount, -40_000)
	wantBills(t, "the same id with another amount", err, bills.RequestReused)
	_, err = adj(newUUID(t, tx), "electricity", -10_000)
	wantBills(t, "an electricity reason", err, bills.InvalidInput)
	_, err = adj(newUUID(t, tx), bills.AdjustOtherFee, 0)
	wantBills(t, "zero", err, bills.InvalidInput)
	_, err = adj(newUUID(t, tx), bills.AdjustOtherFee, 1_000_000_001)
	wantBills(t, "too large", err, bills.InvalidInput)
	must[string](t, "positive")(adj(newUUID(t, tx), bills.AdjustOtherFee, 20_000))
	_, err = adj(newUUID(t, tx), bills.AdjustDiscount, -2_000_001) // 2.030.000 − 50.000 + 20.000 = 2.000.000
	wantBills(t, "below 0", err, bills.BelowZero)
	must[string](t, "down to 0")(adj(newUUID(t, tx), bills.AdjustDiscount, -2_000_000))
	if n := count(t, tx, `SELECT count(*)::int FROM adjustments WHERE bill_id = $1`, id); n != 3 {
		t.Errorf("%d adjustments, want 3", n)
	}
	ok(t, "void", bills.Void(t.Context(), tx, id, bills.VoidWrongTerms))
	_, err = adj(newUUID(t, tx), bills.AdjustOtherFee, 10_000)
	wantBills(t, "on a voided bill", err, bills.Voided)
}

// AC-14: adjustments and voids race each other and a settle; none lands on a voided bill or a settled contract.
func TestAdjustmentRaces(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	h := committedHouse(t, env, l)
	var id string
	committedSuper(t, env, l, func(tx pgx.Tx) { id = seedBill(t, tx, l, h.c.id, "2027-01-01", rentLine(100_000)) })
	adjust := func(amount int64) func(pgx.Tx) error {
		return func(tx pgx.Tx) error {
			_, err := bills.Adjust(t.Context(), tx, bills.AdjustInput{RequestID: newUUID(t, tx), BillID: id, Reason: bills.AdjustDiscount, Amount: amount})
			return err
		}
	}
	if errs := race(t, env, l, adjust(-60_000), adjust(-60_000)); wins(errs) != 1 {
		t.Errorf("two −60.000 on 100.000: %v, want one", errs)
	}
	// One request id on two bills of different contracts at once: one lands, the other is RequestReused, not a raw 23505.
	var other string
	committedSuper(t, env, l, func(tx pgx.Tx) { other = seedBill(t, tx, l, h.a.id, "2027-01-01", rentLine(100_000)) })
	shared := newUUID(t, nil)
	on := func(bill string) func(pgx.Tx) error {
		return func(tx pgx.Tx) error {
			_, err := bills.Adjust(t.Context(), tx, bills.AdjustInput{RequestID: shared, BillID: bill, Reason: bills.AdjustDiscount, Amount: -1_000})
			return err
		}
	}
	errs := race(t, env, l, on(id), on(other))
	if wins(errs) != 1 {
		t.Errorf("one request id on two contracts: %v, want one", errs)
	}
	for _, err := range errs {
		if err != nil {
			wantBills(t, "the request id on the other contract", err, bills.RequestReused)
		}
	}
	void := func(tx pgx.Tx) error { return bills.Void(t.Context(), tx, id, bills.VoidWrongTerms) }
	first, second := inOrder(t, env, l, void, adjust(-1_000))
	ok(t, "void first", first)
	wantBills(t, "adjust after the void", second, bills.Voided)

	// Settle, then adjust or void, on a fresh bill.
	l3 := env.NewLandlord(t)
	h3 := committedHouse(t, env, l3)
	var id3 string
	committedSuper(t, env, l3, func(tx pgx.Tx) { id3 = seedBill(t, tx, l3, h3.c.id, "2027-01-01", rentLine(100_000)) })
	before := newUUID(t, nil)
	retry := func() (string, error) {
		var got string
		err := inTx(t, env, l3, func(tx pgx.Tx) error {
			var err error
			got, err = bills.Adjust(t.Context(), tx, bills.AdjustInput{RequestID: before, BillID: id3, Reason: bills.AdjustDiscount, Amount: -2_000})
			return err
		})
		return got, err
	}
	kept := must[string](t, "adjust before the settle")(retry())
	settle := func(tx pgx.Tx) error { settleOn(t, tx, h3.c.id, day(2027, 2, 15)); return nil }
	adjust3 := func(tx pgx.Tx) error {
		_, err := bills.Adjust(t.Context(), tx, bills.AdjustInput{RequestID: newUUID(t, tx), BillID: id3, Reason: bills.AdjustDiscount, Amount: -1_000})
		return err
	}
	first, second = inOrder(t, env, l3, settle, adjust3)
	ok(t, "settle first", first)
	wantBills(t, "adjust after the settle", second, bills.Settled)
	if got, err := retry(); err != nil || got != kept {
		t.Errorf("retry after the settle: %s, %v; want %s", got, err, kept)
	}
	wantBills(t, "void after the settle", inTx(t, env, l3, func(tx pgx.Tx) error { return bills.Void(t.Context(), tx, id3, bills.VoidWrongTerms) }), bills.Settled)
}

// AC-16: cancel, delete and settle with bills; a settled contract is closed; a never-billed contract still deletes.
func TestContractRulesWithBills(t *testing.T) {
	tx, l := billsTx(t)
	extra := lease{room: "N1", start: "2025-01-01", rent: 1_000_000, people: 1, vehicles: 0, category: "student", declared: 1,
		elec: []int64{0, 10}, water: []int64{0, 1}, representName: "Ngô Thử N1"}
	fresh := lease{room: "N2", start: "2027-01-05", rent: 1_000_000, people: 1, vehicles: 0, category: "student", declared: 1,
		elec: []int64{0}, water: []int64{0}, representName: "Ngô Thử N2"}
	h := newBillHouse(t, tx, l, extra, fresh)
	cb := seedBill(t, tx, l, h.c.id, "2027-01-01", rentLine(2_000_000))
	sp0, _ := tx.Begin(t.Context()) // a refusal from a trigger would abort the transaction
	if err := rental.CancelContract(t.Context(), sp0, h.c.id, rental.CancelMistake); !isRental(err, rental.BillLive) {
		t.Errorf("cancel with a live bill: %v, want bill_live", err)
	}
	_ = sp0.Rollback(t.Context())
	// Settle with a move-out in a billed month, by the function and by a direct insert.
	sp, _ := tx.Begin(t.Context())
	st := must[rental.DepositState](t, "state")(rental.LoadDeposit(t.Context(), sp, h.c.id))
	if _, err := rental.Settle(t.Context(), sp, rental.Settlement{RequestID: newUUID(t, sp), ContractID: h.c.id, MoveOut: day(2027, 1, 20),
		SeenHeld: st.Held, SeenLastEntry: st.LastEntryID}); !isRental(err, rental.BillLive) {
		t.Errorf("settle with a move-out in a billed month: %v, want bill_live", err)
	}
	_ = sp.Rollback(t.Context())
	sqlRefused(t, tx, "P0001", `INSERT INTO paper_settlements (landlord_id, contract_id, moved_out_on, request_id)
		VALUES ($1, $2, '2027-01-20', gen_random_uuid())`, l.ID, h.c.id)
	// Delete with only a voided bill.
	ok(t, "void", bills.Void(t.Context(), tx, cb, bills.VoidWrongTerms))
	if err := rental.DeleteContract(t.Context(), tx, h.c.id); err == nil {
		t.Error("a contract with a voided bill was deleted")
	}
	// A contract settled on paper takes no void or adjustment.
	nb := seedBill(t, tx, l, h.extra["N1"].id, "2027-01-01", rentLine(1_000_000))
	settleOn(t, tx, h.extra["N1"].id, day(2027, 2, 10))
	wantBills(t, "void on a settled contract", bills.Void(t.Context(), tx, nb, bills.VoidWrongTerms), bills.Settled)
	_, err := bills.Adjust(t.Context(), tx, bills.AdjustInput{RequestID: newUUID(t, tx), BillID: nb, Reason: bills.AdjustDiscount, Amount: -1})
	wantBills(t, "adjust on a settled contract", err, bills.Settled)
	// A never-billed contract with an override and an acknowledgement deletes.
	n2 := h.extra["N2"].id
	fixture(t, tx, `INSERT INTO rent_overrides (landlord_id, contract_id, period, amount, reason) VALUES ($1, $2, '2027-01-01', 1, 'other')`, l.ID, n2)
	fixture(t, tx, `INSERT INTO room_check_acks (landlord_id, contract_id, period, flat_amount, comparison_amount, acked_by)
		VALUES ($1, $2, '2027-01-01', 2, 1, $3)`, l.ID, n2, l.UserID)
	ok(t, "delete a never-billed contract", rental.DeleteContract(t.Context(), tx, n2))
}

// AC-18: every change adds one log entry in its transaction, with the amounts before and after.
func TestBillsLog(t *testing.T) {
	tx, l := billsTx(t)
	fam := lease{room: "F1", start: "2025-01-01", rent: 1_000_000, people: 3, vehicles: 0, category: "family", declared: 3,
		elec: []int64{0}, water: []int64{0}, representName: "Gia Đình Thử"}
	over := lease{room: "R1", start: "2025-01-01", rent: 1_000_000, people: 4, vehicles: 0, category: "student", declared: 4,
		elec: []int64{100, 101}, water: []int64{10, 10}, ownElecPrice: 2054, representName: "Hồ Thử R1"}
	h := newBillHouse(t, tx, l, fam, over)
	withVAT(t, tx, "2027-01-01", "2027-03-01")
	logs := func(entity string) int {
		return count(t, tx, `SELECT count(*)::int FROM activity_log WHERE entity = $1`, entity)
	}
	inv := invoice(t, tx, h.b1, jan, 300_000)
	inv = must[bills.Invoice](t, "correct")(bills.SaveInvoice(t.Context(), tx, bills.InvoiceEdit{BuildingID: h.b1, Month: jan, KWh: 400, Amount: 310_000, Version: inv.Version}))
	if got := one1(t, tx, `SELECT (before->>'amount') || ' ' || (after->>'amount') FROM activity_log WHERE entity = 'evn_invoices' AND action = 'update'`); got != "300000 310000" {
		t.Errorf("invoice correction logged %q, want before 300000 and after 310000", got)
	}
	f := h.extra["F1"].id
	fb := seedBill(t, tx, l, f, "2027-01-01", rentLine(1_000_000), h.elecLine(200_000))
	ok(t, "ack", bills.Acknowledge(t.Context(), tx, h.extra["R1"].id, jan, 2054, 2053))
	must[string](t, "review")(bills.Review(t.Context(), tx, bills.ReviewInput{InvoiceID: inv.ID, Version: inv.Version,
		Covered: map[string]bool{f: false}, Seen: map[string]int64{h.a.id: 240_000, f: 200_000, h.extra["R1"].id: 2054}, Basis: bills.BasisFamilyPointB}))
	ok(t, "override", bills.SetOverride(t.Context(), tx, h.a.id, jan, 2_900_000, bills.OverrideAgreedDiscount))
	must[string](t, "adjust")(bills.Adjust(t.Context(), tx, bills.AdjustInput{RequestID: newUUID(t, tx), BillID: fb, Reason: bills.AdjustDiscount, Amount: -10_000}))
	ok(t, "void", bills.Void(t.Context(), tx, fb, bills.VoidWrongReading))
	for entity, want := range map[string]int{"evn_invoices": 2, "invoice_reviews": 1, "room_check_acks": 1, "rent_overrides": 1,
		"invoice_review_items": 3, "adjustments": 1, "bills": 2} { // the bill's insert and its void
		if n := logs(entity); n != want {
			t.Errorf("%s: %d log entries, want %d", entity, n, want)
		}
	}
	if got := one1(t, tx, `SELECT after->>'amount' FROM activity_log WHERE entity = 'adjustments'`); got != "-10000" {
		t.Errorf("adjustment logged amount %q, want -10000", got)
	}
}

func isRental(err error, r rental.Reason) bool {
	var re *rental.Error
	return errors.As(err, &re) && re.Reason == r
}

func one1(t *testing.T, tx pgx.Tx, sql string, args ...any) string {
	t.Helper()
	var v *string
	if err := tx.QueryRow(t.Context(), sql, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	if v == nil {
		return ""
	}
	return *v
}

// FIX-09: two issues that start before the building has an invoice still wait for each other, so its first save between their
// locks and their checks can't let both pass.
func TestInvoiceCapRaceFirstInvoice(t *testing.T) {
	env := vatEnv(t)
	l := env.NewLandlord(t)
	twin := leaseA
	twin.room, twin.representName = "P9", "Trần Thử Sinh Đôi"
	h := committedHouse(t, env, l, twin)
	pair := []string{h.a.id, h.extra["P9"].id}
	m := previewAs(t, env, l, jan)
	hold := must[pgx.Tx](t, "hold")(env.Super.Begin(t.Context()))
	defer func() { _ = hold.Rollback(context.Background()) }()
	fixture(t, hold, `SELECT 1 FROM contracts WHERE id = ANY($1::uuid[]) FOR UPDATE`, pair)
	results := make([]bills.IssueResult, 2)
	var wg sync.WaitGroup
	for i, c := range pair {
		wg.Go(func() {
			results[i], _ = bills.Issue(context.Background(), env.App, l.ID, l.UserID, bills.IssueRequest{RequestID: newUUID(t, nil), Month: jan, Bills: seen(m, c)})
		})
	}
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) { // both wait on a lock
		var n int
		ok(t, "waiting", env.Super.QueryRow(t.Context(), `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&n))
		if n == 2 {
			break
		}
	}
	ok(t, "invoice", inTx(t, env, l, func(tx pgx.Tx) error { invoice(t, tx, h.b1, jan, 300_000); return nil }))
	ok(t, "release", hold.Rollback(t.Context()))
	wg.Wait()
	if n := len(results[0].Issued) + len(results[1].Issued); n != 1 {
		t.Errorf("%d bills of 240.000 issued under a 300.000 invoice, want 1; skipped %v %v", n, results[0].Skipped, results[1].Skipped)
	}
}

// FIX-08: a charge whose facts say covered counts as covered even when an older review said it isn't.
func TestReviewThenFactsCovered(t *testing.T) {
	fam := lease{room: "F1", start: "2025-01-01", rent: 1_000_000, people: 3, category: "family", declared: 3,
		elec: []int64{0, 25}, water: []int64{0, 1}, representName: "Gia Đình Thử"}
	fam2 := fam
	fam2.room, fam2.representName, fam2.elec = "F2", "Gia Đình Thử Hai", []int64{0, 50}
	tx, l, h := payHouse(t, fam, fam2)
	withVAT(t, tx, "2027-01-01", "2027-03-01")
	seedBill(t, tx, l, h.bb.id, "2027-01-01", rentLine(1000))
	f, g := h.extra["F1"].id, h.extra["F2"].id
	inv := invoice(t, tx, h.b1, jan, 350_000)
	must[string](t, "review")(bills.Review(t.Context(), tx, bills.ReviewInput{InvoiceID: inv.ID, Version: inv.Version,
		Covered: map[string]bool{f: false, g: true}, Seen: map[string]int64{h.a.id: 240_000, f: 50_000, g: 100_000}, Basis: bills.BasisCheckedWithEVN}))
	if c := capOf(t, preview(t, tx, jan), h.b1); c.Status != "" || c.Covered != 340_000 {
		t.Fatalf("reviewed: %q, covered %d; want passing with 340.000", c.Status, c.Covered)
	}
	yes, no, three := true, false, int64(3)
	ok(t, "F1 is a student", rental.ChangeFacts(t.Context(), tx, f, day(2027, 1, 20),
		rental.Facts{Category: billing.Student, FullyDeclared: &yes, DeclaredPeople: &three, DirectSupplier: &no}))
	if c := capOf(t, preview(t, tx, jan), h.b1); c.Status != bills.InvoiceExcess || c.Covered != 390_000 || c.Excess != 40_000 {
		t.Errorf("after the facts changed: %q, covered %d, excess %d; want invoice_excess, 390.000, 40.000", c.Status, c.Covered, c.Excess)
	}
}
