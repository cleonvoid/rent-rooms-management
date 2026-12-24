package billing

import "time"

// Category of the people in a room (Circular 60 Article 12(5)). Empty is unknown.
type Category string

const (
	Family  Category = "family"
	Student Category = "student"
	Worker  Category = "worker"
	Other   Category = "other" // a renter outside a family household who is neither student nor worker
)

// Room holds the facts the EVN comparison needs (FR-4). A nil pointer is a blank fact: unknown, never "no".
type Room struct {
	Category              Category
	FullyDeclared         *bool
	DeclaredPeople        int64
	DeclaredPeopleChanged bool // during the period (Q-8)
	LeaseStart            time.Time
	PlannedEnd            time.Time // zero when there is none
	DirectSupplier        *bool     // the renters signed their own supply contract with EVN (SPEC-06 FR-11)
}

// ComparisonBasis picks the Article 12(5) case for a room and period, or a hold reason (FR-4, DEC-4, Q-19).
func ComparisonBasis(room Room, p Period) (Basis, Reason, error) {
	if err := p.check(); err != nil {
		return Basis{}, "", err
	}
	if room.DeclaredPeople < 0 || (!room.LeaseStart.IsZero() && !isDate(room.LeaseStart)) ||
		(!room.PlannedEnd.IsZero() && !isDate(room.PlannedEnd)) {
		return Basis{}, "", &Error{Reason: InvalidInput}
	}
	quota := func(b Basis) (Basis, Reason, error) {
		if !RegularMonth(p) {
			return Basis{}, PeriodNotRegular, nil // Q-19: tier limits for an irregular period are unconfirmed
		}
		return b, "", nil
	}
	switch {
	case room.Category != Family && room.Category != Student && room.Category != Worker && room.Category != Other:
		return Basis{}, CategoryUnknown, nil
	case room.DeclaredPeopleChanged:
		return Basis{}, DeclaredPeopleChanged, nil
	case room.Category == Family:
		return quota(Full)
	case room.Category == Other:
		return Basis{}, CaseUnconfirmed, nil
	case room.FullyDeclared == nil:
		return Basis{}, DeclarationUnknown, nil
	case *room.FullyDeclared && room.DeclaredPeople == 0:
		return Basis{}, ZeroQuota, nil
	case *room.FullyDeclared:
		return quota(Basis{Quarters: room.DeclaredPeople})
	case room.LeaseStart.IsZero() || room.PlannedEnd.IsZero():
		return Basis{}, LeaseUnknown, nil
	case room.PlannedEnd.Before(AddMonths(room.LeaseStart, 12)):
		return Basis{Tier2All: true}, "", nil // no tier limits, so an irregular period doesn't hold it
	default:
		return Basis{}, CaseUnconfirmed, nil
	}
}

// Compare is the room's EVN comparison: its basis priced from the tariff, or held (FR-4).
func Compare(m Metered, room Room, r Rates) (Priced, error) {
	b, hold, err := ComparisonBasis(room, m.Period)
	if err != nil || hold != "" {
		return Priced{Hold: hold}, err
	}
	return PriceTiered(m, b, r)
}

// MeteredTiered is the metered_tiered charge: exactly the room's comparison, held when it is held (DEC-5).
func MeteredTiered(m Metered, room Room, r Rates) (Priced, error) { return Compare(m, room, r) }

// RoomCheckResult compares a flat electricity amount with the comparison (FR-5).
type RoomCheckResult struct {
	Flat, Comparison, Excess int64
	Higher                   bool
	Hold                     Reason
}

// RoomCheck compares a flat amount (VAT included) with a comparison for the same usage and period (FR-5). The comparison amount
// is already the sum of its rounded lines.
func RoomCheck(flat int64, comparison Priced) (RoomCheckResult, error) {
	if flat < 0 {
		return RoomCheckResult{}, &Error{Reason: InvalidInput}
	}
	if comparison.Hold != "" {
		return RoomCheckResult{Flat: flat, Hold: comparison.Hold}, nil
	}
	r := RoomCheckResult{Flat: flat, Comparison: comparison.Amount, Higher: flat > comparison.Amount}
	if r.Higher {
		r.Excess = flat - comparison.Amount
	}
	return r, nil
}

// AddMonths adds n calendar months, keeping the day number or taking the month's last day when it is missing (DEC-4). Go's
// AddDate would roll 2028-02-29 + 12 months over to 2029-03-01.
func AddMonths(t time.Time, n int) time.Time {
	first := time.Date(t.Year(), t.Month()+time.Month(n), 1, 0, 0, 0, 0, t.Location())
	return time.Date(first.Year(), first.Month(), min(t.Day(), lastDay(first)), 0, 0, 0, 0, t.Location())
}

// lastDay is the number of the last day of t's month.
func lastDay(t time.Time) int {
	return time.Date(t.Year(), t.Month()+1, 0, 0, 0, 0, 0, t.Location()).Day()
}

// RegularMonth reports whether a period is one regular month (SPEC-02 §3 Code): the same day number a month later (clamped to
// the month's end), or the last days of two consecutive months.
func RegularMonth(p Period) bool {
	next := AddMonths(p.From, 1)
	if next.Equal(p.To) {
		return true
	}
	return p.From.Day() == lastDay(p.From) && p.To.Day() == lastDay(p.To) && p.To.Year() == next.Year() && p.To.Month() == next.Month()
}
