# SPEC-04: Tenants, contracts and deposits

Status: Done 2026-12-24 (revision 4: PROOF-04 review, the owner chose the withdraw button)
Approved by the owner on 2026-12-24: DEC-1 (a), DEC-2 (a), DEC-3 (a), DEC-4 (a), DEC-5 (b), DEC-6 (a); §4 as marked in brackets.
Intent: docs/intent/INTENT-04.md (approved 2026-12-24, Q-7, Q-12 and Q-26 to Q-33 answered)

## 1. Research (sources + date, all checked 2026-12-24)

- AES-256-GCM: `cipher.NewGCMWithRandomNonce` (Go 1.24+) makes a random 96-bit nonce and prepends it; `Overhead()` is 28 bytes. "A
  given key MUST NOT be used to encrypt more than 2^32 messages" ([crypto/cipher, go1.27.5](https://pkg.go.dev/crypto/cipher)).
  Tenants' ID numbers stay far below that. Standard library only, as `database.md` asks.
- Overlap rules: the partial `EXCLUDE USING gist … WHERE (…)` with `btree_gist` of SPEC-03 §1 ([CREATE TABLE, PG 19](https://www.postgresql.org/docs/19/sql-createtable.html)).
  A `WHERE` lets a cancelled contract drop out of the room's overlap rule.
- Deposit races: `SELECT … FOR UPDATE` on the contract row before reading its entries ([row locks, PG 19](https://www.postgresql.org/docs/19/explicit-locking.html#LOCKING-ROWS)).
- Our own code: `billing.Room` (category, fully declared, declared people, lease start and planned end; nil = unknown), `billing.Count`
  (dated counts over `[From, To)`), `billing.Rent` (move-in day counts, move-out day doesn't: Q-7), `billing.LoadRules` (the rule in
  force for a room and month, SPEC-03 FR-10), `log_change()` (migration 4, writes whole rows), `db.InTx`, `testdb.AssertOtherLandlord404`,
  the month and money parsing of SPEC-03 §3.
- How this kind of feature fails: a double tap makes two contracts or two deposits; an old deposit unknown to the app shows as 0 at
  move-out; two contracts overlap and a new tenant gets old debt; a log or error page leaks a name or ID number; a deposit refund
  races and overdraws. Each has an FR below.

## 2. Requirements

- [FR-1] **First setup**, once per landlord, before any contract: the first app period (a month) and how deposits already held are
  handled (`app` or `notebook`). The page says earlier debt and credit stay in the notebook. Both can change only while she has no
  contract at all; once any contract exists, cancelled ones included, the database refuses, for good (Q-30). Locking the first period
  too keeps a new rental from turning into an existing one, and a cancelled contract keeps showing its deposit the way it was entered.
  Only deleting every contract (FR-12) frees the setup again, since nothing then depends on it. → OUT-2, OUT-3
- [FR-2] **New contract** on a room: move-in date, agreed rent, vehicle count, at least one tenant (new, or picked from her existing
  tenants) with one marked as representative, the EVN facts with the planned end (FR-9), starting readings (FR-6), and a deposit
  received (optional). A tenant is in one contract at a time, stays still to come included (FIX-18). Only a room that is
  neither archived nor under repair, in a building she owns (Q-33). → OUT-1
- [FR-3] A contract whose move-in date is before the first period is **existing**: it keeps its real move-in date, gets no bill,
  adjustment or payment for earlier months, and its starting readings are the last ones billed on paper, dated the first day of the
  first period (Q-15). → OUT-2
- [FR-4] **Opening deposit** of an existing contract: in `app` mode the form requires an amount, zero included, and refuses a blank. A
  positive amount is one `opening` entry; zero is recorded as `opening_confirmed` with no entry. `opening_confirmed` means "confirmed
  0 đ with no live opening entry": reversing a live opening sets it false in the same transaction, so the contract shows "opening
  deposit not entered" until she enters the amount again or confirms 0. In `notebook` mode there is no field, the room and contract
  show "old deposit kept in the notebook", and never "0 đ" (Q-16). → OUT-3
- [FR-5] **Deposit entries** in this row: `opening` and `received` (Q-26). An opening entry, and confirming 0, are accepted only
  for an existing contract in `app` mode; the database refuses them otherwise, crafted POSTs included. An entry is never edited or deleted. A wrong one is
  corrected by one `reversal` entry that names it, belongs to the same contract and has exactly its amount; a reversal can't be
  reversed. A reversed opening entry may be entered again; at most one opening entry is live per contract. A zero confirmed by mistake
  is corrected by adding the opening entry. Each entry carries a `request_id`: a retry returns the original; the same key with
  different content, or on another contract, gets 409 and never a redirect elsewhere. Since a reversal has its entry's own amount
  and happens once, the amount held can't go below zero in this row; the overdraw race arrives with applications (row 7) and refunds
  (row 10), whose SPECs test it. → OUT-3
- [FR-6] **Starting readings**: a reading for each meter kind (electricity, water) whose rule in force for the room is metered
  (`metered_flat`, `metered_tiered`) in the contract's first app month: the first period for an existing contract, the move-in month
  for a new one. The room's own rule wins over the building's (SPEC-03 FR-8, FR-10). Whole numbers ≥ 0 (Q-13). The room's meter is
  created with its first reading and kept for the next contract. → OUT-1, OUT-2
- [FR-7] **Room status**: `Đang thuê` / `Occupied` when a contract covers today; otherwise `Trống` / `Vacant`. Under repair is shown as
  well, also beside Occupied (Q-33). A room with a contract that isn't cancelled and hasn't ended (no move-out date, or one after
  today), future move-ins included, can't be archived (409). A room with any contract can't be deleted. → OUT-1
- [FR-8] **Changes during a contract**, each dated and kept (Q-28): a new rent from the first day of a month; a vehicle count from any
  date; a tenant joining or leaving on any date; a new representative from any date. When the representative leaves, the same step
  names who takes over from that date. On every day of the contract exactly one representative is present. Every dated row starts on
  or after the move-in date and before the move-out date. A change scheduled to start after today can be **withdrawn** ("Bỏ thay
  đổi này", PROOF-04 review): the later row is deleted and the row it ended is open again. Only the latest scheduled change of a kind
  is withdrawn at a time; for occupants every change on that day goes together, so one representative always remains. A move-out
  before a scheduled change is refused until the change is withdrawn or the move-out is after it. → OUT-1
- [FR-9] **EVN facts**, dated from any date: renter category, fully declared or not, declared people, direct supplier contract or
  not, and the planned lease end. Each may be "not known yet", stored as null and shown in words, never as "no" (Q-29). A change,
  extending the lease included, is a new dated row, so an earlier period keeps the facts it had. Lease start is the move-in date. Row 6
  reads the row in force on a period's last day into `billing.Room`, and sets `DeclaredPeopleChanged` when declared people differ
  within the period (Q-8). → OUT-1
- [FR-10] **No overlap**: on one day a room has at most one contract that isn't cancelled. A contract covers `[move-in, move-out)`: the
  move-out day is free for the next one (Q-7). The database refuses an overlap. → OUT-4
- [FR-11] **Move-out before row 10** (Q-27): one step records the move-out date and marks the contract settled on paper, after a
  confirmation page that shows, each on its own line, the deposit held in the app, whether an old deposit is kept in the notebook, and
  the balance ("no bills yet" in this row). The form carries the amounts it showed (and the latest deposit entry id); if they
  changed before she submits, the transaction finds it under the contract lock, saves nothing and shows the page again with the new
  amounts (409). The room becomes vacant from that date. The contract then takes no deposit entry or change;
  its amounts are shown as "settled on paper on <date>". Each settlement is an append-only entry (DEC-5). **Undo** is an entry that
  names the settlement it undoes, at most once; an undo naming a settlement that is no longer the current one gets 409. Undo is
  refused (409, with the reason) when any contract that isn't cancelled starts on or after the move-out date, started or still to
  come, when the room has been archived since, or while a tenant of it is in another contract (FIX-25). A deposit change and a settlement on the same contract are serialized by
  the contract row lock. → OUT-1, OUT-3
- [FR-12] **A contract entered by mistake** (Q-32): **delete** while nothing refers to it except its own starting readings, terms and
  occupants (no deposit entry, even reversed, and no other reading type); they go with it by `ON DELETE CASCADE`. Otherwise **cancel** with a reason code, allowed when the deposit held
  is 0 (rows 6–7 add: no live bill, balance 0). A cancelled contract stays visible with its entries, frees the room without a move-out
  date and leaves the overlap rule. A tenant can be deleted only while in no contract. → OUT-1
- [FR-13] **Tenant details** (Q-31): full name required; phone and ID number optional. The ID number is stored encrypted (DEC-1) and
  shown masked, all but the last 4 characters as `•`; a "Show" button reveals it (DEC-2). A tenant can be in several contracts over
  time (moving rooms): New contract and Add occupant let her pick an existing tenant by name. → OUT-5
- [FR-14] **Logging** (Q-25, OUT-6): every insert, update and delete on the setup, contract, settlement, rent, vehicle, occupant,
  EVN-fact, meter, reading and deposit tables writes one `activity_log` entry in the same transaction, through `log_change()`. `tenants` has no log
  trigger, so no name, phone or ID ciphertext enters the log; logged rows hold tenant ids only. → OUT-6
- [FR-15] **Privacy**: no tenant name, phone or ID number in the server log, an error page, a URL or a redirect. → OUT-5
- [FR-16] **Isolation**: all new tables are landlord-owned (RLS forced, composite foreign keys), and each new route passes the
  A-uses-B's-id → 404 test. → OUT-5
- [FR-17] Every new text exists in Vietnamese and English; `acceptance/i18n_test.go` covers the new keys. → hard rule

## 3. Design

### Data (migration `00005_contracts.sql`, run as `owner`)

All tables landlord-owned: `id uuid DEFAULT uuidv7()`, `landlord_id uuid NOT NULL`, `UNIQUE (landlord_id, id)`, RLS enabled and forced
with the `database.md` §1 policy, composite foreign keys including `landlord_id`. Dates are `date` in `Asia/Ho_Chi_Minh`. Money `bigint`.

| Table | Columns | Constraints |
|---|---|---|
| `rental_setup` | first_period date, deposit_mode (`app`, `notebook`) | unique landlord_id; first_period on day 1; update refused once any contract exists, cancelled included (trigger) |
| `tenants` | full_name, phone null, id_number bytea null | name not blank; **no log trigger** |
| `contracts` | room_id, building_id, start_date, moved_out_on null, existing bool, opening_confirmed bool, cancelled_at null, cancel_reason null, request_id | room via (landlord_id, building_id, room_id); moved_out_on > start_date; `EXCLUDE USING gist (landlord_id WITH =, room_id WITH =, daterange(start_date, moved_out_on) WITH &&) WHERE (cancelled_at IS NULL)`; unique (landlord_id, request_id); `CHECK ((cancelled_at IS NULL) = (cancel_reason IS NULL))`; cancel_reason from a fixed list; a cancelled contract can't get a settlement and a settled contract can't be cancelled (trigger, both directions); an opening entry or a confirmed 0 only when `existing` and the setup's mode is `app` (trigger); `UNIQUE (landlord_id, room_id, id)` for readings |
| `paper_settlements` | contract_id, moved_out_on, undoes_id null, request_id | insert only for every role (`BEFORE UPDATE OR DELETE` trigger; not `TRUNCATE`, which `testdb.Solo` uses); an undo names a settlement of the same contract, unique undoes_id; the current settlement is the latest one not undone; `contracts.moved_out_on` is set and cleared with it in the same transaction; unique (landlord_id, request_id) |
| `contract_rents` | contract_id, rent, valid_from, valid_to null | rent ≥ 0; valid_from is the start date or a day 1; no overlap per contract (`EXCLUDE`); `ON DELETE CASCADE` from contracts, as for the next three |
| `contract_vehicles` | contract_id, count, valid_from, valid_to null | count ≥ 0; no overlap per contract |
| `contract_occupants` | contract_id, tenant_id, valid_from, valid_to null, representative bool | no overlap per contract and tenant; one representative at a time (`EXCLUDE … WHERE (representative)`) |
| `contract_evn_facts` | contract_id, valid_from, valid_to null, category null, fully_declared null, declared_people null, direct_supplier null, lease_end null | category in `billing.Category`; declared_people ≥ 0; lease_end > the contract's start; no overlap per contract |
| `meters` | room_id, building_id, kind (`electricity`, `water`) | one meter per room and kind; its readings carry the values (row 5 adds replacement); `UNIQUE (landlord_id, room_id, id)` |
| `readings` | room_id, contract_id, meter_id, type (`start` only in this row), value, read_on | contract and meter both via (landlord_id, room_id, …), so a meter of another room fails; value ≥ 0; one start reading per contract and meter; `ON DELETE CASCADE` from contracts, with a `BEFORE DELETE` trigger that refuses any type but `start`, so row 5's readings block a contract delete |
| `deposit_entries` | contract_id, type (`opening`, `received`, `reversal`), amount, entry_date, reverses_id null, request_id | insert only for every role (`BEFORE UPDATE OR DELETE` trigger; not `TRUNCATE`); amount > 0; `CHECK ((type = 'reversal') = (reverses_id IS NOT NULL))`; a reversal names an `opening` or `received` entry of the same contract with the same amount (trigger); unique reverses_id; unique (landlord_id, request_id); `ON DELETE RESTRICT` from contracts |

- Whether a contract is "covering today", its deposit held (opening + received − reversed amounts) and "deposit kept in the notebook"
  (`existing` and the setup's mode is `notebook`) are calculated, never stored. A contract is settled on paper when it has a current
  settlement.
- Deposit writes: lock the contract row (`FOR UPDATE`), check it isn't settled or cancelled, check at most one live opening entry and
  that a reversal keeps the amount held ≥ 0, then insert, in one transaction. The same lock guards move-out, undo, cancel, delete and
  every dated change.
- Changes that end one dated row and start the next (rent, vehicles, occupants, EVN facts) do both in one transaction; `valid_to` is
  set once, as for `charge_rules`, except that a withdraw (FR-8) clears it again: the database allows that only while the end is
  still ahead (Asia/Ho_Chi_Minh) and no later row of the same series exists (migration 8). A change on the start date of the open row replaces that row instead (a typo fix, logged), and
  ending a row on its own start date deletes it, so a same-day handover never leaves a zero-length row.
- `app` grants by column: `contracts` UPDATE (moved_out_on, opening_confirmed, cancelled_at, cancel_reason) and DELETE; dated tables
  UPDATE (valid_to) and DELETE (typo fixes, FR-12); `tenants` UPDATE (full_name, phone, id_number) and DELETE; `paper_settlements`,
  `deposit_entries` and `readings` SELECT, INSERT only. A contract delete removes its start readings through the cascade only; the
  PLAN's first card proves the cascade works for `app` while a direct `DELETE FROM readings` is refused.
- ID number cipher (DEC-1): `byte(1) key version ‖ nonce ‖ ciphertext ‖ tag` from `NewGCMWithRandomNonce`, with the landlord id and tenant
  id as additional data, so a ciphertext copied to another row fails to open. Key `ID_KEY` (64 hex chars) in `server.env` only. An entry
  that can't be opened shows "can't be read" and never breaks the page.
- Typed ID numbers: spaces removed, letters upper-cased, 6 to 20 letters or digits (citizen ID 12 digits, old ID 9, passports).

### Screens (plain HTML forms, post then redirect, as SPEC-03; DEC-4 mock-up first)

| Path | What she sees and does |
|---|---|
| Home | Until setup is done: "Start here" linking to `/setup` |
| `GET /setup` | First period (month) and the deposit choice, each explained in one sentence. Read-only once fixed (FR-1) |
| `GET /rooms/{id}` | Row 3's page plus the current contract: tenants (representative first), rent, vehicles, deposit held or "kept in the notebook", starting readings, link to the contract. Vacant: "Let this room". Earlier contracts listed below |
| `GET /rooms/{id}/contracts/new` | New contract form (FR-2). Shows "existing rental" fields (opening deposit by mode, paper readings) as soon as the move-in date is before the first period; works without JavaScript by re-rendering on submit |
| `GET /contracts/{id}` | Everything dated: rent, vehicles, occupants, EVN facts, deposit entries, each with its change form. Move out, undo, cancel or delete when allowed |
| `GET /contracts/{id}/move-out` | Confirmation (FR-11): deposit held in the app, old deposit in the notebook or not, balance, each on its own line; then the date |
| `GET /tenants/{id}` | Name, phone, masked ID number with "Show", the contracts. Edit; delete when in no contract |

- Picking a tenant: New contract and Add occupant show a "new tenant" block and a list of her tenants not in a live contract on that
  date, by name, to pick from.

- A refused form re-renders with what she typed and a message beside the field, status 422; nothing typed is lost. The re-rendered
  ID number field is left empty with "re-type the ID number" so it never round-trips in the page more than needed.
- Dates with `<input type="date">`; the server accepts `YYYY-MM-DD` and `DD/MM/YYYY`. Months and money as SPEC-03 §3.

### Routes

All need a landlord session (none → `/login`; Admin → 404). Another landlord's id, or none → 404 and no change. POSTs pass the existing
cross-origin check. Creates and deposit forms carry a hidden `request_id` made when the form is shown.

| Method + path | Does | Errors |
|---|---|---|
| `POST /setup` | create or change setup | 422 month; 409 once any contract exists |
| `POST /rooms/{id}/contracts` | new contract with its first rows, readings and deposit | 409 no setup, room archived or under repair; 422 field errors, overlap (names the other contract's dates); same request_id → redirect to the first |
| `POST /contracts/{id}/rent` · `/vehicles` · `/evn` | new dated row (lease end is part of `/evn`) | 422 date outside the contract, value; rent not on a day 1 |
| `POST /contracts/{id}/occupants` · `/occupants/{oid}/end` · `/representative` | join (with a `request_id`: a double tap adds one), leave (naming the next representative when needed), change representative | 422 would leave no representative; tenant already in the contract on that date; 404 another landlord's tenant |
| `POST /contracts/{id}/withdraw` | kind (`rent`, `vehicles`, `evn`, `occupants`) and the day: withdraw that scheduled change (FR-8) | 409 already in force, nothing scheduled that day, a later change to withdraw first |
| `POST /contracts/{id}/deposits` · `/deposits/{eid}/reverse` · `/opening/confirm-zero` | opening, received, reversal, confirm 0 | 409 settled or cancelled, opening or confirm-0 on a new or notebook-mode contract, second live opening, reversing a reversal, already reversed, request_id reused with other content or contract; 422 amount |
| `POST /contracts/{id}/move-out` · `/settlements/{sid}/undo` | settle on paper · undo that settlement | 422 date; 409 already settled, amounts changed since the confirmation, settlement not current, a later contract exists, room archived |
| `POST /contracts/{id}/cancel` · `/delete` | FR-12 | 409 with the reason |
| `POST /tenants/{id}` · `/tenants/{id}/delete` | edit · delete | 422 name, ID format; 409 in a contract |
| `POST /tenants/{id}/id-number` | reveal (DEC-2): the tenant page with the full number, `Cache-Control: no-store`, nothing in the URL or log | 404 another landlord's tenant; "can't be read" with a wrong key |

## 4. Edge cases (approved as marked in brackets)

| Category | Case here | Decision |
|---|---|---|
| Input | Blank name, accents, ID number with spaces or lower case, phone with spaces or `+84` | [now: trim; refuse blank; ID normalized as §3; phone stored as typed digits and `+`; names as typed (SPEC-03 DEC-5)] |
| Input | Rent or deposit with dots, 0, negative, above 1,000,000,000 đ | [now: as SPEC-03: dots ignored, 0 allowed, the rest refused] |
| Input | Building charges water per person, not metered | [now: no water reading asked (FR-6)] |
| Input | A fee becomes metered after the contract started | [later, row 5: the readings screen asks for a starting reading for that meter] |
| Duplicates | Double tap on New contract or a deposit | [now: request_id returns the first (FR-5, DEC-6)] |
| Duplicates | The same person typed twice as two tenants | [later: allowed; she deletes the unused one] |
| Two people at once | Two deposit reversals, or a reversal and a move-out, at once | [now: contract row lock; one waits, the second rechecks] |
| Two people at once | Two tabs let the same room at once | [now: the overlap rule refuses the second] |
| Two people at once | A settlement and a deposit reversal at once | [now: the contract row lock; the second sees the first's result] |
| Failure | Database down mid-save; ID key missing at start | [now: rollback, error page as row 1; the server refuses to start without a valid `ID_KEY`] |
| Failure | ID key lost or wrong | [now: "can't be read", page still works; restoring the key is row 8's runbook] |
| Permissions | Not signed in, Admin, landlord B's ids on every route | [now: §3 Routes] |
| Lifecycle | Move-out undone after a new contract started | [now: refused] |
| Lifecycle | Cancel with a deposit held; delete with a reversed deposit | [now: refused with the reason; reverse first, then cancel] |
| Lifecycle | Archive an occupied room or one with a future move-in; let a room under repair | [now: refused (Q-33, FR-7)] |
| Lifecycle | Undo sent twice, or for a settlement already undone and redone | [now: 409, nothing changes] |
| Lifecycle | Undo with a later contract already scheduled, or after the room was archived | [now: 409 with the reason] |
| Money | Opening deposit blank in `app` mode; notebook deposit shown as 0 | [now: refused; never shown as 0] |
| Money | An opening entry or confirm-0 on a new contract or in `notebook` mode | [now: refused by the database] |
| Money | A deposit changes while the settlement confirmation is open | [now: 409, shown again with the new amounts] |
| Time | Move-in in the future; move-out before move-in; move-in on another contract's move-out day | [now: future allowed (room shows vacant until then); refused; allowed] |
| Time | First period changed after any contract exists | [now: refused (FR-1)] |
| Time | Lease extended | [now: a new dated EVN-facts row; earlier periods keep the old end (FR-9)] |
| Time | Rent change not on a day 1 | [now: refused (Q-28)] |

## 5. Security

- Who may do what: a signed-in landlord, on her own rows only, enforced by RLS and composite foreign keys; the Admin has no access.
  `app` can't update or delete deposit entries, readings or the log.
- Personal data: names and phones in `tenants` as plain text; ID numbers only as ciphertext. None in `activity_log` (no trigger on
  `tenants`), the server log, URLs or error pages. The key lives only in `server.env` and the server's memory, never in the database
  or its backup.
- Abuse: another landlord's ids (404), a reading pointing at another room's meter (foreign key), copying one tenant's ciphertext onto
  another (fails to open), editing a deposit entry with a crafted POST (no grant), a crafted second opening entry (refused under lock).

## 6. Decisions (decided by the owner on 2026-12-24: as recommended)

- [DEC-1] **ID number key.** (a) one key `ID_KEY` in `server.env`, a version byte in each value so a new key can be added later, and
  the row's ids as additional data; (b) the same without a version byte. Recommended: (a): rotating later costs nothing now.
- [DEC-2] **Seeing the full ID number.** (a) masked everywhere; a "Show" button on the tenant page reveals it for that page view
  (she may need it for residence registration); (b) never shown again after saving: to change it she types it again. Recommended:
  (a), with the reveal sent only as the response to `POST /tenants/{id}/id-number`, never in a URL or cache (`Cache-Control: no-store`).
- [DEC-3] **Meters and readings now.** (a) create `meters` and `readings` here with only what a start reading needs; row 5 adds
  monthly readings, versions and replacement; (b) a starting-readings column on the contract, moved in row 5. Recommended: (a), the
  `database.md` design, without a later data move.
- [DEC-4] **Screens before code.** (a) a card makes an HTML mock-up of setup, New contract, Room and Contract pages (iPad and phone,
  both languages) that you review; that card stops. (b) build from row 3's look and review at PROOF. Recommended: (a): New contract is
  the longest form so far.
- [DEC-5] **How a paper settlement and its undo are kept.** (a) columns on the contract, cleared by undo, history only in
  `activity_log`; (b) an append-only `paper_settlements` table where an undo is its own entry naming the settlement it undoes, and
  `contracts.moved_out_on` follows it in the same transaction. Recommended: (b): it is the linked undo Q-27 approved, and a stale undo
  can be refused. Either way, cancel reasons are fixed codes (entered by mistake, wrong room, duplicate), so no free text reaches the log.
- [DEC-6] **Retrying New contract.** (a) a `request_id` on contracts, so a retry opens the first one; (b) rely on the overlap rule,
  which refuses the retry with a confusing "room already let". Recommended: (a).

## 7. Acceptance

- [AC-1] Setup: before it, New contract gives 409; after it, the first period and mode show and can change; with any contract saved,
  new or existing, a change of either is refused by the database, and still refused after that contract is cancelled. — FR-1
- [AC-2] New contract on a vacant room with two tenants (one representative), rent 3.000.000 đ, 1 vehicle, deposit 3.000.000 đ, EVN
  facts partly "not known yet", and readings 1250 kWh and 340 m³ dated the move-in day: the room shows `Đang thuê` with the tenant,
  rent and deposit held 3.000.000 đ; in English `Occupied`. — FR-2, FR-6, FR-7, FR-9
- [AC-3] Existing contract moved in 2025-06-10 with first period 2027-01 and building rules only from 2027-01: keeps 10/06/2025, is
  asked for readings by the 2027-01 rules, its readings are dated 01/01/2027, and it has no bill, adjustment or payment rows. — FR-3,
  FR-6
- [AC-4] `app` mode: opening blank → 422 with input kept; 0 → confirmed, no entry, shows 0 đ; 2.000.000 → one opening entry.
  Reversing that opening entry shows "opening deposit not entered", not 0 đ; then confirm 0 or enter it again. A 0 confirmed by
  mistake is corrected by entering the opening amount. `notebook` mode: no field, room and contract say "old deposit kept in the
  notebook", nothing says 0 đ. A new received deposit works in both. An opening entry or confirm-0 posted for a new contract or a
  notebook-mode contract → 409 and refused by a direct insert. — FR-4, FR-5
- [AC-5] Deposits: the same request_id twice → one entry and the same page; same key with another amount or on another contract →
  409. Reverse the opening, enter it again → one live opening; a second live opening → 409. A reversal of a reversal, one with a
  different amount, one naming another contract's entry, and a second reversal of the same entry → refused by the database. Two
  concurrent reversals of the same entry → one succeeds; a settlement racing a reversal → both serialized, no deposit change after the
  settlement (concurrency tests). `UPDATE` and `DELETE` of `deposit_entries` are refused for
  `app` and `owner`. — FR-5, §4 Two people at once
- [AC-6] Readings: a building with water `per_person` asks no water reading; a room whose own rule makes water `metered_flat` asks one.
  A reading pointing at a meter of another room of the same landlord fails on the foreign key. `app` deleting a reading directly →
  refused. — FR-6, DEC-3
- [AC-7] Overlap: a second contract in the same room overlapping by one day → refused (screen 422 and a direct insert); two
  concurrent New contract requests for one room → one contract; one starting on the first's move-out day → accepted; a cancelled
  contract doesn't block. A contract starting next month leaves the room vacant today, shows as coming, and the room can't be
  archived. — FR-10, FR-7
- [AC-8] Changes: rent from the 15th → 422; rent from next month → the old row ends, history shows both. Vehicle and tenant changes on
  any date give `billing.Count` rows that PerPersonLine and PerVehicleLine read correctly for a month. Ending the only representative's
  stay without a new one → 422; the representative leaving on 10/03 with a roommate taking over the same day → one step, no
  zero-length row. A dated row before move-in → 422. Extending the lease from a date keeps the old lease end for an earlier period
  (`billing.Room` built for each). A rent rise scheduled for a later year blocks an earlier move-out (422); withdrawing it reopens the
  old rent and the move-out goes through; a change already in force can't be withdrawn (409), and the database refuses to clear a
  past end. The same Add occupant request twice → one occupant; two people with the same name from their own forms → two. — FR-8, FR-9
- [AC-9] Move-out before row 10: for a notebook-mode existing contract with a deposit received in the app, the confirmation shows the
  app amount, "old deposit kept in the notebook" and "no bills yet" on separate lines; after it the room is vacant from that date and a
  deposit entry gets 409. Undo names the settlement and restores the contract; the same undo again, or an undo of a settlement that is
  no longer current → 409; undo with a later contract started or scheduled, or after the room was archived → 409. A deposit received
  between opening the confirmation and submitting it → 409 and the page shows the new amount; nothing saved. A cancelled contract
  can't be settled and a settled one can't be cancelled. Settlements and undos are insert-only and logged. — FR-11, DEC-5
- [AC-10] Mistakes: a fresh contract deletes with its rows, start readings included; one with a reversed deposit can't delete but cancels with a reason code and
  frees the room; cancel with deposit held → 409; a tenant in a contract can't be deleted. An occupied room can't be archived; a room
  under repair or archived can't be let. — FR-12, FR-7, Q-33
- [AC-11] Personal data: the stored ID number is not the typed text and opens only with the right key and row; copied to another
  tenant it fails to open; pages show `••••••••1234`; "Show" returns the full number with `Cache-Control: no-store`, for landlord B
  → 404; with a wrong key the page says "can't be read"; the server won't start without
  a valid `ID_KEY`. After a full run of AC-2 to
  AC-10, the server log, `activity_log` and every redirect URL contain no tenant name, phone or ID number (test searches them). — FR-13,
  FR-14, FR-15, DEC-1, DEC-2
- [AC-12] Log: each change in AC-2 to AC-10 leaves one `activity_log` entry; a refused or rolled-back change leaves none; `tenants` has
  no log trigger (schema test). — FR-14
- [AC-13] Isolation: landlord A uses B's room, contract, tenant, occupant, settlement and deposit ids on every route of §3 → 404, B's rows and log
  unchanged; with `app.landlord_id` unset `app` sees no row of the new tables; the schema test finds a forced policy on every table
  with `landlord_id`. — FR-16
- [AC-14] Not signed in → `/login`; Admin → 404 on every new route; cross-site POST → 403. Every new page has no missing message in
  either language, and nothing clips or scrolls sideways at 360×680, 768×1024 and 1024×768 (local screenshots). — §5, FR-17

## 8. For PLAN-04

- `TestLoginTableGrants` lists exact grants: add the new tables and column grants.
- `server.env.example` gets `ID_KEY`; tests use a fixed test key. Row 8's runbook must keep a separate safe copy of the key.
- Update `database.md` (contracts split into rents, vehicles and EVN facts; reversal entries; cancelled contracts in the overlap rule)
  and `ux.md` (Contract page).
- SPEC-03's `POST /rooms/{id}/archive` and `/delete` gain the 409 cases of FR-7.
- The cascade of FR-12 under `app` and RLS is the first thing to prove; if it fails, a `SECURITY DEFINER` delete function is the
  fallback, and that change comes back to the owner.

## 9. Trace check

- [x] Every FR points to an OUT or a hard rule. Every AC proves an FR, a "now" edge case or a DEC. Rechecked in revision 2: concurrent
  contract creation (AC-7), future move-ins (AC-7), settlement racing a reversal (AC-5), stale confirmation and undo conflicts
  (AC-9), opening entries on the wrong contract (AC-4), a mistakenly confirmed zero (AC-4), stale
  undo (AC-9), lease extension (AC-8), ID reveal (AC-11). Not covered by a new AC: input normalization and money parsing (shared with
  SPEC-03 and its tests) and the database-down case (row 1's test).
