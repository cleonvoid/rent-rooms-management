# FIX-26: database passwords can show in an error or the process list

Status: Fixed 2026-12-26, approved by the owner 2026-12-26

## 1. What happens vs what should
- Steps: run `cmd/admin` with a mistyped `OWNER_DATABASE_URL` (an `@` in the password, spaces around `=`); or list processes in the
  database container while `roles.sh` runs.
- Actual: the password shows. Expected: never — agreed where: SPEC-01 §5, each process holds only its own credentials.

## 2. Failing test — before touching the code
- `TestBadDatabaseURLStaysPrivate` → fails with: ``cannot parse `host=localhost port=x password = s3cret` ``
- `roles.sh` with a stand-in `psql` that prints its arguments → `-v owner_pw=ownpw -v app_pw=apppw`

## 3. Cause
- `cmd/admin` printed pgx's parse error, which hides the password in most strings but not all. `cmd/server` already replaced it.
- `roles.sh` gave the passwords to `psql` as arguments.

## 4. Fix + proof
- Changed: `cmd/admin/main.go` names only the setting. `roles.sh` reads the passwords with `\getenv` and refuses an empty one.
- Test passes. In a throwaway container with quotes, spaces, `$` and `%` in the passwords: both roles sign in, a wrong password is
  refused, a second run works.
