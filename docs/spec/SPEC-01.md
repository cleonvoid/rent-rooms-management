# SPEC-01: Foundation and login

Status: Approved
Approved by the owner on 2026-12-22, including the edge cases in §4 and DEC-1 through DEC-8.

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
- Vietnamese mobile numbers ([Wikipedia](https://en.wikipedia.org/wiki/Telephone_numbers_in_Vietnam), secondary source): 10 digits
  starting with 0; mobile prefixes 03, 05, 07, 08, 09; +84 replaces the leading 0.

## 2. Requirements

- [FR-1] A landlord signs in with phone number and password and lands on Home, which shows her landlord name. → OUT-1
- [FR-2] She stays signed in on her phone until the session expires (DEC-3), she signs out, or the owner resets her password. → OUT-1
- [FR-3] Sign-in fails with one message for every failure cause (unknown number, wrong password, disabled account), and repeated failures are
  slowed by phone number and by client address (DEC-4). Recording and counting attempts is serialized per key, so concurrent attempts
  can't exceed a limit. → OUT-1, OUT-2
- [FR-4] The app owner creates a landlord with its first user, and resets a user's password, with an owner-only command that needs the
  database owner role. A reset ends all that user's sessions, including one created by a sign-in that checked the old password while the
  reset ran: a session is only stored if the user's password hash is still the one just verified, checked with the user row locked in the
  same transaction, and a reset changes the hash and deletes the sessions in one transaction. → OUT-1
- [FR-5] Every request runs as the `app` database role, in a transaction whose landlord comes only from the session. Every landlord-owned
  table has forced RLS and composite foreign keys, as in `docs/database.md` §1. → OUT-2
- [FR-6] A test helper makes the "landlord A uses landlord B's id → 404, B unchanged" check one call. A schema test fails when a table with
  `landlord_id` (or `landlords` itself) lacks a forced policy, except the named login tables `users`, `memberships`, `sessions`,
  `login_attempts`, `login_waits`; each exception has its own permission test (§3 grants). A test runs landlord A then B on the same pooled connection,
  after a commit and after a rollback, and B sees only B. → OUT-2
- [FR-7] Every page opens in Vietnamese, has a switch to English, and remembers the choice (before login: a cookie; after login:
  `users.language`). The latest explicit choice wins: a switch made on Login before signing in is saved to `users.language` at
  sign-in; with no such choice, `users.language` applies. No user-visible text is in code or templates; a test fails when a key is missing in either language. → OUT-3
- [FR-8] `AGENTS.md` names the commands to start the database and the app, run migrations, create a test landlord, and run all checks
  (tests against real PostgreSQL, `go vet`, `gofmt`). They work from a fresh checkout with only Go and Docker installed. → OUT-4

## 3. Design

### Data (migration 1)

| Table | Columns | Notes |
|---|---|---|
| `landlords` | id uuid (uuidv7), name text not null, created_at | RLS forced: `id = app.landlord_id`. Lets Home prove isolation end to end |
| `users` | id, phone text unique (normalized `0XXXXXXXXX`), password_hash text, language `vi`/`en` default `vi`, disabled_at (set only by the owner command), created_at | Login exception (grants below) |
| `memberships` | user_id, landlord_id, role check `= 'owner'`, PK (user_id, landlord_id) | Login exception. v1: exactly one per user |
| `sessions` | token_hash bytea PK (SHA-256 of 32 random bytes), user_id, landlord_id, created_at, expires_at; FK (user_id, landlord_id) → memberships | Login exception. Only the hash is stored |
| `login_attempts` | address_key bytea, at | Login exception. Address limit. Rows older than the window are deleted on write |
| `login_waits` | phone_key bytea PK, failures int, locked_until timestamptz | Login exception. Growing waits per number, registered or not (DEC-4) |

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
- Password hash: Argon2id in the PHC string format (`$argon2id$v=19$m=…,t=…,p=…$salt$hash`), parameters per DEC-2, 16-byte random salt.
- The owner command connects as `owner`, the table owner; RLS on `users` is not forced, so it can create users and reset passwords.
  `landlords` has forced RLS, which binds its owner too: the command first takes a new id from `uuidv7()`, sets `app.landlord_id` to it
  in the same transaction, then inserts the landlord, user and membership together.
- Client address: the IP from `RemoteAddr` with the port removed (IPv6 counted by its /64 prefix), except that a request arriving from the configured proxy address (Caddy, row 8) uses the last
  `X-Forwarded-For` entry, which Caddy appends. A header from anywhere else is ignored.
- An unknown phone number still runs one hash, so timing doesn't reveal which numbers exist.
- `activity_log` is not created here: see DEC-7.

### Screens (mock-up approved by the owner before they are built, per `docs/ux.md`)

- **Login (Đăng nhập):** phone field (`type=tel`, `autocomplete=username`), password field (`autocomplete=current-password`) with a
  "show password" checkbox, one button at the bottom, language switch. Error: one line above the form; the phone number stays filled in,
  the password is cleared. Redisplaying the phone number to the person who just typed it is allowed; it never goes into a log. Rate-limited: says to try again in N minutes. 360 px, 18 px text, 48 px targets (`docs/ux.md` §1).
- **Home (Trang chính):** landlord name, "nothing here yet" text, language switch, sign-out button.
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

- Cookie `__Host-session`: HttpOnly, Secure, SameSite=Lax, Path=/, Max-Age = session lifetime. (Browsers treat `http://localhost` as
  secure, so this works in development.)
- Pages for a signed-in user send `Cache-Control: no-store`, so Back after signing out doesn't show Home.
- All routes are wrapped in `http.CrossOriginProtection`. A session for a disabled user or an expired session counts as signed out.

### Owner command

`go run ./cmd/admin create-landlord` and `go run ./cmd/admin reset-password`. Name and phone number are asked for interactively, never
taken as arguments, so no personal data lands in shell history. The password is generated and printed once (DEC-6). Connects as `owner`.

### Checking on a real phone

Secure cookies don't work over `http://<LAN address>`. The PLAN picks an HTTPS method for the real-phone check (for example Caddy with a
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
| Two people at once | Reset while she is signed in on her phone → her next request goes to Login | now |
| Failure & retry | Database down → error page in her language, no stack trace, nothing logged with her phone | now |
| Permissions | Not signed in → every page but Login and static files redirects to Login | now |
| Permissions | Forged cross-site POST (`/logout`, `/lang`, `/login`) → 403 | now |
| Failure & retry | Many attempts at once for one number or one address → the limit still holds | now |
| Permissions | Owner disables an account manually and its sessions stop working | later, the command waits until a second landlord joins. Failed sign-ins never disable an account (DEC-4) |
| Lifecycle | Sign out on a shared phone | now |
| Lifecycle | She changes her own password | later: out of scope in INTENT-01 |
| Money | – | n/a: no money in row 1 |
| Time / dates | Session expiry uses `timestamptz`; no business dates in row 1 | now |

## 5. Security

- Who may do what: a landlord user sees only Home for her own landlord. Only someone with the `owner` database credentials can create
  accounts or reset passwords. The web app has no admin page.
- Personal data: landlord name and phone in `landlords`/`users`. Password only as an Argon2id hash. `login_attempts` and `login_waits` hold keyed digests.
  No phone number, password, session token or address in logs or the attempt table. Error pages show no personal data, except that
  Login redisplays the phone number its own user just typed (§3). The session token is only in the cookie.
- Abuse: guessing passwords (DEC-4 throttle), finding which numbers exist (one message, one hash per unthrottled attempt), stealing a session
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
  Failed attempts never end an existing session and never set `disabled_at`; only the owner command does.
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

## 7. Acceptance

- [AC-1] A landlord created with the command signs in at `/login` on a 360 px phone with her phone number and password and sees Home with
  her landlord name, in Vietnamese. — proves FR-1, FR-7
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
  `create-landlord` with an existing phone creates nothing. — proves FR-4, §4 duplicates and two people at once
- [AC-6] Isolation: signed in as landlord A, Home never shows B's name; with `app.landlord_id` unset the `app` role sees no `landlords`
  rows; on one pooled connection, A then B (after a commit and after a rollback) sees only B. The schema test finds a forced policy on every
  table with `landlord_id` and on `landlords`, outside the five named login tables. For each login table, the `app` role can do exactly
  the grants in §3 and nothing more; it cannot change another user's `language`. — proves FR-5, FR-6
- [AC-7] A cross-site POST to `/login`, `/logout` and `/lang` gets 403; `/lang` with `back=https://evil.example` redirects to `/`. —
  proves §5 abuse, §4 permissions
- [AC-8] After failed logins and a reset, a search of the server log and of every text column in the database finds no raw phone number,
  password or session token outside `users.phone`. — proves §5 personal data
- [AC-9] The language switch changes every visible text on Login and Home to English and back; an English choice made before signing in
  is kept after sign-in and in a new browser session; the missing-translation test fails when one key is removed from either language. —
  proves FR-7
- [AC-10] With the database stopped, Login shows an error page in her language with no stack trace, and the log has no phone number. —
  proves §4 failure
- [AC-11] On a fresh clone with only Go and Docker, the commands in `AGENTS.md` start the app and run all checks green. — proves FR-8

## 8. Trace check

- [x] every FR points to an OUT · every AC proves an FR, a "now" edge case, or a DEC
- [x] every "now" edge case has an AC, except the double tap on "Sign in" (two valid sessions, accepted as harmless, no AC)
- [x] The owner approved DEC-1 through DEC-8 on 2026-12-22.
