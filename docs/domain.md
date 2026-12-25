# Domain: terms and billing rules

Status: Draft, 2026-12-22. `Q-n` points to `docs/open-questions.md`. Never fill in an open question by guessing.

## 1. Terms

The Vietnamese words are the ones the screens use. They need a check by the first user (Q-14).

| English (code) | Vietnamese (screens) | Meaning |
|---|---|---|
| landlord | chủ trọ | The account that owns the data. Not the same as a user |
| user | người dùng | A person who logs in. Linked to a landlord by a membership |
| building | nhà trọ | One rental address |
| room | phòng | Vacant (trống), occupied (đang thuê) or under maintenance (đang sửa) |
| tenant | người thuê | A person living in a room |
| representative | người đại diện | The one tenant who receives the bill |
| contract | hợp đồng | One rental of one room, from move-in to move-out. Owns the bills and the debt |
| deposit | tiền cọc | Money held for the tenant. Not income |
| meter | đồng hồ điện / nước | Each room has one for electricity and one for water |
| reading | chỉ số (số cũ, số mới) | The number on a meter |
| charge rule | cách tính tiền | A dated price and method for one fee |
| quota | định mức | The kWh limits of one household in the electricity tiers |
| bill | phiếu tiền phòng | Avoid "hóa đơn" on screens: it can be read as an official tax invoice |
| to issue | chốt phiếu | Freezes the bill |
| to void | hủy phiếu | Cancels an issued bill, which stays visible |
| adjustment | điều chỉnh | A signed amount that corrects the debt |
| payment | thu tiền | Money received, in cash (tiền mặt) or by transfer (chuyển khoản) |
| balance owed | còn nợ | Issued bills + adjustments - payments |
| credit | tiền dư | A negative balance: the tenant has paid ahead |
| move-out settlement | quyết toán trả phòng | The last bill and the deposit refund |
| EVN invoice | hóa đơn điện EVN | What EVN charges the landlord for the building |

## 2. The first user today (told by the owner, 2026-12-22)

- Renters send her their electricity and water numbers each month. She works out what each one owes from the agreed deal.
- Every room has its own electricity and water meter. EVN sends her **one invoice for the whole building**.
- Both family households and students or workers outside a family household rent rooms here.
- She charges one fixed price per kWh for all rooms, water by meter, and a fixed fee per room, on top of rent.
- **This is only her case.** Other landlords have other policies, so every method in section 3 stays in v1.

Unknown: her real prices, number of rooms and billing day (Q-5, Q-6).

### Starting with existing rentals (Q-15, Q-16)

- Pick the first period to bill in the app. Keep each contract's real move-in date. Use the last readings already billed on
  paper as the starting values for the app. Otherwise the first bill could charge for months of usage already paid for.
- Start each contract's app balance at zero. Leave earlier debt, credit and payments against those balances in the notebook.
  Only the new periods count towards the app's "Who owes" list and the two-month comparison.
- The landlord chooses **once for the account** how to handle deposits already held. Either enter the amount still held for
  each existing contract, or settle all pre-existing deposits in the notebook. This choice never transfers debt or credit.
  Record new deposits normally in either case.

## 3. Charge rules

| Method | Amount | Typical use |
|---|---|---|
| `metered_flat` | usage × price | Water, or electricity at one price |
| `metered_tiered` | usage split over the electricity tiers, by quota | Electricity at the regulated price |
| `per_room` | price | Maintenance, rubbish, wifi |
| `per_person` | price × occupants | Water or rubbish by head |
| `per_vehicle` | price × vehicles | Parking |

- A rule belongs to a building. A room can have its own rule for the same fee, and that one wins. A price of 0 means "not charged".
- Every rule, rent amount, tariff and VAT rate has a start date and an optional end date. A new price is a new row. Old bills never change.
- The "maintenance fee" is a fixed monthly charge to the tenant. Repairs the landlord pays for are expenses and are not in v1.
- The proposed count for per-person and per-vehicle fees is the last day of the billing period (Q-8).
  If declared occupants change during a period, the timing of the EVN quota change still needs confirmation under Q-8.

## 4. Meter readings

- Usage = new reading - previous reading. Start from the move-in reading for a new rental or the last billed reading for an existing rental.
- Lower than the previous reading → it can't be billed until corrected or recorded as a meter replacement.
- Unusually high → a warning she can accept. Threshold: Q-9.
- Meter replaced: (old meter's final - its previous) + (new meter's current - its start).
- Zero usage is valid and gives a line of 0 đ.

## 5. Electricity (legal risk)

### Tariff to seed

Residential, effective 2026-11-01, Decision 2892/QĐ-BCT, before VAT. The owner supplied these figures.
[VTV](https://vtv.vn/chinh-thuc-gia-dien-sinh-hoat-con-5-bac-cao-nhat-3844-dong-kwh-100261104115102741.htm) reports the same ones.

| Tier | kWh per full quota | VND/kWh |
|---|---|---|
| 1 | 0-100 | 1,901 |
| 2 | 101-200 | 2,289 |
| 3 | 201-400 | 2,894 |
| 4 | 401-700 | 3,456 |
| 5 | 701+ | 3,844 |

### EVN comparison rules (Q-1)

[Circular 60/2025/TT-BCT, Article 12(5)(b)–(c), pp. 10–11](https://datafiles.chinhphu.vn/cpp/files/vbpq/2025/12/60-bct.pdf#page=10)
distinguishes the cases below. [Article 21(1), p. 20](https://datafiles.chinhphu.vn/cpp/files/vbpq/2025/12/60-bct.pdf#page=20)
ties the start of point (c) to the next average retail price adjustment after Decision 14/2025/QĐ-TTg.
[EVN announced the adjustment effective 2026-11-01](https://evn.com.vn/d/vi-VN/news/EVN-thong-tin-ve-viec-thuc-hien-chinh-sach-gia-dien-tu-ngay-1112026-60-3557-510202).
Sources checked 2026-12-22.

| Confirmed case | How to calculate the comparison |
|---|---|
| Family household | One full quota per household |
| Students or workers outside a family household, users fully declared | Use the residence-based quota, one quarter per person |
| Same renter category, lease **under 12 months** and the landlord **cannot fully declare** the users | Use the period's tier 2 price for all consumption at the supplier meter |
| Unknown facts or an unconfirmed rule | Hold affected bills and explain what needs checking |

The last pricing case requires both conditions. A blank declaration field means unknown. The lease length alone never selects
tier 2. Test the 12-month boundary and a short lease with full declarations. Tier limits scale with quota. One person gets
25, 50, 100 and 175 kWh. Four people get 100, 200, 400 and 700. Five people get five quarters.

These rules describe the supplier meter. They give no formula here for splitting one invoice across rooms.
Keep the landlord's room charge rule separate from the comparison. Hold a bill if its comparison basis is unconfirmed.

### VAT

- 8% until 2026-12-31. From 2027-01-01 there is **no confirmed rate (Q-2)**.
- If no confirmed rate or tariff covers the period, refuse to issue and say which one is missing.

### Two checks before issuing

1. **Room check.** If the flat charge exceeds the confirmed comparison for the same usage, show both amounts and log her
   acknowledgement. This step cannot clear a hold or waive the invoice cap.
2. **Shared invoice check (Q-3).** Article 12(5)(c) limits total collections for the covered renters without a direct
   supplier contract to the monthly supplier invoice. Compare electricity charges for that invoice and period on the same
   VAT basis. Count live charges already issued plus the proposed batch once. Recheck at issue time.

| Situation | What the app does |
|---|---|
| Cap clearly applies and covered charges exceed the invoice | Block issuance for the affected invoice. Show the charges, invoice amount and excess. Recheck after corrections |
| Mixed building with an excess and unclear coverage | Hold affected bills for review. Document which charges the cap covers and the basis for that decision, then recheck the covered charges. Block any remaining covered excess |
| Invoice has not arrived | Show "not checked". Bills with electricity wait until the invoice is entered; bills without electricity issue normally (Q-17, decided 2026-12-24) |

Test a total equal to the invoice, an excess of 1 đ, a mixed review with and without evidence, and two batches that
would exceed the cap together. A warning acknowledgement alone never releases a blocked or held bill.

**Correct room tiers can still exceed the EVN invoice.** Two rooms use 120 kWh each, one with 1 person and one with 3:

| | Before VAT |
|---|---|
| Room with 1 person (quota 1/4) | 318,570 |
| Room with 3 people (quota 3/4) | 245,580 |
| Proposed room total | **564,150** |
| One shared meter, 240 kWh, quota 1 | **534,760** |
| Excess before VAT | **29,390** |

### Golden tests (8% VAT)

| Usage | Occupants | Before VAT | After VAT |
|---|---|---|---|
| 120 kWh | 4 (quota 1) | 235,880 | 254,750 |
| 120 kWh | 1 (quota 1/4) | 318,570 | 344,056 |
| 80 kWh | 2 (quota 1/2) | 163,720 | 176,818 |
| 350 kWh | 4 (quota 1) | 853,100 | 921,348 |

Recomputed independently on 2026-12-22: all four match. Also test zero usage, exact tier limits, 5 or more occupants, a missing tariff or
VAT rate, and a price change inside a period (Q-4).

## 6. Bills

- A bill belongs to one contract, one period and one type: `monthly` or `settlement`.
- **Preview** calculates and saves nothing. **Issue** freezes the bill with everything used: readings, usage, quantities, prices, tariff, VAT.
- Issue the ready rooms and list the others with a reason. A room error affects that room. A shared invoice hold affects the
  bills under review together. Other invoices can proceed independently.
- At most one live bill per contract, period and type. Issuing twice returns the existing bill.
- To correct a bill, add an adjustment with a reason or void it and issue a new one. A voided bill stays visible.
  Retrying the same adjustment changes the balance only once.
- Rent is prorated by days occupied / days in that month. The amount can be overridden on one bill, with a note.
- The move-in day counts and the move-out day doesn't (Q-7).
- Round half up to whole VND once per line, after VAT. The total is the sum of the rounded lines.
- Built in row 6 (SPEC-06):
  - A month's bills are every contract with a day in it, from the first app month, not cancelled, not settled on paper, and not
    moving out in that month (the move-out month waits for row 10). The period starts on the move-in day in the first month.
  - Fixed reasons only, no free text. Rent change: agreed discount, part of the month, other; the normal rent is kept beside it.
    Void: wrong reading, wrong price or terms, issued by mistake. Adjustment: discount, fee waived, rent correction, water
    correction, other fee. There is no electricity adjustment: a wrong electricity charge is voided and issued again.
  - A voided bill's adjustments stop counting; the void page lists them so she can add them again to the new bill.
  - A contract with a live bill can't be cancelled; one with any bill can't be deleted; a paper move-out can't fall in or before
    a month that has a live bill. A contract settled on paper takes no new bill, void or adjustment until the move-out is undone.
- Built in row 10 (SPEC-10):
  - A move-out on day D that isn't a day 1 has a **settlement** bill for [day 1 of D's month or the move-in, D): prorated rent,
    usage to the final readings, `per_room`, `per_person` and `per_vehicle` fees at full price, then the deductions (damage or
    repairs, cleaning, other unpaid fee; one amount each, no free text). On day 1 there is no settlement month: only
    deductions, or no bill at all. Every month before D's month must already have a live monthly bill.
  - On the settlement only, a flat electricity line issues "not checked" (no EVN invoice, or no comparison) once she ticks the
    box; the snapshot says why. A covered excess under an entered invoice still blocks it.
  - A moved-out contract's monthly bills can't be voided or adjusted; the settlement can be adjusted. Voiding the settlement
    undoes the move-out (and its deposit application) in the same transaction; a move-out with no bill has "Undo move-out".

## 7. Debt and payments

- **Balance = issued bills + adjustments - payments + reversals**, always calculated. Voided bills and their adjustments
  don't count. Nothing stores a balance or which bill a payment paid (SPEC-07 FR-1).
- The previous balance appears on a new bill as information, never as a charge line.
- Payments settle the oldest unpaid bill first. Anything left over is credit for the next bill.
- A payment is an amount, cash or transfer, and the day received: not after today, not before the contract's first app
  month, except today. It has no note. Above what is owed, she confirms the part kept as credit first (SPEC-07 FR-3 to FR-5).
- A payment typed wrongly is reversed by a second entry, dated today, not edited or deleted. A reversal can't be reversed.
- A cancelled or paper-settled contract takes no payment, reversal or deposit application; its balance is frozen.
- A contract moved out in the app (row 10) still takes payments, reversals and deposit applications, and stays on Who owes
  while it owes, with its representative on the earlier of today and the day before the move-out. Credit paid ahead is handed
  back with a **credit return** (a payment of kind `credit_return`, cash or transfer, at most the credit), which counts against
  what was paid. A payment can't be reversed once that would leave less paid than was handed back.
- A new tenant never inherits the old tenant's debt, because debt belongs to the contract.

## 8. Deposits and move-out

- Deposits are held money: received, applied to a debt, or refunded. They are never counted as income.
- An opening deposit records what is still held at setup. It increases the held amount once and creates no new cash receipt,
  rent charge or payment. A deposit kept on paper stays outside the app's arithmetic. Flag it for manual review at move-out.
- Never apply or refund more than the amount held, even when two requests arrive together. Retrying a deposit entry
  has the same effect as submitting it once.
- Applying a deposit to a debt writes an `applied` deposit entry and a payment of method "deposit" linked to it, both dated
  today, at most the deposit held and the balance owed. Undoing it reverses both together (SPEC-07 FR-9, FR-10).
- **Held = opening + received - applied - reversals of opening or received + reversals of applied**, one SQL function
  (`deposit_held`). A received or opening entry can't be reversed below what was used for bills (SPEC-07 FR-11).
- At move-out, record final readings and issue a settlement bill for prorated rent, usage, fees and deductions. Apply only
  deposits tracked in the app and show the refund or debt remaining. Reconcile any deposit kept on paper separately.
- Built in row 10 (SPEC-10): one tap on the move-out page records the move-out, issues the settlement and applies the deposit
  held to the balance (an `applied` entry naming the move-out, at most 1,000,000,000 per entry). The refund is a `refunded`
  deposit entry (cash or transfer, from the move-out day to today, at most what is held), reversible once. **Held** also
  subtracts refunds and adds their reversals. With the notebook deposit mode, an existing contract's old deposit stays in the
  notebook: the page says so and she ticks that she settled it by hand. The paper move-out (row 4) is no longer offered;
  existing paper settlements stay and keep their undo.

## 9. Activity log

Every money change adds one entry in the same transaction: who, when, what, before, after. Entries are never changed or removed.
