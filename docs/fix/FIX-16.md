# FIX-16: a form over 16 KB clears the building's bank details

Status: Fixed 2026-12-25, approved by the owner 2026-12-26

## 1. What happens vs what should
- Steps: save bank details; send the bank form again with a field over 16 KB.
- Actual: 303, and the bank details are gone. Expected: 413, nothing changed — agreed where: SPEC-09 FR-1 (only an empty form clears).

## 2. Failing test — before touching the code
- `TestOversizedFormKeepsBank` → fails with: `status 303, want 413`

## 3. Cause
- A body that couldn't be read gave empty fields, and empty bank fields mean "clear".

## 4. Fix + proof
- Changed: `landlord` in `internal/web/settings.go` reads the whole form first and refuses one it can't read, for every landlord form.
