# FIX-17: a VAT rate extended by a new row holds the month's electricity

Status: Fixed 2026-12-25, approved by the owner 2026-12-26

## 1. What happens vs what should
- Steps: 8% to 2026-12-31 and 8% again from 2027-01-01 as a second row; price December 2026.
- Actual: held `vat_date_unconfirmed`, with 254.750 twice. Expected: 254.750 — agreed where: SPEC-02 FR-11 ("one single rate for all").

## 2. Failing test — before touching the code
- `TestVATSameRateTwoRows` → fails with: `hold "vat_date_unconfirmed", amount 0; want 254750`

## 3. Cause
- The days' rows were compared (id and source too), not their rates.

## 4. Fix + proof
- Changed: `PriceTiered` in `internal/billing/electricity.go` compares the rate. The bill names the first row. Q-2 is still open: nothing
  is entered for 2027.
