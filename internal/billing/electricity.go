package billing

import (
	"math/big"
	"slices"
	"time"
)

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
func PriceTiered(m Metered, b Basis, r Rates) (Priced, error) {
	p := m.Period
	if err := p.check(); err != nil {
		return Priced{}, err
	}
	if m.KWh < 0 || b.Quarters < 0 || (!b.Tier2All && b.Quarters == 0) ||
		(!m.ReconciliationDate.IsZero() && !IsDate(m.ReconciliationDate)) {
		return Priced{}, &Error{Reason: InvalidInput}
	}
	for _, v := range r.VAT {
		if v.BP < 0 || v.BP > 10000 { // the vat_rates CHECK, for rates passed as values
			return Priced{}, &Error{Reason: InvalidInput}
		}
	}
	parts, err := tariffParts(p, r.Tariffs)
	if err != nil {
		return Priced{}, err
	}

	w := VATWindow(p)
	price := func(v VATRate, from VATSource) (Priced, error) {
		out := Priced{VATFrom: from}
		for _, part := range parts {
			l, err := tieredLine(m, b, part, v, w)
			if err != nil {
				return Priced{}, err
			}
			out.Lines = append(out.Lines, l)
		}
		out.Amount, err = Total(out.Lines...)
		return out, err
	}

	// FR-11: a reconciliation date is checked first, whenever one is given.
	if rd := m.ReconciliationDate; !rd.IsZero() {
		if !covers(w.From, w.To, rd) {
			return Priced{}, &Error{Reason: InvalidVATDate}
		}
		v, ok := vatOn(r.VAT, rd)
		if !ok {
			return Priced{}, &Error{Reason: NoVATRate, Day: rd}
		}
		return price(v, FromReconciliationDate)
	}
	var (
		seen      []VATRate
		uncovered time.Time
	)
	for day := w.From; day.Before(w.To); day = day.AddDate(0, 0, 1) {
		v, ok := vatOn(r.VAT, day)
		switch {
		case !ok:
			if uncovered.IsZero() {
				uncovered = day
			}
		case len(seen) == 0 || seen[len(seen)-1].BP != v.BP: // two rows with one rate are one rate
			seen = append(seen, v)
		}
	}
	switch {
	case len(seen) == 0:
		return Priced{}, &Error{Reason: NoVATRate, Day: w.From}
	case len(seen) == 1 && uncovered.IsZero():
		return price(seen[0], FromWindow)
	}
	held := Priced{Hold: VATDateUnconfirmed, Uncovered: uncovered}
	for _, v := range seen {
		pv, err := price(v, FromWindow)
		if err != nil {
			return Priced{}, err
		}
		held.Preview = append(held.Preview, PreviewAmount{VATRateID: v.ID, VATBP: v.BP, Amount: pv.Amount})
	}
	return held, nil
}

// tariffPart is the part of a period priced at one tariff.
type tariffPart struct {
	Period
	tariff Tariff
}

// tariffParts splits a period at each tariff change, refusing no_tariff with the first uncovered day and tariff_invalid.
func tariffParts(p Period, tariffs []Tariff) ([]tariffPart, error) {
	sorted := slices.SortedFunc(slices.Values(tariffs), func(a, b Tariff) int { return a.From.Compare(b.From) })
	var parts []tariffPart
	cursor := p.From
	for _, t := range sorted {
		if !cursor.Before(p.To) {
			break
		}
		if !covers(t.From, t.To, cursor) {
			if t.From.After(cursor) {
				break
			}
			continue // ends before the cursor
		}
		if !validTiers(t.Tiers) {
			return nil, &Error{Reason: TariffInvalid}
		}
		end := p.To
		if !t.To.IsZero() && t.To.Before(end) {
			end = t.To
		}
		parts = append(parts, tariffPart{Period{From: cursor, To: end}, t})
		cursor = end
	}
	if cursor.Before(p.To) {
		return nil, &Error{Reason: NoTariff, Day: cursor}
	}
	return parts, nil
}

// covers reports whether [from, to) holds day; a zero to is open.
func covers(from, to, day time.Time) bool {
	return !day.Before(from) && (to.IsZero() || day.Before(to))
}

func vatOn(rates []VATRate, day time.Time) (VATRate, bool) {
	for _, v := range rates {
		if covers(v.From, v.To, day) {
			return v, true
		}
	}
	return VATRate{}, false
}

// tieredLine prices one tariff part: usage and tier limits × part days / period days (FR-9), exact until the one rounding.
func tieredLine(m Metered, b Basis, part tariffPart, v VATRate, w Period) (Line, error) {
	share := big.NewRat(days(part.From, part.To), days(m.Period.From, m.Period.To))
	usage := new(big.Rat).Mul(new(big.Rat).SetInt64(m.KWh), share)
	before := new(big.Rat)
	var rows []TierRow
	add := func(tier int, limit, kwh *big.Rat, price int64) {
		amount := new(big.Rat).Mul(kwh, new(big.Rat).SetInt64(price))
		before.Add(before, amount)
		rows = append(rows, TierRow{Tier: tier, Limit: limit, KWh: kwh, Price: price, BeforeVAT: amount})
	}
	if b.Tier2All {
		if usage.Sign() > 0 {
			add(2, nil, usage, part.tariff.Tiers[1].Price)
		}
	} else {
		quota := new(big.Rat).Mul(big.NewRat(b.Quarters, 4), share)
		lower := new(big.Rat)
		for _, t := range part.tariff.Tiers {
			var limit *big.Rat
			upper := usage
			if t.Upper != 0 {
				limit = new(big.Rat).Mul(new(big.Rat).SetInt64(t.Upper), quota)
				if limit.Cmp(usage) < 0 {
					upper = limit
				}
			}
			if upper.Cmp(lower) > 0 {
				add(t.Tier, limit, new(big.Rat).Sub(upper, lower), t.Price)
			}
			if limit == nil || limit.Cmp(usage) >= 0 {
				break
			}
			lower = limit
		}
	}
	shown, err := Round(before)
	if err != nil {
		return Line{}, err
	}
	amount, err := Round(new(big.Rat).Mul(before, big.NewRat(int64(10000+v.BP), 10000)))
	if err != nil {
		return Line{}, err
	}
	return Line{
		Code: CodeMeteredTiered, Quantity: usage, BeforeVAT: shown, VATBP: v.BP, Amount: amount, Period: part.Period,
		VATWindow: w, ReconciliationDate: m.ReconciliationDate, TariffID: part.tariff.ID, VATRateID: v.ID, Basis: b, Tiers: rows,
	}, nil
}
