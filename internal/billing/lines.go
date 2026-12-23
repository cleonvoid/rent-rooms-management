package billing

import (
	"math"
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
func FlatLine(p Period, usage, price int64) (Line, error) {
	return finalLine(p, CodeMeteredFlat, usage, price)
}

// RoomLine is per_room: the price for the period.
func RoomLine(p Period, price int64) (Line, error) { return finalLine(p, CodePerRoom, 1, price) }

// PerPersonLine is per_person: price × the occupants in force on the period's last day (FR-1, Q-8).
func PerPersonLine(p Period, price int64, counts []Count) (Line, error) {
	return countedLine(p, CodePerPerson, price, counts)
}

// PerVehicleLine is per_vehicle: price × the vehicles in force on the period's last day.
func PerVehicleLine(p Period, price int64, counts []Count) (Line, error) {
	return countedLine(p, CodePerVehicle, price, counts)
}

func countedLine(p Period, code string, price int64, counts []Count) (Line, error) {
	if err := p.check(); err != nil {
		return Line{}, err
	}
	if price < 0 {
		return Line{}, &Error{Reason: InvalidInput}
	}
	for _, c := range counts {
		if c.N < 0 || !isDate(c.From) || (!c.To.IsZero() && (!isDate(c.To) || !c.To.After(c.From))) {
			return Line{}, &Error{Reason: InvalidInput}
		}
	}
	last := p.To.AddDate(0, 0, -1)
	var found []Count
	for _, c := range counts {
		if !last.Before(c.From) && (c.To.IsZero() || last.Before(c.To)) {
			found = append(found, c)
		}
	}
	if len(found) != 1 {
		return Line{}, &Error{Reason: NoCount}
	}
	return finalLine(p, code, found[0].N, price)
}

// finalLine is quantity × a final price (VAT included), rounded once.
func finalLine(p Period, code string, quantity, price int64) (Line, error) {
	if err := p.check(); err != nil {
		return Line{}, err
	}
	if quantity < 0 || price < 0 {
		return Line{}, &Error{Reason: InvalidInput}
	}
	amount, err := Round(mul(quantity, price))
	if err != nil {
		return Line{}, err
	}
	return Line{Code: code, Quantity: big.NewRat(quantity, 1), UnitPrice: price, BeforeVAT: amount, Amount: amount, Period: p}, nil
}

// Rent is the rent for one calendar month: rent × days occupied / days in the month, rounded once (FR-6). monthStart is the
// month's first day. The move-in day counts and the move-out day doesn't; a zero time means none.
func Rent(monthStart time.Time, rent int64, moveIn, moveOut time.Time) (Line, error) {
	if !isDate(monthStart) || monthStart.Day() != 1 || rent < 0 ||
		(!moveIn.IsZero() && !isDate(moveIn)) || (!moveOut.IsZero() && !isDate(moveOut)) ||
		(!moveIn.IsZero() && !moveOut.IsZero() && moveOut.Before(moveIn)) {
		return Line{}, &Error{Reason: InvalidInput}
	}
	month := Period{From: monthStart, To: monthStart.AddDate(0, 1, 0)}
	from, to := month.From, month.To
	if moveIn.After(from) {
		from = moveIn
	}
	if !moveOut.IsZero() && moveOut.Before(to) {
		to = moveOut
	}
	occupied := max(days(from, to), 0)
	amount, err := Round(new(big.Rat).Mul(mul(rent, occupied), big.NewRat(1, days(month.From, month.To))))
	if err != nil {
		return Line{}, err
	}
	return Line{Code: CodeRent, Quantity: big.NewRat(occupied, 1), UnitPrice: rent, BeforeVAT: amount, Amount: amount, Period: month}, nil
}

// Usage is current − previous in whole units (FR-7).
func Usage(previous, current int64) (int64, error) {
	if previous < 0 || current < 0 {
		return 0, &Error{Reason: InvalidInput}
	}
	if current < previous {
		return 0, &Error{Reason: ReadingBelowPrevious}
	}
	return current - previous, nil
}

// UsageReplaced is the usage across a meter replacement: (oldFinal − oldPrevious) + (newCurrent − newStart) (FR-7).
func UsageReplaced(oldPrevious, oldFinal, newStart, newCurrent int64) (int64, error) {
	if oldPrevious < 0 || oldFinal < 0 || newStart < 0 || newCurrent < 0 {
		return 0, &Error{Reason: InvalidInput}
	}
	oldUse, err := Usage(oldPrevious, oldFinal)
	if err != nil {
		return 0, err
	}
	newUse, err := Usage(newStart, newCurrent)
	if err != nil {
		return 0, err
	}
	if oldUse > math.MaxInt64-newUse {
		return 0, &Error{Reason: AmountTooLarge}
	}
	return oldUse + newUse, nil
}
