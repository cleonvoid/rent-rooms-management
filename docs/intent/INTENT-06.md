# INTENT-06: Bills: check, issue, adjust, void

Status: Approved 2026-12-24
Roadmap: ROADMAP-01 row 6
Asked by: the owner · Written: 2026-12-24 · Approved: 2026-12-24 (revision 2, after two reviews; §5 answered by the owner, all as the defaults)

## 1. Problem today

- [PRB-1] Once a month's readings are in (row 5), she still works out each room's bill by hand in the notebook: rent, electricity,
  water and fixed fees from the agreed deal. The app holds the readings, contracts, prices (rows 3 to 5) and the calculations
  (row 2), but nothing turns them into a bill, so she can't hand out a single number from the app.
- [PRB-2] Some bills must not go out as they are: a missing or unaccepted reading, a missing earlier month, an electricity rule or
  rate that isn't confirmed (Q-18, Q-19, Q-2), a flat charge above its confirmed comparison, or room charges that add up to more than
  the building's EVN invoice allows (Q-3, Article 12(5)(c)). Her building is mixed (family households and students or workers,
  `domain.md` §2), so whether the cap covers a charge is not always clear. Today nothing stops her, and an excess is noticed only if a
  renter complains.
- [PRB-3] Bills go out once and stay out. If she taps twice, or the signal drops while issuing, a second bill for the same room and
  month would double what the renter owes (hard rule: retries are safe).
- [PRB-4] Mistakes are found after a bill went out: a wrong reading, a forgotten discount, a fee she agreed to waive. Rewriting a bill
  that a renter already has makes her copy and theirs disagree (hard rule: issued bills never change).

## 2. Outcome: what "better" looks like

- [OUT-1] For a month, one screen lists every contract that needs a bill with its total and lines, problems first, and the bills
  already issued or voided for that month, so she can open them and see what already counts toward the invoice cap. Preview saves
  nothing ← PRB-1 · look at: Check and issue (`ux.md` §3 step 5) on her iPad and a 360 px phone in both languages
- [OUT-2] Each bill that can't go out says why, in words she understands, and what to do next ← PRB-2 · look at: the reasons next
  to skipped bills, the golden and invoice-cap cases in `domain.md` §5. Two kinds, kept apart on screen:
  - **Warning** (room check): a flat charge above a *confirmed* comparison shows both amounts. Her acknowledgement is logged and
    then the bill can be issued.
  - **Hold or block**: missing or unaccepted reading, missing earlier month, unconfirmed rule, rate or EVN facts, a comparison that
    can't be priced (Q-40), an invoice excess. No acknowledgement releases these. A problem holds that bill only; an invoice hold or
    block covers the bills under that invoice.
- [OUT-3] She enters the building's EVN invoice for the month when it arrives: total kWh and the amount **with VAT**, the same basis
  as the room charges. Until then the invoice check shows "not checked" (Q-17). A typo in the invoice can be corrected (Q-43)
  ← PRB-2 · look at: the invoice entry and the check result before and after it
- [OUT-4] **Mixed building** (roadmap row 6 "done when"): when the excess depends on which rooms the cap covers, the affected bills
  are held until she records which charges are covered and why; then the covered charges are checked again, and a covered excess
  is blocked. The review applies only to the charges it names, and goes into the bill's snapshot ← PRB-2 · look at: a mixed review
  with and without a recorded basis (`domain.md` §5)
- [OUT-5] One tap issues all ready bills exactly once and freezes what was used (readings, usage, counts, prices, tariff, VAT,
  comparison, review). A double tap, a retry or two devices at once never makes a second bill or lets two batches pass the invoice
  cap together. Issuing locks the readings it used (row 5's lock, proved end to end here); voiding unlocks a reading only when no
  other live bill uses it (a reading that is month M+1's previous reading stays locked while M+1's bill is live) ← PRB-2, PRB-3 ·
  look at: the retry and concurrency tests, a locked and an unlocked reading on the readings screen
- [OUT-6] On an issued bill she can add an adjustment with a reason (a retry counts once), or void it with a reason and reissue.
  Electricity corrections and adjustments on voided bills follow Q-41 and Q-42, so no correction can pass the invoice cap or count
  twice. A voided bill stays visible; an issued bill is never edited ← PRB-4 · look at: the Bill screen, the activity log
- [OUT-7] Rent on one bill can be overridden with a note before issuing (`domain.md` §6), shown on the bill next to the normal
  amount ← PRB-4 · look at: a bill with an override, the activity log
- [OUT-8] Every issue, void, adjustment, rent override, invoice entry or correction, acknowledgement, mixed review and reconciliation
  date is logged in the same transaction with the money before and after (`domain.md` §9) and who and when. No tenant name, phone
  or ID number goes into the activity log or the server log. Another landlord can't see or change her bills, invoices, reviews or
  adjustments ← hard rules · look at: the activity log, the server log, the isolation test on every new route
- [OUT-9] The Room page lists the contract's bills. Home shows how many bills are ready to issue for the earliest month that still
  has unissued bills, else the current month (December bills are often issued in early January) ← PRB-1 · look at: Home and Room

## 3. Who and what it touches

- People: the landlord (her first). Renters get the bill from her (sharing is row 9). Admin sees none of it.
- Data: new `bills`, `bill_lines`, `adjustments`, the EVN invoice (`evn_invoices`, moved here from row 5), room-check
  acknowledgements, mixed-building reviews and reconciliation dates (`database.md` §Bills). **Money:** the first row that charges
  anyone. Bills show the representative's name, which stays out of the logs.
- Existing code this row must change (row 4 left these for rows 6 and 7):
  - Cancel contract (`CancelContract`, `internal/rental/deposits.go:444`): also refused while the contract has a live bill
    (SPEC-04 FR-12). "Balance 0" waits for row 7.
  - Delete contract (`Deletable`, `deposits.go:473`): refused once any bill, voided included, or adjustment exists.
  - Paper move-out (`Settle`, `deposits.go:316`): refused when the move-out month or a later one has a live bill (Q-35: no bill
    for a paper-settled move-out month). A paper-settled contract takes no new bill, void or adjustment until the settlement
    is undone (SPEC-06 DEC-6, owner 2026-12-24). The confirmation page stops saying
    "No bills in the app yet" (`move_out.no_bills`) and lists the contract's live bills.

## 4. Out of scope

- Payments, balances and "who owes": row 7. A bill here shows no previous balance until then; "balance 0" on cancel waits too.
- Bill link, VietQR and sharing: row 9 (`bill_links` stays there).
- Settlement bills and the move-out month: row 10. A paper-settled contract gets no bill for its move-out month (row 5, Q-35).
- Her real rooms and prices: after row 8 (Q-20). Tests use invented numbers.

## 5. Open questions (answered before the SPEC)

One per message, in this order.

- [Q-6, rent half] Is rent on the month M bill for month M (the month the readings close) or for month M+1, in advance? Default:
  month M, as `open-questions.md` says ("that month's rent plus usage since the last reading"), prorated by days in the move-in
  month (the move-out month is row 10). No due date on the bill in this row → answer: the default; December's readings bill
  December's rent (owner, 2026-12-24)
- [Q-17] Can she issue bills before the building's EVN invoice arrives? Default: no for bills with electricity: they show "not
  checked" and wait for the invoice, because once issued an excess can no longer be blocked, only corrected (Q-3). Bills without
  electricity issue normally → answer: the default; electricity bills wait for the invoice (owner, 2026-12-24)
- [Q-41] Can an adjustment change an issued electricity charge? Default: no. Adjustments use a fixed list of reasons that has no
  electricity reason; a wrong electricity charge is voided and reissued, so it goes through both checks again → answer: the
  default (owner, 2026-12-24)
- [Q-42] What happens to an adjusted bill's adjustments when she voids it? Default: they stop counting with the bill (they stay
  visible). The void screen lists them, and she adds again on the replacement only what still applies, so nothing counts twice →
  answer: the default (owner, 2026-12-24)
- [Q-43] Can she correct a mistyped EVN invoice, and what if bills under it are already issued? Default: yes, logged. The check
  reruns at once. If issued covered charges now exceed the corrected invoice, issuing under that invoice is blocked and the excess is
  shown until she voids and reissues → answer: the default (owner, 2026-12-24)
- [Q-40] No VAT rate is seeded until the owner confirms 8% against her EVN invoice (SPEC-02 DEC-6), and no rate is confirmed from
  2027-01-01 (Q-2). Her electricity is a flat price, but the **room check** compares it with the tiered price, which needs a VAT
  rate (the invoice check does not). December's VAT window runs to 7 January, so without a 2027 rate December's comparison holds
  too (SPEC-02 FR-11). Even with rates, a room with missing EVN facts or a move-in month (Q-19) can't be compared (SPEC-02 FR-5).
  Row 6 also carries what SPEC-02 DEC-9 assigned to it: a held `vat_date_unconfirmed` bill shows the amount for each confirmed rate
  in the window, and asks for and stores the reconciliation date with who and when, which can't release the bill until Q-18 is
  answered. Default: a flat electricity bill whose comparison can't be priced is held with that reason (`ux.md` §3 step 5). **This
  could hold all her December and January electricity bills** until Q-2 and Q-18 are answered → answer: the default (owner,
  2026-12-24)
- [Q-5] Her real numbers. Default: not needed for this row; prices are final with VAT included (SPEC-02 DEC-3, SPEC-03 FR-5), and
  invented numbers are used until row 8 (Q-20). On approval, Q-5's "Blocks" in `open-questions.md` and row 6's "needs" in the
  roadmap move to row 8 → answer: the default (owner, 2026-12-24)
- [Q-14] Do the Vietnamese words sound right to her (decide by row 6)? Default: use `domain.md` §1 as it is ("phiếu tiền phòng",
  "chốt phiếu", "hủy phiếu", "điều chỉnh") → answer: the default (owner, 2026-12-24)

## 6. For the SPEC (not blocking the intent)

- Which months can be billed: one bill per contract and month once the month's readings are usable, the previous month too (Q-38).
- Reasons and notes (void, adjustment, rent override, mixed review basis): fixed reason codes where possible, as SPEC-04 DEC-5, so
  free text can't carry names into the activity log, which `log_change()` fills with the whole row.
- The invoice cap: which charges are "covered", serializing the check per invoice, and a void followed by reissue under the cap.
- Bill snapshot shape and the trigger that freezes issued bills.
