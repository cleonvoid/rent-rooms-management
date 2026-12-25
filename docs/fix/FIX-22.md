# FIX-22: stopping the server cuts off requests in progress

Status: Fixed 2026-12-25, approved by the owner 2026-12-26

## 1. What happens vs what should
- Steps: stop the server while a request is being answered.
- Actual: the connection is cut; a password shown once could be lost. Expected: it finishes — agreed where: the owner's OK on 2026-12-25.

## 2. Failing test — before touching the code
- `TestStopFinishesRequests` → fails with: `EOF, want saved` (with a stand-in that closes at once, as a killed process does)

## 3. Cause
- `SIGINT` and `SIGTERM` weren't handled.

## 4. Fix + proof
- Changed: `serve` in `cmd/server/main.go` gives requests 8 seconds; `docker stop` kills after 10. The real server exits 0 on `SIGTERM`.
