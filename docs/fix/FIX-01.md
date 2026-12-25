# FIX-01: a 0 đ electricity charge holds the whole bill

Status: Fixed 2026-12-25

## 1. What happens vs what should
- Steps: a room with `metered_flat` electricity uses 0 kWh in a month (or its price is 0) and its comparison can't be priced, for
  example because no VAT rate is stored; open `/bills` for that month.
- Actual: the bill is held `comparison_held`, rent and water included. Expected: it is ready — agreed where: SPEC-06 FR-5 (a bill
  without an electricity charge doesn't wait for the invoice), domain.md §3 (a price of 0 means "not charged"), and the owner's
  OK on 2026-12-25 to fix it. SPEC-06 FR-7 didn't name the 0 đ case; it does now. Q-40 still holds every charge above 0.

## 2. Failing test — before touching the code
- `TestZeroElectricityNotHeld` → fails with: `0 kWh: unexpected problem {Reason:comparison_held Kind:electricity Detail:no_vat_rate}`

## 3. Cause
- `bills.Preview` ran the room check on every flat electricity line, also one of 0 đ, which can't be above any comparison.

## 4. Fix + proof
- Changed: `internal/bills/preview.go` runs the room check only when the amount is above 0.
- The test now passes, also its second half: 1 kWh is still held. Full checks: in FIX-02 §4.
