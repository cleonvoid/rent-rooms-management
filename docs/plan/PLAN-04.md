# PLAN-04: Tenants, contracts and deposits

Status: Done 2026-12-24 — PROOF review fixes in (migrations 7 and 8, SPEC-04 revision 4); human checks on her phone and iPad still to do
Approved by the owner on 2026-12-24.
Spec: docs/spec/SPEC-04.md (approved 2026-12-24, revision 3)
Branch: `feat/04-tenants-contracts-deposits`

## 1. Acceptance tests — written first, seen failing

Written in C-04-001 against the current code plus compiling skeletons, as C-03-001 did: `internal/rental` (contracts, deposits and the
ID cipher) and the new `internal/billing` loaders return "not implemented"; `web.Config.IDKey`, `testdb.IDKey` (the fixed test key) and
`opts.idKey` exist, so every test compiles in 001. Routes don't exist (404), tables don't exist (`42P01`), skeletons refuse: every test fails for one
of those reasons and no other. **Each test function belongs to exactly one card** and turns green there.

- HTTP tests use `newServer`, `signedIn`, `adminIn`, `wantStatus` and `testdb.AssertOtherLandlord404`, with POSTs sending
  `Sec-Fetch-Site: same-origin`. Each test makes its own landlords; `activity_log` is read only for the test's landlord.
- Isolation order as PLAN-03: A's request with B's id → 404 and B unchanged, **then** the same request as B → success.
- Database and Go tests (cards 003–006) prove the rules; HTTP tests (cards 007–008) prove each route's status (409, 422), input kept,
  redirect and log user. A route's 409 or 422 is never claimed from a database test alone.
- Database tests follow PLAN-02/03: a transaction as `app` with `app.landlord_id` and `app.user_id`, each refusal in its own savepoint,
  rolled back. **Exceptions that commit**, each on a fresh `env.NewLandlord(t)`: the six concurrency tests and the cascade probe. Each
  race runs two independent transactions, lets the winner commit, then checks in a new transaction that the result still satisfies the
  rule (FR-1, FR-5, FR-7, FR-10, FR-11).
- Isolation also covers nested ids: on landlord A's own contract, B's occupant, deposit and settlement ids → 404; and A's ids that
  don't belong together (contract X's deposit under contract Y's path) → 404, nothing changed.
- Tests use a fixed test `ID_KEY`; the server under test gets it through `web.Config`.
- The no-leak test (AC-11) runs the server with a capturing `slog` handler, drives AC-2 to AC-10's flows with an invented tenant
  ("Trần Thị Thử", `0900000099`, ID `079300001234`), then searches the captured log, every `Location` header and that landlord's
  `activity_log` rows for each value and the ID's plain digits.

| AC | Test (card that turns it green) | Fails now? |
|---|---|---|
| AC-1 | `TestSetupLock` (003, database) · `TestSetupContractRace` (006, commit: a setup change and a first contract at once → either the contract uses the setup that stands, or the change is refused) · `TestSetupPage` (007) | yes: 42P01 · page lacks the setup link · not implemented (ID key) |
| AC-2 | `TestNewContract` (007, incl. the 422 cases and the overlap 422 of AC-7) · `TestNewContractRetry` (007: a lost response replayed → the original redirect, one contract, one deposit entry) · `TestContractFormInput` (007: blank or spaces-only name, ID normalization and bad format, phone with spaces and `+84`, money with dots, 0, negative and above 1.000.000.000 đ, typed input kept and the ID field cleared) | yes: `POST /setup` 404 |
| AC-3 | `TestExistingContract` (006: readings asked by the first period's rules, dates, no money rows) | yes: not implemented (ID key) |
| AC-4 | `TestOpeningDeposit` (005, database: both modes, confirm-0 semantics, wrong-contract refusals) · `TestOpeningDepositPages` (007: blank → 422 with input kept, notebook wording, crafted POSTs → 409) | yes: 42P01 · 404 |
| AC-5 | `TestDepositEntries` (005: request_id replay and mismatch, reversal rules; real `UPDATE` and `DELETE` attempts on `deposit_entries` and `paper_settlements` as `app` and as `owner` → refused) · `TestReversalRace` and `TestSettleReversalRace` (005, commit) · `TestDepositPages` (007: each 409 and 422 of the deposit routes) · `TestLoginTableGrants` (003, updated: no `UPDATE` or `DELETE` on `deposit_entries`, `paper_settlements`, `readings`) | yes: 42P01 · 404 |
| AC-6 | `TestStartReadings` (006: per-person water, room's own metered rule, cross-room meter FK, no direct delete) | yes: not implemented |
| AC-7 | `TestContractOverlap` (003, database) · `TestNewContractRace` (006, commit) · `TestArchiveContractRace` (006, commit: archiving and letting one room at once → never an archived room with a live contract) · `TestFutureContract` (007: vacant today, shown as coming, can't archive) | yes: 42P01 · not implemented · 404 |
| AC-8 | `TestContractChanges` (006: rent day 1, counts into `billing.Count`, representative handover, dates inside the contract, lease extension into `billing.Room`) · `TestContractChangePages` (007: `POST …/rent`, `/vehicles`, `/evn`, `/occupants`, `/occupants/{oid}/end`, `/representative`: parsing, 422 with input kept, redirect) | yes: not implemented · 404 |
| AC-9 | `TestPaperSettlement` (005, database: confirmation fingerprint, undo rules, cancel/settle exclusion) · `TestArchiveUndoRace` (005, commit: undoing a settlement and archiving the room at once → never an archived room with a live contract) · `TestMoveOutPages` (007: confirmation lines, stale 409 re-shown, undo 409s) | yes: 42P01 · 404 |
| AC-10 | `TestContractCascadeProbe` (003, commit: the cascade works for `app` under RLS; a direct reading delete is refused; kept as a regression test) · `TestContractDeleteCancel` (005: refusals) · `TestRoomLifecycleWithContracts` (007: archive and let refusals, SPEC-03 routes' new 409s) | yes: 42P01 · 404 |
| AC-11 | `TestIDNumberCipher` (004: round trip, AAD swap fails, wrong key, version byte, normalize, mask) · `TestServerNeedsIDKey` (004) · `TestTenantPage` (008: mask, reveal with `no-store`, wrong key "can't be read", B → 404) · `TestNoPersonalDataLeaks` (008) | yes: not implemented · the server starts without `ID_KEY` · 404 |
| AC-12 | `TestContractTablesLogged` (003: one entry per change, none on refusal or rollback, `tenants` has no log trigger, `testdb.Solo` still runs with `deposit_entries` and `paper_settlements` rows) · `TestContractsLogged` (007: after the HTTP flows, one entry per change with the signed-in user) | yes: 42P01 · 404 |
| AC-13 | `TestContractsIsolation` (007, incl. nested and mismatched ids) · `TestTenantsIsolation` (008) · `TestNoContextNoRows` and `TestEveryLandlordTableHasForcedPolicy` (existing, extended in 003) | yes: 404 |
| AC-14 | `TestContractsNeedLandlord` (007) · `TestTenantsNeedLandlord` (008) · `acceptance/i18n_test.go` (existing) · screenshots at PROOF | yes: 404 (i18n passes, no new template yet) |
| §4 Failure | `TestContractsDatabaseDown` (007), as `TestSettingsDatabaseDown` | yes: 404 |

## 2. Files that change

| File | New / Modify | Why |
|---|---|---|
| `acceptance/contracts_test.go` | New (001) | HTTP tests for contracts, setup, move-out, room lifecycle |
| `acceptance/rental_test.go` | New (001) | database tests: setup lock, overlap, deposits, settlements, readings, changes, races, cascade |
| `acceptance/tenants_test.go` | New (001) | tenant pages, reveal, no-leak test |
| `acceptance/isolation_test.go` | Modify (003) | `TestLoginTableGrants`, `TestNoContextNoRows` list the new tables and column grants |
| `acceptance/helpers_test.go` | Modify (001) | `opts.idKey` → `web.Config.IDKey`, default `testdb.IDKey`; a capturing log handler for the no-leak test |
| `internal/testdb/testdb.go` | Modify (001) | `IDKey`, the fixed test key |
| `docs/mockups/contracts.html` | New (002) | setup, New contract (new and existing), Room with contract, Contract, move-out confirmation, Tenant (DEC-4) |
| `internal/db/migrations/00005_contracts.sql` | New (003) | 11 tables, checks, exclusions, triggers, cascade, grants |
| `internal/rental/idnumber.go` | New: skeleton (001), body (004) | AES-256-GCM seal and open with version byte and AAD, normalize, mask (DEC-1, DEC-2) |
| `internal/rental/deposits.go` | New: skeleton (001), body (005) | deposit entries, confirm-0, settlement and undo, cancel, delete, under the contract lock |
| `internal/rental/contracts.go` | New: skeleton (001), body (006) | setup, create (existing or new, readings by `billing.LoadRules`, request_id), dated changes |
| `internal/billing/contracts.go` | New: skeleton (001), body (006) | load a contract's `[]Count` (people, vehicles) and `Room` for a period, for row 6 |
| `internal/web/contracts.go` | New (007) | setup, New contract, Contract, move-out routes and pages |
| `internal/web/tenants.go` | New (008) | tenant page, edit, delete, reveal |
| `internal/web/settings.go` | Modify (007) | room page shows the contract; archive and delete gain FR-7's 409s; status `Đang thuê` |
| `internal/web/web.go`, `cmd/server/main.go` | Modify (001 field, 004, 007, 008) | `IDKey` in `Config` (the server refuses to start without a valid `ID_KEY`); register routes |
| `internal/web/session.go` | Modify (007) | Home shows "Start here" until setup is done |
| `server.env.example` | Modify (004) | `ID_KEY` with how to make one |
| `internal/web/templates/` | New: `setup.html`, `contract_new.html`, `contract.html`, `move_out.html`, `tenant.html`; Modify: `room.html`, `building.html`, `home.html` | screens |
| `internal/web/messages/vi.json`, `en.json` | Modify | every new text |
| `internal/web/static/app.css` | Modify | from the approved mock-up |
| `docs/database.md`, `docs/ux.md` | Modify (003, 007) | as SPEC-04 §8 |
| `AGENTS.md` | Modify (004) | one line: `server.env` holds `ID_KEY`; keep its own safe copy |
| `docs/roadmap/ROADMAP-01.md` | Modify (PROOF) | row 4 status |

No new dependency. No HTMX in this row.

## 3. Cards

Every card from 002 on stops before its commit: each touches a page to review, a migration, personal data, money or
access (WORKFLOW §4). 002, 003 and 004 come right after 001, so you can review them together.

**Archive eligibility lives in the database** (003): a `BEFORE UPDATE OF archived_at` trigger on `rooms` refuses archiving while a
contract that isn't cancelled hasn't ended. Archiving holds the room row lock; creating a contract (006) and undoing a settlement (005)
lock the room `FOR SHARE` and refuse an archived room. So the races are closed by 003 and tested where the locking code is written; 007
only maps the trigger's refusal to a 409.

| Card | Job | Serves | Depends on | Model | Stops |
|---|---|---|---|---|---|
| C-04-001 | Acceptance tests from the SPEC on compiling skeletons and test config, seen failing for the right reason | AC-1 … AC-14 | | strongest | no: tests and signatures only |
| C-04-002 | HTML mock-up of the six pages (iPad portrait/landscape, 360 px phone, vi and en), incl. refused forms and "kept in the notebook" | DEC-4, FR-2, FR-4, FR-7, FR-11, FR-13 | | strongest (page to match) | **yes**: DEC-4, you review it |
| C-04-003 | Migration 5: tables, checks, exclusions (contracts with `WHERE cancelled_at IS NULL`), setup lock, deposit and settlement triggers, `ON DELETE CASCADE` with the start-only reading trigger, log triggers (none on `tenants`), insert-only triggers, column grants, the archive-eligibility trigger on `rooms`. **First:** the cascade probe. Grants tests, `database.md` | AC-1, AC-5, AC-7, AC-10, AC-12, AC-13, FR-1, FR-5, FR-10, FR-12, FR-14, FR-16, DEC-3, DEC-5 | 001 | strongest | **yes**: migration, money, personal data. If the probe fails, stop at once with the fallback (SPEC §8) |
| C-04-004 | ID number cipher and normalization, `ID_KEY` in config (refuse to start without a valid one), `server.env.example`, `AGENTS.md` line | AC-11, FR-13, DEC-1 | 001 | strongest | **yes**: personal data, security |
| C-04-005 | `internal/rental` deposits: opening, received, reversal, confirm-0, request_id replay and mismatch, settlement with the amounts fingerprint, undo (also locks the room `FOR SHARE` and refuses an archived room), cancel, delete, all under the contract's `FOR UPDATE`; race tests incl. `TestArchiveUndoRace` | AC-4, AC-5, AC-9, AC-10, FR-4, FR-5, FR-11, FR-12 | 003 | strongest | **yes**: money and concurrency |
| C-04-006 | `internal/rental` contracts: setup, create (locks the setup and room rows `FOR SHARE` and checks them; existing/new; readings via `LoadRules` in the right month; meters; tenants with sealed ID numbers; request_id), dated changes with same-day handover; `internal/billing` loaders for `Count` and `Room`; the setup and archive races | AC-1, AC-3, AC-6, AC-7, AC-8, FR-1, FR-2, FR-3, FR-6, FR-7, FR-8, FR-9, FR-10 | 003, 004, 005 | strongest | **yes**: personal data (tenant rows) and concurrency; also if a billing function's behaviour must change |
| C-04-007 | Pages and routes: setup, New contract (tenant picker, existing-rental fields), Room with contract, Contract with change forms, deposit forms, move-out confirmation and undo; SPEC-03 room routes' new 409s; Home "Start here"; messages | AC-1, AC-2, AC-4, AC-5, AC-7, AC-8, AC-9, AC-10, AC-12, AC-13, AC-14, FR-1, FR-2, FR-7, FR-17 | 002, 006 | strongest (access, page to match) | **yes**: personal data and money routes |
| C-04-008 | Tenant page, edit, delete, reveal (`POST`, `no-store`); the no-leak test over the whole flow | AC-11, AC-13, AC-14, FR-13, FR-15, DEC-2 | 007 | strongest | **yes**: personal data |

Order: 001 → 002, 003, 004 (stop; reviewed together) → 005 → 006 → 007 → 008, each stopping before its commit → PROOF (review rounds
against the mock-up, full checks, attack calls). Each stop shows the card's real test output and the diff.

Rough time for the whole build: 12–16 hours of agent time, plus the waits at seven stops.

## 4. Risks

- **Cascade under `app`.** Referential actions may need privileges or RLS visibility that `app` lacks on `readings`. C-04-003 proves it
  before anything else; the fallback (a `SECURITY DEFINER` delete function) comes back to you before it is built.
- **Races that a foreign key doesn't serialize.** A new contract's foreign key takes `FOR KEY SHARE` on the room, which doesn't
  conflict with archiving (`FOR NO KEY UPDATE`). So creating a contract and undoing a settlement lock the room (and, for a contract, the
  setup row) `FOR SHARE` and check them; archiving and a setup change take their row lock and their trigger checks contracts.
  `TestArchiveContractRace`, `TestArchiveUndoRace` and `TestSetupContractRace` prove it.
- **Personal data in the log by accident.** `log_change()` writes whole rows. Only tables without names, phones or ID numbers get it,
  `tenants` never; a schema test checks the trigger list, and the no-leak test searches the log.
- **ID key handling.** Losing `ID_KEY` loses the ID numbers. It stays out of the database and its backup; row 8's runbook needs its own
  safe copy. Tests use a fixed key that never appears in `server.env.example`.
- **Truncate in tests.** Insert-only triggers on `deposit_entries` and `paper_settlements` refuse `UPDATE` and `DELETE` but not
  `TRUNCATE`, so `testdb.Solo` keeps working; a test checks it.
- **Error codes.** Exclusion `23P01`, foreign key `23503`, unique `23505`, check `23514`, triggers a named `P0001` message; each maps to
  422 or 409 with her input kept (the ID field is cleared, SPEC §3), anything else to the error page.
- **The longest form so far.** New contract has tenants, terms, EVN facts, readings and a deposit. If the approved mock-up shows it is
  too long for one screen, the change goes back to you, not into the build.
- **Date input.** `<input type="date">` in Safari on her iPad is a human check; the server also accepts `DD/MM/YYYY`.
- **`billing.Room` has no supplier-contract field.** Row 6 needs it for the invoice cap; this row stores it and leaves `billing.Room`
  unchanged (C-04-006 stops if it must change).
- Rule conflicts: none. New dependency: none.

## 5. Trace check

- [x] every FR has an AC (FR-15 → AC-11, FR-17 → AC-14) · every AC has a row in §1 · every AC is served by a card · every "now" edge case
  has an AC (input → `TestContractFormInput`; double tap → `TestNewContractRetry`, `TestDepositEntries`; two at once →
  `TestNewContractRace`, `TestReversalRace`, `TestSettleReversalRace`, `TestSetupContractRace`, `TestArchiveContractRace`,
  `TestArchiveUndoRace`; database
  down → `TestContractsDatabaseDown`; ID key → `TestServerNeedsIDKey`, `TestTenantPage`)

## 6. PROOF log (step 5)

First run on 2026-12-24 at commit `7772daa`. The PROOF review then found five issues; all are fixed (below), the fifth the way
the owner chose (a withdraw button). The checks, the live withdraw calls and the withdraw attack ran again after the fixes.

- PROOF review fixes:
  - Add occupant retries by a `request_id` (migration 7: `contract_occupants.request_id`, unique per landlord), never by name
    or phone. Two different people with the same name are two occupants.
  - A picked tenant is locked (`FOR NO KEY UPDATE`) before the "already in a contract that day" check, so two contracts can't
    take the same person at once (TestPickTenantRace; without the lock both won on 5 runs out of 5).
  - The same undo again → 409 (SPEC-04 §4). The card 001 expectation in TestPaperSettlement changed to match.
  - Another landlord's tenant, picked or named as representative → 404, not 422 (AC-13).
  - Polish: the read-only setup shows the month as 01/2027; the tenant form check uses the form it shows.
  - A change not yet in force can be withdrawn ("Bỏ thay đổi từ …", `POST /contracts/{id}/withdraw`, SPEC-04 revision 4 FR-8):
    the scheduled row is deleted and the earlier row is open again. Migration 8 lets the end-once trigger clear a `valid_to` only
    when that date is still in the future and no later row exists (TestWithdrawEndRule). Only the latest change can be withdrawn;
    an earlier one → 409. A move-out before a scheduled change is still refused, with a message pointing to the withdraw button.
  - Test fixture (row 1 code): `testdb.NewLandlord` retries with a new number when a random phone already exists in the shared
    test database (one full run failed on `phone_exists`).

- Checks:
  - `go vet ./...` → no output.
  - `gofmt -l .` → no output.
  - `go test -shuffle=on -count=1 ./...` → `ok` for acceptance, internal/auth and internal/web (180 acceptance tests pass, none fail
    or skip).
  - `go test -race -shuffle=on -count=1 ./...` → `ok` (acceptance in 143 s).
  - Migrations 7 and 8: down and up run in rolled-back transactions on the test database; the dev database is at version 8.
- Page reviews: C-04-007 had two subagent rounds against the mock-up plus the owner's review (all findings fixed). C-04-008 matched
  the mock-up and got the owner's three polish fixes. Live captures at 360×680, 768×1024 and 1024×768 are in `screenshots/c07-*` and
  `c08-*` (ignored by git).
- Real calls (dev server, landlord A, and a second landlord B created with an invented name and number):
  - Setup, New contract (existing and new), deposits and their reversal, a rent change, move-out and undo, all through the forms.
  - Reveal: `200`, `Cache-Control: no-store`, no `Location`.
  - Withdraw (landlord B): rent change scheduled for 05/2027 → the button shows; A's session on it → 404; B withdraws → 303, the
    first rent row is open again; the same withdraw again → 409 "Không có thay đổi nào từ ngày đó."

- Attack (personal data and access):
  - A's session on B's room, contract, move-out page and tenant, and on every new POST route with B's ids (16 routes) → all 404,
    nothing of B's in the body, B's rows unchanged (checksum), 0 activity_log rows added.
  - A's own contract with B's occupant id or deposit-entry id → 404. B's tenant as representative, as an added occupant, or picked
    in New contract → 422 at first run; now 404 (TestContractPageReview), no row added.
  - No session → 303 /login (GET and the reveal POST). Cross-site POST (cancel, reveal) → 403.
  - Malformed id → 404; unknown id → 404.
  - Stored ID numbers: 2 sealed, plaintext found inside none. Server log: 0 lines with a tenant's name, phone or ID number.
- Human checks (only a person in a browser can do them): see the checklist below · ACs: AC-2, AC-4, AC-9, AC-11, AC-14 · Result:
  [blank until the owner reports it]
- Every AC:

| AC | Result | Evidence |
|---|---|---|
| AC-1 setup | pass | TestSetupPage, TestSetupLock, TestSetupContractRace; TestContractPageReview (a refused setup shows what is stored) |
| AC-2 new contract | pass (automated) · human check pending | TestNewContract, TestNewContractRetry, TestContractFormInput; live: P101 let with two tenants |
| AC-3 existing contract | pass | TestExistingContract, TestOpeningDepositPages |
| AC-4 opening deposit | pass (automated) · human check pending | TestOpeningDeposit, TestOpeningDepositPages, TestDepositEntries, TestContractIntegrity; TestContractPageReview (notebook and reversed opening never read 0 đ) |
| AC-5 deposits | pass | TestDepositEntries, TestDepositPages, TestReversalRace, TestSettleReversalRace, TestContractIntegrity, TestLoginTableGrants |
| AC-6 readings | pass | TestStartReadings |
| AC-7 overlap | pass | TestContractOverlap, TestFutureContract, TestNewContractRace, TestArchiveContractRace, TestRoomLifecycleWithContracts |
| AC-8 changes | pass | TestContractChanges, TestContractChangePages, TestPickTenantRace, TestWithdrawEndRule; TestContractPageReview (Add occupant retry by request_id, same-name people kept apart, move-out before a scheduled change refused, withdraw of rent and occupants then move-out, a change in force → 409); live withdraw above |
| AC-9 move-out | pass (automated) · human check pending | TestMoveOutPages, TestPaperSettlement (the same undo again → 409), TestArchiveUndoRace, TestSettleReversalRace |
| AC-10 mistakes | pass | TestContractDeleteCancel, TestContractCascadeProbe, TestRoomLifecycleWithContracts; TestContractPageReview (no delete after an undone move-out) |
| AC-11 personal data | pass (automated) · human check pending | TestIDNumberCipher, TestServerNeedsIDKey, TestTenantPage, TestNoPersonalDataLeaks; live reveal headers, ciphertext and log search |
| AC-12 log | pass | TestContractTablesLogged, TestContractsLogged, TestContractIntegrity |
| AC-13 isolation | pass | TestContractsIsolation, TestTenantsIsolation, TestNoContextNoRows, TestEveryLandlordTableHasForcedPolicy; TestContractPageReview (foreign tenant → 404); live attack above |
| AC-14 access and texts | pass (automated) · human check pending | TestContractsNeedLandlord, TestTenantsNeedLandlord, TestContractsDatabaseDown, TestEveryKeyInBothLanguages, TestPagesHaveNoHardCodedText; live 303 and 403 |

- Result: every AC passes its automated checks; the human checks are pending.

### Human checklist

Use two test landlords (`create-landlord`, invented names and numbers): setup locks once a room is let, so one is set to "Nhập vào
ứng dụng" and the other to "Để trong sổ".

1. On the phone, landlord 1: Home → "Bắt đầu" → choose the month and "Nhập vào ứng dụng" → save. You should see the setup become
   read-only, showing the month as 01/2027, once a room is let.
2. Let an empty room with two people, rent 3.000.000 đ, 1 vehicle and a deposit of 3.000.000 đ. You should see "Đang thuê" on the
   building list with the representative and rent, and the room card with the tenants, readings and "Tiền cọc đang giữ: 3.000.000 đ".
3. Let a room with a move-in before the first app month. You should see the old-deposit box and "Số cuối cùng đã tính tiền trong
   sổ…". With landlord 2 (notebook) you should see no amount for the old deposit anywhere, only "trong sổ".
4. Type a wrong ID number (e.g. 12). You should see the form come back with everything kept, the ID box empty and a hint to type it again.
5. On a tenant: "Xem số đầy đủ". You should see the full number once. Go back to the contract and open the tenant again: it is masked.
   (A browser reload sends the "Show" request again, so it shows the number again; that is expected.)
6. Move out with the date, then "Hoàn tác trả phòng". You should see the three lines on the confirmation, the room become "Trống",
   then "Đang thuê" again after the undo. Tapping undo a second time says it was already undone.
7. On a contract, change the rent from next month. You should see "Bỏ thay đổi từ …" under the new rent; tap it and the old rent
   has no end date again.
8. On her iPad in Safari: the date boxes (move-in, move-out, deposit date) open a date picker and save the date you picked.
9. Switch to English on each page. You should see no Vietnamese left except names.
