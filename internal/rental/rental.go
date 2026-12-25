// Package rental stores tenants, contracts, starting readings, deposits and paper settlements (SPEC-04). Every function runs on
// the caller's transaction, which db.InTx has opened for one landlord; dates are billing.Date values (Asia/Ho_Chi_Minh).
package rental

import (
	"errors"
	"time"
)

// Reason is a refusal the web layer turns into a 409 or 422 with a message (SPEC-04 §3 Routes).
type Reason string

const (
	NotFound          Reason = "not_found"           // no such room, contract, tenant, entry or settlement for this landlord
	InvalidInput      Reason = "invalid_input"       // Field names the input
	NoSetup           Reason = "no_setup"            // first setup isn't done (FR-1)
	SetupFixed        Reason = "setup_fixed"         // a contract exists, so setup can't change (FR-1)
	RoomNotLettable   Reason = "room_not_lettable"   // archived or under repair (FR-2, Q-33)
	Overlap           Reason = "contract_overlap"    // another contract covers a day; Day = its move-in (FR-10)
	ReadingMissing    Reason = "reading_missing"     // Field = the meter kind (FR-6)
	RequestReused     Reason = "request_reused"      // the request_id was used with other content or another contract
	ContractClosed    Reason = "contract_closed"     // settled on paper or cancelled
	OpeningNotAllowed Reason = "opening_not_allowed" // an opening entry or confirm-0 on a new or notebook-mode contract (FR-4)
	OpeningExists     Reason = "opening_exists"      // a live opening entry already exists (FR-5)
	AlreadyReversed   Reason = "already_reversed"
	NotReversible     Reason = "not_reversible" // a reversal can't be reversed
	AmountsChanged    Reason = "amounts_changed"
	AlreadySettled    Reason = "already_settled"
	NotCurrent        Reason = "settlement_not_current"
	LaterContract     Reason = "later_contract" // a contract starts on or after the move-out date (FR-11)
	RoomArchived      Reason = "room_archived"
	DepositHeld       Reason = "deposit_held" // cancel needs nothing held (FR-12)
	HasHistory        Reason = "has_history"  // delete needs nothing but start readings, terms and occupants (FR-12)
	BillLive          Reason = "bill_live"    // a live bill blocks a cancel, or a move-out in or before its month (SPEC-06 FR-22)
	NoRepresentative  Reason = "no_representative"
	OccupantExists    Reason = "occupant_exists"    // the tenant is already in the contract on that date
	DateOutside       Reason = "date_outside"       // before move-in or on/after move-out
	TenantInContract  Reason = "tenant_in_contract" // a tenant in a contract can't be deleted
	Unreadable        Reason = "unreadable"         // a stored ID number doesn't open with this key
	ChangesAfter      Reason = "changes_after"      // a dated change starts on or after the move-out date
	MovedOut          Reason = "moved_out"          // moved out in the app: terms, deposits, cancel and delete wait for its undo (SPEC-10 FR-12)
	InForce           Reason = "in_force"           // a change already in force can't be withdrawn
	NothingScheduled  Reason = "nothing_scheduled"  // no change of that kind starts on that day
	LaterChangeFirst  Reason = "later_change_first" // a later change of that kind follows: withdraw it first
	PaymentLive       Reason = "payment_live"       // cancel needs every payment reversed (SPEC-07 FR-14)
	ApplicationEntry  Reason = "application_entry"  // a deposit used for a bill is reversed through payments (SPEC-07 FR-10)
	BelowApplied      Reason = "below_applied"      // the reversal would leave less held than was used for bills (SPEC-07 FR-11)
)

// Error is a refusal.
type Error struct {
	Reason Reason
	Field  string
	Day    time.Time
}

func (e *Error) Error() string {
	s := string(e.Reason)
	if e.Field != "" {
		s += " " + e.Field
	}
	if !e.Day.IsZero() {
		s += " " + e.Day.Format(time.DateOnly)
	}
	return s
}

// ErrNotImplemented is returned by the C-04-001 skeleton until a later card fills the function in.
var ErrNotImplemented = errors.New("not implemented")
