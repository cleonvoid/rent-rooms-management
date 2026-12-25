# FIX-18: one tenant in two contracts at the same time

Status: Fixed 2026-12-25, approved by the owner 2026-12-26

## 1. What happens vs what should
- Steps: (a) a tenant joins room A on 1 March; add them to room C from 5 February. (b) They leave A on 1 March and join C that day;
  withdraw the leaving.
- Actual: in both contracts from 1 March. Expected: refused — agreed where: SPEC-04 FR-2 (the owner's OK on 2026-12-25).

## 2. Failing test — before touching the code
- `TestTenantOneContractAtATime` → fails with: `joins C before A: got <nil>, want occupant_exists`

## 3. Cause
- (a) Only the joining day was checked. (b) Withdrawing checked only its own contract.

## 4. Fix + proof
- Changed: `tenantFor`, `FreeTenants` and `Withdraw` (with `Elsewhere`) in `internal/rental/contracts.go`; the message says "on or after that date".
