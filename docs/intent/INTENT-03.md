# INTENT-03: Buildings, rooms and prices

Status: Approved 2026-12-23
Roadmap: ROADMAP-01 row 3
Asked by: the owner · Written: 2026-12-23 · Approved: 2026-12-23

## 1. Problem today

- [PRB-1] Her rooms, their rents and her fees live only in her notebook and her head. The app has nothing to bill against, so rows 4 to 7
  can't start.
- [PRB-2] Landlords charge differently (`domain.md` §2–3). She charges one price per kWh, water by meter and a fixed fee per room. Others
  charge per person, per vehicle or at the regulated tiers. Row 2 can calculate every method, but nobody can say which ones a building uses
  or at what price.
- [PRB-3] Sometimes one room is charged differently for a fee than the rest of the building (the roadmap's "one room can have its own
  price"). In the notebook that is a note in the margin that is easy to miss.
- [PRB-4] Prices change. If a new price overwrote the old one, an old period would be billed again at the wrong price, and nobody could
  tell later what was charged when (hard rule: prices are dated data).

## 2. Outcome: what "better" looks like

- [OUT-1] She adds and edits her building and its rooms: name, list rent, under repair or not. She sees which rooms are vacant or under
  repair. A room's list rent is only the asking price: changing it never changes a rent already agreed in a contract ← PRB-1 · look at:
  the Buildings and rooms screen on her iPad and a phone, both languages
- [OUT-2] She sets each fee of her building once: its name, how it is charged (one of the five methods in `domain.md` §3) and its
  price where the method takes one. Regulated electricity (`metered_tiered`) takes no price: it uses the dated EVN tariff from row 2.
  A price of 0 means not charged ← PRB-2 · look at: the Prices screen with a fee set for each method (invented numbers, Q-20)
- [OUT-3] One room can have its own rule for a fee: its own price, or another method. For that room it wins over the building's rule;
  every other room keeps the building's. On any day there is at most one building rule and one room rule per fee. When a room rule
  ends, the building rule applies again. A room rule priced 0 means the fee isn't charged for that room ← PRB-3 · look at: the room and
  the Prices screen show which rule applies, and why
- [OUT-4] A new price starts on a date and leaves the old one in place for earlier dates. Two rules for the same fee at the same level
  (building, or one room) never cover the same day ← PRB-4 · look at: a price change on the screen, and a test that an overlap is refused
- [OUT-5] Every change that affects charges (a price, method, room rule or list rent, created, changed, ended or deleted) is logged with who and when, in the same transaction (Q-25) ← PRB-4 · look at: the activity log after a change
- [OUT-6] Another landlord can't see or change her buildings, rooms or prices ← hard rule · look at: the isolation test on every new
  route

## 3. Who and what it touches

- People: the landlord (her first). Tenants are affected later, through bills. The app owner (Admin) sees none of this data.
- Data: new landlord-owned records for buildings, rooms and charge rules (`database.md` §3), and possibly the activity log (Q-25). Money:
  prices and list rents, stored only, nothing billed yet. No personal data.

## 4. Out of scope

- Tenants, contracts, the rent agreed in a contract, vehicles, deposits, starting readings, first setup: row 4. "Occupied" needs a
  contract, so in this row every room not under repair shows as vacant.
- Bank details for VietQR: row 9, though the column lives on the building.
- Readings, meters, EVN invoices: rows 4–5. Issuing bills and the room check against EVN prices: row 6.
- Seeding or editing tariffs and VAT rates: done in row 2 as owner-only reference data.
- Her real rooms and prices: entered after row 8 (Q-20). Staff roles, room listings, renting by the bed: not in v1.

## 5. Open questions (answered before the SPEC)

Defaults came from the agent and two reviews of 2026-12-23. The owner approved all six on 2026-12-23, with the additions shown.

- [Q-20] Row 3 is done when "her building is set up with all her fees", but her real numbers are Q-5, and row 8 says no real data goes in
  before a tested backup. Default: finish row 3 with invented numbers, one fee per method; enter hers after row 8. Q-5 stays open
  → answer: approved as the default (owner, 2026-12-23)
- [Q-21] "One room can have its own price": a room's own fee rule, its own list rent, or both? Default: both. A room rule may change
  the method as well as the price (`domain.md` §3) → answer: approved as the default (owner, 2026-12-23)
- [Q-22] Deleting. Default: a room or rule typed by mistake can be deleted while nothing refers to it. After that a rule is ended on a
  date, and a room is archived (gone from lists, history kept), which is not the same as under repair → answer: approved as the default (owner, 2026-12-23)
- [Q-23] One building or several? Default: the data and screens allow several; the app opens straight into her building when she has
  only one. Her real count is part of Q-5 → answer: approved as the default (owner, 2026-12-23)
- [Q-24] A landlord price (water, parking, a room fee) changes in the middle of a billing period: which price applies? Q-4 covers only
  EVN tariffs, and row 2 takes one landlord price per line. Default: a new price starts on the first day of a period, so a period
  never has two; a mid-period start date is refused → answer: approved (owner, 2026-12-23). SPEC-03 brings forward the billing-period convention of Q-6 (default: one calendar month) and applies it to price changes, method changes and ending a room rule alike
- [Q-25] Are price and list rent changes logged in the activity log from this row? SPEC-01 DEC-7 starts the log "in the first row that
  writes money"; SPEC-02 says row 6. Default: yes, start it here; the SPEC-02 line is corrected → answer: approved (owner, 2026-12-23). Every change that affects charges is logged, creation and deletion included, in the same transaction

## 6. For the SPEC (not blocking the intent)

- Which fee is the room's electricity and which is its water, so rows 5–6 link them to the right meter and the EVN checks.
  `metered_tiered` is for electricity only.
