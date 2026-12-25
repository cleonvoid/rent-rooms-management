# FIX-28: issuing bills with a settlement bill's request id

Status: Fixed 2026-12-26, approved by the owner 2026-12-26

## 1. What happens vs what should
- Steps: issue monthly bills with the request id of a move-out's settlement bill, for the settlement's month.
- Actual: the settlement is returned as if it were the monthly bill. Expected: refused as a reused request — agreed where: SPEC-06
  FR-16. The pages make a new id each time, so this needs a hand-made request.

## 2. Failing test — before touching the code
- `TestIssueRefusesSettlementRequestID` → fails with: `got {Issued:[…]}, <nil>; want request_reused`

## 3. Cause
- The reuse check compared only the month.

## 4. Fix + proof
- Changed: both checks in `internal/bills/issue.go` also refuse a bill that isn't monthly. Test passes.
