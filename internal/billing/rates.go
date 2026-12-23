package billing

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// Tariff is a dated residential tariff. A zero To is open.
type Tariff struct {
	ID       int64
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
	ID       int64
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
	return Rates{}, ErrNotImplemented
}
