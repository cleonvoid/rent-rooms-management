# FIX-06: a move-out above the EVN comparison can't be acknowledged

Status: Fixed 2026-12-25, approved by the owner 2026-12-26

## 1. What happens vs what should
- Steps: a student or worker on a lease under 12 months, not fully declared, with a flat price above the comparison, moves out in
  a month whose own VAT window has no single known rate. The move-out page sends her to Check and issue, which has no form for it.
- Actual: the move-out is blocked for good. Expected: she can acknowledge it — agreed where: SPEC-10 FR-6.

## 2. Failing test — before touching the code
- `TestSettlementRoomCheckAck` → fails with: `0 acknowledgements, want 1`, `move out: not_ready` (with an empty `Acknowledge`)
- `TestMoveOutPageAck` covers the page.

## 3. Cause
- The only form worked on the full month's bill, whose comparison was held, so the settlement's amounts never matched.

## 4. Fix + proof
- Changed: `moveouts.Acknowledge`, `POST /contracts/{id}/move-out/ack` and a card on the move-out page. A double tap stores one.
