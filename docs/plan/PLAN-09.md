# PLAN-09: Bill page, VietQR, sharing

Status: Done 2026-12-25 — PROOF approved; AC-2 (real VietQR sample) and human checks 1–3 still to do
Spec: docs/spec/SPEC-09.md (approved 2026-12-25, revision 2)
Approved by the owner on 2026-12-25 (revision 2, after two reviews): §0 the owner policy for the token lookup.
Branch: `feat/09-bill-page`

## 0. Decisions this PLAN asks you to approve

- **SPEC-09 revision 2** (its §8 lists C1–C6): the payment section comes before the lines, the activity log holds no account number
  or holder name, `banks` is keyed by code with only the transfer-capable entries (50 of 78), field errors answer 422, `bill_links`
  has a request id and an insert trigger, and the acceptance checks were widened.
- **Who runs the token lookup.** Migrations can't create roles (`owner` is NOCREATEROLE; roles live in `db/init/roles.sh`). The
  lookup `bill_link_target(token text)` is `SECURITY DEFINER`, owned by `owner`, `SET search_path = public, pg_temp`, with
  `REVOKE EXECUTE … FROM PUBLIC; GRANT EXECUTE … TO app`. One policy, `bill_links_lookup FOR SELECT TO owner USING (true)`, on
  `bill_links` only. It returns (landlord_id, bill_id) for an unrevoked token and nothing else; `app` gets no new right on any table.
  - **The trade-off:** `owner` can then read every landlord's tokens directly. Forced RLS otherwise binds `owner` too. `owner` is
    already the operator: it runs migrations, and a token opens nothing beyond what the public page shows.
  - **The alternative:** a NOLOGIN role in `roles.sh` would keep `owner` out, but every database has to re-run `roles.sh` first.
  - **Recommended:** the `owner` policy. The trade-off goes into `database.md` §1.

## 1. Acceptance tests: written first, seen failing

Written in C-09-001 against the current code plus compiling skeletons, as C-07-001 did:
- A new package `internal/vietqr` (`Payload`, `Message`, `SVG`) whose functions return "not implemented".
- A new package `internal/links` (`Create`, `Revoke`, `Resolve`) whose functions return "not implemented".
- `web.Config.PublicURL` is added, so the HTTP fixture compiles. It is set in `acceptance/helpers_test.go` and in the opts of the
  HTTP tests.

The routes don't exist yet (404), and `bill_links`, `banks` and the bank columns don't exist yet (`42P01` or `42703`). Every test
fails for one of those reasons and no other. Each test function belongs to exactly one card.

- **Fixtures:** row 6's `seedBill` and `issueOnPage`, and row 7's payment helpers. Bank details use an invented account number.
  The races commit on a fresh `env.NewLandlord(t)`, as row 7's do.
- **`TestMigration12`** on `testdb.Throwaway`. On 12, a building with bank details and no link → Down refused. Then a link on
  another landlord's bill, with no bank details → Down refused. Then a fresh database with neither → Down passes, and migration 4's
  `log_change()` is back. Each case runs as `owner` under forced RLS, set to the right landlord.
- **AC-2's golden payload** waits for DEC-4's screenshot. Until it comes, the test runs `t.Skip("DEC-4: no real VietQR sample
  yet")` and is listed as **open** at PROOF.

Seen failing on 2026-12-25 (C-09-001): all 26 new tests fail, each for one of the expected reasons, and `TestPayloadGolden`
skips (DEC-4):
- 4 because the schema is missing (`42703` for `bank_code`, `42P01` for `bill_links`).
- 4 on `links: not implemented` and 3 on `vietqr: not implemented` (or an empty message).
- 13 because a route is 404 or page text is missing.
- `TestServerConfig` because `run()` fails on listening, not on `PUBLIC_URL`.

The rest of the suite passes: `go test -skip <the list> ./...` gives acceptance 38.3 s, internal/auth ok and internal/web ok.

| AC | Test (card that turns it green) | Fails now? |
|---|---|---|
| AC-1 | `TestPayload`, `TestSVG` (004: TLV layout and CRC of a fixed input, amount digits, 4 uppercase hex; a stable inline SVG) · `TestPublicBill` (006: the page holds exactly `vietqr.SVG(expected payload)` plus room, month, left, bank details) | [x] |
| AC-2 | `TestPayloadGolden` (004: skipped until DEC-4's sample) | [x] |
| AC-3 | `TestCreateLinkOnce` (005, commit: twice; twice concurrently from two sessions; a retry of the same request id after a revoke → the revoked link, no new row) | [x] |
| AC-4 | `TestRevokeLink` (005: revoked → not resolved; again → no-op; new token after; revoke racing create → at most one live link) · `TestNotAvailable` (006: revoked, made-up, malformed and voided tokens → 404, identical bodies) | [x] |
| AC-5 | `TestVoidedBillLink` (005: voided → `Resolve` finds no live bill; reissued bill has no link; a void racing a Create, both orders, never leaves a live link on a voided bill) · `TestNotAvailable` (006, above) | [x] |
| AC-6 | `TestPublicBillChanges` (006: partial payment, adjustment, changed bank details, paid → no QR, no bank section) | [x] |
| AC-7 | `TestPublicBillOlder` (006) | [x] |
| AC-8 | `TestPublicBillNoBank` (006) | [x] |
| AC-9 | `TestMessage` (004: accents, đ, symbols, a 40-character room) | [x] |
| AC-10 | `TestPublicBillNoPersonalData` (006: none of the fixture's names, phones, ID numbers, the landlord's phone, the address; no other host) | [x] |
| AC-11 | `TestPublicBillHeaders` (006: found, not found, 503 with the database down (`dbdown_test.go`'s way), the language switch's redirect) | [x] |
| AC-12 | `TestPublicBillAnyViewer` (006: the landlord, another landlord with English saved, an Admin, signed out → the same body for the same cookie; the Admin's `last_seen_at` unchanged) | [x] |
| AC-13 | `TestLinkLookup` (002: `app` reads no other landlord's row; two columns; EXECUTE only for `app`; search path set) · `TestLinksIsolation` (006: B's ids on the three POST routes → 404, nothing changed) · `TestLinksNeedLandlord` (006: signed out, Admin, cross-site) · `TestNoContextNoRows`, `TestLoginTableGrants`, `TestSettingsGrants` (existing, updated in 002) | [x] |
| AC-14 | `TestLinksLog` (002: no token, account number or holder in `activity_log`; a bank change says which fields changed) · `TestLinksNoPersonalData` (006: server log after the HTTP flows) | [x] |
| AC-15 | `TestBankDetails` (002: all three or none, 20 digits and an unknown bank code refused) · `TestBankForm` (006: 422 field errors with typed values kept, spaces and dashes removed) | [x] |
| AC-16 | `acceptance/i18n_test.go` (existing) | [x] |
| AC-17 | `TestClosedContractLink` (005: paper-settled → an existing link resolves and can be revoked, a new one is refused) | [x] |
| AC-18 | `TestPublicURL` (006: empty → no Create button; trailing slash; forged `Host`) · `TestServerConfig` (006, in `cmd/server`: `PUBLIC_URL=foo` refused) | [x] |
| Human | §6 below | n/a: by a person |

## 2. Files that change

| File | New / Modify | Why |
|---|---|---|
| `acceptance/links_test.go`, `links_web_test.go`, `internal/vietqr/vietqr_test.go`, `cmd/server/main_test.go` | New (001) | AC-1 to AC-18 |
| `acceptance/helpers_test.go` | Modify (001) | `PublicURL` in the HTTP fixture |
| `acceptance/isolation_test.go`, `rules_test.go` | Modify (002) | `bill_links` and `banks` in the grant and no-context tests; `TestSettingsGrants` with the bank columns |
| `internal/db/migrations/00012_bill_links.sql` | New (002) | `banks` (the 50 transfer-capable vietqr.io entries, fetched 2026-12-25); bank columns on `buildings`; `bill_links` with the insert trigger, the revoke-only trigger and the request id; `log_change()` stripping `token`, `bank_account` and `bank_holder` and recording which changed; the lookup function and its one policy; grants. Down refused while links or bank details exist; it restores migration 4's `log_change()` |
| `docs/mockups/bill-public.html`, `docs/mockups/app.css` | New, Modify (003) | public page, share card, bank card |
| `internal/vietqr/` | New: skeleton (001), body (004) | payload, CRC, message, SVG |
| `go.mod`, `go.sum` | Modify (004) | `rsc.io/qr` v0.2.0 (DEC-2) |
| `internal/links/` | New: skeleton (001), body (005) | create once, revoke, resolve |
| `internal/db/db.go` | Modify (006) | a read-only REPEATABLE READ variant of `InTx` for the public page |
| `internal/web/links.go`, `templates/bill_public.html`, `templates/not_available.html`, `static/share.js` | New (006) | routes of SPEC-09 §3 |
| `internal/web/web.go`, `session.go`, `settings.go`, `bills.go`, `templates/building.html`, `bill.html`, `messages/vi.json`, `en.json`, `static/app.css` | Modify (006) | routes; `/b/` headers; `POST /lang`'s headers when `back` is a `/b/` page; bank card; share card; `loadBill` split so the public page loads by bill id without `repName`; texts; styles |
| `cmd/server/main.go`, `server.env.example` | Modify (006) | `PUBLIC_URL` |
| `docs/database.md`, `docs/ux.md` | Modify (002, 006) | new tables, the lookup trade-off, the public page as built |
| `docs/roadmap/ROADMAP-01.md`, `AGENTS.md` | Modify (PROOF) | row 9 status |

One new dependency: `rsc.io/qr` (approved, DEC-2). No HTMX.

## 3. Cards

| Card | Job | Serves | Depends on | Model | Stops |
|---|---|---|---|---|---|
| C-09-001 | Acceptance tests on compiling skeletons, seen failing for the right reason | AC-1 … AC-18 | | strongest | no: tests and signatures |
| C-09-002 | Migration 12 with its test; grants, isolation and settings-grant tests; `database.md` | AC-13, AC-14, AC-15, FR-1, FR-3, FR-5, FR-7, FR-19 | 001 | strongest | **yes**: migration and access |
| C-09-003 | Mock-up with invented data: public page (unpaid, partly paid, paid, no bank, older debt), share card (no link, link, no `PUBLIC_URL`), bank card; 360 px, iPad portrait and landscape, vi and en | FR-2, FR-4, FR-8 … FR-10, FR-17 | | strongest (page to match) | **yes**: you review it, together with 002 |
| C-09-004 | `internal/vietqr`: payload, CRC, message, SVG with `rsc.io/qr` | AC-1, AC-2, AC-9, FR-9, FR-11, FR-13 | 001 | strongest (money amount and bank details in the QR) | **yes**: money |
| C-09-005 | `internal/links`: create once (contract row locked first, per PLAN-06 §4, then the live-bill and open-contract checks), revoke, resolve to a live bill; closed contracts | AC-3, AC-4, AC-5, AC-17, FR-3, FR-5, FR-6, FR-7 | 002 | strongest | **yes**: access and concurrency |
| C-09-006 | Routes and pages: bank card, share card, public page and its headers, `PUBLIC_URL`, `POST /lang` headers, texts, CSS, `share.js`; page review rounds against the approved mock-up | AC-1, AC-4 … AC-8, AC-10 … AC-16, AC-18, FR-1, FR-2, FR-4, FR-8 … FR-18 | 003, 004, 005 | strongest (access, page to match) | **yes**: access and a page to review |

Order: 001 → 002 and 003 (reviewed together) → 004 → 005 → 006, each stopping before its commit → PROOF. 004 runs while you look at
002 and 003.

Rough time: 6–9 hours of agent time, plus waits at five stops.

## 4. Risks

- **The payload is unverified** until DEC-4's sample and two real scans. A wrong layout means a QR that bank apps refuse or read
  wrongly. The CRC and TLV code is small and tested on its own; the golden test and the human scans close it. Until then AC-2 is
  open.
- **The lookup bypasses the landlord policy.** It is the only such path for landlord data. It returns two columns. A token that isn't
  43 base64url characters is refused in Go, before any query. Tested directly (AC-13).
- **One consistent read.** The public handler runs in one read-only REPEATABLE READ transaction:
  1. Resolve the token.
  2. Set `app.landlord_id` to the result, never to a session's.
  3. Check again that the link is unrevoked and the bill live.
  4. Load the bill and the account.

  A concurrent revoke, void or payment shows either fully before or fully after. `TestPublicBillAnyViewer` opens B's link in A's
  session.
- **Create versus void and settle.** `Create` locks the contract row first, the order every money path uses (PLAN-06 §4). It then
  checks the bill is live and the contract open, and the insert trigger checks the same, so a void can't slip in between. The races
  run in both orders, and a deadlock fails the test.
- **A template leak.** The public fields are chosen by a template (DEC-1). `TestPublicBillNoPersonalData` searches the HTML for every
  personal value in the fixture.
- **The bank list is third-party data,** snapshotted with its fetch date. A wrong BIN shows as a failed scan in the human check.
  Updating it later is a new migration.
- **`log_change()` changes for every table.** It strips three keys, which no other logged table has. Existing log tests run in 002.
  Down restores migration 4's body.
- Rule conflicts: none, after §0.

## 5. Trace check

- [x] every FR has an AC (FR-4 and FR-17 → human checks and the mock-up; FR-14 → AC-12; FR-18 → AC-6) · every AC has a row in §1 · each
  test belongs to one card · every "now" edge case has an AC (input → AC-9, AC-15; duplicates and two at once → AC-3, AC-4, AC-5;
  lifecycle → AC-5, AC-6, AC-8, AC-17; money → AC-6, AC-7; permissions → AC-12, AC-13; failure → AC-11)

## 6. PROOF log (step 5)

Run on 2026-12-25 on `1a305d9` (no code changed since).

- Page review: done in C-09-006, two subagent rounds at 360 px against the C-09-003 mock-up, 12 states × 2 languages; fixes and what
  is left are in its card. Captures in `/tmp/shots09` (not committed).
- Checks:
  - `go vet ./...` and `gofmt -l .` → no output.
  - `go test -shuffle=on -count=1 ./...` → `ok` for acceptance (43.6 s), cmd/server, internal/auth, internal/vietqr and
    internal/web.
  - `go test -race -shuffle=on -count=1 ./...` → `ok` (acceptance 200.6 s), the same packages; exit 0.
  - Development database already on migration 12 (done in C-09-002).
- Real calls (development server with `PUBLIC_URL=http://localhost:8093`, real clock 25/12/2026; two new landlords made with
  `cmd/admin create-landlord`, invented names and numbers; landlord A's house seeded as owner with row 7's PROOF script; Q1's
  December bill, 2.030.000 đ, issued through `POST /bills/issue`):
  - Bill page `data-share="none"` → Create link 303 to `#share`; the same request again 303; a new tap 303; one live row; the
    link is `http://localhost:8093/b/` + 43 characters.
  - Signed out, no bank details: 200 with the three headers, `unpaid`, `data-left="2030000"`, `data-no-bank`, no `<svg`.
  - Bank form: 20 digits → 422 `invalid_input`; `0123 456-789` → 303; the page then shows `data-bank-account="0123456789"`,
    `data-transfer-message="Q1 T12 2026"` and one `<svg`.
  - A 530.000 cash payment through the payment page → 303; the public page shows `partly`, `data-left="1500000"`, a QR. (Two
    earlier scripted attempts got 409 `request_reused`, the web's text for a request id it can't use; the same call with the
    page's own id then passed, and a resend replayed as 303. Not explained; it was my script, not reproduced since.)
  - The same bytes for landlord B's session as signed out.
  - Revoke → 303, again → 303; the old link 404 with the same body as a made-up token; Create again → a new token.
  - Void → 303; the link 404 with the same body; the bill page has no share card; Create on it → 409.
- Attack (access and personal data):
  - Landlord B's session on A's `POST /bills/{id}/link`, `/link/revoke` and `POST /buildings/{id}/bank` → 404 each.
  - Signed out `POST /bills/{id}/link` → 303 `/login`; cross-site revoke with A's session → 403. Admin → 404
    (`TestLinksNeedLandlord`).
  - `/b/abc`, a 42-character token, `/b/`, a 44-character token, a made-up one → 404, one body. `POST /b/{token}` → 404.
  - The public HTML holds none of the representative's name, the landlord's name or phone, and nothing from another host.
  - `activity_log` for A: 3 `bill_links` rows and 1 bank change, `private_changed` set; no token, account number or holder in
    any row. Server log: no token, account, holder, name or phone.
- ACs: AC-1, AC-3 … AC-18 pass (the tests in §1 plus the calls above). **AC-2 is open:** `TestPayloadGolden` skips until DEC-4's
  real bank-app sample, so the payload layout is checked only against third-party sources until then.

- Human checks (only a person can do them) · Result: [blank until the owner reports it]
  1. Two different Vietnamese bank apps scan the code on screen and show the right account, holder, amount and message.
  2. On a 360 px phone and her iPad, both languages: room, month, what is left, the QR and the bank details on the first screen; a
     screenshot of it scans too. The renter page's icons show as icons, not squares (older iPads use the `-webkit-mask` fallback).
  3. On an iPhone and an Android phone, Share on the bill page offers Zalo, and the link opens the page.
