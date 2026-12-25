// Package moveouts settles a contract at move-out (SPEC-10): the settlement bill for the part month, the deposit applied to
// the balance, the refund and the credit returned, and the undo. It calls bills, payments and readings; only web calls it.
package moveouts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/cleonvoid/rent-rooms-management/internal/billing"
	"github.com/cleonvoid/rent-rooms-management/internal/bills"
	"github.com/cleonvoid/rent-rooms-management/internal/db"
	"github.com/cleonvoid/rent-rooms-management/internal/payments"
	"github.com/cleonvoid/rent-rooms-management/internal/rental"
)

// Reason says why a change was refused.
type Reason string

// Refusals.
const (
	NotFound        Reason = "not_found"
	InvalidInput    Reason = "invalid_input"    // Error.Field names the field
	Changed         Reason = "changed"          // what she saw is no longer what would be stored (FR-8)
	NotReady        Reason = "not_ready"        // the settlement has a problem (FR-4)
	RequestReused   Reason = "request_reused"   // a request id with any other input (FR-11)
	Closed          Reason = "closed"           // cancelled or settled on paper
	MovedOut        Reason = "moved_out"        // already moved out
	NotMovedOut     Reason = "not_moved_out"    // a refund or credit return on a contract that hasn't moved out
	BillLive        Reason = "bill_live"        // a live monthly bill in or after the move-out month (FR-10)
	ChangesAfter    Reason = "changes_after"    // a scheduled change after the move-out date (FR-10)
	ReturnLive      Reason = "return_live"      // undo while a refund or credit return isn't reversed (FR-16)
	LaterContract   Reason = "later_contract"   // undo with a later contract in the room (FR-16)
	TenantElsewhere Reason = "tenant_elsewhere" // undo while someone of the contract is in another one (FR-16)
	RoomArchived    Reason = "room_archived"    // undo after the room was archived (FR-16)
	NotCurrent      Reason = "not_current"      // undo of a move-out that isn't the live one
	AboveHeld       Reason = "above_held"       // a refund above the deposit held (FR-13)
	AboveCredit     Reason = "above_credit"     // a credit return above the credit (FR-14)
	Reversed        Reason = "reversed"         // already reversed
)

// Problems a settlement adds to a monthly bill's (FR-4).
const (
	MonthsUnbilled         bills.Reason = "months_unbilled"
	NotebookUnchecked      bills.Reason = "notebook_unchecked"
	ElectricityUnconfirmed bills.Reason = "electricity_unconfirmed"
)

// Deduction line codes (FR-5).
const (
	CodeDeductionDamage   = "deduction_damage"
	CodeDeductionCleaning = "deduction_cleaning"
	CodeDeductionOtherFee = "deduction_other_fee"
)

// Error is a refusal; Field names the form field for InvalidInput.
type Error struct {
	Reason Reason
	Field  string
}

func (e *Error) Error() string {
	if e.Field != "" {
		return "moveouts: " + string(e.Reason) + ": " + e.Field
	}
	return "moveouts: " + string(e.Reason)
}

// Deductions are at most one amount per fixed reason; 0 is none (FR-5, DEC-3).
type Deductions struct {
	Damage, Cleaning, OtherFee int64
}

// Input is what the move-out page asks for. Today is the day in Asia/Ho_Chi_Minh.
type Input struct {
	ContractID           string
	MoveOut              time.Time
	Deductions           Deductions
	NotebookChecked      bool
	ElectricityUnchecked bool
	Today                time.Time
}

// Settlement is the move-out as it would be stored now; Preview saves nothing.
type Settlement struct {
	Month          time.Time       // the settlement month; zero when the move-out is on day 1 (FR-1)
	Bill           *bills.Bill     // nil when nothing is left to charge (FR-9)
	Problems       []bills.Problem // the bill's problems and the settlement's own (FR-4)
	UnbilledMonths []time.Time     // with MonthsUnbilled
	Unchecked      []bills.Problem // why electricity would issue "not checked" (FR-6); empty when it is checked
	Notebook       bool            // the old deposit is kept in the notebook (FR-15)
	Balance        int64           // the contract's balance with this bill; < 0 is credit
	Held           int64           // the deposit held in the app
	Apply          int64           // what the move-out applies: min(Held, max(Balance, 0), MaxAmount)
	Refund         int64           // Held − Apply
	Owed           int64           // the debt left after Apply
	Credit         int64           // the credit to hand back
	Fingerprint    string          // what she saw (FR-8)
}

// Ready reports whether Move out can be tapped.
func (s Settlement) Ready() bool { return len(s.Problems) == 0 }

// Preview calculates the move-out for in and saves nothing.
func Preview(ctx context.Context, tx pgx.Tx, in Input) (Settlement, error) {
	c, err := check(ctx, tx, in)
	if err != nil {
		return Settlement{}, err
	}
	dMonth := billing.Date(in.MoveOut.Year(), in.MoveOut.Month(), 1)
	var s Settlement
	if in.MoveOut.Day() != 1 { // a day-1 move-out has no day in its month (FR-1)
		s.Month = dMonth
	}
	if ded := in.Deductions.lines(); !s.Month.IsZero() || len(ded) > 0 { // else nothing to charge (FR-9)
		b, err := bills.Settlement(ctx, tx, in.ContractID, s.Month, in.MoveOut, ded)
		if err != nil {
			return Settlement{}, err
		}
		s.Bill, s.Problems, s.Unchecked = &b, b.Problems, b.Unchecked
	}

	// Every month before the move-out's month is billed (Q-66).
	rows, err := tx.Query(ctx, `SELECT m::date FROM generate_series($1::date, $2::date - 1, '1 month') m
		WHERE NOT EXISTS (SELECT 1 FROM bills WHERE contract_id = $3 AND type = 'monthly' AND period = m::date AND voided_at IS NULL)
		ORDER BY m`, c.firstMonth.Format(time.DateOnly), dMonth.Format(time.DateOnly), in.ContractID)
	if err != nil {
		return Settlement{}, err
	}
	months, err := pgx.CollectRows(rows, pgx.RowTo[time.Time])
	if err != nil {
		return Settlement{}, err
	}
	for _, m := range months {
		s.UnbilledMonths = append(s.UnbilledMonths, billing.Date(m.Year(), m.Month(), 1))
	}
	if len(months) > 0 {
		s.Problems = append(s.Problems, bills.Problem{Reason: MonthsUnbilled})
	}
	if s.Notebook = c.notebook; s.Notebook && !in.NotebookChecked {
		s.Problems = append(s.Problems, bills.Problem{Reason: NotebookUnchecked})
	}
	if len(s.Unchecked) > 0 && !in.ElectricityUnchecked {
		s.Problems = append(s.Problems, bills.Problem{Reason: ElectricityUnconfirmed})
	}

	a, err := payments.Load(ctx, tx, in.ContractID)
	if err != nil {
		return Settlement{}, err
	}
	s.Balance = a.Balance
	if s.Bill != nil && s.Bill.Priced {
		s.Balance += s.Bill.Total
	}
	if err := tx.QueryRow(ctx, `SELECT deposit_held($1)`, in.ContractID).Scan(&s.Held); err != nil {
		return Settlement{}, err
	}
	s.Apply = min(s.Held, max(s.Balance, 0), payments.MaxAmount)
	s.Refund, s.Owed, s.Credit = s.Held-s.Apply, max(s.Balance-s.Apply, 0), max(-s.Balance, 0)

	h := sha256.New()
	fmt.Fprintf(h, "%s|%s|%d|%d|", in.ContractID, in.MoveOut.Format(time.DateOnly), s.Held, s.Balance)
	if s.Bill != nil {
		fmt.Fprintf(h, "bill:%s|", s.Bill.Fingerprint)
	}
	for _, p := range s.Unchecked {
		fmt.Fprintf(h, "unchecked:%s:%s|", p.Reason, p.Detail)
	}
	s.Fingerprint = hex.EncodeToString(h.Sum(nil))
	return s, nil
}

// Acknowledge stores her acknowledgement of the settlement's flat electricity above its comparison (FR-6), only with the
// amounts it has now.
func Acknowledge(ctx context.Context, tx pgx.Tx, in Input, flat, comparison int64) error {
	if _, err := lockContract(ctx, tx, in.ContractID); err != nil {
		return err
	}
	s, err := Preview(ctx, tx, in)
	if err != nil {
		return err
	}
	if s.Bill == nil {
		return &Error{Reason: Changed}
	}
	err = bills.AcknowledgeBill(ctx, tx, *s.Bill, s.Month, flat, comparison)
	var be *bills.Error
	if errors.As(err, &be) && be.Reason == bills.Changed {
		return &Error{Reason: Changed}
	}
	return err
}

// lines are the deductions given, in the bill's order (FR-5).
func (d Deductions) lines() []bills.Deduction {
	var out []bills.Deduction
	for _, x := range []bills.Deduction{{Code: CodeDeductionDamage, Amount: d.Damage}, {Code: CodeDeductionCleaning, Amount: d.Cleaning},
		{Code: CodeDeductionOtherFee, Amount: d.OtherFee}} {
		if x.Amount > 0 {
			out = append(out, x)
		}
	}
	return out
}

// contract is what check learned about the contract.
type contract struct {
	firstMonth time.Time // the contract's first app month
	notebook   bool      // existing, with the old deposit in the notebook (FR-15)
}

// check refuses an input no move-out may have (FR-5, FR-10): a bad amount or date, a closed or moved-out contract, a live
// monthly bill in or after the move-out's month, a dated change on or after it.
func check(ctx context.Context, tx pgx.Tx, in Input) (contract, error) {
	for i, v := range []int64{in.Deductions.Damage, in.Deductions.Cleaning, in.Deductions.OtherFee} {
		if v < 0 || v > payments.MaxAmount {
			return contract{}, &Error{Reason: InvalidInput, Field: []string{"damage", "cleaning", "other_fee"}[i]}
		}
	}
	if !billing.IsDate(in.MoveOut) || !billing.IsDate(in.Today) {
		return contract{}, &Error{Reason: InvalidInput, Field: "moved_out_on"}
	}
	var start time.Time
	var existing, cancelled, settled, out bool
	err := tx.QueryRow(ctx, `SELECT start_date, existing, cancelled_at IS NOT NULL, contract_settled(id), contract_moved_out(id)
		FROM contracts WHERE id = $1`, in.ContractID).Scan(&start, &existing, &cancelled, &settled, &out)
	if errors.Is(err, pgx.ErrNoRows) || db.ErrCode(err) == "22P02" { // none for this landlord, or not a uuid
		return contract{}, &Error{Reason: NotFound}
	} else if err != nil {
		return contract{}, err
	}
	switch {
	case cancelled || settled:
		return contract{}, &Error{Reason: Closed}
	case out:
		return contract{}, &Error{Reason: MovedOut}
	}
	setup, ok, err := rental.LoadSetup(ctx, tx)
	if err != nil {
		return contract{}, err
	} else if !ok {
		return contract{}, &Error{Reason: NotFound}
	}
	start = billing.Date(start.Year(), start.Month(), start.Day())
	c := contract{firstMonth: rental.FirstMonth(setup.FirstPeriod, start), notebook: existing && setup.DepositMode == "notebook"}
	if in.MoveOut.After(in.Today) || !in.MoveOut.After(start) || in.MoveOut.Before(c.firstMonth) {
		return contract{}, &Error{Reason: InvalidInput, Field: "moved_out_on"}
	}
	d := in.MoveOut.Format(time.DateOnly)
	var billed, later bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM bills WHERE contract_id = $1 AND type = 'monthly' AND voided_at IS NULL
		AND period >= date_trunc('month', $2::date)::date)`, in.ContractID, d).Scan(&billed); err != nil {
		return contract{}, err
	}
	if billed { // void that month first (FR-10)
		return contract{}, &Error{Reason: BillLive, Field: "moved_out_on"}
	}
	// As the paper move-out (SPEC-04 FR-8): a scheduled change after D is withdrawn first.
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM contract_rents WHERE contract_id = $1 AND valid_from >= $2::date)
		OR EXISTS (SELECT 1 FROM contract_vehicles WHERE contract_id = $1 AND valid_from >= $2::date)
		OR EXISTS (SELECT 1 FROM contract_evn_facts WHERE contract_id = $1 AND valid_from >= $2::date)
		OR EXISTS (SELECT 1 FROM contract_occupants WHERE contract_id = $1 AND (valid_from >= $2::date OR valid_to > $2::date))`,
		in.ContractID, d).Scan(&later); err != nil {
		return contract{}, err
	}
	if later {
		return contract{}, &Error{Reason: ChangesAfter, Field: "moved_out_on"}
	}
	return c, nil
}

// Request is one tap on Move out.
type Request struct {
	Input
	RequestID   string
	Fingerprint string
	UserID      string
}

// Result is what a move-out stored. BillID is empty when no bill was made; PaymentID when nothing was applied.
type Result struct {
	MoveOutID, BillID, PaymentID string
}

// MoveOut records the move-out, issues the settlement and applies the deposit, once per request id (FR-8, FR-11). Locks: the
// building, its invoice for the settlement month, then the contract (PLAN-06 §4).
func MoveOut(ctx context.Context, tx pgx.Tx, r Request) (Result, error) {
	if !db.IsUUID(r.RequestID) {
		return Result{}, &Error{Reason: InvalidInput, Field: "request_id"}
	}
	if !db.IsUUID(r.ContractID) {
		return Result{}, &Error{Reason: NotFound}
	}
	var building string
	if err := tx.QueryRow(ctx, `SELECT building_id::text FROM contracts WHERE id = $1`, r.ContractID).Scan(&building); err != nil {
		return Result{}, missing(err)
	}
	if billing.IsDate(r.MoveOut) && r.MoveOut.Day() != 1 {
		// The building first, as bills.Issue: with no invoice row yet, an issue under a first invoice saved meanwhile would
		// not wait for this settlement and miss its charge.
		if _, err := tx.Exec(ctx, `SELECT 1 FROM buildings WHERE id = $1 FOR NO KEY UPDATE`, building); err != nil {
			return Result{}, err
		}
		if _, err := tx.Exec(ctx, `SELECT 1 FROM evn_invoices WHERE building_id = $1 AND period = date_trunc('month', $2::date)::date FOR UPDATE`,
			building, r.MoveOut.Format(time.DateOnly)); err != nil {
			return Result{}, err
		}
	}
	if _, err := lockContract(ctx, tx, r.ContractID); err != nil {
		return Result{}, err
	}
	// Under the lock, so a concurrent tap with the same id waits and then returns what the first one did.
	if res, found, err := replay(ctx, tx, r); err != nil || found {
		return res, err
	}
	s, err := Preview(ctx, tx, r.Input)
	if err != nil {
		return Result{}, err
	}
	if s.Fingerprint != r.Fingerprint {
		return Result{}, &Error{Reason: Changed}
	}
	if !s.Ready() {
		return Result{}, &Error{Reason: NotReady}
	}
	var res Result
	d := r.MoveOut.Format(time.DateOnly)
	err = tx.QueryRow(ctx, `INSERT INTO move_outs (landlord_id, contract_id, moved_out_on, notebook_checked, electricity_unchecked,
			deductions, request_id, recorded_by)
		VALUES (nullif(current_setting('app.landlord_id', true), '')::uuid, $1, $2::date, $3, $4, $5, $6, $7) RETURNING id::text`,
		r.ContractID, d, r.NotebookChecked, r.ElectricityUnchecked, r.Deductions.stored(), r.RequestID, r.UserID).Scan(&res.MoveOutID)
	if db.ErrCode(err) == "23505" { // the id is taken by an undo or another contract's move-out
		return Result{}, &Error{Reason: RequestReused}
	} else if err != nil {
		return Result{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE contracts SET moved_out_on = $2::date WHERE id = $1`, r.ContractID, d); err != nil {
		return Result{}, err
	}
	if s.Bill != nil {
		res.BillID, err = bills.IssueSettlement(ctx, tx, r.UserID, r.RequestID, *s.Bill)
		if db.ErrCode(err) == "23505" { // the id issued this contract's monthly bill
			return Result{}, &Error{Reason: RequestReused}
		} else if err != nil {
			return Result{}, err
		}
	}
	if s.Apply > 0 { // the application and its deposit payment, as payments.ApplyDeposit writes them, naming the move-out (C2)
		err = tx.QueryRow(ctx, `WITH e AS (INSERT INTO deposit_entries (landlord_id, contract_id, type, amount, entry_date, move_out_id, request_id)
				VALUES (nullif(current_setting('app.landlord_id', true), '')::uuid, $1, 'applied', $2, $3::date, $4, $5) RETURNING id)
			INSERT INTO payments (landlord_id, contract_id, amount, method, received_on, deposit_entry_id, request_id, recorded_by)
			SELECT nullif(current_setting('app.landlord_id', true), '')::uuid, $1, $2, 'deposit', $3::date, e.id, $5, $6 FROM e RETURNING id::text`,
			r.ContractID, s.Apply, r.Today.Format(time.DateOnly), res.MoveOutID, r.RequestID, r.UserID).Scan(&res.PaymentID)
		if db.ErrCode(err) == "23505" { // the id is a payment's or a deposit entry's
			return Result{}, &Error{Reason: RequestReused}
		} else if err != nil {
			return Result{}, err
		}
	}
	return res, nil
}

// stored is the deductions as move_outs keeps them for the replay check: reason codes and amounts only.
func (d Deductions) stored() map[string]int64 {
	m := map[string]int64{}
	for k, v := range map[string]int64{"damage": d.Damage, "cleaning": d.Cleaning, "other_fee": d.OtherFee} {
		if v != 0 {
			m[k] = v
		}
	}
	return m
}

// replay returns what an earlier tap with r's request id stored, even if that move-out was undone since (FR-11); any other
// input with the id is RequestReused.
func replay(ctx context.Context, tx pgx.Tx, r Request) (Result, bool, error) {
	var res Result
	var contractID string
	var on time.Time
	var notebook, unchecked bool
	var ded map[string]int64
	err := tx.QueryRow(ctx, `SELECT id::text, contract_id::text, moved_out_on, notebook_checked, electricity_unchecked, deductions
		FROM move_outs WHERE request_id = $1 AND undoes_id IS NULL`, r.RequestID).Scan(&res.MoveOutID, &contractID, &on, &notebook, &unchecked, &ded)
	if errors.Is(err, pgx.ErrNoRows) {
		var undo bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM move_outs WHERE request_id = $1)`, r.RequestID).Scan(&undo); err != nil {
			return Result{}, false, err
		}
		if undo {
			return Result{}, false, &Error{Reason: RequestReused}
		}
		return Result{}, false, nil
	} else if err != nil {
		return Result{}, false, err
	}
	if contractID != r.ContractID || !billing.Date(on.Year(), on.Month(), on.Day()).Equal(r.MoveOut) || notebook != r.NotebookChecked ||
		unchecked != r.ElectricityUnchecked || !maps.Equal(ded, r.Deductions.stored()) {
		return Result{}, false, &Error{Reason: RequestReused}
	}
	err = tx.QueryRow(ctx, `SELECT coalesce((SELECT id::text FROM bills WHERE request_id = $1 AND contract_id = $2 AND type = 'settlement'), ''),
		coalesce((SELECT p.id::text FROM payments p JOIN deposit_entries e ON e.id = p.deposit_entry_id
			WHERE e.move_out_id = $3 AND p.reverses_id IS NULL), '')`, r.RequestID, r.ContractID, res.MoveOutID).
		Scan(&res.BillID, &res.PaymentID)
	return res, true, err
}

// lockContract takes the contract row FOR UPDATE, the lock every money change of the contract takes (PLAN-06 §4).
func lockContract(ctx context.Context, tx pgx.Tx, id string) (roomID string, err error) {
	if !db.IsUUID(id) {
		return "", &Error{Reason: NotFound}
	}
	err = tx.QueryRow(ctx, `SELECT room_id::text FROM contracts WHERE id = $1 FOR UPDATE`, id).Scan(&roomID)
	return roomID, missing(err)
}

func missing(err error) error {
	if errors.Is(err, pgx.ErrNoRows) || db.ErrCode(err) == "22P02" {
		return &Error{Reason: NotFound}
	}
	return err
}

// Current is a contract's live move-out.
type Current struct {
	ID, BillID      string
	On              time.Time
	NotebookChecked bool
}

// Load returns the contract's live move-out, false when it has none.
func Load(ctx context.Context, tx pgx.Tx, contractID string) (Current, bool, error) {
	if !db.IsUUID(contractID) {
		return Current{}, false, nil
	}
	var c Current
	err := tx.QueryRow(ctx, `SELECT m.id::text, m.moved_out_on, m.notebook_checked,
			coalesce((SELECT b.id::text FROM bills b WHERE b.contract_id = m.contract_id AND b.type = 'settlement' AND b.voided_at IS NULL), '')
		FROM move_outs m WHERE m.contract_id = $1 AND m.undoes_id IS NULL AND NOT EXISTS (SELECT 1 FROM move_outs u WHERE u.undoes_id = m.id)`,
		contractID).Scan(&c.ID, &c.On, &c.NotebookChecked, &c.BillID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Current{}, false, nil
	} else if err != nil {
		return Current{}, false, err
	}
	c.On = billing.Date(c.On.Year(), c.On.Month(), c.On.Day())
	return c, true, nil
}

// Undo undoes a move-out that made no bill (FR-16).
func Undo(ctx context.Context, tx pgx.Tx, requestID, contractID, moveOutID string, today time.Time) error {
	if !db.IsUUID(requestID) || !billing.IsDate(today) {
		return &Error{Reason: InvalidInput, Field: "request_id"}
	}
	if _, err := lockContract(ctx, tx, contractID); err != nil {
		return err
	}
	cur, done, err := current(ctx, tx, requestID, contractID, moveOutID)
	if err != nil || done {
		return err
	}
	if cur.ID == "" || cur.ID != moveOutID {
		return &Error{Reason: NotCurrent}
	}
	if cur.BillID != "" { // undone by voiding its settlement
		return &Error{Reason: BillLive}
	}
	return undo(ctx, tx, requestID, contractID, cur.ID, today, nil)
}

// VoidSettlement voids a settlement bill with a row 6 void reason and undoes its move-out (FR-16).
func VoidSettlement(ctx context.Context, tx pgx.Tx, billID, reason, requestID string, today time.Time) error {
	if !slices.Contains([]string{bills.VoidWrongReading, bills.VoidWrongTerms, bills.VoidIssuedByMistake}, reason) {
		return &Error{Reason: InvalidInput, Field: "reason"}
	}
	if !db.IsUUID(requestID) || !billing.IsDate(today) {
		return &Error{Reason: InvalidInput, Field: "request_id"}
	}
	if !db.IsUUID(billID) {
		return &Error{Reason: NotFound}
	}
	// The settlement carries its move-out's request id (MoveOut), which names the move-out it undoes.
	var contractID, moveOutID string
	if err := tx.QueryRow(ctx, `SELECT b.contract_id::text, m.id::text FROM bills b
		JOIN move_outs m ON m.request_id = b.request_id AND m.contract_id = b.contract_id AND m.undoes_id IS NULL
		WHERE b.id = $1 AND b.type = 'settlement'`, billID).Scan(&contractID, &moveOutID); err != nil {
		return missing(err)
	}
	if _, err := lockContract(ctx, tx, contractID); err != nil {
		return err
	}
	cur, done, err := current(ctx, tx, requestID, contractID, moveOutID)
	if err != nil || done {
		return err
	}
	if cur.BillID != billID {
		return &Error{Reason: NotCurrent}
	}
	return undo(ctx, tx, requestID, contractID, cur.ID, today, func() error { return bills.VoidSettlementBill(ctx, tx, billID, reason) })
}

// current is the contract's live move-out. done is true when requestID already undid moveOutID (a retry: nothing more to do);
// the id used for anything else (another move-out's undo, a move-out, another contract) is RequestReused.
func current(ctx context.Context, tx pgx.Tx, requestID, contractID, moveOutID string) (Current, bool, error) {
	var undoes *string
	err := tx.QueryRow(ctx, `SELECT undoes_id::text FROM move_outs WHERE request_id = $1`, requestID).Scan(&undoes)
	switch {
	case err == nil && undoes != nil && *undoes == moveOutID:
		return Current{}, true, nil
	case err == nil:
		return Current{}, false, &Error{Reason: RequestReused}
	case !errors.Is(err, pgx.ErrNoRows):
		return Current{}, false, err
	}
	cur, _, err := Load(ctx, tx, contractID)
	return cur, false, err
}

// undo reverses what the move-out did, under the contract lock: the refusals, the deposit application with its payment, the
// settlement's void when there is one, then the undo entry and the open contract (FR-16).
func undo(ctx context.Context, tx pgx.Tx, requestID, contractID, moveOutID string, today time.Time, void func() error) error {
	var returned, later, archived bool
	var out time.Time
	if err := tx.QueryRow(ctx, `SELECT
			EXISTS (SELECT 1 FROM deposit_entries e WHERE e.contract_id = c.id AND e.type = 'refunded'
				AND NOT EXISTS (SELECT 1 FROM deposit_entries x WHERE x.reverses_id = e.id))
			OR EXISTS (SELECT 1 FROM payments p WHERE p.contract_id = c.id AND p.kind = 'credit_return' AND p.reverses_id IS NULL
				AND NOT EXISTS (SELECT 1 FROM payments x WHERE x.reverses_id = p.id)),
			EXISTS (SELECT 1 FROM contracts o WHERE o.room_id = c.room_id AND o.id <> c.id AND o.cancelled_at IS NULL
				AND o.start_date >= c.moved_out_on), c.moved_out_on
		FROM contracts c WHERE c.id = $1`, contractID).Scan(&returned, &later, &out); err != nil {
		return err
	}
	// FOR SHARE waits for an archive in progress and keeps one from starting (PLAN-04 §3), as rental.UndoSettlement does.
	if err := tx.QueryRow(ctx, `SELECT archived_at IS NOT NULL FROM rooms WHERE id = (SELECT room_id FROM contracts WHERE id = $1) FOR SHARE`,
		contractID).Scan(&archived); err != nil {
		return err
	}
	switch {
	case returned:
		return &Error{Reason: ReturnLive}
	case later:
		return &Error{Reason: LaterContract}
	case archived:
		return &Error{Reason: RoomArchived}
	}
	if away, err := rental.Elsewhere(ctx, tx, contractID, billing.FromDB(out)); err != nil {
		return err
	} else if away {
		return &Error{Reason: TenantElsewhere}
	}
	var entry, derived string
	if err := tx.QueryRow(ctx, `SELECT coalesce((SELECT e.id::text FROM deposit_entries e WHERE e.move_out_id = $1
			AND NOT EXISTS (SELECT 1 FROM deposit_entries x WHERE x.reverses_id = e.id)), ''), md5($2 || ':application')::uuid::text`,
		moveOutID, requestID).Scan(&entry, &derived); err != nil {
		return err
	}
	if entry != "" { // a request id derived from the form's, so a retry reverses nothing twice
		if _, err := payments.ReverseApplication(ctx, tx, derived, contractID, entry, today); err != nil {
			return err
		}
	}
	if void != nil {
		if err := void(); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO move_outs (landlord_id, contract_id, undoes_id, request_id, recorded_by)
		VALUES (nullif(current_setting('app.landlord_id', true), '')::uuid, $1, $2, $3, nullif(current_setting('app.user_id', true), '')::uuid)`,
		contractID, moveOutID, requestID); err != nil {
		if db.ErrCode(err) == "23505" { // the request id taken meanwhile, under another contract's lock
			return &Error{Reason: RequestReused}
		}
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE contracts SET moved_out_on = NULL WHERE id = $1`, contractID); err != nil {
		if db.ErrCode(err) == "23P01" { // a contract created meanwhile after the move-out; the room's FOR SHARE doesn't stop that
			return &Error{Reason: LaterContract}
		}
		return err
	}
	return nil
}

// Money is a refund or a credit return: the day she paid it, not before the move-out and not after Today.
type Money struct {
	RequestID, ContractID, Method string
	Amount                        int64
	On, Today                     time.Time
}

// check refuses a refund or credit return no contract may have: amount 1 to payments.MaxAmount (DEC-6), cash or transfer, a day not
// after today. The move-out bounds are checked under the lock.
func (m Money) check() error {
	switch {
	case !db.IsUUID(m.RequestID):
		return &Error{Reason: InvalidInput, Field: "request_id"}
	case m.Amount < 1 || m.Amount > payments.MaxAmount:
		return &Error{Reason: InvalidInput, Field: "amount"}
	case m.Method != payments.MethodCash && m.Method != payments.MethodTransfer:
		return &Error{Reason: InvalidInput, Field: "method"}
	case !billing.IsDate(m.On) || !billing.IsDate(m.Today) || m.On.After(m.Today):
		return &Error{Reason: InvalidInput, Field: "on"}
	}
	return nil
}

// movedOutSince refuses a contract that hasn't moved out, and a day before its move-out (FR-13, FR-14).
func movedOutSince(ctx context.Context, tx pgx.Tx, contractID string, on time.Time) error {
	cur, found, err := Load(ctx, tx, contractID)
	switch {
	case err != nil:
		return err
	case !found:
		return &Error{Reason: NotMovedOut}
	case on.Before(cur.On):
		return &Error{Reason: InvalidInput, Field: "on"}
	}
	return nil
}

// Refund records a refunded deposit entry and returns its id (FR-13). A retry with the same request id and details returns it.
func Refund(ctx context.Context, tx pgx.Tx, m Money) (string, error) {
	if err := m.check(); err != nil {
		return "", err
	}
	if _, err := lockContract(ctx, tx, m.ContractID); err != nil {
		return "", err
	}
	var id, contractID, typ string
	var method *string
	var amount int64
	var on time.Time
	err := tx.QueryRow(ctx, `SELECT id::text, contract_id::text, type, method, amount, entry_date FROM deposit_entries WHERE request_id = $1`,
		m.RequestID).Scan(&id, &contractID, &typ, &method, &amount, &on)
	if err == nil {
		if contractID != m.ContractID || typ != "refunded" || method == nil || *method != m.Method || amount != m.Amount ||
			!billing.Date(on.Year(), on.Month(), on.Day()).Equal(m.On) {
			return "", &Error{Reason: RequestReused}
		}
		return id, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	if err := movedOutSince(ctx, tx, m.ContractID, m.On); err != nil {
		return "", err
	}
	var held int64
	if err := tx.QueryRow(ctx, `SELECT deposit_held($1)`, m.ContractID).Scan(&held); err != nil {
		return "", err
	}
	if m.Amount > held {
		return "", &Error{Reason: AboveHeld}
	}
	err = tx.QueryRow(ctx, `INSERT INTO deposit_entries (landlord_id, contract_id, type, method, amount, entry_date, request_id)
		VALUES (nullif(current_setting('app.landlord_id', true), '')::uuid, $1, 'refunded', $2, $3, $4::date, $5) RETURNING id::text`,
		m.ContractID, m.Method, m.Amount, m.On.Format(time.DateOnly), m.RequestID).Scan(&id)
	if db.ErrCode(err) == "23505" {
		return "", &Error{Reason: RequestReused}
	}
	return id, err
}

// ReverseRefund reverses a refund once, dated today, and returns the reversal's id.
func ReverseRefund(ctx context.Context, tx pgx.Tx, requestID, contractID, entryID string, today time.Time) (string, error) {
	if !db.IsUUID(requestID) || !billing.IsDate(today) {
		return "", &Error{Reason: InvalidInput, Field: "request_id"}
	}
	if _, err := lockContract(ctx, tx, contractID); err != nil {
		return "", err
	}
	var id, other, reverses string
	var refund bool // the replayed row must reverse a refund, not another deposit entry
	err := tx.QueryRow(ctx, `SELECT e.id::text, e.contract_id::text, coalesce(e.reverses_id::text, ''), coalesce(t.type = 'refunded', false)
		FROM deposit_entries e LEFT JOIN deposit_entries t ON t.id = e.reverses_id WHERE e.request_id = $1`,
		requestID).Scan(&id, &other, &reverses, &refund)
	if err == nil {
		if other != contractID || reverses != entryID || !refund {
			return "", &Error{Reason: RequestReused}
		}
		return id, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	var amount int64
	var reversed bool
	if err := tx.QueryRow(ctx, `SELECT amount, EXISTS (SELECT 1 FROM deposit_entries x WHERE x.reverses_id = e.id) FROM deposit_entries e
		WHERE e.id = $1 AND e.contract_id = $2 AND e.type = 'refunded'`, entryID, contractID).Scan(&amount, &reversed); err != nil {
		return "", missing(err)
	}
	if reversed {
		return "", &Error{Reason: Reversed}
	}
	err = tx.QueryRow(ctx, `INSERT INTO deposit_entries (landlord_id, contract_id, type, amount, entry_date, reverses_id, request_id)
		VALUES (nullif(current_setting('app.landlord_id', true), '')::uuid, $1, 'reversal', $2, $3::date, $4, $5) RETURNING id::text`,
		contractID, amount, today.Format(time.DateOnly), entryID, requestID).Scan(&id)
	if db.ErrCode(err) == "23505" {
		return "", &Error{Reason: RequestReused}
	}
	return id, err
}

// ReturnCredit records a credit return and returns its payment id (FR-14). A retry with the same request id and details returns
// it.
func ReturnCredit(ctx context.Context, tx pgx.Tx, m Money) (string, error) {
	if err := m.check(); err != nil {
		return "", err
	}
	if _, err := lockContract(ctx, tx, m.ContractID); err != nil {
		return "", err
	}
	var id, contractID, kind, method, reverses string
	var amount int64
	var on time.Time
	err := tx.QueryRow(ctx, `SELECT id::text, contract_id::text, kind, method, coalesce(reverses_id::text, ''), amount, received_on
		FROM payments WHERE request_id = $1`, m.RequestID).Scan(&id, &contractID, &kind, &method, &reverses, &amount, &on)
	if err == nil {
		if contractID != m.ContractID || kind != payments.KindCreditReturn || reverses != "" || method != m.Method || amount != m.Amount ||
			!billing.Date(on.Year(), on.Month(), on.Day()).Equal(m.On) {
			return "", &Error{Reason: RequestReused}
		}
		return id, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	if err := movedOutSince(ctx, tx, m.ContractID, m.On); err != nil {
		return "", err
	}
	a, err := payments.Load(ctx, tx, m.ContractID)
	if err != nil {
		return "", err
	}
	if m.Amount > a.Credit() {
		return "", &Error{Reason: AboveCredit}
	}
	err = tx.QueryRow(ctx, `INSERT INTO payments (landlord_id, contract_id, kind, amount, method, received_on, request_id, recorded_by)
		VALUES (nullif(current_setting('app.landlord_id', true), '')::uuid, $1, 'credit_return', $2, $3, $4::date, $5,
			nullif(current_setting('app.user_id', true), '')::uuid) RETURNING id::text`,
		m.ContractID, m.Amount, m.Method, m.On.Format(time.DateOnly), m.RequestID).Scan(&id)
	if db.ErrCode(err) == "23505" {
		return "", &Error{Reason: RequestReused}
	}
	return id, err
}

// ReverseCreditReturn reverses a credit return once, dated today, and returns the reversal's id.
func ReverseCreditReturn(ctx context.Context, tx pgx.Tx, requestID, contractID, paymentID string, today time.Time) (string, error) {
	if !db.IsUUID(requestID) || !billing.IsDate(today) {
		return "", &Error{Reason: InvalidInput, Field: "request_id"}
	}
	if _, err := lockContract(ctx, tx, contractID); err != nil {
		return "", err
	}
	var id, other, kind, reverses string
	err := tx.QueryRow(ctx, `SELECT id::text, contract_id::text, kind, coalesce(reverses_id::text, '') FROM payments WHERE request_id = $1`,
		requestID).Scan(&id, &other, &kind, &reverses)
	if err == nil {
		if other != contractID || kind != payments.KindCreditReturn || reverses != paymentID {
			return "", &Error{Reason: RequestReused}
		}
		return id, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	var method string
	var amount int64
	var reversed bool
	if err := tx.QueryRow(ctx, `SELECT method, amount, EXISTS (SELECT 1 FROM payments x WHERE x.reverses_id = p.id) FROM payments p
		WHERE p.id = $1 AND p.contract_id = $2 AND p.kind = 'credit_return' AND p.reverses_id IS NULL`, paymentID, contractID).
		Scan(&method, &amount, &reversed); err != nil {
		return "", missing(err)
	}
	if reversed {
		return "", &Error{Reason: Reversed}
	}
	err = tx.QueryRow(ctx, `INSERT INTO payments (landlord_id, contract_id, kind, amount, method, received_on, reverses_id, request_id, recorded_by)
		VALUES (nullif(current_setting('app.landlord_id', true), '')::uuid, $1, 'credit_return', $2, $3, $4::date, $5, $6,
			nullif(current_setting('app.user_id', true), '')::uuid) RETURNING id::text`,
		contractID, amount, method, today.Format(time.DateOnly), paymentID, requestID).Scan(&id)
	if db.ErrCode(err) == "23505" {
		return "", &Error{Reason: RequestReused}
	}
	return id, err
}
