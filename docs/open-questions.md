# Open questions

Status: Draft, 2026-12-22. An answered question moves to the bottom table with its date. Agents never answer these by guessing.

"Blocks" is the roadmap row that can't pass its SPEC without an answer. Q-4, Q-8 and Q-10 are settled. Q-18 and Q-19 have safe defaults (hold), so they don't stop row 2 from being built.

## Must be answered

| # | Question | My default | What the answer changes | Blocks |
|---|---|---|---|---|
| Q-2 | What is the VAT rate on electricity from 2027-01-01? The 8% rate ends on 2026-12-31, and no extension was reported by mid-December | None. Refuse to issue | One row of data. **Without it, January electricity can't be billed** | 8 |
| Q-5 | What are her real numbers: rooms, rent, price per kWh and per m³, fixed fees? Is the kWh price final, with VAT included? | Price is final, VAT included. Test with invented numbers | Her setup data, and how the room check compares | 8 |
| Q-18 | Which date fixes the VAT rate on a room's electricity? Decree 181/2025 Art. 16(2)(b) uses the completion of data reconciliation between the parties, at the latest 7 days after the agreed period. Is that, for her bill, the day she and the renter agree the readings? | One rate when the whole window (last day to last day + 7) has one; otherwise hold. Until this is answered, a preview shows the amount for each confirmed rate in the window, and an entered date can't release a real bill (SPEC-02 FR-11, DEC-9) | Which rate applies across 1 January, and whether she must enter a date then | none (row 2 holds) |
| Q-19 | Circular 60 Art. 12(7) and 12(11) adjust tier limits "by the actual days" of a reading period after a new supply, a contract change or a changed reading day. For a room period that isn't one regular month (move-in, move-out, a changed reading day), what are the days divided by: the days of the month, 30, or something else? | Hold quota-based EVN comparisons (and a `metered_tiered` charge) for such periods. Tier 2 for all usage is not held: it has no tier limits | Every first and last month of a rental, and any month whose reading day moved | none (row 2 holds) |

## Has a safe default

| # | Question | Default | What the answer changes | Decide by |
|---|---|---|---|---|

## Answered

| Date | Question | Answer |
|---|---|---|
| 2026-12-25 | Q-63 to Q-72 · Row 10 (move-out electricity, fees, deductions, unbilled months, deposit refund, credit, voiding, move-out date, paper settlements, overrides) | Q-63: (c), the settlement issues with flat electricity "not checked"; the rest as the defaults in [INTENT-10](intent/INTENT-10.md) §5 |
| 2026-12-25 | Q-11, Q-59 to Q-62 · Row 9 (page language, bank details per building, QR amount, transfer message, link lifetime) | Defaults approved as written in [INTENT-09](intent/INTENT-09.md) §5 |
| 2026-12-25 | Q-45 to Q-51 · Row 7 gaps (paying ahead, payment dates, no free-text note, applying deposits, adjustments below 0, who is on Who owes, earlier debt on the bill page) | Defaults approved as written in [INTENT-07](intent/INTENT-07.md) §5 |
| 2026-12-24 | Q-44 · Fixed fees (per room, per person, per vehicle) in a move-in month? | Full price, not prorated (owner; SPEC-06 DEC-3) |
| 2026-12-24 | Q-40 · A flat electricity bill whose room-check comparison can't be priced (no VAT rate, Q-2/Q-18, missing EVN facts, Q-19)? | The owner decided: hold it with the reason. December and January electricity bills may stay held until Q-2 and Q-18 are answered ([INTENT-06](intent/INTENT-06.md)) |
| 2026-12-24 | Q-14 · Do the Vietnamese words sound right to her? | Use `domain.md` §1 as it is (owner, 2026-12-24) |
| 2026-12-24 | Q-5 · Needed for row 6? | No: prices are final with VAT included (SPEC-02 DEC-3, SPEC-03 FR-5); invented numbers until row 8. Q-5 now blocks row 8 |
| 2026-12-24 | Q-43 · Can she correct a mistyped EVN invoice once bills under it are issued? | Yes. The owner decided: the correction is logged and the check reruns; if issued covered charges exceed the corrected invoice, issuing under it is blocked and the excess shown until she voids and reissues ([INTENT-06](intent/INTENT-06.md)) |
| 2026-12-24 | Q-42 · What happens to an adjusted bill's adjustments when she voids it? | The owner decided: they stop counting with the bill and stay visible. The void screen lists them, and she adds on the replacement only what still applies ([INTENT-06](intent/INTENT-06.md)) |
| 2026-12-24 | Q-41 · Can an adjustment change an issued electricity charge? | No. The owner decided: adjustments use fixed reasons with no electricity reason; a wrong electricity charge is voided and reissued, so the room check and invoice cap run again ([INTENT-06](intent/INTENT-06.md)) |
| 2026-12-24 | Q-17 · Can she issue bills with electricity before the shared EVN invoice arrives? | No. The owner decided: a bill with electricity shows "not checked" and waits until the invoice is entered. Bills without electricity issue normally ([INTENT-06](intent/INTENT-06.md)) |
| 2026-12-24 | Q-6 · Is rent for the coming month or the past one? | The owner decided: the bill made from month M's readings charges month M's rent, prorated by days in the move-in month. No due date on the bill in row 6 ([INTENT-06](intent/INTENT-06.md)) |
| 2026-12-24 | Q-6 · Which month does a reading close? | The owner decided: all rooms use the same calendar month in Asia/Ho_Chi_Minh. A reading for December closes December even if the meter was read or the number arrived or was entered in early January. Those dates do not shift the room to a different billing cycle. Existing rules for partial periods and Q-19 holds still apply. |
| 2026-12-24 | Q-9, Q-13 and Q-34 to Q-39 · Row 5 gaps (high-usage warning, whole numbers, timing her, which contracts are listed, metering restarts, meter replacement, missing months, start-reading typos) | Defaults approved as written in [INTENT-05](intent/INTENT-05.md) §5 |
| 2026-12-24 | Q-7 · Does the move-out day count as a day of rent? | No. A contract covers its start date up to, not including, the move-out date, so a new tenant can move in the same day |
| 2026-12-24 | Q-12 · How long are ID numbers and old tenants' data kept? | Until the landlord deletes them. No deletion feature on this roadmap; settle before other landlords join |
| 2026-12-24 | Q-26 to Q-33 · Row 4 gaps (deposit actions, paper settlement before row 10, changes during a contract, EVN evidence, deposit choice lock, tenant details, mistaken contracts, which rooms can be let) | Defaults approved as written in [INTENT-04](intent/INTENT-04.md) §5 |
| 2026-12-23 | Q-20 · Real or invented numbers for row 3? | Invented numbers, one fee per method. Her real rooms and prices go in after row 8. Q-5 stays open |
| 2026-12-23 | Q-21 · What does "one room can have its own price" mean? | Both: a room's own list rent, and its own fee rule, which may change the method as well as the price |
| 2026-12-23 | Q-22 · Can rooms and fee rules be deleted? | Only while nothing refers to them. After that a rule is ended on a date and a room is archived (history kept), which is not "under repair" |
| 2026-12-23 | Q-23 · One building or several? | The data and screens allow several. The app opens straight into the building when there is only one. Her real count is part of Q-5 |
| 2026-12-23 | Q-24 · A landlord price changes mid-period? | Changes start on the first day of a billing period, using the Q-6 convention (default: calendar month). Applies to price changes, method changes and ending a room rule (SPEC-03) |
| 2026-12-23 | Q-25 · Are price changes logged? | Yes, from row 3. Every change that affects charges, creation and deletion included, goes into `activity_log` in the same transaction. Corrects SPEC-02 §5, which said row 6 |
| 2026-12-22 | Q-1 · Which EVN comparison applies? | She has both types of renters. Use the [confirmed cases](domain.md#evn-comparison-rules-q-1) and hold unconfirmed cases. For non-family students or workers, tier 2 for all metered use requires both a lease under 12 months and inability to declare all users |
| 2026-12-22 | Q-3 · What if electricity charges exceed the invoice? | Block a confirmed covered excess. Hold mixed cases for a documented determination of coverage, then recheck covered charges. [Invoice checks](domain.md#two-checks-before-issuing). Q-17 remains open |
| 2026-12-23 | Q-4 · Tariff or VAT rate changes inside a billing period? | Tariff change: split usage and tier limits by number of days, then price each part. VAT change (narrowed with SPEC-02 DEC-9): no split; one rate from the VAT window, or a hold (Q-18) |
| 2026-12-23 | Q-8 · People or vehicles change mid-month: which count? | Last day of the period for per-person and per-vehicle fees. Hold the EVN comparison when declared people change mid-period until the effective EVN quota is confirmed. The hold covers every category, families included (owner, 2026-12-23); a family exemption may be revisited once EVN's treatment is confirmed |
| 2026-12-22 | Q-10 · How does she sign in and recover access? | Phone number and password. For the family pilot, the app owner can create landlord accounts and reset landlord passwords through web Admin. The app shows the generated password to the owner once for direct handover. The owner CLI remains available for setup and recovery. See the [revised intent](intent/INTENT-01.md). |
| 2026-12-22 | Q-10 · What does the family pilot trust the owner to do? | An Admin session cannot access a landlord's rooms, tenants, readings, bills or money. The owner knows the generated password and could sign in as the landlord while it remains valid. The pilot trusts the owner to give it privately to the landlord and never use it to sign in. Store only the hash and never log the password. |
| 2026-12-22 | Q-10 · Does resetting a password re-enable a disabled landlord account? | No. Both web Admin and CLI resets preserve the account's disabled status. The landlord cannot sign in with the new password until the Admin explicitly re-enables the account in a separate action. |
| 2026-12-22 | Q-10 · When does a web session expire? | Admin sessions expire after 30 minutes of inactivity. Landlord sessions still expire 30 days after sign-in, with no inactivity timeout (DEC-3). |
| 2026-12-22 | Q-10 · When must the Admin re-enter their own password? | The Admin must enter their current password every time they create a landlord account, reset its password, disable it or re-enable it on the web. Each confirmation applies to one action on one landlord, even immediately after sign-in or another confirmation. |
| 2026-12-22 | Q-10 · Should Admin actions be audited? | Yes. Keep an append-only account audit log from row 1, separate from the landlord's financial activity log. See [Admin decisions for the family pilot](#admin-decisions-for-the-family-pilot). |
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

### Admin decisions for the family pilot

On 2026-12-22 the owner delegated the remaining row 1 Admin choices. These decisions supplement Q-10 for
the [revised intent](intent/INTENT-01.md). The existing approved SPEC and PLAN cover the earlier CLI-only design.

**Access and recovery**

- The app owner is the only Admin. Use the same bilingual phone-and-password sign-in. The server determines the
  role after authentication and opens either Admin or landlord Home. The login page must describe the 30-day
  session as a landlord benefit. Admin sessions expire after 30 idle minutes.
- Keep Admin separate from landlord memberships. An Admin session has no landlord context. A landlord cannot
  access any Admin page or submit an Admin action. Check every request, including direct requests to a URL.
  Keep the database owner's credentials out of the web server. Limit account operations to the privileges they need.
- Show the landlord name, masked phone number and enabled or disabled status. Use a stable account identifier
  to distinguish similar entries. Confirm the selected account and action before asking for the Admin password.
  The web controls cannot target the Admin, grant roles, delete accounts or sign in as a landlord.
- Use the owner CLI to create the first Admin or recover Admin access. Keep existing landlord CLI operations
  available for recovery. Apply the same account status, session revocation and audit rules through both paths.

**Changes and retries**

- Require a fresh Admin password for each of the four web actions in Q-10. Apply the existing sign-in attempt
  limits to confirmation failures against the Admin and client address. A failed confirmation must never count
  against the selected landlord. Background requests cannot extend the Admin session.
- Disabling an account or resetting its password revokes all its sessions in the same transaction. Check for
  concurrent sign-ins. Re-enabling allows a new sign-in and never restores an old session. A reset leaves
  the enabled or disabled status unchanged.
- A repeated submission must not create another account or rotate a password twice. Reveal the generated password
  once, only after the change commits. Keep it out of URLs, caches and logs. If the handover is lost, use a
  new, separately confirmed reset. The pilot relies on the owner's discretion as described in Q-10.

**Account audit**

- Record Admin access to the account list and successful, denied and failed account operations, including CLI
  setup and recovery. Record the time, actor ID or owner CLI, action, target ID when known, channel and outcome.
  Use fixed reason codes. Exclude names, phone numbers, addresses, passwords, hashes, tokens and form contents.
- Write each successful change and its audit entry in one transaction. If the audit write fails, roll back
  the change and reveal no password. Record refused or failed attempts separately so a rollback cannot erase
  them. Restrict review to the app owner. Web users cannot edit or delete entries.
- Keep this log separate from the landlord-scoped money log in SPEC-01 DEC-7. Check that neither role can read
  the other role's data, that a failed audit write prevents a change, and that retries produce only one success.

Design references include OWASP's [authorization guidance](https://cheatsheetseries.owasp.org/cheatsheets/Authorization_Cheat_Sheet.html)
and [logging guidance](https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html).
