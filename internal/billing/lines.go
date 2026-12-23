package billing

import (
	"math/big"
	"time"
)

// Line codes.
const (
	CodeMeteredFlat   = "metered_flat"
	CodeMeteredTiered = "metered_tiered"
	CodePerRoom       = "per_room"
	CodePerPerson     = "per_person"
	CodePerVehicle    = "per_vehicle"
	CodeRent          = "rent"
)

// Line is one priced bill line (SPEC-02 §3 Code).
type Line struct {
	Code      string
	Quantity  *big.Rat // usage, count or days, exact
	UnitPrice int64    // 0 on a tiered line, which has Tiers instead
	BeforeVAT int64    // shown rounded
	VATBP     int      // basis points; 0 for final prices
	Amount    int64    // rounded once, after VAT
	Period    Period   // the part's dates

	// Electricity priced from the tariff only.
	VATWindow          Period    // [to − 1, to + 7)
	ReconciliationDate time.Time // zero when none was given
	TariffID           string
	VATRateID          string
	Basis              Basis
	Tiers              []TierRow
}

// TierRow is one tier used by a tiered line.
type TierRow struct {
	Tier      int
	Limit     *big.Rat // scaled upper limit for the part; nil for the last tier
	KWh       *big.Rat // exact
	Price     int64    // VND/kWh before VAT
	BeforeVAT *big.Rat // exact
}

// Count is a dated occupant or vehicle count, valid over [From, To); a zero To is open.
type Count struct {
	From, To time.Time
	N        int64
}

// FlatLine is metered_flat: usage × a final price, never split and never taxed (FR-1, FR-9, DEC-3).
func FlatLine(p Period, usage, price int64) (Line, error) { return Line{}, ErrNotImplemented }

// RoomLine is per_room: the price for the period.
func RoomLine(p Period, price int64) (Line, error) { return Line{}, ErrNotImplemented }

// PerPersonLine is per_person: price × the occupants in force on the period's last day (FR-1, Q-8).
func PerPersonLine(p Period, price int64, counts []Count) (Line, error) {
	return Line{}, ErrNotImplemented
}

// PerVehicleLine is per_vehicle: price × the vehicles in force on the period's last day.
func PerVehicleLine(p Period, price int64, counts []Count) (Line, error) {
	return Line{}, ErrNotImplemented
}

// Rent is the rent for one calendar month: rent × days occupied / days in the month, rounded once (FR-6). monthStart is the
// month's first day. The move-in day counts and the move-out day doesn't; a zero time means none inside the month.
func Rent(monthStart time.Time, rent int64, moveIn, moveOut time.Time) (Line, error) {
	return Line{}, ErrNotImplemented
}

// Usage is current − previous in whole units (FR-7).
func Usage(previous, current int64) (int64, error) { return 0, ErrNotImplemented }

// UsageReplaced is the usage across a meter replacement: (oldFinal − oldPrevious) + (newCurrent − newStart) (FR-7).
func UsageReplaced(oldPrevious, oldFinal, newStart, newCurrent int64) (int64, error) {
	return 0, ErrNotImplemented
}
