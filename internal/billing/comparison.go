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
}

// ComparisonBasis picks the Article 12(5) case for a room and period, or a hold reason (FR-4, DEC-4, Q-19).
func ComparisonBasis(room Room, p Period) (Basis, Reason, error) {
	return Basis{}, "", ErrNotImplemented
}

// Compare is the room's EVN comparison: its basis priced from the tariff, or held (FR-4).
func Compare(m Metered, room Room, r Rates) (Priced, error) { return Priced{}, ErrNotImplemented }

// MeteredTiered is the metered_tiered charge: exactly the room's comparison, held when it is held (DEC-5).
func MeteredTiered(m Metered, room Room, r Rates) (Priced, error) { return Compare(m, room, r) }

// RoomCheckResult compares a flat electricity amount with the comparison (FR-5).
type RoomCheckResult struct {
	Flat, Comparison, Excess int64
	Higher                   bool
	Hold                     Reason
}

// RoomCheck compares a flat amount (VAT included) with a comparison for the same usage and period (FR-5).
func RoomCheck(flat int64, comparison Priced) (RoomCheckResult, error) {
	return RoomCheckResult{}, ErrNotImplemented
}

// AddMonths adds n calendar months, keeping the day number or taking the month's last day when it is missing (DEC-4).
func AddMonths(t time.Time, n int) time.Time { return time.Time{} }

// RegularMonth reports whether a period is one regular month (SPEC-02 §3 Code).
func RegularMonth(p Period) bool { return false }
