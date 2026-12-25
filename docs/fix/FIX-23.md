# FIX-23: the database counts as ready before it is, on a new volume

Status: Fixed 2026-12-25, approved by the owner 2026-12-26

## 1. What happens vs what should
- Steps: start the database on an empty volume and wait for its health check.
- Actual: healthy while TCP is closed and the roles don't exist. Expected: healthy once the app can connect — agreed where: the owner's OK
  on 2026-12-25.

## 2. Failing test — before touching the code
- No Go test: it needs a new volume. A throwaway container → `old check passes; TCP ready: no; app role exists: 0`

## 3. Cause
- `pg_isready` asked the socket, where the image's temporary server answers while `roles.sh` still runs.

## 4. Fix + proof
- Changed: `compose.yaml` asks over TCP. The same container → `new check passes; app can connect: 1`. The next `docker compose up` recreates
  the container; the volume stays.
