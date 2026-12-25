# SPEC-06: Bills: check, issue, adjust, void

Status: Done 2026-12-24 (revision 2, after two reviews; PLAN-06 review added the contract lock to void and adjust, `created_xid` and the readings key)
Approved by the owner on 2026-12-24: DEC-1 (a), DEC-2 (a), DEC-3 (a), DEC-4 (a), DEC-5 (a), DEC-6 (a), DEC-7 (a); §4 as proposed.
Intent: docs/intent/INTENT-06.md (approved 2026-12-24; Q-6 rent half, Q-17, Q-40 to Q-43, Q-5 and Q-14 as the defaults)

## 1. Research (sources + date, all checked 2026-12-24)

- Law, already researched and not re-read here: Circular 60/2025/TT-BCT Article 12(5)(b)–(c) (the comparison cases and the invoice
  cap; point (c) names "sinh viên và người lao động thuê nhà (bên thuê nhà không phải là một hộ gia đình)", SPEC-02 §1) and Decree
  181/2025 Article 16(2)(b) (the VAT window, SPEC-02 FR-11, DEC-9). Nothing in this row adds a legal rule; where the law leaves a
  gap the bill is held (Q-3, Q-18, Q-19, Q-40).
- PostgreSQL 19: `SELECT … FOR UPDATE` and `FOR SHARE` conflict as the readings save, cancel, settle and delete already rely on
  ([explicit locking, PG 19](https://www.postgresql.org/docs/19/explicit-locking.html#LOCKING-ROWS)); a partial unique index can
  enforce "one live bill" ([CREATE INDEX, PG 19](https://www.postgresql.org/docs/19/sql-createindex.html), `WHERE` predicate).
  No new library, no HTMX: the pages are plain forms with redirect after POST, as rows 3 to 5's pages.
- Our own code: `billing.Rent`, `FlatLine`, `RoomLine`, `PerPersonLine`, `PerVehicleLine`, `ComparisonBasis`, `Compare`,
  `MeteredTiered`, `RoomCheck`, `LoadRates`, `LoadRules`, `LoadCounts`, `LoadRoom`, `Total` (SPEC-02); `readings.Usage` (SPEC-05
  FR-13); `reading_locked(uuid)` (SPEC-05 FR-11, to be redefined); `log_change()`; the contract row lock and `CancelContract`,
  `Deletable`, `Settle` in `internal/rental/deposits.go`; `testdb.AssertOtherLandlord404`.
- How billing features fail: a double tap or a retry after a lost response issues twice; a late retry reissues a bill she just
  voided; two batches each pass the cap alone and exceed it together; a reading changes between preview and issue, so she issues a
  number she never saw; a correction on an issued bill silently passes a check the bill had to pass; a voided bill's discount counts
  again on the replacement; a name reaches the activity log through a bill snapshot or a free-text note; a later price change alters
  an old bill. Each has an FR below.

## 2. Requirements

### Which bills a month has

- [FR-1] **Contracts to bill** for month M (Q-6): every contract that has a day in M, is not cancelled, is not before its first app
  month (SPEC-05 FR-1), and is not settled on paper (DEC-6: a paper-settled contract is closed to new bills, voids and adjustments,
  as `readings.Usage` already treats it `read_only`; she undoes the settlement first). Unlike the readings list, a contract with no
  metered fee is included: it still owes rent and fees. Months run as the readings screen's (SPEC-05 FR-2). → OUT-1
- [FR-2] **Bill period**: [the later of day 1 of M and the move-in day, day 1 of M+1). The move-out month is never billed here
  (row 10). → OUT-1
- [FR-3] **Lines**, in this order, all from SPEC-02 functions with their rounding (FR-3 there):
  - rent: the contract's rent in force in M, prorated by `billing.Rent` (move-in day counted, Q-7); replaced by an override (FR-14);
  - one line per fee whose rule is in force for the room in M (room rule wins, SPEC-03 FR-10), by method: `metered_flat` usage ×
    price, usage from `readings.Usage`; `metered_tiered` from the confirmed comparison basis (SPEC-02 DEC-5), one line per tariff
    part when the tariff changes inside the period (SPEC-02 FR-9); `per_room`;
    `per_person` and `per_vehicle` with the counts on the period's last day (Q-8). Fixed fees are charged in full in the move-in month (DEC-3).
    A price of 0 gives a 0 đ line, shown. Each fee line keeps the id of the rule it used.

  The total is the sum of the rounded lines. → OUT-1

### What stops a bill

- [FR-4] **Problems**, each a reason code with Vietnamese and English text and what to do next (a link to the place to fix it).
  Any one of them holds that bill only, except invoice holds and blocks, which hold the bills under that invoice (FR-10, FR-11):
  - readings (SPEC-05 FR-13): `missing`, `start_missing`, `previous_missing`, `below_previous`, `replacement_incomplete`,
    `high_unaccepted`, per meter kind;
  - rules and counts: no rent in force, `no_count`, and every SPEC-02 refusal or hold (`no_tariff`, `no_vat_rate`,
    `tariff_invalid`, `vat_date_unconfirmed`, `category_unknown`, `declaration_unknown`, `zero_quota`, `lease_unknown`,
    `case_unconfirmed`, `declared_people_changed`, `period_not_regular`, `invalid_vat_date`);
  - room check (FR-8): `comparison_held` with the comparison's own reason (Q-40), or `room_check_unacknowledged`;
  - invoice (FR-10, FR-11): `invoice_missing` ("not checked", Q-17), `invoice_excess` (block), `invoice_review_needed` (hold),
    `invoice_review_stale`.
  → OUT-2
- [FR-5] **Bills with electricity** are those with a line from the building's electricity fee whose amount is above 0. Only they
  wait for the invoice (Q-17); a bill without one issues without it. A bill is one whole: while its electricity waits, its rent and
  other fees wait too (DEC-5). → OUT-2, OUT-3
- [FR-6] **No acknowledgement releases a hold or block.** The only thing an acknowledgement releases is `room_check_unacknowledged`
  (FR-8). → OUT-2

### Room check

- [FR-7] For a `metered_flat` electricity line, the comparison is `billing.Compare` for the same usage, period and the contract's
  EVN facts, with the rates from `billing.LoadRates`; the room check is `billing.RoomCheck`. When the comparison is held or refused
  (no VAT rate, a VAT window across two rates, missing EVN facts, an irregular period), the bill is held `comparison_held` with that
  reason (Q-40). A charge of 0 đ has no room check: it can't be above a comparison (FIX-01). A `metered_tiered` line needs no room check: it *is* the comparison. → OUT-2
- [FR-8] When the flat amount is above a priced comparison, the bill shows both amounts and the excess and is held
  `room_check_unacknowledged` until she acknowledges it. The acknowledgement stores the contract, month, flat amount and comparison
  amount; it releases the bill only while both amounts are still the same at issue. → OUT-2
- [FR-9] **Reconciliation date** (SPEC-02 DEC-9): on a bill held `vat_date_unconfirmed`, the preview shows the comparison for each
  confirmed rate in the window and names the days with none (SPEC-02 FR-11). She can enter the date she and the renter agreed the
  readings; it must lie in the window, is stored with who and when, and replaced by a new entry. Until Q-18 is answered it never
  releases the bill: the hold stays, and the screen says so. → OUT-2

### EVN invoice and the cap

- [FR-10] **Invoice**: per building and month, total kWh (whole number, 0 to 100,000,000) and amount **with VAT** (whole VND, 1 to
  10,000,000,000). Entered from Check and issue; corrected the same way with the version she saw (a stale version is refused with the
  current values, as readings). Every entry and correction is logged (Q-43). → OUT-3
- [FR-11] **The cap check**, per building and month, on the same VAT basis (charges after VAT, invoice with VAT), DEC-1:
  - the charges counted are the electricity lines of live issued bills under the invoice plus the bills about to be issued;
  - each charge is **covered** when the contract's EVN facts on the period's last day say student or worker and no direct supplier
    contract; **unclear** otherwise (family, other, unknown facts);
  - the covered charges alone above the invoice → every electricity bill under it not yet issued is blocked `invoice_excess`,
    showing total, invoice and excess, whatever the unclear ones are. Equal is allowed;
  - covered charges at or below the invoice, some charge unclear, and the total of all counted charges above it → held
    `invoice_review_needed` until a review (FR-12);
  - total of all counted charges at or below the invoice → passes, whatever the coverage.

  After a correction (Q-43), the check reruns at once; issued charges above the corrected invoice block further issuing under it
  until she voids and reissues. → OUT-3, OUT-4
- [FR-12] **Mixed-building review** (OUT-4): she marks each **unclear** charge covered or not and picks the basis (DEC-2). Covered
  charges are covered by their facts and can't be marked otherwise in a review; wrong facts are fixed on the Contract page. The
  review stores the invoice and its version, every counted charge (contract, amount, covered), the basis, who and when. It is current
  only while the invoice version and the set of (contract, amount) of the counted charges are exactly the same; anything else (a
  changed amount, a new, removed or voided charge, a corrected invoice) makes it stale (`invoice_review_stale`). With a current review, the covered charges (by the review, or by their facts now: FIX-08) are checked against the invoice: above
  → blocked `invoice_excess`, and she can review again when the facts alone aren't above it (FIX-08); at or below → passes. → OUT-4

### Issue

- [FR-13] **Preview** (Check and issue, month M): calculates every bill of FR-1 and saves nothing. Grouped by building (one building:
  no heading, Q-23), each building with its invoice panel when any bill has electricity. Bills with a problem first, then ready
  ones, then issued and voided ones of M, each with its total. Every line is shown with its quantity, unit price and amount; a held
  bill still shows every line that can be priced, and its total when all can. → OUT-1
- [FR-14] **Rent override** (OUT-7): before issuing, she can set the rent amount for one contract and month with a reason (DEC-4);
  it stays until she removes it or the bill is issued, and is frozen into the bill with the normal amount beside it. Logged. An
  override on a month that already has a live bill is refused. → OUT-7
- [FR-15] **Issue all ready** (one tap): the form carries a new request id and, per ready bill, its contract and a fingerprint of
  what she saw: a hash of every line (code, quantity, unit price, amount) and every reading value used. Lock order, always: the
  building (FIX-09), the invoice row (`FOR UPDATE`) first when the group has electricity, then its contracts (`FOR UPDATE`) in ascending id. The bill is
  then recalculated: a different fingerprint or a new problem skips it with the reason ("changed, check again"); otherwise it is
  inserted with its lines, snapshot and reading links. Each invoice group is checked as a whole inside its transaction (FR-11), counting the bills
  already issued. Bills without electricity each commit alone. The result page lists issued and skipped bills with reasons. → OUT-5
- [FR-16] **Exactly once**: at most one live bill per contract, month and type (partial unique index). A request id never issues
  a contract twice: a retry returns what that request issued and skips a contract whose bill from that request was since voided, so
  a late retry never reissues a bill she voided. A request id used for another month is refused (409). → OUT-5
- [FR-17] **What issue freezes** (snapshot, JSON, ids and numbers only, no names): period, each line with code, fee id and name,
  quantity, unit price, before-VAT, VAT basis points, amount and its SPEC-02 detail (tiers, tariff id, VAT rate id, window); the
  readings used (ids and values, previous and new, replacement) and usage; counts; rule ids and prices; the comparison and room
  check; the acknowledgement, override, invoice (id, version, amount) and review ids used. → OUT-5
- [FR-18] **Readings lock** (SPEC-05 FR-11, Q-38): `reading_locked(id)` becomes true when a live bill links the reading as either end
  of a usage (a start, the previous month's new reading, the month's new reading). Voiding a bill unlocks a reading only when no
  other live bill links it. → OUT-5

### After issue

- [FR-19] **An issued bill never changes.** Triggers refuse every update of a bill, its lines and its reading links except setting
  the void columns once, every delete, and any line or reading link inserted after the bill's own transaction (a deferred check
  compares the line count and total with the bill at commit). A bill can't be inserted for a cancelled or paper-settled
  contract. → OUT-6
- [FR-20] **Void** with a reason (DEC-4), under the contract row lock, then the bill row lock (`FOR UPDATE`, PLAN-06 §4): the bill stays visible, marked voided with who and when; its adjustments stop counting
  and are listed on the confirmation page so she can add them again to the replacement (Q-42). A reissue is a normal issue of the
  month and records the voided bill it replaces. → OUT-6
- [FR-21] **Adjustment** on a live bill: a signed amount (not 0, at most 1,000,000,000 either way) and a reason from a fixed list
  with no electricity reason (Q-41), with a request id: a retry with the same bill, amount and reason has effect once; any other
  detail is refused. Under the contract row lock, then the bill row lock (`FOR UPDATE`, as void), so two adjustments, an adjustment and a void, and
  either and a settle are serialized:
  refused on a voided bill, and when the bill total plus its adjustments would go below 0 (§4 Money). The trigger checks the same
  bound. → OUT-6

### Elsewhere

- [FR-22] **Contract rules** (SPEC-04 FR-11, FR-12): cancel is refused while the contract has a live bill; delete is refused once
  any bill, voided included, or adjustment exists; a paper move-out is refused when a live bill exists for the move-out month or
  later, in `Settle` and in `paper_settlements_rules`. The move-out confirmation lists the live bills with their adjustments
  instead of "No bills in the app yet", and the stale-page guard (`AmountsChanged`) covers them as it covers deposits. Overrides,
  acknowledgements and reconciliation dates go with a deleted contract (`ON DELETE CASCADE`); bills and adjustments block it.
  → INTENT-06 §3
- [FR-23] **Bill page** (`/bills/{id}`): lines, total, adjustments, the representative's name on the period's last day, status,
  void and adjustment forms. **Room page**: the contract's bills, newest first. **Home**: "N bills ready to issue for MM/YYYY" for
  the earliest month from the first app month with a contract of FR-1 that has no live bill, else the current month, counting
  only bills ready to issue, and beside it "M waiting" for those with a problem; all issued → "All bills for MM/YYYY are issued";
  no contract → "No bill to make for MM/YYYY"; before setup, as row 5 left it. Linked to Check and issue. The Contract page lists
  its bills too. → OUT-9
- [FR-24] **Logging**: `log_change()` on bills, adjustments, invoices, acknowledgements, reviews, overrides and reconciliation
  dates, in the same transaction: the whole row before and after, so the money before and after. No table logged here holds a
  name, phone or ID number, and no free text (DEC-4). The server log gets ids and reason codes only. → OUT-8

## 3. Design

### Data (migration 10)

All tables L (landlord-owned, RLS forced, composite keys), insert-only for `app` unless named.

| Table | Main columns | Keys and constraints |
|---|---|---|
| `evn_invoices` | building_id, period, kwh, amount, version | unique (building_id, period); period day 1; `app` updates kwh, amount, version only |
| `bills` | contract_id, period, type (`monthly`), total, snapshot jsonb, created_xid (xid8, FR-19), issued_at, issued_by, request_id, replaces_id, voided_at, voided_by, void_reason | unique (landlord_id, contract_id, period, type) where voided_at is null; unique (landlord_id, request_id, contract_id); `replaces_id` unique, same contract, period and type by composite key, and voided (trigger); FR-19 triggers |
| `bill_lines` | bill_id, position, code, fee_id, charge_rule_id, quantity (text, exact), unit_price, before_vat, vat_bp, amount | primary key (bill_id, position); fee and rule empty only on the rent line, composite keys `ON DELETE RESTRICT` (SPEC-03 FR-11); never updated or deleted |
| `bill_readings` | bill_id, contract_id, reading_id, role (`start`, `previous`, `new`) | composite key to `readings` through `contract_id`, so a bill can't link another contract's reading; insert only |
| `adjustments` | contract_id, bill_id, amount, reason, request_id | amount ≠ 0 and within ±1,000,000,000; fixed reasons; unique (landlord_id, request_id); the bill live and the bound kept at insert (trigger) |
| `rent_overrides` | contract_id, period, amount, reason | one per contract and period, a new one replaces it; refused once a live bill exists for the month (trigger); `app` may delete it until then |
| `room_check_acks` | contract_id, period, flat_amount, comparison_amount, by, at | a newer one replaces the older for the release check |
| `invoice_reviews` | invoice_id, invoice_version, basis, by, at; `invoice_review_items` (review_id, contract_id, amount, covered) | |
| `reconciliation_dates` | contract_id, period, date, by, at | the latest entry counts; never releases a bill until Q-18 |

- `readings` gains unique (landlord_id, contract_id, id) for the `bill_readings` key.
- `reading_locked(r)` = a live bill links `r` in `bill_readings`. Contracts, buildings and readings are referenced by composite keys;
  `bills → contracts` is `ON DELETE RESTRICT`, so a contract with bills can't be deleted even by a crafted request.
- `billing.LoadRoom` gains `direct_supplier`; `readings.Bill` gains the reading ids it used, for `bill_readings`.
- No snapshot, line, override or ack holds a name. The representative is looked up when a page is shown.

### Screens and routes

Every route under the landlord session, cross-origin check on POST, 404 for another landlord's ids.

| Route | What | Errors |
|---|---|---|
| `GET /bills?month=YYYY-MM` | Check and issue (FR-13), opening on Home's month (FR-23) | 404 month outside the range |
| `POST /bills/issue` | `month`, `request_id`, per bill `contract` + fingerprint seen (FR-15) | result page; 422 bad input |
| `POST /evn-invoices` | `building`, `month`, `kwh`, `amount`, `version` (FR-10) | 409 stale with current values; 422 |
| `POST /evn-invoices/{id}/review` | per contract covered yes/no, `basis` (FR-12) | 409 stale invoice or changed charges |
| `POST /bills/ack` | `contract`, `month`, `flat`, `comparison` (FR-8) | 409 amounts changed |
| `POST /bills/override` · `/override/delete` | `contract`, `month`, `amount`, `reason` (FR-14) | 409 bill issued; 422 |
| `POST /bills/reconciliation` | `contract`, `month`, `date` (FR-9) | 422 outside the window |
| `GET /bills/{id}` | Bill page (FR-23) | 404 |
| `GET /bills/{id}/void` | Void confirmation with the bill's adjustments (FR-20) | 404 |
| `POST /bills/{id}/void` | `reason` (FR-20) | 409 already voided or contract settled |
| `POST /bills/{id}/adjustments` | `amount`, `reason`, `request_id` (FR-21) | 409 voided, settled, below 0, request reused; 422 |

A 4xx keeps what she typed in the form and shows the reason beside it.

## 4. Edge cases (proposed; the owner marks each)

| Category | Case here | Proposed |
|---|---|---|
| Input | Amounts with dot grouping (`1.250.000`), as readings | now |
| Duplicates | Double tap, retry after a lost response, a late retry after a void | now: FR-16 |
| Two at once | Two devices issue the same month; a batch races a reading save, a cancel or a settle; two batches under one invoice | now: contract and invoice row locks, FR-15 |
| Two at once | A reading changes between preview and issue | now: the fingerprint of what she saw is rechecked, FR-15 |
| Failure | The batch stops halfway (lost signal) | now: committed bills stay, a retry finishes the rest |
| Permissions | Signed out, another landlord's bill, invoice or contract id | now: login, 404, no change |
| Lifecycle | Void then reissue under the cap; void unlocks readings; cancel, delete, settle with bills | now: FR-18, FR-20, FR-22 |
| Lifecycle | Rent, vehicles, people, EVN facts or a rule changed for a month already billed | later: the bill stays as issued; she voids and reissues to apply it |
| Money | A negative adjustment larger than the bill | now: refused below 0; credit is row 7 |
| Money | Bill total 0 (rent 0 and no usage) | now: issued like any bill |
| Money | Invoice exactly equal to the charges; 1 đ over | now: equal passes, 1 đ blocks |
| Money | Fixed fees in the move-in month | now: full price (DEC-3) |
| Time | December bills issued in January; the readings month vs the issue day | now: the bill's month is the readings month (Q-6); issued_at is only the record |
| Time | A contract with no electricity fee in a month with a missing invoice | now: issues, FR-5 |

## 5. Security

- Who: the signed-in landlord only; Admin has no landlord context. Isolation by RLS and composite keys; every new route gets the
  other-landlord 404 test, and the table list test covers the new tables.
- Personal data: the representative's name is shown on pages and never stored in bills, logs or snapshots; reasons are codes.
- Abuse: crafted fingerprints or contract ids in the issue form (recalculated, never trusted); a crafted adjustment on a voided or
  another landlord's bill; a crafted review covering a contract outside the invoice (refused); a crafted acknowledgement with amounts
  other than the current ones (409).

## 6. Decisions (the owner decides)

- [DEC-1] **Which charges count against the invoice cap** (FR-11, Q-3) · options: (a) as FR-11: student or worker with no direct
  supplier contract is covered, everyone else unclear; an excess with any unclear charge goes to review; (b) count every
  electricity charge in the building as covered, no review; (c) as (a), but a family is never covered, so a building of families and
  students only needs a review when the facts are unknown · recommended: (a), the narrowest reading of point (c) that still never
  passes an excess unreviewed · decided: (a) (owner, 2026-12-24)
- [DEC-2] **Review basis** (FR-12) · options: (a) a fixed list: "renters have their own EVN contract", "family household under
  point (b)", "checked with EVN", "other, checked on paper"; (b) free text · recommended: (a), so no name reaches the log · decided: (a) (owner, 2026-12-24)
- [DEC-3] **Fixed fees in the move-in month** (`per_room`, `per_person`, `per_vehicle`) · a money rule nothing decides yet ·
  options: (a) full price; (b) prorated by days like rent · recommended: none; ask her how the notebook does it. Added as Q-44 ·
  decided: (a) full price (owner, 2026-12-24)
- [DEC-4] **Reasons and notes** (void, adjustment, override) · options: (a) fixed codes only (void: wrong reading, wrong price or
  terms, issued by mistake; adjustment: discount, fee waived, rent correction, water correction, other fee; override: agreed
  discount, partial month agreed, other); (b) a code plus a short note, kept out of the activity log; (c) a free note, logged ·
  recommended: (a); `domain.md` §6's "note" on overrides becomes a reason code · decided: (a) (owner, 2026-12-24)
- [DEC-6] **A contract settled on paper** · options: (a) closed: no new bill, void or adjustment; she undoes the settlement first.
  This matches SPEC-04 ("the contract then takes no … change") and `readings.Usage`, and changes INTENT-06 §3, which said earlier
  unbilled months stay billable; (b) earlier unbilled months stay billable, which needs `readings.Usage` to compute frozen readings of
  a settled contract · recommended: (a) · decided: (a) (owner, 2026-12-24)
- [DEC-7] **How the two new pages look** (Check and issue, Bill) · options: (a) a clickable HTML mock-up with invented data
  (`docs/mockups/bills.html`, as row 5's readings mock-up) as the first card after the tests, approved before the pages are built;
  (b) follow the readings and contract pages with no mock-up · recommended: (a): Check and issue is the screen she will judge the
  app by · decided: (a) (owner, 2026-12-24)
- [DEC-5] **A bill waits as a whole** (FR-5) · one live bill per contract and month (`domain.md` §6) means rent and water wait while
  electricity waits for the invoice or a hold. **Correction to the Q-40 question**: I said rent, water and fees could still be
  issued; with one bill per month they can't. Options: (a) the whole bill waits; (b) issue rent and fees now and electricity later
  as a second bill type for the month · recommended: (a): one bill per month is what she hands out, and her real use starts after
  row 8 · decided: (a) (owner, 2026-12-24)

## 7. Acceptance

- [AC-1] A month with three contracts (one moved in on the 10th, one with no metered fee, one paper-settled in M): the preview lists
  the first two with the lines and totals of a hand calculation (prorated rent, flat electricity, water, per-room, per-person on
  the last day, per-vehicle), and not the settled one. The database is unchanged after the preview — FR-1 to FR-3, FR-13
- [AC-2] Each problem of FR-4 shows its own text and link in both languages; the missing-text test covers every new reason code — FR-4
- [AC-3] Flat electricity 1 đ above a priced comparison → held `room_check_unacknowledged`; acknowledged → ready; the reading then
  changes → held again. A comparison held `no_vat_rate` or `vat_date_unconfirmed` → `comparison_held`, and no acknowledgement
  form is offered — FR-6 to FR-8, Q-40
- [AC-4] December with only an invented 8% fixture to 2026-12-31: the bill is held `vat_date_unconfirmed`, the preview shows the 8%
  amount and says 2027 has no rate; entering a reconciliation date in the window is stored and logged and the bill stays held; a date
  outside the window → 422 — FR-9
- [AC-5] No invoice: a bill with electricity is held `invoice_missing` ("not checked"); a bill with no electricity fee issues — FR-5, Q-17
- [AC-6] All covered: charges equal to the invoice → issued; 1 đ over → all not-yet-issued electricity bills under it blocked with
  total, invoice and excess. Two batches that pass alone but not together, run concurrently → exactly one passes — FR-11, FR-15
- [AC-7] Mixed: an excess with one family contract → held `invoice_review_needed`; a review marking the family not covered with a
  basis → covered total rechecked and issued when at or below; a crafted review marking a student contract not covered, or naming a
  contract outside the invoice → 409; covered charges alone above the invoice → `invoice_excess` with no review offered; a reading
  change or a void after the review → `invoice_review_stale` — FR-11, FR-12, §5
- [AC-8] Invoice correction: a stale version → 409 with the current values; a correction below the issued covered charges blocks
  further issuing under it and shows the excess until a void and reissue brings it down; both logged — FR-10, FR-11, Q-43
- [AC-9] Issue twice with one request id, then concurrently from two sessions → one live bill per contract; the retry's page shows
  the same bills. A batch stopped after its first group commits (the test cancels the request), retried → the rest issue, nothing
  twice. Void one, retry the old request → not reissued. The same request id for another month → 409 — FR-15, FR-16, §4 Failure
- [AC-10] A reading changed between preview and issue, and two readings changed so the total stays the same → both bills skipped
  "changed, check again"; the others issue. A batch racing a reading save, a cancel and a settle on one contract → the later one sees
  the earlier result, no deadlock — FR-15, §4 Two at once
- [AC-11] Issue locks the start, previous and new readings: saving any of them → 409 `locked` on the readings screen; saving month M−1
  when M is billed → 409. Void → unlocked, except a reading another live bill links — FR-18, Q-38
- [AC-12] As `app`: updating any column of an issued bill, line or reading link other than voiding once, deleting any, inserting a
  line or link into an issued bill, or inserting a bill for a cancelled or settled contract, fails; deleting a rule a bill line
  used fails. Migration 10 runs down and up again on an empty database — FR-19, §3 Data
- [AC-13] Void with a reason: the bill shows voided; its adjustments stop counting and are listed on the confirmation; reissue records
  `replaces_id` — FR-20, Q-42
- [AC-14] Adjustment −50.000 with a reason: shown on the bill and logged; the same request again → one adjustment; the same id with
  another amount → 409; on a voided bill → 409; below 0 → 409; +20.000 "other fee" adds; no electricity reason exists in the form
  or accepted. Two concurrent −60.000 on a 100.000 bill → one passes; an adjustment racing a void → the later is refused or lands
  on a live bill, never on a voided one — FR-21, Q-41
- [AC-15] Rent override: the bill shows the override and the normal rent; an override for a month with a live bill → 409 — FR-14
- [AC-16] Cancel with a live bill → 409; delete with a voided bill → 409; settle with a move-out in a billed month → 409, by the
  route and by a direct insert; the move-out page lists the live bills and a bill issued after it was shown gives 409; a settled
  contract gets no bill, void or adjustment; deleting a never-billed contract with an override and an ack succeeds — FR-1, FR-22, DEC-6
- [AC-17] Home shows ready and waiting counts for the right month (December open, January current → December), and the all-issued,
  no-contract and before-setup texts; Room and Contract list bills. A December bill issued on 3 January has period 2026-12-01. A
  bill with total 0 issues — FR-23, §4 Money, §4 Time
- [AC-18] Every change of FR-24 adds one activity log entry in its transaction with the amounts before and after; the log, the
  snapshot and the server log hold no tenant name, phone or ID number — FR-24
- [AC-19] Signed out → login, no data. Landlord A with B's bill, invoice, contract or building ids on every route → 404 and no change
  in B's data. Admin → 404 on every new route. A cross-site POST → 403. `app.landlord_id` unset → no rows. `TestLoginTableGrants` and
  the forced-policy test cover the new tables and grants — §5
- [AC-20] Two concurrent first saves of one building's invoice → one row, the other gets 409 with its values — FR-10, §4 Two at once
- [AC-21] Check and issue and Bill at 360×680, 768×1024 and 1024×768 in both languages match the approved mock-up (DEC-7) — OUT-1

## 8. Trace check

- [x] every FR points to an OUT · every AC proves an FR, a "now" edge case, or a DEC · every "now" edge case has an AC (input
  grouping: AC-8 and AC-14 use grouped amounts)

## For the PLAN

- Update `domain.md` §5 (Q-17 answered, the invoice-check table), §6 (reasons as codes, DEC-4), `ux.md` §3 steps 4 and 5, and
  `database.md` §Bills (the tables above; `bill_links` stays row 9).
- The migration redefines `reading_locked` and adds the bill checks to `contracts_rules` and `paper_settlements_rules`; prove under
  `app` and RLS first. `billing.LoadRoom` (direct_supplier), `readings.Bill` (reading ids) and `TestLoginTableGrants` change.
