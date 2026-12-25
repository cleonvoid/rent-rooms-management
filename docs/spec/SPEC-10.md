# SPEC-10: Move-out settlement

Status: Done 2026-12-25 (revision 2: the owner's review of revision 1 applied)
Approved by the owner on 2026-12-25: DEC-1 (a), DEC-2 (a), DEC-3 (a), DEC-4 (a), DEC-5 (a); §4 as proposed.
Revision 3 (corrections C1–C5 from the PLAN-10 review, approved with PLAN-10 on 2026-12-25; DEC-6 (a); C6 approved with C-10-003): see §9.
Intent: docs/intent/INTENT-10.md (approved 2026-12-25, revision 2; Q-63 (c), Q-64 to Q-72 as the defaults)

## 1. Research (sources + date, all checked 2026-12-25)

- Law: nothing new. The flat electricity price is final with VAT included (SPEC-02 DEC-3), so a flat line needs no VAT rate. The EVN
  comparison and the invoice cap stay as SPEC-02 and SPEC-06 define them. Q-63 (c) is the owner's exception for the settlement bill
  only, and does not change a rule for monthly bills.
- PostgreSQL 19: the same row locks (`FOR UPDATE`, `FOR SHARE`) and partial unique indexes rows 4 to 7 use
  ([explicit locking](https://www.postgresql.org/docs/19/explicit-locking.html#LOCKING-ROWS),
  [CREATE INDEX](https://www.postgresql.org/docs/19/sql-createindex.html)). No new library, no HTMX beyond what the pages use today.
- Our own code, reused as it is:
  - `billing.Rent(month, rent, moveIn, moveOut)` already prorates a move-out (move-out day not counted).
  - `bills.calculate` produces lines, problems and fingerprints; `bills.Issue` handles the lock order (invoice → contracts → bill)
    and inserts bills with snapshot and reading links.
  - `bills.Void` and `bills.Adjust` (row 6); `payments.ApplyDeposit` and `ReverseApplication` (row 7).
  - `readings.Save` writes the month's reading cell; `reading_locked` and `bill_readings` lock readings.
  - The paper move-out (`rental.Settle`, `UndoSettlement`) has its checks: the date, live bills, later contracts, an archived
    room, scheduled changes.
  - `testdb.AssertOtherLandlord404`.
- How move-outs fail: the last month is billed twice (a monthly bill and a settlement), or not at all; the deposit is refunded
  twice, or above what is held, by a double tap or two devices; a notebook deposit is treated as 0; the settlement is voided but the
  deposit stays applied and turns into credit; a late reading save changes the final reading after the settlement; credit paid ahead
  is forgotten; the move-out frees the room while a later contract or a scheduled change depends on the old date. Each has an FR.

## 2. Requirements

### The move-out month

- [FR-1] **Settlement month** (Q-64, Q-70): for a move-out date D, the settlement month is D's month when D is not day 1. When D is
  day 1 there is no settlement month: the contract has no day in D's month (Q-7), and the month before is an ordinary monthly bill.
  Monthly bills cover every month in which the contract stays the whole month, as today (`moved_out_on >= next month`). This
  narrows INTENT-10 Q-70's "no usage since the last reading": with D on day 1, the monthly bill before it already took the final
  readings, so a day-1 settlement never has usage, only deductions. → OUT-1
- [FR-2] **Settlement lines**, for the period [the later of day 1 of the settlement month and the move-in day, D), in this order,
  using the same SPEC-02 functions and rounding as a monthly bill:
  - rent, prorated by `billing.Rent` with the move-out date (Q-7); a rent override for that month replaces it (Q-72, SPEC-06 FR-14);
  - each fee in force for the room in that month, by method, as SPEC-06 FR-3. Usage runs from the previous reading to the
    settlement month's reading, which is the final reading; a meter replacement is allowed (Q-72). `per_room`, `per_person` and
    `per_vehicle` are charged at full price (Q-64), with counts on the period's last day (D − 1);
  - deductions (FR-5), one line per reason given.

  With no settlement month, only deduction lines. → OUT-1
- [FR-3] **Final readings**: the move-out page shows the settlement month's reading cells for each metered fee and saves them
  with row 5's `readings.js` through the existing `POST /readings` (`readings.Save`), with its versions, replacement and high-usage
  warnings (SPEC-05). The contract is still open then, so the month is an ordinary cell; no new route. The final readings are
  always saved before the move-out, so nothing writes a reading of a moved-out contract (FR-12). The readings screen keeps working as
  today. Once the settlement bill is issued, its readings are locked by `bill_readings`, as for a monthly bill. → OUT-1
- [FR-4] **What stops a settlement** shows as a problem with its reason and a link, as SPEC-06 FR-4. Every monthly reason applies
  except the three that Q-63 (c) relaxes (FR-6). There are also three new ones:
  - `months_unbilled` (Q-66): a month from the contract's first app month up to the month before the settlement month (or before D's
    month when D is day 1) has no live monthly bill. The months are listed, each linking to Check and issue;
  - `notebook_unchecked` (Q-69): the contract is existing and the account's deposit mode is `notebook`, and the box isn't ticked;
  - `electricity_unconfirmed` (Q-63): electricity would issue "not checked" (FR-6), and the box isn't ticked. → OUT-1, OUT-3

### Deductions

- [FR-5] **Deductions** (Q-65): at most one amount per fixed reason: damage or repairs, cleaning, other unpaid fee. Each amount is
  whole VND from 1 to 1,000,000,000. No free text. Each becomes a line, coded by reason, with no fee or rule. After issue, an
  adjustment (row 6) corrects the bill as usual. → OUT-1

### Electricity (Q-63 (c))

- [FR-6] On the settlement bill only, for a `flat` (`metered_flat`) electricity line:
  - `invoice_missing` does not hold it;
  - `comparison_held`, with any reason (no VAT rate, Q-2; VAT window, Q-18; part month, Q-19; missing EVN facts), does not hold it.

  In either case, or both, the line shows "Not checked" with the reason, and she ticks "Issue with electricity not checked" to
  release it. The snapshot records that it was not checked and why. A priced comparison below the flat amount still needs her
  acknowledgement (SPEC-06 FR-8): that is a known excess, not an unchecked one. She gives it on
  the move-out page itself, for the settlement's own amounts, since the full month's comparison may be held (FIX-06). When the building's invoice for that month is
  already entered, the cap check runs with this charge counted: a covered excess blocks it (`invoice_excess`); a mixed excess (some
  charge unclear) doesn't hold it but shows "Not checked" with that reason, released by the same box (DEC-5), for a
  `metered_tiered` line too (FIX-10, owner's OK 2026-12-25). A `metered_tiered` line that can't be priced stays held, and the
  settlement waits. → OUT-1
- [FR-7] **Later invoice**: a settlement bill's electricity line counts as an issued charge under the building's invoice for its
  month, as a monthly bill's does. An invoice entered or corrected later that puts issued covered charges above it blocks further
  issuing under it until a void and reissue (SPEC-06 FR-11, Q-43). It never only warns. A later mixed-building review on Check and
  issue counts the issued settlement's charge among the issued charges, so `bills.Review` must read issued charges of every bill
  type under the invoice, not only the contracts `toBill` lists. → OUT-1

### Issue, deposit, refund

- [FR-8] **Move out** (one tap, `POST /contracts/{id}/move-out`): the form carries a request id, D, the deductions, the boxes and a
  fingerprint of what she saw: the lines, the readings, the deposit held and the balance. The button is disabled while a final
  reading cell is unsaved, saving or in conflict, and the preview reloads after each save, so the fingerprint is the saved one (C5). In one transaction, under the invoice
  row lock (when there is electricity) and then the contract row lock, the server:
  1. Rechecks D (FR-10), the problems and the fingerprint. Anything changed → nothing saved, the page again with the new state (409).
  2. Records the move-out: a `move_outs` entry and `contracts.moved_out_on = D`.
  3. Issues the settlement bill (type `settlement`, period = day 1 of the settlement month, or of D's month with no settlement month),
     with lines, snapshot and reading links, unless nothing is left to charge (FR-9).
  4. Applies the deposit held to the balance, up to the smaller of the two (Q-67), with an `applied` entry and its deposit payment
     (SPEC-07 FR-9), dated today, at most 1,000,000,000 (DEC-6). The entry names the move-out
     (`deposit_entries.move_out_id`, C2).

  The result is the contract page in its moved-out state (FR-12). → OUT-1, OUT-2
- [FR-9] **Nothing to charge** (Q-70): no settlement month and no deduction → no bill. The move-out, the deposit application and,
  later, the refund and credit return are recorded as usual. A settlement whose lines total 0 (a 0 đ fee) is issued like any
  bill. → OUT-1
- [FR-10] **Move-out date** (Q-70): D ≤ today (Asia/Ho_Chi_Minh), D > the start date, D ≥ day 1 of the contract's first app month,
  and D ≥ day 1 of the month after the latest month with a live monthly bill. To move out inside a billed month, she voids that bill
  first. The other rules from the paper move-out keep working: a scheduled change after D is withdrawn first (SPEC-04 FR-8). → OUT-1
- [FR-11] **Exactly once** (OUT-4): one live move-out per contract; at most one live `settlement` bill per contract, whatever its
  period (partial unique index). A request id never moves out twice: a retry returns the result of that request. A request id used
  with any other input (contract, D, a deduction, a box) is refused (409), as `payments.Record` and `bills.Adjust` compare every
  input on replay. → OUT-4

### After the move-out

- [FR-12] **Moved-out state** (INTENT-10 §3), a contract with a live move-out:
  - the room is free from D (the overlap rule already uses `moved_out_on`);
  - no new monthly bill, no reading at all, no received or opening deposit and no reversal of one, no rent, vehicle, occupant or EVN change; no cancel and
    no delete;
  - its monthly bills are frozen: no void and no adjustment. To correct one, she undoes the move-out first (FR-16), which keeps Q-66's
    "every earlier month billed" true;
  - still allowed: payments and their reversals (FR-14's guard), deposit applications and their reversals, the refund (FR-13) and
    its reversal, the credit return (FR-14) and its reversal, adjustments on the settlement bill, a share link (row 9) for any live
    bill;
  - it stays on Who owes while its balance is above 0, as other open contracts do. The move-out never closes `contract_occupants`
    rows; Who owes and the pages look up the representative on the earlier of today and D − 1;
  - the contract and room pages say "Moved out on <date>" and link the settlement bill. → OUT-2, OUT-5
- [FR-13] **Deposit refund** (Q-67): on a moved-out contract with deposit held above 0, a `refunded` deposit entry: amount from 1 to
  the smaller of the deposit held and 1,000,000,000 (filled with it; DEC-6), cash or transfer, the day she paid it (not before D, not after today), a request id. Held =
  previous formula − refunded + reversals of refunded (`deposit_held`). Reversed once by a linked reversal dated today. Not on a
  contract that isn't moved out. → OUT-2, OUT-4
- [FR-14] **Credit return** (Q-68, DEC-2): on a moved-out contract with credit (balance below 0), a `payments` row of kind
  `credit_return`: amount from 1 to the smaller of the credit and 1,000,000,000 (filled with it;
  DEC-6), method cash or transfer, the day she paid it (not before D, not
  after today), a request id. Net paid counts it as −amount, so the balance rises by it. Reversed once by a linked reversal dated
  today, which counts +amount. Not on a contract that isn't moved out.
  **Guard**: reversing a payment is refused when it would leave net paid below 0 (credit already returned), in Go and in the
  payments trigger, as `deposit_entries` refuses a reversal below what was applied. `payments.Load` also clamps what the payments
  cover at 0 before spreading it, so a bill never shows a negative paid amount. → OUT-2, OUT-4
- [FR-15] **Notebook deposit** (Q-69): the move-out page and the moved-out contract say "The old deposit is in the notebook: settle it
  by hand". The deposit held in the app (new deposits only) is shown on its own line and never called the whole deposit. The tick is
  stored on the `move_outs` entry; no amount is stored. → OUT-3
- [FR-16] **Undo** (Q-69): voiding the settlement bill (row 6 void, with its reason) undoes the move-out in the same transaction. A
  move-out with no bill (FR-9) is undone with "Undo move-out". Both:
  - are refused (409, with the reason) while a refund or credit return isn't reversed, while a later contract that isn't cancelled
    exists in the room (started or still to come), once the room is archived (SPEC-04 FR-11), or while someone of the contract is
    in another contract (FIX-25);
  - reverse the deposit application the move-out made, if it isn't reversed already, with its payment (SPEC-07 FR-10);
  - write an undo `move_outs` entry naming the move-out, clear `moved_out_on`, and unlock the final readings when no other live bill
    links them.

  The void or undo form carries a new request id. The reversal entries it writes take request ids derived from it, so a retry
  reverses nothing twice. The contract is then open again, and a new move-out is a new request. → OUT-5
- [FR-17] **Paper settlement** (Q-71): the move-out page no longer offers "settle on paper". Existing paper settlements stay, show as
  before, and keep their undo. After an undo the contract moves out in the app. → OUT-1

### Elsewhere

- [FR-18] **Logging**: `log_change()` on `move_outs`, and the bills, lines, deposit entries and payments it writes, in the same
  transaction. No name, phone, ID number or free text in any of them. The server log gets ids and reason codes only. → OUT-4
- [FR-19] **Texts**: every new reason, deduction and label exists in Vietnamese and English; the missing-text test covers them.
  Vietnamese labels follow `domain.md` §1 ("quyết toán trả phòng", "hoàn cọc"). → OUT-1

## 3. Design

### Data (migration 13)

| Table / change | Columns | Rules |
|---|---|---|
| `move_outs` L (new) | contract_id, moved_out_on (empty on an undo), undoes_id, notebook_checked, electricity_unchecked, deductions (jsonb: reason codes and amounts only, for the replay check, C1), request_id, by, at | insert only for every role; an undo names one move-out (not an undo) of the same contract, once; one live move-out per contract; none on a cancelled or paper-settled contract, and no paper settlement on a moved-out one; unique (landlord_id, request_id); `contract_id` `ON DELETE RESTRICT`, so a moved-out contract with no bill can't be deleted |
| `contracts` | `contracts_rules()` | refuses cancelling a moved-out contract |
| `contract_rents`, `contract_vehicles`, `contract_occupants`, `contract_evn_facts` | their triggers | refuse every insert, update and delete while the contract is moved out |
| `contracts` | `moved_out_on` | the deferred check (migration 5) becomes: equals the live paper settlement's date or the live move-out's date, or is empty with neither |
| `bills` | `type` | `monthly` or `settlement`; one live settlement per contract (partial unique index); a monthly bill for D's month or later, and a settlement on a contract without a live move-out, are refused; a monthly bill of a moved-out contract can't be voided, and `adjustments_rules()` refuses an adjustment on it. A settlement leaves `replaces_id` empty: its composite key includes `period`, and a reissued settlement may fall in another month; `move_outs` keeps the history |
| `bill_lines` | `code` | adds `deduction_damage`, `deduction_cleaning`, `deduction_other_fee` (no fee or rule) |
| `deposit_entries` | `type`, new `method`, new `move_out_id` | adds `refunded` (method cash or transfer, only on a moved-out contract, ≤ held); a reversal may name a refunded entry; `method` only on refunded; `received` and `opening` refused once moved out; `move_out_id` (composite key, same contract) only on the `applied` entry a move-out makes, which the undo reverses (C2) |
| `payments` | new `kind` | `payment` (default) or `credit_return`; `method` stays cash, transfer or deposit (a credit return is cash or transfer); a reversal copies kind and method; `credit_return` only on a moved-out contract, ≤ the credit, and only with method cash or transfer (a CHECK, so it never meets `deposit_payment_pairs`, C4); a reversal never leaves net paid below 0. `netPaid` (Go, used by `Load` and `Owes`) signs by kind and reversal |
| `readings` | `readings_rules()` | refuses every insert and update while the contract is moved out, as for a paper-settled one |

- A contract is **moved out** while it has a live move-out (a new SQL function `contract_moved_out(id)`, beside `contract_settled`).
  `contract_settled` keeps meaning "settled on paper", and its freeze stays as it is.
- Lock order, unchanged: invoice → contract → bill. Refund, credit return, apply, undo and void all take the contract row lock first.

### Screens and routes

Every route under the landlord session, cross-origin check on POST, 404 for another landlord's ids. The move-out page follows an
approved mock-up (DEC-4).

| Route | What | Errors |
|---|---|---|
| `GET /contracts/{id}/move-out?date=&damage=&cleaning=&other_fee=` | Date, deductions as typed (C6), final reading cells, deductions, the settlement preview (lines, problems, "Not checked"), balance, deposit held, refund or debt remaining, boxes. No date → today | 404; a settled, cancelled or moved-out contract → the contract page |
| `POST /contracts/{id}/move-out` | `date`, `request_id`, deductions, `notebook_checked`, `electricity_unchecked`, fingerprint (FR-8) | 409 changed, problem, request reused; 422 date or amount |
| `POST /contracts/{id}/move-out/ack` | `date`, deductions, `flat`, `comparison` (FR-6, FIX-06) | 409 changed amounts |
| `POST /contracts/{id}/move-out/undo` | `move_out` id, `request_id` (FR-16, no bill) | 409 refund or return live, later contract, archived room, not current |
| `POST /bills/{id}/void` | unchanged route; a settlement bill's form adds `request_id` and the void also undoes the move-out (FR-16) | as above, plus row 6's |
| `POST /contracts/{id}/refund` · `/refund/{eid}/reverse` | `amount`, `method`, `date`, `request_id` (FR-13) | 409 not moved out, above held, already reversed; 422 |
| `POST /contracts/{id}/credit-return` · `/credit-return/{pid}/reverse` | `amount`, `method`, `date`, `request_id` (FR-14) | 409 not moved out, above credit, already reversed; 422 |

The paper move-out route (`POST /contracts/{id}/move-out` today) is replaced (FR-17); `POST …/settlements/{sid}/undo` stays.

## 4. Edge cases (all "now" as proposed, owner 2026-12-25)

| Category | Case here | Proposed |
|---|---|---|
| Input | Amounts with dot grouping; a deduction of 0 or blank (= none) | now |
| Duplicates | Double tap on Move out, refund or credit return; a retry after a lost response; a late retry after an undo | now: FR-11, request ids; a late retry after an undo returns the old result and doesn't move out again |
| Two at once | Two devices move out the same contract; a refund racing an apply or another refund; a move-out racing a reading save, a payment or a monthly issue | now: contract row lock, the second rechecks |
| Two at once | A reading or price changes between the page and the tap | now: the fingerprint, 409 with the new page |
| Failure | The tap fails halfway | now: one transaction; nothing or everything |
| Permissions | Signed out; another landlord's contract, bill, entry or payment id; Admin | now: login, 404, no change |
| Lifecycle | Undo with a live refund; undo after a new tenant moved in or is booked; undo after the room is archived | now: refused with the reason, FR-16 |
| Lifecycle | A paper-settled contract | now: as before; after its undo it moves out in the app, FR-17 |
| Lifecycle | Move-out before a scheduled rent or vehicle change | now: refused until withdrawn, FR-10 |
| Money | Deposit above the balance → refund; below → debt left on Who owes; equal → 0 both | now |
| Money | Credit before the settlement larger than the settlement | now: credit return, FR-14 |
| Money | A deduction-only settlement; a 0 đ settlement; no bill at all | now: FR-2, FR-9 |
| Money | Refund or credit return above what is held or owed, or 1 đ above | now: refused |
| Time | Move-out on day 1, on the move-in month, on today, on a future day | now: FR-1, FR-10; future → 422 |
| Time | Move-out recorded on 3 January for 28 December, December unbilled | now: the settlement is December's (settlement month = D's month); earlier months must be billed, FR-4 |
| Electricity | Invoice missing; comparison held for a part month; invoice already entered with an excess | now: FR-6, DEC-5 |
| Electricity | `metered_tiered` part month (Q-19) | now: held, the settlement waits |

## 5. Security

- Who: the signed-in landlord only; Admin has no landlord context. Isolation by RLS and composite keys; every new route gets the
  other-landlord 404 test, and the table-list and forced-policy tests cover `move_outs`.
- Personal data: no new personal data. Snapshots, `move_outs`, entries and logs hold ids, amounts and codes only.
- Abuse: crafted fingerprints, amounts, dates or boxes (all rechecked under the lock); a refund or credit return on an open or
  another landlord's contract; a crafted undo naming another contract's move-out; a direct insert of a `settlement` bill or a
  `refunded` entry that breaks a rule (refused by the database, not only by Go).

## 6. Decisions (the owner decides)

- [DEC-1] **Where the move-out is recorded** · options: (a) a new insert-only `move_outs` table with undo entries, beside
  `paper_settlements`; (b) a `kind` column on `paper_settlements` · recommended: (a). A paper settlement freezes the contract
  completely, and a move-out doesn't (FR-12). Reusing the table would make every `contract_settled` check depend on the kind ·
  decided: (a) (owner, 2026-12-25)
- [DEC-2] **How a credit return is stored** (FR-14) · options: (a) a `payments` row with a new `kind` column (`payment`,
  `credit_return`), keeping `method` for cash or transfer, counted with the opposite sign, reversed like a payment; (b) its own
  table · recommended: (a): the balance formula and Who owes stay in one place. Revision 1 put `credit_return` in `method`, which
  lost cash or transfer · decided: (a) (owner, 2026-12-25)
- [DEC-3] **Deductions** (FR-5) · options: (a) at most one amount per reason (three fields); (b) any number of rows · recommended:
  (a): simplest to type on a phone, and the "other unpaid fee" covers the rest · decided: (a) (owner, 2026-12-25)
- [DEC-4] **Move-out page look** · options: (a) an HTML mock-up with invented data (`docs/mockups/move-out.html`) as the first card
  after the tests, approved before the page is built; (b) follow the contract page with no mock-up · recommended: (a): it is the page
  with the most money on one screen · decided: (a) (owner, 2026-12-25)
- [DEC-5] **Settlement when the month's invoice is already entered** (Q-63 covered only a missing invoice) · options: (a) a covered
  excess blocks (`invoice_excess`); a mixed excess issues "Not checked" with the box, and the next review on Check and issue counts
  the issued charge (FR-7); (b) as a monthly bill: a mixed excess holds the settlement for a review. This needs the review to
  count a settlement that isn't recorded yet, since `bills.Review` builds its set from `toBill`; (c) always "Not checked" ·
  recommended: (a): a confirmed covered excess is the legal cap (Q-3), and an unclear one is what Q-63 (c) lets her release ·
  decided: (a) (owner, 2026-12-25)

- [DEC-6] **Amounts above 1,000,000,000 đ** (C3) · every payment, application and deposit entry is capped at 1,000,000,000 · options:
  (a) keep the cap per entry: the move-out applies at most that much, and the rest is applied with the existing apply form; refunds and
  credit returns above it are recorded as several entries; (b) refuse a move-out whose amounts exceed it; (c) raise the caps ·
  recommended: (a): no new rule and no refusal, and her amounts are a few million · decided: (a) (owner, 2026-12-25)

## 7. Acceptance

- [AC-1] A contract with rent 3,100,000, flat electricity, metered water, a per-room fee, two people and one vehicle moves out on
  16 January (January 31 days, December billed). The settlement has rent 1,500,000 (15 days), usage from December's to January's
  reading, and the fees at full price, matching a hand calculation. With a rent override for January ("part of the month", 1,200,000)
  the rent line shows 1,200,000 beside the normal 1,500,000. With an electricity meter replacement on the final reading, usage is
  old final − previous + final − new start. The room is free from 16 January. No January monthly bill can be
  issued — FR-1, FR-2, FR-12, Q-72
- [AC-2] Move-out on 1 February with January billed and no deduction → no bill, the move-out recorded; with a cleaning deduction → a
  bill with one line. With January unbilled → `months_unbilled` lists January — FR-1, FR-4, FR-9, Q-66
- [AC-3] Deposit 5,000,000, balance after the settlement 2,000,000 → 2,000,000 applied, held 3,000,000, refund recorded 3,000,000
  in cash → held 0. Deposit 1,000,000, balance 2,000,000 → 1,000,000 applied, 1,000,000 left on Who owes, payable. A refund 1 đ above
  held → 409. Two concurrent refunds that together overdraw → one passes — FR-8, FR-13, §4 Money
- [AC-4] Credit 800,000 before a settlement of 500,000 → balance −300,000, "Credit to hand back 300,000 đ"; a credit return of
  300,000 → balance 0; 300,001 → 409; reversed → balance −300,000 again — FR-14
- [AC-5] Notebook mode, existing contract: the page shows the notebook line and no deposit amount for it; Move out without the tick
  → `notebook_unchecked`; with it → stored on the move-out — FR-4, FR-15
- [AC-6] No invoice for January and a family's comparison held (part month): the electricity line shows "Not checked" with both
  reasons; without the box → `electricity_unconfirmed`; with it → issued, the snapshot says not checked. Entering January's invoice
  below the issued covered charges then blocks the other rooms' January bills under it. `metered_tiered` in a part month → held, no
  box offered — FR-6, FR-7, DEC-5
- [AC-7] Invoice already entered: the settlement's covered charge puts the building 1 đ over → blocked `invoice_excess`. A family's
  charge makes a mixed excess → "Not checked" with the box; once issued, the review on Check and issue lists it among the issued
  charges — FR-6, FR-7, DEC-5
- [AC-8] Move out twice with one request id, and concurrently from two sessions → one move-out, one settlement bill, one application.
  The same request id with another date, deduction or box → 409. A void retried with the same request id reverses nothing twice. A reading changed after the page → 409 with the new page — FR-8, FR-11, §4
- [AC-9] Dates: tomorrow → 422; the start date → 422; inside January with a live January bill → 422 until it is voided; before a
  scheduled rent change → refused until withdrawn — FR-10
- [AC-10] Void the settlement with a refund live → 409; after reversing the refund → the bill voided, the application reversed (held
  back to 5,000,000), `moved_out_on` cleared, the January readings unlocked, the room let again. Undo when a new contract starts on
  20 January (or is booked) → 409; after the room is archived → 409. Undo of a move-out with no bill works the same way — FR-16
- [AC-11] After move-out: any reading, a received deposit, a rent, vehicle, occupant or EVN change, cancel, delete (also with no
  bill), and a void or adjustment of December's monthly bill → refused by the route and by a direct insert, update or delete as
  `app`. A payment, an adjustment on the settlement bill and a share link → allowed.
  The contract shows on Who owes, with its representative, while it owes. After a credit return of the whole credit, reversing the
  payment that made it → 409, and no bill shows a negative paid amount — FR-12, FR-14, §5
- [AC-12] A paper-settled contract: no Move out offered; after undoing the paper settlement, Move out works. A direct insert of a
  move-out on a paper-settled contract, or a paper settlement on a moved-out one → refused — FR-17, §3 Data
- [AC-13] Every change writes one activity log entry in its transaction; the log, snapshot and server log hold no name, phone or ID
  number. Migration 13 runs down and up on an empty database, and its Down is refused while any `move_outs` row, `settlement` bill,
  `refunded` entry or `credit_return` payment exists (as migrations 10 to 12) — FR-18
- [AC-14] Every new text exists in both languages (the missing-text test) — FR-19
- [AC-15] Signed out → login. Landlord A with B's contract, bill, move-out, deposit entry or payment ids on every new route → 404 and
  no change to B's data. Admin → 404. A cross-site POST → 403 — §5
- [AC-16] The move-out page at 360×680, 768×1024 and 1024×768 in both languages matches the approved mock-up (DEC-4) — OUT-1

## 8. Trace check

- [x] every FR points to an OUT · every AC proves an FR, a "now" edge case, or a DEC · every "now" edge case has an AC (input
  grouping: AC-3 and AC-4 use grouped amounts; a failure halfway: AC-8's concurrent run plus the single transaction of FR-8)

## For the PLAN

- Update `domain.md` §6 and §8 (the settlement month, Q-63 to Q-72), `database.md` (the tables above), `ux.md` (Move-out row 10).
- Migration 13 extends `contracts_rules`, `bills_rules`, `deposit_entries_rules`, `deposit_held`, `readings_rules`, the payment
  rules, the balance, and the deferred `moved_out_on` check (migration 5's `shortcut:`). Prove them under `app` and RLS first.
- `bills.calculate` gains the settlement mode (move-out date, deductions, the relaxed electricity reasons). The cap check's issued
  charges must count a settlement's line (FR-7); verify, don't assume.

## 9. Revision 3 (from the PLAN-10 review, 2026-12-25)

- C1: `move_outs.deductions` stores the deductions (codes and amounts), so a replay compares them (FR-11).
- C2: the move-out's deposit application names the move-out (`deposit_entries.move_out_id`), instead of `move_outs` naming the
  application: `move_outs` is insert-only and is written before the application.
- C3: DEC-6 on amounts above the 1,000,000,000 cap.
- C4: a credit return's method is cash or transfer, by a CHECK.
- C5: Move out is disabled while a final reading is unsaved, saving or in conflict, and the preview reloads after a save, once she
  has left the fields (FIX-19).
- C6 (owner, 2026-12-25, from the C-10-003 review): the move-out page takes the deductions in its query too, so "Recalculate"
  shows them in the preview before Move out; a changed date or deduction disables Move out until recalculated.

