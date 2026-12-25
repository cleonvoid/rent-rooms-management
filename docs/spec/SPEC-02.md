# SPEC-02: Billing calculations

Status: Done 2026-12-23 (revision 5)
Approved by the owner on 2026-12-23 with DEC-9 (d) as written. DEC-6: no VAT rate is seeded until the owner confirms 8% against her EVN
invoice; acceptance tests use invented VAT fixtures. Q-18 and Q-19 safeguards stay. Research rests on the official texts in §1.
Revision 2, 2026-12-23: the owner approved DEC-1, DEC-2, DEC-3, DEC-5 and DEC-7 in principle and accepted DEC-4 and the §4 marks.
Revision 3, 2026-12-23: review fixes (input checks, range and tier checks, uneven split test, leap-day rule), all kept.
Revision 4, 2026-12-23: the owner accepted DEC-8 (a) as the room-level interpolation policy and prefers DEC-9 (d). Research now rests on
primary texts where they could be reached (§1). The VAT window ends 7 days after the period's last day, the reconciliation date comes from
the landlord (Q-18), the AC-13 contradiction is fixed, zero quota is held, and periods that are not one regular month are held (Q-19).
Revision 5, 2026-12-23: the comparison covers only students and workers outside a family household again. A reconciliation date
can't release a real bill before Q-18 is answered. Tariff splits leave final prices alone. Month-end schedules count as regular. The VAT
window bounds, date checks and refusal dates are stated exactly. Wording fixes after review: the preview while Q-18 is open, test
fixtures for VAT, DEC-4's category, and Article 12(11). DEC-6 and DEC-9 are open.
Intent: docs/intent/INTENT-02.md
Roadmap: ROADMAP-01 row 2

## 1. Research (checked 2026-12-23)

Primary means the government's own published text. Where only a secondary copy could be reached, it says so.

- **Circular 60/2025/TT-BCT** (primary, [official scan](https://datafiles.chinhphu.vn/cpp/files/vbpq/2025/12/60-bct.pdf), read by OCR
  on this machine):
  - Article 12(5)(b)–(c), PDF pp. 10–11: the comparison cases in `domain.md` §5. A family household gets one quota. Renters outside a
    family household, fully declared: "01 (một) người được tính là 1/4 định mức … 04 (bốn) người được tính là 01 định mức". Lease
    "dưới 12 tháng" **and** the landlord "không thực hiện kê khai được đầy đủ số người" → tier 2 "cho toàn bộ sản lượng". The total
    collected may not exceed the monthly invoice. Point (c) names "sinh viên và người lao động thuê nhà (bên thuê nhà không phải là một
    hộ gia đình)", that is students and workers, not every renter outside a family household.
  - Article 12(8), PDF p. 11: when the reading day differs from the price change day, (a) with remote-reading data the supplier uses
    actual consumption on the change day, and splits tier limits by the actual days of each part; (b) without it, "áp dụng phương pháp
    nội suy" from the period's consumption, the days between readings, the days at the old and new price, and tier limits "tính theo
    số ngày thực tế giữa hai kỳ ghi chỉ số". This binds the supplier's billing (DEC-8).
  - Article 12(7) and 12(11), PDF pp. 11–12 (the OCR shows 12(11)'s number as "1."): for a new supply, a change or end of contract, or a changed reading day,
    "mức sử dụng điện của từng bậc được điều chỉnh theo số ngày thực tế của kỳ ghi chỉ số". The text doesn't say what the days are
    divided by (Q-19).
- **Decree 181/2025/NĐ-CP, consolidated** as Văn bản hợp nhất 67/2026/VBHN-NĐ-BTC of 2026-11-26 (primary,
  [vanban.chinhphu.vn](https://vanban.chinhphu.vn/?docid=220406&pageid=27160),
  [signed PDF](https://datafiles.chinhphu.vn/cpp/files/vbpq/2026/11/67-vbhn-btc.signed.pdf), read by OCR). It merges Decree 181 with its
  amendments 359/2025, 144/2026 and 421/2026. Article 16(2)(b), PDF p. 18, VAT time for selling electricity other than by a generation
  company: "thời điểm hoàn thành việc đối soát dữ liệu giữa các bên nhưng chậm nhất không quá ngày 07 của tháng sau tháng phát sinh việc
  cung cấp điện hoặc không quá 07 ngày kể từ ngày kết thúc kỳ quy ước. Kỳ quy ước để làm căn cứ tính lượng điện cung cấp căn cứ thỏa
  thuận giữa đơn vị cung cấp điện với người mua." It doesn't speak to a rate change inside a period, never mentions meter readings, and
  doesn't say who reconciles for a landlord's bill (Q-18). The OCR reads the number on page 1 as "61"; the portal and file name say 67.
- **Resolution 204/2025/QH15** (primary, [vanban.chinhphu.vn](https://vanban.chinhphu.vn/?pageid=27160&docid=214209&classid=1),
  [signed PDF](https://datafiles.chinhphu.vn/cpp/files/vbpq/2025/6/204-qh15.signed.pdf), read by OCR): Article 1 cuts VAT by 2 points
  "(còn 8%)" for the goods and services in Article 9(3) of VAT Law 48/2024/QH15, except telecoms, finance, banking, securities,
  insurance, real estate, metal products, mining products other than coal, and goods under special consumption tax other than petrol.
  Article 2: in force "từ ngày 01 tháng 7 năm 2025 đến hết ngày 31 tháng 12 năm 2026".
- **Decree 174/2025/NĐ-CP** (primary, [vanban.chinhphu.vn](https://vanban.chinhphu.vn/?pageid=27160&docid=214310),
  [signed PDF](https://datafiles.chinhphu.vn/cpp/files/vbpq/2025/7/174nd.signed.pdf), read by OCR): details the cut, lists the excluded
  goods in Appendices I and II, and is in force from 2025-07-01 to 2026-12-31 (Article 2(1)). Whether her electricity carries 8% is
  checked against her EVN invoice before any rate is seeded (DEC-6). From 2027-01-01 the rate is unknown (Q-2).
- **Tariff**: Decision 2892/QĐ-BCT, residential, from 2026-11-01, before VAT. Figures supplied by the owner in `domain.md` §5.
- **Stack**: Go [`math/big.Rat`](https://pkg.go.dev/math/big#Rat) does exact fraction arithmetic. PostgreSQL 19
  [`EXCLUDE USING gist`](https://www.postgresql.org/docs/19/sql-createtable.html#SQL-CREATETABLE-EXCLUDE) on a `daterange` works without
  `btree_gist` when there are no equality columns. `daterange(d, d)` is empty and overlaps nothing, so a `CHECK` must refuse a zero-length
  row. goose and pgx as in SPEC-01.
- **Domain**: billing engines usually fail by using floats, rounding more than once per line, pricing a period at a rate that wasn't in
  force, and treating a missing fact as "no".

## 2. Requirements

- [FR-1] Each charge method gives a line: `metered_flat` usage × price · `per_room` price · `per_person` price × occupants · `per_vehicle`
  price × vehicles · rent (FR-6). Occupants and vehicles are the counts in force on the last day of the period (Q-8). The function takes
  the dated counts and picks that day, so a change mid-month gives the new count. No count covering that day, or two overlapping on it,
  is refused (`no_count`). These prices are final, with VAT included, so nothing is added (DEC-3). A price of 0 gives a 0 đ line. → OUT-1
- [FR-2] `metered_tiered` electricity is priced from the dated tariff, then the VAT rate of FR-11 is added. It uses the room's EVN
  comparison basis (FR-4, DEC-5) and is held whenever the comparison is held. Tier limits scale with the quota in quarters: 1 person =
  1/4, 4 people = 1, 5 people = 5/4. → OUT-1, OUT-2
- [FR-3] Every line is rounded half up to whole VND once, after VAT. Fractions stay exact until then (DEC-1). A bill total is the sum of its
  rounded lines. → OUT-1
- [FR-4] The EVN comparison for a room, from its facts (Circular 60 Article 12(5)), is one of:
  - family household → one full quota;
  - students or workers outside a family household, users fully declared, at least one person → one quarter per declared person;
  - same category, lease under 12 months (DEC-4) **and** the landlord cannot fully declare the users → the tier 2 price for all usage;
  - anything else → **hold** with a reason code: category unknown (`category_unknown`), any other renter outside a family household
    (`case_unconfirmed`), a blank declaration (`declaration_unknown`), fully
    declared with **zero people** (`zero_quota`), a lease of 12 months or more that can't be fully declared (`case_unconfirmed`), no
    planned end when the length decides (`lease_unknown`), declared people changed during the period (`declared_people_changed`, Q-8),
    a quota-based case (full quota or quarters) in a period that is not one regular month (`period_not_regular`, Q-19). Tier 2 for all
    usage has no tier limits to adjust, so an irregular period doesn't hold it.

  It returns the amount after VAT, or the hold. → OUT-2
- [FR-5] Room check: given a flat electricity amount (VAT included) and the room's comparison for the same usage and period, return both
  amounts, whether the flat one is higher, and the excess (flat − comparison, 0 if not higher). When a tariff change splits the
  comparison into lines (FR-9), the comparison amount is the sum of its rounded lines (FR-3). If the comparison is held, the room check
  is held with the same reason. → OUT-2
- [FR-6] Rent for a month = rent × days occupied / days in that month, rounded once. Days occupied run from the move-in day (counted) to
  the move-out day (not counted, Q-7 default), clipped to the month. A full month gives exactly the rent. → OUT-4
- [FR-7] Usage = new reading − previous reading, in whole units (Q-13 default). With a meter replacement: (old meter's final − its previous)
  + (new meter's current − its start). A reading lower than its previous one is refused (`reading_below_previous`), and so is either
  half of a replacement. Zero is valid. → OUT-4
- [FR-8] Tariffs, tiers and VAT rates are dated rows in the database, which `app` can only read. Pricing electricity for a period
  [from, to) needs every day of the period covered by a tariff, and one confirmed VAT rate for the period (FR-11). Otherwise it is
  refused: `no_tariff` with the first uncovered day, or `no_vat_rate` with the reconciliation date when one was given, otherwise the
  window's first day without a confirmed rate. A tariff whose tiers break the rules
  in §3 Data is refused (`tariff_invalid`). → OUT-3
- [FR-9] When the **tariff** changes inside the period, lines priced from the tariff (`metered_tiered`) and the comparison split at each
  change (Q-4, DEC-8). Each part gets usage × its days / period days and tier limits × its days / period days, and is priced at its own
  tariff. Each part is its own line (DEC-2). Lines with final prices (`metered_flat` electricity included, and every other method) never
  split: an EVN tariff change can't alter the landlord's agreed charge. → OUT-1, OUT-3
- [FR-10] An empty or reversed period (to ≤ from) is refused (`empty_period`) by every function that takes a period. → OUT-1
- [FR-11] A **VAT rate** change never splits a period. Every line priced from the tariff (each `metered_tiered` part) and every comparison
  line uses one VAT rate for the period. Lines with final prices, flat electricity included, get no VAT (DEC-3). The period's **VAT
  window** runs from its last day to 7 days after it, both included: the half-open range [to − 1, to + 7), from Decree 181 Article
  16(2)(b). For a calendar month it ends on the 7th of the next month. The rate is chosen as DEC-9 (d) describes:
  - a reconciliation date, whenever one is given, is checked first: outside the window → `invalid_vat_date`; no confirmed rate on it →
    `no_vat_rate`; otherwise its rate is used, even when the window has only one rate;
  - no date given, and one confirmed rate covers every day of the window → that rate (two rows with the same rate count as one:
    FIX-17);
  - no date given, and some days of the window have a confirmed rate but not one single rate for all → hold (`vat_date_unconfirmed`);
  - no date given, and no day of the window has a confirmed rate → `no_vat_rate` with the window's first day.

  A result priced from a reconciliation date is marked so. Until Q-18 is answered, row 6 must not issue a bill whose VAT rate depends on
  one: it stays held. While it is held, the preview shows the amount for each confirmed rate in the window, and names any day of the
  window that has no confirmed rate. With only 8% confirmed across 1 January, the preview shows the 8% amount and says 2027 has no
  rate. A window covered by one confirmed rate isn't held by this rule at all.

  → OUT-1, OUT-3
- [FR-12] Inputs are checked before any arithmetic: a negative price, rent, reading, count or quota, a move-out before the move-in, or a
  missing required input is refused (`invalid_input`). No function returns a negative amount. → OUT-1

## 3. Design

### Code

- `internal/billing`: pure functions for FR-1 to FR-7 and FR-9 to FR-12. Dates are `time.Time` at midnight `Asia/Ho_Chi_Minh`, and
  periods are [from, to). Money in and out is `int64` VND. Exact work uses `big.Rat` inside.
- A period is **one regular month** when either:
  - `to` = `from` + 1 month, keeping the day number or taking the month's last day when it is missing (2027-01-31 → 2027-02-28,
    2027-02-28 → 2027-03-28), or
  - `from` and `to` are the last days of two consecutive months (a month-end schedule: 2027-02-28 → 2027-03-31 → 2027-04-30).

  2026-11-16 → 2026-12-16 and 2026-12-01 → 2027-01-01 are regular; 2026-11-15 → 2026-12-16 is not. Q-6 (which day she bills) may later
  narrow this to her one schedule.
- A line carries: code, quantity (usage, count or days, exact), unit price, before-VAT amount (shown rounded), VAT rate in basis points
  (0 for final prices), amount (rounded) and the part's dates. An electricity line also carries the VAT window and, when one was given,
  the reconciliation date.
- A tiered line (FR-2, FR-4) has no single unit price. It also carries the tariff id, the VAT rate id, the quota in quarters (or "tier 2
  for all") and one row per tier used: tier, its scaled limit, kWh in it (exact), price and before-VAT amount. Row 6 freezes these in the
  bill snapshot, so an issued bill can be explained without reading the rate tables again.
- Errors and holds are reason codes, not text: `no_tariff`, `no_vat_rate`, `tariff_invalid`, `reading_below_previous`, `empty_period`,
  `amount_too_large`, `no_count`, `invalid_input`, `invalid_vat_date`, `vat_date_unconfirmed`, `category_unknown`, `declaration_unknown`,
  `zero_quota`, `lease_unknown`, `case_unconfirmed`, `declared_people_changed`, `period_not_regular`. A priced electricity result also
  says whether its VAT rate came from the window or from a reconciliation date (FR-11). Row 6 gives them Vietnamese and
  English text when a screen first shows them, and the missing-text test covers them then.
- One function loads the tariffs for a period and the VAT rates over its VAT window from the database (FR-8), and checks the tiers. The
  others take the rates as values, so most tests need no database.

### Data (migration 3)

| Table | Columns | Rules |
|---|---|---|
| `tariffs` | id, decision (text), valid_from (date), valid_to (date, empty = open) | `CHECK (valid_to IS NULL OR valid_to > valid_from)`; no overlap: `EXCLUDE USING gist (daterange(valid_from, valid_to) WITH &&)` |
| `tariff_tiers` | tariff_id, tier (1..), upper_kwh (per full quota, empty for the last), price (bigint VND/kWh before VAT) | primary key (tariff_id, tier); `tier >= 1`; `price > 0`; `upper_kwh IS NULL OR upper_kwh > 0`; at most one empty upper per tariff (partial unique index) |
| `vat_rates` | id, rate_bp (int, 800 = 8%), valid_from, valid_to, source (text), confirmed_on (date) | same range `CHECK` and no overlap; `confirmed_on` and `source` required; rate_bp 0..10000 |

- Rules across a tariff's tiers (numbered 1..n with no gap, upper rising with tier, only tier n empty, at least two tiers so tier 2
  exists) are checked when the rates are loaded. A tariff that breaks one is refused (`tariff_invalid`), and a test inserts a broken
  tariff to prove it. The rows can't change after insert, so a load-time check sees the same tiers every time.
- Not landlord-owned: shared reference data (`database.md` §1 exception 2). `owner` owns them. `app` gets `SELECT` only, and nothing for
  PUBLIC.
- Seed: the Decision 2892 tariff from 2026-11-01 with the five tiers in `domain.md` §5. **No VAT row** (DEC-6): an unconfirmed rate is
  never seeded. Until the owner confirms 8% against her EVN invoice, every electricity price is refused `no_vat_rate`. The 8% row then
  arrives as its own migration (DEC-7), with the source and `confirmed_on` she gives.
- Test fixtures: acceptance tests insert **invented** VAT rows into the test database only, with source `TEST FIXTURE (invented)`. No
  migration or production database ever contains them.
- A new rate (for example the answer to Q-2) is a new migration file, reviewed like code (DEC-7). The same migration closes the previous
  open row by setting its `valid_to` to the new row's `valid_from`.
- On `tariffs` and `vat_rates`, a trigger allows exactly one change to an existing row: setting an empty `valid_to` to a date after its
  `valid_from`. Every other update (prices, rates, start dates, an end date already set), every delete and `TRUNCATE` are refused. On
  `tariff_tiers`, which has no dates, every update, delete and `TRUNCATE` is refused. This matches `account_audit` in migration 1. A price a bill used never changes. A wrong row is corrected by closing it and adding a new one.

### Screens and routes

None. Row 3 and later call `internal/billing`. Row 6 asks the landlord for the reconciliation date when a bill is held
`vat_date_unconfirmed`, and stores it with who entered it and when. Until Q-18 is answered, that date can't release the bill (FR-11).

### For PLAN-02

- Granting `SELECT` on `tariffs`, `tariff_tiers` and `vat_rates` to `app` means `TestLoginTableGrants` in `acceptance/isolation_test.go`
  must list the three tables with exactly that grant. PLAN-02 includes this update in the migration card.

### Worked examples (computed independently on 2026-12-23)

Every VAT rate below, 8% included, is an invented test fixture until DEC-6 is confirmed.

- Golden tests: `domain.md` §5 (four cases, plus the two-room example: 318,570 + 245,580 = 564,150 against 534,760 on one meter).
- Tier 2 for all usage, 120 kWh, 8%: 120 × 2,289 = 274,680 → **296,654**.
- Tariff split (Q-4), 120 kWh, quota 1, period 2026-11-16 to 2026-12-16 (regular, 30 days, window 2026-12-15 to 2026-12-22, all 8%),
  with an **invented** tariff from 2026-12-01 for the test only (same limits, 2,000 / 2,400 / 3,000 / 3,600 / 4,000): Nov part (15/30)
  117,940 before VAT → **127,375**; Dec part (15/30) 124,000 → **133,920**. Tier 2 for all usage, same period: 60 × 2,289 → **148,327**
  and 60 × 2,400 → **155,520**.
- Uneven tariff split, 101 kWh, quota 1, period 2026-12-01 to 2027-01-01 (regular, 31 days), with the invented tariff from 2026-12-17
  instead: 16 days seeded, 15 invented. The window crosses into 2027, so the test gives reconciliation date 2026-12-31 (8%):
  99,297.55 before VAT → **107,241**; 97,935.48 → **105,770**. Total **213,011**. Rounding the combined amount instead would give 213,012.
- VAT change, no split (FR-11), 120 kWh, quota 1, seeded tariff, with an **invented** 10% rate from 2027-01-01 for the test only:
  - period 2026-12-16 to 2027-01-16 (regular): window 2027-01-15 to 2027-01-22, all 10% → one line, 235,880 × 1.10 = **259,468**;
  - period 2026-12-01 to 2027-01-01: window 2026-12-31 to 2027-01-07 holds 8% and 10% → held `vat_date_unconfirmed`. Reconciliation date
    2026-12-31 → **254,750** at 8%; 2027-01-03 → **259,468** at 10%; 2026-12-30 or 2027-01-08 → `invalid_vat_date`.
- Flat price across the same tariff change: 1 kWh at a final 3,001 → one line of **3,001**. Splitting it into two halves and rounding each
  would give 1,501 + 1,501 = 3,002, which is the bug this example catches.
- Rent 3,000,000, move-in 2027-01-16: 3,000,000 × 16/31 = 1,548,387.10 → **1,548,387**.

## 4. Edge cases: marks accepted by the owner 2026-12-23, subject to complete acceptance coverage

| Category | Case here | Decision |
|---|---|---|
| Input | Zero usage · reading lower than the previous one · meter replacement, either half lower · price 0 · 0 occupants on `per_person` · people or vehicles changed mid-month | now |
| Input | Negative price, rent, reading, count or quota · move-out before move-in · no count on the last day, or two overlapping | now: refused |
| Input | A tariff with broken tiers · a zero-length rate row | now: refused |
| Input | Decimal readings | n/a (Q-13 default: whole numbers) |
| Duplicates and identity | Two tariffs or VAT rates overlapping in time | now: the database refuses |
| Two people at once | Nothing is written per landlord | n/a |
| Failure and retry | Pure calculation: the same input gives the same output | now (one test runs it twice) |
| Permissions | `app` tries to insert, change or delete a rate | now: refused |
| Lifecycle | A rate edited after bills used it | now: no `UPDATE` for `app`; for `owner` the trigger allows only closing an open row |
| Lifecycle | A new tariff after the open-ended seed | now: one migration closes the old row and adds the new one |
| Money | Exact tier limits (100, 101, 200, 400, 700, 701 at quota 1) · 5+ occupants · round half up at exactly .5 · amounts too big for int64 | now · the last one: refuse instead of overflowing |
| Money | Rent override on one bill | later (row 6) |
| Time and dates | Period crossing a tariff change (split) · period crossing a VAT change (no split) · VAT window with two possible rates · reconciliation date outside the window · lease starting 29 February · period partly or fully without a tariff · window without a rate, including 2027 while Q-2 is open · move-in or move-out mid-month · 28/29/30/31-day months · 12-month lease boundary · empty period (from = to) · period not one regular month · consecutive month-end periods · flat charge across a tariff change | now |
| EVN facts | Category, declaration or lease unknown · a renter outside a family household who is neither student nor worker · declared people changed mid-period · fully declared with zero people | now: hold with a reason |

## 5. Security

- Who may do what: `app` reads the rate tables. Only migrations (run as `owner`) write them. No route, no landlord data, no personal data.
- Abuse: none reachable from the web in this row. The risk is wrong money, covered by tests against the real database for FR-8 and by the
  examples above.
- No money is written, so there is no activity log entry. (It starts in row 3 for changes that affect charges: Q-25, 2026-12-23.)

## 6. Decisions (the owner decides)

- [DEC-1] How exact is the arithmetic? · options: (a) exact fractions until the one rounding per line; (b) round the kWh of each split
  part, or each tier amount, to whole numbers first · recommended: (a) · decided: approved in principle 2026-12-23: (a)
- [DEC-2] Lines when a period is split by a tariff change (Q-4) · options: (a) one electricity line per part, each with its own tariff
  and rounding; (b) one line with a blended amount · recommended: (a) · decided: approved in principle 2026-12-23: (a)
- [DEC-3] Which prices get VAT added? · options: (a) only lines priced from the EVN tariff (`metered_tiered` and the comparison); every
  landlord price is final; (b) a per-rule flag "price before VAT" · recommended: (a), the Q-5 default · decided: approved in principle
  2026-12-23: (a)
- [DEC-4] "Lease under 12 months" means · decided 2026-12-23: planned end < start + 12 calendar months (planned end not counted). Adding
  12 months keeps the day number, or takes the month's last day when it is missing: 2028-02-29 + 12 months = 2029-02-28 (Go's `AddDate`
  would give 2029-03-01, so it isn't used). A missing planned end holds the comparison only when the length decides the case (students
  or workers outside a family household, users not fully declared)
- [DEC-5] What does `metered_tiered` charge? · options: (a) the room's confirmed EVN comparison basis (full quota, quarters, or tier 2
  for all), held when the comparison is held; (b) a quota the landlord types per room · recommended: (a) · decided: approved in principle
  2026-12-23: (a)
- [DEC-6] Seed VAT 8% for residential electricity from 2025-07-01 to 2026-12-31 · decided 2026-12-23: **not seeded** until the owner
  confirms 8% against her EVN invoice. Never seed an unconfirmed rate. Acceptance tests use invented VAT fixtures (§3 Data). On
  confirmation, a migration adds the row with source "Resolution 204/2025/QH15; Decree 174/2025/NĐ-CP" and her check's date as
  `confirmed_on`
- [DEC-7] How a new tariff or VAT rate gets in · options: (a) a new SQL migration, reviewed in git; (b) an owner command; (c) an Admin
  screen · recommended: (a) · decided: approved in principle 2026-12-23: (a)
- [DEC-8] The EVN comparison when the tariff changes inside the period · decided 2026-12-23: (a), split by days for the charge and the
  comparison. This is the **room-level interpolation policy**, and it differs from supplier billing:
  - Circular 60 Article 12(8) governs the supplier's own bill. With remote readings the supplier uses actual consumption on the change
    day (point a); without them it interpolates by days (point b). Room meters have no remote reading and no reading on the change day,
    so the app uses the point (b) method for every room;
  - EVN's invoice for the building may use point (a). So its split can differ from the sum of the room splits, and the comparison is
    the app's estimate, not EVN's figure;
  - row 6's invoice check compares the total against EVN's real invoice. It checks the total only and can't prove a single room right,
    so the room check stays separate.
- [DEC-9] Which VAT rate a room's period gets (FR-11, Q-18) · the owner prefers (d): one rate when the window has one, otherwise hold until
  a reconciliation date is given. Resolved for approval:
  - **Deadline**: Article 16(2)(b) gives two limits, the 7th of the month after the supply month, or 7 days after the agreed period ends.
    A room's period is the agreed period between landlord and renter, so the window uses the second: last day + 7. For a calendar month
    both give the 7th. For a period like 16 Nov to 15 Dec, "the month after the supply month" is ambiguous, and the second limit is not;
  - **Reconciliation source**: the date the landlord records that she and the renter agreed the period's readings. She enters it, it is
    never filled in automatically, it must lie in the window, and row 6 stores it with who entered it and when. Whether this is the right
    reading of "đối soát dữ liệu giữa các bên" for a landlord's bill is Q-18. Until it is answered, an entered date can't release a
    real bill (FR-11);
  - **AC-13 contradiction fixed**: with a reconciliation date in 2026, a window reaching 2027 correctly prices at 8%. Without one, it is
    never priced;
  - consequences: Q-4 now covers tariff changes only (updated in INTENT-02 and `open-questions.md`). December 2026 bills stay held until Q-18 is answered **and** she gives a reconciliation date.
    Entering a date alone doesn't release them. A date in 2027 also needs Q-2 answered · decided 2026-12-23: (d) as written

## 7. Acceptance

- [AC-1] The four golden tests in `domain.md` §5 give the before- and after-VAT amounts shown. The two-room example gives 318,570,
  245,580 and 534,760 before VAT. Running each case twice gives the same lines — proves FR-2, FR-3, §4 Retry
- [AC-2] At quota 1, usage 0, 100, 101, 200, 400, 700 and 701 kWh each match a hand calculation. 5 people use limits 125, 250, 500 and
  875. Usage 0 gives a 0 đ line — proves FR-2, §4 Money
- [AC-3] The EVN comparison:
  - family → full quota · students or workers outside a family, fully declared with 1 and 5 people → quarters · another renter outside
    a family household (neither student nor worker) → hold `case_unconfirmed`;
  - lease 11 months, can't declare → tier 2 for all (120 kWh → 296,654) · lease exactly 12 months, can't declare → hold `case_unconfirmed`
    · short lease, fully declared → quarters, not tier 2;
  - no planned end, can't declare → hold `lease_unknown` · no planned end, family or fully declared → not held;
  - start 2027-01-31, planned end 2028-01-31 → 12 months, can't declare → hold · start 2028-02-29, planned end 2029-02-28 → 12 months,
    and 2029-02-27 → under 12;
  - blank declaration → hold `declaration_unknown` · unknown category → hold `category_unknown` · declared people changed → hold
    `declared_people_changed` · fully declared with zero people → hold `zero_quota`, and a `metered_tiered` charge with it;
  - period 2026-11-15 to 2026-12-16, quota case → hold `period_not_regular`; the same period, tier 2 for all → not held;
  - consecutive periods not held (this tests the regular-month rule on its own, with no VAT rate involved): 2027-01-31 → 2027-02-28 → 2027-03-31 → 2027-04-30 (month-end), 2027-01-28 → 2027-02-28 → 2027-03-28
    (the 28th), 2026-11-16 → 2026-12-16 → 2027-01-16 (the 16th)

  — proves FR-2, FR-4, DEC-4, DEC-5, §4 EVN facts
- [AC-4] Room check: flat above the comparison by 1 đ → higher, excess 1 · equal → not higher, excess 0 · comparison split by a tariff
  change → compared with the sum of its rounded lines · comparison held → room check held with the same reason — proves FR-5
- [AC-5] The tariff split examples in §3: 127,375 and 133,920, both at 8%. The uneven split gives 107,241 and 105,770, total 213,011,
  not 213,012. The tier 2 comparison splits into 148,327 and 155,520. A flat electricity line of 1 kWh at 3,001 in the same period stays
  one line of 3,001, and a per-room line stays one line — proves FR-9, DEC-1, DEC-2, DEC-8
- [AC-6] Against the migrated database, which has no VAT row (DEC-6): pricing 2026-11-01 to 2026-12-01 is refused `no_vat_rate` with
  2026-11-30, the window's first day. With an invented 8% fixture from 2025-07-01 to 2027-01-01 inserted in the test database: the same
  period prices normally; 2027-01-01 to 2027-02-01 is refused `no_vat_rate` with 2027-01-31; a period starting 2026-10-15 is refused
  `no_tariff` with 2026-10-15. With rates that leave a gap inside a period (test data), the gap's first day is named. With the fixture, 2026-11-01 to
  2026-12-01 prices normally, and its line carries the tariff id, VAT rate id, quota and tier rows. A period with to = from, or to before
  from, is refused `empty_period`. A test tariff with a gap in its tier numbers, a falling upper limit, an empty upper before the last
  tier, or a single tier is refused `tariff_invalid` — proves FR-8, FR-10, OUT-3
- [AC-7] Rent: full month = rent · move-in 2027-01-16 at 3,000,000 → 1,548,387 · move-out 2027-01-16 → 15 days · a 30-day and a 31-day
  month · February in a leap year and in a normal one · a case that lands exactly on .5 rounds up — proves FR-6, FR-3
- [AC-8] Usage: 1200 → 1350 = 150 · equal readings = 0 · 1350 → 1349 refused `reading_below_previous` · replacement (old 1340 → final
  1400, new 0 → 25) = 85 · a replacement whose old final is below its previous, or whose new current is below its start, is refused
  — proves FR-7
- [AC-9] Flat, per room, per person and per vehicle lines equal price × quantity with no VAT added. A price of 0 and 0 occupants each
  give a 0 đ line. With 3 people until 2027-01-20 and 2 from then, January's per-person line uses 2; vehicles the same way. A bill total
  is the sum of the rounded lines — proves FR-1, FR-3, DEC-3
- [AC-10] As `app`: `SELECT` on the three tables works; `INSERT`, `UPDATE`, `DELETE` and `TRUNCATE` are refused, and
  `TestLoginTableGrants` lists the three tables. As `owner`: an overlapping tariff or VAT row, a VAT row without `confirmed_on`, and a
  row with valid_to = valid_from are refused. Closing the open seed tariff and adding a successor from the next day works, and periods
  before and across the change price from the right rows. Changing a price, a tier, a start date or an end date already set, deleting a
  row or truncating a table is refused — proves FR-8, §4 Duplicates, §4 Permissions, §4 Lifecycle
- [AC-11] An input whose amount would overflow int64 is refused `amount_too_large`, not wrapped — proves §4 Money
- [AC-12] Refused `invalid_input`: a negative price, rent, reading, count or quota, and a move-out before the move-in. Refused
  `no_count`: no count covering the last day, and two overlapping on it — proves FR-12, FR-1, §4 Input
- [AC-13] The VAT examples in §3, with the invented 10% rate:
  - all cases in this AC except the seeded-database ones use the invented rates as test fixtures, passed as values;
  - window wholly at 10% → one line of 259,468;
  - window holding 8% and 10%, no reconciliation date → held `vat_date_unconfirmed`, no amount to issue; the preview shows 254,750 at 8%
    and 259,468 at 10%;
  - reconciliation date 2026-12-31 → 254,750 at 8%; 2027-01-03 → 259,468 at 10%; 2026-12-30 or 2027-01-08 → `invalid_vat_date`
    (the window is 2026-12-31 to 2027-01-07, both included). Both priced results are marked as priced from a reconciliation date;
  - a single-rate window (2027-01-15 to 2027-01-22) with a reconciliation date of 2027-01-23 → `invalid_vat_date`, not ignored;
  - against the test database with only the invented 8% fixture (no 2027 row): the window 2026-12-31 to 2027-01-07 with no date → `vat_date_unconfirmed`; with 2027-01-03 → `no_vat_rate`;
    with 2026-12-31 → 254,750 at 8%, marked as priced from a reconciliation date. With no date, the preview shows 254,750 at 8% and
    names 2027-01-01 as the first day without a rate. A window wholly in 2027 → `no_vat_rate` with the window's first day;
  - a flat electricity line in the same period gets no VAT

  — proves FR-11, DEC-3, DEC-9

## 8. Trace check

- [x] every FR points to an OUT: FR-1–3 → OUT-1 · FR-4–5 → OUT-2 · FR-8 → OUT-3 · FR-6–7 → OUT-4 · FR-9, FR-11 → OUT-1, OUT-3 ·
  FR-10, FR-12 → OUT-1
- [x] every AC proves an FR, a "now" edge case or a DEC. DEC-1, DEC-2 and DEC-8 → AC-5 · DEC-3 → AC-9, AC-13 · DEC-4 → AC-3 · DEC-5 →
  AC-1, AC-3 · DEC-9 → AC-13. DEC-6 and DEC-7 are seed and process choices, checked by AC-6, AC-10 and in review
- [x] every "now" edge case has an AC: Input → AC-2, AC-6, AC-8, AC-9, AC-10, AC-12 · Duplicates, Permissions and Lifecycle → AC-10 ·
  Retry → AC-1 · Money → AC-2, AC-7, AC-11 · Time and dates → AC-3, AC-5, AC-6, AC-7, AC-13 · EVN facts → AC-3
