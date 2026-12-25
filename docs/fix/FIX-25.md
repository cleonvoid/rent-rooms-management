# FIX-25: undoing a move-out puts a tenant in two rooms

Status: Fixed 2026-12-25, approved by the owner 2026-12-26

## 1. What happens vs what should
- Steps: move a tenant out (in the app, or an older paper settlement); add them to another room; undo the move-out.
- Actual: they are in both rooms. Expected: refused, with the reason; she ends the other stay first — agreed where: the owner's
  decision on 2026-12-25, now in SPEC-10 FR-16 and SPEC-04 FR-11.

## 2. Failing test — before touching the code
- `TestUndoTenantElsewhere` → fails with: `undo while in C: got <nil>, want tenant_elsewhere`, in the app and on paper

## 3. Cause
- An undo opens the contract's stays again, and only looked for a later contract in the same room.

## 4. Fix + proof
- Changed: `Elsewhere` in `internal/rental/contracts.go`, asked by both undos and by `Withdraw` (FIX-18). Both languages have the
  message. The test passes, also that the undo works once the other stay has ended.
