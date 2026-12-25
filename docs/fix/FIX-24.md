# FIX-24: two sign-ins can block each other

Status: Fixed 2026-12-25, approved by the owner 2026-12-26

## 1. What happens vs what should
- Steps: two clients each type the other's IP address as the phone number, at the same time.
- Actual: a deadlock, and one gets 503. Expected: both are ordinary failures — agreed where: SPEC-01 DEC-4.

## 2. Failing test — before touching the code
- `TestSignInLocksDontCross` → fails with: `status 503 and 401: the two sign-ins blocked each other`

## 3. Cause
- Addresses and numbers shared one set of lock numbers.

## 4. Fix + proof
- Changed: `waitFor` in `internal/web/login.go` uses two lock classes. Stored keys are unchanged.
