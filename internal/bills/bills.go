// Package bills turns a month's readings, contracts and prices into bills, checks them against the room check and the
// building's EVN invoice, issues them exactly once, and voids or adjusts them afterwards (SPEC-06).
package bills

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/cleonvoid/rent-rooms-management/internal/billing"
)

// ErrNotImplemented is returned by the C-06-001 skeletons.
var ErrNotImplemented = errors.New("bills: not implemented")

// Reason is a problem that stops a bill (FR-4) or a refusal of a change. Problems are shown with their own text.
type Reason string

// Problems that stop a bill (FR-4). Reading problems use the readings.Problem names; rule and comparison problems carry the
// billing.Reason in Problem.Detail.
const (
	Missing               Reason = "missing"
	StartMissing          Reason = "start_missing"
	PreviousMissing       Reason = "previous_missing"
	BelowPrevious         Reason = "below_previous"
	ReplacementIncomplete Reason = "replacement_incomplete"
	HighUnaccepted        Reason = "high_unaccepted"
	NoRent                Reason = "no_rent"
	Rule                  Reason = "rule"            // a billing refusal or hold on a line; Detail is the billing.Reason
	ComparisonHeld        Reason = "comparison_held" // the room check can't be priced; Detail is the billing.Reason (Q-40)
	RoomCheckUnacked      Reason = "room_check_unacknowledged"
	InvoiceMissing        Reason = "invoice_missing" // "not checked" (Q-17)
	InvoiceExcess         Reason = "invoice_excess"
	InvoiceReviewNeeded   Reason = "invoice_review_needed"
	InvoiceReviewStale    Reason = "invoice_review_stale"
)

// Refusals of a change.
const (
	NotFound      Reason = "not_found"
	InvalidInput  Reason = "invalid_input"  // Error.Field names the field
	Stale         Reason = "stale"          // the invoice version she saw is not the current one
	Changed       Reason = "changed"        // what she saw is no longer what would be stored: check again
	RequestReused Reason = "request_reused" // a request id with other details, or another month
	Voided        Reason = "voided"         // the bill is voided
	BelowZero     Reason = "below_zero"     // the bill plus its adjustments would go below 0
	BillLive      Reason = "bill_live"      // the month already has a live bill
	Settled       Reason = "settled"        // the contract is settled on paper (DEC-6) or cancelled
	NotCovered    Reason = "not_unclear"    // a review tried to judge a charge that isn't unclear, or one outside the invoice
	OutsideWindow Reason = "outside_window" // a reconciliation date outside the VAT window
)

// Error is a refusal; Field names the form field for InvalidInput.
type Error struct {
	Reason Reason
	Field  string
}

func (e *Error) Error() string {
	if e.Field != "" {
		return "bills: " + string(e.Reason) + ": " + e.Field
	}
	return "bills: " + string(e.Reason)
}

// Fixed reason codes (DEC-4, DEC-2). Adjustments have no electricity reason (Q-41).
const (
	VoidWrongReading    = "wrong_reading"
	VoidWrongTerms      = "wrong_terms"
	VoidIssuedByMistake = "issued_by_mistake"

	AdjustDiscount        = "discount"
	AdjustFeeWaived       = "fee_waived"
	AdjustRentCorrection  = "rent_correction"
	AdjustWaterCorrection = "water_correction"
	AdjustOtherFee        = "other_fee"

	OverrideAgreedDiscount = "agreed_discount"
	OverridePartialMonth   = "partial_month"
	OverrideOther          = "other"

	BasisOwnEVNContract = "own_evn_contract"
	BasisFamilyPointB   = "family_point_b"
	BasisCheckedWithEVN = "checked_with_evn"
	BasisOtherChecked   = "other_checked"
)

// Line codes besides the billing ones.
const CodeRent = "rent"

// Problem is one reason a bill can't be issued. Kind is the meter kind for reading problems.
type Problem struct {
	Reason Reason
	Kind   string
	Detail billing.Reason
}

// Line is one charge of a bill. FeeID and RuleID are empty on the rent line.
type Line struct {
	Code        string
	FeeID       string
	RuleID      string
	FeeName     string
	Electricity bool   // from the building's electricity fee
	Quantity    string // exact, as text
	UnitPrice   int64
	BeforeVAT   int64
	VATBP       int
	Amount      int64
	NormalRent  int64 // on an overridden rent line: the amount without the override
}

// RoomCheck is the flat electricity charge against its comparison (FR-7, FR-8).
type RoomCheck struct {
	Flat, Comparison, Excess int64
	Higher                   bool
	Acknowledged             bool
}

// Bill is one contract's bill for a month, calculated, never stored by Preview.
type Bill struct {
	ContractID, RoomID, RoomName, BuildingID string
	Period                                   billing.Period
	Lines                                    []Line
	Total                                    int64 // the sum of Lines; meaningful when Priced
	Priced                                   bool  // every line could be priced
	Electricity                              bool  // a line from the electricity fee above 0 (FR-5)
	Problems                                 []Problem
	RoomCheck                                *RoomCheck
	VATPreview                               []billing.PreviewAmount // while held vat_date_unconfirmed (FR-9)
	VATUncovered                             time.Time               // first window day with no confirmed rate
	ReconciliationDate                       time.Time               // the latest she entered, zero when none
	Fingerprint                              string                  // what she saw (FR-15)
}

// Ready reports whether the bill can be issued now.
func (b Bill) Ready() bool { return len(b.Problems) == 0 && b.Priced }

// Invoice is a building's EVN invoice for a month (FR-10).
type Invoice struct {
	ID, BuildingID string
	Month          time.Time
	KWh, Amount    int64
	Version        int
}

// Charge is one counted electricity charge under an invoice (FR-11).
type Charge struct {
	ContractID string
	BillID     string // empty for a bill not yet issued
	Amount     int64
	Covered    bool // by its facts: student or worker, no direct supplier contract
}

// Cap is the invoice check of one building and month (FR-11, FR-12).
type Cap struct {
	BuildingID string
	Invoice    *Invoice // nil while she hasn't entered it
	Charges    []Charge
	Covered    int64 // the covered total, after a current review the reviewed covered total
	Total      int64
	Excess     int64
	Status     Reason // "" passes, or InvoiceMissing, InvoiceExcess, InvoiceReviewNeeded, InvoiceReviewStale
	ReviewID   string // the current review, if any
}

// Issued is a stored bill.
type Issued struct {
	ID, ContractID, RoomName string
	Period                   billing.Period
	Total                    int64
	Lines                    []Line
	IssuedAt                 time.Time
	VoidedAt                 time.Time // zero while live
	VoidReason               string
	ReplacesID               string
	Adjustments              []Adjustment
}

// Adjustment is a stored adjustment.
type Adjustment struct {
	ID, BillID, Reason string
	Amount             int64
}

// Month is the Check and issue screen's data (FR-13).
type Month struct {
	Month  time.Time
	Bills  []Bill   // every contract of FR-1 with no live bill, problems first
	Issued []Issued // issued and voided bills of the month
	Caps   []Cap    // one per building with a bill with electricity
}

// Preview calculates every bill of month and saves nothing (FR-1 to FR-9, FR-11, FR-13).
func Preview(ctx context.Context, tx pgx.Tx, month time.Time) (Month, error) {
	return Month{}, ErrNotImplemented
}

// InvoiceEdit is one save of an invoice; Version 0 is a first entry.
type InvoiceEdit struct {
	BuildingID  string
	Month       time.Time
	KWh, Amount int64
	Version     int
}

// SaveInvoice enters or corrects a building's invoice (FR-10). A stale version is refused with the current invoice.
func SaveInvoice(ctx context.Context, tx pgx.Tx, e InvoiceEdit) (Invoice, error) {
	return Invoice{}, ErrNotImplemented
}

// ReviewInput judges the unclear charges under an invoice (FR-12).
type ReviewInput struct {
	InvoiceID string
	Version   int             // the invoice version she saw
	Covered   map[string]bool // contract id → covered, for every unclear charge
	Seen      map[string]int64
	Basis     string
}

// Review stores a mixed-building review and returns its id.
func Review(ctx context.Context, tx pgx.Tx, r ReviewInput) (string, error) {
	return "", ErrNotImplemented
}

// Acknowledge stores her acknowledgement of a flat charge above its comparison (FR-8).
func Acknowledge(ctx context.Context, tx pgx.Tx, contractID string, month time.Time, flat, comparison int64) error {
	return ErrNotImplemented
}

// SetOverride sets the rent of one contract and month before issuing (FR-14).
func SetOverride(ctx context.Context, tx pgx.Tx, contractID string, month time.Time, amount int64, reason string) error {
	return ErrNotImplemented
}

// RemoveOverride removes it.
func RemoveOverride(ctx context.Context, tx pgx.Tx, contractID string, month time.Time) error {
	return ErrNotImplemented
}

// SetReconciliationDate stores the date she and the renter agreed the readings (FR-9). It never releases a bill.
func SetReconciliationDate(ctx context.Context, tx pgx.Tx, contractID string, month, date time.Time) error {
	return ErrNotImplemented
}

// Seen is one bill she saw ready: its contract and fingerprint.
type Seen struct{ ContractID, Fingerprint string }

// IssueRequest is one tap of "issue all ready" (FR-15).
type IssueRequest struct {
	RequestID string
	Month     time.Time
	Bills     []Seen
	Now       time.Time // the server clock: issued_at, so a test clock and Home agree
}

// Skip is a bill the request didn't issue, with why.
type Skip struct {
	ContractID string
	Reason     Reason
}

// IssueResult is what one request issued, retries included.
type IssueResult struct {
	Issued  []string // bill ids
	Skipped []Skip
}

// Issue issues the bills of r, each invoice group in its own transaction (FR-15, FR-16).
func Issue(ctx context.Context, pool *pgxpool.Pool, landlordID, userID string, r IssueRequest) (IssueResult, error) {
	return IssueResult{}, ErrNotImplemented
}

// Load gives one stored bill with its adjustments.
func Load(ctx context.Context, tx pgx.Tx, billID string) (Issued, error) {
	return Issued{}, ErrNotImplemented
}

// ForContract gives a contract's bills, newest first.
func ForContract(ctx context.Context, tx pgx.Tx, contractID string) ([]Issued, error) {
	return nil, ErrNotImplemented
}

// Void voids a live bill (FR-20).
func Void(ctx context.Context, tx pgx.Tx, billID, reason string) error {
	return ErrNotImplemented
}

// AdjustInput is one adjustment (FR-21).
type AdjustInput struct {
	RequestID, BillID, Reason string
	Amount                    int64
}

// Adjust adds an adjustment to a live bill and returns its id.
func Adjust(ctx context.Context, tx pgx.Tx, a AdjustInput) (string, error) {
	return "", ErrNotImplemented
}

// HomeCount is Home's bills line (FR-23).
type HomeCount struct {
	Month          time.Time
	Ready, Waiting int
	Contracts      int // contracts of FR-1 in the month; 0 → "no bill to make"
}

// Home gives the month Home shows and its counts. ok is false before setup.
func Home(ctx context.Context, tx pgx.Tx, today time.Time) (h HomeCount, ok bool, err error) {
	return HomeCount{}, false, ErrNotImplemented
}
