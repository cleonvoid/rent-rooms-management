# FIX-27: a character that can't be read clears the tenant and room forms

Status: Fixed 2026-12-26, approved by the owner 2026-12-26

## 1. What happens vs what should
- Steps: on a tenant's or room's page, save a name holding a zero byte or broken text.
- Actual: refused, but the other fields go back to the saved values and the tenant's form closes. Expected: what she typed stays —
  agreed where: the other forms do so already.

## 2. Failing test — before touching the code
- `TestOddNames` → fails with: `page lacks "value=\"0912 000 111\""`, `page lacks "id=\"edit\" open"`

## 3. Cause
- This refusal names no field, so both pages took it for a refused button, such as delete.

## 4. Fix + proof
- Changed: `loadTenant`, `showRoom` and `tenant.html` treat it as a refusal of the form. Test passes.
