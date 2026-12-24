# INTENT-05: Monthly readings

Status: Done 2026-12-24
Roadmap: ROADMAP-01 row 5
Asked by: the owner · Written: 2026-12-24 · Approved: 2026-12-24 (revision 2, after two reviews)

## 1. Problem today

- [PRB-1] Each month renters send her their electricity and water numbers over several days, in any order, mostly by Zalo, often
  under their own name rather than their room. She copies them into the notebook next to last month's number and works out each
  room's usage by hand. The app knows her rooms, contracts and starting readings (row 4), but there is nowhere to type a month's
  numbers, so no bill can be made (row 6) and Home can't say which rooms are still missing.
- [PRB-2] A number copied wrong (lower than last month, typed into the wrong room, or a slip that makes usage ten times too high) is
  noticed only when the renter complains about the bill, if at all.
- [PRB-3] She types while switching between Zalo and the list, often on a weak signal. If a number she typed or corrected disappears,
  or an older save overwrites her correction, she will stop trusting the app and go back to paper (hard rule: retries are safe; a
  delayed save can't overwrite a newer reading).
- [PRB-4] Meters get replaced now and then, and the new one may show a lower or a higher number than the old one. Unless the swap is
  recorded, "new minus old" gives a wrong usage.
- [PRB-5] Readings decide money, and one reading is both the end of one month and the start of the next. A reading changed after a
  bill was made from either month would make the bill and the notebook disagree (hard rule: issued bills never change).

## 2. Outcome: what "better" looks like

- [OUT-1] She enters a full month for all her let rooms faster than on paper with the same rooms and numbers ← PRB-1 · look at: a
  timed run, paper versus her preferred device (`ux.md` §6, Q-34), and the readings screen on her iPad and a 360 px phone in both
  languages
- [OUT-2] One list per month shows every contract that needs a reading, with the room, the representative's name and the previous
  reading; she types only the new numbers (0 to 2 per row, one per metered fee), in any order, and continues days later. Rows still
  missing come first, and Home shows how many are left ← PRB-1 · look at: the readings screen and Home
- [OUT-3] A lower-than-previous reading is shown on the row and can't be used for a bill until she fixes it or records a new meter.
  A new meter can be recorded on any unlocked row, lower or not. An unusually high usage is shown on the row and needs her
  acceptance before it can be billed. A wrong entry can be cleared back to missing ← PRB-2, PRB-4 · look at: the row warnings, usage
  across a meter swap, a cleared row
- [OUT-4] Nothing she typed is lost: each row says saving, saved or not saved yet; a lost signal, a closed page or a delayed old save
  never loses or overwrites her latest number (`ux.md` §4, the 1250 → 1280 check) ← PRB-3 · look at: the delayed-save and
  lost-response checks, by test and by hand
- [OUT-5] Changing a reading rechecks the next month's usage and warnings, and clears an acceptance it no longer matches. A reading is
  locked when a live bill uses it as either end of its usage, and the screen says why. Readings of a cancelled or paper-settled
  contract can't be changed ← PRB-5 · look at: the next month's row after a correction, the locked row (the lock is built here and
  proved end to end in row 6), the activity log
- [OUT-6] Every reading and meter change is logged with who and when, in the same transaction, with ids only. Another landlord can't
  see or change her meters or readings ← hard rules (money changes are logged, isolation, personal data) · look at: the activity log,
  the browser's storage, the server log, and the isolation test on every new route

## 3. Who and what it touches

- People: the landlord (her first). Renters only send her numbers; they don't use the app. Admin sees none of it.
- Data: `meters` and `readings` from row 4 gain monthly readings, meter replacement and restarted metering (`database.md` §Readings).
  The readings themselves hold no personal data. The screen shows the representative's name, which stays out of the log, the server
  log and the browser's storage. **Money:** nothing is calculated here, but usage feeds row 6's bills.
- Existing code this row must change: the Contract page lists every reading of a contract as a starting reading
  (`internal/web/contracts.go:623`); it must keep showing only start readings once monthly ones exist.

## 4. Out of scope

- Bills, the EVN invoice entry and the invoice check: row 6 (`ux.md` §3 steps 4 to 5). `database.md` lists `evn_invoices` under
  Readings; the SPEC moves it to row 6. Proving the bill lock end to end waits for row 6.
- Final readings at move-out and the settlement bill: row 10. Before then, a move-out is settled on paper (Q-27), its last month
  included.
- Renters typing their own numbers through a link: parked on the roadmap.
- Full offline use: outside v1 (`ux.md` §4). Photos of meters: not asked for.

## 5. Open questions (answered before the SPEC)

Defaults come from the agent, revised after two reviews of 2026-12-24. The owner decided Q-6 and approved the other defaults with the intent on 2026-12-24.

- [Q-6] On which day does she bill, and is rent for the coming month or the past one? Blocks this row. Default: one period per
  calendar month. Rows 3 and 4 already enforce this: prices, rents and the first app period start on day 1 (`00004_buildings.sql`,
  `00005_contracts.sql`), so a different cycle (the 25th to the 25th) would reopen rows 3 and 4. Every number she types for a month
  closes **that month**, whatever day she types it: a December number entered on 3 January is December's. The date she typed it is
  kept for the record only and never makes a period irregular (SPEC-02 Q-19). The screen opens on the earliest month that still has
  missing rows, else the current month, and she can switch to earlier months. Rent in advance or in arrears is decided in row 6;
  nothing here depends on it → answer: all rooms close the same calendar month (owner, 2026-12-24), as in the default; the rent
  half stays open in `open-questions.md` for row 6
- [Q-9] When is usage "unusually high", and must she accept it? Default: more than twice the last month's usage. No warning when there
  is no earlier month or the last usage was 0. An unaccepted warning holds the bill in row 6; changing the number clears the
  acceptance → answer: approved as the default (owner, 2026-12-24)
- [Q-13] Is a reading ever a decimal? Default: no, whole numbers, numeric keyboard → answer: approved as the default (owner, 2026-12-24)
- [Q-34] Has her paper time been measured, and was the readings mock-up tried with her? OUT-1 needs a paper time to beat. Default: not
  yet. This row first builds a clickable mock-up with invented rooms (`ux.md` "Try the readings screen early"), and the owner times her
  on paper and on it. PROOF-05 closes on the automated and local checks; the timed run on the working screen is a human check
  before the pilot, as `ux.md` asks, and as rows 1, 3 and 4 did with their device checks → answer: approved as the default (owner, 2026-12-24)
- [Q-35] Which contracts appear on a month's list? Default: each contract with a day in the month that is not cancelled, not settled
  on paper, and not before `first_period`. A contract settled on paper drops out from its move-out month, since that month is settled
  on paper. The next tenant of the same room appears from their move-in, starting from their move-in reading. A contract with no
  metered fee that month doesn't appear. Before the setup (row 4) is done, the screen asks for it first. Several buildings are grouped
  by building; with one building it opens straight in (Q-23); Home counts all → answer: approved as the default (owner, 2026-12-24)
- [Q-38] A month is missing when the next one is typed, or an earlier month is changed. Default: "previous reading" is the latest
  earlier reading, shown with its month. A month can't be billed while the month before it is missing for that contract, except the
  contract's first month. Changing month M is refused when a live bill uses month M+1, because M+1's usage would change → answer: approved as the default (owner, 2026-12-24)
- [Q-36] Metering starts or resumes after a contract started (water switched from per person to metered, or back again). Default: the
  screen asks for a new starting reading, dated the first day of the period the metered rule starts, each time metering starts. Usage
  never spans a period that wasn't metered → answer: approved as the default (owner, 2026-12-24)
- [Q-37] Meter replacement. Default: offered on any unlocked row. She enters the old meter's final reading and the new meter's start;
  usage is the sum of both parts (`domain.md` §4). If the old meter's final can't be read, the month can't be billed until she enters
  a number; the app never estimates usage. Logged, and undone only by a logged correction while no live bill uses it → answer: approved as the default (owner, 2026-12-24)
- [Q-39] A typo in a row-4 starting reading. Default: she can correct it from the readings screen, where it shows as the previous
  reading, while no live bill uses it; the correction is logged → answer: approved as the default (owner, 2026-12-24)

## 6. For the SPEC (not blocking the intent)

- The save protocol in `database.md` §Readings, the device copy, the version-conflict display and the HTMX 4 error handling in
  `ux.md` §4. Tests: the first-save race, a lost response and the 1250 → 1280 out-of-order example.
- Row 4's schema limits what this row can store as it is: `meters` is unique per room and kind and INSERT-only for `app`; `readings`
  is INSERT-only for `app` and allows one start reading per contract and meter. Replacement (Q-37), restarted metering (Q-36),
  edits and clearing (OUT-3) need a decided shape and a migration.
- Rows re-sort only when she leaves the screen, never while she types (`ux.md` §3).
