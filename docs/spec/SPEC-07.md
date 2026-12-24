# SPEC-07: Payments and who owes

Status: Approved 2026-12-25 (revision 2, after one review)
Approved by the owner on 2026-12-25: DEC-1 (a), DEC-2 (a), DEC-3 (a); §4 as proposed.
Intent: docs/intent/INTENT-07.md (approved 2026-12-25; Q-45 to Q-51 as the defaults)

## 1. Research (sources + date, all checked 2026-12-25)

- Law: none added. Payments are the landlord's own record; nothing here is an invoice or a tax document (CSV is row 11).
- PostgreSQL 19: the contract row lock (`SELECT … FOR UPDATE`) that bills, adjustments, deposits and settlements already take
  serializes every money change on one contract ([explicit locking](https://www.postgresql.org/docs/19/explicit-locking.html#LOCKING-ROWS)).
  A deferred constraint trigger (`CREATE CONSTRAINT TRIGGER … DEFERRABLE INITIALLY DEFERRED`, already used by
  `contract_move_out_agrees` and `bill_lines_add_up`) checks at commit that a deposit application and its payment, and their
  reversals, were written together ([CREATE TRIGGER](https://www.postgresql.org/docs/19/sql-createtrigger.html)). The oldest-first
  split is a running sum, `sum(…) OVER (ORDER BY …)` ([window functions](https://www.postgresql.org/docs/19/tutorial-window.html)),
  or the same loop in Go. No new library, no HTMX: plain forms with redirect after POST, as rows 3 to 6.
- Our own code: `rental.held`, `AddDeposit`, `ReverseDeposit`, `lockContract`, `open`, `current`, `CancelContract`, `Deletable`,
  `Settle`, `firstMonth` (`internal/rental`); `deposit_entries_rules`, `contract_settled` (migration 5); `bills.ForContract`, the
  bill page's "To pay", `liveBills` and `seenBills` (row 6); `log_change()`; `testdb.AssertOtherLandlord404`.
- How payment features fail: a double tap or a retry records a payment twice; two devices apply the same deposit twice and overdraw
  it; a reversal of a received deposit leaves less held than was already used; one side of a deposit application is reversed and
  the other isn't; a payment is "assigned" to a bill in a stored column that disagrees with the balance after a void; an extra zero
  in the amount (30.000.000 for 3.000.000) passes silently; a free-text note carries a name into the log; a settled contract's
  frozen balance changes. Each has an FR below.

## 2. Requirements

### Balance

- [FR-1] **Balance** of a contract = the totals of its live bills + the adjustments on those bills − payments + payment reversals.
  Voided bills and their adjustments don't count (Q-42). Nothing stores a balance or which bill a payment paid. → OUT-2
- [FR-2] **Oldest first**: payments are spread over the live bills by period, then issue time. Each live bill is **paid**, **partly
  paid** (with what is left) or **unpaid**; a bill whose total with adjustments is 0 is paid. What is left after the newest bill is
  **credit**. A void, an adjustment or a reversal changes the spread at once, because it is recalculated every time. → OUT-1, OUT-2

### Recording a payment

- [FR-3] **Payment**: a contract, an amount (whole đồng, 1 to 1,000,000,000, dot grouping accepted as other money fields), a method
  (`cash` or `transfer`), and the day received. No note (Q-47). Under the contract row lock. → OUT-1
- [FR-4] **Date** (Q-46): defaults to today in Asia/Ho_Chi_Minh; not after today; not before the first day of the contract's first
  app month (`firstMonth`, SPEC-04 FR-6), except that today is always allowed. Checked in Go against the server's injected clock
  (`Config.Now`, as `readings.Save` and deposit entry dates), never `now()` in the database, so tests on a simulated date agree.
  → OUT-1
- [FR-5] **More than owed** (Q-45): when the amount is above what is owed (the balance, or 0 when the balance is 0 or credit), the
  server doesn't save it but shows the form again with "X đ of this payment will be kept as credit. Credit after it: Y đ" and a
  confirm button. X = amount − max(balance, 0), the part this payment adds; Y = amount − balance, the credit after it (200.000 đ
  credit and a payment of 500.000 đ: X 500.000, Y 700.000). The confirmation carries the X it showed; if it differs now, it asks
  again with the new figures. Works without JavaScript. → OUT-1
- [FR-6] **Where**: one payment page per contract, opened from Who owes (amount filled with the balance), the Room page, the
  Contract page and a live bill (amount filled with the balance when above 0, else empty). → OUT-1, OUT-3
- [FR-7] **Retries**: every payment, reversal and deposit application carries a `request_id` from its form. The same request again
  returns the original result, even after the confirmation step or after the deposit was used up; the same id with any other detail
  (contract, amount, method, date) gets 409. The replay check runs first, under the contract lock, **before** `confirm_credit`,
  `seen_held` and `seen_balance` are compared, so a retry after a lost response never asks again or fails as stale. A deposit
  application and its reversal store the form's one `request_id` on both rows they write (the deposit entry and the payment). Two
  simultaneous submissions of one request record one row per table and one log entry each. → OUT-4

### Correcting a payment

- [FR-8] **Reversal**: a payment is reversed by one entry that names it, has its amount and method, and is dated today. At most once;
  a reversal can't be reversed. No reason (DEC-2). The payment stays visible, marked reversed. Under the contract row lock.
  → OUT-4

### Deposits

- [FR-9] **Apply a deposit** (Q-48): from the Contract page, an amount of at most the deposit held in the app and at most the
  balance owed (above 0), filled with the smaller of the two. One transaction writes a deposit entry of type `applied` and a
  payment of method `deposit` linked to it, both dated today. A deposit kept in the notebook has nothing held in the app, so
  nothing can be applied. Two simultaneous applications that each fit but not together → one is refused. → OUT-5
- [FR-10] **Reverse an application**, from the payment or from the deposit entry: one transaction writes the payment reversal and a
  deposit `reversal` of the `applied` entry, linked to each other. Neither side can be reversed alone; the database refuses it at
  commit. → OUT-5
- [FR-11] **Held** = opening + received − applied − reversals of opening or received + reversals of applied, written once as the SQL
  function `deposit_held(contract uuid)` and called by `deposit_entries_rules()`, `contracts_rules()` (which today repeats the old
  sum inline, migration 10) and `rental.held()`, so the three can't drift. A reversal of an opening or received entry is refused
  when held would go below 0 ("reverse the deposit used for the bill first"). The database refuses any deposit entry that leaves
  held below 0. This closes the overdraw race SPEC-04 FR-5 left here. → OUT-5
- [FR-12] **Void after an application** stays allowed as in row 6; the money becomes credit. She can reverse the application to put
  it back in the deposit (Q-48). → OUT-5

### Closed contracts

- [FR-13] **Cancelled or paper-settled**: no payment, reversal or deposit application, by the route and by a direct insert (as
  `deposit_entries_rules`). Its balance is therefore frozen; undoing the settlement opens it again. → INTENT-07 §3
- [FR-14] **Cancel** (SPEC-04 FR-12) is also refused while the contract has a payment that isn't reversed. **Delete** is refused once
  any payment exists, reversed included (`Deletable`, and a `RESTRICT` key). → INTENT-07 §3
- [FR-15] **Paper move-out confirmation**: shows the balance (or credit) as a line, under the live bills row 6 lists, instead of
  "No bills in the app yet" when there are none. Its stale-page guard also covers payments: a payment, reversal or application
  since the page was shown → 409 with the new amounts. A settled contract shows its frozen balance as "settled on paper on <date>".
  → INTENT-07 §3

### Screens

- [FR-16] **Who owes** (`/owes`, Còn nợ), one tap from Home (Q-50): every contract with a balance above 0 that is neither cancelled
  nor paper-settled. Grouped by building (a heading only with two or more), oldest unpaid month first, then room name. Each row: room,
  representative today, balance, oldest unpaid month; the row opens the payment page. Buildings in name order. Empty → "Nobody owes
  money". Contracts with credit are not listed. → OUT-3
- [FR-17] **Home**: "N rooms owe X đ" linked to Who owes, or "Nobody owes money"; before setup, as row 1 left it. → OUT-3
- [FR-18] **Bill page** (Q-51), live bill: its status (paid, X đ left, unpaid) beside "To pay"; below, as information and never as a
  line: "Older bills still unpaid: X đ" counting only live bills of earlier months, when above 0; then the contract's balance or
  "Credit: X đ"; and "Record a payment". A voided bill shows none of these. → OUT-1, OUT-2
- [FR-19] **Contract page**: balance or credit, the payments newest first (amount, method, date, reversed or not, a reverse button),
  and the "apply deposit" form when FR-9 allows it. Deposit entries of type `applied` show "used for the bill" with their reverse
  button (FR-10). **Room page**: the current contract's balance and "Record a payment". → OUT-1, OUT-5

### Logging

- [FR-20] `log_change()` on `payments` (deposit entries are logged already), in the same transaction: the inserted row with amount,
  method, date and who. No table here holds a name, phone, ID number or free text. The server log gets ids and reason codes only.
  → OUT-6

## 3. Design

### Data (migration 11)

| Table | Main columns | Keys and constraints |
|---|---|---|
| `payments` L | contract_id, amount, method (`cash`, `transfer`, `deposit`), received_on, reverses_id, deposit_entry_id, request_id, recorded_by, at | amount 1–1,000,000,000; unique (landlord_id, request_id); `reverses_id` unique, (landlord, contract, reverses_id) composite key so it names a payment of the same contract, not itself a reversal, same amount and method (trigger); `deposit_entry_id` unique, (landlord, contract, deposit_entry_id) composite key to `deposit_entries`, so it can't link another contract's entry, present exactly when method is `deposit`; insert only for `app`; `RESTRICT` to contracts; no insert on a cancelled or settled contract (trigger). The date bounds of FR-4 are checked in Go, not here: they need the clock |
| `deposit_entries` (changed) | type gains `applied` | gains unique (landlord_id, contract_id, id), as `readings` in migration 10; `applied` has no `reverses_id`; a reversal may name an `applied` entry; held never below 0 after an insert, by `deposit_held()` (trigger, FR-11) |

- A deferred constraint trigger on both tables checks at commit (FR-10):
  - a `deposit` payment that isn't a reversal links an `applied` entry of the same contract with the same amount, and every
    `applied` entry has exactly one such payment;
  - a reversal of a `deposit` payment links the deposit `reversal` of that payment's `applied` entry, same amount, and every
    reversal of an `applied` entry has exactly one such payment.
- `contracts_rules()` calls `deposit_held()` instead of its inline sum.
- **Down** refuses while any `payments` row or `applied` entry exists (FORCE lifted to see every landlord, an exception rolls the
  whole Down back, as migration 10's Down), then restores migration 10's `contracts_rules()`, migration 5's
  `deposit_entries_rules()` and the type check, and drops `deposit_held()`.
- `held()` in Go and the trigger use the same sum (FR-11). Balance and the oldest-first spread are calculated, in one place in Go
  (a `payments` package or `bills`, PLAN decides), used by Who owes, Home, the bill, Room, Contract and move-out pages.
- Lock order stays PLAN-06 §4: invoice → contract → bill. Payments and deposit actions take the contract row only.

### Screens and routes

Every route under the landlord session, cross-origin check on POST, 404 for another landlord's ids.

| Route | What | Errors |
|---|---|---|
| `GET /owes` | Who owes (FR-16) | |
| `GET /contracts/{id}/payments/new` | Payment form, amount filled per FR-6. `from` is one of the fixed codes `owes`, `room`, `contract`, `bill` (with `bill={id}`, which must be a bill of this contract); anything else falls back to `contract`. No URL is taken from the request | 404 |
| `POST /contracts/{id}/payments` | `amount`, `method` (`cash`, `transfer` only), `received_on`, `request_id`, `confirm_credit`, `from`, `bill` (FR-3 to FR-5) | 303 to the page `from` names (Who owes, Room, Contract or the bill); 200 confirmation (FR-5); 409 closed, request reused; 422 bad amount, method (`deposit` included) or date |
| `POST /payments/{id}/reverse` | `request_id` (FR-8; a `deposit` payment goes through FR-10) | 303 to the Contract page; 409 already reversed, a reversal, closed |
| `POST /contracts/{id}/deposits/apply` | `amount`, `request_id`, `seen_held`, `seen_balance` (FR-9) | 303 to the Contract page; 409 above held or balance, closed, changed; 422 |
| `POST /contracts/{id}/deposits/{eid}/reverse` (exists) | an `applied` entry goes through FR-10; an opening or received one is refused below held (FR-11) | 303 to the Contract page, as now; 409 |

A 4xx keeps what she typed and shows the reason beside the field.

## 4. Edge cases (approved as proposed, owner 2026-12-25)

| Category | Case here | Proposed |
|---|---|---|
| Input | `3.000.000`, `3000000`, empty, 0, negative, above 1,000,000,000, letters | now: grouping accepted; the rest 422 |
| Input | A date in the future, before the first app month, not a date | now: 422 (FR-4) |
| Duplicates | Double tap, retry after a lost response, retry after the confirmation step | now: FR-7 |
| Two at once | Two devices record different payments for one contract at once | now: both recorded (they are two payments); the balance is right |
| Two at once | Two deposit applications that fit alone, not together; an application racing a void or an adjustment | now: contract lock, FR-9 |
| Two at once | A reversal of a received deposit racing an application | now: one is refused, held never below 0 (FR-11) |
| Failure | The response is lost after the commit | now: the retry returns the original (FR-7) |
| Permissions | Signed out; another landlord's contract, payment or deposit entry id | now: login, 404, no change |
| Lifecycle | Void a bill that payments covered | now: the money moves to the next bill or becomes credit (FR-2) |
| Lifecycle | Settle on paper with debt or credit; undo the settlement | now: frozen, then open again (FR-13) |
| Lifecycle | Cancel with payments, delete with a reversed payment | now: refused (FR-14) |
| Money | Pay exactly the balance; 1 đ more; pay with nothing billed | now: exact → no confirmation; 1 đ more → confirm 1 đ credit; nothing billed → confirm all as credit |
| Money | A payment spread over three bills; partial on the oldest | now: FR-2 |
| Money | Bill total 0 | now: shown paid |
| Money | Credit, then a new bill is issued | now: the credit pays the new bill first (oldest first) |
| Time | A payment on 2 January for December's bill | now: allowed; the date is only the record, the spread is by bill period |
| Time | First app month next month, a renter pays today | now: allowed, today (FR-4) |
| Time | Payments dated before move-in of a new contract | now: today only (FR-4) |

## 5. Security

- Who: the signed-in landlord only; Admin has no landlord context. RLS forced on `payments`, composite keys to contracts and deposit
  entries, so a payment can't name another landlord's contract or entry. Every new route gets the other-landlord 404 test; the table
  list and grant tests cover `payments`.
- Personal data: Who owes and the bill page show the representative's name, looked up when shown; `payments` stores none, and has
  no free text (Q-47).
- Abuse: a crafted `confirm_credit` (recalculated, never trusted); a crafted `deposit` method on the payment form (refused, only FR-9
  writes it); a crafted reversal of one side of an application (refused at commit); a crafted amount above held or balance (409);
  a payment on a settled or cancelled contract by a direct insert (refused by the trigger).

## 6. Decisions (the owner decides)

- [DEC-1] **How the new screens look** (Who owes, payment form, payments on Contract and Bill) · options: (a) extend the HTML mock-up
  with invented data (`docs/mockups/payments.html`, sharing `app.css`) as the first card after the tests, approved before the pages
  are built, as row 6's DEC-7; (b) follow the bill and contract pages with no mock-up · recommended: (a): Who owes is one of the
  brief's three goals · decided: (a) (owner, 2026-12-25)
- [DEC-2] **A reason on a payment reversal** · options: (a) none, as deposit reversals in row 4: the reversal itself is the record;
  (b) fixed codes (typed wrong, wrong room, recorded twice, other) · recommended: (a); she re-records the right payment, and the log
  shows both · decided: (a) (owner, 2026-12-25)
- [DEC-3] **The representative's name on Who owes** · options: (a) room and name, as the bill page shows; (b) room only ·
  recommended: (a): she thinks of renters by name, and the page is behind her login · decided: (a) (owner, 2026-12-25)

## 7. Acceptance

- [AC-1] A contract with bills of 1.000.000 (Nov) and 1.200.000 (Dec), one adjustment −100.000 on Dec: a payment of 1.500.000 →
  balance 600.000; Nov paid, Dec "600.000 đ left"; the database holds no balance or bill link on the payment. A third bill: a
  payment spread over all three, partial on the newest. A bill with total 0 shows paid — FR-1, FR-2, §4 Money
- [AC-2] Void Nov after that payment → Dec paid, credit 400.000; reissue Nov at 900.000 → Nov paid, Dec "500.000 đ left" and no
  credit (corrected in PLAN-07 review: oldest first pays Nov's 900.000, then 600.000 of Dec's 1.100.000).
  Credit of 300.000, then a new bill of 1.000.000 issued → that bill "700.000 đ left" — FR-2, §4 Lifecycle, §4 Money
- [AC-3] Pay exactly the balance → saved at once; 1 đ more → confirmation "1 đ will be kept as credit", nothing saved until
  confirmed; a payment with nothing billed → confirmation for the whole amount; 200.000 credit and a payment of 500.000 → "500.000
  đ … Credit after it: 700.000 đ"; a crafted `confirm_credit` with a stale figure → asked again with the right one — FR-5, §4 Money
- [AC-4] Dates: today saved; tomorrow → 422; the day before the first app month → 422; first app month next month and today's date
  → saved — FR-4, §4 Time
- [AC-5] Amount inputs of §4 Input: grouped accepted, the others 422 with the typed value kept. A crafted `method=deposit` → 422,
  nothing saved. A crafted `from` or `bill` of another contract → the Contract page — FR-3, §3 Routes, §4 Input, §5
- [AC-6] The same request twice, and concurrently from two sessions → one payment, one log entry; the same id with another amount →
  409; a retry of a confirmed overpayment after another payment → the original result, no second confirmation. Two different
  payments submitted concurrently for one contract → both saved, balance correct — FR-7, §4 Duplicates, §4 Two at once
- [AC-7] Reverse a payment → it shows reversed and the balance goes back; reverse again → 409; reverse the reversal → 409 — FR-8
- [AC-8] Deposit held 3.000.000, balance 1.000.000: the form offers 1.000.000; apply it → held 2.000.000, balance 0, one `applied`
  entry and one `deposit` payment linked, sharing the request id; 1.000.001 → 409; two concurrent applications of 1.000.000 on a
  balance of 1.500.000 → one refused; an application racing a void and racing an adjustment → serialized, never above the balance
  after the other commits. The same application retried after a lost response (held and balance now changed) → the original result,
  not 409; the same for a reversal of it. As `app`, a `deposit` payment linking another contract's entry, an opening entry, or an
  `applied` entry of another amount → refused — FR-7, FR-9, §3 Data, §4 Two at once
- [AC-9] Reverse the application from the payment, then (another one) from the deposit entry → each writes both reversals; inserting
  either reversal alone as `app` → refused at commit — FR-10
- [AC-10] Received 3.000.000, applied 1.000.000: reversing the received entry → 409; a direct insert of that reversal → refused; a
  reversal racing a new application → one refused, held never below 0 — FR-11, §4 Two at once
- [AC-11] Void the bill a deposit paid → credit; reverse the application → credit gone, held restored — FR-12
- [AC-12] A paper-settled and a cancelled contract: payment, reversal and application → 409 by the route and refused by direct
  insert; the settled contract's balance shows frozen; undo the settlement → a payment is accepted — FR-13
- [AC-13] Cancel with a live payment → 409; cancel after reversing it → allowed when nothing else blocks; delete with a reversed
  payment → 409 — FR-14
- [AC-14] Move-out page shows the balance line; a payment recorded after the page was shown → 409 with the new balance — FR-15
- [AC-15] Who owes with two buildings: only contracts above 0, not cancelled, not settled, credit not listed; order by oldest unpaid
  month then room; each row opens the payment page with the balance filled; empty → "Nobody owes money". Home shows count and total
  0 rooms owing → "Nobody owes money" on both; before setup, Home shows no owes line — FR-16, FR-17
- [AC-16] Bill page on Dec with Nov unpaid: "Older bills still unpaid" shows Nov only; on Nov, Dec's debt is not called older; a
  voided bill shows no status — FR-18
- [AC-17] Contract page lists payments newest first with reverse buttons and the apply form only when allowed; Room page shows the
  balance — FR-19
- [AC-18] Every payment, reversal and application adds its log entries in its transaction; the log and server log hold no name,
  phone or ID number; every new text exists in both languages (the missing-text test) — FR-20
- [AC-19] Signed out → login. Landlord A with B's contract, payment or deposit entry ids on every new route → 404 and no change in B's
  data. Admin → 404. Cross-site POST → 403. `app.landlord_id` unset → no rows. The grant and forced-policy tests cover `payments`.
  Migration 11 runs down and up on an empty database; Down with a payment present is refused and changes nothing; after Down,
  cancel with a held deposit is still refused by migration 10's rule — §5, §3 Data
- [AC-20] Who owes, the payment form and the Contract payments section at 360×680, 768×1024 and 1024×768 in both languages match the
  approved mock-up (DEC-1) — OUT-3

## 8. Trace check

- [x] every FR points to an OUT or INTENT-07 §3 · every AC proves an FR, a "now" edge case, or a DEC · every "now" edge case has an AC
  (two different payments at once: AC-6 runs them; first app month next month: AC-4)

## For the PLAN

- Update `domain.md` §7 (no note; reversal dated today) and §8 (applied entries, held formula), `ux.md` §2 and §3 step 7 (where the
  payment page opens, the credit confirmation), `database.md` §Payments (the columns above, `applied`, the pairing trigger).
- The migration adds `deposit_held()`, changes `deposit_entries` (type check, unique key, the held trigger) and
  `contracts_rules()`; prove under `app` and RLS first. `rental.held`, `ReverseDeposit`, `CancelContract`, `Deletable`, `Settle`'s stale guard and `TestLoginTableGrants` change.
