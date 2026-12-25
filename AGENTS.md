# AGENTS.md

Rules for every AI agent in this repo. `CLAUDE.md` and `GEMINI.md` only import this file: change rules here, nowhere else.

## What this is

A mobile-first web app for Vietnamese landlords who rent out rooms (quản lý nhà trọ). It replaces a paper notebook: monthly electricity and
water readings, bills, and who still owes money. First user: the owner's aunt in Ho Chi Minh City, then other landlords nearby.
**Design the data for many landlords, each with their own charging policy. Build the screens for her.**

Status: rows 1 to 7, 9 and 10 done; next is row 11 (row 8, deploy, moved last on 2026-12-25). The current state is the Status line of the latest PLAN.

## Read first

1. `docs/WORKFLOW.md`: how work is done, where to stop, and how agents hand over. Always follow it.
2. `docs/roadmap/`: the Active roadmap (none Active → the latest Draft). Then the Status line of the latest INTENT, SPEC and PLAN.
3. Only what your card needs: `docs/domain.md` (terms, billing rules) · `docs/database.md` (tables, isolation) · `docs/ux.md` (screens) ·
   `docs/open-questions.md` (undecided: never guess these).

`docs/RENT_ROOM_KICKOFF.md` is the original brief, kept for history. `PRODUCT.md` and `DESIGN.md` are summaries for the design tool.
Where any of these differ from the docs above, the docs win.

## Stack

- Go 1.27.5: `net/http`, `html/template`, `embed`, `log/slog`. Standard library first.
- Hand-written CSS and small plain JS files. HTMX 4.0.2 is approved but not used yet: no copy is in the repo. No Node, no SPA framework, no CDN.
- PostgreSQL 19.0 (`postgres:19.0-alpine3.25`) through pgx/v5 (native interface, `pgxpool`), raw SQL, no ORM.
  Use the same image for development, tests and deployment. Migrations use goose and SQL files.
- Docker Compose, Caddy, a VPS in Singapore, nightly `pg_dump` to Cloudflare R2.
- Approved dependencies: pgx/v5, goose/v3, `golang.org/x/crypto`, `rsc.io/qr`.
  Any other needs a one-line reason and the owner's OK.

HTMX 4 is not HTMX 2, so don't write it from memory (docs: https://four.htmx.org):
- 4xx and 5xx responses are swapped into the page by default. An error must never replace a field the user typed in.
- Attributes are not inherited unless marked, for example `hx-target:inherited`.
- Events are named `htmx:after:swap`, not `htmx:afterSwap`. Requests time out after 60 seconds.

## Commands

Needs only Go and Docker. Run from the repo root. Never `docker compose down -v`: it deletes the database.

Settings are split so each process holds only its own credentials (SPEC-01 §5): `.env` is read by Compose only and is never
sourced; `server.env` is the web server's (role `app`, plus `ID_KEY`, which seals tenants' ID numbers and needs its own safe
copy outside the backup); `admin.env` is the owner command's (role `owner`). Each is loaded in a
subshell, so nothing stays in your shell or reaches the other process. Git ignores all three.

```sh
cp .env.example .env; cp server.env.example server.env; cp admin.env.example admin.env   # once
docker compose up -d --wait db                                # PostgreSQL; a new volume runs db/init/roles.sh
(set -a; . ./admin.env; go run ./cmd/admin migrate)           # as owner on rentrooms; tests migrate their own databases
(set -a; . ./admin.env; go run ./cmd/admin create-admin)      # asks for the phone number, prints the password once
(set -a; . ./admin.env; go run ./cmd/admin create-landlord)   # a test landlord: use an invented name and number
(set -a; . ./admin.env; go run ./cmd/admin reset-password)    # new password for a number; also clears its sign-in wait
(set -a; . ./server.env; go run ./cmd/server)                 # http://localhost:8080 in Chrome, Edge or Firefox (Safari and devices: dev/PHONE.md)
```

Checks, all must pass before a merge (the database must be up; tests use the development passwords unless `RR_TEST_OWNER_URL`,
`RR_TEST_APP_URL` and `RR_TEST_SUPER_URL` say otherwise, see `internal/testdb`):

```sh
go vet ./...
test -z "$(gofmt -l .)"               # prints nothing when formatted; gofmt -w . fixes
go test -shuffle=on -count=1 ./...
RR_CHROME=/path/to/chrome go test ...      # the readings script's test needs Chrome; not found → it is skipped
go test -race -shuffle=on -count=1 ./...   # optional: needs cgo and a C compiler (macOS has one)
```

Change a password (`owner` or `app`), or add roles after `roles.sh` changed. The volume is kept:
1. Edit `.env`, and the same password in the URL in `admin.env` or `server.env`.
2. `docker compose up -d --wait db`: recreates the container with the new environment (`exec` alone keeps the old one).
3. `docker compose exec db sh /docker-entrypoint-initdb.d/roles.sh`: sets the passwords again; safe to re-run.

The superuser password is set only when the volume is first made, so `roles.sh` doesn't change it:
`docker compose exec db psql -U postgres -c '\password postgres'`, then put the same value in `RR_POSTGRES_PASSWORD`.

Account audit (SPEC-01 DEC-12), latest 50 entries, read as `owner`:

```sh
docker compose exec db psql -U owner -d rentrooms -c "SELECT at AT TIME ZONE 'Asia/Ho_Chi_Minh' AS at_vn, channel, action, outcome, reason, target_landlord_id, actor_user_id, request_id FROM account_audit ORDER BY at DESC LIMIT 50"
```

## Hard rules

- **Money** is whole VND in `BIGINT` / `int64`. Never floats. Round half up, once per bill line, after VAT.
- **Issued bills never change.** Correct with an adjustment, or void and reissue.
- **Bills belong to a contract**, never to a room.
- **Tariffs, VAT rates and prices are dated data**, never constants in code. No confirmed rate for a period → refuse to issue.
- **Isolation is enforced by the database.** Every landlord-owned row has `landlord_id`. Every new route gets a test that landlord A cannot
  read or change landlord B's data.
- **Retries are safe.** A double tap never creates a second bill, payment, adjustment or deposit entry. A delayed save can't overwrite a newer reading.
- **Money changes are logged** in the append-only activity log, in the same transaction.
- **Dates** for billing use `Asia/Ho_Chi_Minh`.
- **Personal data:** ID numbers are encrypted and masked. No names, phones, ID numbers or bill tokens in logs. Fixtures use invented people.
- **Tests** run against real PostgreSQL, not mocks. Write billing tests before billing code.
- **Legal or money rule unclear → stop and ask.** Add it to `docs/open-questions.md`.
- **Two languages:** Vietnamese is the default and is written naturally, not translated. English is second. No user-visible text is
  hard-coded, and a test fails when a text is missing in either language.
- Code, comments and project docs are in English.
- Look up current official docs before writing an install command, configuration or API call.
- Never commit app screenshots (keep local captures ignored in `.gitignore`; HTML/CSS mock-ups stay tracked).

## Never without the owner's OK

Push, deploy, delete data, add a dependency, start a feature that isn't on the roadmap, or commit a record before it is approved.
