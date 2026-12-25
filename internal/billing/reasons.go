// Package billing prices bill lines (SPEC-02). Money in and out is whole VND in int64; exact work uses big.Rat; dates are
// midnight in Asia/Ho_Chi_Minh and periods are [From, To).
package billing

import (
	"time"
	_ "time/tzdata" // the zone must load on a server image without zoneinfo
)

// Reason is a refusal or hold code (SPEC-02 §3 Code). Row 6 gives each one its Vietnamese and English text.
type Reason string

const (
	NoTariff              Reason = "no_tariff"
	NoVATRate             Reason = "no_vat_rate"
	TariffInvalid         Reason = "tariff_invalid"
	ReadingBelowPrevious  Reason = "reading_below_previous"
	EmptyPeriod           Reason = "empty_period"
	AmountTooLarge        Reason = "amount_too_large"
	NoCount               Reason = "no_count"
	InvalidInput          Reason = "invalid_input"
	InvalidVATDate        Reason = "invalid_vat_date"
	VATDateUnconfirmed    Reason = "vat_date_unconfirmed"
	CategoryUnknown       Reason = "category_unknown"
	DeclarationUnknown    Reason = "declaration_unknown"
	ZeroQuota             Reason = "zero_quota"
	LeaseUnknown          Reason = "lease_unknown"
	CaseUnconfirmed       Reason = "case_unconfirmed"
	DeclaredPeopleChanged Reason = "declared_people_changed"
	PeriodNotRegular      Reason = "period_not_regular"
)

// Error is a refusal. Day is set for no_tariff (first uncovered day) and no_vat_rate (the reconciliation date, or the window's
// first day without a confirmed rate).
type Error struct {
	Reason Reason
	Day    time.Time
}

func (e *Error) Error() string {
	if e.Day.IsZero() {
		return string(e.Reason)
	}
	return string(e.Reason) + " " + e.Day.Format(time.DateOnly)
}

// VN is the time zone for every billing date.
var VN = mustLoad("Asia/Ho_Chi_Minh")

func mustLoad(name string) *time.Location {
	l, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return l
}

// Date is midnight of a calendar day in Asia/Ho_Chi_Minh, the only form of date the functions accept.
func Date(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, VN) }

// Period is [From, To).
type Period struct{ From, To time.Time }

// check refuses dates that aren't midnight in Asia/Ho_Chi_Minh (invalid_input) and an empty or reversed period (empty_period, FR-10).
func (p Period) check() error {
	if !IsDate(p.From) || !IsDate(p.To) {
		return &Error{Reason: InvalidInput}
	}
	if !p.To.After(p.From) {
		return &Error{Reason: EmptyPeriod}
	}
	return nil
}

// IsDate reports whether t is midnight of a day in Asia/Ho_Chi_Minh, as Date makes it.
func IsDate(t time.Time) bool {
	return t.Location() == VN && t.Equal(Date(t.Year(), t.Month(), t.Day()))
}

// TrueFirst compares two flags for sorting: rows with true come first.
func TrueFirst(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return -1
	}
	return 1
}
