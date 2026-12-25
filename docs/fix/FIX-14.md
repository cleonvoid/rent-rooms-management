# FIX-14: many sign-ins at once slow every page

Status: Fixed 2026-12-25, approved by the owner 2026-12-26

## 1. What happens vs what should
- Steps: 400 sign-ins at the same time.
- Actual: they take all 16 database connections and a page waits 1.7 s. Expected: pages keep their connections — agreed where: PLAN-01 §4.

## 2. Failing test — before touching the code
- `TestSignInsLeaveConnections` → fails with: `a page waits for the sign-ins`

## 3. Cause
- A sign-in took a connection first and then waited for one of the 4 password-check slots.

## 4. Fix + proof
- Changed: `passwordTx` in `internal/web/login.go` takes the slot before the connection, for sign-in and Admin confirmations.
