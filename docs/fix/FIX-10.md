# FIX-10: a tiered-price move-out in a mixed excess waits for a review that can't count it

Status: Fixed and approved by the owner 2026-12-25

## 1. What happens vs what should
- Steps: a room on `metered_tiered` moves out while the building's charges are above the invoice and one is unclear.
- Actual: held; the review counts other rooms' unissued bills too, so it is always stale for the settlement. Expected: "Not checked"
  with the box — agreed where: SPEC-10 DEC-5 (a), which names no price method; FR-6 said `flat`. The owner confirmed
  on 2026-12-25 that it covers tiered prices too.

## 2. Failing test — before touching the code
- `TestSettlementTieredMixedExcess` → fails with: `problems [invoice_review_needed], unchecked []`

## 3. Cause
- `settlementBill` released a mixed excess only for a flat line.

## 4. Fix + proof
- Changed: `settlementBill` in `internal/bills/preview.go`. A covered excess, a missing invoice and an unpriced tiered line still hold it.
