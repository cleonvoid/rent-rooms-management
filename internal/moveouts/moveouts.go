// Package moveouts settles a contract at move-out (SPEC-10): the settlement bill for the part month, the deposit applied to
// the balance, the refund and the credit returned, and the undo. It calls bills, payments and readings; only web calls it.
package moveouts

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/cleonvoid/rent-rooms-management/internal/bills"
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
	return Settlement{}, errNotImplemented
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
