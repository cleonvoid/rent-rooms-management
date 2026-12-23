# INTENT-02: Billing calculations

Status: Approved 2026-12-23
Roadmap: ROADMAP-01 row 2
Asked by: the owner · Written: 2026-12-23

## 1. Problem today

- [PRB-1] She works out each room's total by hand from the agreed deal. One wrong tier, rounding or VAT step makes a bill wrong, and the
  tenant or she loses money. Later rows (bills, payments, move-out) are only as correct as this arithmetic.
- [PRB-2] Electricity is legally risky. A room charge can break the EVN comparison rules (Circular 60/2025, Article 12(5)), and some cases
  are still unconfirmed. Today nothing stops a bill that should be held.
- [PRB-3] Tariffs and VAT change on dates (8% VAT ends 2026-12-31, Q-2). A rate built into code would bill a new period at an old price.
- [PRB-4] Other landlords charge differently (`domain.md` §3). An engine built only for her deal would have to be rewritten for them.

## 2. Outcome: what "better" looks like

- [OUT-1] Every charge method in `domain.md` §3 gives the right line amounts in whole VND, and the bill total is the sum of the rounded
  lines (`domain.md` §6). A price is either before VAT (EVN tariffs, VAT added from the dated rate) or final with VAT included (a
  landlord's own price, Q-5 default). Each line is rounded half up once, after VAT ← PRB-1, PRB-4 · look at: the golden tests in
  `domain.md` §5 and tests for each method and both price bases
- [OUT-2] The EVN comparison for a room follows the confirmed cases. An unknown fact or an unconfirmed case gives a **hold with a reason**,
  never a number. A flat electricity charge is compared with the confirmed comparison for the same usage on the same VAT basis
  (the room check, `domain.md` §5 #1), and the result says whether it is higher and by how much ← PRB-2 · look at: tests for each case,
  the 12-month boundary, a blank declaration and the room check
- [OUT-3] Tariffs and VAT rates are dated rows in the database. A period without a confirmed rate is refused with the name of what is
  missing ← PRB-3 · look at: a test for a 2027 period while Q-2 is open
- [OUT-4] Rent is prorated by days occupied / days in that month (move-in day counts, move-out day doesn't, Q-7 default). Usage comes
  from readings, including zero usage and a meter replacement. A reading lower than the previous one, without a meter replacement, is
  refused ← PRB-1 · look at: tests from `domain.md` §4 and §6

## 3. Who and what it touches

- People: nobody sees a screen in this row. Row 3 onward uses it. Landlords and tenants are affected through every later bill.
- Data: money (calculations only, nothing is issued or stored per tenant). New shared reference data: tariffs, tiers, VAT rates. No
  personal data.

## 4. Out of scope

- Screens, charge rule setup, buildings and rooms: row 3.
- Issuing, storing, adjusting or voiding bills, logging her acknowledgement of the room check, and the shared EVN invoice cap check across
  rooms: row 6. This row gives row 6 the per-room amounts, the comparison and the room check result.
- A screen to manage tariffs and VAT rates: they are reference data seeded by the owner (migration or owner command) in this row.
- The unusually high usage warning (Q-9): row 5.
- Payments, balances, deposits: rows 7 and 10.
- Deciding Q-2 (2027 VAT): stays open. This row only refuses to price a period without a confirmed rate.

## 5. Open questions (answered before the SPEC)

- [Q-4] If the tariff or VAT rate changes inside a billing period, how is usage split? → answer (owner, 2026-12-23): split usage
  and tier limits by number of days, then price each part. Narrowed on 2026-12-23 with SPEC-02 DEC-9: this applies to **tariff**
  changes. A VAT change never splits a period. One rate applies, chosen from the VAT window (Decree 181 Art. 16(2)(b), Q-18)
- [Q-8] People or vehicles change mid-month: which count is used? Default: the last day of the period for per-person and per-vehicle
  fees. Confirm when EVN changes the declared quota before using it in a comparison (Q-1); until then a mid-period change in declared
  occupants holds the comparison → answer (owner, 2026-12-23): both defaults. Last day of the period for per-person and per-vehicle
  fees. Hold the EVN comparison when declared people change mid-period until the effective EVN quota is confirmed
- [Q-7] Does the move-out day count as a day of rent? Default: no, so a new tenant can move in the same day. Decide by row 4; row 2 uses
  the default → answer: [ ]
