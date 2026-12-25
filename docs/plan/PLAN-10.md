# PLAN-10: Move-out settlement

Status: Done 2026-12-25 — PROOF approved; human checks 1–2 still to do
Approved by the owner on 2026-12-25 (revision 2): §0 as recommended, SPEC-10 revision 3, DEC-6 (a).
Spec: docs/spec/SPEC-10.md (approved 2026-12-25, revision 2; revision 3 asked here)
Branch: `feat/10-move-out`

## 0. What this PLAN asks you to approve

- **SPEC-10 revision 3** (its §9 lists C1–C5):
  - C1: deductions are stored on `move_outs` for the replay check.
  - C2: the move-out's deposit application names the move-out.
  - C3: DEC-6 on amounts above the 1,000,000,000 cap. Recommended: (a) keep the cap per entry. The move-out applies at most
    that much, the rest goes through the apply form, and refunds and credit returns above it take several entries.
  - C4: a credit return is cash or transfer, by a CHECK.
  - C5: Move out waits for unsaved readings.
- **Retiring the paper move-out page changes old tests** (FR-17). About 12 web tests in `contracts_test.go`, `bills_web_test.go`,
  `payments_web_test.go` and `tenants_test.go` use `GET/POST /contracts/{id}/move-out` (the paper page) to make a paper-settled
  contract. The new move-out takes that route. C-10-007 changes them as follows:
  - tests that only need a paper-settled contract call a helper that runs `rental.Settle` directly, which stays as it is;
  - tests of the paper confirmation page itself (SPEC-04 FR-11's stale-amount guard on that page, `contracts_test.go` around
    355–415 and 593–615) are removed with the page. The database rules they lean on stay covered by `rental_test.go`.
  - the routes tests (`contracts_test.go` 474–541) point at the new move-out route.

  Recommended: yes. The alternative is keeping the paper page under another path, which FR-17 rules out.
- **A new package `internal/moveouts`** holds the move-out transaction, the undo, the refund and the credit return. It calls `bills`
  (calculate, insert, a lower-level void), `payments` (apply, reverse) and `readings`. Nothing imports `moveouts` but `web`, so there
  is no import cycle:
  - `bills.Void` refuses a settlement bill and a monthly bill of a moved-out contract;
  - `moveouts.VoidSettlement(ctx, tx, billID, reason, requestID)` voids a settlement and undoes its move-out;
  - `POST /bills/{id}/void` picks one of the two by the bill's type.

## 1. Acceptance tests: written first, seen failing

Written in C-10-001 against compiling skeletons, as C-07-001 and C-09-001 did:
- `internal/moveouts` with `Preview`, `MoveOut`, `Undo`, `Refund`, `ReverseRefund`, `ReturnCredit`, `ReverseCreditReturn`, each
  returning "not implemented".
- The new reason constants and their texts are missing (the i18n test fails on them).

Expected reasons to fail: `42P01` (`move_outs`), `42703` (`kind`, `method` on deposit entries), a check violation on
`type = 'settlement'` or `'refunded'`, "not implemented", a 404 route or missing page text. Each test function belongs to one card.

- **Fixtures:** row 6's `seedBill` and `issueOnPage`, row 7's payment and deposit helpers, row 4's contract helpers; a clock fixed
  in the test (`today` passed in, as rows 6 and 7 do). Races commit on a fresh `env.NewLandlord(t)`.
- **Hand arithmetic** for AC-1 is written in the test as constants with the sum beside them (3,100,000 × 15 / 31 = 1,500,000).

Seen failing on 2026-12-25 (C-10-001): all 32 new test functions fail, each for an expected reason, and none for another:
- 3 on the missing table (`42P01` for `move_outs`: `TestMigration13`, `TestMovedOutRules`, `TestPaperThenMoveOutRules`);
- 24 on `moveouts: not implemented` (38 occurrences, subtests included);
- 5 HTTP tests on missing page text or the old paper page (`page lacks "data-settlement-total=…"`, `no name="date" value`,
  `status 200, want 303`).

`go test -count=1 -skip '<the 32>' ./...` → acceptance ok (40.2 s), cmd/server, internal/auth, internal/vietqr, internal/web ok.
Two tests were added while writing them, both on C-10-005: `TestMoveOutOnceConcurrent` (AC-8's two sessions, split from
`TestMoveOutOnce` so it commits) and `TestBillsAfterMoveOut` (FR-12: `bills.Void` and `bills.Adjust` refusals).

| AC | Test (card that turns it green) |
|---|---|
| AC-1 | `TestSettlementLines` (004: 16 January, rent, usage, full fees, override, meter replacement) · `TestMoveOutFreesRoom` (005) |
| AC-2 | `TestSettlementDay1` (004: no bill, deduction only, `months_unbilled`) |
| AC-3 | `TestMoveOutDeposit` (005: apply min, capped by DEC-6) · `TestRefund` (006: refund, 1 đ above, two concurrent, refund racing an apply) |
| AC-4 | `TestCreditReturn` (006) |
| AC-5 | `TestNotebookMoveOutPreview` (004) · `TestNotebookMoveOutStored` (005) |
| AC-6 | `TestSettlementElectricityUnchecked` (004: reasons and box) · `TestLaterInvoiceCountsSettlement` (005) |
| AC-7 | `TestSettlementInvoiceEnteredPreview` (004: covered excess blocks, mixed → "Not checked") · `TestSettlementInvoiceEnteredReview` (005: the review lists it) |
| AC-8 | `TestMoveOutOnceConcurrent` (005) · `TestMoveOutOnce` (005: retry, concurrent, other input incl. a deduction → 409, a reading saved after the page → 409, a late retry after an undo → the old result and no new move-out, void retried) · `TestMoveOutRollback` (005: a temporary failing trigger on `deposit_entries` in a throwaway database → no `move_outs`, bill or `moved_out_on`) · `TestMoveOutRaces` (005: against a payment, a monthly issue, a reading save and the first invoice save; no deadlock) |
| AC-9 | `TestMoveOutDate` (005) |
| AC-10 | `TestUndoMoveOut` (005) · `TestReissueMonthlyAfterUndo` (005: a settlement voided, then the month issued as a monthly bill; replacement lookup by type) |
| AC-11 | `TestMovedOutRules` (002: direct SQL as `app`) · `TestBillsAfterMoveOut` (005) · `TestMovedOutGo` (006: `rental` and `readings` calls on a moved-out contract → their refusal reasons, never a raw database error) · `TestMovedOutAllowed` (006: payment, Who owes with representative, payment reversal guard, no negative paid) · `TestMovedOutRoutes` (007: 409 not 503, monthly bill shows no void or adjustment form) |
| AC-12 | `TestPaperThenMoveOutRules` (002: direct inserts) · `TestPaperThenMoveOutPage` (007: no paper settle offered; an existing paper settlement shows and undoes as before) |
| AC-13 | `TestMigration13` (002) · `TestMoveOutLog` (005) · `TestRefundLog` (006) · `TestMoveOutNoPersonalData` (007: server log) |
| AC-14 | `acceptance/i18n_test.go` (existing; deduction labels on the landlord and public bill) |
| AC-15 | `TestMoveOutIsolation`, `TestMoveOutNeedLandlord` (007) · `TestNoContextNoRows`, `TestLoginTableGrants` (existing, updated in 002) |
| AC-16 | Page review in C-10-007 against the C-10-003 mock-up; human checks §6 |

## 2. Files that change

| File | New / Modify | Why |
|---|---|---|
| `acceptance/moveout_test.go`, `moveout_web_test.go` | New (001) | AC-1 to AC-15 |
| `internal/moveouts/` | New: skeleton (001), body (005, 006) | FR-8 to FR-16 |
| `internal/db/migrations/00013_move_outs.sql` | New (002) | §3 Data: `move_outs`, `contract_moved_out()`, the `moved_out_on` check, bill type and rules, deduction codes, `refunded` and `method`, payments `kind` and the reversal guard, `deposit_held`, the dated-terms, readings, contract and adjustment triggers; Down refused while row 10 data exists |
| `acceptance/isolation_test.go`, `rules_test.go` | Modify (002) | `move_outs` in the grant and no-context tests |
| `docs/database.md` | Modify (002) | the tables as built |
| `docs/mockups/move-out.html`, `app.css` | New, Modify (003) | DEC-4 |
| `internal/bills/preview.go`, `bills.go`, `issue.go`, `void.go`, `invoice.go` | Modify (004, 005) | settlement mode of `calculate` (period to D, deductions, relaxed electricity, new problems); insert with type; the replacement lookup restricted to monthly bills; `Void` refuses a settlement and a moved-out contract's monthly bill |
| `internal/readings/usage.go`, `readings.go`, `save.go` | Modify (005) | `contract_moved_out` beside `contract_settled`: a clean `settled` refusal and read-only cells |
| `internal/rental/deposits.go`, `contracts.go` | Modify (006) | deposits, dated changes, withdraw, cancel, delete refuse a moved-out contract with their reasons; `LoadDeposit` shows refunds and `method` |
| `internal/billing/reasons.go` | Modify (004) | deduction codes |
| `internal/payments/payments.go` | Modify (006) | `kind`, `netPaid` by kind, reversal guard, `Load` clamp, `Owes` representative day |
| `internal/web/contracts.go`, `bills.go`, `payments.go`, `web.go`, `templates/move_out.html`, `contract.html`, `room.html`, `bill.html`, `bills.html`, `bill_void.html`, `messages/vi.json`, `en.json`, `static/app.css`, `static/readings.js` (only if needed) | Modify / New (007) | routes of §3; moved-out state; refund and credit forms; `billView` gains type and moved-out; deduction labels in `bill-lines`; request id on the settlement void form; representative on the earlier of today and D − 1 (`contracts.go` 265, 737); Move out disabled while a reading is unsaved |
| `acceptance/contracts_test.go`, `bills_web_test.go`, `payments_web_test.go`, `tenants_test.go` | Modify (007) | §0: paper page retired |
| `docs/domain.md`, `docs/ux.md` | Modify (007) | §6, §8; Move-out as built |
| `docs/roadmap/ROADMAP-01.md`, `AGENTS.md` | Modify (PROOF) | row 10 status |

No new dependency. `readings.js` is reused on the move-out page without changes, if its cell markup can be shared; if not, C-10-007
says so.

## 3. Cards

| Card | Job | Serves | Depends on | Model | Stops |
|---|---|---|---|---|---|
| C-10-001 | Acceptance tests on compiling skeletons, seen failing for the right reason | AC-1 … AC-15 | | strongest | no: tests and signatures |
| C-10-002 | Migration 13 with `TestMigration13` and the direct-SQL rule tests; grants; `database.md` | AC-11, AC-12, AC-13, AC-15, FR-11, FR-12, FR-13, FR-14, FR-16, FR-17 | 001 | strongest | **yes**: migration and money rules |
| C-10-003 | Mock-up with invented data: move-out page (mid-month with refund, with debt left, day 1 with deduction only, notebook, electricity not checked, a problem), moved-out contract (refund form, credit form, undo); 360 px, iPad portrait and landscape, vi and en | FR-2 … FR-6, FR-12 … FR-15 | | strongest (page to match) | **yes**: you review it, together with 002 |
| C-10-004 | Settlement calculation: `calculate` for a settlement (period to D, full fees, override, replacement, deductions), the three new problems, the relaxed electricity reasons, DEC-5 | AC-1, AC-2, AC-5, AC-6, AC-7, FR-1 … FR-7 | 002 | strongest | **yes**: money calculation |
| C-10-005 | The move-out transaction and undo: lock order, fingerprint, `move_outs`, settlement insert, deposit application, request-id replay; `VoidSettlement`; the replacement lookup by type; readings refuse a moved-out contract cleanly; later invoice and review count it | AC-1, AC-3, AC-5 … AC-10, AC-13, FR-7 … FR-11, FR-15, FR-16 | 004 | strongest | **yes**: money and concurrency |
| C-10-006 | Refund and credit return with reversals; payments `kind`, `netPaid`, reversal guard, `Load` clamp, Who owes for a moved-out contract; `rental` refuses a moved-out contract with its reasons | AC-3, AC-4, AC-11, AC-13, FR-12 … FR-14 | 005 | strongest | **yes**: money |
| C-10-007 | Routes and pages: move-out page, moved-out contract and room, refund, credit and undo forms, settlement bill void form, paper page retired (§0), texts, CSS, docs; page review rounds against the approved mock-up | AC-11, AC-12, AC-13, AC-14, AC-15, AC-16, FR-3, FR-12, FR-15, FR-17, FR-19 | 003, 006 | strongest (access, page to match) | **yes**: access and a page to review |

Order: 001 → 002 and 003 (reviewed together) → 004 → 005 → 006 → 007, each stopping before its commit → PROOF. 003 is drawn while
002 waits for you.

Rough time: 12–16 hours of agent time, plus the waits at six stops.

## 4. Risks

- **Two kinds of "closed" contract.** `contract_settled` (paper) freezes everything; `contract_moved_out` freezes only some things.
  Every trigger and query that checks `contract_settled` today gets a deliberate decision in C-10-002, listed in its card. The
  rules test (AC-11) tries each refused write directly as `app`.
- **The deferred `moved_out_on` check** (migration 5's `shortcut:`) is replaced. Paper settlements must keep passing: their tests run
  in 002.
- **Lock order.** The move-out takes the invoice row (when there is electricity), then the contract, then the bill, as PLAN-06 §4.
  Refund, credit return, apply and undo take the contract first. The races in AC-3 and AC-8 fail on a deadlock.
- **The cap check already counts a settlement** (checked 2026-12-25: `bills.counted` reads every live bill of the building and month,
  whatever its type). But `covered()` reads the EVN facts on the month's last day, which is after D for a settlement. The facts rows
  stay open after a move-out (FR-12), so the answer is the same; C-10-004 tests it, and uses D − 1 if not.
- **No invoice row to lock.** A settlement issued "not checked" can race the building's first invoice save. Either order leaves a
  valid state: if the invoice commits first, the move-out sees it and runs the cap check (DEC-5). If the settlement commits first, the
  invoice counts it as an issued charge, and further issuing under it is blocked when there is an excess (FR-7). `TestMoveOutRaces`
  runs both orders. A third step, an issue under that invoice before the settlement commits, needs the building lock (FIX-09).
- **Old migration tests.** `TestMigration10` to `12` insert payments with raw SQL (`insertPayment`) on older schema versions. `kind`
  has a default and no helper reads it there; 002 reruns them.
- **The balance formula changes** (payments `kind`). `Load` and `Owes` share `netPaid`. Row 7's payment tests run again in 006.
- **Retiring the paper page** touches old acceptance tests (§0). Each removed test is named in C-10-007's card. Historical paper settlements and their undo keep their tests
  (`TestPaperThenMoveOutPage`, `rental_test.go`).
- **A large page.** The move-out page puts readings, lines, deposit and boxes on one phone screen. The mock-up comes first (DEC-4).
- Rule conflicts: none.

## 5. Trace check

- [x] every FR has an AC (FR-19 → AC-14; FR-18 → AC-13; FR-3 → AC-1 through the readings it uses and AC-16) · every AC has a row in
  §1 · every AC is served by a card · every "now" edge case has an AC (input → AC-3, AC-4; duplicates and two at once → AC-3, AC-8;
  failure → AC-8; permissions → AC-15; lifecycle → AC-9, AC-10, AC-12; money → AC-2, AC-3, AC-4; time → AC-1, AC-2, AC-9;
  electricity → AC-6, AC-7)

## 6. PROOF log (step 5)

Run on 2026-12-25 on `b53196e` (no code changed since).

- Page review: done in C-10-007, two subagent rounds at 360 px against the C-10-003 mock-up, both languages; fixes and what is
  left are in its card. AC-16 sizes captured after it: move-out page (not checked, notebook) and moved-out contract at 360×680,
  768×1024 and 1024×768, vi and en, 18 captures in `screenshots/c10-007/sizes/` (ignored, not committed). No overflow or broken
  layout; at 768 and 1024 the page keeps the single narrow column, as the other pages.
- Checks:
  - `go vet ./...` and `gofmt -l .` → no output.
  - `go test -shuffle=on -count=1 ./...` → `ok` for acceptance (54.4 s), cmd/server, internal/auth, internal/vietqr and
    internal/web.
  - `go test -race -shuffle=on -count=1 ./...` → `ok` (acceptance 218.1 s), the same packages; exit 0.
  - Development database migrated to 13 with `cmd/admin migrate` (`migrated`; `goose_db_version` max 13).
- Real calls (development server on `127.0.0.1:8095`, real clock 25/12/2026; test landlord A from row 7, invented names and
  number, password reset with `cmd/admin reset-password`; notebook mode; P1 existing contract, rent 3.000.000, December unbilled):
  - Final readings through `POST /readings` (the page's own call): electricity 1.000 → 1.120, water 100 → 106 → `saved` each.
  - Preview on 25/12 with cleaning 200.000: rent `3.000.000 đ × 24/31 ngày` 2.322.581, electricity 120 × 3.500 = 420.000, water
    6 × 18.000 = 108.000, rubbish 20.000, cleaning 200.000; total 3.070.581 = the hand sum. Problems `electricity_unconfirmed`
    (no December invoice) and `notebook_unchecked`; the notebook line, held in the app 0 đ, no old deposit amount.
  - Move out without the boxes → 409 `not_ready`; with both → 303 to the contract; the same request again → 303, still one
    `move_outs` row (25/12, `notebook_checked` true) and one `settlement` bill 3.070.581; the same request id with cleaning
    300.000 → 409 `request_reused`. Contract page: `data-moved-out`, the settlement link.
  - Refund 1.000 with 0 held → 409 with the alert.
  - P1 is left moved out on the development database (undo on its page puts it back).
- Attack (access and personal data):
  - Signed out GET move-out and POST refund → 303 `/login`; cross-site POST refund with A's session → 403; a malformed contract
    id → 404.
  - Landlord A with B's contract, settlement, refund entry and credit-return payment ids on all 8 new routes → 404 and B's
    data unchanged (`TestMoveOutIsolation`); signed out → `/login`, Admin → 404, cross-site → 403 on the same routes
    (`TestMoveOutNeedLandlord`), both over real HTTPS.
  - Server log of the run above: one line, no phone, name or ID number. `TestMoveOutNoPersonalData` checks the server log and
    the activity log of a full move-out.
- ACs: AC-1 … AC-15 pass (the tests in §1, all green in the runs above, plus the real calls). AC-16 passes on the page review
  and the size captures, with the gaps listed in C-10-007 (electricity "Not checked" sits under the bill lines, not in the
  electricity line; the issued settlement page shows no rent working); her devices are human check 1.
  **Open:** iOS Safari (the date picker's `change` event) is not tried on a real device; human check 1 covers it.

- Human checks (only a person can do them) · Result: [blank until the owner reports it]
  1. On her iPad and a 360 px phone, both languages: a mid-month move-out with final readings, a deduction and a refund, read
     against a hand calculation.
  2. A notebook-mode contract: the move-out page never shows a deposit amount for the old deposit.
- Result: Approved by the owner on 2026-12-25 (human checks 1–2 still to do)
