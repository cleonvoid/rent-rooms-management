# PLAN-05: Monthly readings

Status: Done 2026-12-24 — PROOF approved; human checks on her iPad and phone and the AC-19 timing still to do
Spec: docs/spec/SPEC-05.md (approved 2026-12-24, revision 3)
Revision 2 of this plan: two reviews of 2026-12-24.
Branch: `feat/05-monthly-readings`

## 1. Acceptance tests — written first, seen failing

Written in C-05-001 against the current code plus compiling skeletons, as C-04-001 did: a new package `internal/readings` (list,
month, usage, save) whose functions return "not implemented". Two helpers are written for real in 001, since tests need them working:
`db.MigrateTo(ctx, pool, version)` and `testdb.Throwaway(t)`, which creates a database `OWNER owner`, grants `CONNECT` to `owner` and
`app`, and drops it `WITH (FORCE)` in `t.Cleanup`. Routes
don't exist (404), the new columns don't exist (`42703`), skeletons refuse: every test fails for one of those reasons and no other.
**Each test function belongs to exactly one card** and turns green there.

Seen failing on 2026-12-24 (C-05-001): all 30 new tests fail, each for one of the three reasons (column `period` missing
42703, route 404, or "readings: not implemented"); the rest of the suite passes. `readings.Save` takes the caller's transaction
and rolls back a savepoint of its own on any outcome but `saved`, so the database tests can roll back and the races can use
the shared `race` helper.

- HTTP tests use `newServer`, `signedIn`, `adminIn`, `wantStatus` and `testdb.AssertOtherLandlord404`; POSTs send
  `Sec-Fetch-Site: same-origin`. "Today" comes from `web.Config.Now`, and a save's `read_on` comes from that clock, never from the
  database's `now()`, so AC-2 can run on 2027-02-03.
- Database tests run as `app` with `app.landlord_id` set, each refusal in its own savepoint, rolled back. **Exceptions that commit**,
  each on a fresh `env.NewLandlord(t)`: the four race tests (first save, and a save racing a cancel, a settlement or a delete, in both
  orders) and the migration test.
- **Card 004's tests seed reading rows with SQL fixtures**, never through the save, so they turn green in 004 while the save is
  still a skeleton. Anything that needs the save (an acceptance stored, a value cleared, a replacement saved) is in a 005 test.
- `TestReadingLocked` redefines `reading_locked()` as `owner`, so it runs on `testdb.Solo` (serialized), and puts the function back in
  `t.Cleanup`. It owns every save check that needs a locked cell, the check order for `locked` included;
  `TestReadingsLockedHTTP` (006) does the same on Solo for the route's 409 only. It never touches the shared test
  database.
- `TestMigration9` runs on `testdb.Throwaway`: migrate to 8, insert start readings for two landlords, migrate to 9 and check (AC-15),
  then down (works), up again; add a monthly reading → down refused with nothing changed; remove it, add a second start row (a
  metering restart, no monthly row) → down refused too. Down sees every landlord's rows because it lifts `FORCE` first. goose manages its own transactions,
  so the up/down check runs here, not in a rolled-back transaction.
- The browser checks of AC-11 can't run in `go test` (no Node). C-05-007 runs them in Chrome against the local server, wrapping
  `window.fetch` in the page to hold back, drop or fail requests, and records the steps and results in the card. A request "held
  back" is one whose `fetch` the wrapper keeps pending (no timeout) while later requests go through, then releases to the server and
  answers last: that is how a late 1250 reaches the server after 1280 and its `stale` reply reaches the script last. A second device is a separate session (another browser profile, or `curl` with its own sign-in). They are
  repeated at PROOF.
- The `-run` patterns in the cards are anchored lists of the new test names (`^(TestA|TestB)$`), so no existing test matches.

| AC | Test (card that turns it green) | Fails now? |
|---|---|---|
| AC-1 | `TestReadingsList` (004: which contracts and cells, order) · `TestReadingsPage` (006: grouping, order kept, representative's name) | [x] 42703 (fixtures: `period`) · 404 |
| AC-2 | `TestReadingsMonth` (004: range, default month, read-only cells don't count, future `first_period`) · `TestReadingsHome` (006) | [x] not implemented · Home lacks the line, 404 |
| AC-3 | `TestSaveReading` (005: insert, clear, late first save) · `TestReadingsSaveRoute` (006: `1.250`, `12.500.000`, `12.5`, `1.25`, `-3`, JSON shape) | [x] 42703 · 404 |
| AC-4 | `TestReadingWarnings` (004: warnings and whether a stored acceptance still matches, from fixtures) · `TestSaveReading` (005: accepting stores the usage; saving the new reading clears it) | [x] 42703 |
| AC-5 | `TestMeterReplacementUsage` (004, fixtures) · `TestSaveMeterReplacement` (005: save, half-entered, undo) | [x] 42703 |
| AC-6 | `TestMeterRestart` (004) · `TestStartReadingPages` (006: Room and Contract list both starts with months) | [x] 42703 · 42703 |
| AC-7 | `TestPreviousMissing` (004) | [x] 42703 |
| AC-8 | `TestStartCorrection` (005) | [x] 42703 |
| AC-9 | `TestSaveRetries` (005: lost response, same edit id with other values, out of order) · `TestFirstSaveRace` (005, commit) · `TestReadingsSaveRetriesHTTP` (006: the same three over HTTP, and two concurrent first saves through the route) | [x] 42703 · 404 |
| AC-10 | `TestReadingTriggers` (003: direct insert or update on a cancelled or settled contract refused) · `TestSaveCancelRace`, `TestSaveSettleRace`, `TestSaveDeleteRace` (005, commit) · `TestCheckOrder` (005: a late retry on a read-only cell gets `read_only`, not `stale`; the locked case is in `TestReadingLocked`) | [x] 42703 (both orders of each race) |
| AC-11 | browser walkthrough (007), repeated at PROOF | n/a: by hand in Chrome |
| AC-12 | `TestReadingLocked` (005, Solo: `locked`, also for a late retry with version 0, nothing written) · `TestReadingsLockedHTTP` (006, Solo: 409 `locked` through the route) · browser: the script stops retrying (007) | [x] 42703 · 404 |
| AC-13 | `TestUsageProblems` (004: table of every FR-13 problem and a clean usage) | [x] 42703 |
| AC-14 | `TestContractPageStartsOnly` (006) | [x] 404 |
| AC-15 | `TestMigration9` (003, throwaway database) | [x] 42703 after migrating to 9 (no migration 9 yet) |
| AC-16 | `TestReadingsNoPersonalData` (006: server log and `activity_log` after the flows; one log entry per changed row) · browser: `localStorage` holds no name (007) | [x] 404 |
| AC-17 | `TestReadingsIsolation` (006) · `TestReadingForeignMeter` (003) · `TestLoginTableGrants` and `TestNoContextNoRows` (existing, updated in 003: `TestNoContextNoRows` inserts a meter and a monthly reading before checking `app` sees none) | [x] 404 · 42703 (existing tests change in 003) |
| AC-18 | `TestReadingsNeedLandlord` (006) · `acceptance/i18n_test.go` (existing) · screenshots at PROOF | [x] 404 |
| AC-19 | human: the owner's timings on paper and on the mock-up, recorded in §6 at C-05-002 | n/a: human |

## 2. Files that change

| File | New / Modify | Why |
|---|---|---|
| `acceptance/readings_test.go` | New (001) | database, Go and HTTP tests for AC-1 to AC-17 |
| `acceptance/isolation_test.go` | Modify (003) | `TestLoginTableGrants`: the new `readings` column grants |
| `internal/db/db.go` | Modify (001) | `MigrateTo` for the migration test, working in 001 |
| `internal/testdb/testdb.go` | Modify (001) | `Throwaway`: a database of its own for `TestMigration9`, working in 001 |
| `acceptance/rental_test.go` | Modify (003) | three direct start-reading inserts (lines 263, 298, 869) get `period`; their assertions stay |
| `internal/db/migrations/00009_monthly_readings.sql` | New (003) | columns, checks, unique key, trigger, `reading_locked`, grants, the per-landlord backfill, a Down that refuses monthly rows |
| `internal/rental/contracts.go` | Modify (003) | the start-reading insert sets `period` |
| `internal/readings/` | New: skeleton (001), body (004, 005) | list and month (FR-1, FR-2), previous, usage and problems (FR-4 to FR-7, FR-13), save (FR-9, FR-11) |
| `docs/mockups/readings.html`, `docs/mockups/readings.js`, `docs/mockups/app.css` | New, New, Modify (002) | clickable mock-up with invented rooms (DEC-4) |
| `internal/web/readings.go` | New (006) | `GET /readings`, `POST /readings` (JSON) |
| `internal/web/web.go` | Modify (006) | register the routes |
| `internal/web/session.go`, `templates/home.html` | Modify (006) | Home line (FR-12) in place of the empty placeholder; the page gets the landlord id for `logout.js` |
| `internal/web/contracts.go`, `templates/contract.html`, `templates/room.html` | Modify (006) | start readings only, with months (FR-14) |
| `internal/web/templates/readings.html` | New (006) | the screen |
| `internal/web/static/readings.js` | New (007) | device copy, retries, conflicts, two tabs, storage warning; no text of its own: every message comes from the template |
| `internal/web/static/logout.js` | New (007) | the logout warning and clearing, on every page with Sign out |
| `internal/web/messages/vi.json`, `en.json` | Modify (006, 007) | every new text |
| `internal/web/static/app.css` | Modify (006) | from the approved mock-up |
| `docs/database.md`, `docs/ux.md` | Modify (003, 006) | SPEC-05 §8 |
| `docs/roadmap/ROADMAP-01.md` | Modify (PROOF) | row 5 status |

No new dependency. No HTMX (DEC-3).

## 3. Cards

| Card | Job | Serves | Depends on | Model | Stops |
|---|---|---|---|---|---|
| C-05-001 | Acceptance tests from the SPEC on compiling skeletons, seen failing for the right reason; `db.MigrateTo` and `testdb.Throwaway` working | AC-1 … AC-18 | | strongest | no: tests, signatures and two test helpers |
| C-05-002 | Clickable mock-up of the readings screen and the Home line (iPad portrait and landscape, 360 px phone, vi and en), with warnings, replacement, a start field, read-only row, conflict box and save states; the owner times her on paper and on it | DEC-4, AC-19, FR-1, FR-3, FR-5, FR-7, FR-10, FR-12 | | strongest (page to match) | **yes**: you review it and time her |
| C-05-003 | Migration 9 (per-landlord backfill, refusing Down) with its test, the start-reading insert's `period`, row 4's three fixtures, grants and no-context tests, the foreign-meter test, `database.md` | AC-10, AC-15, AC-17, FR-8, FR-11, FR-15, DEC-1, DEC-2 | 001 | strongest | **yes**: migration |
| C-05-004 | `internal/readings`: the month's list, the default month, previous, needs-a-start, usage, warnings and the row 6 function | AC-1, AC-2, AC-4, AC-5, AC-6, AC-7, AC-13, FR-1, FR-2, FR-4, FR-5, FR-6, FR-7, FR-13 | 003 | strongest | **yes**: feeds bills (money) |
| C-05-005 | `internal/readings` save: contract lock, meter, monthly row, check order, version and edit id, start row; races; lock check | AC-3, AC-8, AC-9, AC-10, AC-12, FR-3, FR-8, FR-9, FR-11, FR-15 | 004 | strongest | **yes**: concurrency and money |
| C-05-006 | Routes and pages: `/readings`, the JSON save with its HTTP retry tests, Home line (with the landlord id for 007), Contract and Room page fix, messages, CSS; page review rounds against the mock-up | AC-1, AC-2, AC-3, AC-6, AC-9, AC-14, AC-16, AC-17, AC-18, FR-1, FR-2, FR-12, FR-14, FR-16, FR-17 | 002, 005 | strongest (access, page to match) | **yes**: access and a page to review |
| C-05-007 | `readings.js` and `logout.js`: device copy, retries, conflict box, two tabs, storage warning, 401, locked; the browser walkthrough of AC-11 and AC-12 | AC-11, AC-12, AC-16, FR-9, FR-10, FR-11 | 006 | strongest | **yes**: data loss and what stays in the browser |

Order: 001 → 002 and 003 (stop, reviewed together) → 004 → 005 → 006 → 007, each stopping before its commit → PROOF (page review
rounds, full checks, browser walkthrough, attack calls). 004 and 005 don't wait for the timing on the mock-up; 006 waits for the
approved mock-up.

Rough time for the whole build: 10–14 hours of agent time, plus the waits at six stops.

## 4. Risks

- **`ON CONFLICT DO SELECT` is new in PG 19.** If pgx or the image behaves differently than the docs, the fallback is
  `ON CONFLICT DO NOTHING` then `SELECT … FOR UPDATE` in the same transaction under the contract lock. Same result; card 005 says which.
- **The backfill under forced RLS.** The log trigger writes to `activity_log`, which forces RLS too (a reviewer reproduced the
  refusal), so the backfill runs per landlord with `app.landlord_id` set (SPEC-05 revision 3). The migration test proves it on two
  landlords. Goose runs the migration in one transaction, so RLS is never left lifted.
- **Row 4 tests and the new trigger.** `rental_test.go:869` expects a foreign-key error (`23503`) for a reading on another room's
  meter; the new `BEFORE` trigger runs first, and if it refuses the fixture's contract the code changes. Card 003 keeps the assertion
  and says how (fixture or trigger order).
- **Lock order.** Every save takes the contract row `FOR SHARE` before any reading row; cancel, settle and delete already take it
  `FOR UPDATE` first. A different order would deadlock; the race tests run both orders.
- **The browser part can't be in `go test`.** The script's rules (only the latest edit, edit ids kept across reloads, two tabs) are
  proved by the Chrome walkthrough in 007 and at PROOF, not by CI. If Chrome automation is unavailable, the walkthrough becomes a
  human check and stays open in the PROOF log.
- **Her iPad's iOS.** `AbortSignal.timeout` needs a recent Safari; 007 falls back to `AbortController` with a timer. Her iOS version
  is a human check.
- **Error codes.** The trigger raises named `P0001` messages for read-only and locked; the save maps them to 409 `read_only` and
  `locked`, and any other database error to a 500 that the script treats as "not saved yet".
- **Row 4 tests.** Adding `period` changes the start-reading insert; `TestStartReadings` and `TestExistingContract` must stay green.
- Rule conflicts: none. New dependency: none.

## 5. Trace check

- [x] every FR has an AC (FR-10 → AC-11; FR-12 → AC-2; FR-15 → AC-3, AC-8, AC-16; FR-17 → AC-18) · every AC has a row in §1 · every
  AC is served by a card · every "now" edge case has an AC (input → AC-3; double tap and lost response → AC-9; two devices and first
  save race → AC-9; two tabs → AC-11; a save racing cancel, settle or delete → AC-10; session expiry and storage blocked → AC-11;
  read only after a settlement → AC-2, AC-12; live bill → AC-12; correction of M → AC-4; dates → AC-2, AC-1)

## 6. PROOF log (step 5)

Run on 2026-12-24 at commit `d7c2424` (after the owner's review of C-05-007 and its fixes). The per-card stops of C-05-005, 006
and 007 were skipped at the owner's request ("the rest cards in one run"); each card's "What was done" holds its output.

- Review fixes before this run (owner's review of the built cards, C-05-007 "What was done"): refused edits (`read_only`,
  `locked`, 404) leave the device and are never retried, a refused typo stays marked without retrying; `stale` compares the
  acceptance; "Sửa số cũ" labels the new reading and a saved start updates "Số cũ"; "Lấy …" syncs other tabs; the top count
  updates live; the language switch keeps the month. Two findings were not changed, with reasons in the card (`GET /readings`
  already sends `no-store`; a repeat with `start` omitted keeps the stored start, so it is the same edit).

- Checks:
  - `go vet ./...` → no output. `gofmt -l .` → no output.
  - `go test -shuffle=on -count=1 ./...` → `ok` for acceptance, internal/auth and internal/web (210 acceptance tests, none fail
    or skip).
  - `go test -race -shuffle=on -count=1 ./...` → `ok` (acceptance in 155 s).
  - The card 005 race tests (first save, save and cancel, settle, delete) 5 times each → `ok`.
  - Migration 9 on the development database (`cmd/admin migrate`, as owner): version 8 → 9; all 4 existing start readings got
    their period, none NULL; RLS on `readings` still forced. TestMigration9 covers Down and the refusal with monthly rows.
- Page review: C-05-006 had one subagent round against the C-05-002 mock-up (the worst three differences fixed; what is left
  is listed in its card). Captures at 390 px and 1024 px are in `docs/mockups/shots-readings/` and `/tmp` (not committed).
- Browser walkthrough (AC-11, AC-12): the 10 steps of C-05-007 in Chrome against the app on a test database, `window.fetch`
  wrapped to hold, drop or fail requests; all pass, log in the card. The review fixes were checked the same way.
- Real calls (development server, two landlords made with `cmd/admin create-landlord`, invented names and numbers, each with a
  building, two rooms, metered electricity and water from 12/2026, setup in 12/2026 notebook mode and two existing contracts):
  - Home: `data-readings-month="2026-12"`, "Còn 2 phòng chưa ghi đủ số tháng 12/2026." `GET /readings` → 200,
    `Cache-Control: no-store`, both rows.
  - First save `value=1.250`, `start=1100` → 200 saved v1, usage 150. The same request again → 200 saved, still v1. Same edit
    id with 1251 → 409 stale with 1250. A version-0 edit arriving late → 409 stale, 1250 kept. Start corrected to 1105 on v1 →
    200 saved v2, usage 145. `12.5` → 422 `field=value`. A month after the current one → 404.
  - Contract page: `data-start="electricity 2026-12"`, `data-start="water 2026-12"` only. Delete after a monthly reading → 409.
  - `activity_log` for landlord A: 11 entries in the run = 4 meters + 4 starts from the contracts, then 3 from the saves (first
    save, start update, monthly update); the repeat, stale and 422 wrote none.

- Attack (access and personal data):
  - A's session saves on B's contract → 404; B's 2 start readings unchanged, 0 monthly rows. A's `/readings` holds nothing of B's.
  - No session: `GET /readings` → 303 `/login`; `POST /readings` → 401 `signed_out`. Cross-site POST → 403. Admin → 404
    (TestReadingsNeedLandlord).
  - Malformed or foreign input → 404: contract `x`, an unknown contract, month `2026-13` and `2026-1`, kind `gas`,
    `/readings?month=x`, `/readings?month=2027-01` (after the range).
  - `activity_log` rows for readings and meters holding a tenant's name or phone: 0. Server log: 0 lines with a name, phone or
    landlord name. The device copy (`localStorage`, walkthrough step 9): ids, month, numbers, versions and edit ids only; empty
    after logout.

- Timing (AC-19, from C-05-002): paper [ ] · mock-up [ ] · rooms [ ] · mistakes and missed rooms [ ] · date [ ]
- Human checks (only a person can do them) · Result: [blank until the owner reports it]
  1. Her iPad's iOS version (`AbortSignal.timeout`; a timer fallback is written for older versions).
  2. On her iPad and phone, signed in on the development server: open Home → the readings line shows the month and the rooms
     left; tap "Ghi số điện nước".
  3. Type electricity and water for a room and press "Tiếp": electricity → water → next room; each box shows "Đang lưu…" then
     "Đã lưu · Dùng N".
  4. Turn on airplane mode, type a number, close the tab, turn it off, reopen → "Chưa lưu", then "Đã lưu".
  5. Type a number lower than last month → the warning and "Thay đồng hồ mới"; a number far higher → "Đúng, giữ số này" works.
  6. Sign out from Home with a number typed offline → the warning first; the second press signs out.
  7. Time her on the working screen before the pilot (Q-34) and fill in the Timing line above.

- Every AC:

| AC | Result | Evidence |
|---|---|---|
| AC-1 list | pass | TestReadingsList, TestReadingsPage; real calls (both rows, Home count) |
| AC-2 month | pass | TestReadingsMonth, TestReadingsHome; real calls (`data-month`, out of range → 404) |
| AC-3 save | pass | TestSaveReading, TestReadingsSaveRoute; real calls (1.250 saved, 12.5 → 422) |
| AC-4 warnings | pass (automated) · human check 5 pending | TestReadingWarnings, TestSaveReading (accept 119 vs 120 → 422); Chrome check of "Đúng, giữ số này" |
| AC-5 replacement | pass | TestMeterReplacementUsage, TestSaveMeterReplacement |
| AC-6 restart | pass | TestMeterRestart, TestStartCorrection, TestStartReadingPages |
| AC-7 missing month | pass | TestPreviousMissing, TestUsageProblems |
| AC-8 start typo | pass | TestStartCorrection; real calls (1100 → 1105, usage follows) |
| AC-9 retries | pass | TestSaveRetries, TestFirstSaveRace, TestReadingsSaveRetriesHTTP; real calls (repeat, same id other value, late edit) |
| AC-10 races | pass | TestSaveCancelRace, TestSaveSettleRace, TestSaveDeleteRace (5 runs each), TestCheckOrder, TestReadingTriggers |
| AC-11 browser | pass (Chrome, test database) · human checks 2–4 pending | C-05-007 walkthrough steps 1–7, 10 |
| AC-12 locks | pass | TestReadingLocked, TestReadingsLockedHTTP, TestCheckOrder; walkthrough step 8 |
| AC-13 row 6 function | pass | TestUsageProblems (12 cases), TestMeterReplacementUsage, TestMeterRestart |
| AC-14 contract page | pass | TestContractPageStartsOnly, TestStartReadingPages; real calls (starts only, delete → 409) |
| AC-15 migration | pass | TestMigration9, TestReadingTriggers; development database migrated 8 → 9 |
| AC-16 privacy and log | pass | TestReadingsNoPersonalData; real calls (log and server log clean); walkthrough step 9 |
| AC-17 isolation | pass | TestReadingsIsolation; attack above |
| AC-18 signed out, Admin, cross-site, texts | pass | TestReadingsNeedLandlord, TestEveryKeyInBothLanguages, TestPagesHaveNoHardCodedText; attack above |
| AC-19 faster than paper | open | the owner's timing (Timing line and human check 7) |
