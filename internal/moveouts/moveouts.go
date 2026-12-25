// Package moveouts settles a contract at move-out (SPEC-10): the settlement bill for the part month, the deposit applied to
// the balance, the refund and the credit returned, and the undo. It calls bills, payments and readings; only web calls it.
package moveouts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/cleonvoid/rent-rooms-management/internal/billing"
	"github.com/cleonvoid/rent-rooms-management/internal/bills"
	"github.com/cleonvoid/rent-rooms-management/internal/payments"
	"github.com/cleonvoid/rent-rooms-management/internal/rental"
)

// Reason says why a change was refused.
type Reason string

// Refusals.
const (
	NotFound      Reason = "not_found"
	InvalidInput  Reason = "invalid_input"  // Error.Field names the field
	Changed       Reason = "changed"        // what she saw is no longer what would be stored (FR-8)
	NotReady      Reason = "not_ready"      // the settlement has a problem (FR-4)
	RequestReused Reason = "request_reused" // a request id with any other input (FR-11)
	Closed        Reason = "closed"         // cancelled or settled on paper
	MovedOut      Reason = "moved_out"      // already moved out
	NotMovedOut   Reason = "not_moved_out"  // a refund or credit return on a contract that hasn't moved out
	BillLive      Reason = "bill_live"      // a live monthly bill in or after the move-out month (FR-10)
	ChangesAfter  Reason = "changes_after"  // a scheduled change after the move-out date (FR-10)
	ReturnLive    Reason = "return_live"    // undo while a refund or credit return isn't reversed (FR-16)
	LaterContract Reason = "later_contract" // undo with a later contract in the room (FR-16)
	RoomArchived  Reason = "room_archived"  // undo after the room was archived (FR-16)
	NotCurrent    Reason = "not_current"    // undo of a move-out that isn't the live one
	AboveHeld     Reason = "above_held"     // a refund above the deposit held (FR-13)
	AboveCredit   Reason = "above_credit"   // a credit return above the credit (FR-14)
	Reversed      Reason = "reversed"       // already reversed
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

// MaxAmount is the largest application, refund or credit return in one entry (DEC-6).
const MaxAmount = 1_000_000_000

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

var errNotImplemented = errors.New("moveouts: not implemented")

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
	s.Apply = min(s.Held, max(s.Balance, 0), MaxAmount)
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
		if v < 0 || v > MaxAmount {
			return contract{}, &Error{Reason: InvalidInput, Field: []string{"damage", "cleaning", "other_fee"}[i]}
		}
	}
	if !isDate(in.MoveOut) || !isDate(in.Today) {
		return contract{}, &Error{Reason: InvalidInput, Field: "moved_out_on"}
	}
	var start time.Time
	var existing, cancelled, settled, out bool
	err := tx.QueryRow(ctx, `SELECT start_date, existing, cancelled_at IS NOT NULL, contract_settled(id), contract_moved_out(id)
		FROM contracts WHERE id = $1`, in.ContractID).Scan(&start, &existing, &cancelled, &settled, &out)
	if errors.Is(err, pgx.ErrNoRows) || pgCode(err) == "22P02" { // none for this landlord, or not a uuid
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

func isDate(t time.Time) bool {
	return !t.IsZero() && t.Location() == billing.VN && t.Equal(billing.Date(t.Year(), t.Month(), t.Day()))
}

func pgCode(err error) string {
	var pe interface{ SQLState() string }
	if errors.As(err, &pe) {
		return pe.SQLState()
	}
	return ""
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

// MoveOut records the move-out, issues the settlement and applies the deposit, once per request id (FR-8, FR-11).
func MoveOut(ctx context.Context, tx pgx.Tx, r Request) (Result, error) {
	return Result{}, errNotImplemented
}

// Current is a contract's live move-out.
type Current struct {
	ID, BillID      string
	On              time.Time
	NotebookChecked bool
}

// Load returns the contract's live move-out, false when it has none.
func Load(ctx context.Context, tx pgx.Tx, contractID string) (Current, bool, error) {
	return Current{}, false, errNotImplemented
}

// Undo undoes a move-out that made no bill (FR-16).
func Undo(ctx context.Context, tx pgx.Tx, requestID, contractID, moveOutID string, today time.Time) error {
	return errNotImplemented
}

// VoidSettlement voids a settlement bill with a row 6 void reason and undoes its move-out (FR-16).
func VoidSettlement(ctx context.Context, tx pgx.Tx, billID, reason, requestID string, today time.Time) error {
	return errNotImplemented
}

// Methods of a refund or credit return.
const (
	MethodCash     = "cash"
	MethodTransfer = "transfer"
)

// Money is a refund or a credit return: the day she paid it, not before the move-out and not after Today.
type Money struct {
	RequestID, ContractID, Method string
	Amount                        int64
	On, Today                     time.Time
}

// Refund records a refunded deposit entry and returns its id (FR-13).
func Refund(ctx context.Context, tx pgx.Tx, m Money) (string, error) { return "", errNotImplemented }

// ReverseRefund reverses a refund once, dated today, and returns the reversal's id.
func ReverseRefund(ctx context.Context, tx pgx.Tx, requestID, contractID, entryID string, today time.Time) (string, error) {
	return "", errNotImplemented
}

// ReturnCredit records a credit return and returns its payment id (FR-14).
func ReturnCredit(ctx context.Context, tx pgx.Tx, m Money) (string, error) {
	return "", errNotImplemented
}

// ReverseCreditReturn reverses a credit return once, dated today, and returns the reversal's id.
func ReverseCreditReturn(ctx context.Context, tx pgx.Tx, requestID, contractID, paymentID string, today time.Time) (string, error) {
	return "", errNotImplemented
}
