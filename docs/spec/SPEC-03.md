# SPEC-03: Buildings, rooms and prices

Status: Approved 2026-12-23 (revision 2)
Approved by the owner on 2026-12-23: DEC-1 to DEC-5 as recommended (a); §4 as marked in brackets.
Intent: docs/intent/INTENT-03.md (approved 2026-12-23, Q-20 to Q-25 answered)

## 1. Research (sources + date, all checked 2026-12-23)

- Partial exclusion constraints: `EXCLUDE [ USING index_method ] ( exclude_element WITH operator [, ... ] ) index_parameters
  [ WHERE ( predicate ) ]` ([CREATE TABLE, PG 19](https://www.postgresql.org/docs/19/sql-createtable.html)). `UNIQUE … WITHOUT OVERLAPS`
  takes no `WHERE`, so it can't keep building rules and room rules apart; `database.md` §3's two partial `EXCLUDE` constraints stay.
- Equality on `uuid` and `text` inside a GiST exclusion needs `btree_gist`. It is "trusted", "it can be installed by non-superusers who
  have `CREATE` privilege on the current database" ([btree_gist, PG 19](https://www.postgresql.org/docs/19/btree-gist.html)), so the
  `owner` role's migration can create it.
- Row triggers see `TG_OP`, `OLD` and `NEW` ([PL/pgSQL triggers, PG 19](https://www.postgresql.org/docs/19/plpgsql-trigger.html)).
  A function without `SECURITY DEFINER` runs as the caller, so a log trigger fired by `app` writes as `app`, under `activity_log`'s RLS.
- Our own code: `db.InTx` sets `app.landlord_id` and `app.user_id` for the transaction (`internal/db/db.go`). Method names come from
  `internal/billing` (`metered_flat`, `metered_tiered`, `per_room`, `per_person`, `per_vehicle`). The isolation helper is
  `testdb.AssertOtherLandlord404`. Pages follow `layout.html`, `home.html` and the message files of row 1.
- How this kind of feature fails: a price edited in place silently re-prices old periods; a room override and a building rule both
  apply; a deleted rule takes its history with it. Each has an FR below.

## 2. Requirements

- [FR-1] She creates and edits a building: name (required), address (optional). → OUT-1
- [FR-2] She adds rooms to a building and edits them: name (required, unique in the building), list rent (whole VND ≥ 0, optional),
  under repair (yes/no). → OUT-1
- [FR-3] The building page lists its rooms with their status in words: `Trống` / `Vacant` or `Đang sửa` / `Under repair` (row 4 adds
  `Đang thuê` / `Occupied`). Archived rooms are left out of the list. → OUT-1
- [FR-4] She adds a fee to a building: name, kind (electricity, water or other), method and, where the method takes one, a price, from
  a month. A building has at most one electricity fee and one water fee. Allowed methods (DEC-2): electricity `metered_flat` or
  `metered_tiered`; water `metered_flat`, `per_person` or `per_room`; other `per_room`, `per_person` or `per_vehicle`. → OUT-2, §6
- [FR-5] A price is whole VND per unit, final with VAT included (Q-5 default). `metered_tiered` stores no price: row 6 uses the EVN tariff
  of row 2. Price 0 means "not charged". → OUT-2
- [FR-6] A change is a new rule from a month: she picks the month, the old rule ends the day before it, the new one starts on its first
  day. Price and method are never edited in place; the only change to a stored rule is setting its end once. → OUT-4
- [FR-7] Every rule starts on the first day of a billing period and ends (exclusive) on the first day of one: a calendar month while
  Q-6 keeps its default. This covers new prices, method changes and ending a room rule (Q-24). Any other date is refused. → OUT-4
- [FR-8] For a room she can add its own rule for a building fee, from a month, with its own method (same allowed list) and price, and
  end it from a month. Then the building rule applies again. → OUT-3
- [FR-9] On one day a fee has at most one building rule, and at most one rule per room. The database refuses an overlap. → OUT-3, OUT-4
- [FR-10] For a room and a month, the app gives the rule that applies to each fee and why: the room's own, the building's, or none.
  The room page shows it; row 6 uses the same query. → OUT-3
- [FR-11] Delete: a building only when it has no rooms and no fees; a room only while nothing refers to it (row 4's contracts and meters
  will, by foreign key); a rule only while nothing refers to it (row 6's bill lines will, by foreign key). After that a room is archived
  (Q-22) and a rule is ended. Deleting a fee deletes it only with no rules left. → OUT-4
- [FR-12] Every insert, update and delete of a building, room, fee or rule writes one `activity_log` entry in the same transaction:
  when, which user, action, table, id, the row before and after (Q-25). `app` can only insert and read the log. → OUT-5
- [FR-13] All new tables are landlord-owned: RLS forced, composite foreign keys, and each new route passes the A-uses-B's-id → 404 test.
  → OUT-6
- [FR-14] Every new text exists in Vietnamese and English; `acceptance/i18n_test.go` covers the new keys. → hard rule

## 3. Design

### Data (migration `00004_buildings.sql`, run as `owner`)

Five tables, all landlord-owned: `id uuid DEFAULT uuidv7()`, `landlord_id uuid NOT NULL`, RLS enabled and forced with the
`database.md` §1 policy. The four settings tables also have `REFERENCES landlords` and `UNIQUE (landlord_id, id)`. `app` grants, by
column so nothing else can change:

| Table | `app` may |
|---|---|
| `buildings` | `SELECT, INSERT, DELETE, UPDATE (name, address)` |
| `rooms` | `SELECT, INSERT, DELETE, UPDATE (name, list_rent, under_repair, archived_at)` |
| `fees` | `SELECT, INSERT, DELETE` (no rename route; a typo is deleted and added again while unused; `kind` never changes) |
| `charge_rules` | `SELECT, INSERT, DELETE, UPDATE (valid_to)` |
| `activity_log` | `SELECT, INSERT` |

| Table | Columns | Constraints |
|---|---|---|
| `buildings` | name, address | name not blank; unique (landlord_id, name) |
| `rooms` | building_id, name, list_rent bigint null, under_repair bool, archived_at timestamptz null | (landlord_id, building_id) → buildings; name unique in the building among rooms not archived (partial unique index `WHERE archived_at IS NULL`), so an archived room's name can be used again; list_rent ≥ 0; `UNIQUE (landlord_id, building_id, id)` for the rule link |
| `fees` | building_id, name, kind (`electricity`, `water`, `other`) | (landlord_id, building_id) → buildings; unique (landlord_id, building_id, name); one electricity and one water fee per building (partial unique indexes); `UNIQUE (landlord_id, building_id, id)` |
| `charge_rules` | building_id, fee_id, room_id null, method, price bigint null, valid_from, valid_to null | fee via (landlord_id, building_id, fee_id); room via (landlord_id, building_id, room_id), so the room is in the fee's building; price null only for `metered_tiered`, else ≥ 0; method allowed for the fee's kind (trigger, since it reads `fees`); valid_from and valid_to on day 1 (FR-7); valid_to > valid_from; two partial `EXCLUDE USING gist` (FR-9); update only sets an empty valid_to, once (trigger) |
| `activity_log` | at, user_id, action, entity, entity_id, before jsonb, after jsonb | **no foreign keys**, like `account_audit`: an entry outlives what it names, and `testdb.Solo`'s `TRUNCATE landlords … CASCADE` doesn't reach it. Append-only: `BEFORE UPDATE OR DELETE` row trigger and `BEFORE TRUNCATE` statement trigger refuse, for every role |

- `CREATE EXTENSION btree_gist` in this migration.
- Overlap checks: `EXCLUDE USING gist (landlord_id WITH =, fee_id WITH =, daterange(valid_from, valid_to) WITH &&) WHERE (room_id IS NULL)`
  and the same with `room_id WITH =` `WHERE (room_id IS NOT NULL)`. A fee belongs to one building, so `fee_id` stands for building + fee.
- One generic `AFTER INSERT OR UPDATE OR DELETE` row trigger writes the log (DEC-1). `user_id` comes from `app.user_id`; an empty value
  (owner command, tests) is stored as null.
- The open rule of a fee (building level, or one room) is the one with `valid_to IS NULL`; there is at most one, by FR-9. Adding a rule
  from month M: (1) no open rule → insert; if it overlaps a closed rule the database refuses (`23P01`) and she gets a 422 naming that
  rule's months. (2) an open rule starting before M → set its `valid_to` to M, insert the new one, in one transaction. (3) an open rule
  starting on or after M (a price scheduled for later) → 422: delete the unused future rule first. Deleting a newer rule never reopens
  an older closed one (`valid_to` is set once), so the gap stays until she adds a rule from that month.
- Effective rule (FR-10): one SQL query, room rule first, else building rule, for each fee of the room's building, where the month's
  first day is in `[valid_from, valid_to)`. Kept in a Go function in `internal/billing` or a new small package, decided in the PLAN.

### Screens (plain HTML forms, post then redirect; no HTMX needed in this row)

| Path | What she sees and does |
|---|---|
| Home | New link `Nhà trọ` / `Buildings` |
| `GET /buildings` | Her buildings. Exactly one → redirect to it, unless `?all=1` (linked from the building page as "Add another building"), so a second can always be added. None → an empty state with "Add your building" |
| `GET /buildings/{id}` | Rooms with status, then every fee with this month's rule, including a fee not active this month (labelled "not charged this month") so its history stays one tap away. Add room, add fee, edit building |
| `GET /rooms/{id}?month=YYYY-MM` | Room form (name, list rent, under repair), then each fee with the rule that applies in the chosen month (default: this month in `Asia/Ho_Chi_Minh`) and its source ("own price" / "building price" / "not charged"), with previous and next month links. Add or end the room's own rule. Archive or delete. An archived room opens read-only |
| `GET /fees/{id}` | The fee's history: building rules and each room's rules, newest first. New price from a month, end from a month |

- A refused form re-renders with what she typed and a message beside the field, status 422. Nothing she typed is lost.
- Month is chosen as month and year with `<input type="month">`. The server accepts both what it submits (`YYYY-MM`) and the text a
  browser without a month picker shows (`MM/YYYY`). Money is typed as digits; dots are allowed and ignored (`3.000.000`).

### Routes

All need a landlord session (none → redirect to `/login`; an Admin → 404). The landlord comes from the session. An id of another
landlord, or one that doesn't exist, → 404 and no change. POSTs go through the existing cross-origin check.

| Method + path | Does | Errors |
|---|---|---|
| `POST /buildings` | create | 422 blank or duplicate name |
| `POST /buildings/{id}` | edit name, address | 422 as above |
| `POST /buildings/{id}/delete` | delete | 409 with the reason: has rooms or fees |
| `POST /buildings/{id}/rooms` | add a room | 422 blank or duplicate name, list rent not a whole number ≥ 0 |
| `POST /rooms/{id}` | edit name, list rent, under repair | 422 as above |
| `POST /rooms/{id}/archive` · `/delete` | archive · delete | delete 409 when referenced (row 4 on). On an archived room, archive and every edit or rule route → 409 |
| `POST /buildings/{id}/fees` | add a fee with its first rule | 422 name, second electricity or water fee, method not allowed, price, month |
| `POST /fees/{id}/rules` | new building rule from a month (§3 Data, open rule) | 422 overlap with a closed rule, a later open rule exists, method, price |
| `POST /rooms/{id}/fees/{fee}/rules` | new room rule from a month (same open-rule cases) | as above; 404 if the fee is of another building |
| `POST /rules/{id}/end` | set the end month | 422 not after its start; already ended |
| `POST /rules/{id}/delete` · `/fees/{id}/delete` | delete | 409 when referenced or the fee still has rules |

## 4. Edge cases (owner marks each; proposed in brackets)

| Category | Case here | Decision |
|---|---|---|
| Input | Blank name, spaces only, Vietnamese accents typed as one character or letter + accent in names | [now: trim; refuse blank; store as typed (DEC-5)] |
| Input | List rent or price with dots, letters, negative, over 1,000,000,000 đ | [now: dots ignored; refuse the rest with a message; upper limit 1,000,000,000 đ per unit as a typo guard] |
| Duplicates | Double tap or retry on any create | [now: the unique name or the overlap check refuses the second; the page names the existing item. No request_id table for settings] |
| Two people at once | Two tabs edit the same room or add a rule for the same fee | [now for rules: the overlap check refuses one. Room fields: last save wins, both logged. Later: version check if she ever has staff] |
| Failure | Database down mid-save | [now: transaction rolls back, error page as row 1, nothing half saved, no log entry] |
| Permissions | Not signed in, Admin session, landlord B's ids on every route | [now: §3 Routes] |
| Lifecycle | Delete a room that row 4 later gives a contract; archive a room under repair; un-archive | [now: FR-11. Un-archive: later, not asked] |
| Lifecycle | Reuse an archived room's name; edit or add a rule to an archived room | [now: name free again; edits → 409, page read-only] |
| Lifecycle | End a building rule while a room has its own rule | [now: allowed; the room keeps its own until it ends] |
| Money | Price 0; `metered_tiered` without a price; price on a per-person fee | [now: FR-5] |
| Money | Changing a rule whose period a bill already used | [later, row 6: bills keep their snapshot; void and reissue uses the rule of the period] |
| Time | A month in the past; a new rule starting on or before the open rule's start; a rule that overlaps a closed one | [now: past months allowed (setup needs them). The other two → 422 with what to do (§3 Data, open rule)] |
| Time | Q-6 changes the billing period later | [later: the day-1 check is one constraint and one Go check, changed by a migration] |
| Many buildings | Two buildings with the same name; a room rule for a fee of another building | [now: refused; the composite key makes the second impossible] |

## 5. Security

- Who may do what: a signed-in landlord, on her own rows only, enforced by RLS and composite foreign keys; the Admin has no access.
  `app` cannot update or delete `activity_log` and cannot bypass RLS.
- Personal data: none in these tables. Building addresses are the landlord's business address; not logged to the server log.
- Abuse: a landlord tries another's ids (404, AC-6), links her room to another landlord's fee (foreign key refuses, AC-7), edits a
  stored price with a crafted POST (trigger refuses, AC-4), or forges a cross-site POST (403, existing check).

## 6. Decisions (decided by the owner on 2026-12-23: (a) for each)

- [DEC-1] **How the log is written.** (a) one database trigger on the four tables; no code path can skip it, and owner-command or test
  changes are logged too. (b) each Go handler inserts its entry; easier to read, but a new path can forget it. Recommended: (a).
- [DEC-2] **Which methods each kind of fee may use.** (a) as FR-4: electricity only metered, so row 6 always has usage for the EVN
  comparison (`domain.md` §5); (b) any method for any fee. A per-room or per-person electricity charge would have no usage to compare,
  a legal risk under Circular 60. Recommended: (a).
- [DEC-3] **Screens before code.** (a) a PLAN card makes an HTML mock-up of the building and room pages (iPad and phone, both languages),
  in `docs/mockups/`, which you review before the screens are built; that card stops. (b) build straight from Home and Admin's look and
  review screenshots at PROOF. Recommended: (a), as these are the first pages she uses every month.
- [DEC-4] **Retries on settings.** (a) the natural unique keys of §4 refuse a second copy; (b) a request_id per form as in SPEC-01
  DEC-13. Recommended: (a): settings carry no money movement, and a duplicate shows the existing item.

- [DEC-5] **Accented names.** A phone can type the same Vietnamese letter as one character or as letter + accent, so "Phòng 1" can
  exist twice looking the same. (a) store as typed, as SPEC-01 DEC-8 did for passwords; (b) approve `golang.org/x/text` as a direct
  dependency (already indirect, Go team) and NFC-normalize names before the unique check. Recommended: (a) for now: she types her own
  names on one device; revisit if a duplicate shows up.

## 7. Acceptance

- [AC-1] Signed in as a landlord, she creates a building, three rooms (one with a list rent, one under repair) and sees them on
  `/buildings/{id}` with `Trống` / `Đang sửa`; reloading `/buildings` with one building opens it. — FR-1, FR-2, FR-3
- [AC-2] She adds one fee per method with invented prices: electricity `metered_flat` 3.500 đ, water `metered_flat` 18.000 đ, rubbish
  `per_room`, a per-person and a per-vehicle fee, then switches electricity to `metered_tiered` from next month (no price asked). A second
  electricity fee, `per_room` electricity, or a price on `metered_tiered` is refused with a message and her input kept. — FR-4, FR-5, DEC-2
- [AC-3] Room 2 gets its own rubbish price of 0 from a month. On `/rooms/{id}?month=…` the room page shows "own price · not charged" for that month and "building
  price" for the month before; room 1 shows the building price for both. After ending room 2's rule, the next month shows the building
  price again. A SQL test of the effective-rule query covers the same months. — FR-8, FR-10
- [AC-4] A new building price from March ends the old rule at 1 March and keeps it for February. A start on the 15th, an end before the
  start, a direct `UPDATE` of a stored price as `app`, and a second `valid_to` change are refused by the database. — FR-6, FR-7
- [AC-5] Two overlapping building rules for one fee, two overlapping rules for one room and fee, and adjacent rules (one ends 1 March, next
  starts 1 March) are tested: the first two refused, the third accepted, and a room rule alongside a building rule accepted. — FR-9
- [AC-6] Isolation: landlord A uses landlord B's building, room, fee and rule ids on every route of §3 (GET and POST) → 404, and B's rows
  and log are unchanged (`testdb.AssertOtherLandlord404`). With `app.landlord_id` unset, `app` sees no row of the five new tables. The
  schema test still finds a forced policy on every table with `landlord_id`. — FR-13
- [AC-7] As `app` with landlord A set, inserting a room rule that points at a fee of another building of A, or at B's room, fails on the
  foreign key. — FR-13, §4 Many buildings
- [AC-8] Each insert, update and delete in AC-1 to AC-3 leaves exactly one `activity_log` entry with user, action, before and after; a
  refused change and a rolled-back transaction leave none; `UPDATE`, `DELETE` and `TRUNCATE` of the log are refused for `app` and for
  `owner`; `testdb.Solo` still runs. `app` can't `UPDATE fees`, `charge_rules.price`, `.method` or `.valid_from`. — FR-12, DEC-1, §5
- [AC-9] Delete: an empty building and an unused room and rule delete; a building with rooms gives 409 and stays; an archived room is
  gone from the list, its rules stay in the fee history, its page is read-only, edits give 409, and a new room may take its name. — FR-11
- [AC-10] Every new page in English and Vietnamese has no missing message (i18n test), and at 360×680, 768×1024 and 1024×768 nothing is
  clipped or scrolls sideways (screenshots, local only). — FR-14, `ux.md` §1
- [AC-11] Not signed in → redirect to `/login`; an Admin session → 404 on every new route; a cross-site POST → 403. — §5
- [AC-12] Adding rules: with no open rule (after ending one) a new rule inserts; one overlapping a closed rule → 422; with a future open
  rule, a new rule from an earlier month → 422; deleting the newer of two rules leaves the older closed. — §3 Data, open rule

## 8. For PLAN-03

- `TestLoginTableGrants` (`acceptance/isolation_test.go`) lists exact grants: add the five new tables and their column grants.
- Update `database.md` §3 for the `fees` + `charge_rules` split, `activity_log` without foreign keys, and the archived-name index.

## 9. Trace check

- [x] Every FR points to an OUT or a hard rule. Every AC proves an FR, a "now" edge case or a DEC. Each "now" row of §4 has an AC
  except input normalization and money parsing, which are covered by the 422 cases in AC-2 and AC-4 once the owner marks §4.
