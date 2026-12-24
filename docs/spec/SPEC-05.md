# SPEC-05: Monthly readings

Status: Done 2026-12-24 (revision 3: PLAN-05 review found the backfill method wrong; §3 Migration under RLS, §3 A save and AC-15 changed)
Approved by the owner on 2026-12-24: DEC-1 (a), DEC-2 (a), DEC-3 (a), DEC-4 (a); §4 as proposed.
Intent: docs/intent/INTENT-05.md (approved 2026-12-24; Q-6 decided by the owner, Q-9, Q-13 and Q-34 to Q-39 as the defaults)

## 1. Research (sources + date, all checked 2026-12-24)

- First save race: PG 19 has `INSERT … ON CONFLICT … DO SELECT [FOR UPDATE] … RETURNING`, which "returns the existing row that
  conflicts with the row proposed for insertion"; `DO UPDATE` and `DO SELECT` give "an atomic INSERT or UPDATE/SELECT outcome", and a
  partial unique index can be the conflict target with `WHERE index_predicate`. `RETURNING` can name `OLD` and `NEW`
  ([INSERT, PG 19](https://www.postgresql.org/docs/19/sql-insert.html)).
- Migrating rows under forced RLS: `owner` is `NOBYPASSRLS` (`db/init/roles.sh`) and row 4 forces RLS on `readings` and
  `activity_log`, so a plain `UPDATE` in a migration sees no row, and the log trigger's insert is refused unless `app.landlord_id`
  names the row's landlord. A table owner is exempt once `FORCE` is lifted
  ([row security, PG 19](https://www.postgresql.org/docs/19/ddl-rowsecurity.html)); goose runs each migration in one transaction.
- The device copy: `localStorage` is per origin and "saved across browser sessions", with no expiry; in a private window it is
  cleared when the last private tab closes ([MDN](https://developer.mozilla.org/en-US/docs/Web/API/Window/localStorage)). Tabs share
  it, and the HTML standard warns that scripts must not assume it is locked between tabs; other tabs get a `storage` event
  ([HTML, Web storage](https://html.spec.whatwg.org/multipage/webstorage.html)).
- When to retry: the `online` event "shouldn't be used to determine the availability of a particular website"
  ([MDN](https://developer.mozilla.org/en-US/docs/Web/API/Window/online_event)), so it only triggers a retry; a timer does too. The
  last event reliably seen before a page goes away is `visibilitychange` to hidden; `pagehide` "is not reliably fired, especially on
  mobile" ([MDN](https://developer.mozilla.org/en-US/docs/Web/API/Document/visibilitychange_event)). The script therefore writes the
  device copy on every keystroke rather than on leaving.
- Request timeouts: `AbortSignal.timeout()` is "widely available since April 2024" and counts active time only
  ([MDN](https://developer.mozilla.org/en-US/docs/Web/API/AbortSignal/timeout_static)). The compatibility table didn't load: the PLAN
  checks her iPad's iOS version, and the script falls back to a timer with `AbortController` where it is missing. HTMX is not used on
  this screen (DEC-3), so HTMX 4's error swapping doesn't apply.
- Our own code: `billing.Usage` and `billing.UsageReplaced` (SPEC-02 FR-7), `billing.LoadRules` (the rule in force for a room and
  month), `rental.NeededReadings` (row 4's first-month kinds), `log_change()`, `contract_settled()`, the contract row lock used by
  cancel, settle and delete (`internal/rental/deposits.go`), the cross-origin check on POSTs, `testdb.AssertOtherLandlord404`.
- How this kind of feature fails: an old request lands after a newer one and wins; a retried first save makes a second row; a
  cleared value comes back from a late retry; two tabs overwrite each other's unsaved number; a save races a cancellation; a correction
  changes next month's usage without anyone noticing; a meter swap reads as a huge or negative usage; a number typed offline is lost
  when the page closes; a name ends up in browser storage. Each has an FR below.

## 2. Requirements

- [FR-1] **Month list** (Q-35): for a month M, one row per contract that has a day in M, is not cancelled, is not settled on paper
  with its move-out in or before M, and with M not before `first_period`. Each row has one cell per meter kind whose rule in force for
  the room in M is metered (`metered_flat`, `metered_tiered`; the room's own rule wins, SPEC-03 FR-10). A contract with no metered
  cell in M is not listed. Rows are grouped by building (one building: no heading, Q-23), rows with a missing value first, then by
  room name; the order is computed when the page loads and never changes while she types. Each row shows the room, the
  representative's name on the last day the contract covers in M, and per cell the previous reading. A contract settled on paper
  later than M still shows its M row, read only (FR-11). → OUT-2
- [FR-2] **Which month opens** (Q-6): months run from `first_period` to the later of the current month (Asia/Ho_Chi_Minh) and
  `first_period`. Without a month in the URL the screen opens on the earliest of these with a missing value in a cell that can still
  be saved, else the last month of the range. Read-only cells (FR-11) never count as missing. She can move to the previous or next
  month in the range. A value typed on any day belongs to the month shown. → OUT-2
- [FR-3] **A cell** has: the new reading; a "previous" reading, editable when it is a start reading of M (FR-6, FR-8); optionally a
  meter replacement (FR-7); and an acceptance of high usage (FR-5). Whole numbers 0 to 100,000,000, typed as digits, optionally with
  dots grouping thousands (`1.250`, `12.500.000`); spaces around are trimmed; anything else, `12.5` included, is refused (Q-13). An
  empty new reading is "missing". Saving an empty value over a saved one **clears** it back to missing, logged. → OUT-2, OUT-3
- [FR-4] **Previous reading and usage** for contract C, kind K, month M. A cell **needs a start** when M is C's first app month or K
  was not metered for C in M−1. Then previous = the start reading of C, K in M (pre-filled when row 4 made it, else blank and asked
  for), never an earlier one. Otherwise previous = the new reading of M−1; when that is missing, the screen shows the latest earlier
  reading of the same unbroken metered stretch with its month, and M can't be billed (`previous_missing`, Q-38). Usage = new −
  previous, or `billing.UsageReplaced` across a replacement. Usage never crosses contracts or a month that wasn't metered. → OUT-3, OUT-5
- [FR-5] **Warnings on the row**: new < previous without a replacement → `below_previous`, can't be billed until fixed or a
  replacement is recorded. Usage more than twice M−1's usage, when M−1 has a usage above 0 → `high`, can't be billed until she accepts
  it ("Đúng, giữ số này"). M−1 has a usage when it has no problem other than its own `high`. The acceptance stores the usage it
  accepted and holds only while M's usage is that number, so a change to M−1 that changes M's usage brings the warning back (Q-9).
  Saving the cell's own new reading or replacement clears its acceptance. → OUT-3, OUT-5
- [FR-6] **Metering starts or resumes** (Q-36): a cell that needs a start (FR-4) and has none asks for it, dated the first day of M
  (or the move-in day in the contract's first month), besides the new reading. → OUT-3
- [FR-7] **Meter replacement** (Q-37): offered on any unlocked cell, lower or not. She enters the old meter's final reading and the
  new meter's start reading. Usage = (old final − previous) + (new − new start). A cell with one of the two still empty can be saved,
  so nothing she typed is lost, but can't be billed (`replacement_incomplete`). A final below previous, or a new reading below the new
  start, is `below_previous`. Undo = clear both, logged. One replacement per cell. The next month's previous is the new meter's
  reading. → OUT-3
- [FR-8] **Correcting a starting reading** (Q-39): a start reading of M (row 4's or FR-6's) is the editable "previous" of its cell,
  saved and versioned with the cell. Its `read_on` never changes. → OUT-3
- [FR-9] **Saving never loses or overwrites her latest number** (`ux.md` §4). A save carries the cell's version she last saw, a new
  edit id and all the cell's values. The server: first save inserts if absent, else it is an edit; an edit applies only if the
  version matches, then the version advances and the edit id is stored. A version mismatch changes nothing and returns 409 `stale`
  with the current values, version and edit id, except that a repeat of the edit id that made the current version **with the same
  values** returns 200 `saved` (a retry after a lost response). The same edit id with other values is `stale`. The device keeps,
  per account, contract, meter and month, the latest edit and every edit id it sent for that cell, until the server confirms the
  latest one; this survives closing the page. A response to an earlier edit never clears or marks a newer one. On `stale`: if the
  current values equal the latest edit, the cell is saved; if the current edit id is one this device sent, the script resends the
  latest edit on the new version; otherwise another device changed it, and the cell shows both values for her to choose, keeping
  her input. → OUT-4
- [FR-10] **Each cell shows** saving, saved or not saved yet (`Đang lưu`, `Đã lưu`, `Chưa lưu`); not saved yet stays until the server
  confirms. A server error, timeout or lost signal never changes the field; the number stays with a message beside it. The script
  retries the latest pending edit per cell on a timer, on `online`, when the page becomes visible and on load. **Two tabs**: the device
  copy is shared, the latest typed value per cell wins on the device, and a tab updates its field and its pending edit when another tab
  writes that cell (`storage` event), so the tabs never retry different numbers for one cell. **Storage unavailable** (blocked or
  full): the page says at once that numbers are kept only while it stays open, and saving still works. **Signed out** while saving
  (401): retries stop, the numbers stay on the device with "sign in again; your numbers are kept", and resume after sign-in. **Logging
  out** from any page with the Sign out button: unsaved numbers of this account → a warning first; logging out clears this account's
  device copy. → OUT-4
- [FR-11] **Read-only and locked cells**: a cell of a cancelled contract or one settled on paper can't be saved (409 `read_only`)
  and shows why. A cell whose monthly or start row is used by a live bill as either end of a usage can't be saved (409 `locked`, with
  the reason). Both are checked before the version, so a late offline retry gets the real reason. The script then stops retrying that
  edit and keeps her number on screen with the reason. Row 5 builds the check as the database function `reading_locked(reading_id)`,
  false until row 6 defines bills. → OUT-5
- [FR-12] **Home**, once setup is done, shows "N rooms still missing readings for MM/YYYY" for the month FR-2 opens, counting
  contracts with a missing value in a cell that can still be saved, linked to the screen; 0 → "All readings for MM/YYYY are in"; no
  contract needs readings that month → "No room needs readings for MM/YYYY". It takes the place of row 1's empty placeholder. Before
  setup Home stays as row 4 left it. → OUT-2
- [FR-13] **For row 6**: one Go function gives, for a contract, kind and month, the previous, new, replacement and usage, or the
  problem that stops a bill: `not_metered`, `read_only`, `missing`, `start_missing`, `previous_missing`, `below_previous`,
  `replacement_incomplete`, `high_unaccepted`. → OUT-3, OUT-5
- [FR-14] **Contract and Room pages**: both list start readings only, each with its month, ordered by kind then month, so a restart
  (FR-6) shows as its own line (`internal/web/contracts.go:623` lists every reading today; `:1077` lists starts without months). A
  contract with a saved monthly reading, cleared ones included, can't be deleted (row 4's rule stands). → INTENT §3
- [FR-15] **Logging**: every insert and update of a `readings` or `meters` row writes one `activity_log` entry in the same transaction
  (row 4's triggers), so a save that changes a start and a monthly row writes two. A stale, refused or repeated save writes none. →
  OUT-6
- [FR-16] **Privacy and isolation**: the device copy holds ids, the month and numbers only; no name, phone or ID number in it, in the
  log or in the server log. All routes pass the A-uses-B's-id → 404 test; readings stay landlord-owned with RLS forced. → OUT-6
- [FR-17] Every new text exists in Vietnamese and English; `acceptance/i18n_test.go` covers the new keys. → hard rule

## 3. Design

### Data (migration `00009_monthly_readings.sql`, run as `owner`)

`readings` changes; `meters` is unchanged (one per room and kind, DEC-1).

| Column / rule | Change |
|---|---|
| `type` | `start` or `monthly` |
| `period` date | new, NOT NULL, `CHECK (extract(day FROM period) = 1)`; backfilled for start rows as the month of `read_on` |
| `value` | nullable for `monthly` only (cleared = missing); `start` stays NOT NULL |
| `version` int, `edit_id` uuid | new; `monthly` only (NULL on `start`), version ≥ 1. The monthly row is the cell's version holder: a start row of the same month changes only in the same save |
| `old_final`, `new_start` bigint null | new, `monthly` only, 0 to 100,000,000 |
| `accepted_usage` bigint null | new, `monthly` only, ≥ 0 |
| `read_on` | `start`: the move-in day or day 1 of its month, never changed; `monthly`: the day of the last save (Asia/Ho_Chi_Minh), for the record |
| Unique | `(landlord_id, contract_id, meter_id, period, type)`, replacing `readings_one_start` |
| Trigger `BEFORE INSERT OR UPDATE` | refuses when the contract is cancelled or settled on paper, when `reading_locked(id)`, when `type`, `contract_id`, `meter_id`, `room_id` or `period` would change, and when a start row's `read_on` would change |
| Function `reading_locked(uuid)` | returns false; row 6 replaces it |
| Grants | `app` gains `UPDATE (value, version, edit_id, read_on, old_final, new_start, accepted_usage)`; still no DELETE (row 4's cascade stays the only delete) |

- **Migration under RLS** (revision 3): the backfill is an update, so `log_change()` writes to `activity_log`, whose RLS is forced
  too. In its transaction the migration lifts `FORCE` on `readings` only to list the landlords that have readings, then for each one
  sets `app.landlord_id` for the transaction and updates that landlord's rows, so every log entry is written under its own landlord
  (user empty: a migration). Then it clears the setting and forces RLS again. Down lifts `FORCE` on `readings` first, since without it `owner` sees no rows,
  and refuses (an exception, which rolls back, so `FORCE` stays) while any monthly row or more than one start row per contract and
  meter exists, since migration 8 can't hold them; otherwise it forces RLS again at its end.
- **A save**, one transaction under the landlord: lock the contract row `FOR SHARE` (cancel, settle and delete take it `FOR UPDATE`, so
  they wait for each other) and recheck that the contract is on M's list and not read only; create the room's meter of that kind if
  missing; take the monthly row with `INSERT … ON CONFLICT DO SELECT FOR UPDATE RETURNING` (version 1 on insert); check
  `reading_locked` on the cell's rows; then compare the version; then write the start row (insert or update) and the monthly row.
  Usage and warnings in the response are calculated, never stored. Any outcome other than `saved` (`stale`, `read_only`, `locked`,
  422) rolls the whole transaction back, so a refused save leaves no meter, row or log entry behind.
- Clearing keeps the row with `value` null and a new version, so a late first save can't bring a cleared number back (DEC-2).

### Screens

| Path | What she sees and does |
|---|---|
| Home | FR-12 line, linking to `/readings` |
| `GET /readings` · `?month=YYYY-MM` | FR-1 list. Each cell: label (Điện / Nước), previous (a field when it is a start of M, else text with its month when it isn't M−1), the number field (`inputmode="numeric"`, `enterkeyhint="next"`: electricity → water → next room), the save state, warnings with "Đúng, giữ số này" and "Thay đồng hồ mới", a review box on a conflict. Read-only rows say why. Month links at the top. Empty: "No room needs readings for MM/YYYY". Without setup: "Start here" to `/setup` |

- Leaving a field saves its cell. The script (`static/readings.js`, plain JS, DEC-3) keeps the device copy in `localStorage`, written
  on every keystroke and removed when the server confirms the latest edit. On load it puts unsaved device values back into their
  fields as "not saved yet", then retries them. The logout warning and clearing (FR-10) live in a small script loaded on every page
  with the Sign out button. The device copy's key holds the landlord id, contract id, meter kind and month only. Without JavaScript
  the page says it needs JavaScript.

### Routes

All need a landlord session (none → `/login` for the page, 401 JSON for the save; Admin → 404). The POST passes the existing
cross-origin check.

| Method + path | Request | Response |
|---|---|---|
| `GET /readings` | `month` optional | the page; a month outside FR-2's range → 404 |
| `POST /readings` | form fields: `contract`, `kind`, `month`, `version` (0 = never saved), `edit_id` (uuid made by the script), `value`, `start` (only when the cell needs a start), `old_final`, `new_start`, `accept` (the usage accepted, optional) | JSON, `Cache-Control: no-store`. 200 `saved` with version, edit id, previous, usage and warnings; 409 `read_only` or `locked` with the reason; 409 `stale` with the current values, version and edit id; 422 with the field. 404 for another landlord's or an unknown contract, a month out of range, a kind not metered for that contract in that month, or a contract with no day in M |

## 4. Edge cases (approved by the owner on 2026-12-24 as proposed)

| Category | Case here | Decision |
|---|---|---|
| Input | `1.250`, `12.500.000`, ` 1250 `, `12.5`, `1.25`, letters, negative, above 100,000,000 | now: valid dot grouping and trimmed spaces accepted; the rest 422, the field keeps what she typed |
| Input | Only one of old final / new start | now: saved, `replacement_incomplete` (FR-7) |
| Duplicates | Double tap, or a retry after a lost response | now: same edit id and values → `saved`, one version, one log entry (FR-9) |
| Two people at once | Two devices edit one cell | now: version check; the second sees both values (FR-9) |
| Two people at once | Two tabs on one device edit one cell offline | now: the device copy is shared, the latest typed value wins, both tabs follow it (FR-10) |
| Two people at once | Two first saves of a cell at once | now: one row; the second becomes a version check |
| Two people at once | A save racing a cancel, settlement or contract delete | now: the contract row lock serializes them; the later one sees the result |
| Failure & retry | The 1250 → 1280 out-of-order example; lost response; page closed offline | now: FR-9, FR-10 |
| Failure & retry | Session expired mid-entry | now: retries stop, numbers kept, "sign in again" |
| Failure & retry | `localStorage` full or blocked | now: warned at once; saving works; an offline number lasts only while the page is open |
| Failure & retry | Another account signs in on the same device without logging out first | later: the device copy is keyed by account, so it isn't shown to them; it stays until that account signs in again |
| Permissions | Not signed in, Admin, landlord B's contract on both routes | now: §3 Routes |
| Lifecycle | A month left missing, then the contract is settled on paper or cancelled | now: its cells turn read only and stop counting as missing (FR-2, FR-12) |
| Lifecycle | Delete a contract with a monthly reading | now: refused (row 4) |
| Lifecycle | Two meter replacements in one month | later: not seen in her building; one per cell |
| Money | A reading under a live bill, either end | now: refused (`reading_locked`), proved end to end in row 6 |
| Money | Correcting M changes M+1's usage | now: M+1 recalculated on load; its acceptance holds only while its usage is the accepted number (FR-5) |
| Time | December typed on 3 January | now: belongs to December; `read_on` 03/01 (FR-2) |
| Time | A month before `first_period`, or after the later of the current month and `first_period` | now: 404 |
| Time | `first_period` next month (setup's default) and nothing to enter yet | now: the screen opens on `first_period` |
| Time | Mid-month move-in in M | now: its row starts from the move-in reading |

## 5. Security

- Who may do what: a signed-in landlord, on her own contracts, enforced by RLS and composite foreign keys; Admin has no access. `app`
  may update only the listed columns of `readings` and never deletes a reading directly. The trigger refuses writes to read-only or
  locked cells for inserts and updates alike, crafted requests included.
- Personal data: the representative's name appears on the page only. The device copy, the JSON response, `activity_log` and the server
  log carry ids and numbers only. The JSON response is `no-store`.
- Abuse: another landlord's contract id (404); a crafted version or edit id (a mismatch changes nothing; a reused edit id with other
  values is `stale`); a crafted `accept` that doesn't equal the usage (422); a crafted save on a cancelled, settled or locked cell
  (409, and refused by the trigger).

## 6. Decisions (decided by the owner on 2026-12-24: all (a), as recommended)

- [DEC-1] **How a meter swap and a restarted meter are stored.** (a) on the month's reading row (`old_final`, `new_start`), with
  `meters` unchanged; a restart is one more start row of that month; (b) a meter row per physical meter linked to the one it
  replaced, with final and start reading rows. Recommended: (a). Billing needs only the four numbers of `billing.UsageReplaced`, and
  one row per cell keeps one version to check. This differs from `database.md` ("row 5 adds replacement" on `meters`), which the PLAN
  updates.
- [DEC-2] **How an edit is kept.** (a) update the row in place with a version check; the full history is in `activity_log` (the
  `database.md` design); clearing sets the value to null; (b) append a row per edit; the latest wins. Recommended: (a). (b) needs its own
  "latest" rule and still needs a version to refuse a late save.
- [DEC-3] **The save script.** (a) plain JS with `fetch` and JSON (one small file, plus the logout hook); (b) HTMX 4 with event hooks.
  Recommended: (a). HTMX isn't in the repo yet, the queue, retry and conflict logic must be hand-written either way, and (a) has no
  swap to guard.
- [DEC-4] **Mock-up first** (Q-34). (a) the first card after the tests makes a clickable mock-up of the readings screen with invented
  rooms and messages (iPad and phone, both languages); the owner times her on paper and on it; that card stops, and her pauses and
  mistakes feed the build; (b) build first and time at PROOF. Recommended: (a), as `ux.md` asks.

## 7. Acceptance

- [AC-1] List (Q-35): with `first_period` 2027-01, an existing contract, a new one moving in 2027-01-15, one settled on paper on
  2027-01-15, a cancelled one, and a room whose water is `per_person`: 01/2027 lists the existing and new contracts (not the settled or
  cancelled ones), the `per_person` room with an electricity cell only, the new contract starting from its move-in reading; a room
  whose only fees are flat isn't listed; 12/2026 → 404. Rows with a missing value come first, and the order doesn't change until
  reload. — FR-1
- [AC-2] Month (Q-6): on 2027-02-03 with 01/2027 still missing a cell, `/readings` opens 01/2027; a value saved then has `period`
  2027-01-01 and `read_on` 2027-02-03; with everything in, it opens 02/2027. Home says "1 room still missing readings for 01/2027",
  then the all-in message. With 01/2027 left missing and the contract settled on paper on 2027-02-10, the 01/2027 row is read only,
  Home no longer counts it and the screen opens 02/2027. In 12/2026 with `first_period` 2027-01, `/readings` opens 01/2027. — FR-2,
  FR-12, §4 Lifecycle
- [AC-3] Save: previous 1200, new 1250 → `saved`, version 1, usage 50, one log entry. Cleared → missing, version 2, logged; a late
  retry of the first save (version 0) changes nothing. `1.250` and `12.500.000` save; `12.5`, `1.25` and `-3` → 422 with the field
  kept. — FR-3, FR-4, FR-15
- [AC-4] Warnings (Q-9): new 1150 under previous 1200 → `below_previous`. Usage 120 after a month of 50 → `high`; accepting stores
  120 and the warning goes; changing the new reading brings it back. After a month with usage 0, any usage gives no `high`; after a
  month whose own `high` is unaccepted, the check still runs. Changing M−1 so M's usage becomes 130 brings M's warning back. — FR-5
- [AC-5] Replacement (Q-37): previous 1200, old final 1260, new start 5, new 40 → usage 95, on a cell whose new reading is lower and on
  one whose new reading is higher (new start 1300, new 1350, usage 110). Only the new start saved → kept, `replacement_incomplete`.
  Undo clears both and gives back the plain usage. The next month's previous is 40. — FR-7
- [AC-6] Restart (Q-36): water `per_person` in 2027-01, metered from 2027-02 by a room rule: 02/2027 asks a start dated 2027-02-01,
  and before it is entered the cell shows no previous from 01/2027 or earlier (`start_missing`); water ended in 2027-03 and metered
  again in 2027-04 asks a new start for 04/2027; no usage spans 03/2027. A metered rule added for a contract's first month after the
  contract was made asks a start in that month. The Room and Contract pages list both starts with their months. — FR-4, FR-6, FR-14
- [AC-7] Missing month (Q-38): 01/2027 saved, 02/2027 missing, 03/2027 typed → previous shows 01/2027's value with its month, and the
  row 6 function returns `previous_missing` for 03/2027; a contract's first month never does. — FR-4, FR-13
- [AC-8] Start typo (Q-39): the row-4 start 1250 shown as previous in 01/2027 is corrected to 1205 on 2027-02-03; usage follows; the
  start's `read_on` is unchanged; one log entry per row changed. — FR-8, FR-15
- [AC-9] Retries (database and HTTP): two concurrent first saves of one cell → one row; the loser gets 409 `stale` with the winner's
  values. A save whose response is dropped, sent again with the same edit id and values → `saved`, no new version, no second log
  entry; the same edit id with another value → `stale`. Out of order: edit A 1250 (version 0) is held back while edit B 1280
  (version 0) saves; A arriving last → `stale`, row stays 1280. — FR-9
- [AC-10] Races: a save and a cancel, a paper settlement or a contract delete started together → whichever commits second sees the
  first (concurrency tests, both orders); a direct insert of a monthly reading on a cancelled contract is refused by the trigger. A
  late retry (version 0) on a locked or read-only cell gets `locked` / `read_only`, not `stale`. — §3 A save, FR-11
- [AC-11] Browser (`ux.md` §4, run in Chrome against the local server with requests delayed or dropped): type 1250, correct to 1280,
  let 1280 save first, deliver the 1250 request and response last → the field, the saved value and the value after reopening are all
  1280. Drop the response after the server saved 1280 → after a retry it shows saved. Offline: type a number, close the tab, reopen
  online → it comes back as "not saved yet", then saves; with two edits made offline before closing, reopening shows no conflict. Two
  tabs offline on one cell: type 1250 in one and 1280 in the other → both show 1280 and only 1280 is saved. A 500 keeps the field; a
  401 stops retries and keeps the numbers with "sign in again". With storage blocked, the warning shows. Logging out from Home with an
  unsaved number warns, and afterwards `localStorage` holds nothing for the account. "Next" moves electricity → water → next room. —
  FR-9, FR-10
- [AC-12] Locks: a cell of a cancelled or paper-settled contract → 409 `read_only`, and the trigger refuses a direct insert or update.
  With `reading_locked` redefined in the test database to return true for one start reading → 409 `locked`, the screen shows the
  reason, and the script sends no more retries for that edit. — FR-11
- [AC-13] Row 6 function: a table test covers every problem of FR-13 and a clean usage, with the replacement and restart cases of AC-5
  and AC-6. — FR-13
- [AC-14] Contract page: after a monthly reading is saved, the Contract page lists only the start readings; the contract can't be
  deleted. — FR-14
- [AC-15] Migration: from migration 8 with start readings of two landlords, migration 9 gives every row its period, keeps their values,
  writes one `activity_log` entry per backfilled row under that row's landlord, and leaves RLS forced on `readings`. Down then up
  works with only start readings; down is refused, changing nothing, once a monthly reading exists, and also with two start rows for one contract and meter. — §3 Migration under RLS
- [AC-16] Privacy and log: after AC-1 to AC-12, `activity_log`, the server log and the browser's `localStorage` hold no tenant name,
  phone or ID number; each applied save left one log entry per changed row and each stale, refused or repeated one none. — FR-15, FR-16
- [AC-17] Isolation: landlord A posts B's contract id, and opens `/readings` → 404 and only A's rows; B's readings and log unchanged;
  with `app.landlord_id` unset `app` sees no reading; a reading on a meter of another room of the same landlord fails on the foreign
  key; `TestLoginTableGrants` shows exactly the new column grants. — FR-16
- [AC-18] Not signed in → `/login` (page) and 401 (save); Admin → 404; cross-site POST → 403. No missing message in either language;
  nothing clips or scrolls sideways at 360×680, 768×1024 and 1024×768 (local screenshots). — §5, FR-17
- [AC-19] Faster than paper (OUT-1): the owner's timing of her on paper and on the mock-up (DEC-4) is recorded in the PLAN; the timing
  on the working screen is a human check before the pilot (Q-34), not a PROOF-05 pass. — DEC-4

## 8. For PLAN-05

- Update `database.md` §Readings (DEC-1, the new columns and grants; `evn_invoices` moves to row 6) and `ux.md` §3 (cells that ask a
  start reading, replacement on any row).
- `TestLoginTableGrants` lists the new `readings` column grants.
- Row 4 code that reads or writes `readings`: the Contract and Room page queries (FR-14), `rental.Deletable` (unchanged: any non-start
  row blocks), the new contract insert (sets `period`).
- Check her iPad's iOS version for `AbortSignal.timeout` (§1).

## 9. Trace check

- [x] Every FR points to an OUT, the intent or a hard rule. Every AC proves an FR, a "now" edge case or a DEC. Every "now" edge case
  has an AC, except the parsing rules SPEC-03's tests already cover.
