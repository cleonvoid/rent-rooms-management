# FIX-09: two issues can pass the EVN limit together around the first invoice save

Status: Fixed 2026-12-25, approved by the owner 2026-12-26

## 1. What happens vs what should
- Steps: two issue requests for one building start before it has an invoice; the invoice is saved between their locks and checks.
- Actual: 2 bills of 240.000 under 300.000. Expected: 1. The same with a move-out: its settlement isn't committed yet, the first
  invoice is saved, and an issue under it doesn't see the settlement — agreed where: SPEC-06 FR-15, AC-6.

## 2. Failing test — before touching the code
- `TestInvoiceCapRaceFirstInvoice` → fails with: `2 bills of 240.000 issued under a 300.000 invoice, want 1`
- `TestMoveOutThenInvoiceThenIssue` → fails with: `issued 1, skipped []; want invoice_excess`

## 3. Cause
- The lock was on the invoice row, and there was none yet.

## 4. Fix + proof
- Changed: `issueGroup` and `moveouts.MoveOut` lock the building first. Both tests now pass.
