# FIX-05: old sign-in records are never removed

Status: Fixed 2026-12-25

## 1. What happens vs what should
- Steps: sign in, let the session expire, sign in again; look at `sessions` and `login_attempts`.
- Actual: expired sessions and old attempts stay for good. Expected: removed — agreed where: the owner's OK on 2026-12-25.

## 2. Failing test — before touching the code
- `TestSignInRemovesOldRows` → fails with: `3 rows in sessions, want 2` and `2 rows in login_attempts, want 1`

## 3. Cause
- Rows were deleted only at sign-out, a password reset, or the same address's next failure.

## 4. Fix + proof
- Changed: `removeOldSignIns` in `internal/web/login.go` runs after a successful sign-in, in its own transaction; a failure is only
  logged. `login_waits` is left alone: its failure counts have no end (SPEC-01 DEC-4). The test now passes.
