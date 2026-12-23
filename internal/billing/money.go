package billing

import (
	"math"
	"math/big"
	"time"
)

// Round rounds an exact non-negative amount half up to whole VND, refusing amount_too_large beyond int64 (FR-3, AC-11).
// Every line goes through it exactly once.
func Round(x *big.Rat) (int64, error) {
	if x == nil || x.Sign() < 0 {
		return 0, &Error{Reason: InvalidInput}
	}
	// floor(x + 1/2) = (2·num + den) / (2·den), truncating, for x ≥ 0.
	n := new(big.Int).Lsh(x.Num(), 1)
	n.Add(n, x.Denom())
	n.Quo(n, new(big.Int).Lsh(x.Denom(), 1))
	if !n.IsInt64() {
		return 0, &Error{Reason: AmountTooLarge}
	}
	return n.Int64(), nil
}

// Total is the sum of the lines' rounded amounts (FR-3).
func Total(lines ...Line) (int64, error) {
	var sum int64
	for _, l := range lines {
		if l.Amount < 0 {
			return 0, &Error{Reason: InvalidInput}
		}
		if l.Amount > math.MaxInt64-sum {
			return 0, &Error{Reason: AmountTooLarge}
		}
		sum += l.Amount
	}
	return sum, nil
}

// days counts the calendar days in [a, b). Asia/Ho_Chi_Minh has no daylight saving, but counting on UTC dates makes that moot.
func days(a, b time.Time) int64 {
	ua := time.Date(a.Year(), a.Month(), a.Day(), 0, 0, 0, 0, time.UTC)
	ub := time.Date(b.Year(), b.Month(), b.Day(), 0, 0, 0, 0, time.UTC)
	return int64(ub.Sub(ua) / (24 * time.Hour))
}

// mul is a × b as an exact fraction; it never overflows.
func mul(a, b int64) *big.Rat {
	return new(big.Rat).SetInt(new(big.Int).Mul(big.NewInt(a), big.NewInt(b)))
}
