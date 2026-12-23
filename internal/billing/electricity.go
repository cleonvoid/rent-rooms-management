package billing

import "time"

// Basis is how tier limits are set: Quarters of a full quota (4 = one full quota), or the tier 2 price for all usage.
type Basis struct {
	Quarters int64
	Tier2All bool
}

// Full is one full quota.
var Full = Basis{Quarters: 4}

// Metered is one room's electricity usage over a period, priced from the tariff.
type Metered struct {
	Period             Period
	KWh                int64
	ReconciliationDate time.Time // zero when the landlord gave none (FR-11, Q-18)
}

// VATSource says where a priced result's VAT rate came from (FR-11).
type VATSource string

const (
	FromWindow             VATSource = "window"
	FromReconciliationDate VATSource = "reconciliation_date"
)

// Priced is a tiered electricity charge or comparison: one line per tariff part (FR-9), or a hold.
type Priced struct {
	Lines   []Line
	Amount  int64 // sum of the rounded lines; 0 when held
	VATFrom VATSource

	Hold Reason // vat_date_unconfirmed, or a comparison hold (FR-4); Lines is empty when set

	// While held vat_date_unconfirmed: the amount for each confirmed rate in the window, and the first window day without one
	// (zero when every day has a rate).
	Preview   []PreviewAmount
	Uncovered time.Time
}

// PreviewAmount is what the period would cost at one confirmed VAT rate.
type PreviewAmount struct {
	VATRateID string
	VATBP     int
	Amount    int64
}

// VATWindow is [to − 1, to + 7) for a period (FR-11).
func VATWindow(p Period) Period {
	return Period{From: p.To.AddDate(0, 0, -1), To: p.To.AddDate(0, 0, 7)}
}

// PriceTiered prices metered usage from the tariff for a given basis, split at each tariff change, with one VAT rate (FR-2,
// FR-9, FR-11).
func PriceTiered(m Metered, b Basis, r Rates) (Priced, error) { return Priced{}, ErrNotImplemented }
