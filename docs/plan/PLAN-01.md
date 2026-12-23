# PLAN-01: Foundation and login

Status: Done 2026-12-23 — iPad and phone checks open (§6 Human checks)
Revision 1 approved by the owner on 2026-12-22. Revision 2 approved by the owner on 2026-12-23. Revision 2 follows SPEC-01 revision 2 (approved 2026-12-23): web Admin (FR-9 to FR-13,
AC-12 to AC-18, DEC-9 to DEC-13), iPad support and the empty-field check. It adds cards C-01-009 to C-01-012 and changes C-01-003 to
C-01-008. C-01-001 is done and is not reopened. Its tests change only in C-01-009, which names each change.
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
**The Admin in tests.** DEC-10 allows one Admin per database, and the test database persists between runs. So:
- Shared database `rentrooms_test`: `testdb.Admin(t)` finds or creates the Admin as `owner` once per test process, sets a known password
  through the inner reset function, and clears its `login_waits` row. Tests here never disable, reset or throttle the Admin.
- Solo database `rentrooms_test_solo` (made by `roles.sh`, migrated like the other): tests that need no Admin (`create-admin`, also two at
  once), reset the Admin (FR-13), or send any Admin password (all web Admin action tests). A wrong one counts against the Admin's number
  and would throttle a shared Admin. They hold one package-level lock, so they never overlap, and each starts by
  emptying every account table with the superuser (`TRUNCATE … CASCADE`; the audit is kept). This works on every run, with `-shuffle` and `-count=3`.

**Admin session time comes from PostgreSQL.** Landlord sessions and the throttle use the server's injected clock, as in revision 1.
Admin sessions are created (C-01-005), checked and touched (C-01-006, C-01-010) with the database's `now()`, so the database enforces their expiry by itself (DEC-9).
AC-16 tests move time by moving `created_at`, `last_seen_at` and `expires_at` back with the superuser pool, instead of moving the Go clock.
`now()` is the start of the transaction, so the check and the change share one short transaction that starts after the Argon2id
password check. A session that expires while the password is being checked is refused. A transaction that started a few milliseconds
before expiry may still be accepted, and that gap is accepted. So that the idle timer isn't reset before the password check, the
middleware only reads the Admin session on a POST; the account function records the activity. On a GET the middleware records it.

**Unknown numbers are random.** Waits persist in the test database and each run's clock starts at a random hour, so a fixed "unknown"
number can inherit an earlier run's wait. Every phone number in a test comes from `testdb.Phone()`. C-01-009 fixes the fixed numbers
in `login_test.go` and `privacy_test.go`; `dbdown_test.go` keeps its fixed number because the database is down and nothing is stored.

**Each card names its tests exactly.** A card's done check runs `go test -run '^(TestA|TestB|…)$'` with every test it must turn green.
Before accepting the result, `go test -list` with the same pattern must print exactly those names. A card whose tests need a later
card's code doesn't claim them; the later card does.

**What counts as "seen failing".** Only a failure on the test's own assertion. A test whose setup needs a later card (schema, account
creation) is listed below as *blocked*, and is shown failing on its assertion as soon as that card's setup lands, before the behaviour
it checks is built. A setup failure is never counted as evidence.

Rows marked **rev 2** are written in C-01-009. The rest were written in C-01-001.

| AC | How it's proven | Expected first failure |
|---|---|---|
| AC-1 | `acceptance/login_test.go` TestSignInShowsOwnHome · human check on iPad (portrait, landscape, enlarged text, keyboard open) and a 360 px phone | blocked by C-01-003/004, then: POST `/login` returns 501, want 303 |
| AC-2 | `acceptance/session_test.go` TestSessionSurvivesRestart, TestSessionExpiresAfter30Days (clock injected), TestSignOutEndsSession, TestNoStoreOnSignedInPages · human check: Back after sign-out | blocked by C-01-004, then: 501 |
| AC-3 | `acceptance/login_test.go` TestEveryFailureLooksTheSame (wrong password, unknown, malformed, disabled), TestDisabledUserSessionEnds · **rev 2:** TestEmptyFieldsRecordNothing (SPEC §3 Login: own message, no hash, no `login_attempts` or `login_waits` row) | blocked by C-01-004, then: 501, want 401 / 400 |
| AC-4 | `acceptance/throttle_test.go` TestPhoneLimit, TestAddressLimit, TestConcurrentAttempts (20 → 5 checks, 15 × 429, one 15-minute wait), TestSameIPDifferentPorts, TestForgedForwardedFor, TestWaitGrowsAndSessionSurvives, TestResetClearsWait, TestUnknownNumberWaitsTheSame | blocked by C-01-004, then: 501, want 401/429 |
| AC-5 | `acceptance/admin_test.go` TestResetEndsSessions, TestResetRacesSignIn (forced order), TestCreateDuplicatePhone · **rev 2:** TestResetKeepsDisabled | blocked by C-01-003, then: stub returns "not implemented" |
| AC-6 | **rev 2:** TestOtherLandlordHelper (FR-6: `testdb.AssertOtherLandlord404` passes on a route that hides B's row and fails on one that leaks it, both test-only routes) · `acceptance/isolation_test.go` TestHomeShowsOnlyOwnLandlord, TestNoContextNoRows, TestPooledConnectionAfterCommitAndRollback, TestEveryLandlordTableHasForcedPolicy, TestLoginTableGrants, TestCannotChangeOtherUsersLanguage, TestSignOutLeavesOtherSessions, TestPublicRoutesShowNoLandlordData · **rev 2:** the policy test's exceptions gain `admin_sessions` and `account_audit`; TestLoginTableGrants covers both and checks `app`'s column UPDATE grants on every table, not only `users` (a table-wide grant shows up as one row per column, so the expected set lists those) | schema tests: no `landlords` table; route tests blocked by C-01-004 |
| AC-7 | `acceptance/csrf_test.go` TestCrossSitePostsRejected, TestLangOpenRedirect · **rev 2:** TestCrossSiteAdminPostsRejected (every `/admin` POST, SPEC §3 "all routes") | 501, want 403 / 303 to `/` |
| AC-8 | `acceptance/privacy_test.go` TestNoPersonalDataInLogsOrAttempts: captures `slog` output and searches every text and bytea column, by SQL, for the raw phone number, password and session token. The phone number is allowed only in `users.phone`; the password and token nowhere · **rev 2:** TestNoPersonalDataAfterAdminActions: the same scan after Admin creates, resets, disables and re-enables, `account_audit` included | blocked by C-01-004, then: 501 |
| AC-9 | `acceptance/i18n_test.go` TestEveryKeyInBothLanguages, TestEnglishChoiceSurvivesSignIn, TestPagesHaveNoHardCodedText · **rev 2:** TestAdminPagesHaveNoHardCodedText · human check: switch on the phone and iPad | no message files: "vi has 0 keys" |
| AC-10 | `acceptance/dbdown_test.go` TestDatabaseDownShowsErrorPage (pool pointed at a closed port) | 501, want 503 with the error page |
| AC-11 | Walkthrough in PROOF: fresh `git clone` into a temp folder, run only the `AGENTS.md` commands with only Go and Docker | human-free check, not a test; open until PROOF |
| AC-12 **rev 2** | `acceptance/admin_web_test.go` TestAdminSignInShowsList (badge, name, masked phone, status, code; no full number in the page), TestLandlordHomeHasBadge · `acceptance/admin_test.go` TestCreateAdminOnlyOnce (also two at once), TestCommandResetsAdmin (FR-13: hash replaced, Admin sessions deleted, audited; solo database) · human check on iPad and phone in both languages | blocked by C-01-003/004, then: 501 / "not implemented" |
| AC-13 **rev 2** | `acceptance/roles_test.go` TestLandlordGets404OnEveryAdminRoute (GET and POST, nothing changes), TestAdminSentFromHomeToAdmin, TestAdminSeesNoLandlordRows, TestWebFunctionsRefuseBadTokens (none, landlord, expired, idle-expired), TestWebFunctionsCannotTargetAdmin, TestGetLandlordShowsOneMaskedRow (no audit entry on success), TestAppCannotReachAuditOrInnerFunctions (function tests build their fixtures with SQL as `owner` and the inner functions, so they run before the command exists) | blocked by C-01-003/010, then: 501, want 404 / function missing |
| AC-14 **rev 2** | `acceptance/admin_web_test.go` TestCreateNeedsAdminPassword, TestCreateShowsPasswordOnce (`no-store`, she signs in with it), TestCreateRepeatGives409, TestCreateExistingPhone, TestEachActionNeedsItsOwnPassword | blocked by C-01-010, then: 501 |
| AC-15 **rev 2** | `acceptance/admin_web_test.go` TestAdminResetKeepsStatus, TestDisableEndsSessions, TestDisableRacesSignIn (forced order), TestSignInStartedBeforeDisableThenEnable, TestEnableDoesNotRestoreOldCookie, TestWrongPasswordChangesNothing, TestNoRouteTargetsAdmin, TestInvalidTransitionGives404 (disable a disabled landlord, enable an enabled one, unknown id: GET and POST → 404, no change) | blocked by C-01-010, then: 501 |
| AC-16 **rev 2** | `acceptance/admin_session_test.go` (time moved in the database, see above) TestAdminIdleTimeout (29 min works and restarts the timer; 30 more → `/login`, nothing changes), TestAdminOverallLimit (12 h however active), TestLandlordSurvivesAdminIdle, TestStaticAndLangDontExtend, TestExpiredConfirmationChangesNothing (SPEC §4: confirmation submitted after 30 idle minutes) · C-01-012 re-runs the AC-13 and AC-16 tests against the real Admin pages | blocked by C-01-004, then: 501 |
| AC-17 **rev 2** | `acceptance/throttle_test.go` TestFailedConfirmationsWaitOnAdminNumber (5 failures → 429 for confirmations and Admin sign-in, Admin session still works, landlord's row untouched; solo database), TestFailedConfirmationsCountForAddress (they add to the client address limit, FR-11) | blocked by C-01-010, then: 501, want 401/429 |
| AC-18 **rev 2** | `acceptance/audit_test.go` TestEveryActionAuditedOnce (web), TestCommandActionsAudited, TestCommandAuditFailureRollsBack (hash and sessions unchanged in the database, nothing printed), TestConcurrentResetsChangeOnce (two confirmations with one request_id at once → one change, one `ok`), TestAuditFailureRollsBack (audit insert forced to fail by a test-only trigger added with the superuser pool), TestRefusalsSurviveRollback, TestAnonymousAdminRequestAudited, TestAccountsRoleGrants, TestAuditHoldsNoPersonalData | blocked by C-01-003/010, then: no `account_audit` table |

## 2. Files that change

| File | New / Modify | Why (FR) |
|---|---|---|
| `go.mod`, `go.sum` | New (done) | Module; pgx/v5, goose/v3, x/crypto only (approved) |
| `compose.yaml` | New (done) | PostgreSQL 19.0, main and test databases (FR-8) |
| `db/init/roles.sh` | Modify | Add the no-login `accounts` role, granted to `owner` `WITH INHERIT FALSE, SET TRUE` (DEC-9), and the solo test database. Stays repeatable |
| `.env.example` | New | Connection strings for both login roles, login HMAC key, proxy address. No real secrets (FR-8) |
| `internal/db/migrations/00001_foundation.sql` | New | Tables, RLS, grants from SPEC §3, including `is_admin`, `auth_epoch`, `admin_sessions`, `account_audit`, the `accounts` grants and policies (FR-5, FR-10, FR-12) |
| `internal/db/migrations/00002_account_functions.sql` | New | SECURITY DEFINER account functions owned by `accounts` (names in C-01-010), `search_path` fixed, EXECUTE revoked from PUBLIC and granted per DEC-9; CREATE on `public` granted to `accounts` for the hand-over and revoked again at the end (FR-10, FR-12, FR-13) |
| `internal/db/` | New | Pool, transaction helpers that set the transaction-local context, embedded goose provider (FR-5) |
| `internal/auth/` | New | Argon2id hash, passphrase generator, phone normalizer, throttle, growing waits, client IP (FR-1, FR-3, FR-4) |
| `internal/admin/` | New | Migrate, create Admin, create landlord, reset password, all through the account functions; used by the CLI and the tests (FR-4, FR-13) |
| `internal/web/` | New | Routes, landlord and Admin sessions, middleware (CSRF, no-store, sign-in check, role routing), Admin handlers, templates, CSS, messages vi/en (FR-1, FR-2, FR-7, FR-9 to FR-11) |
| `cmd/server/main.go`, `cmd/admin/main.go` | New | Thin `main`s over `internal/web` and `internal/admin`. `cmd/admin` gains `create-admin` |
| `internal/testdb/` | New | Test helpers: migrate both test databases once, create landlord, find or create the shared Admin, the solo-database lock, sign in, `AssertOtherLandlord404` for later rows (FR-6) |
| `acceptance/` | New / Modify | Tests in §1. New files: `functions_test.go`, `roles_test.go`, `admin_web_test.go`, `admin_session_test.go`, `audit_test.go` |
| `dev/Caddyfile`, `dev/PHONE.md` | New | HTTPS on the LAN for device checks: Caddy's local CA, and how to install its root certificate on iPad, iPhone and Android once |
| `AGENTS.md` | Modify | "Commands" section with plain `docker compose` and `go` commands, including `create-admin` and the audit query (DEC-12); no Make (FR-8) |
| `docs/mockups/login-home.html`, `app.css` | New | Login and Home mock-up the owner approves (`docs/ux.md`). Screenshots stay local and git-ignored |
| `docs/mockups/admin.html` | New | Admin list, confirmation and result mock-up, approved before they are built (SPEC §3 Screens) |

`docs/database.md` already has the records from SPEC-01 revision 2.

## 3. Cards

Run order: 002 → 011 → 009 → 003 → 010 → 004 → 005 → 006 → 007 → 012 → 008. Each card's exact tests are in its done check (§1). Card numbers are kept from revision 1, so they are not in run order.

| Card | Job | Serves | Depends on | Model | Stops |
|---|---|---|---|---|---|
| C-01-001 | **Done.** Skeleton and the revision 1 acceptance tests, seen failing | AC-1 … AC-10 | | strongest | done |
| C-01-002 | **Doing.** Mock-up of Login and Home in both languages on iPad (portrait and landscape) and a 360 px phone | AC-1, AC-9 | | strongest | **yes**: owner approves the look |
| C-01-011 | Mock-up of Admin list, confirmation and result in both languages, same sizes | AC-12, AC-14, AC-15 | 002 (same CSS) | strongest | **yes**: owner approves the look. Can be shown in the same sitting as 002 |
| C-01-009 | Acceptance tests for revision 2 (the **rev 2** parts of §1), the test Admin helpers and `AssertOtherLandlord404` on the skeleton; show each failing as §1 says | AC-3, AC-5, AC-6, AC-7, AC-8, AC-9, AC-12 … AC-18 | 001 | strongest | no: tests only, no schema or roles |
| C-01-003 | `accounts` role and solo test database in `roles.sh`, `admin.Migrate` wired, migration 1 with all tables, RLS, grants and the `accounts` policies, transaction helpers with landlord context | AC-6, AC-13, AC-18 (grants) | 009 | strongest | **yes**: migration, security |
| C-01-010 | Account functions: list, get one landlord for a confirmation page, create, reset, disable, enable, the refusal writer, the inner functions for the command; Admin session check inside each web function (database clock); web functions can't target the Admin, the command's inner reset can (FR-13); audit in the same transaction; request_id unique among `ok` | AC-13, AC-15, AC-18 | 003 | strongest | **yes**: migration, security, personal data |
| C-01-004 | Owner command: migrate, `create-admin`, `create-landlord`, `reset-password` through the inner functions (race-safe, clears the wait, keeps `disabled_at`, audited with channel `cli`); Argon2id, passphrase, phone normalizer | AC-5, AC-6, AC-12, AC-18 | 010 | strongest | **yes**: security, personal data |
| C-01-005 | Sign-in: empty-field check, password check with at most 4 hashes at once, one message for every failure, address throttle, growing waits per number, client IP, role decided after the password check (landlord session or Admin session) | AC-3, AC-4, AC-5, AC-12 | 004 | strongest | **yes**: security, personal data |
| C-01-006 | Sessions: cookie, minimal Home with the landlord name, landlord 30 days, Admin 30 idle minutes and 12 hours (database clock), role routing (`/` ↔ `/admin`, landlord 404 on `/admin`), sign-out, `/lang`, CSRF, no-store, database-down page | AC-1, AC-2, AC-3, AC-4, AC-5, AC-6, AC-7, AC-8, AC-10, AC-13, AC-16 | 005 | strongest | **yes**: security, access |
| C-01-007 | Messages vi/en, language switch, Login and Home templates and CSS matching the approved mock-up; one screenshot review round by a fresh agent | AC-1, AC-9, AC-12 | 002, 006 | strongest | no: display only; the data it shows is already checked by 006 |
| C-01-012 | Web Admin: list, create, confirmation and result pages for reset, disable and enable; Admin password per action counted under DEC-4; request_id per form; templates matching the approved mock-up; one review round | AC-7, AC-8, AC-9, AC-12, AC-13, AC-14, AC-15, AC-16, AC-17, AC-18 | 007, 010, 011 | strongest | **yes**: security, access, personal data |
| C-01-008 | `.env.example`, `dev/Caddyfile` and `dev/PHONE.md`, `AGENTS.md` commands with `create-admin` and the audit query | AC-11 | 012 | standard | no |

While the owner looks at the mock-ups (002, 011), C-01-009 and C-01-003 are built, and 003 waits at its own stop.

Rough time for the whole build: 11–14 hours of agent time (revision 1 estimated 6–8; revision 2 adds about 5), plus the waits at eight stops.

## 4. Risks

- **Two clocks.** Landlord sessions and the throttle use the injected Go clock (set in the 2030s); Admin sessions use PostgreSQL's `now()`
  (§1). No Admin timestamp may come from Go, or a session made at a 2030 time would never look idle. C-01-005, C-01-006 and C-01-010 keep
  every `admin_sessions` time in SQL. SPEC-01 AC-16 is reworded to match (approved 2026-12-23).
- **Function ownership.** `ALTER FUNCTION … OWNER TO accounts` needs `owner` to be able to `SET ROLE accounts`, and `accounts` needs
  CREATE on the schema. On PostgreSQL 15+ `public` belongs to the database owner (`owner`), so migration 2 grants it and revokes it at the end.
  TestAccountsRoleGrants (C-01-003) checks that `owner` does not inherit the `accounts` policies;
  TestAppCannotReachAuditOrInnerFunctions (C-01-010) checks that `app` can't call the inner functions.
- **Forced RLS on `landlords` binds `accounts` too.** Hence the one `TO accounts` policy. A test proves no other role gains rows from it.
- **One Admin per database** (DEC-10) collides with parallel tests and a database that persists between runs. Hence the shared Admin
  and the solo database (§1).
- **Forcing an audit failure** needs a hook the production schema doesn't have. The test adds a trigger with the superuser pool that
  fails only for its own `request_id`, or, in TestCommandAuditFailureRollsBack (the command makes its own request_id), for its
  `target_landlord_id`. It drops any leftover trigger of that name first, and drops it in `t.Cleanup`. So a crashed test
  can't block other tests, and refusals written earlier in the same test still go in. The superuser pool is used only to set up and
  inspect, as in revision 1.
- **Invalid transition on POST:** approved by the owner on 2026-12-23 and recorded in SPEC-01 §3 Routes.
- **No landlord-id route in row 1.** `AssertOtherLandlord404` (FR-6) is proven on two test-only routes registered by the test server, not
  on product routes; row 2 uses it on real ones.
- **Device HTTPS.** Browsers send the Secure cookie over `http://localhost` only. The device check uses a Caddy container with
  `tls internal` on the LAN address; `dev/PHONE.md` documents installing Caddy's root certificate on each test device once, so no warning is
  clicked through. Caddy is already in the stack; not a new dependency.
- **Go's cookie jar drops Secure cookies over plain HTTP** in tests, hence `httptest.NewTLSServer`.
- **Argon2id uses 19 MiB per check.** At most 4 at once (a semaphore) plus the throttle keep a burst of attempts from exhausting memory
  on a small VPS. Admin confirmations use the same semaphore. Measured in row 8 (DEC-2).
- **Same timing for unknown numbers** uses a dummy hash made at start-up; tested as "one hash on every path", not by timing.
- **Roles are cluster-wide.** The image runs `db/init/roles.sh` only on an empty volume. The development volume already exists, so
  C-01-003 runs it with `docker compose exec` to add `accounts` and the solo database. Agents never run `docker compose down -v`.
- Conflict with the project's rules: none. "Every new route gets an A/B test": the Admin routes take a landlord id, and Admin has no
  landlord. The A/B tests there are "a landlord gets 404 on every `/admin` route" and "an Admin session reads no landlord rows" (AC-13).

## 5. Trace check

- [x] every FR has at least one AC (FR-1: AC-1 · FR-2: AC-2 · FR-3: AC-3, AC-4 · FR-4: AC-5 · FR-5, FR-6: AC-6, AC-13 · FR-7: AC-9 ·
  FR-8: AC-11 · FR-9: AC-12 · FR-10: AC-14, AC-15 · FR-11: AC-13, AC-16, AC-17 · FR-12: AC-18 · FR-13: AC-12)
- [x] every AC has a row in §1 · every AC is served by a card · every "now" edge case has an AC (double tap on "Sign in" accepted, per SPEC §8).
  The empty-field check (SPEC §3 Login) has no AC of its own and is tested under AC-3.
- [x] every card's `serves` matches the ACs of the tests it claims
- [x] every test in §1 is claimed by exactly one card's done check (C-01-007 and C-01-012 also re-run earlier ones after changing templates).

## 6. PROOF log (step 5)

Run on 2026-12-23, branch `feat/01-foundation-login` at `c1dd99c`, macOS, Go 1.27.5, `postgres:19.0-alpine3.25`.

- Review round: pages unchanged since the C-01-007 and C-01-012 rounds, so none was due.
- Checks:
  - `go vet ./...` → ok · `gofmt -l .` → empty
  - `go test -shuffle=on -count=3 ./...` → acceptance ok 50.0s, internal/auth ok, internal/web ok
  - `go test -race -shuffle=on -count=1 ./...` → acceptance ok 117.0s, internal/auth ok, internal/web ok
- Real command (`cmd/admin` with `admin.env`, dev database): `migrate` → `migrated`; `reset-password` on the Admin's number → password;
  `create-landlord` ×2 (invented people) → passwords; same phone again → `refused: phone_exists`; second `create-admin` with a new
  number → `refused: admin_exists`, still one Admin, no row for that number.
- Real app (`cmd/server` with `server.env`, plain HTTP calls with Origin set):
  - Landlord A: sign-in 303 `/`; Home 200 with her name and `Chủ trọ`, not B's name. Sign-out 303 `/login`, then `/` → 303 `/login`.
  - Admin: sign-in 303 `/` → 303 `/admin`; list 200 with the `Admin` badge and both names, neither full phone in the page.
    Disable A: wrong password 401 and A unchanged; right password 200 and A disabled; same request_id again 409; A's old cookie →
    `/login`; A's sign-in while disabled 401. Enable 200: old cookie still `/login`; sign-in works. Reset B 200 with `no-store`: B's
    old cookie → `/login`, old password 401, new password 303 and Home 200. Next action without the password → 401.
- Attack:
  - Signed out: `GET /`, `GET /admin`, `POST /admin/landlords` → 303 `/login`.
  - Landlord A's cookie on every `/admin` route (GET: list, new, the 3 confirmations on B; POST: create, the 3 actions on B) → 404 each;
    nothing changed; each left `refused / no_session` with no actor.
  - Admin cookie on `/` → 303 `/admin`. Random landlord id → 404. The Admin's own user id as the target → 404. Enable on an
    enabled landlord → 404.
  - Replayed confirmation → 409. Admin session moved past 12 hours in the database, then a confirmation page → 303 `/login`.
  - Cross-site POST to `/login`, `/logout`, `/lang` → 403 (A stayed signed in). `/lang` with `back=https://evil.example` → 303 `/`.
  - Server log after all of it: no phone number, no password.
- Every AC:
  - AC-1 **open**: device check (iPad portrait/landscape, enlarged text, keyboard, 360 px phone) is a human check. Sign-in and Home
    pass in tests (TestSignInShowsOwnHome) and the real calls above.
  - AC-2 pass: TestSessionSurvivesRestart, TestSessionExpiresAfter30Days, TestSignOutEndsSession; real sign-out above. Back after
    sign-out on a real browser: human check.
  - AC-3 pass: TestEveryFailureLooksTheSame, TestDisabledUserSessionEnds, TestEmptyFieldsRecordNothing.
  - AC-4 pass: TestPhoneLimit, TestAddressLimit, TestConcurrentAttempts, TestSameIPDifferentPorts, TestForgedForwardedFor,
    TestWaitGrowsAndSessionSurvives, TestResetClearsWait, TestUnknownNumberWaitsTheSame.
  - AC-5 pass: TestResetEndsSessions, TestResetRacesSignIn, TestCreateDuplicatePhone, TestResetKeepsDisabled; real CLI duplicate above.
  - AC-6 pass: TestHomeShowsOnlyOwnLandlord, TestNoContextNoRows, TestPooledConnectionAfterCommitAndRollback,
    TestEveryLandlordTableHasForcedPolicy, TestLoginTableGrants, TestCannotChangeOtherUsersLanguage; real Home shows no B name.
  - AC-7 pass: TestCrossSitePostsRejected, TestLangOpenRedirect; real calls above.
  - AC-8 pass: TestNoPersonalDataInLogsOrAttempts, TestNoPersonalDataAfterAdminActions; real server log clean.
  - AC-9 pass: TestEveryKeyInBothLanguages, TestPagesHaveNoHardCodedText, TestAdminPagesHaveNoHardCodedText. On devices: human check.
  - AC-10 pass: TestDatabaseDownShowsErrorPage, TestDatabaseDownSwitchAfterFailedPost.
  - AC-11 pass: fresh clone and fresh volume in C-01-008 (all commands, sign-in through Caddy, vet, gofmt, tests green); after the
    review's env split, migrate and server start re-run from a fresh clone; no Go code changed since.
  - AC-12 pass except devices: TestAdminSignInShowsList, TestCreateAdminOnlyOnce; real list (badge, names, no full phone) and real
    second `create-admin`. iPad and phone in both languages: human check.
  - AC-13 pass: TestLandlordGets404OnEveryAdminRoute, TestAdminSentFromHomeToAdmin, TestAdminSeesNoLandlordRows,
    TestWebFunctionsRefuseBadTokens, TestAppCannotReachAuditOrInnerFunctions; real attack calls above.
  - AC-14 pass: TestCreateNeedsAdminPassword, TestCreateShowsPasswordOnce, TestCreateRepeatGives409, TestCreateExistingPhone.
  - AC-15 pass: TestWrongPasswordChangesNothing, TestAdminResetKeepsStatus, TestDisableEndsSessions, TestDisableRacesSignIn,
    TestSignInStartedBeforeDisableThenEnable, TestEnableDoesNotRestoreOldCookie, TestEachActionNeedsItsOwnPassword,
    TestNoRouteTargetsAdmin; real disable/enable/reset above.
  - AC-16 pass: TestAdminIdleTimeout, TestAdminOverallLimit, TestLandlordSurvivesAdminIdle, TestStaticAndLangDontExtend; real
    expired Admin session above.
  - AC-17 pass: TestFailedConfirmationsWaitOnAdminNumber.
  - AC-18 pass: TestEveryActionAuditedOnce, TestAuditFailureRollsBack, TestCommandAuditFailureRollsBack, TestCommandActionsAudited,
    TestAnonymousAdminRequestAudited, TestAccountsRoleGrants; real audit rows: `ok`, `failed / bad_password`, `refused / repeat`,
    `refused / no_session` with no actor.
- Not done by the agent: the app in a real browser. The flows above were plain HTTP calls; the pages' look was reviewed in C-01-007
  and C-01-012.
- Result: all checks green; every AC passes in tests and in a desktop browser. The device parts of AC-1, AC-2, AC-9 and AC-12 stay open
  until the owner tests on the iPad and phone.
- Human checks: sign in on her iPad and phone in Vietnamese, switch to English, close and reopen the browser, sign out, press Back → must see
  Login. On iPad rotate, enlarge text, open the keyboard and check that the fields and action stay reachable. As Admin on iPad and phone:
  see the list, create a landlord, read the password aloud from the result page, disable and re-enable her, reset her password. The landlord
  signs in with each new password. · Result: 2026-12-23, owner in Chrome on the Mac (`http://localhost:8080`): landlord sign-in and Home,
  Admin sign-in and list, the Admin actions and the landlord's new passwords all work. Safari drops the `Secure` cookie on plain
  `localhost` (documented in `AGENTS.md` and `dev/PHONE.md`). iPad and phone: **open**, to be done later through `dev/PHONE.md`.
