package acceptance

// SPEC-07 acceptance tests (C-07-001). Each test function belongs to the card that turns it green (PLAN-07 §1): 003 the
// migration and triggers, 004 balance and who owes, 005 payments and reversals, 006 deposit applications; 007's HTTP tests are
// in payments_web_test.go. Invented people and numbers only.
//
// Fixtures are bills_test.go's house (newBillHouse): first app month 2027-01, contracts A (P1), B (P2, moved in 2027-01-10)
// and C (Q1, building "Nhà Không Điện") open, D settled on paper. Bills are seeded issued bills (seedBill, as owner in the
// test's transaction), so most tests run in one rolled-back transaction; refusals run in savepoints. Races, the deferred
// pairing trigger and the migration commit, on a fresh landlord (committedHouse, committedSuper for bills). "Today" is
// 2027-02-03 (payDay); dates are checked in Go against it (FR-4), never by the database clock.

import (
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/cleonvoid/rent-rooms-management/internal/bills"
	"github.com/cleonvoid/rent-rooms-management/internal/db"
	"github.com/cleonvoid/rent-rooms-management/internal/payments"
	"github.com/cleonvoid/rent-rooms-management/internal/rental"
	"github.com/cleonvoid/rent-rooms-management/internal/testdb"
)

var payDay = day(2027, 2, 3)

// Reasons row 7 adds to rental (C-07-005, C-07-006); named here as strings so the skeleton needs no rental change.
const (
	rentalPaymentLive      = rental.Reason("payment_live")      // cancel refused while a payment isn't reversed
	rentalApplicationEntry = rental.Reason("application_entry") // ReverseDeposit on an applied entry: use payments
	rentalBelowApplied     = rental.Reason("below_applied")     // a reversal that would leave less held than applied
)

// payHouse is the bill house in a rolled-back transaction, with extra leases in building 1.
func payHouse(t *testing.T, extra ...lease) (pgx.Tx, testdb.Landlord, *billHouse) {
	t.Helper()
	tx, l := billsTx(t)
	return tx, l, newBillHouse(t, tx, l, extra...)
}

// plainLease is an existing contract with only rent, for payment tests that need more contracts.
func plainLease(room string) lease {
	return lease{room: room, start: "2025-01-01", rent: 1_000_000, people: 1, vehicles: 0, representName: "Người Thử " + room}
}

// cash is a cash payment received today, with a fresh request id.
func cash(contract string, amount int64) payments.NewPayment {
	return payments.NewPayment{RequestID: newUUID(nil, nil), ContractID: contract, Method: payments.MethodCash, Amount: amount,
		ReceivedOn: payDay, Today: payDay}
}

func pay(t *testing.T, tx pgx.Tx, p payments.NewPayment) string {
	t.Helper()
	return must[string](t, "record payment")(payments.Record(t.Context(), tx, p))
}

// payCredit records p, confirming whatever credit it asks for.
func payCredit(t *testing.T, tx pgx.Tx, p payments.NewPayment) string {
	t.Helper()
	_, err := payments.Record(t.Context(), tx, p)
	var pe *payments.Error
	if errors.As(err, &pe) && pe.Reason == payments.ConfirmCredit {
		p.Confirmed = pe.Credit
		return pay(t, tx, p)
	}
	if err != nil {
		t.Fatalf("record payment: %v", err)
	}
	t.Fatal("record payment: saved without asking to confirm credit")
	return ""
}

func wantPay(t *testing.T, what string, err error, reason payments.Reason) {
	t.Helper()
	var pe *payments.Error
	if !errors.As(err, &pe) || pe.Reason != reason {
		t.Errorf("%s: got %v, want %s", what, err, reason)
	}
}

func acctOf(t *testing.T, tx pgx.Tx, contract string) payments.Account {
	t.Helper()
	return must[payments.Account](t, "load account")(payments.Load(t.Context(), tx, contract))
}

func heldOf(t *testing.T, tx pgx.Tx, contract string) int64 {
	t.Helper()
	return must[rental.DepositState](t, "deposit state")(rental.LoadDeposit(t.Context(), tx, contract)).Held
}

// receive records a received deposit through rental and returns its entry id.
func receive(t *testing.T, tx pgx.Tx, contract string, amount int64) string {
	t.Helper()
	return must[string](t, "receive deposit")(rental.AddDeposit(t.Context(), tx, rental.NewDeposit{RequestID: newUUID(t, tx),
		ContractID: contract, Type: "received", Amount: amount, On: day(2027, 1, 5)}))
}

// apply applies amount of c's deposit with the form's current figures and returns the payment id.
func apply(t *testing.T, tx pgx.Tx, c string, amount int64) string {
	t.Helper()
	return must[string](t, "apply deposit")(payments.ApplyDeposit(t.Context(), tx, application(t, tx, c, amount)))
}

func application(t *testing.T, tx pgx.Tx, c string, amount int64) payments.Application {
	t.Helper()
	return payments.Application{RequestID: newUUID(t, tx), ContractID: c, Amount: amount, Today: payDay,
		SeenHeld: heldOf(t, tx, c), SeenBalance: acctOf(t, tx, c).Balance}
}

// inSavepoint runs fn in a savepoint that is rolled back, so a refusal doesn't abort tx.
func inSavepoint(t *testing.T, tx pgx.Tx, fn func(sp pgx.Tx) error) error {
	t.Helper()
	sp, err := tx.Begin(t.Context())
	if err != nil {
		t.Fatalf("savepoint: %v", err)
	}
	defer func() { _ = sp.Rollback(t.Context()) }()
	return fn(sp)
}

// deferredRefused runs sql in a savepoint, then fires the deferred checks; it fails unless one of them refuses.
func deferredRefused(t *testing.T, tx pgx.Tx, what, sql string, args ...any) {
	t.Helper()
	err := inSavepoint(t, tx, func(sp pgx.Tx) error {
		if _, err := sp.Exec(t.Context(), sql, args...); err != nil {
			return err
		}
		_, err := sp.Exec(t.Context(), `SET CONSTRAINTS ALL IMMEDIATE`)
		return err
	})
	if err == nil {
		t.Errorf("%s: accepted", what)
	}
}

func status(t *testing.T, a payments.Account, bill string) payments.BillStatus {
	t.Helper()
	for _, b := range a.Bills {
		if b.BillID == bill {
			return b
		}
	}
	t.Fatalf("bill %s isn't among the live bills %+v", bill, a.Bills)
	return payments.BillStatus{}
}

func wantLeft(t *testing.T, what string, a payments.Account, bill string, left int64) {
	t.Helper()
	if got := status(t, a, bill); got.Left != left {
		t.Errorf("%s: %d đ left, want %d (%+v)", what, got.Left, left, got)
	}
}

func wantBalance(t *testing.T, what string, a payments.Account, want int64) {
	t.Helper()
	if a.Balance != want {
		t.Errorf("%s: balance %d, want %d", what, a.Balance, want)
	}
}

func adjust(t *testing.T, tx pgx.Tx, bill string, amount int64) {
	t.Helper()
	must[string](t, "adjust")(bills.Adjust(t.Context(), tx, bills.AdjustInput{RequestID: newUUID(t, tx), BillID: bill,
		Reason: bills.AdjustDiscount, Amount: amount}))
}

// insertPayment is a payment written straight into the table as app; method "deposit" needs entry.
const insertPayment = `INSERT INTO payments (landlord_id, contract_id, amount, method, received_on, reverses_id, deposit_entry_id, request_id, recorded_by)
	VALUES ($1, $2, $3, $4, '2027-02-03', nullif($5, '')::uuid, nullif($6, '')::uuid, gen_random_uuid(), $7)`

// insertEntry is a deposit entry written straight into the table as app.
const insertEntry = `INSERT INTO deposit_entries (landlord_id, contract_id, type, amount, entry_date, reverses_id, request_id)
	VALUES ($1, $2, $3, $4, '2027-02-03', nullif($5, '')::uuid, gen_random_uuid()) RETURNING id`

// ---- C-07-003: migration and triggers ----

// AC-9: an application and its payment, and their reversals, are written together or not at all (checked at commit).
func TestPairingTrigger(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	h := committedHouse(t, env, l)
	c := h.c.id
	committed(t, env, l, func(tx pgx.Tx) { entryRow(t, tx, l, c, "received", 3_000_000, "") })
	write := func(fn func(tx pgx.Tx) error) error { return inTx(t, env, l, fn) }
	entry := func(tx pgx.Tx, typ string, amount int64, reverses string) (string, error) {
		var id string
		err := tx.QueryRow(t.Context(), insertEntry, l.ID, c, typ, amount, reverses).Scan(&id)
		return id, err
	}
	payment := func(tx pgx.Tx, amount int64, method, reverses, entryID string) error {
		_, err := tx.Exec(t.Context(), insertPayment, l.ID, c, amount, method, reverses, entryID, l.UserID)
		return err
	}
	if err := write(func(tx pgx.Tx) error { _, err := entry(tx, "applied", 1_000_000, ""); return err }); err == nil {
		t.Error("an applied entry without its payment committed")
	}
	if err := write(func(tx pgx.Tx) error {
		id, err := entry(tx, "applied", 1_000_000, "")
		if err != nil {
			return err
		}
		return payment(tx, 900_000, payments.MethodDeposit, "", id)
	}); err == nil {
		t.Error("a deposit payment of another amount than its applied entry committed")
	}
	var applied, depositPay string
	ok(t, "an applied entry with its payment", write(func(tx pgx.Tx) error {
		var err error
		if applied, err = entry(tx, "applied", 1_000_000, ""); err != nil {
			return err
		}
		if err := payment(tx, 1_000_000, payments.MethodDeposit, "", applied); err != nil {
			return err
		}
		return tx.QueryRow(t.Context(), `SELECT id::text FROM payments WHERE deposit_entry_id = $1`, applied).Scan(&depositPay)
	}))
	if err := write(func(tx pgx.Tx) error {
		_, err := tx.Exec(t.Context(), insertPayment, l.ID, c, 1_000_000, payments.MethodDeposit, depositPay, "", l.UserID)
		return err
	}); err == nil {
		t.Error("a deposit payment's reversal without the deposit reversal committed")
	}
	if err := write(func(tx pgx.Tx) error { _, err := entry(tx, "reversal", 1_000_000, applied); return err }); err == nil {
		t.Error("an applied entry's reversal without the payment reversal committed")
	}
	ok(t, "both reversals together", write(func(tx pgx.Tx) error {
		rev, err := entry(tx, "reversal", 1_000_000, applied)
		if err != nil {
			return err
		}
		return payment(tx, 1_000_000, payments.MethodDeposit, depositPay, rev)
	}))
	if err := write(func(tx pgx.Tx) error {
		id, err := entry(tx, "applied", 500_000, "")
		if err != nil {
			return err
		}
		return payment(tx, 500_000, payments.MethodCash, "", id)
	}); err == nil {
		t.Error("a cash payment linking a deposit entry committed")
	}
	if n := readOne[int](t, env, l, `SELECT count(*)::int FROM payments`); n != 2 {
		t.Errorf("%d payments, want 2 (the application and its reversal)", n)
	}
}

// AC-10: the database refuses any deposit entry that leaves held below 0, with one formula (deposit_held).
func TestDepositHeldTrigger(t *testing.T) {
	tx, l, h := payHouse(t)
	c := h.c.id
	received := entryRow(t, tx, l, c, "received", 3_000_000, "")
	sqlRefused(t, tx, "P0001", insertEntry, l.ID, c, "applied", 4_000_000, "")
	insertID(t, tx, insertEntry, l.ID, c, "applied", 1_000_000, "")
	sqlRefused(t, tx, "P0001", insertEntry, l.ID, c, "reversal", 3_000_000, received)
	var held int64
	if err := tx.QueryRow(t.Context(), `SELECT deposit_held($1)`, c).Scan(&held); err != nil || held != 2_000_000 {
		t.Errorf("deposit_held: %d, %v; want 2.000.000", held, err)
	}
}

// AC-19, §3 Data: migration 11 goes down and up; on 10 the held rule of cancel still holds; Down is refused with a payment.
func TestMigration11(t *testing.T) {
	env := testdb.Throwaway(t)
	ctx := t.Context()
	if err := db.Migrate(ctx, env.Owner); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	l := env.NewLandlord(t)
	h := committedHouse(t, env, l, plainLease("P7"))
	only := h.extra["P7"].id // a deposit and no bill: only the held rule can stop its cancel
	committed(t, env, l, func(tx pgx.Tx) { entryRow(t, tx, l, only, "received", 2_000_000, "") })
	committedSuper(t, env, l, func(tx pgx.Tx) { seedBill(t, tx, l, h.c.id, "2027-01-01", rentLine(2_000_000)) })
	if err := db.MigrateTo(ctx, env.Owner, 10); err != nil {
		t.Fatalf("down to 10 with no payment: %v", err)
	}
	if err := inTx(t, env, l, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE contracts SET cancelled_at = now(), cancel_reason = 'entered_by_mistake' WHERE id = $1`, only)
		return err
	}); err == nil {
		t.Error("on 10, a contract holding a deposit was cancelled")
	}
	if err := db.Migrate(ctx, env.Owner); err != nil {
		t.Fatalf("up to 11 again: %v", err)
	}
	ok(t, "a payment", inTx(t, env, l, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, insertPayment, l.ID, h.c.id, 500_000, payments.MethodCash, "", "", l.UserID)
		return err
	}))
	if err := db.MigrateTo(ctx, env.Owner, 10); err == nil {
		t.Error("down to 10 with a payment: no error")
	}
	if n := readOne[int](t, env, l, `SELECT count(*)::int FROM payments`); n != 1 {
		t.Errorf("after the refused down: %d payments, want 1", n)
	}
	ok(t, "an application", inTx(t, env, l, func(tx pgx.Tx) error {
		var id string
		if err := tx.QueryRow(ctx, insertEntry, l.ID, only, "applied", 1_000_000, "").Scan(&id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO payments (landlord_id, contract_id, amount, method, received_on, deposit_entry_id, request_id, recorded_by)
			VALUES ($1, $2, 1000000, 'deposit', '2027-02-03', $3, gen_random_uuid(), $4)`, l.ID, only, id, l.UserID)
		return err
	}))
	if err := db.MigrateTo(ctx, env.Owner, 10); err == nil {
		t.Error("down to 10 with an applied entry: no error")
	}
}

// ---- C-07-004: balance, spread and who owes ----

// AC-1: balance and oldest-first spread; nothing stores either.
func TestBalanceSpread(t *testing.T) {
	tx, l, h := payHouse(t)
	c := h.c.id
	jan := seedBill(t, tx, l, c, "2027-01-01", rentLine(1_000_000))
	feb := seedBill(t, tx, l, c, "2027-02-01", rentLine(1_200_000))
	adjust(t, tx, feb, -100_000)
	wantBalance(t, "before paying", acctOf(t, tx, c), 2_100_000)
	pay(t, tx, cash(c, 1_500_000))
	a := acctOf(t, tx, c)
	wantBalance(t, "after 1.500.000", a, 600_000)
	if s := status(t, a, jan); !s.IsPaid() || s.Due != 1_000_000 {
		t.Errorf("January %+v, want paid, due 1.000.000", s)
	}
	if s := status(t, a, feb); s.Due != 1_100_000 || s.Paid != 500_000 || s.Left != 600_000 {
		t.Errorf("February %+v, want due 1.100.000, paid 500.000, 600.000 left", s)
	}
	if len(a.Bills) != 2 || a.Bills[0].BillID != jan {
		t.Errorf("bills %+v, want January then February", a.Bills)
	}
	mar := seedBill(t, tx, l, c, "2027-03-01", rentLine(500_000))
	pay(t, tx, cash(c, 1_000_000))
	a = acctOf(t, tx, c)
	wantBalance(t, "three bills", a, 100_000)
	wantLeft(t, "February after the second payment", a, feb, 0)
	if s := status(t, a, mar); s.Paid != 400_000 || s.Left != 100_000 {
		t.Errorf("March %+v, want 400.000 paid, 100.000 left", s)
	}
	zero := seedBill(t, tx, l, h.a.id, "2027-01-01", rentLine(0))
	if s := status(t, acctOf(t, tx, h.a.id), zero); !s.IsPaid() {
		t.Errorf("a 0 đ bill %+v, want paid", s)
	}
	if n := count(t, tx, `SELECT count(*)::int FROM information_schema.columns WHERE table_name = 'payments'
		AND column_name IN ('bill_id', 'balance', 'paid', 'left_amount')`); n != 0 {
		t.Errorf("payments has %d bill or balance columns, want 0", n)
	}
	_, err := payments.Load(t.Context(), tx, "00000000-0000-7000-8000-000000000000") // no such contract, or another landlord's
	wantPay(t, "an unknown contract's account", err, payments.NotFound)
}

// AC-2: a void moves the money on; a reissue takes it back; credit pays a new bill first.
func TestSpreadAfterVoid(t *testing.T) {
	tx, l, h := payHouse(t)
	c := h.c.id
	jan := seedBill(t, tx, l, c, "2027-01-01", rentLine(1_000_000))
	feb := seedBill(t, tx, l, c, "2027-02-01", rentLine(1_200_000))
	adjust(t, tx, feb, -100_000)
	pay(t, tx, cash(c, 1_500_000))
	ok(t, "void January", bills.Void(t.Context(), tx, jan, bills.VoidWrongTerms))
	a := acctOf(t, tx, c)
	wantBalance(t, "after voiding January", a, -400_000)
	if a.Credit() != 400_000 || len(a.Bills) != 1 {
		t.Errorf("credit %d, %d live bills; want 400.000 and February only", a.Credit(), len(a.Bills))
	}
	wantLeft(t, "February after the void", a, feb, 0)
	jan2 := seedBill(t, tx, l, c, "2027-01-01", rentLine(900_000))
	a = acctOf(t, tx, c)
	wantBalance(t, "after reissuing January at 900.000", a, 500_000)
	wantLeft(t, "the reissued January", a, jan2, 0)
	wantLeft(t, "February", a, feb, 500_000)
	payCredit(t, tx, cash(c, 800_000))
	mar := seedBill(t, tx, l, c, "2027-03-01", rentLine(1_000_000))
	wantLeft(t, "a new bill after 300.000 credit", acctOf(t, tx, c), mar, 700_000)
}

// AC-15: who owes, in order; credit and closed contracts aren't listed; Home's count and total.
func TestOwes(t *testing.T) {
	tx, l, h := payHouse(t, plainLease("P5"), plainLease("P6"), plainLease("P8"))
	seedBill(t, tx, l, h.a.id, "2027-01-01", rentLine(3_000_000))
	pay(t, tx, cash(h.a.id, 1_000_000)) // A owes 2.000.000 since January
	seedBill(t, tx, l, h.bb.id, "2027-02-01", rentLine(500_000))
	seedBill(t, tx, l, h.c.id, "2027-02-01", rentLine(2_030_000))
	p5 := h.extra["P5"].id
	seedBill(t, tx, l, p5, "2027-01-01", rentLine(1_000_000))
	payCredit(t, tx, cash(p5, 1_200_000)) // credit: not listed
	p6 := h.extra["P6"].id
	seedBill(t, tx, l, p6, "2027-02-01", rentLine(700_000))
	p8 := h.extra["P8"].id
	seedBill(t, tx, l, p8, "2027-01-01", rentLine(900_000))
	settleOn(t, tx, p8, day(2027, 2, 10)) // settled with debt: not listed
	got := must[[]payments.Owing](t, "owes")(payments.Owes(t.Context(), tx, payDay))
	var order []string
	for _, o := range got {
		order = append(order, o.ContractID)
	}
	want := []string{h.c.id, h.a.id, h.bb.id, p6} // "Nhà Không Điện" before "Nhà Phiếu"; January before February; P2 before P6
	if !slicesEqual(order, want) {
		t.Errorf("Who owes order %v, want %v (C, A, B, P6)", order, want)
	}
	for _, o := range got {
		if o.ContractID == h.a.id && (o.Balance != 2_000_000 || !o.Oldest.Equal(jan) || o.Representative != leaseA.representName || o.RoomName != "P1") {
			t.Errorf("A's row %+v, want 2.000.000 since January, %s, P1", o, leaseA.representName)
		}
	}
	home := must[payments.HomeLine](t, "home")(payments.Home(t.Context(), tx, payDay))
	if home.Rooms != 4 || home.Total != 2_000_000+500_000+2_030_000+700_000 {
		t.Errorf("Home %+v, want 4 rooms owing 5.230.000", home)
	}
}

func slicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// ---- C-07-005: payments and reversals ----

// AC-3: above what is owed asks to confirm the credit, with the part this payment adds and the credit after it.
func TestCreditConfirmation(t *testing.T) {
	tx, l, h := payHouse(t)
	seedBill(t, tx, l, h.c.id, "2027-01-01", rentLine(1_000_000))
	pay(t, tx, cash(h.c.id, 1_000_000)) // exact: no confirmation
	seedBill(t, tx, l, h.a.id, "2027-01-01", rentLine(3_000_000))
	before := count(t, tx, `SELECT count(*)::int FROM payments`)
	over := cash(h.a.id, 3_000_001)
	_, err := payments.Record(t.Context(), tx, over)
	var pe *payments.Error
	if !errors.As(err, &pe) || pe.Reason != payments.ConfirmCredit || pe.Credit != 1 || pe.CreditAfter != 1 {
		t.Errorf("1 đ over: %v, want confirm_credit 1 / 1", err)
	}
	if n := count(t, tx, `SELECT count(*)::int FROM payments`); n != before {
		t.Error("an unconfirmed overpayment was saved")
	}
	over.Confirmed = 1
	pay(t, tx, over)
	_, err = payments.Record(t.Context(), tx, cash(h.bb.id, 500_000))
	if !errors.As(err, &pe) || pe.Reason != payments.ConfirmCredit || pe.Credit != 500_000 || pe.CreditAfter != 500_000 {
		t.Errorf("nothing billed: %v, want confirm_credit 500.000 / 500.000", err)
	}
	payCredit(t, tx, cash(h.c.id, 200_000)) // C now has 200.000 credit
	next := cash(h.c.id, 500_000)
	_, err = payments.Record(t.Context(), tx, next)
	if !errors.As(err, &pe) || pe.Reason != payments.ConfirmCredit || pe.Credit != 500_000 || pe.CreditAfter != 700_000 {
		t.Errorf("with 200.000 credit: %v, want confirm_credit 500.000 / 700.000", err)
	}
	next.Confirmed = 400_000 // a stale or crafted figure
	_, err = payments.Record(t.Context(), tx, next)
	if !errors.As(err, &pe) || pe.Reason != payments.ConfirmCredit || pe.Credit != 500_000 {
		t.Errorf("a stale confirmation: %v, want to be asked again with 500.000", err)
	}
}

// AC-4: today, not after it, not before the first app month unless today.
func TestPaymentDates(t *testing.T) {
	tx, l, h := payHouse(t)
	c := h.c.id
	on := func(d time.Time) payments.NewPayment { p := cash(c, 1); p.ReceivedOn = d; p.Confirmed = 1; return p }
	pay(t, tx, on(payDay))
	pay(t, tx, on(day(2027, 1, 1)))
	_, err := payments.Record(t.Context(), tx, on(day(2027, 2, 4)))
	wantPayField(t, "tomorrow", err, "received_on")
	_, err = payments.Record(t.Context(), tx, on(day(2026, 12, 31)))
	wantPayField(t, "before the first app month", err, "received_on")

	// A first app month that starts next month, and a new contract moving in later: today is allowed, earlier isn't.
	tx2, l2 := billsTx(t)
	setupRow(t, tx2, l2, "2027-03-01", "notebook")
	b := building(t, tx2, l2, "Nhà Sau")
	later := contractRow(t, tx2, l2, b, room(t, tx2, l2, b, "S1"), "2025-01-01", "", true)
	p := payments.NewPayment{RequestID: newUUID(t, tx2), ContractID: later, Method: payments.MethodTransfer, Amount: 100_000,
		ReceivedOn: payDay, Today: payDay, Confirmed: 100_000}
	pay(t, tx2, p)
	p.RequestID, p.ReceivedOn = newUUID(t, tx2), day(2027, 2, 2)
	_, err = payments.Record(t.Context(), tx2, p)
	wantPayField(t, "before a first app month that starts next month, not today", err, "received_on")
	moveIn := contractRow(t, tx, l, h.b1, room(t, tx, l, h.b1, "P9"), "2027-04-01", "", false)
	p = payments.NewPayment{RequestID: newUUID(t, tx), ContractID: moveIn, Method: payments.MethodCash, Amount: 100_000,
		ReceivedOn: payDay, Today: payDay, Confirmed: 100_000}
	pay(t, tx, p)
	p.RequestID, p.ReceivedOn = newUUID(t, tx), day(2027, 3, 1)
	_, err = payments.Record(t.Context(), tx, p)
	wantPayField(t, "a future date before move-in", err, "received_on")
}

func wantPayField(t *testing.T, what string, err error, field string) {
	t.Helper()
	var pe *payments.Error
	if !errors.As(err, &pe) || pe.Reason != payments.InvalidInput || pe.Field != field {
		t.Errorf("%s: got %v, want invalid_input on %s", what, err, field)
	}
}

// AC-5: amounts and methods the database layer refuses.
func TestPaymentInput(t *testing.T) {
	tx, _, h := payHouse(t)
	for _, amount := range []int64{0, -1, payments.MaxAmount + 1} {
		_, err := payments.Record(t.Context(), tx, cash(h.c.id, amount))
		wantPayField(t, "amount "+strconv.FormatInt(amount, 10), err, "amount")
	}
	for _, method := range []string{payments.MethodDeposit, "card", ""} {
		p := cash(h.c.id, 1_000)
		p.Method, p.Confirmed = method, 1_000
		_, err := payments.Record(t.Context(), tx, p)
		wantPayField(t, "method "+method, err, "method")
	}
	if n := count(t, tx, `SELECT count(*)::int FROM payments`); n != 0 {
		t.Errorf("%d payments saved from refused input", n)
	}
}

// AC-6: a retry, the same request from two sessions at once, a reused id, a confirmed retry, two different payments at once.
func TestPaymentOnce(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	h := committedHouse(t, env, l)
	c := h.c.id
	committedSuper(t, env, l, func(tx pgx.Tx) { seedBill(t, tx, l, c, "2027-01-01", rentLine(2_000_000)) })
	record := func(p payments.NewPayment) (id string, err error) {
		err = inTx(t, env, l, func(tx pgx.Tx) error { id, err = payments.Record(t.Context(), tx, p); return err })
		return id, err
	}
	p := cash(c, 500_000)
	first := must[string](t, "first")(record(p))
	if again := must[string](t, "retry")(record(p)); again != first {
		t.Errorf("retry gave %s, want %s", again, first)
	}
	q := cash(c, 300_000)
	ids := make([]string, 2)
	errs := race(t, env, l,
		func(tx pgx.Tx) (err error) { ids[0], err = payments.Record(t.Context(), tx, q); return err },
		func(tx pgx.Tx) (err error) { ids[1], err = payments.Record(t.Context(), tx, q); return err })
	if wins(errs) != 2 || ids[0] != ids[1] {
		t.Errorf("the same request from two sessions: %v, ids %v; want both to return one payment", errs, ids)
	}
	if n := readOne[int](t, env, l, `SELECT count(*)::int FROM payments`); n != 2 {
		t.Errorf("%d payments, want 2", n)
	}
	if n := readOne[int](t, env, l, `SELECT count(*)::int FROM activity_log WHERE entity = 'payments'`); n != 2 {
		t.Errorf("%d log entries for payments, want 2", n)
	}
	reused := p
	reused.Amount = 600_000
	id, err := record(reused)
	wantPay(t, "the same id with another amount", err, payments.RequestReused)
	if id != "" {
		t.Errorf("a reused id returned payment %s, want none", id)
	}
	// A confirmed overpayment, then another payment: its retry returns the original, with no new confirmation.
	over := cash(c, 1_500_000)
	_, err = record(over)
	var pe *payments.Error
	if !errors.As(err, &pe) || pe.Reason != payments.ConfirmCredit {
		t.Fatalf("overpayment: %v, want confirm_credit", err)
	}
	over.Confirmed = pe.Credit
	confirmed := must[string](t, "confirmed")(record(over))
	must[string](t, "another")(record(creditPay(c, 100_000)))
	if again, err := record(over); err != nil || again != confirmed {
		t.Errorf("retry of the confirmed overpayment: %s, %v; want %s", again, err, confirmed)
	}
	// Two different payments at once: both saved.
	before := readOne[int64](t, env, l, `SELECT coalesce(sum(amount), 0)::bigint FROM payments`)
	x, y := cash(c, 10_000), cash(c, 20_000)
	x.Confirmed, y.Confirmed = 10_000, 20_000
	errs = race(t, env, l,
		func(tx pgx.Tx) error { _, err := payments.Record(t.Context(), tx, x); return err },
		func(tx pgx.Tx) error { _, err := payments.Record(t.Context(), tx, y); return err })
	if wins(errs) != 2 {
		t.Errorf("two different payments at once: %v, want both saved", errs)
	}
	if after := readOne[int64](t, env, l, `SELECT coalesce(sum(amount), 0)::bigint FROM payments`); after != before+30_000 {
		t.Errorf("payments total %d, want %d", after, before+30_000)
	}
}

// creditPay is a payment of c that is all credit, already confirmed.
func creditPay(c string, amount int64) payments.NewPayment {
	p := cash(c, amount)
	p.Confirmed = amount
	return p
}

// AC-7: a reversal names its payment, once; a reversal isn't reversed; a retry returns the original.
func TestPaymentReversal(t *testing.T) {
	tx, l, h := payHouse(t)
	c := h.c.id
	seedBill(t, tx, l, c, "2027-01-01", rentLine(2_000_000))
	id := pay(t, tx, cash(c, 1_000_000))
	req := newUUID(t, tx)
	rev := must[string](t, "reverse")(payments.Reverse(t.Context(), tx, req, id, payDay))
	wantBalance(t, "after the reversal", acctOf(t, tx, c), 2_000_000)
	list := must[[]payments.Payment](t, "list")(payments.List(t.Context(), tx, c))
	if len(list) != 2 || list[0].ID != rev || list[0].ReversesID != id || list[1].ReversedBy != rev {
		t.Errorf("list %+v, want the reversal first, naming the payment, and the payment marked reversed", list)
	}
	if again, err := payments.Reverse(t.Context(), tx, req, id, payDay); err != nil || again != rev {
		t.Errorf("the same reversal retried: %s, %v; want %s", again, err, rev)
	}
	_, err := payments.Reverse(t.Context(), tx, newUUID(t, tx), id, payDay)
	wantPay(t, "reverse again", err, payments.AlreadyReversed)
	_, err = payments.Reverse(t.Context(), tx, newUUID(t, tx), rev, payDay)
	wantPay(t, "reverse a reversal", err, payments.NotReversible)
}

// AC-12 (payments and reversals): a settled or cancelled contract takes none, by function or direct insert; undo opens it.
func TestClosedContractPayments(t *testing.T) {
	tx, l, h := payHouse(t, plainLease("P5"), plainLease("P6"))
	_, err := payments.Record(t.Context(), tx, cash(h.d.id, 1_000))
	wantPay(t, "a payment on a settled contract", err, payments.ContractClosed)
	sqlRefused(t, tx, "P0001", insertPayment, l.ID, h.d.id, 1_000, payments.MethodCash, "", "", l.UserID)
	e := h.extra["P5"].id
	seedBill(t, tx, l, e, "2027-01-01", rentLine(1_000_000))
	paid := pay(t, tx, cash(e, 400_000))
	settleOn(t, tx, e, day(2027, 2, 10))
	wantBalance(t, "settled with debt", acctOf(t, tx, e), 600_000)
	_, err = payments.Record(t.Context(), tx, cash(e, 1_000))
	wantPay(t, "a payment after settling", err, payments.ContractClosed)
	_, err = payments.Reverse(t.Context(), tx, newUUID(t, tx), paid, payDay)
	wantPay(t, "a reversal after settling", err, payments.ContractClosed)
	wantBalance(t, "still frozen", acctOf(t, tx, e), 600_000)
	st := must[rental.DepositState](t, "state")(rental.LoadDeposit(t.Context(), tx, e))
	ok(t, "undo the settlement", rental.UndoSettlement(t.Context(), tx, newUUID(t, tx), e, st.Settlement))
	pay(t, tx, cash(e, 1_000))
	f := h.extra["P6"].id
	ok(t, "cancel", rental.CancelContract(t.Context(), tx, f, rental.CancelMistake))
	_, err = payments.Record(t.Context(), tx, cash(f, 1_000))
	wantPay(t, "a payment on a cancelled contract", err, payments.ContractClosed)
	sqlRefused(t, tx, "P0001", insertPayment, l.ID, f, 1_000, payments.MethodCash, "", "", l.UserID)
}

// AC-13: cancel waits for every payment to be reversed; delete is refused once any payment exists.
func TestContractRulesWithPayments(t *testing.T) {
	tx, _, h := payHouse(t, plainLease("P5"), plainLease("P6"))
	f := h.extra["P5"].id
	paid := payCredit(t, tx, cash(f, 100_000))
	err := inSavepoint(t, tx, func(sp pgx.Tx) error { return rental.CancelContract(t.Context(), sp, f, rental.CancelMistake) })
	wantRental(t, "cancel with a live payment", err, rentalPaymentLive)
	must[string](t, "reverse")(payments.Reverse(t.Context(), tx, newUUID(t, tx), paid, payDay))
	ok(t, "cancel after the reversal", rental.CancelContract(t.Context(), tx, f, rental.CancelMistake))
	g := h.extra["P6"].id
	gp := payCredit(t, tx, cash(g, 50_000))
	must[string](t, "reverse")(payments.Reverse(t.Context(), tx, newUUID(t, tx), gp, payDay))
	err = inSavepoint(t, tx, func(sp pgx.Tx) error { return rental.DeleteContract(t.Context(), sp, g) })
	wantRental(t, "delete with a reversed payment", err, rental.HasHistory)
}

// AC-18 (payments and reversals): one log entry per row, in its transaction; a refusal logs nothing.
func TestPaymentsLog(t *testing.T) {
	tx, l, h := payHouse(t)
	c := h.c.id
	seedBill(t, tx, l, c, "2027-01-01", rentLine(1_000_000))
	logged := func() int { return count(t, tx, `SELECT count(*)::int FROM activity_log WHERE entity = 'payments'`) }
	id := pay(t, tx, cash(c, 400_000))
	if n := logged(); n != 1 {
		t.Errorf("after a payment: %d entries, want 1", n)
	}
	var after string
	if err := tx.QueryRow(t.Context(), `SELECT after->>'amount' FROM activity_log WHERE entity = 'payments' AND entity_id = $1`, id).Scan(&after); err != nil || after != "400000" {
		t.Errorf("logged amount %q, %v; want 400000", after, err)
	}
	must[string](t, "reverse")(payments.Reverse(t.Context(), tx, newUUID(t, tx), id, payDay))
	if n := logged(); n != 2 {
		t.Errorf("after the reversal: %d entries, want 2", n)
	}
	_, _ = payments.Record(t.Context(), tx, cash(c, 0))
	_, _ = payments.Record(t.Context(), tx, cash(h.d.id, 1))
	if n := logged(); n != 2 {
		t.Errorf("after two refusals: %d entries, want 2", n)
	}
}

// ---- C-07-006: deposit applications ----

// AC-8: the amount offered, the linked rows with one request id, the two caps, a stale form; crafted links refused.
func TestApplyDeposit(t *testing.T) {
	tx, l, h := payHouse(t)
	c := h.c.id
	seedBill(t, tx, l, c, "2027-01-01", rentLine(1_000_000))
	receive(t, tx, c, 3_000_000)
	if offer := must[int64](t, "offer")(payments.Offer(t.Context(), tx, c)); offer != 1_000_000 {
		t.Errorf("offered %d, want 1.000.000 (the smaller of held and owed)", offer)
	}
	_, err := payments.ApplyDeposit(t.Context(), tx, application(t, tx, c, 1_000_001))
	wantPay(t, "above the balance", err, payments.AboveBalance)
	stale := application(t, tx, c, 500_000)
	stale.SeenHeld = 2_000_000
	_, err = payments.ApplyDeposit(t.Context(), tx, stale)
	wantPay(t, "a stale form", err, payments.Changed)
	a := application(t, tx, c, 1_000_000)
	id := must[string](t, "apply")(payments.ApplyDeposit(t.Context(), tx, a))
	if held := heldOf(t, tx, c); held != 2_000_000 {
		t.Errorf("held %d, want 2.000.000", held)
	}
	wantBalance(t, "after applying", acctOf(t, tx, c), 0)
	var method, entryType, payReq, entryReq string
	var amount int64
	if err := tx.QueryRow(t.Context(), `SELECT p.method, e.type, p.amount, p.request_id::text, e.request_id::text FROM payments p
		JOIN deposit_entries e ON e.id = p.deposit_entry_id WHERE p.id = $1`, id).Scan(&method, &entryType, &amount, &payReq, &entryReq); err != nil {
		t.Fatalf("the application's rows: %v", err)
	}
	if method != payments.MethodDeposit || entryType != "applied" || amount != 1_000_000 || payReq != a.RequestID || entryReq != a.RequestID {
		t.Errorf("rows %s %s %d %s %s, want deposit, applied, 1.000.000 and the form's request id on both", method, entryType, amount, payReq, entryReq)
	}
	seedBill(t, tx, l, c, "2027-02-01", rentLine(5_000_000))
	_, err = payments.ApplyDeposit(t.Context(), tx, application(t, tx, c, 2_000_001))
	wantPay(t, "above held", err, payments.AboveHeld)
	// Crafted rows as app: another contract's applied entry, an opening or received entry, another amount.
	other := receive(t, tx, h.a.id, 1_000_000)
	otherApplied := insertID(t, tx, insertEntry, l.ID, h.a.id, "applied", 100_000, "")
	sqlRefused(t, tx, "23503", insertPayment, l.ID, c, 100_000, payments.MethodDeposit, "", otherApplied, l.UserID)
	deferredRefused(t, tx, "a deposit payment linking a received entry", insertPayment, l.ID, h.a.id, 1_000_000, payments.MethodDeposit, "", other, l.UserID)
	deferredRefused(t, tx, "a deposit payment of another amount", insertPayment, l.ID, h.a.id, 90_000, payments.MethodDeposit, "", otherApplied, l.UserID)
}

// AC-8: two applications, an application against a void and an adjustment; retries after a lost response.
func TestApplyRaces(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	h := committedHouse(t, env, l, plainLease("P5"), plainLease("P6"))
	c := h.c.id
	var bill string
	committedSuper(t, env, l, func(tx pgx.Tx) { bill = seedBill(t, tx, l, c, "2027-01-01", rentLine(1_500_000)) })
	committed(t, env, l, func(tx pgx.Tx) { receive(t, tx, c, 3_000_000) })
	form := func(contract string, amount int64) (a payments.Application) {
		ok(t, "form", inTx(t, env, l, func(tx pgx.Tx) error { a = application(t, tx, contract, amount); return nil }))
		return a
	}
	x, y := form(c, 1_000_000), form(c, 1_000_000)
	errs := race(t, env, l,
		func(tx pgx.Tx) error { _, err := payments.ApplyDeposit(t.Context(), tx, x); return err },
		func(tx pgx.Tx) error { _, err := payments.ApplyDeposit(t.Context(), tx, y); return err })
	if wins(errs) != 1 {
		t.Errorf("two applications on 1.500.000 owed: %v, want one refused", errs)
	}
	// The application that went through, retried after its response was lost, though held and balance changed.
	winner := x
	if errs[0] != nil {
		winner = y
	}
	var first, again string
	ok(t, "find", inTx(t, env, l, func(tx pgx.Tx) error {
		return tx.QueryRow(t.Context(), `SELECT id::text FROM payments WHERE request_id = $1`, winner.RequestID).Scan(&first)
	}))
	ok(t, "retry", inTx(t, env, l, func(tx pgx.Tx) (err error) { again, err = payments.ApplyDeposit(t.Context(), tx, winner); return err }))
	if again != first {
		t.Errorf("retried application gave %s, want %s", again, first)
	}
	rev := newUUID(t, nil)
	var r1, r2 string
	ok(t, "reverse", inTx(t, env, l, func(tx pgx.Tx) (err error) {
		r1, err = payments.Reverse(t.Context(), tx, rev, first, payDay)
		return err
	}))
	ok(t, "reverse retried", inTx(t, env, l, func(tx pgx.Tx) (err error) {
		r2, err = payments.Reverse(t.Context(), tx, rev, first, payDay)
		return err
	}))
	if r1 != r2 {
		t.Errorf("retried reversal gave %s, want %s", r2, r1)
	}
	// Against a void and against an adjustment: serialized, no deadlock, never a refusal other than the rules'.
	allowed := func(what string, errs []error) {
		t.Helper()
		for _, err := range errs {
			var pe *payments.Error
			var be *bills.Error
			if err != nil && !errors.As(err, &pe) && !errors.As(err, &be) {
				t.Errorf("%s: %v", what, err)
			}
		}
	}
	z := form(c, 1_000_000)
	allowed("application against a void", race(t, env, l,
		func(tx pgx.Tx) error { _, err := payments.ApplyDeposit(t.Context(), tx, z); return err },
		func(tx pgx.Tx) error { return bills.Void(t.Context(), tx, bill, bills.VoidWrongTerms) }))
	e := h.extra["P5"].id
	var eb string
	committedSuper(t, env, l, func(tx pgx.Tx) { eb = seedBill(t, tx, l, e, "2027-01-01", rentLine(1_000_000)) })
	committed(t, env, l, func(tx pgx.Tx) { receive(t, tx, e, 2_000_000) })
	w := form(e, 1_000_000)
	allowed("application against an adjustment", race(t, env, l,
		func(tx pgx.Tx) error { _, err := payments.ApplyDeposit(t.Context(), tx, w); return err },
		func(tx pgx.Tx) error {
			_, err := bills.Adjust(t.Context(), tx, bills.AdjustInput{RequestID: newUUID(t, nil), BillID: eb, Reason: bills.AdjustDiscount, Amount: -300_000})
			return err
		}))
	if bal := readOne[int64](t, env, l, `SELECT deposit_held($1)`, e); bal < 0 {
		t.Errorf("held %d after the race", bal)
	}
}

// AC-9: reversing an application from either side writes both reversals, linked.
func TestReverseApplication(t *testing.T) {
	tx, l, h := payHouse(t)
	c := h.c.id
	seedBill(t, tx, l, c, "2027-01-01", rentLine(2_000_000))
	receive(t, tx, c, 3_000_000)
	first := apply(t, tx, c, 1_000_000)
	rev := must[string](t, "reverse from the payment")(payments.Reverse(t.Context(), tx, newUUID(t, tx), first, payDay))
	wantPair(t, tx, first, rev)
	if held := heldOf(t, tx, c); held != 3_000_000 {
		t.Errorf("held %d after the reversal, want 3.000.000", held)
	}
	second := apply(t, tx, c, 500_000)
	var entry string
	if err := tx.QueryRow(t.Context(), `SELECT deposit_entry_id::text FROM payments WHERE id = $1`, second).Scan(&entry); err != nil {
		t.Fatal(err)
	}
	err := inSavepoint(t, tx, func(sp pgx.Tx) error {
		_, err := rental.ReverseDeposit(t.Context(), sp, newUUID(t, sp), c, entry, payDay)
		return err
	})
	wantRental(t, "rental.ReverseDeposit on an applied entry", err, rentalApplicationEntry)
	rev2 := must[string](t, "reverse from the entry")(payments.ReverseApplication(t.Context(), tx, newUUID(t, tx), c, entry, payDay))
	wantPair(t, tx, second, rev2)
}

// wantPair checks rev reverses the deposit payment pay and links the reversal of pay's applied entry.
func wantPair(t *testing.T, tx pgx.Tx, pay, rev string) {
	t.Helper()
	var ok bool
	if err := tx.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM payments r JOIN payments p ON p.id = r.reverses_id
		JOIN deposit_entries re ON re.id = r.deposit_entry_id
		WHERE r.id = $1 AND p.id = $2 AND re.type = 'reversal' AND re.reverses_id = p.deposit_entry_id AND re.request_id = r.request_id)`,
		rev, pay).Scan(&ok); err != nil || !ok {
		t.Errorf("reversal %s doesn't pair with %s's deposit reversal (%v)", rev, pay, err)
	}
}

// AC-10: a received deposit can't be reversed below what was applied; a reversal racing an application leaves held ≥ 0.
func TestHeldGuard(t *testing.T) {
	tx, l, h := payHouse(t)
	c := h.c.id
	seedBill(t, tx, l, c, "2027-01-01", rentLine(2_000_000))
	received := receive(t, tx, c, 3_000_000)
	apply(t, tx, c, 1_000_000)
	err := inSavepoint(t, tx, func(sp pgx.Tx) error {
		_, err := rental.ReverseDeposit(t.Context(), sp, newUUID(t, sp), c, received, payDay)
		return err
	})
	wantRental(t, "reverse the received deposit below what was applied", err, rentalBelowApplied)

	env := testdb.Open(t)
	l2 := env.NewLandlord(t)
	h2 := committedHouse(t, env, l2)
	c2 := h2.c.id
	committedSuper(t, env, l2, func(tx pgx.Tx) { seedBill(t, tx, l2, c2, "2027-01-01", rentLine(3_000_000)) })
	var r2 string
	committed(t, env, l2, func(tx pgx.Tx) { r2 = receive(t, tx, c2, 3_000_000) })
	var a payments.Application
	ok(t, "form", inTx(t, env, l2, func(tx pgx.Tx) error { a = application(t, tx, c2, 1_000_000); return nil }))
	errs := race(t, env, l2,
		func(tx pgx.Tx) error {
			_, err := rental.ReverseDeposit(t.Context(), tx, newUUID(t, nil), c2, r2, payDay)
			return err
		},
		func(tx pgx.Tx) error { _, err := payments.ApplyDeposit(t.Context(), tx, a); return err })
	if wins(errs) != 1 {
		t.Errorf("reversal against application: %v, want exactly one to pass", errs)
	}
	if held := readOne[int64](t, env, l2, `SELECT deposit_held($1)`, c2); held < 0 {
		t.Errorf("held %d", held)
	}
}

// AC-11: voiding a bill a deposit paid leaves credit; reversing the application puts it back in the deposit.
func TestVoidAfterApplication(t *testing.T) {
	tx, l, h := payHouse(t)
	c := h.c.id
	bill := seedBill(t, tx, l, c, "2027-01-01", rentLine(1_000_000))
	receive(t, tx, c, 3_000_000)
	id := apply(t, tx, c, 1_000_000)
	ok(t, "void", bills.Void(t.Context(), tx, bill, bills.VoidWrongTerms))
	wantBalance(t, "after the void", acctOf(t, tx, c), -1_000_000)
	must[string](t, "reverse")(payments.Reverse(t.Context(), tx, newUUID(t, tx), id, payDay))
	wantBalance(t, "after reversing the application", acctOf(t, tx, c), 0)
	if held := heldOf(t, tx, c); held != 3_000_000 {
		t.Errorf("held %d, want 3.000.000", held)
	}
}

// AC-12 (applications): a settled contract takes no application and no reversal of one.
func TestClosedContractApply(t *testing.T) {
	tx, l, h := payHouse(t, plainLease("P5"))
	e := h.extra["P5"].id
	seedBill(t, tx, l, e, "2027-01-01", rentLine(2_000_000))
	receive(t, tx, e, 3_000_000)
	id := apply(t, tx, e, 1_000_000)
	var entry string
	if err := tx.QueryRow(t.Context(), `SELECT deposit_entry_id::text FROM payments WHERE id = $1`, id).Scan(&entry); err != nil {
		t.Fatal(err)
	}
	settleOn(t, tx, e, day(2027, 2, 10))
	_, err := payments.ApplyDeposit(t.Context(), tx, application(t, tx, e, 500_000))
	wantPay(t, "apply on a settled contract", err, payments.ContractClosed)
	_, err = payments.ReverseApplication(t.Context(), tx, newUUID(t, tx), e, entry, payDay)
	wantPay(t, "reverse an application on a settled contract", err, payments.ContractClosed)
	_, err = payments.Reverse(t.Context(), tx, newUUID(t, tx), id, payDay)
	wantPay(t, "reverse its payment on a settled contract", err, payments.ContractClosed)
}

// AC-18 (applications): an application and its reversal each log their two rows.
func TestApplyLog(t *testing.T) {
	tx, l, h := payHouse(t)
	c := h.c.id
	seedBill(t, tx, l, c, "2027-01-01", rentLine(1_000_000))
	receive(t, tx, c, 3_000_000)
	logged := func(entity string) int {
		return count(t, tx, `SELECT count(*)::int FROM activity_log WHERE entity = $1`, entity)
	}
	entries := logged("deposit_entries")
	id := apply(t, tx, c, 1_000_000)
	if p, e := logged("payments"), logged("deposit_entries"); p != 1 || e != entries+1 {
		t.Errorf("after applying: %d payment and %d new deposit entries logged, want 1 and 1", p, e-entries)
	}
	must[string](t, "reverse")(payments.Reverse(t.Context(), tx, newUUID(t, tx), id, payDay))
	if p, e := logged("payments"), logged("deposit_entries"); p != 2 || e != entries+2 {
		t.Errorf("after reversing: %d payments and %d new deposit entries logged, want 2 and 2", p, e-entries)
	}
}
