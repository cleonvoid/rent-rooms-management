# FIX-03: some unsaved readings stop being sent when the phone's storage fills up

Status: Fixed 2026-12-25

## 1. What happens vs what should
- Steps: type a number without a signal, reload `/readings`, fill the browser's storage, type another number, get the signal back.
- Actual: only the second number is sent and nothing is shown as waiting; the first goes after the next reload. Expected: both are
  sent — agreed where: SPEC-05 FR-10, FR-11 (unsaved numbers are kept and retried).

## 2. Failing test — before touching the code
- `TestReadingsScriptKeepsUnsentNumber` (its second half) → fails with: `P1 "1250 v1", P2 "2250 v1"; want 1260 v2 and 2250 v1`

## 3. Cause
- When storage fails, `readings.js` reads its copy in memory, but a number restored after a reload was never put there.

## 4. Fix + proof
- Changed: `load()` in `internal/web/static/readings.js` keeps what it reads in memory. The test now passes.
