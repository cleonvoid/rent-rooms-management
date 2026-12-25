# FIX-29: the database accepts two deposit writes that only the app refuses

Status: Fixed 2026-12-26, approved by the owner 2026-12-26

## 1. What happens vs what should
- Steps, in SQL as `app`: reverse a received or opening deposit of a moved-out contract; or undo a move-out while the deposit it applied
  is still applied.
- Actual: accepted. Expected: refused, as the app does — agreed where: SPEC-10 FR-12, FR-16; hard rules belong to the database.
- Also: `adjustments` had no index for finding a bill's adjustments, which every balance does.

## 2. Failing test — before touching the code
- `TestMoveOutDepositGuards` → fails with: `got <nil>, want SQLSTATE P0001`, for both

## 3. Cause
- `moved_out_rules()` looked only at the new entry's own type; `move_outs_rules()` didn't look at applied deposits.

## 4. Fix + proof
- Changed: migration 14 replaces both functions, each with one more check, and adds the index. No row changes.
- One index is enough: no query looks up adjustments by contract.
- `TestMigration14`: up, down to exactly migration 13's rules, and up again, with a move-out in place. `TestMoveOutDepositGuards` passes.
- Adding up 2,000 bills with one adjustment each: 61 ms before, 2 ms after, the same total.
