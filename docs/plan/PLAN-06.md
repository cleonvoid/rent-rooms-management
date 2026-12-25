# PLAN-06: Bills: check, issue, adjust, void

Status: Done 2026-12-24 — PROOF approved; human checks 1–4 on her iPad and phone still to do
Spec: docs/spec/SPEC-06.md (approved 2026-12-24, revision 2)
Branch: `feat/06-bills`

## 1. Acceptance tests — written first, seen failing

Written in C-06-001 against the current code plus compiling skeletons, as C-05-001 did: a new package `internal/bills` (preview,
issue, invoice, review, ack, override, reconciliation date, void, adjust, home count) whose functions return "not implemented".
Routes don't exist (404), tables don't exist (`42P01`), skeletons refuse: every test fails for one of those reasons and no other.
**Each test function belongs to exactly one card, and only to a card that builds everything it needs.** A test that needs an
issued bill before 006 seeds it with SQL as `owner` (bill, lines, reading links), the way C-05-004 seeded readings.

- **VAT fixtures.** `vat_rates` is shared, refuses delete and truncate for every role, and `rates_test.go` asserts the migrated
  database has none (SPEC-02 AC-6). So:
  - a rolled-back test inserts its invented rate as `owner` (`SET LOCAL ROLE owner`, as `rates_test.go`), then switches to `app`;
  - every test that **commits** and needs a rate (HTTP tests, races) runs on `testdb.Throwaway(t)`, migrated and seeded as `owner`,
    and passes it as `newServer(t, opts{env: env})`. The shared test database never gets a VAT row.
  - fixtures say `TEST FIXTURE (invented)`. Tests with VAT set `opts.clock` to a fixed date (AC-17 issues December on 2027-01-03).
- **Commits.** Database tests run as `app` with `app.landlord_id` set, each refusal in its own savepoint, rolled back. **Exceptions
  that commit**, on a fresh `env.NewLandlord(t)` or a throwaway database: the races (two batches under one invoice, two sessions
  issuing, issue against a reading save, a cancel and a settle, two adjustments, adjustment and void against each other and against
  a settle, two first invoice saves), the trigger tests that need a committed bill (a late line or link in a later transaction, the
  commit-time total check), and the migration test.
- `TestMigration10` runs on `testdb.Throwaway`: migrate to 9 and seed contracts and readings (no bills: they don't exist yet), up to
  10, add a bill, down refused; remove it, down, then a reading save, a cancel and a settle still succeed on 9; up again.
- The `-run` patterns in the cards are anchored lists of the new test names.
- The move-out page's "changed since you looked" check for bills (FR-22) lives in the web handler (008), which locks the
  contract, compares the `seen_bills` it showed, then calls `rental.Settle`; `rental.Settlement` gains no field, so row 4's
  tests and the `settleOn` fixture stay as they are (decided in C-06-001).

Seen failing on 2026-12-24 (C-06-001): all 38 new tests fail, each for one of the expected reasons: table missing (`42P01`, 9
tests, in a fixture that seeds a bill), "bills: not implemented" (21), route 404 or no issue form or Home lacking its line (8).
The house fixtures run cleanly up to that point. The rest of the suite passes (`go test -skip <the list> ./...`); no throwaway
database is left; the shared test database has no VAT row.

| AC | Test (card that turns it green) | Fails now? |
|---|---|---|
| AC-1 | `TestBillPreview` (004: which contracts, lines, totals by hand, move-in rent prorated, fixed fees full, nothing written) | [x] |
| AC-2 | `TestBillProblems` (004: every reading, rule, count, comparison and room-check code from fixtures) · `TestInvoiceProblems` (005: the four invoice codes) · `TestBillsPage` (008: text and link in both languages) · `acceptance/i18n_test.go` (existing) | [x] |
| AC-3 | `TestRoomCheckPreview` (004: held; an SQL-seeded ack with the same amounts releases; changed amounts hold again; comparison held → `comparison_held`) · `TestRoomCheckAck` (006: storing an ack, crafted amounts 409) · `TestBillsPage` (008: no ack form on a held comparison) | [x] |
| AC-4 | `TestVATDateHeld` (004: preview amounts per rate, names 2027) · `TestReconciliationDate` (006: stored, logged, still held, outside the window refused) · `TestBillRoutes` (008: the 422) | [x] |
| AC-5 | `TestInvoiceMissing` (005, with an SQL-seeded bill for the no-electricity contract's "ready") · `TestIssueNoElectricity` (006: it issues) | [x] |
| AC-6 | `TestInvoiceCap` (005: seeded issued bills; equal passes, 1 đ blocks) · `TestInvoiceCapRace` (006, commit: two batches, one passes) | [x] |
| AC-7 | `TestMixedReview` (005: seeded bills; review, crafted student exclusion and foreign contract 409, covered-alone excess, stale after a seeded amount change) · `TestReviewStaleAfterVoid` (007) | [x] |
| AC-8 | `TestInvoiceCorrection` (005: stale version, correction below seeded issued charges blocks, logged) · `TestCorrectionReissue` (007: void and reissue clears the block) | [x] |
| AC-9 | `TestIssueOnce` (006: retry, two sessions, stopped batch then retry, request id on another month) · `TestVoidThenRetry` (007: the old request doesn't reissue) | [x] |
| AC-10 | `TestIssueChanged` (006: offsetting readings) · `TestIssueRaces` (006, commit: reading save, cancel, settle, both orders, no deadlock) | [x] |
| AC-11 | `TestReadingsLockedByBill` (006: start, previous, new and M−1 locked, by `readings.Save` and by `POST /readings` 409, which exists since row 5) · `TestVoidUnlocks` (007: unlocked, except a reading another live bill links) | [x] |
| AC-12 | `TestBillTriggers` (003: update, delete, a line or link inserted in a later transaction after a committed bill, a line inserted in the void's transaction, the commit-time total check, a bill on a cancelled or settled contract, deleting a rule a line uses) · `TestMigration10` (003) | [x] |
| AC-13 | `TestVoid` (007: voided, adjustments stop counting and listed, `replaces_id` on reissue) | [x] |
| AC-14 | `TestAdjustments` (007: grouped amount, retry, reused id, voided, below 0, positive, electricity reason refused) · `TestAdjustmentRaces` (007, commit: two −60.000; adjustment and void; each against a settle, both orders) · `TestBillsPage` (008: no electricity reason offered) | [x] |
| AC-15 | `TestRentOverride` (006: frozen with normal rent; refused with a live bill) | [x] |
| AC-16 | `TestContractRulesWithBills` (007: cancel, delete, settle by function and direct insert, settled contract closed, never-billed delete) · `TestMoveOutPageBills` (008: listed, stale page 409) | [x] |
| AC-17 | `TestBillsHome` (008: ready and waiting, other texts, December on 2027-01-03, total 0) · `TestBillLists` (008: Room and Contract) | [x] |
| AC-18 | `TestBillsLog` (007: one entry per change with amounts, for every logged table) · `TestBillsNoPersonalData` (008: log, snapshot, server log after the HTTP flows) | [x] |
| AC-19 | `TestBillsIsolation` (008: every route, B's ids → 404, no change) · `TestBillsNeedLandlord` (008: signed out, Admin, cross-site) · `TestLoginTableGrants`, `TestNoContextNoRows` (existing, updated in 003: all ten tables, a real row in each) | [x] |
| AC-20 | `TestInvoiceFirstSaveRace` (005, commit) | [x] |
| AC-21 | page review rounds against the approved mock-up (008), screenshots at PROOF | n/a: by eye |

## 2. Files that change

| File | New / Modify | Why |
|---|---|---|
| `acceptance/bills_test.go`, `bills_web_test.go` | New (001) | AC-1 to AC-20 (database and Go; routes and pages) |
| `acceptance/isolation_test.go` | Modify (003) | the ten tables and grants in `TestLoginTableGrants`, `TestNoContextNoRows` |
| `internal/bills/` | New: skeleton (001), body (004 to 007) | preview, problems, room check, invoice and cap, review, issue, ack, override, date, void, adjust, home count |
| `internal/db/migrations/00010_bills.sql` | New (003) | ten tables (`invoice_review_items` included), `readings` unique (landlord_id, contract_id, id), triggers, `reading_locked`, `contracts_rules` and `paper_settlements_rules` additions, grants; a Down that refuses bills and restores the migration 5 and 9 function bodies |
| `internal/billing/comparison.go`, `contracts.go` | Modify (004) | `Room.DirectSupplier`, read by `LoadRoom` (FR-11) |
| `internal/readings/readings.go`, `usage.go` | Modify (004) | `Bill` returns the reading ids it used (FR-18) |
| `internal/rental/deposits.go`, `rental.go` | Modify (007) | cancel, delete, settle with bills (FR-22); the bills-seen check is in the move-out handler (008) |
| `docs/mockups/bills.html`, `docs/mockups/app.css` | New, Modify (002) | Check and issue, Bill, void, adjust, Home line (DEC-7) |
| `internal/web/bills.go`, `templates/bills.html`, `bill.html`, `bill_void.html`, `bill_result.html` | New (008) | the routes of SPEC-06 §3 |
| `internal/web/web.go`, `session.go`, `contracts.go`, `settings.go`, `templates/home.html`, `room.html`, `contract.html`, `move_out.html` | Modify (008) | routes, Home line, bill lists, move-out page |
| `internal/web/messages/vi.json`, `en.json`, `static/app.css` | Modify (008) | every new text and reason code; styles from the mock-up |
| `docs/database.md`, `docs/domain.md`, `docs/ux.md` | Modify (003, 008) | SPEC-06 "For the PLAN" |
| `docs/roadmap/ROADMAP-01.md` | Modify (PROOF) | row 6 status |

No new dependency. No HTMX.

## 3. Cards

| Card | Job | Serves | Depends on | Model | Stops |
|---|---|---|---|---|---|
| C-06-001 | Acceptance tests on compiling skeletons, seen failing for the right reason | AC-1 … AC-20 | | strongest | no: tests and signatures |
| C-06-002 | Clickable mock-up: Check and issue (problems, ready, issued; invoice panel; review; room-check ack; override), Bill page, void confirmation, adjustment form, Home line; phone, iPad portrait and landscape, vi and en | DEC-7, AC-21, FR-13, FR-23 | | strongest (page to match) | **yes**: you review it |
| C-06-003 | Migration 10 with its test, triggers (`created_xid`, commit-time total), `reading_locked`, contract and settlement rules, grants, isolation tests, `database.md` | AC-12, AC-19, FR-18, FR-19, FR-22, FR-24 | 001 | strongest | **yes**: migration |
| C-06-004 | Preview: contracts, lines, problems, room check, VAT-date preview; `Room.DirectSupplier` and `readings.Bill` reading ids | AC-1, AC-2, AC-3, AC-4, FR-1 … FR-9, FR-13 | 003 | strongest | **yes**: money |
| C-06-005 | Invoice entry and correction, cap check, mixed review, against seeded bills | AC-2, AC-5, AC-6, AC-7, AC-8, AC-20, FR-10, FR-11, FR-12 | 004 | strongest | **yes**: money |
| C-06-006 | Issue: fingerprint, lock order, idempotency, snapshot, reading links; acks, overrides, reconciliation dates | AC-3, AC-4, AC-5, AC-6, AC-9, AC-10, AC-11, AC-15, FR-8, FR-9, FR-14 … FR-18 | 005 | strongest | **yes**: money and concurrency |
| C-06-007 | Void, adjustments, contract rules with bills, the log | AC-7, AC-8, AC-9, AC-11, AC-13, AC-14, AC-16, AC-18, FR-20, FR-21, FR-22, FR-24 | 006 | strongest | **yes**: money |
| C-06-008 | Routes and pages, Home line, Room and Contract lists, move-out page, messages, CSS, `domain.md` and `ux.md`; page review rounds against the mock-up | AC-2, AC-3, AC-4, AC-14, AC-16, AC-17, AC-18, AC-19, AC-21, FR-13, FR-23 | 002, 007 | strongest (access, page to match) | **yes**: access and a page to review |

Order: 001 → 002 and 003 (stop, reviewed together) → 004 → 005 → 006 → 007 → 008, each stopping before its commit → PROOF. 004 to
007 don't wait for the mock-up; 008 waits for the approved one. Every card but 001 stops: this row is money end to end.

Rough time for the whole build: 14–20 hours of agent time, plus the waits at seven stops.

## 4. Risks

- **Lock order, one hierarchy for every path:** building row (`FOR NO KEY UPDATE`, issue and move-out, FIX-09) → invoice row → contract rows in ascending id → bill rows, all `FOR UPDATE`; the
  readings save takes the contract `FOR SHARE` before any reading. Issue takes all three levels; void, adjust, override and ack
  take the contract, then (void, adjust) the bill; cancel, settle and delete take the contract. So void and adjust are serialized
  with a settle (DEC-6). The race tests run each pair in both orders; a deadlock fails the test.
- **"Nothing added to an issued bill" (FR-19).** Not `xmin`: it is 32-bit, belongs to the subtransaction inside a savepoint, and
  changes when the bill is voided. Instead `bills.created_xid xid8 NOT NULL DEFAULT pg_current_xact_id()`, which never changes
  and is the top-level id even inside a savepoint; a `BEFORE INSERT` trigger on `bill_lines` and `bill_readings` refuses a row
  unless its bill's `created_xid` is the current transaction's, so a void's transaction can't add one either. A deferred
  constraint trigger on `bills` checks at commit that the bill has at least one line and that the lines add up to its total.
  Card 003 proves each against a committed bill.
- **Composite key to readings.** `readings` has no unique (landlord_id, contract_id, id); migration 10 adds it, and Down drops it.
- **Down.** Migration 10 replaces `reading_locked`, `contracts_rules` and `paper_settlements_rules`; Down restores their migration 5
  and 9 bodies, and refuses while any bill exists. `TestMigration10` saves, cancels and settles after going down.
- **The batch and the request.** Each invoice group commits on its own, so a page that dies halfway leaves the first groups issued
  (SPEC-06 §4 Failure); the retry with the same request id finishes the rest.
- **December and January are held in real use** (Q-2, Q-18, Q-40). Tests prove the issue path with invented rates on throwaway
  databases; she can't issue a real electricity bill until a VAT rate migration exists. PROOF says so.
- **`log_change()` copies the whole row.** The snapshot is ids and numbers only; `TestBillsNoPersonalData` fails if a name gets in.
- **Row 4 and 5 tests.** The new rules must leave `TestReadingLocked`, the rental and move-out tests green; `rental.Settlement`
  doesn't change (§1). 003 and 007 run them.
- Rule conflicts: none. New dependency: none.

## 5. Trace check

- [x] every FR has an AC (FR-1 → AC-1, AC-16; FR-5 → AC-5; FR-6 → AC-3; FR-24 → AC-18) · every AC has a row in §1 · every AC is
  served by a card, and every test by a card that builds what it needs · every "now" edge case has an AC (input grouping → AC-8,
  AC-14; duplicates → AC-9; two at once → AC-6, AC-10, AC-14, AC-20; failure → AC-9; permissions → AC-19; lifecycle → AC-11, AC-13,
  AC-16; money → AC-6, AC-14, AC-17, AC-1; time → AC-17; no electricity fee → AC-5)

## 6. PROOF log (step 5)

Run on 2026-12-24 on `19519da` plus the two PROOF fixes below (uncommitted until the owner's OK).

- Page review: done in C-06-008, two subagent rounds against the C-06-002 mock-up; fixes and what is left are in its card.
  Captures in `/tmp/billshots` (not committed).
- Fixes found in PROOF:
  - A refused cancel on the Contract page answered 409 with no message (the cancel form had no alert; this was there since
    row 4, for deposits too). It now shows the reason, here `contract.error_bill_live`; `TestMoveOutPageBills` checks the text
    and fails without the fix.
  - A refused invoice reported `data-reason="invoice_numbers"` (a key name); the two field keys are now `bills.field_*`, so it
    reports `invalid_input`; `TestBillRoutes` checks it.
- Checks:
  - `go vet ./...` and `gofmt -l .` → no output.
  - `go test -shuffle=on -count=1 ./...` → `ok` for acceptance (251 tests, 36.5 s), internal/auth and internal/web.
  - `go test -race -shuffle=on -count=1 ./...` → `ok` (acceptance 176 s), on `19519da` before the two PROOF fixes, which touch
    a template, two message keys and tests only.
  - Migration 10 on the development database (`cmd/admin migrate`, as owner): version 9 → 10; RLS forced on `bills`,
    `adjustments`, `evn_invoices`.
- Real calls (development server, real clock 24/12/2026; two landlords made with `cmd/admin create-landlord`, invented names
  and numbers; landlord A's house seeded with SQL as owner: setup 12/2026, a building with electricity 3.500 đ/kWh, water
  18.000 đ/m³ and a 20.000 đ room fee with P1 (students) and P2 (family), and a building with only a 30.000 đ room fee with Q1):
  - Home: `data-bills-month="2026-12"`, ready 1, waiting 2 (P1 and P2 had no readings). December readings saved through
    `POST /readings` (200 saved, usage 120/10 and 150/8).
  - Check and issue: P1 3.620.000 đ and P2 3.189.000 đ (by hand: rent + kWh × 3.500 + m³ × 18.000 + 20.000) held
    `comparison_held:no_vat_rate` and `invoice_missing` (no confirmed VAT rate for the January window, Q-2/Q-40, as decided);
    Q1 ready at 2.030.000 đ. Invoice 270 kWh, 950.000 đ → 303, panel `ok`; version 0 again → 409 `stale` with 999 kept;
    `12,5`/`abc` → 422.
  - Issue → 200, one bill; the same request again → the same bill id. Adjustment −50.000 → 303, the same request again → 303,
    one row; same id with −40.000 → 409 `request_reused`; −5.000.000 → 409 `below_zero`, amount kept; reason `electricity` →
    422. Void page lists the adjustment; void → 303; again → 409 `voided`; adjust the voided bill → 409 `voided`. The old
    request again → skipped `Q1 voided`, no new bill. A new request → a new bill with `replaces_id` = the voided one.
  - Room and Contract pages link both bills. Cancel → 409 with the `bill_live` text; delete → 409. Move-out page lists the live
    bill; after an adjustment the page shown earlier → 409 "Vừa có phiếu mới…"; a fresh page with a move-out in December →
    409 `bill_live`.
  - `activity_log` for landlord A: bills 3 (two issues, one void), adjustments 2, evn_invoices 1; refused calls wrote none.
- Attack (access and personal data):
  - Landlord B's session with A's ids on every route (bill, void page, adjustment, void, invoice, review, ack, override and its
    removal, reconciliation date, issue, move-out) → 404 each; A's bills, adjustments, invoices, overrides, acks, reviews,
    dates and log rows hash the same before and after. B's `/bills` holds none of A's ids.
  - Signed out: `GET /bills` and `POST /bills/issue` → 303 `/login`. Cross-site POST with A's session → 403. Admin → 404
    (`TestBillsNeedLandlord`).
  - `/bills?month=x`, `2026-13`, `2026-11` (before setup), `2027-02` (after the range), `/bills/x`, an unknown bill → 404.
  - Tenant names, the landlord's name or phone in `activity_log` or bill snapshots: 0. Server log lines with a name or phone: 0.
- Human checks (only a person can do them) · Result: [blank until the owner reports it]
  1. On her iPad (portrait and landscape) and a 360 px phone, in Safari, both languages: Home shows the bills line; Check and issue
     lists problems first, each with its reason in plain Vietnamese and a link that goes to the fix.
  2. With text size at 200%: amounts, reasons and buttons stay readable and nothing overlaps.
  3. Enter an invoice, issue the ready bills with one tap, tap again → no second bill. Open a bill, add an adjustment, void it,
     reissue → the voided one stays visible.
  4. The Vietnamese words read naturally to her (Q-14: "phiếu tiền phòng", "chốt phiếu", "hủy phiếu", "điều chỉnh").
- Every AC:

| AC | Result | Evidence |
|---|---|---|
| AC-1 preview | pass | TestBillPreview; real calls (totals by hand) |
| AC-2 problems shown | pass | TestBillProblems, TestInvoiceProblems, TestBillsPage, i18n tests, TestEveryBillReasonHasText; real calls |
| AC-3 room check | pass | TestRoomCheckPreview, TestRoomCheckAck, TestBillsPage |
| AC-4 VAT date | pass (automated) | TestVATDateHeld, TestReconciliationDate, TestBillRoutes; the "no confirmed rate from" line has no fixture (C-06-008) |
| AC-5 invoice missing | pass | TestInvoiceMissing, TestIssueNoElectricity; real calls (P1, P2 held, Q1 issued) |
| AC-6 invoice cap | pass | TestInvoiceCap, TestInvoiceCapRace |
| AC-7 mixed review | pass | TestMixedReview, TestReviewStaleAfterVoid, TestInvoiceReviewRules |
| AC-8 invoice correction | pass | TestInvoiceCorrection, TestCorrectionReissue; real calls (stale 409) |
| AC-9 exactly once | pass | TestIssueOnce, TestIssueDoubleTap, TestVoidThenRetry; real calls (same request, old request after void) |
| AC-10 changed and races | pass | TestIssueChanged, TestIssueRaces (5 runs), race detector |
| AC-11 readings lock | pass | TestReadingsLockedByBill, TestVoidUnlocks |
| AC-12 immutability, migration | pass | TestBillTriggers, TestMigration10; development database 9 → 10 |
| AC-13 void | pass | TestVoid; real calls (void, `replaces_id`) |
| AC-14 adjustments | pass | TestAdjustments, TestAdjustmentRaces, TestBillsPage; real calls |
| AC-15 rent override | pass | TestRentOverride, TestBillRoutes |
| AC-16 contract rules | pass | TestContractRulesWithBills, TestMoveOutPageBills; real calls (cancel, delete, move-out) |
| AC-17 Home and lists | pass | TestBillsHome, TestBillLists; real calls |
| AC-18 log, no personal data | pass | TestBillsLog, TestBillsNoPersonalData; real calls (log counts, 0 names) |
| AC-19 isolation, guards | pass | TestBillsIsolation, TestBillsNeedLandlord, TestLoginTableGrants, TestNoContextNoRows; attack above |
| AC-20 first invoice save race | pass | TestInvoiceFirstSaveRace |
| AC-21 pages match the mock-up | pass (two review rounds) · human checks 1–4 pending | C-06-008 card |

- Result: every automated AC passes; the human checks 1–4 are open.
