package billing

import "math/big"

// Round rounds an exact non-negative amount half up to whole VND, refusing amount_too_large beyond int64 (FR-3, AC-11).
// Every line goes through it exactly once.
func Round(x *big.Rat) (int64, error) { return 0, ErrNotImplemented }

// Total is the sum of the lines' rounded amounts (FR-3).
func Total(lines ...Line) (int64, error) { return 0, ErrNotImplemented }
