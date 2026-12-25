# FIX-07: a retried "add person" makes a second tenant when the person becomes the representative

Status: Fixed 2026-12-25, approved by the owner 2026-12-26

## 1. What happens vs what should
- Steps: add a new person who becomes representative the same day; the phone sends the add again (the add form itself has no
  representative choice).
- Actual: 2 tenants, 2 people on the contract. Expected: one — agreed where: AGENTS.md, "Retries are safe".

## 2. Failing test — before touching the code
- `TestAddRepresentativeOnce` → fails with: `2 tenants after a retry, want 1`
- `TestAddOccupantRequestReuse` → fails with: `another name: got <nil>, want request_reused`: another person sent with a used request id
  was answered as added

## 3. Cause
- `reissue` replaces a row that starts on the same day, and the new row lost the request id.

## 4. Fix + proof
- Changed: `reissue` in `internal/rental/contracts.go` keeps the request id when it replaces a row. `AddOccupant` also compares the person.
