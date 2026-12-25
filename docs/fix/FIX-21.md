# FIX-21: a form refused as "already sent" can never be sent

Status: Fixed 2026-12-25, approved by the owner 2026-12-26

## 1. What happens vs what should
- Steps: send a payment, or an adjustment, with a request id already used for another amount; correct it and send again.
- Actual: 409 every time, because the page repeats the used id. Expected: a new id — agreed where: AGENTS.md, "Retries are safe"
  (a refused form stored nothing).

## 2. Failing test — before touching the code
- `TestReusedRequestIDNotRepeated` → fails with: `status 409, want 303`

## 3. Cause
- `pay.html` and `bill.html` put the sent id back after every refusal.

## 4. Fix + proof
- Changed: both make a new id. Only the "confirm the credit" step keeps the id of the payment it confirms.
