# FIX-11: two move-out refusals aren't shown

Status: Fixed 2026-12-25, approved by the owner 2026-12-26

## 1. What happens vs what should
- Steps: (a) send a move-out with a request id a payment already used; (b) from an old page, adjust a monthly bill after the move-out.
- Actual: (a) 503; (b) 409 with no reason. Expected: 409 with its message — agreed where: SPEC-10 FR-11, FR-12.

## 2. Failing test — before touching the code
- `TestMoveOutRefusalsShown` → fails with: `status 503, want 409`
- `TestMoveOutReplay` → fails with: a retry naming another contract's payment, and an undo's request id not `request_reused`.
  Neither reached her: the page doesn't use the payment id, and the undo's id was refused with another reason

## 3. Cause
- (a) The bill and payment inserts didn't turn a used id into a refusal. (b) The message was inside the form that a moved-out bill hides.

## 4. Fix + proof
- Changed: `MoveOut` and `replay` in `internal/moveouts/moveouts.go`; `bill.html` shows the message above the bill. The test now passes.
