# INTENT-10: Move-out settlement

Status: Approved 2026-12-25 (revision 2)
Roadmap: ROADMAP-01 row 10
Asked by: the owner · Written: 2026-12-25 · Approved: 2026-12-25 (§5: Q-63 (c), the rest as the defaults)

## 1. Problem today

- [PRB-1] When a tenant moves out, the app can only mark the contract "settled on paper" (row 4, Q-27). She works out the last
  month's rent, usage and fees in the notebook, and the app never bills the move-out month (SPEC-06 FR-2). Her notebook and the app
  disagree for that contract, and a mistake in the part-month arithmetic is hers to catch (`domain.md` §6, §8).
- [PRB-2] The deposit she recorded in the app (rows 4 and 7) can only be applied to a debt. She can't record handing the rest back,
  so the app keeps showing it as held, or she freezes it with a paper settlement (`domain.md` §8, Q-26).
- [PRB-3] Deductions at move-out (damage, cleaning) have nowhere to go, and nothing shows what is left to refund or still owed after
  them (`RENT_ROOM_KICKOFF.md` §3 item 9).
- [PRB-4] Under the account's notebook mode (Q-16), the old deposit is not in the app. If the move-out screen showed a refund without
  it, she might pay back the wrong amount (`ux.md` First setup, INTENT-04 PRB-3).

## 2. Outcome: what "better" looks like

- [OUT-1] From the contract, one move-out page takes the move-out date and the final meter readings, then shows the settlement bill:
  rent for the days stayed (move-out day not counted, Q-7), usage since the last reading, the fees and any deductions ← PRB-1, PRB-3 ·
  look at: roadmap row 10 "done when", a mid-month move-out checked against hand arithmetic
- [OUT-2] Under the bill, the page shows the balance (this bill plus anything still unpaid), the deposit held in the app, and the
  result: the refund to hand back, or the debt that remains. Issuing it applies the deposit to the debt; she records the refund when
  she pays it ← PRB-2 · look at: the move-out page, then the contract's deposit entries and Who owes
- [OUT-3] When the old deposit is in the notebook, the page says so, never shows it as 0, and asks her to settle it by hand before
  finishing ← PRB-4 · look at: the move-out page of an existing contract in notebook mode
- [OUT-4] Issued once: a double tap or retry never makes a second settlement bill, deposit application or refund, and the refund never
  exceeds what is held, even with two requests at once. Every money change is in the activity log ← PRB-2 · look at: the concurrency
  and retry tests, the activity log
- [OUT-5] After move-out the room is free from the move-out day, the contract shows "moved out on <date>" with its settlement, and
  landlord B never sees or changes A's settlement ← PRB-1 · look at: the building list, the Room page, the isolation tests

## 3. Who and what it touches

- People: the landlord (records the move-out, deductions, refund). The tenant is affected (last bill, refund) but doesn't use it.
  Admin sees none of it.
- Data: **money**: a `settlement` bill (`domain.md` §6, `database.md` "a settlement is unique per contract"), deposit applications and a
  new `refunded` deposit entry, deductions. Final readings. `contracts.moved_out_on`, which today only a paper settlement sets
  (migration 5 marks this as a shortcut for row 10). No new personal data.
- A new contract state, **moved out (settled in the app)**, apart from "settled on paper". Today `contract_settled(id)` freezes a
  contract completely: no bill, payment, reversal, deposit entry or link, and it leaves Who owes. A contract moved out in the app is
  different. The room is free from `moved_out_on`, and it takes no new monthly bill, reading or received deposit. It still takes
  payments and their reversals, the deposit refund and its reversal, and a share link to the settlement bill. It stays on Who owes
  while its balance is above 0.
- Existing code this row changes: the contract and move-out pages, readings (a final reading inside a month), bill calculation and
  issuing (the move-out month), deposits (refund), Who owes, and the share link (row 9) for a settlement bill.

## 4. Out of scope

- Paper settlements made before this row: they stay as they are, and the existing undo still works. Whether new ones can still be
  made is Q-71.
- Transfers sent automatically, a QR code for the refund, a printed settlement: not in v1 (brief, INTENT-09 §4).
- Moving a tenant to another room in one step: record a move-out, then a new contract.
- Deleting old tenants' data: Q-12, not on this roadmap.

## 5. Open questions (answered before the SPEC)

One per message, in this order. Each has a default except Q-63, which is a money and legal rule with options. The owner may answer
"all defaults". Revision 2 (2026-12-25) applies the owner's review of revision 1.

- [Q-63] Electricity in the move-out month. Two existing rules block a settlement bill with electricity: it waits for the building's EVN
  invoice (Q-17), and every move-out month is a part month, so a family's EVN comparison is held (Q-19). The tenant leaves today.
  Options: (a) the settlement waits like a monthly bill, and the refund waits with it, possibly for weeks · (b) the settlement issues
  without the invoice or the comparison, and is counted when the invoice arrives · (c) she issues it with electricity "not checked" after
  confirming that on screen. This is an exception to Q-17 and to `domain.md` §4 ("a warning acknowledgement alone never releases a
  blocked or held bill"), for the settlement bill only. When the invoice arrives, the settlement counts as an issued covered charge, as
  in Q-43: if issued charges exceed the invoice, the other rooms' monthly bills under it are blocked until she voids and reissues one,
  never just warned. (c) applies only to `flat` electricity, whose price is final and needs no VAT rate. A `metered_tiered` charge with
  no price (a part month under Q-19, or no VAT rate under Q-2) stays held, and that settlement waits as in (a). Recommendation: (c) →
  answer: (c), "not checked" for move-out electricity (owner, 2026-12-25)
- [Q-64] Fixed fees in the move-out month (per room, per person, per vehicle). Default: full price, as in the move-in month (Q-44).
  Only when the contract has at least one day in that month. A move-out on day 1 has none (Q-7), so it bills no rent and no fixed
  fees for that month → answer: the default (owner, 2026-12-25)
- [Q-65] Which deductions? Default: fixed reasons with an amount, no free text (as Q-47): damage or repairs, cleaning, other unpaid fee.
  Each is a line on the settlement bill → answer: the default (owner, 2026-12-25)
- [Q-66] Earlier months that have no bill yet (she moves out on 3 January before December is issued). Default: the move-out page lists
  them, and the settlement can't issue until they are issued (or are before the first app month) → answer: the default (owner, 2026-12-25)
- [Q-67] Applying and refunding the deposit. Default: issuing the settlement applies the deposit held to the whole balance, up to the
  smaller of the two (as Q-48). The rest of the deposit is refunded with its own `refunded` entry, cash or transfer. It is dated the
  day she pays it, not before the move-out day and not after today, and never more than the deposit held. Any debt left over stays
  on Who owes and takes payments as usual → answer: the default (owner, 2026-12-25)
- [Q-68] Credit left after the settlement (the renter paid ahead in row 7, so the balance is still below 0). A deposit refund can't
  return it: that money isn't held as a deposit. Default: the page shows it on its own line, "Credit to hand back: X đ". She records
  handing it back with a "credit returned" entry, cash or transfer, which brings the balance to 0. The entry is logged and can be
  reversed once by a linked entry, as payments are → answer: the default (owner, 2026-12-25)
- [Q-69] Mistakes after settling. Default: the settlement bill can be voided and reissued like any bill. Before the void, any recorded
  refund or credit return must be reversed first. The void reverses the automatic deposit application in the same transaction, so
  the deposit is held again, and it clears the move-out. Refused (409, with the reason) when a later contract that isn't cancelled
  exists in the room, started or still to come, or when the room has been archived since (as SPEC-04 FR-11) → answer: the default (owner, 2026-12-25)
- [Q-70] Move-out date and an empty settlement. Default: today or earlier, never a future date. It must be after the start date, on or
  after day 1 of the first app month, and after the month of the last live monthly bill. So it is on or after day 1 of the month
  after that bill, as `paper_settlements_rules` checks today. To move out inside a billed month, she voids that month's bill first.
  When nothing is left to charge (a day-1 move-out with no usage since the last reading and no deduction), no settlement bill is made
  (a bill needs at least one line, `bill_lines_add_up`). The move-out, the deposit refund and the credit return are still recorded →
  answer: the default (owner, 2026-12-25)
- [Q-71] New paper settlements after this row. Default: "settle on paper" is no longer offered for a new move-out; the move-out page
  replaces it. Existing paper settlements stay and can be undone, and the contract can then move out in the app. Any move-out falls on
  or after the first app month, so the app can always settle it → answer: the default (owner, 2026-12-25)
- [Q-72] On the settlement bill: rent override (row 6, reason "part of the month") and meter replacement on the final reading (row 5).
  Default: both allowed, as on a monthly bill → answer: the default (owner, 2026-12-25)

