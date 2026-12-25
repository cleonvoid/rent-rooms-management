# PLAN-07: Payments and who owes

Status: Done 2026-12-25 — PROOF approved; human checks 1–4 on her iPad and phone still to do
Spec: docs/spec/SPEC-07.md (approved 2026-12-25, revision 2)
Branch: `feat/07-payments`

## 1. Acceptance tests — written first, seen failing

Written in C-07-001 against the current code plus compiling skeletons, as C-06-001 did: a new package `internal/payments`
(balance and spread, record, reverse, apply deposit, reverse an application, who owes, Home line) whose functions return "not
implemented". Routes don't exist (404), the table doesn't exist (`42P01`), skeletons refuse: every test fails for one of those
reasons and no other. **Each test function belongs to exactly one card, and only to a card that builds everything it needs.**

- **Bills in fixtures** (decided in C-07-001): database tests seed issued bills with row 6's `seedBill` (as owner, inside the
  test's transaction), so most tests stay in one rolled-back transaction, with savepoints for refusals; voids and adjustments use
  `bills.Void` and `bills.Adjust` on the same `tx`. Races and the pairing trigger commit their setup with `committedHouse` and
  `committedSuper`. HTTP tests issue C's January bill through the page (`issueOnPage`, rent and a per-room fee, no VAT), as
  row 6's do.
- **Clock.** Payment dates are checked in Go against the `today` passed in (FR-4). Database tests pass a fixed date; HTTP tests
  set `opts.clock`, so a payment dated "today" on 2027-02-03 is accepted.
- **Commits.** Beyond the setup, these commit on a fresh `env.NewLandlord(t)`: the races (the same request from two sessions at
  once, two different payments, two applications, an application against a void and against an adjustment, a received-deposit
  reversal against an application), the deferred pairing trigger (it fires at commit), and `TestMigration11` on
  `testdb.Throwaway`.
- `TestMigration11`, in the order `TestMigration10` uses, since `payments` and `deposit_entries` refuse DELETE for every role
  (`insert_only()`), owner included: on 11, a **deposit-only** contract (received deposit, no bill, so only the held rule can stop
  its cancel) and a contract with an issued bill; Down to 10 (no payment yet) → cancel of the deposit-only contract is still
  refused by migration 10's restored `contracts_rules()`; Up to 11 → a payment → Down refused, nothing changed; then a deposit
  application on the other contract (an `applied` entry with its payment) → Down still refused.
- **`TestMigration10` changes** (C-07-006): its fixture settles through `rental.Settle`, which calls `held()`, which will call
  `deposit_held()` from migration 11. It builds the house on the latest migration instead of 10, then goes down to 9 as before
  (no payment exists, so 11's Down passes). 006 runs it.
- The move-out page's "changed since you looked" value (`seenBills`) always carries the balance and the newest payment id, **also
  with no live bill**, so a payment ahead or a reversal recorded after the page opened gives 409. `rental.Settlement` gains no field.
- The `-run` patterns in the cards are anchored lists of the new test names.

Seen failing on 2026-12-25 (C-07-001): all 30 new tests fail, each for one of the expected reasons: schema missing (3:
`deposit_entries_type_check` refuses `applied`, or `payments` is `42P01`), "payments: not implemented" (18), route 404 or page
text missing (8), message keys missing (1, `TestEveryPaymentReasonHasText`). The rest of the suite passes
(`go test -skip <the list> ./...`: acceptance 38.8 s, internal/auth, internal/web ok).

| AC | Test (card that turns it green) | Fails now? |
|---|---|---|
| AC-1 | `TestBalanceSpread` (004: two and three bills, adjustment, partial, total 0, no stored link) | [x] |
| AC-2 | `TestSpreadAfterVoid` (004: void → credit, reissue, credit pays a new bill) | [x] |
| AC-3 | `TestCreditConfirmation` (005: exact, 1 đ over, nothing billed, existing credit X and Y, stale `confirm_credit`) | [x] |
| AC-4 | `TestPaymentDates` (005: today, tomorrow, before the first app month, first app month next month) | [x] |
| AC-5 | `TestPaymentInput` (005: grouping, 0, negative, too large, letters, `deposit` method) · `TestPaymentRoutes` (007: typed value kept, `from`/`bill` fallback, `method=deposit` 422) | [x] |
| AC-6 | `TestPaymentOnce` (005, commit: retry; the same request id from two sessions **concurrently** → one row, one log entry; reused id 409; confirmed retry; two different payments concurrently, both saved) | [x] |
| AC-7 | `TestPaymentReversal` (005: reversed, again 409, reversal of a reversal 409, the same reversal retried after a lost response → the original) | [x] |
| AC-8 | `TestApplyDeposit` (006: the amount offered as the Go value, linked rows with one request id, above held or balance, as-`app` crafted links refused) · `TestApplyRaces` (006, commit: two applications, against a void and an adjustment, retry after a lost response for apply and for reverse) · `TestContractPayments` (007: the form shows 1.000.000) | [x] |
| AC-9 | `TestReverseApplication` (006: from either side writes both) · `TestPairingTrigger` (003, commit: a lone reversal of either side refused at commit) | [x] |
| AC-10 | `TestHeldGuard` (006: reversing received below held 409; a received reversal racing an application) · `TestDepositHeldTrigger` (003: a direct insert leaving held below 0 refused) | [x] |
| AC-11 | `TestVoidAfterApplication` (006) | [x] |
| AC-12 | `TestClosedContractPayments` (005: payment and reversal functions refused, direct inserts refused, settled balance frozen, undo → accepted) · `TestClosedContractApply` (006: application and its reversal refused) · `TestPaymentRoutes` (007: the three routes answer 409) | [x] |
| AC-13 | `TestContractRulesWithPayments` (005: cancel with a live payment 409, after reversal allowed, delete with a reversed payment 409) | [x] |
| AC-14 | `TestMoveOutPagePayments` (007: balance line, a payment after the page was shown → 409) | [x] |
| AC-15 | `TestOwes` (004: who is listed, order, credit not listed, the count and total for Home) · `TestOwesPage` (007: rows link to the payment page with the balance, empty text, Home line, before setup) | [x] |
| AC-16 | `TestBillPagePayments` (007: status, older bills only earlier months, voided bill shows none) | [x] |
| AC-17 | `TestContractPayments` (007: list, reverse buttons, apply form only when allowed; Room balance) | [x] |
| AC-18 | `TestPaymentsLog` (005: payment and reversal, one entry per row in its transaction) · `TestApplyLog` (006: an application and its reversal, two entries each) · `TestPaymentsNoPersonalData` (007: log and server log after the HTTP flows) · `TestEveryPaymentReasonHasText` (007, in `internal/web/payments_test.go`: every `payments.Reason` and new `rental.Reason` has a key in `vi.json` and `en.json`) · `acceptance/i18n_test.go` (existing) | [x] |
| AC-19 | `TestPaymentsIsolation` (007: every route, B's ids → 404, no change, including `POST /contracts/{id}/deposits/{eid}/reverse` on B's `applied` entry) · `TestPaymentsNeedLandlord` (007: signed out, Admin, cross-site) · `TestLoginTableGrants`, `TestNoContextNoRows` (existing, updated in 003) · `TestMigration11` (003) | [x] |
| AC-20 | page review rounds against the approved mock-up (007), screenshots at PROOF | n/a: by eye |

## 2. Files that change

| File | New / Modify | Why |
|---|---|---|
| `acceptance/payments_test.go`, `payments_web_test.go` | New (001) | AC-1 to AC-19 |
| `acceptance/isolation_test.go` | Modify (003) | `payments` in the grant and no-context tests |
| `internal/payments/` | New: skeleton (001), body (004 to 006) | balance and spread, record, reverse, apply and reverse a deposit application, who owes, Home line |
| `internal/db/migrations/00011_payments.sql` | New (003) | `payments`, `deposit_held()`, `deposit_entries` changes, pairing trigger, `contracts_rules()` calling `deposit_held()`, grants, RLS, Down |
| `internal/rental/deposits.go`, `contracts.go`, `rental.go` | Modify (005, 006) | `held()` calls `deposit_held()`; `ReverseDeposit` refuses an `applied` entry (the handler sends it to `payments`) and a reversal below held; cancel and delete with payments; `FirstMonth` exported for FR-4; new `Reason` constants (`PaymentLive`, `ApplicationEntry`, `BelowApplied`) |
| `acceptance/bills_test.go` | Modify (006) | `TestMigration10` builds its house on the latest migration (§1) |
| `docs/mockups/payments.html`, `docs/mockups/app.css` | New, Modify (002) | Who owes, payment form and credit confirmation, Contract payments and apply form, bill status, Home line (DEC-1) |
| `internal/web/payments.go`, `templates/owes.html`, `pay.html` | New (007) | the routes of SPEC-07 §3 |
| `internal/web/web.go`, `session.go`, `contracts.go`, `bills.go`, `templates/home.html`, `room.html`, `contract.html`, `bill.html`, `move_out.html` | Modify (007) | routes, Home line, balance and payments on Room, Contract and Bill, move-out balance and guard |
| `internal/web/messages/vi.json`, `en.json`, `static/app.css` | Modify (007) | every new text; styles from the mock-up |
| `docs/database.md`, `docs/domain.md`, `docs/ux.md` | Modify (003, 007) | SPEC-07 "For the PLAN" |
| `docs/roadmap/ROADMAP-01.md`, `AGENTS.md` | Modify (PROOF) | row 7 status |

No new dependency. No HTMX.

## 3. Cards

| Card | Job | Serves | Depends on | Model | Stops |
|---|---|---|---|---|---|
| C-07-001 | Acceptance tests on compiling skeletons, seen failing for the right reason | AC-1 … AC-19 | | strongest | no: tests and signatures |
| C-07-002 | Clickable mock-up with invented data: Who owes (one and two buildings, empty), payment form with the credit confirmation, Contract payments and apply form, bill status and older debt, Home line; phone, iPad portrait and landscape, vi and en | DEC-1, DEC-3, AC-20, FR-16 … FR-19 | | strongest (page to match) | **yes**: you review it |
| C-07-003 | Migration 11 with its test: `payments`, `deposit_held()`, `applied`, held trigger, pairing trigger, `contracts_rules()`, grants, RLS, Down; isolation tests; `database.md` | AC-9, AC-10, AC-19, FR-10, FR-11, FR-13, FR-20 | 001 | strongest | **yes**: migration |
| C-07-004 | Balance, oldest-first spread, who owes and the Home count | AC-1, AC-2, AC-15, FR-1, FR-2, FR-16, FR-17 | 003 | strongest | **yes**: money calculation |
| C-07-005 | Record a payment (dates, credit confirmation, retries), reverse it, closed contracts for payments and reversals, cancel and delete with payments, their log | AC-3, AC-4, AC-5, AC-6, AC-7, AC-12, AC-13, AC-18, FR-3 … FR-8, FR-13, FR-14, FR-20 | 004 | strongest | **yes**: money |
| C-07-006 | Apply a deposit, reverse an application from either side, the held guard on reversals, `held()` through `deposit_held()`, closed contracts and the log for applications; `TestMigration10` on the latest migration | AC-8, AC-9, AC-10, AC-11, AC-12, AC-18, FR-9 … FR-13, FR-20 | 005 | strongest | **yes**: money and concurrency |
| C-07-007 | Routes and pages: Who owes, payment page, Home line, Room, Contract, Bill, move-out balance and guard; messages and the reason-text test, CSS, `domain.md`, `ux.md`; page review rounds against the mock-up | AC-5, AC-8, AC-12, AC-14 … AC-20, FR-6, FR-15 … FR-19 | 002, 006 | strongest (access, page to match) | **yes**: access and a page to review |

Order: 001 → 002 and 003 (stop, reviewed together) → 004 → 005 → 006 → 007, each stopping before its commit → PROOF. 004 to 006
don't wait for the mock-up; 007 waits for the approved one. Every card but 001 stops: this row is money end to end.

Rough time for the whole build: 9–13 hours of agent time, plus the waits at six stops.

## 4. Risks

- **Lock order** stays PLAN-06 §4: invoice → contract → bill. Every payment and deposit path takes only the contract row
  `FOR UPDATE`, so it is serialized with void, adjust, settle and cancel, which take the contract first. Races run in both orders;
  a deadlock fails the test.
- **The pairing trigger fires at commit.** A lone reversal is refused only when the transaction ends, so its test commits on a
  fresh landlord and checks the error at `COMMIT`. The Go code writes both rows in one transaction, so it never sees the error.
- **Two tables, one request id.** A deposit application and its reversal put the same `request_id` on the deposit entry and the
  payment; each table keeps its own unique (landlord_id, request_id), so no shared key is needed. The replay check reads the
  payment first, under the contract lock, before any `seen_*` or `confirm_credit` comparison (FR-7).
- **Row 4 deposit code.** `held()` and `contracts_rules()` move to `deposit_held()`; the row 4 deposit, cancel and move-out tests must
  stay green. 003 and 006 run them, and 006 runs `TestMigration10` (its fixture calls `held()`).
- **Migration tests can't delete money rows** (`insert_only()` covers owner too), so both migration tests go Down before any payment
  exists and add payments only after the last Down that must pass (§1).
- **Balance in one place.** Who owes, Home, Bill, Room, Contract and move-out all call `payments`; no page sums payments itself, so
  they can't disagree. Who owes is one query over all contracts, not one per contract.
  shortcut: Who owes computes every contract's balance on each load; fine for one landlord's rooms, revisit if a landlord has
  hundreds of contracts.
- **No import cycle.** `payments` reads bills with SQL and may import `rental` (`FirstMonth`, `LoadSetup`); `rental` never imports
  `payments`. `rental.ReverseDeposit` refuses an `applied` entry with its own reason, and the web handler sends that case to
  `payments.ReverseApplication`.
- **Down** replaces `contracts_rules()` and `deposit_entries_rules()` again; `TestMigration11` proves migration 10's cancel rule
  still holds after it.
- Rule conflicts: none. New dependency: none.

## 5. Trace check

- [x] every FR has an AC (FR-6 → AC-15, AC-5; FR-17 → AC-15; FR-19 → AC-17; FR-20 → AC-18) · every AC has a row in §1 · every AC is
  served by a card, and every test by a card that builds what it needs · every "now" edge case has an AC (input → AC-5, AC-4;
  duplicates → AC-6; two at once → AC-6, AC-8, AC-10; failure → AC-6, AC-8; permissions → AC-19; lifecycle → AC-2, AC-12, AC-13;
  money → AC-1, AC-2, AC-3; time → AC-4)

## 6. PROOF log (step 5)

Run on 2026-12-25 on `bf41a97` (no code changed since).

- Page review: done in C-07-007, two subagent rounds at 360 px against the C-07-002 mock-up, both languages; fixes and what is
  left are in its card. Captures in `/tmp/realpages` and `/tmp/review` (not committed). They predate the "Không còn nợ" text and
  the four review fixes (wording and one hidden button; no layout change).
- Checks:
  - `go vet ./...` and `gofmt -l .` → no output.
  - `go test -shuffle=on -count=1 ./...` → `ok` for acceptance (40.4 s), internal/auth and internal/web.
  - `go test -race -shuffle=on -count=1 ./...` → `ok` (acceptance 185.9 s), internal/auth and internal/web.
  - Migration 11 on the development database (`cmd/admin migrate`, as owner): version 10 → 11; RLS forced on `payments`.
- Real calls (development server, real clock 25/12/2026; two new landlords made with `cmd/admin create-landlord`, invented names
  and numbers; landlord A's house seeded with row 6's PROOF script, as owner; Q1's December bill, 2.030.000 đ, issued through
  `POST /bills/issue`):
  - Home → `data-owes-rooms="1" data-owes-total="2030000"`; Who owes lists Q1 (oldest 2026-12) and links to the payment page,
    whose amount is filled with 2.030.000 and the date with today.
  - Payment 30.000 cash → 303 to Who owes; the same request again → 303, one row; same id with 40.000 → 409 `request_reused`,
    40.000 kept. 26/12 and 30/11 → 422 `date`; `0`, `12abc`, `-5.000` → 422 `amount`, typed value kept; `method=deposit` → 422.
    `from=https://evil.example` → saved, 303 to the contract page; a stranger bill id → the page falls back to `from=contract`.
  - Bill page after 31.000 paid: `partly`, left 1.999.000; Home total 1.999.000.
  - Deposit 3.000.000 received; the apply form offers 1.999.000. Stale `seen_balance` → 409 "Tiền cọc hoặc số còn nợ vừa thay
    đổi"; 3.000.001 and 2.000.000 → 409; 1.999.000 → 303, the same request again → 303: one `applied` entry and one `deposit`
    payment; balance 0, held 1.001.000, Home "none". With the form gone, a stale apply shows its message on top (review fix 1).
  - Undoing the deposit payment from the payments list → 303 and writes both reversals; undoing its entry after → 409
    "Lần thu này đã hủy rồi".
  - 5.000.000 transfer → 200 asking to confirm 3.001.000 credit; confirmed → 303, balance −3.001.000, Who owes empty. Undo → 303;
    again → 409.
  - Apply 1.000.000, then undo the received deposit → 409 `below_applied`; cancel → 409 (deposit held, row 4's rule, checked first).
  - Move-out page opened, then a 1.000 payment, then the old page sent → 409 "Vừa có phiếu mới hoặc tiền thu mới"; not settled.
  - `activity_log` for landlord A: payments 8 and deposit entries 4, one per row; refused calls wrote none.
- Attack (access and personal data):
  - Landlord B's session with A's ids: payment page, contract, bill, move-out, record, reverse, apply, reverse an applied entry →
    404 each; A's payments, deposit entries and log rows hash the same before and after. B's Who owes holds none of A's ids; B's
    Home shows "none".
  - Signed out: `GET /owes`, `POST /contracts/{id}/payments`, `POST /payments/{id}/reverse` → 303 `/login`. Cross-site POST with
    A's session → 403. Admin → 404 (`TestPaymentsNeedLandlord`).
  - `/contracts/x/payments/new`, `/payments/x/reverse`, an unknown payment → 404.
  - Names or phone numbers in `activity_log` or `payments`: 0. Server log lines with a name or phone: 0.
- Human checks (only a person can do them) · Result: [blank until the owner reports it]
  1. On her iPad (portrait and landscape) and a 360 px phone, in Safari, both languages: Home → Còn nợ → a room → Ghi tiền thu
     takes three taps and the amount is already filled in.
  2. With text size at 200%: amounts never split from "đ", and buttons and the balance stay readable.
  3. Record a partial payment, tap Save twice quickly → one payment. Undo it → it stays listed, struck through.
  4. The Vietnamese words read naturally to her: "Còn nợ", "Ghi tiền thu", "Tiền dư", "Lấy tiền cọc trả nợ", "Không còn nợ",
     "Còn nợ lúc trả phòng".
- Every AC:

| AC | Result | Evidence |
|---|---|---|
| AC-1 balance and spread | pass | TestBalanceSpread; real calls (partly, left 1.999.000) |
| AC-2 after a void | pass | TestSpreadAfterVoid |
| AC-3 credit confirmation | pass | TestCreditConfirmation; real calls (3.001.000 asked, confirmed) |
| AC-4 dates | pass | TestPaymentDates; real calls (tomorrow, before the first month) |
| AC-5 input | pass | TestPaymentInput, TestPaymentRoutes; real calls (typed value kept, `from` and `bill` fallback) |
| AC-6 exactly once | pass | TestPaymentOnce (concurrent sessions), race detector; real calls (retry, reused id) |
| AC-7 reversal | pass | TestPaymentReversal; real calls (undo, again 409) |
| AC-8 apply deposit | pass | TestApplyDeposit, TestApplyRaces, TestContractPayments; real calls (offer, stale, above, retry) |
| AC-9 reverse an application | pass | TestReverseApplication, TestPairingTrigger; real calls (from the payment side writes both) |
| AC-10 held guard | pass | TestHeldGuard, TestDepositHeldTrigger; real calls (`below_applied`) |
| AC-11 void after application | pass | TestVoidAfterApplication |
| AC-12 closed contract | pass | TestClosedContractPayments, TestClosedContractApply, TestPaymentRoutes |
| AC-13 contract rules | pass | TestContractRulesWithPayments; real calls (cancel refused) |
| AC-14 move-out | pass | TestMoveOutPagePayments; real calls (stale page 409) |
| AC-15 who owes, Home | pass | TestOwes, TestOwesPage; real calls |
| AC-16 bill page | pass | TestBillPagePayments; real calls |
| AC-17 contract and room | pass | TestContractPayments; real calls |
| AC-18 log, no personal data, texts | pass | TestPaymentsLog, TestApplyLog, TestPaymentsNoPersonalData, TestEveryPaymentReasonHasText, i18n tests; real calls (one log row per row, 0 names) |
| AC-19 isolation, guards | pass | TestPaymentsIsolation, TestPaymentsNeedLandlord, TestLoginTableGrants, TestNoContextNoRows, TestMigration11; attack above |
| AC-20 pages match the mock-up | pass (two review rounds) · human checks 1–4 pending | C-07-007 card |

- Result: every automated AC passes; the human checks 1–4 are open.
