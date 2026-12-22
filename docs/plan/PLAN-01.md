# PLAN-01: Foundation and login

Status: Building (C-01-002) — next: mock-up of Login and Home for the owner
Approved by the owner on 2026-12-22.
Spec: docs/spec/SPEC-01.md
Branch: `feat/01-foundation-login`

## 1. Acceptance tests — written first, seen failing

All Go tests run against real PostgreSQL (`postgres:19.0-alpine3.25` from `compose.yaml`), never mocks. They drive the real HTTP handler
through `httptest.NewTLSServer` so the `__Host-session` Secure cookie is sent, and call `internal/admin` (the owner command's logic)
directly. PROOF also runs the real `cmd/admin` CLI.

**Test isolation.** Each test starts its own server with `127.0.0.1` as the trusted proxy and sends a unique `X-Forwarded-For`
address, and uses its own random phone numbers, so no test feeds another's phone or address limit. Only the tests about the client
address itself (same IP different ports, forged header) start a server without a trusted proxy. The suite must pass with
`go test -shuffle=on -count=3 ./...`. The build also runs it once with `-race` on this Mac (no C compiler needed on macOS);
`AGENTS.md` lists `-race` as optional, because elsewhere it needs cgo and a C compiler, beyond "only Go and Docker" (AC-11).

**What counts as "seen failing".** Only a failure on the test's own assertion. A test whose setup needs a later card (schema, account
creation) is listed below as *blocked*, and is shown failing on its assertion as soon as that card's setup lands, before the behaviour
it checks is built. A setup failure is never counted as evidence.

| AC | How it's proven | Expected first failure |
|---|---|---|
| AC-1 | `acceptance/login_test.go` TestSignInShowsOwnHome · human check on a 360 px phone | blocked by C-01-003/004, then: POST `/login` returns 501, want 303 |
| AC-2 | `acceptance/session_test.go` TestSessionSurvivesRestart, TestSessionExpiresAfter30Days (clock injected), TestSignOutEndsSession, TestNoStoreOnSignedInPages · human check: Back after sign-out | blocked by C-01-004, then: 501 |
| AC-3 | `acceptance/login_test.go` TestEveryFailureLooksTheSame (wrong password, unknown, malformed, disabled), TestDisabledUserSessionEnds | blocked by C-01-004, then: 501, want 401 |
| AC-4 | `acceptance/throttle_test.go` TestPhoneLimit, TestAddressLimit, TestConcurrentAttempts (20 → 5 checks, 15 × 429, one 15-minute wait), TestSameIPDifferentPorts, TestForgedForwardedFor, TestWaitGrowsAndSessionSurvives, TestResetClearsWait, TestUnknownNumberWaitsTheSame | blocked by C-01-004, then: 501, want 401/429 |
| AC-5 | `acceptance/admin_test.go` TestResetEndsSessions, TestResetRacesSignIn (forced order), TestCreateDuplicatePhone | blocked by C-01-003, then: stub returns "not implemented" |
| AC-6 | `acceptance/isolation_test.go` TestHomeShowsOnlyOwnLandlord, TestNoContextNoRows, TestPooledConnectionAfterCommitAndRollback, TestEveryLandlordTableHasForcedPolicy, TestLoginTableGrants, TestCannotChangeOtherUsersLanguage, TestSignOutLeavesOtherSessions, TestPublicRoutesShowNoLandlordData | schema tests: no `landlords` table (the assertion is "table exists with forced policy"); route tests blocked by C-01-004 |
| AC-7 | `acceptance/csrf_test.go` TestCrossSitePostsRejected, TestLangOpenRedirect | 501, want 403 / 303 to `/` |
| AC-8 | `acceptance/privacy_test.go` TestNoPersonalDataInLogsOrAttempts: captures `slog` output and searches every text and bytea column, by SQL, for the raw phone number, password and session token. The phone number is allowed only in `users.phone`; the password and token nowhere | blocked by C-01-004, then: 501 |
| AC-9 | `acceptance/i18n_test.go` TestEveryKeyInBothLanguages, TestEnglishChoiceSurvivesSignIn, TestPagesHaveNoHardCodedText · human check: switch on the phone | no message files: "vi has 0 keys" |
| AC-10 | `acceptance/dbdown_test.go` TestDatabaseDownShowsErrorPage (pool pointed at a closed port) | 501, want 503 with the error page |
| AC-11 | Walkthrough in PROOF: fresh `git clone` into a temp folder, run only the `AGENTS.md` commands with only Go and Docker | human-free check, not a test; open until PROOF |

## 2. Files that change

| File | New / Modify | Why (FR) |
|---|---|---|
| `go.mod`, `go.sum` | New | Module; pgx/v5, goose/v3, x/crypto only (approved) |
| `compose.yaml`, `db/init/roles.sh` | New | PostgreSQL 19.0; `owner` and `app` roles with passwords from the environment, main and test databases (FR-5, FR-8). Both arrive together in C-01-001, so the first start of the volume already runs `roles.sh`. The script is repeatable (creates only what is missing, then sets grants), and `AGENTS.md` gives the command to run it on an existing volume |
| `.env.example` | New | Connection strings for both roles, login HMAC key, proxy address. No real secrets (FR-8) |
| `internal/db/migrations/00001_foundation.sql` | New | Tables, RLS, grants from SPEC §3, embedded next to the Go file that embeds it (FR-5) |
| `internal/db/` | New | Pool, transaction helpers that set the transaction-local context, embedded goose provider (FR-5) |
| `internal/auth/` | New | Argon2id hash, passphrase generator, phone normalizer, throttle, growing waits, client IP (FR-1, FR-3, FR-4) |
| `internal/admin/` | New | Migrate, create landlord, reset password; used by the CLI and the tests (FR-4) |
| `internal/web/` | New | Routes, sessions, middleware (CSRF, no-store, sign-in check), templates, CSS, messages vi/en (FR-1, FR-2, FR-7) |
| `cmd/server/main.go`, `cmd/admin/main.go` | New | Thin `main`s over `internal/web` and `internal/admin` |
| `internal/testdb/` | New | Test helpers: migrate once, create landlord, sign in, `AssertOtherLandlord404` for later rows (FR-6) |
| `acceptance/` | New | Tests in §1 |
| `dev/Caddyfile`, `dev/PHONE.md` | New | HTTPS on the LAN for the real-phone check: Caddy's local CA, and how to install its root certificate on iPhone and Android once |
| `AGENTS.md` | Modify | "Commands" section with plain `docker compose` and `go` commands; no Make (FR-8) |
| `docs/mockups/login-home.html` + screenshots | New | Mock-up the owner approves before screens are built (`docs/ux.md`) |

`docs/database.md` was updated with the records: `activity_log` moved to the first money row (DEC-7) and `login_waits` added (DEC-4).

## 3. Cards

| Card | Job | Serves | Depends on | Model | Stops |
|---|---|---|---|---|---|
| C-01-001 | Skeleton that compiles (module, compose with repeatable `roles.sh`, stub handler returning 501, stub `internal/admin`) and all acceptance tests; show each failing as §1 says | AC-1 … AC-10 | | strongest | **yes**: database roles (security) |
| C-01-002 | Mock-up of Login and Home in both languages at 360 px, screenshots for the owner | AC-1, AC-9 | | strongest | **yes**: owner approves the look (`docs/ux.md`) |
| C-01-003 | Roles, migration 1, RLS and grants, transaction helpers with landlord context | AC-6 | 001 | strongest | **yes**: migration, security |
| C-01-004 | Owner command: migrate, create landlord, reset password (race-safe, clears the wait); Argon2id, passphrase, phone normalizer | AC-5 | 003 | strongest | **yes**: security, personal data |
| C-01-005 | Sign-in: password check with at most 4 hashes at once, one message for every failure, address throttle, growing waits per phone number (registered or not), client IP | AC-3, AC-4, AC-8 | 004 | strongest | **yes**: security, personal data |
| C-01-006 | Sessions: cookie, 30-day expiry, sign-in check, sign-out, `/lang` (updates only the signed-in user), CSRF, no-store, database-down page | AC-2, AC-6, AC-7, AC-10 | 005 | strongest | **yes**: security, access |
| C-01-007 | Messages vi/en, language switch on the pages, Login and Home templates and CSS matching the approved mock-up; one screenshot review round by a fresh agent | AC-1, AC-9 | 002, 006 | strongest | no: display only; the data it shows is already checked by 006 |
| C-01-008 | `.env.example`, `dev/Caddyfile` and `dev/PHONE.md`, `AGENTS.md` commands | AC-11 | 007 | standard | no |

While the owner looks at C-01-002, C-01-003 is built and waits at its own stop.

Rough time for the whole build: 6–8 hours of agent time, plus the waits at six stops.

## 4. Risks

- **Real-phone HTTPS.** Browsers send the Secure cookie over `http://localhost` only. The phone check uses a Caddy container with
  `tls internal` on the LAN address; `dev/PHONE.md` documents installing Caddy's root certificate on the phone once, so no warning is
  clicked through. Caddy is already in the stack; not a new dependency.
- **Go's cookie jar drops Secure cookies over plain HTTP** in tests, hence `httptest.NewTLSServer`.
- **Argon2id uses 19 MiB per check.** At most 4 at once (a semaphore) plus the throttle keep a burst of attempts from exhausting memory
  on a small VPS. Measured in row 8 (DEC-2).
- **Same timing for unknown numbers** uses a dummy hash made at start-up; tested as "one hash on every path", not by timing.
- **Roles are cluster-wide.** The image runs `db/init/roles.sh` only on an empty volume, so it ships with compose in C-01-001 and is
  repeatable; on an existing volume it is run with `docker compose exec`. Agents never run `docker compose down -v`.
- Conflict with the project's rules: none. "Every new route gets an A/B test": row 1 routes take no ids, so the A/B tests are Home's
  landlord name, `/lang` changing only the signed-in user, sign-out leaving the other landlord's session valid, and public routes showing
  neither landlord's data (AC-6).

## 5. Trace check

- [x] every FR has at least one AC (FR-1: AC-1 · FR-2: AC-2 · FR-3: AC-3, AC-4 · FR-4: AC-5 · FR-5, FR-6: AC-6 · FR-7: AC-9 · FR-8: AC-11)
- [x] every AC has a row in §1 · every AC is served by a card · every "now" edge case has an AC (double tap accepted, per SPEC §8)

## 6. PROOF log (step 5)

- Checks: [command] → [real output]
- Human checks: sign in on her real phone in Vietnamese, switch to English, close and reopen the browser, sign out, press Back → must see
  Login · Result: [blank until the human reports it]
- Attack: [what was tried → result]
- Every AC: [pass / fail / open] · evidence:
- Result:
