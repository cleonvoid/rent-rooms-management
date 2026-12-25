# FIX-12: the readings script keeps an old number when the storage is full, and stops on an empty page

Status: Fixed 2026-12-25, approved by the owner 2026-12-26

## 1. What happens vs what should
- Steps: (a) "125" is on the device, the storage fills up, she finishes "1250" and it is saved; reload. (b) Open readings with no rooms.
- Actual: (a) the field shows 125 and asks which to keep; without a signal, 125 would have been sent later. (b) A script error, nothing
  visible. Expected: 1.250, no question; no error — agreed where: SPEC-05 FR-10. FIX-03 missed (a).

## 2. Failing test — before touching the code
- `TestReadingsScriptFullStorageLeavesNoOldCopy` → fails with: `field 125, want 1.250`
- `TestEmptyReadingsPageHasNoScript` → fails with: `readings.js runs on a page with no field`

## 3. Cause
- (a) A copy that couldn't be updated or removed stayed on the device. (b) The script expects lines the empty page doesn't have.

## 4. Fix + proof
- Changed: `store` and `drop` in `readings.js` always remove a copy they can't update; the empty page doesn't load the script.
