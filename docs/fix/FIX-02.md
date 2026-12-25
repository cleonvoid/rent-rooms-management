# FIX-02: a deposit can be "received" on a future day

Status: Fixed 2026-12-25

## 1. What happens vs what should
- Steps: on a contract, add a received deposit dated tomorrow, or 2072. Undoing a deposit took such a date too.
- Actual: it is stored. Expected: refused beside the date, with what she typed kept — agreed where: the same rule as payments
  (SPEC-07 FR-4), and the owner's OK on 2026-12-25.

## 2. Failing test — before touching the code
- `TestDepositReceivedInFuture` → fails with: `status 303, want 422`, for the deposit and again for its undo

## 3. Cause
- `addDeposit` and `reverseDeposit` checked that the date is real, never that it isn't after today.

## 4. Fix + proof
- Changed: `internal/web/contracts.go` refuses a `received` date and an undo date after today (`deposit.error_future`, both languages). An `opening`
  entry (an old deposit) is unchanged.
- The test now passes; a deposit received today is still accepted.
- Full checks 2026-12-25: `go vet` clean, `gofmt` clean, `go test -shuffle=on -count=1 ./...` all pass (acceptance 51.6 s).
