package billing

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// Tariff is a dated residential tariff. A zero To is open.
type Tariff struct {
	ID       string // uuid
	Decision string
	From, To time.Time
	Tiers    []Tier
}

// Tier is one tariff tier. Upper is kWh per full quota; 0 for the last tier.
type Tier struct {
	Tier  int
	Upper int64
	Price int64
}

// VATRate is a dated, confirmed VAT rate. A zero To is open.
type VATRate struct {
	ID       string // uuid
	BP       int
	From, To time.Time
	Source   string
}

// Rates are the tariffs overlapping a period and the VAT rates overlapping its VAT window, as stored.
type Rates struct {
	Tariffs []Tariff
	VAT     []VATRate
}

// LoadRates reads the rates for a period on the given transaction (FR-8). It refuses no_tariff with the first uncovered day,
// tariff_invalid for broken tiers, and empty_period. It never refuses on VAT: PriceTiered applies FR-8 and FR-11 to what it gets.
func LoadRates(ctx context.Context, tx pgx.Tx, p Period) (Rates, error) {
	if err := p.check(); err != nil {
		return Rates{}, err
	}
	var r Rates
	// Dates go in as text, so no time zone conversion can shift them.
	rows, err := tx.Query(ctx, `
		SELECT t.id, t.decision, t.valid_from, t.valid_to, tt.tier, tt.upper_kwh, tt.price
		FROM tariffs t LEFT JOIN tariff_tiers tt ON tt.tariff_id = t.id
		WHERE daterange(t.valid_from, t.valid_to) && daterange($1::date, $2::date)
		ORDER BY t.valid_from, tt.tier`, p.From.Format(time.DateOnly), p.To.Format(time.DateOnly))
	if err != nil {
		return Rates{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			id, decision string
			from         time.Time
			to           *time.Time
			tier         *int
			upper, price *int64
		)
		if err := rows.Scan(&id, &decision, &from, &to, &tier, &upper, &price); err != nil {
			return Rates{}, err
		}
		if n := len(r.Tariffs); n == 0 || r.Tariffs[n-1].ID != id {
			r.Tariffs = append(r.Tariffs, Tariff{ID: id, Decision: decision, From: FromDB(from), To: fromDBOpen(to)})
		}
		if tier != nil {
			t := &r.Tariffs[len(r.Tariffs)-1]
			t.Tiers = append(t.Tiers, Tier{Tier: *tier, Upper: deref(upper), Price: *price})
		}
	}
	if err := rows.Err(); err != nil {
		return Rates{}, err
	}
	covered := p.From
	for _, t := range r.Tariffs {
		if t.From.After(covered) {
			break
		}
		if t.To.IsZero() || !t.To.Before(p.To) {
			covered = p.To
			break
		}
		covered = t.To
	}
	if covered.Before(p.To) {
		return Rates{}, &Error{Reason: NoTariff, Day: covered}
	}
	for _, t := range r.Tariffs {
		if !validTiers(t.Tiers) {
			return Rates{}, &Error{Reason: TariffInvalid}
		}
	}

	w := VATWindow(p)
	rows, err = tx.Query(ctx, `
		SELECT id, rate_bp, valid_from, valid_to, source FROM vat_rates
		WHERE daterange(valid_from, valid_to) && daterange($1::date, $2::date)
		ORDER BY valid_from`, w.From.Format(time.DateOnly), w.To.Format(time.DateOnly))
	if err != nil {
		return Rates{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			v    VATRate
			from time.Time
			to   *time.Time
		)
		if err := rows.Scan(&v.ID, &v.BP, &from, &to, &v.Source); err != nil {
			return Rates{}, err
		}
		v.From, v.To = FromDB(from), fromDBOpen(to)
		r.VAT = append(r.VAT, v)
	}
	return r, rows.Err()
}

// FromDB rebuilds a date column, which pgx decodes as midnight UTC, as the same calendar day at midnight in Asia/Ho_Chi_Minh.
func FromDB(t time.Time) time.Time { return Date(t.Year(), t.Month(), t.Day()) }

func fromDBOpen(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return FromDB(*t)
}

func deref(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

// validTiers checks SPEC-02 §3 Data: tiers 1..n without a gap, at least two, positive prices, limits rising, only tier n
// without a limit. The table CHECKs cover prices and limits for stored rows; this also guards rates passed as values.
// Tiers arrive ordered by number.
func validTiers(tiers []Tier) bool {
	if len(tiers) < 2 {
		return false
	}
	for i, t := range tiers {
		last := i == len(tiers)-1
		if t.Tier != i+1 || t.Price <= 0 || t.Upper < 0 || (t.Upper == 0) != last || (i > 0 && !last && t.Upper <= tiers[i-1].Upper) {
			return false
		}
	}
	return true
}
