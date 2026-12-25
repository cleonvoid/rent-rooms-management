# FIX-04: a very long or broken name shows the "unavailable" page

Status: Fixed 2026-12-25

## 1. What happens vs what should
- Steps: save a building or room named with 5,000 random letters, or any text field holding a zero byte or text that isn't UTF-8.
- Actual: 503 and the error page. Expected: 422 with a message on the form — agreed where: the owner's OK on 2026-12-25. The limit
  is 100 characters, as for tenants (new for buildings, rooms and charges).

## 2. Failing test — before touching the code
- `TestOddNames` → fails with: `/buildings, zero byte: status 503, want 422`, and 303 for 101 characters

## 3. Cause
- Names had no upper limit, so the database's index refused them; PostgreSQL refuses to store broken text (error 22021).

## 4. Fix + proof
- Changed: `nameField` in `internal/web/settings.go` checks the three names; `save` answers 22021 with `form.error_text`, for every
  form that goes through it. The test now passes.
