# INTENT-07: Payments and who owes

Status: Approved 2026-12-25
Roadmap: ROADMAP-01 row 7
Asked by: the owner · Written: 2026-12-25 · Approved: 2026-12-25 (revision 2, after one review; §5 answered by the owner, all as the defaults)

## 1. Problem today

- [PRB-1] Bills go out from the app (row 6), but the money that comes back is still written in the notebook. The app can't say
  what a renter still owes, so she has two places to check and they drift apart.
- [PRB-2] Renters often pay part now and the rest later, in cash or by transfer (`RENT_ROOM_KICKOFF.md` §8). Working out what is
  left across several months, a voided bill or an adjustment is where paper mistakes happen.
- [PRB-3] To know who still owes she reads every room's page in the notebook. The brief's third goal is to see it in one tap.
- [PRB-4] A payment typed wrongly, a double tap or a lost signal must not change what anyone owes (hard rules: retries are safe,
  money changes are logged, nothing is edited).
- [PRB-5] Money held as a deposit can't settle a debt in the app yet: row 4 left "applied" for this row (Q-26), so a deposit used
  for an unpaid bill would have to be settled on paper.

## 2. Outcome: what "better" looks like

- [OUT-1] She records a payment for a contract: amount, cash or transfer, the day it was received. A partial payment leaves the
  right remaining debt, settled oldest bill first, and anything above the debt is credit for the next bill (`domain.md` §7).
  She can record it from Who owes, the Room page, the Contract page or a bill, so paying ahead works when nothing is owed yet
  ← PRB-1, PRB-2 · look at: roadmap row 7 "done when", the Room page and the bill page before and after
- [OUT-2] Balance is always calculated: issued bills + adjustments - payments; voided bills and their adjustments don't count. Each
  bill shows paid, partly paid (with what is left) or unpaid, worked out oldest first; nothing stored can disagree with the balance
  ← PRB-2 · look at: a void after a payment, a payment spread across two months
- [OUT-3] "Who owes" (Còn nợ) is one tap from Home: every contract that owes money, with the amount and the oldest unpaid month.
  One tap on a row opens a payment with the full amount already filled in (`ux.md` §3 step 7). Home shows how many owe and the
  total ← PRB-3 · look at: Who owes and Home on her iPad and a 360 px phone in both languages
- [OUT-4] A wrong payment is corrected by a reversal that names it, at most once, never by editing or deleting. A double tap, a
  retry after a lost response or two devices at once record one payment and one log entry ← PRB-4 · look at: the retry and
  concurrency tests, the activity log
- [OUT-5] She can apply deposit money held in the app to a debt. It creates a payment of type "deposit" linked to its deposit entry,
  never more than the deposit held or the debt, even when two requests arrive together. Reversing it puts the money back in the
  deposit. The two sides are reversed together, in one step, from either page; neither can be reversed alone. A received or
  opening deposit can't be reversed if that would leave less held than has been applied (received 3M, applied 1M: reversing the
  3M is refused until the application is reversed) ← PRB-5 · look at: the Contract page's deposit held and the balance before and
  after
- [OUT-6] Every payment, reversal and deposit application is logged in the same transaction, as rows 4 to 6 log money: the
  entry with its amount, who and when (`log_change()`). The balance is not stored anywhere, the log included; it is calculated
  from the entries (`database.md` §Payments). No names, phones or ID numbers in the activity log or the server log. Another landlord can't see or record her
  payments ← hard rules · look at: the activity log, the server log, the isolation test on every new route

## 3. Who and what it touches

- People: the landlord (her first). Renters pay her as they do today; they see nothing new until row 9. Admin sees none of it.
- Data: new `payments` (`database.md` §Payments), and deposit entries of type `applied`. **Money:** the row that turns bills into
  debt. No personal data is added.
- Existing code this row must change (earlier rows left these here):
  - Deposits (row 4, `internal/rental/deposits.go`: `held()`, `ReverseDeposit`; `deposit_entries_rules` in
    `00005_contracts.sql`): a new `applied` type; `held()` subtracts it; a reversal is refused if it would leave less held than
    applied; reversing an application also reverses its payment. SPEC-04 FR-5 left the overdraw race to this row.
  - Paper move-out (row 4, Q-27; row 6 added the live bills and adjustments): the confirmation shows the balance (bills +
    adjustments - payments) instead of the bill list alone, and its stale-amount check covers payments and deposit applications.
    A settled contract's balance is frozen and left out of Who owes.
  - Until row 10 every move-out is a paper settlement (`contract_move_out_agrees`), so there is no "moved out, not settled"
    contract. A paper-settled or cancelled contract takes no new payment, payment reversal or deposit application; she undoes the
    paper settlement first (as SPEC-06 DEC-6 does for bills).
  - Cancel contract (SPEC-04 FR-12 "rows 6–7 add: no live bill, balance 0"): also refused while the contract has a payment that
    isn't reversed. Delete: refused once any payment exists.
  - The bill page (row 6) "what is left to pay" uses payments; the Room and Contract pages show the balance and the payments.
  - Adjustments (SPEC-06, "refused below 0; credit is row 7"): see Q-49.

## 4. Out of scope

- Move-out settlement, deposit refunds and the final balance: row 10. A move-out before then is still settled on paper (Q-27).
- Bill page for renters, VietQR, sharing, the previous balance on a shared bill: row 9.
- Bank webhooks or matching transfers automatically: not in v1 (brief). She records each payment by hand.
- Debt and credit from before the app: stay in the notebook (Q-15).
- CSV of payments: row 11.

## 5. Open questions (answered before the SPEC)

One per message, in this order. Each has a default; the owner may answer "all defaults".

- [Q-45] A payment larger than what is owed, or with nothing owed yet (paying ahead)? Default: allowed, up to 1,000,000,000 đ; the
  part above the debt is credit for the next bill. Saving it takes a second step from the server, "X đ will be kept as credit:
  confirm", which works without JavaScript and catches 30.000.000 typed for 3.000.000 → answer: the default (owner, 2026-12-25)
- [Q-46] Which day can a payment be dated? Default: today in Asia/Ho_Chi_Minh unless she changes it; not in the future, and not
  before the first day of the contract's first app month (earlier money is the notebook's, Q-15), except that today is always
  allowed, so a renter can pay ahead before a first app month that starts next month. A deposit application is dated today and
  can't be changed → answer: the default (owner, 2026-12-25)
- [Q-47] A free-text note on a payment? Default: none in this row: method and date only. A note can carry names, and the activity
  log copies the whole row (the same reason SPEC-04 DEC-5 and SPEC-06 used fixed reasons). This default disagrees with
  `database.md` §Payments, which lists a `note` column: approving it drops `note` from `database.md` → answer: the default (owner, 2026-12-25)
- [Q-48] Applying a deposit to a debt: in this row, and when? Default: yes, at any time during the contract, at most the smaller
  of the deposit held and the balance owed. A deposit kept in the notebook can't be applied. Refunds stay in row 10. Voiding a
  bill after a deposit was applied stays allowed as usual: the money becomes credit on the contract (3M applied to a voided bill,
  or 200k if it is reissued at 2.8M), and she can reverse the application to put it back in the deposit → answer: the default (owner, 2026-12-25)
- [Q-49] Can a negative adjustment now go below the bill's amount and leave credit? Default: no, keep row 6's refusal: an
  adjustment corrects one bill, and credit only comes from payments → answer: the default (owner, 2026-12-25)
- [Q-50] Who is on "Who owes", and in what order? Default: every contract with a balance above 0; cancelled and paper-settled
  contracts left out. Grouped by building (heading only with two or more), oldest unpaid month
  first, then room. Contracts with credit are not listed; their credit shows on the Room page → answer: the default (owner, 2026-12-25)
- [Q-51] Does the bill page (row 6) show the renter's earlier debt? Default: yes, as information below the total, never as a line,
  calculated now: "Older bills still unpaid: X đ" counts only bills for months before this one, so an older bill never calls a
  newer month's debt "older"; then the contract's whole balance, or "Credit: X đ". Bills stay frozen; the shared bill in row 9
  reuses it → answer: the default (owner, 2026-12-25)

## 6. For the SPEC (not blocking the intent)

- Reversing a deposit application: one transaction that writes the payment reversal and a deposit reversal, both linked; how the
  database refuses a lone reversal of either side.
- The overdraw race on deposits (SPEC-04 FR-5 left it here): lock order with bills (invoice → contract → bill, PLAN-06 §4).
- A retry with the same request id and different details gets 409 (`database.md` §Payments).
