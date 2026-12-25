# FIX-19: the move-out page reloads under the field she moved to

Status: Fixed 2026-12-25, approved by the owner 2026-12-26

## 1. What happens vs what should
- Steps: type the electricity number, tap the water field. Or: type a deduction, press Enter.
- Actual: the page reloads and the water field loses the keyboard; Enter only moves to the next field. Expected: it recalculates when she
  leaves the fields, and on Enter — agreed where: SPEC-10 C5, C6.

## 2. Failing test — before touching the code
- `TestMoveOutKeepsHerPlace` → fails with: Enter never recalculates; a probe showed the reload under the water field

## 3. Cause
- `move-out.js` recalculated on every save; `readings.js` took Enter in every field of the page.

## 4. Fix + proof
- Changed: `move-out.js` waits until she leaves the fields, with Move out disabled meanwhile; `readings.js` takes Enter only in reading fields.
- Added 2026-12-26: a press on a warning's button took the focus from the field, so the page reloaded before she let go and the tap was
  lost. `TestMoveOutKeepsHerTap` → failed with: `the page reloaded under her finger`. The reload now also waits for the press to end,
  and a link she taps wins over it.
- Added 2026-12-26, after `f4f6bba`, found by Gemini: the deductions stand outside their form, so the reload still came under them; and
  Enter in the last reading went on into Damage. `TestMoveOutKeepsHerDeduction` → failed with: `the page reloaded under the damage
  field` and `Enter in the last reading went on to the damage field`. The script now asks the field for its form, and Enter stays among the
  readings, so in the last one it recalculates. Approved by the owner 2026-12-26.
