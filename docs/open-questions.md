# Open questions

Status: Draft, 2026-12-22. An answered question moves to the bottom table with its date. Agents never answer these by guessing.

"Blocks" is the roadmap row that can't pass its SPEC without an answer. Q-10 is settled. No open question here blocks row 1.

## Must be answered

| # | Question | My default | What the answer changes | Blocks |
|---|---|---|---|---|
| Q-2 | What is the VAT rate on electricity from 2027-01-01? The 8% rate ends on 2026-12-31, and no extension was reported by mid-December | None. Refuse to issue | One row of data. **Without it, January electricity can't be billed** | 8 |
| Q-4 | If the tariff or VAT rate changes inside a billing period, how is usage split? | Split usage and tier limits by number of days, then price each part | The tiered calculation and its tests | 2 |
| Q-5 | What are her real numbers: rooms, rent, price per kWh and per m³, fixed fees? Is the kWh price final, with VAT included? | Price is final, VAT included. Test with invented numbers | Her setup data, and how the room check compares | 6 |
| Q-6 | On which day does she bill? Is rent paid for the coming month or the past one? | One bill per calendar month: that month's rent, plus usage since the last reading | Period dates, proration, the due date | 5 |
| Q-17 | Can she issue bills with electricity before the shared EVN invoice arrives? | No decision. The owner will check her billing routine. Show "not checked" in the meantime | Whether bills can be issued or only previewed while waiting | 6 |

## Has a safe default

| # | Question | Default | What the answer changes | Decide by |
|---|---|---|---|---|
| Q-7 | Does the move-out day count as a day of rent? | No, so a new tenant can move in the same day | Proration by one day, the overlap rule | 4 |
| Q-8 | People or vehicles change mid-month. Which number counts? | Last day for per-person and per-vehicle fees. Confirm when EVN changes the declared quota before using it in a comparison (Q-1) | Quota, per-person and per-vehicle lines | 2 |
| Q-9 | When is usage "unusually high"? | More than twice the room's last usage | One number | 5 |
| Q-11 | Which language does a tenant's bill page open in? | Vietnamese, with a switch to English | One setting | 9 |
| Q-12 | How long are ID numbers and old tenants' data kept? | Until the landlord deletes them. To settle before other landlords join | A deletion feature, not on this roadmap | 4 |
| Q-13 | Is a reading ever a decimal, for example 12.5 m³? | No, whole numbers | Column type, keyboard | 5 |
| Q-14 | Do the Vietnamese words in `domain.md` sound right to her? | Use the list as it is | Text only | 6 |

## Answered

| Date | Question | Answer |
|---|---|---|
| 2026-12-22 | Q-1 · Which EVN comparison applies? | She has both types of renters. Use the [confirmed cases](domain.md#evn-comparison-rules-q-1) and hold unconfirmed cases. For non-family students or workers, tier 2 for all metered use requires both a lease under 12 months and inability to declare all users |
| 2026-12-22 | Q-3 · What if electricity charges exceed the invoice? | Block a confirmed covered excess. Hold mixed cases for a documented determination of coverage, then recheck covered charges. [Invoice checks](domain.md#two-checks-before-issuing). Q-17 remains open |
| 2026-12-22 | Q-10 · How does she sign in and recover access? | Phone number and password. The app owner resets passwords with an owner-only command |
| 2026-12-22 | Q-15 · How do existing rentals start? | Start fresh. Prior debt and credit stay in the notebook. Use the last billed meter readings for the first app period |
| 2026-12-22 | Q-16 · What happens to deposits already held? | Choose once per landlord account. Enter the amount held for each existing contract, or leave all existing deposits in the notebook for manual settlement. New deposits follow the normal flow |
| 2026-12-22 | Which PostgreSQL image? | `postgres:19.0-alpine3.25` for development, tests and deployment |
| 2026-12-22 | One EVN meter or many? | One EVN invoice for the building. Each room has its own meters |
| 2026-12-22 | How is electricity priced? | One fixed price per kWh for all rooms |
| 2026-12-22 | What else is charged? | Water by meter and a fixed fee per room. Other landlords differ, so keep all methods |
| 2026-12-22 | Keep ID numbers in v1? | Yes: optional, encrypted, masked |
| 2026-12-22 | Second language? | English, for landlord screens and tenant bills |
| 2026-12-22 | goose or golang-migrate? | goose, as in the owner's other project |
| 2026-12-22 | Who approves what? | INTENT, SPEC, PLAN and PROOF each stop. Cards run in one go, except security, personal data, migrations and money calculations |
