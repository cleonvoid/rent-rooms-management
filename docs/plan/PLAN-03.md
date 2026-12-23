# PLAN-03: Buildings, rooms and prices

Status: Building (C-03-002, C-03-003) — next: mock-up and migration 4, both stop for review
Spec: docs/spec/SPEC-03.md (approved 2026-12-23, revision 2)
Branch: `feat/03-buildings-rooms-prices`

## 1. Acceptance tests — written first, seen failing

Written in C-03-001 against the current code plus a compiling skeleton of `internal/billing/rules.go` whose functions return
"not implemented" (as C-02-001 did). Routes don't exist yet (404), tables don't exist (`42P01`), the skeleton refuses: every test fails
for one of those reasons and no other. **Each test function belongs to exactly one card** and turns green there.

- HTTP tests use the existing `newServer`, `signedIn`, `adminIn`, `wantStatus` helpers and `testdb.AssertOtherLandlord404`. Each test
  makes its own landlords, so the shared database needs no cleanup. `activity_log` can't be emptied; tests read only their landlord's rows.
  POSTs send `Sec-Fetch-Site: same-origin` like a real browser. (Go's `CrossOriginProtection` also lets through requests with neither
  header, so this is realism, not a fix.)
- Every isolation check runs in this order: landlord A's request with B's id → 404, B's rows and B's log unchanged; **then** the same
  request as B → success. A missing route fails the second step, and a delete route still has its target during the first.
- Database tests follow PLAN-02's pattern: a transaction as `app` with `app.landlord_id` and `app.user_id` set, every expected refusal in
  its own savepoint, always rolled back. **One exception:** `TestAddRuleRace` commits. It uses a fresh `env.NewLandlord(t)`, commits its
  fixture, runs two independent transactions, lets the winner commit, then reads the rules and the log in a new transaction. The
  committed rows belong only to that landlord, so no other test sees them.

| AC | Test (card that turns it green) | Fails now? |
|---|---|---|
| AC-1 | `TestBuildingsAndRooms` (004), including adding a second building after the one-building redirect | yes: 404 (C-03-001) |
| AC-2 | `TestFeesPerMethod` (006) | yes: 404 or 42P01 |
| AC-3 | `TestEffectiveRule` (005, Go against the database) · `TestRoomRuleWins` (006, page with `?month=`) | yes: 404 or 42P01 |
| AC-4 | `TestRuleMonthsAndImmutability` (003) | yes: 42P01 / 404 |
| AC-5 | `TestRuleOverlap` (003) | yes: 42P01 / 404 |
| AC-6 | `TestBuildingsRoomsIsolation` (004) · `TestFeesRulesIsolation` (006) · `TestEveryLandlordTableHasForcedPolicy` (existing, must stay green) · `TestNoContextNoRows` (003, extended to the five tables) | yes: 404 or 42P01 |
| AC-7 | `TestRuleCrossLinks` (003) | yes: 42P01 / 404 |
| AC-8 | `TestActivityLog` (003: triggers, append-only, Solo still runs) · `TestSettingsGrants` (003) · `TestLoginTableGrants` (003, updated) · `TestBuildingsRoomsLogged` (004) and `TestFeesRulesLogged` (006): after the HTTP steps of AC-1 to AC-3, exactly one entry per change, with the signed-in user, action, before and after | yes: 42P01 / 404 |
| AC-9 | `TestBuildingsRoomsDeleteAndArchive` (004) · `TestFeesRulesDelete` (006) | yes: 404 or 42P01 |
| AC-10 | `acceptance/i18n_test.go` (existing, covers new templates and keys) · screenshots at PROOF (human check list) | passes (no new template yet) |
| AC-11 | `TestBuildingsRoomsNeedLandlord` (004) · `TestFeesRulesNeedLandlord` (006) | yes: 404 or 42P01 |
| AC-12 | `TestAddRuleCases` (005, Go against the database) · `TestAddRuleRace` (005): two additions from the same month at once → one wins, the other is refused, one log entry pair · `TestAddRuleRollback` (005): the insert fails after the old rule was closed → old rule still open, no log entry · `TestRuleFormErrors` (006): each refusal is a 422 with an actionable message and her input kept | yes: 42P01 / 404 |
| §4 Failure | `TestSettingsDatabaseDown` (004): with an unreachable pool, as in `TestDatabaseDownShowsErrorPage` (the shared database keeps running), a building page and a POST show the error page with no leak. A failure part-way through a change is `TestAddRuleRollback` | yes: 404 |

## 2. Files that change

| File | New / Modify | Why |
|---|---|---|
| `acceptance/settings_test.go` | New | HTTP tests: AC-1, AC-2, AC-3, AC-6, AC-9, AC-11 |
| `acceptance/rules_test.go` | New | database tests: AC-3 (SQL), AC-4, AC-5, AC-7, AC-8, AC-12 |
| `acceptance/isolation_test.go` | Modify (003) | `TestLoginTableGrants` and `TestNoContextNoRows` list the five tables and column grants (SPEC §8) |
| `docs/mockups/settings.html` | New (002) | building and room pages, iPad and phone, both languages, on `docs/mockups/app.css` (DEC-3) |
| `internal/db/migrations/00004_buildings.sql` | New (003) | five tables, `btree_gist`, checks, exclusions, triggers, grants |
| `internal/billing/rules.go` | New: skeleton (001), body (005) | `LoadRules` (effective rule per fee for a room and month, FR-10) and `AddRule` / `EndRule` (open-rule cases, FR-6, FR-7). Next to `LoadRates`, as row 6 calls both |
| `internal/web/settings.go` | New (004, 006) | a landlord-only handler wrapper, the routes of SPEC §3, form parsing (money, month), 404 / 409 / 422 mapping |
| `internal/web/web.go` | Modify | register routes |
| `internal/web/templates/` | New: `buildings.html`, `building.html`, `room.html`, `fee.html`; Modify: `home.html` (link) | screens |
| `internal/web/messages/vi.json`, `en.json` | Modify | every new text |
| `internal/web/static/app.css` | Modify | lists and forms, from the mock-up |
| `docs/database.md` | Modify (003) | `fees` + `charge_rules`, `activity_log` without foreign keys, archived-name index |
| `docs/roadmap/ROADMAP-01.md` | Modify (PROOF) | row 3 status |

No new dependency. No HTMX in this row.

## 3. Cards

Stopping cards come right after C-03-001, so 005 and 006 can run while you're away.

| Card | Job | Serves | Depends on | Model | Stops |
|---|---|---|---|---|---|
| C-03-001 | Acceptance tests from the SPEC on a compiling `rules.go` skeleton, seen failing for the right reason | AC-1 … AC-12 | | strongest | no: tests and empty signatures only |
| C-03-002 | HTML mock-up of the building and room pages (and fee history), iPad portrait/landscape and 360 px phone, vi and en | DEC-3, FR-3, FR-10 | | strongest (page to match) | **yes**: DEC-3, you review it |
| C-03-003 | Migration 4: five tables, `btree_gist`, day-1 checks, two partial exclusions, method-for-kind and set-`valid_to`-once triggers, log trigger, append-only log, column grants; grants test and `database.md` | AC-4, AC-5, AC-6, AC-7, AC-8, FR-6, FR-7, FR-9, FR-12, FR-13, DEC-1, DEC-2 | 001 | strongest | **yes**: migration |
| C-03-004 | Landlord-only route wrapper; buildings and rooms pages and routes (create, edit, list, status, archive, delete, add another building); Home link; messages | AC-1, AC-6, AC-8, AC-9, AC-11, FR-1, FR-2, FR-3, FR-11, FR-13, FR-14 | 002, 003 | strongest | **yes**: access (new guard on every landlord route) |
| C-03-005 | `LoadRules` and `AddRule` / `EndRule` in `internal/billing`: effective rule per fee, the three open-rule cases, `23P01` → a refusal naming the clashing months, race and rollback | AC-3, AC-12, FR-6, FR-7, FR-8, FR-10 | 003 | strongest | no: selects stored prices, calculates none; fully covered by its tests |
| C-03-006 | Fee and rule pages and routes: add fee, new price, room rule, end, delete; room page fees with `?month=` and source; fee history | AC-2, AC-3, AC-6, AC-8, AC-9, AC-11, AC-12, FR-4, FR-5, FR-8, FR-10, FR-11, FR-14 | 004, 005 | strongest (access, page to match) | no: reuses 004's guard; **stops** if it needs a new access check |

Order: 001 → 002 and 003 (both stop; you can review them together) → 004 (stops) → 005 → 006 → PROOF (screenshot review rounds
against the mock-up, full checks).

Rough time for the whole build: 6–8 hours of agent time, plus the waits at three stops.

## 4. Risks

- **The log can't be cleaned.** `activity_log` refuses delete and truncate, so committed test rows stay. Tests filter by their own
  landlord; `testdb.Solo` doesn't touch the log (no foreign key), and AC-8 checks it still runs.
- **Forced RLS on the log trigger.** The trigger writes as the caller, so a change made without `app.landlord_id` set fails, which is
  what we want. A test or owner command touching these tables must set it; C-03-003 checks the owner path once.
- **Error codes.** Exclusion → `23P01`, foreign key → `23503`, unique → `23505`, trigger → a named `P0001` message. The web layer maps
  each to 422 or 409 with her input kept; anything else is the error page, never a raw database message.
- **Month input on her iPad.** `<input type="month">` support in Safari is a human check at PROOF; the server also accepts `MM/YYYY`.
- **Billing day (Q-6).** The day-1 rule is one database check plus one Go check. If Q-6 changes, a migration changes both.
- **Mock-up vs build drift.** The mock-up uses `docs/mockups/app.css`; the build uses `internal/web/static/app.css`. C-03-004 copies the
  approved styles across, and PROOF compares screenshots.
- **One-building redirect.** With one building `/buildings` opens it; the building page links to `/buildings?all=1`, which lists
  buildings and has the add form, so a second building can always be added (Q-23).
- Rule conflicts: none. A new dependency: none.

## 5. Trace check

- [x] every FR has an AC (FR-14 → AC-10) · every AC has a row in §1 · every AC is served by a card · every "now" edge case has an AC
  (input parsing → AC-2 and `TestRuleFormErrors`; two tabs on rules → `TestAddRuleRace`; database down → `TestSettingsDatabaseDown`;
  half-saved change → `TestAddRuleRollback`)

## 6. PROOF log (step 5)

- Checks: [ ]
- Human checks (only a person in a browser can do them): month picker in Safari on her iPad; rotation and 200% text on the building and
  room pages · Result: [ ]
- Attack: [ ]
- Every AC: [ ]
- Result: [ ]
