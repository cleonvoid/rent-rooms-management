# Database design

Status: Draft, 2026-12-22. Each feature's SPEC settles its columns. Migrations come with its BUILD.

Use PostgreSQL 19.0 in development, tests and deployment. The [official Docker image](https://hub.docker.com/_/postgres)
is `postgres:19.0-alpine3.25`.

## 1. Isolation: row-level security plus composite foreign keys

**Recommended: both, because each covers a gap in the other.**

| | Stops | Doesn't stop |
|---|---|---|
| Row-level security (RLS) | A query that forgets `WHERE landlord_id = …` from reading or changing another landlord's rows | A row of landlord A pointing at a room of landlord B: PostgreSQL's foreign key checks bypass RLS |
| Composite foreign keys | Rows linking across landlords | Reading another landlord's rows |

How it works:

- Three database roles. `owner` runs migrations and the account command. `app` runs the web server: it owns no tables and can't bypass RLS.
  `accounts` can't log in; it owns the narrow account functions the web Admin and the command call (SPEC-01 DEC-9).
- Each request runs in a transaction that first sets `app.landlord_id` for that transaction only, taken from the session and never from the
  URL or a form.
- Every landlord-owned table has RLS enabled and forced, with one policy for reading and writing:
  `landlord_id = nullif(current_setting('app.landlord_id', true), '')::uuid`. Not set → no rows.
  The `nullif` matters: on a reused connection the setting can come back as an empty string, which isn't a valid uuid.
- Every landlord-owned table has `UNIQUE (landlord_id, id)`, and every link between them is `(landlord_id, x_id) → x (landlord_id, id)`.

Three deliberate exceptions, each with its own test:

1. **Login tables** (`users`, `memberships`, `sessions`, `login_attempts`, `login_waits`, `admin_sessions`) are read before the landlord is known.
   `account_audit` is not landlord-owned and `app` can't touch it. `landlords` has one extra policy, for `accounts` only.
2. **Reference tables** (`tariffs`, `tariff_tiers`, `vat_rates`, `banks`) are shared. `app` can only read them.
3. **The public bill page** has no login. One database function turns a live link's token into its landlord and bill, and nothing
   else; the request then reads that one bill under the normal landlord policies, and the page shows only its public fields
   (SPEC-09 DEC-1, checked by a test on the page's HTML). The function `bill_link_target(token)` is `SECURITY DEFINER`, owned by
   `owner`, with a fixed search path; only `app` may call it. It reads through one extra policy, `bill_links_lookup FOR SELECT TO
   owner`, so `owner` can read every landlord's link tokens directly (PLAN-09 §0, approved): it already runs the migrations, and a
   token opens only the public page.

Test for every route: log in as landlord A, use landlord B's ids, expect 404 and no change in B's data. A second test lists all tables with a
`landlord_id` and checks for a forced policy outside the named login exceptions. Test those exceptions separately.

## 2. Conventions

- Ids: `uuid` from `uuidv7()`. Money: `bigint` VND. Moments: `timestamptz`. Business days: `date` in `Asia/Ho_Chi_Minh`.
- `period` is the first day of the billed month.
- Date ranges include the start and exclude the end. No overlap is enforced with `EXCLUDE USING gist` (`btree_gist` extension).

## 3. Tables

"L" = landlord-owned: has `landlord_id`, RLS and composite foreign keys.

### Accounts (roadmap row 1)

| Table | Main columns | Keys and constraints |
|---|---|---|
| `landlords` | name | |
| `users` | phone, password_hash, language `vi`/`en`, is_admin, disabled_at, auth_epoch | unique normalized phone number (Q-10); only Admin actions set disabled_at; an Admin has no membership |
| `memberships` | user_id, landlord_id, role | primary key (user_id, landlord_id); role can only be `owner` |
| `sessions` | token_hash, user_id, landlord_id, expires_at | only the hash is stored; links to `memberships` |
| `login_attempts` | address_key, at | short-lived rate limit by client address |
| `login_waits` | phone_key, failures, locked_until | growing waits per phone number, registered or not (SPEC-01 DEC-4) |
| `admin_sessions` | token_hash, user_id, last_seen_at, expires_at | Admin only, no landlord; 30 idle minutes (SPEC-01 FR-11) |
| `account_audit` | at, actor_user_id, channel, action, target_landlord_id, outcome, reason, request_id | insert only, ids and codes only; unique request_id among successes (SPEC-01 FR-12) |

The app owner manages landlord accounts from web Admin through narrow database functions, and keeps the command for setup and
recovery (SPEC-01 DEC-9). Keep the login phone number in `users`. For rate limiting,
the proposed design uses separate keyed digests of the normalized phone number and client address. Count attempts for unknown numbers too.
Test that failed attempts and password resets leave no raw phone number or password in the attempt table, activity log or server logs.

### Activity log (first roadmap row that writes money, SPEC-01 DEC-7)

| Table | Main columns | Keys and constraints |
|---|---|---|
| `activity_log` L | at, user_id, action, entity, entity_id, before, after | `app` can only insert and read; triggers refuse update, delete and truncate for every role; **no foreign keys** (an entry outlives what it names). Created in row 3 (SPEC-03, Q-25) |

Row 3 on: one trigger logs every insert, update and delete of `buildings`, `rooms`, `fees` and `charge_rules` in the same
transaction, with `user_id` from `app.user_id` (SPEC-03 DEC-1).

### Buildings and prices (rows 2 and 3)

| Table | Main columns | Keys and constraints |
|---|---|---|
| `tariffs` | decision, valid_from, valid_to (empty = open) | not blank; valid_to > valid_from; no overlap (`EXCLUDE USING gist` on the `daterange`, no `btree_gist` needed). Seed: Decision 2892 from 2026-11-01 |
| `tariff_tiers` | tariff_id, tier, upper_kwh (per full quota, empty for the last), price (VND/kWh before VAT) | primary key (tariff_id, tier); tier ≥ 1; price > 0; upper > 0; one empty upper per tariff. Tier numbering and rising limits are checked when loaded (`tariff_invalid`) |
| `vat_rates` | rate_bp (800 = 8%), valid_from, valid_to, source, confirmed_on | 0–10000 bp; source not blank; `confirmed_on` required; valid_to > valid_from; no overlap. **No row seeded** (SPEC-02 DEC-6) |
| `buildings` L | name, address, bank_code, bank_account, bank_holder (row 9, for VietQR) | unique name per landlord; bank details all three or none, `bank_code` → `banks`, account 1–19 digits, holder trimmed, 1–50 characters |
| `rooms` L | building_id, name, list_rent (asking price), under_repair, archived_at | name unique in the building among rooms not archived |
| `fees` L | building_id, name, kind (`electricity`, `water`, `other`) | unique name per building; one electricity and one water fee per building; never updated |
| `charge_rules` L | building_id, fee_id, room_id (empty = whole building), method, price, valid_from, valid_to | price 0–1,000,000,000 and empty only for `metered_tiered`; method allowed for the fee's kind (trigger, SPEC-03 DEC-2); dates on day 1 (Q-24); only an empty `valid_to` may be set, once (trigger); room and fee in the same building (composite keys); two overlap checks below |

Use two [partial exclusion constraints](https://www.postgresql.org/docs/19/sql-createtable.html)
on the effective dates. A single equality check on a nullable room would let two building defaults overlap.

- For `room_id IS NULL`, compare landlord and fee (a fee belongs to one building).
- For `room_id IS NOT NULL`, compare landlord, fee and room. The room must belong to the fee's building.
- Both need `btree_gist` for equality on `uuid` (migration 4).
- Test both conflicts, adjacent dates and a room override that runs alongside the building default.

Rates (migration 3): `app` has `SELECT` only. A trigger refuses every update, delete and `TRUNCATE`, except closing an empty
`valid_to` once on `tariffs` and `vat_rates`; `tariff_tiers` never changes. A new rate is a new migration (SPEC-02 DEC-7).

`app` updates only `buildings (name, address)`, `rooms (name, list_rent, under_repair, archived_at)` and
`charge_rules (valid_to)`; it never updates `fees` (SPEC-03 §3). A room's status isn't stored. "Occupied" means it has an active contract, so the two can never disagree.

### Tenants and contracts (row 4, migration 5, SPEC-04)

| Table | Main columns | Keys and constraints |
|---|---|---|
| `rental_setup` L | first_period, deposit_mode | unique landlord_id; first_period on day 1; mode `app` or `notebook`; fixed once any contract exists, cancelled ones included (trigger) |
| `tenants` L | full_name, phone, id_number (AES-GCM ciphertext) | name not blank; **no log trigger**, so no personal data reaches `activity_log` |
| `contracts` L | room_id, start_date, moved_out_on, existing, opening_confirmed, cancelled_at, cancel_reason, request_id, request_hash (migration 6: HMAC of the New contract form keyed from `ID_KEY`; a retry must match it) | **no overlap per room** on `[start_date, moved_out_on)` among contracts not cancelled; fixed cancel reasons; unique (landlord_id, request_id); a settled contract or one holding a deposit can't be cancelled; a cancelled one never changes; a confirmed 0 never stands beside a live opening entry |
| `paper_settlements` L | contract_id, moved_out_on, undoes_id, request_id | insert only for every role; an undo names one existing settlement (not an undo) of the same contract, once; a cancelled contract can't be settled; one live settlement per contract; `contracts.moved_out_on` equals the live settlement's date (deferred check at commit) |
| `contract_rents` L | contract_id, rent, valid dates | no overlap per contract; starts on move-in or a day 1 |
| `contract_vehicles` L | contract_id, count, valid dates | no overlap per contract; any date |
| `contract_occupants` L | contract_id, tenant_id, valid dates, representative, request_id (Add occupant only; migration 7) | no overlap per tenant; one representative at a time; unique (landlord_id, request_id) |
| `contract_evn_facts` L | contract_id, valid dates, category, fully_declared, declared_people, direct_supplier, lease_end | no overlap per contract; empty = not known yet |
| `deposit_entries` L | contract_id, type (opening, received, reversal), amount, entry_date, reverses_id, request_id | insert only for every role; amount > 0; a reversal names an existing opening or received entry of its contract, same amount, once; one live opening, only for an existing contract in `app` mode and not while a 0 is confirmed; none on a settled or cancelled contract |

- The overlap rule uses the real move-out date, not the planned end: many tenants stay on after a lease ends without a new contract.
- Dated rows start inside their contract and only their open `valid_to` may be set, once. A same-day typo fix deletes and inserts.
  A withdraw (SPEC-04 FR-8, migration 8) deletes a scheduled row and clears the end it set: the trigger allows that only while the
  end is still ahead (Asia/Ho_Chi_Minh) and no later row of the series exists.
- The four dated tables and start readings go with a deleted contract (`ON DELETE CASCADE`); deposit entries and settlements block it.
- A room with a live or coming contract can't be archived (trigger on `rooms`). Creating a contract and undoing a settlement lock the
  room `FOR SHARE`, archiving holds its row lock, so the two never cross.
- Existing contracts keep their original dates. Create no opening bill, adjustment or payment for prior debt or credit (Q-15).
- Apply the account choice to all existing contracts (Q-16). In app mode require an explicit amount; 0 sets `opening_confirmed` with no
  entry. In notebook mode there is no opening entry and settlement flags a manual check.
- ID numbers use AES-256-GCM from the Go standard library: version byte, random nonce, the landlord and tenant ids as additional data.
  The key (`ID_KEY`) comes from `server.env` and is **never stored with the database backup**. If the key is lost, the ID numbers are
  lost, so it needs its own safe copy.
- For every deposit change, [lock the contract row](https://www.postgresql.org/docs/19/explicit-locking.html#LOCKING-ROWS)
  before reading the entries. Rows 7 and 10 add applications and refunds, which recheck the amount held in the same transaction and
  test two concurrent requests that together would overdraw the deposit.

### Readings (starting values in row 4, monthly readings in row 5)

| Table | Main columns | Keys and constraints |
|---|---|---|
| `meters` L | room_id, kind (electricity, water) | one meter per room and kind, kept across contracts; a replaced meter keeps its row (SPEC-05 DEC-1) |
| `readings` L | room_id, contract_id, meter_id, type (`start`, `monthly`), period (day 1 of its month), value, read_on; monthly only: version, edit_id, old_final, new_start, accepted_usage | one row per contract, meter, month and type; value 0 to 100,000,000, empty only on a monthly row (cleared, DEC-2); version ≥ 1 with an edit id on monthly rows; only start readings may be deleted, and only with their contract |

- Row 5 (SPEC-05): a monthly row is its cell's version holder; a start row of the same month changes only in the same save. A meter
  replacement is the monthly row's `old_final` and `new_start`; a restarted meter is one more start row in that month (DEC-1).
  `readings_rules` refuses inserts and updates on a cancelled, settled or locked contract's readings (`reading_locked(id)`, false
  until row 6 defined bills; now true under a live bill) and any change of type, contract, meter, room, month or a start's `read_on`. `app` may update only
  value, version, edit_id, read_on, old_final, new_start and accepted_usage, and never deletes a reading directly.
- `evn_invoices` moved to row 6 (§Bills). Migration 10 adds unique (landlord_id, contract_id, id) for `bill_readings`.
- Row 4 records the last billed readings for existing rentals and move-in readings for new ones. Row 5 uses these for the first month.
- Reference both `contracts` and `meters` through unique keys on `(landlord_id, room_id, id)`. Test that a meter in another room
  fails even when the landlord owns both rooms.
- For a first save, insert only if absent. For edits, check the expected version and advance it in the same write.
  A stale request returns the current value and version without changing either. A live bill locks its readings against edits.
  Test the first-save race, a lost response and the out-of-order example in [the readings flow](ux.md#4-weak-signal-on-the-readings-screen).

### Bills (rows 6 and 9)

Row 6 (SPEC-06, migration 10). All L, forced RLS, composite keys; insert-only for `app` unless named.

| Table | Main columns | Keys and constraints |
|---|---|---|
| `evn_invoices` L | building_id, period, kwh, amount (with VAT), version | unique (building, period); `app` updates kwh, amount, version; never deleted |
| `bills` L | contract_id, period, type (`monthly`), total, snapshot (JSON, ids and numbers only), created_xid, issued_at, issued_by, request_id, replaces_id, voided_at, voided_by, void_reason | **one live bill per (contract, period, type)** (partial unique index); unique (request_id, contract); `replaces_id` unique, same contract, period and type, and voided; `app` updates only the three void columns |
| `bill_lines` L | bill_id, position, code, fee_id, charge_rule_id, quantity (exact text), unit_price, before_vat, vat_bp, amount, normal_rent | fee and rule `RESTRICT`, so a used rule can't be deleted (SPEC-03 FR-11) |
| `bill_readings` L | bill_id, contract_id, reading_id, role (start, previous, new) | reading by (landlord, contract, id): a bill can't link another contract's reading; `reading_locked` reads these |
| `adjustments` L | contract_id, bill_id, amount (≠ 0, ±1,000,000,000), reason (fixed list, no electricity), request_id, adjusted_by | unique (landlord, request_id); a live bill and a contract neither settled nor cancelled; never below 0 |
| `rent_overrides` L | contract_id, period, amount, reason (fixed list) | one per contract and month; set or removed only while the month has no live bill; `app` may delete |
| `room_check_acks` L | contract_id, period, flat_amount, comparison_amount, acked_by, acked_at | the latest counts; releases only while both amounts are current |
| `invoice_reviews` L + `invoice_review_items` L | invoice_id, invoice_version, basis (fixed list), reviewed_by; items: contract_id, amount, covered | current only while the invoice version and the counted (contract, amount) set are exactly these; an item names a contract of the invoice's building only; never changed or deleted, and blocks its contract's delete |
| `reconciliation_dates` L | contract_id, period, agreed_on, entered_by | agreed_on inside the month's VAT window (last day of M to day 7 of M+1); the latest counts; never releases a bill until Q-18 |
| `bill_links` L (row 9, migration 12) | bill_id, token (32 random bytes, base64url), created_at, revoked_at, request_id | unique token; one unrevoked link per bill; unique (landlord_id, request_id); made only for a live bill of an open contract; afterwards only `revoked_at` is set, once; never deleted |

- **An issued bill never changes.** Triggers refuse every update but voiding once (not on a settled contract) and every delete.
  Lines and reading links are accepted only in the transaction that inserted their bill (`created_xid = pg_current_xact_id()`,
  the top-level id, also inside a savepoint), so neither a later transaction nor a void can add one. At commit a deferred
  trigger checks the bill has a line and its lines add up to its total.
- A bill can't be inserted for a cancelled or paper-settled contract. A contract with a live bill can't be cancelled; one with
  any bill, voided included, can't be deleted (foreign key); a paper settlement is refused when the move-out month or a later
  one has a live bill. Overrides, acknowledgements and dates go with a deleted, never-billed contract; a review item blocks the delete.
- `reading_locked(r)` is true while a live bill links `r`. Every change but lines and links is logged by `log_change()`.
- Lock order for every path (PLAN-06 §4): invoice row → contract rows by id → bill row; a readings save takes the contract
  `FOR SHARE`. Retain the invoice, covered charges, decision basis, reviewer and time for mixed cases; the snapshot keeps the
  comparison, acknowledgement, override, invoice version and review used.
- Row 6 doesn't issue a bill with electricity before the building's invoice is entered (Q-17).
- A settlement is unique per contract, whatever its period (row 10).
- The link token is stored readable so she can copy the same link again. Anyone who can read the table can already read the bills.
- `log_change()` (from migration 12) drops `token`, `bank_account` and `bank_holder` from the row images it logs and lists which of
  them changed in `private_changed`: the activity log holds no token, account number or holder name (SPEC-09 FR-19).
- `banks` (migration 12): code (key), bin (6 digits, not unique), short_name, name. The 50 `transferSupported: 1` entries of the
  `api.vietqr.io/v2/banks` list fetched 2026-12-25 (SPEC-09 DEC-3); a change is a new migration.

### Payments (row 7)

Row 7 (SPEC-07, migration 11). L, forced RLS, composite keys; insert-only for every role.

| Table | Main columns | Keys and constraints |
|---|---|---|
| `payments` L | contract_id, amount, method (cash, transfer, deposit), received_on, reverses_id, deposit_entry_id, request_id, recorded_by, at | amount 1–1,000,000,000; unique (landlord_id, request_id); `reverses_id` unique, by (landlord, contract, id) so it names a payment of the same contract, not a reversal, same amount and method (trigger); `deposit_entry_id` unique, by (landlord, contract, id) to `deposit_entries`, present exactly when method is `deposit`; `RESTRICT` to contracts; none on a cancelled or settled contract (trigger); no free-text note (Q-47) |
| `deposit_entries` (changed) | type gains `applied` | unique (landlord_id, contract_id, id); a reversal may name an `applied` entry; no entry may leave held below 0 |

- `deposit_held(c)` is the one formula for the deposit held: opening + received − applied − reversals of opening or received +
  reversals of applied. `deposit_entries_rules()`, `contracts_rules()` and `rental.held()` call it.
- At commit a constraint trigger checks the pairs: a `deposit` payment links an `applied` entry of the same amount and every
  `applied` entry has that payment; a reversal of a `deposit` payment links the reversal of its entry, and every reversal of an
  `applied` entry has that payment reversal. Neither side can be written alone.
- A contract can't be cancelled while a payment isn't reversed; one with any payment can't be deleted (foreign key).
- Payments, adjustments and deposit entries each keep one required `request_id` per action across retries; a deposit application
  and its reversal put the same request id on both rows. An identical retry returns the original result, even if the deposit
  has since been exhausted. Reject a reused key with different details. Test simultaneous submissions and a retry after a lost
  response. Neither may duplicate a money change or its log entry.
- Which bill a payment settles is calculated, oldest first. Nothing is stored that could disagree with the balance.
- Payment dates (not after today, not before the contract's first app month unless today) are checked in Go against the
  server's clock, never by the database's `now()`, so tests on a simulated date agree.

### Move-out (row 10)

Row 10 (SPEC-10, migration 13). L, forced RLS, composite keys; insert-only for every role.

| Table | Main columns | Keys and constraints |
|---|---|---|
| `move_outs` L | contract_id, moved_out_on, undoes_id, notebook_checked, electricity_unchecked, deductions (JSON: damage, cleaning, other_fee only), request_id, recorded_by, recorded_at | unique (landlord_id, request_id); an undo names a move-out (not an undo) of the same contract, once; a move-out only on a contract neither cancelled, settled on paper nor moved out, and not while a live monthly bill exists for its month or later; `RESTRICT` to contracts |
| `bills` (changed) | type gains `settlement` | one live settlement per contract (partial unique index), whatever its period; a settlement only while moved out; `replaces_id` stays empty on settlements |
| `deposit_entries` (changed) | type gains `refunded`; method (cash, transfer); move_out_id | method present exactly on `refunded`; `move_out_id` only on `applied`, by (landlord, contract, id) to `move_outs`; a refund only while moved out; a reversal may name a `refunded` entry |
| `payments` (changed) | kind (`payment`, `credit_return`) | a credit return uses cash or transfer, only while moved out, never above the credit; a reversal has its payment's kind; net paid never goes below 0 |

- `contract_moved_out(c)`: a live move-out with no undo. It is not `contract_settled(c)`: a moved-out contract still takes
  payments, refunds, credit returns, and the void of its settlement.
- `contracts.moved_out_on` equals the live paper settlement's date, else the live move-out's date, else empty (deferred check).
- `deposit_held(c)` now also subtracts `refunded` and adds back a reversal of one.
- One trigger function, `moved_out_rules()`, refuses on a moved-out contract: any write to rents, vehicles, occupants, EVN facts
  and readings; cancel; a paper settlement; an opening or received deposit; a new monthly bill, a void of one, or an adjustment
  to one. Undo or void the settlement first.
- Migration 14 (FIX-29) adds: a moved-out contract's opening and received deposits aren't reversed; an undo waits until the deposit
  its move-out applied is reversed; index `adjustments_bill` (landlord_id, bill_id), for the balance queries.

## 4. Checks at a glance

| Rule | Enforced by |
|---|---|
| Landlord A can't see or change B's data | RLS + composite foreign keys |
| No two active contracts in one room | Exclusion constraint |
| No second bill from a double tap | Partial unique index |
| Issued bills don't change | Trigger |
| At most one default and one room override per fee on a given day | Separate building and room exclusion constraints |
| A reading uses its contract's room | Composite foreign keys to contract and meter including room_id |
| A late save can't replace a newer reading | Conditional insert or version-checked update |
| Deposits can't be overdrawn | Contract row lock, and a trigger refusing any entry that leaves `deposit_held` below 0 |
| Retrying a payment, adjustment or deposit entry can't duplicate it | Unique landlord and request pair on each table |
| Log, payments, adjustments and deposits only grow | `app` has no UPDATE or DELETE permission on them; an insert-only trigger for every role |
| A deposit application and its payment can't be split | Deferred constraint trigger on both tables |
| A moved-out contract's terms, readings and monthly bills don't change | `moved_out_rules()` trigger on each table |
