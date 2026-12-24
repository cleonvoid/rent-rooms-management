// Package payments records money received for a contract and works out what is still owed (SPEC-07): the balance, the
// oldest-first spread over live bills, payments and their reversals, deposits applied to a debt, and who owes.
package payments

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Reason says why a change was refused.
type Reason string

const (
	NotFound        Reason = "not_found"        // no such contract, payment or deposit entry for this landlord
	InvalidInput    Reason = "invalid_input"    // Field names the input
	ContractClosed  Reason = "contract_closed"  // cancelled or settled on paper (FR-13)
	RequestReused   Reason = "request_reused"   // the request id was used with other details (FR-7)
	ConfirmCredit   Reason = "confirm_credit"   // above what is owed: Credit and CreditAfter say what to confirm (FR-5)
	AlreadyReversed Reason = "already_reversed" // a payment is reversed at most once (FR-8)
	NotReversible   Reason = "not_reversible"   // a reversal, or a deposit entry that isn't an application (FR-8, FR-10)
	AboveHeld       Reason = "above_held"       // more than the deposit held in the app (FR-9)
	AboveBalance    Reason = "above_balance"    // more than the balance owed (FR-9)
	Changed         Reason = "changed"          // held or balance changed since the form was shown (FR-9)
)

// Methods a payment can have; MethodDeposit is written only by ApplyDeposit.
const (
	MethodCash     = "cash"
	MethodTransfer = "transfer"
	MethodDeposit  = "deposit"
)

// MaxAmount is the largest payment or application (FR-3).
const MaxAmount = 1_000_000_000

// Error is a refusal.
type Error struct {
	Reason              Reason
	Field               string
	Credit, CreditAfter int64 // ConfirmCredit: the part of this payment kept as credit (X), and the credit after it (Y)
}

func (e *Error) Error() string {
	if e.Field != "" {
		return "payments: " + string(e.Reason) + " (" + e.Field + ")"
	}
	return "payments: " + string(e.Reason)
}

// ErrNotImplemented is returned by the skeleton (C-07-001).
var ErrNotImplemented = errors.New("payments: not implemented")

// BillStatus is one live bill with what the payments cover of it, oldest first (FR-2).
type BillStatus struct {
	BillID string
	Period time.Time // the bill's month, day 1
	Due    int64     // total + adjustments
	Paid   int64     // the part payments cover
	Left   int64     // Due - Paid
}

// IsPaid is true when nothing is left; a 0 đ bill is paid.
func (b BillStatus) IsPaid() bool { return b.Left == 0 }

// Account is a contract's money: Balance > 0 is owed, < 0 is credit (FR-1).
type Account struct {
	Balance       int64
	Bills         []BillStatus // live bills, oldest first
	LastPaymentID string       // the newest payment or reversal; "" when none
}

// Owed is what is owed now, 0 with credit.
func (a Account) Owed() int64 { return max(a.Balance, 0) }

// Credit is the credit now, 0 when something is owed.
func (a Account) Credit() int64 { return max(-a.Balance, 0) }

// Load gives a contract's account.
func Load(ctx context.Context, tx pgx.Tx, contractID string) (Account, error) {
	return Account{}, ErrNotImplemented
}

// Payment is a stored payment or reversal.
type Payment struct {
	ID, ContractID, Method string
	Amount                 int64
	ReceivedOn             time.Time
	ReversesID             string // a reversal names its payment
	ReversedBy             string // the reversal of this payment, "" when none
	DepositEntryID         string // a deposit payment's entry
	At                     time.Time
}

// List gives a contract's payments and reversals, newest first.
func List(ctx context.Context, tx pgx.Tx, contractID string) ([]Payment, error) {
	return nil, ErrNotImplemented
}

// NewPayment is one cash or transfer payment (FR-3 to FR-5). Confirmed is the credit (X) she confirmed; 0 when none.
type NewPayment struct {
	RequestID, ContractID, Method string
	Amount                        int64
	ReceivedOn                    time.Time
	Today                         time.Time // the server's date in Asia/Ho_Chi_Minh (FR-4)
	Confirmed                     int64
}

// Record saves a payment and returns its id; a replayed RequestID returns the original (FR-7).
func Record(ctx context.Context, tx pgx.Tx, p NewPayment) (string, error) {
	return "", ErrNotImplemented
}

// Reverse records the one reversal of a payment, dated today, and returns its id. A deposit payment is reversed with its
// deposit entry (FR-8, FR-10).
func Reverse(ctx context.Context, tx pgx.Tx, requestID, paymentID string, today time.Time) (string, error) {
	return "", ErrNotImplemented
}

// Application applies deposit money to the debt (FR-9). SeenHeld and SeenBalance are what the form showed.
type Application struct {
	RequestID, ContractID string
	Amount                int64
	Today                 time.Time
	SeenHeld, SeenBalance int64
}

// Offer is the amount the apply form fills in: the smaller of held and owed, 0 when nothing can be applied (FR-9).
func Offer(ctx context.Context, tx pgx.Tx, contractID string) (int64, error) {
	return 0, ErrNotImplemented
}

// ApplyDeposit writes the applied deposit entry and its deposit payment and returns the payment's id.
func ApplyDeposit(ctx context.Context, tx pgx.Tx, a Application) (string, error) {
	return "", ErrNotImplemented
}

// ReverseApplication reverses an applied deposit entry, named by its id, with its payment (FR-10), and returns the
// payment reversal's id.
func ReverseApplication(ctx context.Context, tx pgx.Tx, requestID, contractID, entryID string, today time.Time) (string, error) {
	return "", ErrNotImplemented
}

// Owing is one row of Who owes (FR-16).
type Owing struct {
	ContractID, RoomID, RoomName, BuildingID, BuildingName string
	Representative                                         string // today's, for the page only
	Balance                                                int64
	Oldest                                                 time.Time // the oldest unpaid bill's month
}

// Owes lists every open contract with a balance above 0: buildings by name, oldest unpaid month first, then room (FR-16).
func Owes(ctx context.Context, tx pgx.Tx, today time.Time) ([]Owing, error) {
	return nil, ErrNotImplemented
}

// HomeLine is Home's owes line (FR-17).
type HomeLine struct {
	Rooms int
	Total int64
}

// Home gives how many contracts owe and the total.
func Home(ctx context.Context, tx pgx.Tx, today time.Time) (HomeLine, error) {
	return HomeLine{}, ErrNotImplemented
}
