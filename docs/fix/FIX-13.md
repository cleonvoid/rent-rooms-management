# FIX-13: Move out can be tapped while a final reading is refused

Status: Fixed 2026-12-25, approved by the owner 2026-12-26

## 1. What happens vs what should
- Steps: on the move-out page, type "11x90" over a saved 1.150; tap Move out.
- Actual: the settlement is issued on 1.150. Expected: Move out waits until the reading is corrected — agreed where: SPEC-10 FR-4.

## 2. Failing test — before touching the code
- `TestMoveOutWaitsForRefusedReading` → fails with: `Move out can be tapped while the reading on screen is refused`

## 3. Cause
- `readings.js` told the page only about waiting and conflicting numbers, not refused ones.

## 4. Fix + proof
- Changed: refused numbers count as busy in the `readings:state` event. The test now passes.
