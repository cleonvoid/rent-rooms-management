# INTENT-04: Tenants, contracts and deposits

Status: Approved 2026-12-24
Roadmap: ROADMAP-01 row 4
Asked by: the owner · Written: 2026-12-24 · Approved: 2026-12-24

## 1. Problem today

- [PRB-1] Who lives in each room, what rent they agreed and since when lives only in her notebook. The app knows rooms and prices
  (row 3) but not who to bill, so every room shows as vacant and rows 5 to 7 can't start.
- [PRB-2] Her rooms are already let. If the app started them like new rentals, the first bill could charge again for months of usage
  already paid on paper, or carry over old debt and credit she has settled in the notebook (Q-15).
- [PRB-3] She already holds deposits. If the app treats a deposit it doesn't know about as zero, the move-out refund will be wrong.
  If she has to enter some old deposits but not others, nobody can tell later which amounts the app's arithmetic includes (Q-16).
- [PRB-4] Debt belongs to the person who incurred it. If two rentals of one room overlapped, or a bill could hang on a room rather
  than a rental, a new tenant could inherit the old tenant's debt (hard rule: bills belong to a contract).
- [PRB-5] Tenants' names, phone numbers and ID numbers are personal data. Today they sit in a notebook only she can see.

## 2. Outcome: what "better" looks like

- [OUT-1] She lets a room: the tenants (one of them receives the bill), the agreed rent, the vehicles, the move-in date and the
  starting meter readings. The room then shows as occupied, with its tenant, deal and deposit. Only a room that can be let is
  offered (Q-33) ← PRB-1 · look at: New contract and Room screens on her iPad and a phone, both languages
- [OUT-2] Existing rentals keep their real move-in date, start at a balance of zero and use the last readings billed on paper. The
  first app period is chosen once, and the screen says that earlier debt and credit stay in the notebook ← PRB-2 · look at: first
  setup, then the Room screen showing a zero balance and the paper readings as the starting point
- [OUT-3] She chooses once for her account how deposits already held are handled: entered per existing contract (zero included,
  but never left blank) or kept in the notebook. A notebook deposit is never shown as a known zero, and the contract is flagged for a
  manual check at move-out. New deposits go in the app either way, and a double tap records them once ← PRB-3 · look at: first
  setup in both modes, the Room screen's deposit, and a retry test
- [OUT-4] A room never has two contracts on the same day. The move-out day is free for the next tenant (Q-7) ← PRB-4 · look at:
  an overlapping contract refused on screen and by the database
- [OUT-5] ID numbers are optional, stored encrypted and shown masked. No tenant name, phone or ID number appears in logs. Another
  landlord can't see or change her tenants, contracts or deposits ← PRB-5, hard rules · look at: the database row, the server log
  and the isolation test on every new route
- [OUT-6] Every change that affects charges or money is logged with who and when, in the same transaction (Q-25): contracts and
  their dates, agreed rent, vehicle and occupant counts, the representative, starting readings and deposit entries. The log holds
  ids, never a tenant's name, phone or ID number ← hard rules (money changes are logged, personal data) · look at: the activity log
  after each change

## 3. Who and what it touches

- People: the landlord (her first). Tenants don't use the app; their data is entered by her. The app owner (Admin) sees none of it.
- Data: new landlord-owned records for setup choices, tenants, contracts, occupants, agreed terms, deposit entries, meters and
  starting readings (`database.md` §Tenants and contracts, §Readings). **Personal data:** names, phones, ID numbers. **Money:**
  agreed rents and deposits held; nothing billed yet.

## 4. Out of scope

- Monthly readings: row 5. Bills and the EVN checks: row 6. Payments, and applying a deposit to a debt (it creates a payment): row 7.
- Move-out settlement, deposit refunds and paper-settlement amounts: row 10 (Q-27 covers a move-out before then).
- Old debt, credit and payments from the notebook: never imported (Q-15).
- Deleting tenants' data after they leave: not on this roadmap (Q-12).
- Contract PDFs, e-signing, ID photos, a tenant portal: not in v1 (brief).

## 5. Open questions (answered before the SPEC)

Defaults come from the agent, revised after three reviews of 2026-12-24. The owner approved all ten on 2026-12-24. The docs already settle Q-15 and Q-16.

- [Q-7] Does the move-out day count as a day of rent? Due in row 4. Default: no, so a new tenant can move in the same day; a contract
  covers start date up to, not including, the move-out date → answer: approved as the default (owner, 2026-12-24)
- [Q-12] How long are ID numbers and old tenants' data kept? Due in row 4. Default: until the landlord deletes them; no deletion
  feature on this roadmap; settle before other landlords join → answer: approved as the default (owner, 2026-12-24)
- [Q-26] Which deposit actions belong in this row? Default: opening and received. A wrong entry, an opening one included, is
  corrected by a linked reversing entry, as payments are, because entries are never edited. Applied waits for row 7 (it needs
  payments) and refunded for row 10 → answer: approved as the default (owner, 2026-12-24)
- [Q-27] A tenant moves out before row 10 exists and she settles on paper, but the app may already hold a deposit she recorded
  and, once rows 6–7 are in use, a balance. Default: she records the move-out date and marks the contract "settled on paper" in
  one step, after a confirmation that shows the app's deposit held and balance for that contract. The room becomes vacant. Both
  amounts are frozen and shown as "settled on paper on <date>", left out of "Who owes" and of deposits held. No refund, payment or
  adjustment is created; the mark is logged. A mark made by mistake is undone by a logged, linked undo entry (the mark stays in
  history), only while no later contract has started in the room → answer: approved as the default (owner, 2026-12-24)
- [Q-28] Changes during a contract. Default: all are dated and kept in history. People and vehicles may change on any date; fees
  count the last day of the period (Q-8, SPEC-02 FR-1 and AC-9). A rent change starts on the first day of a billing period, like
  prices (Q-24). A new representative takes over from a date → answer: approved as the default (owner, 2026-12-24)
- [Q-29] The EVN comparison needs dated evidence per contract: renter category, lease length, supplier contract, declaration status,
  quota (`database.md`). Default: capture it in this row, with "not known yet" allowed; row 6 holds a bill whose evidence is
  unknown, as the Q-1 rules already require → answer: approved as the default (owner, 2026-12-24)
- [Q-30] When can the account's deposit choice be made or changed? Default: once, before the first existing contract is saved,
  and never changed afterwards, since switching would turn notebook deposits into "known" amounts. An existing rental added after
  setup follows the same choice → answer: approved as the default (owner, 2026-12-24)
- [Q-31] Which tenant details are required? Default: full name required; phone and ID number optional; at least one tenant per
  contract, exactly one representative at a time → answer: approved as the default (owner, 2026-12-24)
- [Q-32] A contract entered by mistake. Default: delete it while nothing but its own starting readings refers to it (no deposit
  entry, monthly reading, bill, adjustment or payment); its starting readings and occupants go with it, and the deletion is
  logged. Once it has money history, cancel it instead: it gets a reason, stays visible with all its entries, frees the room
  without a move-out date and no longer counts for the overlap rule. Cancelling needs nothing still owed or held: deposit held 0,
  no live bill, balance 0. A genuine move-out is never recorded as a cancellation. A tenant is deleted only while in no
  contract → answer: approved as the default (owner, 2026-12-24)
- [Q-33] Which rooms can be let, and what happens to an occupied room? Default: a new contract only on a room that is neither
  archived nor under repair. An occupied room can't be archived. It can be marked under repair while the tenant stays, and then
  shows both states → answer: approved as the default (owner, 2026-12-24)

## 6. For the SPEC (not blocking the intent)

- Personal data stays out of `activity_log`: row 3's `log_change()` writes whole rows, so it is never attached to `tenants`; logged
  tables hold tenant ids only.
- Reversing a deposit entry: an opening entry can be reversed and entered again despite "one opening entry per contract", and the
  contract row lock keeps the amount held from going below zero. An opening deposit confirmed as zero by mistake has no entry to
  reverse: say how she adds the real amount once, logged.
- Starting readings: ask for a meter's starting reading when the rule in force for that room (its own rule, SPEC-03 FR-8, or the
  building's) in the first period is metered. Say what happens when a fee later becomes metered: a starting reading from that date.
- The ID-number key: where it lives, its separate safe copy, and that it is never in the backup (`database.md`).
- A tenant who moves to another room: same tenant record, new contract.
