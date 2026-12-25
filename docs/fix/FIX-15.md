# FIX-15: no security headers

Status: Fixed 2026-12-25, approved by the owner 2026-12-26

## 1. What happens vs what should
- Steps: look at any response's headers.
- Actual: none. Expected: only the app's own scripts run, and no other site can show the app in a frame — agreed where: the owner's OK
  on 2026-12-25.

## 2. Failing test — before touching the code
- `TestSecurityHeaders` → fails with: `Content-Security-Policy ""`

## 3. Cause
- They were never added.

## 4. Fix + proof
- Changed: `securityHeaders` in `internal/web/web.go`. `Strict-Transport-Security` is left for the HTTPS proxy in row 8.
