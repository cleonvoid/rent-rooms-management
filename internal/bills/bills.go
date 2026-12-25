// Package bills turns a month's readings, contracts and prices into bills, checks them against the room check and the
// building's EVN invoice, issues them exactly once, and voids or adjusts them afterwards (SPEC-06).
package bills

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/cleonvoid/rent-rooms-management/internal/billing"
	"github.com/cleonvoid/rent-rooms-management/internal/rental"
)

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
	NotFound       Reason = "not_found"
	InvalidInput   Reason = "invalid_input"   // Error.Field names the field
	Stale          Reason = "stale"           // the invoice version she saw is not the current one
	Changed        Reason = "changed"         // what she saw is no longer what would be stored: check again
	RequestReused  Reason = "request_reused"  // a request id with other details, or another month
	Voided         Reason = "voided"          // the bill is voided
	BelowZero      Reason = "below_zero"      // the bill plus its adjustments would go below 0
	BillLive       Reason = "bill_live"       // the month already has a live bill
	Settled        Reason = "settled"         // the contract is settled on paper (DEC-6) or cancelled
	MovedOut       Reason = "moved_out"       // a moved-out contract's monthly bills never change (row 10 FR-12)
	SettlementBill Reason = "settlement_bill" // a settlement is voided with its move-out (moveouts.VoidSettlement)
	NotCovered     Reason = "not_unclear"     // a review tried to judge a charge that isn't unclear, or one outside the invoice
	OutsideWindow  Reason = "outside_window"  // a reconciliation date outside the VAT window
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

// Deduction is a settlement line coded by its reason, with no fee or rule (row 10 FR-5).
type Deduction struct {
	Code   string
	Amount int64
}

// Problem is one reason a bill can't be issued. Kind is the meter kind for reading problems.
type Problem struct {
	Reason Reason
	Kind   string
	Detail billing.Reason
}

// Line is one charge of a bill. FeeID and RuleID are empty on the rent line.
type Line struct {
	Code           string
	FeeID          string
	RuleID         string
	FeeName        string
	Electricity    bool   // from the building's electricity fee
	Quantity       string // exact, as text
	UnitPrice      int64
	BeforeVAT      int64
	VATBP          int
	Amount         int64
	NormalRent     int64  // on an overridden rent line: the amount without the override
	Overridden     bool   // the rent line carries a rent change, so a normal rent of 0 đ still shows as changed
	OverrideReason string // the rent change's reason, in a preview only

	src billing.Line // the priced line, for the snapshot's detail (FR-17)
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
	Unchecked                                []Problem // a settlement's flat electricity issues "not checked" for these (row 10 FR-6)
	RoomCheck                                *RoomCheck
	VATPreview                               []billing.PreviewAmount // while held vat_date_unconfirmed (FR-9)
	VATUncovered                             time.Time               // first window day with no confirmed rate
	ReconciliationDate                       time.Time               // the latest she entered, zero when none
	Fingerprint                              string                  // what she saw (FR-15)

	used                       []used // the readings each metered line used (FR-17, FR-18)
	overrideID, overrideReason string
	ackID                      string          // the acknowledgement that released the room check
	comparison                 *billing.Priced // the room check's comparison, for the snapshot
	settlement                 bool            // made by Settlement (row 10)
	cap                        *Cap            // a settlement's invoice check, for the snapshot
}

// used is one metered kind's readings and usage.
type used struct {
	Kind                              string
	PreviousID, NewID                 string
	PreviousIsStart                   bool
	Previous, New, OldFinal, NewStart *int64
	Usage                             int64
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
	At                 time.Time
}

// Month is the Check and issue screen's data (FR-13).
type Month struct {
	Month  time.Time
	Bills  []Bill   // every contract of FR-1 with no live bill, problems first
	Issued []Issued // issued and voided bills of the month
	Caps   []Cap    // one per building with a bill with electricity
}

// InvoiceEdit is one save of an invoice; Version 0 is a first entry.
type InvoiceEdit struct {
	BuildingID  string
	Month       time.Time
	KWh, Amount int64
	Version     int
}

// ReviewInput judges the unclear charges under an invoice (FR-12).
type ReviewInput struct {
	InvoiceID string
	Version   int             // the invoice version she saw
	Covered   map[string]bool // contract id → covered, for every unclear charge
	Seen      map[string]int64
	Basis     string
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

// ForContract gives a contract's bills, newest first, without lines or adjustments.
func ForContract(ctx context.Context, tx pgx.Tx, contractID string) ([]Issued, error) {
	return issuedWhere(ctx, tx, `b.contract_id = $1 ORDER BY b.period DESC, b.issued_at DESC`, contractID)
}

// issuedWhere lists stored bills, without lines or adjustments; Period is the month (Load gives the move-in period).
func issuedWhere(ctx context.Context, tx pgx.Tx, where string, arg any) ([]Issued, error) {
	rows, err := tx.Query(ctx, `SELECT b.id::text, b.contract_id::text, r.name, b.period, b.total, b.issued_at, b.voided_at, coalesce(b.void_reason, '')
		FROM bills b JOIN contracts c ON c.id = b.contract_id JOIN rooms r ON r.id = c.room_id WHERE `+where, arg)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Issued, error) {
		var b Issued
		var period time.Time
		var voided *time.Time
		err := r.Scan(&b.ID, &b.ContractID, &b.RoomName, &period, &b.Total, &b.IssuedAt, &voided, &b.VoidReason)
		m := billing.Date(period.Year(), period.Month(), 1)
		b.Period = billing.Period{From: m, To: m.AddDate(0, 1, 0)}
		if voided != nil {
			b.VoidedAt = *voided
		}
		return b, err
	})
}

// AdjustInput is one adjustment (FR-21).
type AdjustInput struct {
	RequestID, BillID, Reason string
	Amount                    int64
}

// HomeCount is Home's bills line (FR-23).
type HomeCount struct {
	Month          time.Time
	Ready, Waiting int
	Contracts      int // contracts of FR-1 in the month; 0 → "no bill to make"
}

// Home gives the month Home shows and its counts (FR-23): the earliest month from the first app month with a contract still
// to bill, else today's month. ok is false before setup.
// shortcut: one query per month from the first app month; keep the earliest open month when years of months make Home slow.
func Home(ctx context.Context, tx pgx.Tx, today time.Time) (h HomeCount, ok bool, err error) {
	setup, ok, err := rental.LoadSetup(ctx, tx)
	if err != nil || !ok {
		return HomeCount{}, ok, err
	}
	t := today.In(billing.VN)
	h.Month = later(billing.Date(t.Year(), t.Month(), 1), setup.FirstPeriod)
	for m := setup.FirstPeriod; !m.After(h.Month); m = m.AddDate(0, 1, 0) {
		cs, err := toBill(ctx, tx, m)
		if err != nil {
			return HomeCount{}, true, err
		}
		if len(cs) > 0 {
			h.Month = m
			break
		}
	}
	p, err := Preview(ctx, tx, h.Month)
	if err != nil {
		return HomeCount{}, true, err
	}
	for _, b := range p.Bills {
		if b.Ready() {
			h.Ready++
		} else {
			h.Waiting++
		}
	}
	h.Contracts = len(p.Bills)
	for _, b := range p.Issued {
		if b.VoidedAt.IsZero() {
			h.Contracts++
		}
	}
	return h, true, nil
}
