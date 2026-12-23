# SPEC-01: Foundation and login

Status: Done 2026-12-23
Revision 2 approved by the owner on 2026-12-23, including DEC-9 to DEC-13. With PLAN-01 revision 2 the owner also approved: AC-16 moves
time in the database, a POST whose action doesn't fit the status gets 404 (§3 Routes), and the command's reset targets a user (§3 Owner command).
On 2026-12-23 (C-01-012 review) the owner approved the request_id precedence in §3 Routes: 409 for a used request_id comes after
the password check and the target lookup, and before the status check. No migration is needed.
First approved by the owner on 2026-12-22, including the edge cases in §4 and DEC-1 through DEC-8.
Revision 2 adds iPad support (§3 Screens, AC-1), the empty-field check (§3 Login) and web Admin for INTENT-01 OUT-5 and the
[Admin decisions for the family pilot](../open-questions.md#admin-decisions-for-the-family-pilot): FR-9 to FR-13, DEC-9 to DEC-13,
AC-12 to AC-18. It changes FR-4, FR-5, FR-6, §3 Data, grants and Owner command, §4, §5, DEC-4, AC-5, AC-6 and AC-8.

Intent: docs/intent/INTENT-01.md
Roadmap: ROADMAP-01 row 1

## 1. Research (sources + date, all checked 2026-12-22)

- Domain: login features usually fail by telling an attacker which phone numbers exist, by allowing unlimited guesses, by keeping
  sessions alive after a password reset, and by keeping tenant context on a pooled database connection.
- Passwords, NIST SP 800-63B-4 ([authenticators](https://pages.nist.gov/800-63-4/sp800-63b/authenticators)): a password used as the only
  factor SHALL be at least 15 characters; allow at least 64; SHALL compare against a blocklist; SHALL NOT impose composition rules;
  disable the password after at most 100 consecutive failures (we depart from this one: DEC-4).
- Sessions, NIST SP 800-63B-4 ([AAL page](https://pages.nist.gov/800-63-4/sp800-63b/aal/)): at AAL1 the overall session SHOULD be no more
  than 30 days; an inactivity timeout is not required.
- Hashing, [OWASP Password Storage](https://cheatsheetseries.owasp.org/cheatsheets/Password_Storage_Cheat_Sheet.html): Argon2id, minimum
  m=19456 (19 MiB), t=2, p=1. Go: `golang.org/x/crypto/argon2` `IDKey(password, salt, time, memory, threads, keyLen)` (approved dependency).
- CSRF, Go standard library [`net/http/csrf.go`](https://go.dev/src/net/http/csrf.go) (`http.CrossOriginProtection`, Go 1.25+): allows
  GET/HEAD/OPTIONS; otherwise passes `Sec-Fetch-Site: same-origin|none`, or an `Origin` whose host equals `Host`, **or a request with
  neither header** (non-browser clients); rejects the rest with 403. Current browsers send one of the two on a POST, and the SameSite=Lax
  cookie is not sent on a cross-site POST, so the gap is accepted.
- RLS, [PostgreSQL docs](https://www.postgresql.org/docs/current/ddl-rowsecurity.html): superusers and BYPASSRLS roles always bypass;
  table owners bypass unless `FORCE ROW LEVEL SECURITY`; no policy means default deny; foreign-key checks bypass RLS.
- pgx [v5.13.0 `pgxpool`](https://pkg.go.dev/github.com/jackc/pgx/v5/pgxpool): `PrepareConn` replaces the deprecated `BeforeAcquire`;
  `AfterRelease` runs on release. Tenant context will use `set_config('app.landlord_id', $1, true)` inside each transaction instead.
- goose [v3.30.2](https://pkg.go.dev/github.com/pressly/goose/v3): `NewProvider(dialect, db, fsys, opts...)` takes an embedded `fs.FS`.
- HTMX 4 ([hx-status](https://four.htmx.org/attributes/hx-status), [noSwap](https://four.htmx.org/reference/config/htmx-config-noSwap)):
  swaps every response except 204 and 304. Row 1 needs no HTMX (see §3), so this matters from row 3 on.
- bcrypt in Go [rejects passwords over 72 bytes](https://pkg.go.dev/golang.org/x/crypto/bcrypt#GenerateFromPassword); 64
  accented Vietnamese characters can exceed that, so bcrypt is not offered (DEC-2).
- Unicode normalization (NFC) needs `golang.org/x/text/unicode/norm`, which is not an approved dependency (DEC-8).
- Secure cookies: browsers exempt `http://localhost` but not a LAN address such as `http://192.168.1.5`, so a real-phone check needs HTTPS.
- Admin sessions, NIST SP 800-63B-4 ([AAL page](https://pages.nist.gov/800-63-4/sp800-63b/aal/), [sessions](https://pages.nist.gov/800-63-4/sp800-63b/session/),
  checked 2026-12-23): at AAL2 the overall timeout SHOULD be no more than 24 hours and the inactivity timeout no more than 1 hour;
  "Session activity SHALL reset the inactivity timeout"; the cookie's expiry "SHALL NOT be relied upon to enforce session timeouts".
- Re-entering the password, [OWASP Authentication](https://cheatsheetseries.owasp.org/cheatsheets/Authentication_Cheat_Sheet.html)
  (checked 2026-12-23): require the current credentials before sensitive account changes; the current password is acceptable.
- Narrow database functions, PostgreSQL 19 ([CREATE FUNCTION](https://www.postgresql.org/docs/current/sql-createfunction.html),
  [ALTER FUNCTION](https://www.postgresql.org/docs/current/sql-alterfunction.html), checked 2026-12-23): a SECURITY DEFINER function
  sets `search_path` to trusted schemas with `pg_temp` last; new functions are executable by PUBLIC, so revoke that and grant EXECUTE
  selectively in the same transaction; changing a function's owner needs the right to `SET ROLE` to the new owner. A policy can be
  limited to one role with `TO role`.
- Vietnamese mobile numbers ([Wikipedia](https://en.wikipedia.org/wiki/Telephone_numbers_in_Vietnam), secondary source): 10 digits
  starting with 0; mobile prefixes 03, 05, 07, 08, 09; +84 replaces the leading 0.

## 2. Requirements

- [FR-1] A landlord signs in with phone number and password and lands on Home, which shows her landlord name. → OUT-1
- [FR-2] She stays signed in on her iPad or phone until the session expires (DEC-3), she signs out, or the owner resets her password. → OUT-1
- [FR-3] Sign-in fails with one message for every failure cause (unknown number, wrong password, disabled account), and repeated failures are
  slowed by phone number and by client address (DEC-4). Recording and counting attempts is serialized per key, so concurrent attempts
  can't exceed a limit. → OUT-1, OUT-2
- [FR-4] The app owner creates a landlord with its first user, and resets a user's password, with an owner-only command that needs the
  database owner role (web Admin does the same from the browser: FR-10). A reset never changes `disabled_at`. A reset ends all that user's sessions, including one created by a sign-in that checked the old password while the
  reset ran. Every reset, disable and re-enable adds 1 to `users.auth_epoch` and deletes the user's sessions in one transaction. A sign-in
  reads the epoch with the hash before checking the password, and stores a session only if, with the user row locked in the same
  transaction, the epoch is unchanged and `disabled_at` is empty. So a sign-in that started before a disable never yields a session, even
  if the account was re-enabled in between. Each change and its account audit
  entry (FR-12) commit together. → OUT-1, OUT-5
- [FR-5] Every request runs as the `app` database role, in a transaction whose landlord comes only from a landlord session. An Admin
  request sets no landlord, so it reads no landlord-owned row. Every landlord-owned
  table has forced RLS and composite foreign keys, as in `docs/database.md` §1. → OUT-2
- [FR-6] A test helper makes the "landlord A uses landlord B's id → 404, B unchanged" check one call. A schema test fails when a table with
  `landlord_id` (or `landlords` itself) lacks a forced policy, except the named login tables `users`, `memberships`, `sessions`,
  `login_attempts`, `login_waits`, `admin_sessions`, plus `account_audit`; each exception has its own permission test (§3 grants).
  The one extra policy on `landlords`, for the `accounts` role (DEC-9), has its own test too. A test runs landlord A then B on the same pooled connection,
  after a commit and after a rollback, and B sees only B. → OUT-2
- [FR-7] Every page opens in Vietnamese, has a switch to English, and remembers the choice (before login: a cookie; after login:
  `users.language`). The latest explicit choice wins: a switch made on Login before signing in is saved to `users.language` at
  sign-in; with no such choice, `users.language` applies. No user-visible text is in code or templates; a test fails when a key is missing in either language. → OUT-3
- [FR-8] `AGENTS.md` names the commands to start the database and the app, run migrations, create a test landlord, and run all checks
  (tests against real PostgreSQL, `go vet`, `gofmt`). They work from a fresh checkout with only Go and Docker installed. → OUT-4
- [FR-9] The app owner signs in on the same Login page and lands on Admin, which shows the `Admin` badge and the landlord list. A
  landlord lands on Home with the `Chủ trọ` / `Landlord` badge. The server decides the role after the password check. → OUT-1, OUT-5
- [FR-10] From Admin, the app owner creates a landlord (landlord, user and membership; generated password shown once), resets a landlord's
  password, and disables or re-enables a landlord account. Each action first shows a confirmation page naming the landlord and the action
  and asks for the Admin's current password; one confirmation covers one action on one landlord. Disable and reset end all that
  landlord's sessions, including a racing sign-in (the FR-4 epoch check). Re-enabling never restores an old session. A reset never
  changes disabled status. Web Admin can't target the Admin, grant roles, delete accounts or sign in as a landlord. A repeated
  submission changes nothing a second time (DEC-13). → OUT-5
- [FR-11] A landlord session gets 404 on every `/admin` route. An Admin session has no landlord, is sent from `/` to `/admin` and
  reads no landlord-owned data. The database enforces both (DEC-9). An Admin session ends after 30 idle minutes or DEC-11's overall
  limit; expiry is checked before activity is recorded. Activity is only a GET or POST to an `/admin` route; static files, `/lang` and any
  request a page makes by itself don't extend the session (row 1 pages make none). A failed confirmation counts against the Admin's own number and the client
  address under DEC-4, never against the landlord. → OUT-2, OUT-5
- [FR-12] An append-only account audit records every Admin list view and every successful, refused and failed account action, from the
  web or the command: time, actor (user id, or none for the command), channel, action, target landlord id when known, outcome and a
  fixed reason code. No names, phone numbers, addresses, passwords, hashes, tokens or form contents. A change and its success entry
  commit together: if the entry can't be written, the change rolls back and no password is shown. Refused and failed attempts are
  written in their own transaction, so a rollback can't erase them, through a function that can only add `refused` or `failed` entries
  (DEC-9): it names the Admin as actor when a live Admin session is given, and no actor otherwise (a landlord or a signed-out request
  to `/admin`). → OUT-5
- [FR-13] The owner command creates the first Admin (`create-admin`, refused when an Admin already exists) and resets any user's
  password, the Admin's included. → OUT-5

## 3. Design

### Data (migration 1)

| Table | Columns | Notes |
|---|---|---|
| `landlords` | id uuid (uuidv7), name text not null, created_at | RLS forced: `id = app.landlord_id`. Lets Home prove isolation end to end |
| `users` | id, phone text unique (normalized `0XXXXXXXXX`), password_hash text, language `vi`/`en` default `vi`, is_admin boolean default false, disabled_at (set only by Admin actions), auth_epoch bigint default 0, created_at | Login exception (grants below). A trigger refuses a membership for an Admin user. A partial unique index on `is_admin` where true allows one Admin (DEC-10) |
| `memberships` | user_id, landlord_id, role check `= 'owner'`, PK (user_id, landlord_id) | Login exception. v1: exactly one per user |
| `sessions` | token_hash bytea PK (SHA-256 of 32 random bytes), user_id, landlord_id, created_at, expires_at; FK (user_id, landlord_id) → memberships | Login exception. Only the hash is stored |
| `login_attempts` | address_key bytea, at | Login exception. Address limit. Rows older than the window are deleted on write |
| `login_waits` | phone_key bytea PK, failures int, locked_until timestamptz | Login exception. Growing waits per number, registered or not (DEC-4) |
| `admin_sessions` | token_hash bytea PK, user_id → users, created_at, last_seen_at, expires_at (created_at + DEC-11) | Login exception. Admin users only; no landlord (DEC-10) |
| `account_audit` | id uuid (uuidv7), at, actor_user_id (null for the command), channel `web`/`cli`, action, target_landlord_id (null when unknown, no foreign key), outcome `ok`/`refused`/`failed`, reason, request_id uuid | Not landlord-owned. Insert only. Unique request_id among `ok` rows (DEC-13). Action and reason are fixed codes |

Keys are HMAC-SHA-256 with a secret from the environment (`LOGIN_KEY`, shared by the server and the owner command); never the raw number
or address.


- Roles: `owner` owns tables and runs migrations and the command. `app` owns nothing, has no BYPASSRLS, and gets exactly these grants:

| Table | `app` may | Limit |
|---|---|---|
| `landlords` | SELECT | forced RLS: own landlord only |
| `users` | SELECT; UPDATE of `language` only | RLS enabled, not forced. SELECT policy: all rows (sign-in looks up by phone before any user is known). UPDATE policy: `id = app.user_id`, set from the session or from the user being signed in. No INSERT, DELETE |
| `memberships` | SELECT | |
| `sessions` | SELECT, INSERT, DELETE | no UPDATE |
| `login_attempts` | SELECT, INSERT, DELETE | |
| `login_waits` | SELECT, INSERT, UPDATE, DELETE | |
| `admin_sessions` | SELECT, INSERT, DELETE; UPDATE of `last_seen_at` only | |
| `account_audit` | nothing | written only by the account functions (DEC-9) |
| account functions | EXECUTE on the web ones and on the refusal function only | each web one checks a live Admin session itself (DEC-9) |

- The no-login `accounts` role (DEC-9) owns the account functions and gets exactly these grants. Its policies are `TO accounts` only;
  a test proves each grant works and that everything else is refused.

| Table | `accounts` may | Policy |
|---|---|---|
| `landlords` | SELECT, INSERT | `TO accounts USING (true) WITH CHECK (true)`; forced RLS still binds every other role |
| `users` | SELECT, INSERT; UPDATE of `password_hash`, `disabled_at`, `auth_epoch` | `TO accounts` for SELECT, INSERT and UPDATE, all rows |
| `memberships` | SELECT, INSERT | |
| `sessions` | SELECT, DELETE | |
| `admin_sessions` | SELECT, DELETE; UPDATE of `last_seen_at` | |
| `login_waits` | DELETE; SELECT of `phone_key` (PostgreSQL needs it for the DELETE's condition) | |
| `account_audit` | INSERT | |
- Password hash: Argon2id in the PHC string format (`$argon2id$v=19$m=…,t=…,p=…$salt$hash`), parameters per DEC-2, 16-byte random salt.
- The owner command connects as `owner`, the table owner; RLS on `users` is not forced, so it can create users and reset passwords.
  `landlords` has forced RLS, which binds its owner too: the command first takes a new id from `uuidv7()`, sets `app.landlord_id` to it
  in the same transaction, then inserts the landlord, user and membership together.
- Client address: the IP from `RemoteAddr` with the port removed (IPv6 counted by its /64 prefix), except that a request arriving from the configured proxy address (Caddy, row 8) uses the last
  `X-Forwarded-For` entry, which Caddy appends. A header from anywhere else is ignored.
- An unknown phone number still runs one hash, so timing doesn't reveal which numbers exist.
- Account changes (create, reset, disable, enable, list) run in database functions (DEC-9). The web server checks the Admin's password
  with Argon2id and hashes any new password; the function gets only hashes, never a password, and writes the audit entry.
- `activity_log` is not created here: see DEC-7.

### Screens (mock-up approved by the owner before they are built, per `docs/ux.md`)

- **Login (Đăng nhập):** phone field (`type=tel`, `autocomplete=username`), password field (`autocomplete=current-password`) with a
  "show password" checkbox, one button at the bottom, language switch. Error: one line above the form; the phone number stays filled in,
  the password is cleared. Redisplaying the phone number to the person who just typed it is allowed; it never goes into a log. Rate-limited: says to try again in N minutes.
  An empty phone or password field is refused before any password check or throttle: it shows its own message asking for both
  fields, records no attempt and reveals nothing about any account. A filled but malformed number is a normal failure (AC-3).
  The footer note presents the 30-day stay as a landlord benefit; Admin sessions are shorter (FR-11).
- **Home (Trang chính):** landlord name, `Chủ trọ` / `Landlord` badge, "nothing here yet" text, language switch, sign-out button.
- **Admin:** `Admin` badge; one row per landlord with name, masked phone (last 3 digits only), status in words with an icon, and an account
  code (last 6 characters of the landlord id) to tell similar names apart; per row: reset password, and disable or re-enable. One main
  action: create landlord. Language switch, sign out, and an empty-list text.
- **Admin confirmation:** says in plain words what will happen to whom (name, masked phone, code), the Admin password field with "show
  password", one button and a way back. Errors keep the page and clear only the password.
- **Admin result:** says it is done. After create or reset it shows the generated password once, large and grouped for reading aloud,
  says it won't be shown again and must be given to her privately, and links back to Admin.
- Admin screens get their own mock-up, approved before they are built.
- **Both screens:** follow `docs/ux.md` §1 on her iPad in both orientations and on a 360 px phone. Keep the main action at the
  end of the form on iPad and within thumb reach at the bottom on phones. The entire show-password label is tappable.
- Plain HTML forms with 303 redirects; no HTMX and no JavaScript beyond the show-password checkbox. HTMX is vendored by the first row
  that needs it.

### Routes

| Method + path | Request | Response | Errors |
|---|---|---|---|
| GET `/login` | – | Login page (signed in → 303 `/`) | – |
| POST `/login` | phone, password | 303 `/` + session cookie | 401 page with the generic message; 429 page when rate-limited |
| POST `/logout` | – | deletes the session row, clears the cookie, 303 `/login` | – |
| GET `/` | – | Home | not signed in → 303 `/login` |
| POST `/lang` | lang=vi\|en, back (local path only) | sets cookie (and `users.language` if signed in), 303 back | bad value → 400 |
| GET `/static/…` | – | embedded CSS | 404 |
| GET `/admin` | – | Admin list (audited as a list view) | landlord session → 404; signed out → 303 `/login` |
| GET `/admin/landlords/new` | – | create form: name, phone, Admin password, fresh request_id | as `/admin` |
| POST `/admin/landlords` | name, phone, admin_password, request_id | 200 result page with the generated password | wrong or missing Admin password → 401, nothing created; bad or existing phone → 422; rate-limited → 429; request_id already used → 409 "already done", no password |
| GET `/admin/landlords/{id}/{action}` | action = `reset-password`, `disable` or `enable` | confirmation page with a fresh request_id | unknown id, or action not valid for the current status → 404 |
| POST `/admin/landlords/{id}/{action}` | admin_password, request_id | 200 result page (with the password after a reset) | as POST `/admin/landlords`. After successful authentication and confirmation that the target exists, a previously successful request_id returns 409 before checking whether the action fits the account’s current status. The action is never applied twice, and the generated password is never shown again. Otherwise an unknown id, or an action that doesn't fit the current status → 404, nothing changes, a refusal entry |

- An Admin session on `/` → 303 `/admin`. Admin and landlord sessions share the cookie; the server looks the token up in `sessions`
  and `admin_sessions`. Every Admin page sends `Cache-Control: no-store`, and the generated password never appears in a URL or log.

- Cookie `__Host-session`: HttpOnly, Secure, SameSite=Lax, Path=/, Max-Age = session lifetime. (Browsers treat `http://localhost` as
  secure, so this works in development.)
- Pages for a signed-in user send `Cache-Control: no-store`, so Back after signing out doesn't show Home.
- All routes are wrapped in `http.CrossOriginProtection`. A session for a disabled user or an expired session counts as signed out.

### Owner command

`go run ./cmd/admin create-landlord` and `go run ./cmd/admin reset-password`. Name and phone number are asked for interactively, never
taken as arguments, so no personal data lands in shell history. The password is generated and printed once (DEC-6). Connects as `owner`.
`go run ./cmd/admin create-admin` creates the Admin user the same way and is refused when an Admin exists; `reset-password` targets a user by phone number, not a landlord, so it also
works for the Admin, who has no landlord membership. The command calls the same account functions as the web (DEC-9), so it follows the same status, session and audit rules,
with channel `cli` and no actor.

### Checking on an iPad and phone

Secure cookies don't work over `http://<LAN address>`. The PLAN picks an HTTPS method for both device checks (for example Caddy with a
local certificate). The cookie is never weakened by a setting that could be on in production.

## 4. Edge cases

| Category | Case here | Decision |
|---|---|---|
| Input | Phone typed as `+84 912 345 678`, `0912.345.678`, `84912345678` → normalized to `0912345678` | now |
| Input | Non-mobile or wrong-length number → same generic failure (login) / clear error (command) | now |
| Input | Password with Vietnamese accents typed on different phones (composed vs decomposed characters) | later, generated passwords use unaccented characters (DEC-8) |
| Duplicates & identity | Command given a phone number that already exists → refused, nothing created | now |
| Duplicates & identity | One user in two landlords' accounts (a staff member later) | later: v1 has one membership per user; login refuses more than one |
| Two people at once | Double tap on "Sign in" → two sessions, both valid; harmless | now (accept) |
| Two people at once | Reset while she is signed in on her iPad or phone → her next request goes to Login | now |
| Failure & retry | Database down → error page in her language, no stack trace, nothing logged with her phone | now |
| Permissions | Not signed in → every page but Login and static files redirects to Login | now |
| Permissions | Forged cross-site POST (`/logout`, `/lang`, `/login`) → 403 | now |
| Failure & retry | Many attempts at once for one number or one address → the limit still holds | now |
| Permissions | Admin disables an account and its sessions stop working, including a racing sign-in | now. Failed sign-ins never disable an account (DEC-4) |
| Permissions | A landlord opens an `/admin` address, or posts to one | now: 404, nothing changes |
| Permissions | Admin opens a landlord page (from row 2 on) | now: no landlord in the session → 404 |
| Duplicates & identity | Admin creates a landlord with a phone number that exists, the Admin's included | now: refused, nothing created |
| Duplicates & identity | Two landlords with the same name | now: told apart by masked phone and account code |
| Duplicates & identity | A second Admin | now: `create-admin` refuses; one Admin in row 1 |
| Two people at once | Admin double-taps confirm, or reloads the result page | now: one change, one success entry, then "already done" |
| Failure & retry | The audit entry can't be written | now: the change rolls back and no password is shown |
| Failure & retry | The password handover is lost | now: a new reset, confirmed again |
| Lifecycle | Admin leaves a confirmation page open past 30 idle minutes, then submits | now: sent to Login, nothing changes |
| Lifecycle | Admin forgets the Admin password | now: owner command `reset-password` |
| Lifecycle | Admin renames a landlord, changes a phone number or deletes an account | later: not in INTENT-01 |
| Lifecycle | A screen to read the account audit; how long entries are kept | later (DEC-12); keep every entry for now |
| Lifecycle | Sign out on a shared phone | now |
| Lifecycle | She changes her own password | later: out of scope in INTENT-01 |
| Money | – | n/a: no money in row 1 |
| Time / dates | Session expiry uses `timestamptz`; no business dates in row 1 | now |

## 5. Security

- Who may do what: a landlord user sees only Home for her own landlord. The Admin sees the landlord list (name, masked phone, status) and
  can create, reset, disable and re-enable landlord accounts, each confirmed with the Admin's password, but never reads a landlord's
  rooms, tenants, readings, bills or money. The owner command, which needs the `owner` database credentials, creates the Admin and
  recovers access. The web server never holds the `owner` credentials.
- What the database guarantees (DEC-9): a landlord session can't reach an account function or the audit; an Admin session can't read
  landlord-owned rows; account functions do only their one job. It does not protect against a fully taken-over web server, which could
  forge an Admin session; that is accepted for the family pilot together with Q-10's trust in the owner.
- Personal data: landlord and Admin names and phones in `landlords`/`users`; the Admin list shows only masked phones. `account_audit` holds
  ids and codes only. The generated password is shown once and never stored, logged or put in a URL.
- Passwords and keys: Password only as an Argon2id hash. `login_attempts` and `login_waits` hold keyed digests.
  No phone number, password, session token or address in logs or the attempt table. Error pages show no personal data, except that
  Login redisplays the phone number its own user just typed (§3). The session token is only in the cookie.
- Abuse: guessing the Admin password on a confirmation page (counted with sign-in failures, DEC-4), replaying a confirmation (DEC-13),
  a landlord crafting an Admin request (404; no account data or sessions change, only the refusal entry is added, DEC-9),
  guessing passwords (DEC-4 throttle), finding which numbers exist (one message, one hash per unthrottled attempt), stealing a session
  (HttpOnly, Secure, hash at rest, expiry, reset revokes even a racing sign-in, no-store pages), cross-site forms (`CrossOriginProtection`, SameSite), open redirect through
  `/lang` (local paths only), reading another landlord's rows (forced RLS, context only from the session, transaction-local setting).

## 6. Approved decisions

- [DEC-1] **Minimum password length.** Options: (a) 15 characters as NIST requires for a password used alone, owner-generated as an
  easy-to-type phrase of Vietnamese words without accents (DEC-8), which her phone's browser saves; (b) 8 characters plus a blocklist, easier but below NIST.
  Either way: up to 64 characters, no composition rules, refuse passwords containing the phone number or on a short embedded list of
  common passwords. **Decided (a).** Use 15–64 characters.
- [DEC-2] **Password hash.** Use Argon2id in `x/crypto` with **m=19456 KiB, t=2, p=1** (OWASP minimum).
  Store the parameters in each hash. Benchmark on the VPS in row 8 and raise the cost if it is fast there.
- [DEC-3] **How long she stays signed in.** Options: (a) 30 days from sign-in, no idle timeout (NIST AAL1 ceiling); (b) 30 days, renewed
  on each visit (she might never sign in again, above NIST); (c) 7 days. **Decided (a).** 30 days from sign-in with no idle timeout.
- [DEC-4] **Throttle numbers.** *Revised and approved by the owner on 2026-12-22: the earlier 100-failure lock let anyone who
  knows her number lock her out and end her signed-in session.*
  Per client address: 50 failures in 15 minutes → wait until the oldest is 15 minutes old.
  Per phone number, **registered or not**, keyed by its HMAC digest in `login_waits`: every 5th consecutive failure sets `locked_until`
  to the time of that failure plus a wait that doubles: 15 minutes, 30, 1 hour, 2, 4, 8, 16, then at most 24 hours. Unknown numbers get
  exactly the same waits, so the responses never reveal which numbers have an account.
  A request over any limit gets 429 without checking the password, is not recorded, and does not extend any wait.
  The correct password (after the wait) or an owner reset deletes the number's `login_waits` row.
  Failed attempts never end an existing session and never set `disabled_at`; only an Admin action does.
  A failed Admin confirmation counts like a failed sign-in for the Admin's own number and the client address.
  The waits are stored in PostgreSQL, so a restart keeps them.
  **Departure from NIST:** SP 800-63B-4 requires disabling the password after at most 100 consecutive failures (the user then needs a
  reset). We don't, because the login identifier is a phone number her tenants and neighbours know, and a reset needs the owner. With the
  24-hour cap a guesser gets about 5 tries a day against a generated 15-character passphrase (DEC-1, DEC-6). Growing waits follow
  [OWASP Authentication](https://cheatsheetseries.owasp.org/cheatsheets/Authentication_Cheat_Sheet.html).
- [DEC-5] **Which phone numbers are accepted.** Accept Vietnamese mobile numbers only (`0[35789]` + 8 digits after normalizing).
- [DEC-6] **Owner command password input.** Options: (a) generate a word phrase and print it once for the owner to give her;
  (b) owner types it, hidden. **Decided (a).** Generate and print the passphrase once for both creation and reset.
- [DEC-7] **`activity_log` timing.** Create the log in the first roadmap row that writes money. Row 1 makes no money changes.
- [DEC-8] **Accented passwords.** Phones can type the same Vietnamese letter as one character or as letter + accent, so an accented
  password can fail on another phone. Options: (a) generated passwords use unaccented letters, digits and hyphens, and no normalization
  until people choose their own passwords; (b) approve `golang.org/x/text` (Go team, like `x/crypto`) and NFC-normalize every password.
  **Decided (a).** Generate unaccented passwords without adding a normalization dependency.

### Approved in revision 2 (2026-12-23)

- [DEC-9] **How web Admin changes accounts without the `owner` credentials.** Options: (a) narrow SECURITY DEFINER functions, one per
  action plus the list, owned by a new no-login `accounts` role that has only the grants they need, with `search_path` fixed and
  `pg_temp` last, EXECUTE revoked from PUBLIC and granted to `app` for the web ones. Each web function checks the Admin session token
  hash itself (live, not idle, Admin, enabled) and writes the audit entry; the command calls the same inner functions as `owner`.
  `roles.sh` creates `accounts` and grants it to `owner` `WITH INHERIT FALSE, SET TRUE`, so migrations can hand the functions over
  (`ALTER FUNCTION … OWNER TO` needs `SET ROLE` to the new owner, and `accounts` needs CREATE on the functions' schema) while `owner`
  never picks up `accounts`' policies; `owner` gets EXECUTE on the inner functions the command calls, and `app` gets none of them;
  `landlords` gets one policy `TO accounts`. (b) A second database login used only by Admin pages: simpler SQL, but the server holds two credentials and a bug in any
  route can use either. (c) Widen `app`'s grants on `users`, `memberships` and `landlords`: least work, but every landlord route
  could then change accounts. **Decided (a).**
- [DEC-10] **Where the Admin lives.** Options: (a) `users.is_admin` with no membership and a separate `admin_sessions` table, one Login
  page, one throttle, phone numbers unique across both roles, and a partial unique index so the database allows one Admin; (b) a separate `admins` table with its own phone and password, which needs a
  second lookup on Login and can't stop a number being both. **Decided (a).**
- [DEC-11] **Admin overall session limit** (30 idle minutes is decided). A password-only Admin is AAL1, not AAL2 (which needs two
  factors); the AAL2 figures are borrowed only as stricter limits, not as a compliance claim. Options: (a) 12 hours from sign-in; (b) 24
  hours, the NIST AAL2 ceiling. Re-entering the password for an action restarts the idle timer, not the overall limit. **Decided (a).**
- [DEC-12] **Reading the account audit.** Options: (a) no screen in row 1: the owner reads it with SQL as `owner`, using a query in
  `AGENTS.md`; (b) `cmd/admin audit` prints the latest entries; (c) an Admin screen. **Decided (a)**, with a screen later if needed.
- [DEC-13] **Repeated submissions.** Options: (a) each form gets a fresh random request_id; a success is unique per request_id, and a
  repeat changes nothing, shows "already done" and no password; (b) only disable the button with script after the first tap, which
  doesn't cover reloads or slow networks. **Decided (a).**

## 7. Acceptance

- [AC-1] A landlord created with the command signs in at `/login` on her iPad and a 360 px phone with her phone number and password and sees Home with
  her landlord name, in Vietnamese. Check portrait and landscape on iPad, including enlarged text and an open keyboard. — proves FR-1, FR-7
- [AC-2] After closing and reopening the browser she is still on Home; after DEC-3's lifetime (clock moved in a test) or after signing out,
  `/` redirects to `/login` and the old cookie no longer works. After signing out, Back does not show Home. — proves FR-2, §4 lifecycle
- [AC-3] Wrong password, unknown number, malformed number and a disabled account (`disabled_at` set in the test) all return the same page
  and message, and a disabled user's existing session redirects to `/login`. — proves FR-3, §4 input
- [AC-4] Throttle: after 5 failures for one number the right password returns 429, and works once the 15 minutes have passed; the 51st
  failure from one address across different numbers returns 429; 20 simultaneous wrong attempts for one number give exactly 5 password
  checks and 15 responses of 429, and start one 15-minute wait; two connections from one IP with different ports share one address limit;
  a forged `X-Forwarded-For` from a non-proxy address is ignored. Waits grow 15 min → 30 → … → 24 h cap; refused attempts during a wait
  don't extend it; a restart keeps it; her signed-in session keeps working throughout; the correct password after the wait, or an owner
  reset, clears it. An unknown number gets the same sequence of responses as a registered one. — proves FR-3, DEC-4, §4 failure
- [AC-5] `reset-password` makes her current session redirect to `/login`; the old password fails and the new one works. A sign-in that
  verified the old password and a reset run at the same time (forced order in a test) leave no session that works. Running
  `create-landlord` with an existing phone creates nothing. Resetting a disabled user leaves `disabled_at` as it was, and the new
  password still can't sign in. — proves FR-4, §4 duplicates and two people at once
- [AC-6] Isolation: signed in as landlord A, Home never shows B's name; with `app.landlord_id` unset the `app` role sees no `landlords`
  rows; on one pooled connection, A then B (after a commit and after a rollback) sees only B. The schema test finds a forced policy on every
  table with `landlord_id` and on `landlords`, outside the named exceptions (FR-6). For each login table, the `app` role can do exactly
  the grants in §3 and nothing more; it cannot change another user's `language`. — proves FR-5, FR-6
- [AC-7] A cross-site POST to `/login`, `/logout` and `/lang` gets 403; `/lang` with `back=https://evil.example` redirects to `/`. —
  proves §5 abuse, §4 permissions
- [AC-8] After failed logins and a reset, a search of the server log and of every text column in the database finds no raw phone number,
  password or session token outside `users.phone`. The same holds after Admin creates, resets, disables and re-enables accounts,
  including `account_audit`. — proves §5 personal data
- [AC-9] The language switch changes every visible text on Login and Home to English and back; an English choice made before signing in
  is kept after sign-in and in a new browser session; the missing-translation test fails when one key is removed from either language. —
  proves FR-7
- [AC-10] With the database stopped, Login shows an error page in her language with no stack trace, and the log has no phone number. —
  proves §4 failure
- [AC-11] On a fresh clone with only Go and Docker, the commands in `AGENTS.md` start the app and run all checks green. — proves FR-8
- [AC-12] An Admin made with `create-admin` signs in at `/login` and sees Admin with the `Admin` badge and every landlord's name,
  masked phone (no full number anywhere in the page), status and code; a landlord signs in and sees Home with `Chủ trọ`. A second
  `create-admin` creates nothing, also when two run at once. Checked on iPad and phone in both languages. — proves FR-9, FR-13
- [AC-13] Role separation: a landlord session gets 404 on GET and POST of every `/admin` route and nothing changes. An Admin session on
  `/` gets 303 `/admin`, and its transaction sees no `landlords` rows through the `app` role. Calling each web account function as
  `app` with no token, a landlord's token, an expired or an idle-expired Admin token fails and changes no account data or sessions
  (it may add the refusal entry of AC-18). `app` can't read or write
  `account_audit`, or call the inner functions. — proves FR-5, FR-6, FR-11, DEC-9
- [AC-14] Create: a missing or wrong Admin password gives 401 and creates no landlord, user or membership, and the page has no
  password. With the right one: 200, `no-store`, the password shown once, and she signs in with it. The same request_id again gives
  409 and still one landlord. An existing phone creates nothing. A second create without re-entering the password is refused. —
  proves FR-10, DEC-13
- [AC-15] Reset, disable, enable: a missing or wrong Admin password leaves the account and its sessions unchanged. Reset ends her sessions,
  the old password fails, the new one works, and `disabled_at` is unchanged. Disable ends her sessions, including a sign-in racing it
  (forced order), and a sign-in that started before a disable stays without a session when the account is re-enabled before it
  finishes. Re-enable lets her sign in again, but the old cookie still fails. Straight after one confirmed action, another action
  without the password, on the same or another landlord, is refused. No route can target the Admin user. — proves FR-10, §4
- [AC-16] Admin session (time moved in the database, whose clock decides Admin expiry): an action after 29 idle minutes works and restarts the idle timer; after 30 more idle minutes
  the next request goes to `/login` and nothing changes; at DEC-11's limit it ends however active it is. A landlord session survives the
  same idle time. Requests for static files and `/lang` during the idle time don't extend it. — proves FR-11, DEC-11
- [AC-17] Five failed confirmations start the DEC-4 wait for the Admin's number: confirmations and Admin sign-in get 429 until it passes,
  the Admin's existing session keeps working, and the landlord's `login_waits` row and sign-in are untouched. — proves FR-11, DEC-4
- [AC-18] Audit: each list view, success, refusal and failure, from the web and the command, leaves one entry with the FR-12 fields; a
  repeated submission leaves one success entry. With the audit write forced to fail, the change rolls back, no password is shown and the
  old password still works; refusals written before it remain. A landlord or signed-out request to `/admin` leaves a refusal with no
  actor. `accounts` can do exactly its §3 grants and nothing more. No entry holds a name, phone, address, password, hash or token. —
  proves FR-12

## 8. Trace check

- [x] every FR points to an OUT · every AC proves an FR, a "now" edge case, or a DEC
- [x] every "now" edge case has an AC, except the double tap on "Sign in" (two valid sessions, accepted as harmless, no AC)
- [x] The owner approved DEC-1 through DEC-8 on 2026-12-22.
- [x] FR-9 to FR-13 point to OUT-1, OUT-2 and OUT-5; AC-12 to AC-18 prove them and the new "now" edge cases.
- [x] The owner approved DEC-9 to DEC-13 on 2026-12-23.
