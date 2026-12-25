# SPEC-09: Bill page, VietQR, sharing

Status: Approved 2026-12-25 (revision 2: corrections C1–C6 approved with PLAN-09)
Approved by the owner on 2026-12-25: DEC-1 (b), DEC-2 (a), DEC-3 (a) with the api.vietqr.io list, DEC-4 (a); §4 as proposed.
Intent: docs/intent/INTENT-09.md (approved 2026-12-25; Q-11, Q-59 to Q-62 as the defaults)

## 1. Research (sources + date, all checked 2026-12-25)

- **VietQR payload.** VietQR is NAPAS's profile of the EMVCo merchant-presented QR. **No official NAPAS document could be read**:
  the vietqr.net PDF failed TLS, and the English copy of "QR Format T&C v1.5.2" is only on Scribd. The layout below agrees across
  three third-party sources ([dev.to, reading VietQR](https://dev.to/oddeggs/reading-vietqr-on-the-phone-tlv-napas-and-28-bank-apps-4ghl),
  [dev.to, zero-dependency encoder](https://dev.to/mikamokedo/zero-dependency-vietqr-emvco-napas-247-encoder-crc16-ccitt-55-vietnam-bank-bins-2026-5ddc),
  [vietqrjs](https://github.com/trantuan94/vietqrjs)). It is unverified until DEC-4's checks pass:
  - Each field is TLV: 2-digit tag, 2-digit length, value. In order: `00`=`01`; `01`=`12` (dynamic, because the amount is fixed);
    `38` = { `00`=`A000000727`, `01` = { `00`=6-digit bank BIN, `01`=account number (≤19) }, `02`=`QRIBFTTA` (to an account) };
    `53`=`704` (VND); `54`=amount (whole digits, ≤13); `58`=`VN`; `62` = { `08`=message (≤25, ASCII without accents) }; `63`=CRC.
  - CRC: CRC-16/CCITT-FALSE (polynomial 0x1021, initial 0xFFFF, no reflection, no final XOR) over every byte before it, including
    the literal `6304`. Written as 4 uppercase hex digits, zero-padded (vietqrjs once shipped a bug with 3-digit CRCs).
  - Bank apps behave differently: Vietcombank and Agribank deep links need a partner token, so the renter scans the code instead.
    Deep links are out of scope; a scan is the only path we promise.
- **Bank BINs.** The only list found is a third-party JSON API (`api.vietqr.io/v2/banks`, 78 banks; for example Vietcombank 970436,
  Techcombank 970407, MB 970422, BIDV 970418). It is not an official NAPAS list (DEC-3).
- **QR encoder in Go** ([pkg.go.dev](https://pkg.go.dev), go.mod files read on 2026-12-25):
  - `rsc.io/qr` v0.2.0 (2018, BSD-3): no requires, gives the module grid (`Black(x, y)`), levels L/M/Q/H. 300 importers.
  - `github.com/piglig/go-qr/v2` v2.7.0 (2026-10, MIT): no requires, module grid and built-in SVG. 4 importers, 76 stars.
  - `github.com/yeqown/go-qrcode/v2` v2.3.0 (2026-08, MIT): requires `reedsolomon` and `golang.org/x/text`. Not standard-library only.
  - `github.com/skip2/go-qrcode` (2020, untagged): no requires, no SVG, 25 open issues.
- **Browser.** The Web Share API (`navigator.share`) and the Clipboard API need a secure context: `localhost` or HTTPS (Caddy in
  `dev/PHONE.md`). Firefox on desktop has no `navigator.share`, so copying is the fallback and a plain link field always works
  without JavaScript ([MDN Web Share API](https://developer.mozilla.org/en-US/docs/Web/API/Web_Share_API)).
- **Not indexed, not leaked.** `X-Robots-Tag: noindex` and `<meta name="robots" content="noindex">` keep pages out of search.
  `Referrer-Policy: no-referrer` keeps the token out of the `Referer` header. `Cache-Control: no-store` keeps a revoked page out of
  shared caches.
- **What already exists:** `loadBill` and `payments.Load` (the balance, oldest-first spread and "older bills still unpaid", row 7),
  `bills.Load`, the `bill-lines` template, the language switch (`POST /lang` with `back`), `http.NewCrossOriginProtection`.
  `database.md` §1 exception 3 and §3 Bills already plan `bill_links` and bank details on `buildings`.

## 2. Requirements

### Bank details

- [FR-1] **Bank details per building** (Q-59): bank (chosen from a list, DEC-3), account number (1 to 19 digits) and account holder
  name (1 to 50 characters, shown as she types it). All three or none. Set and changed on the building page, and logged with
  `log_change()` **without the account number or holder name**: the log records which of the three changed, and who and when
  (C2: no names in logs, as INTENT-07 OUT-6). → OUT-2
- [FR-2] A building without bank details still shares links. Its public page shows no QR code and no bank section, but the text
  "Pay in cash or ask the landlord for transfer details". → OUT-2

### Links

- [FR-3] **Share** on a live bill (Q-62): the first tap makes the bill's link; later taps show the same link. Two taps or two devices
  at once make one link. The link is `PUBLIC_URL` + `/b/` + a token of 32 random bytes, base64url without padding (43 characters).
  → OUT-1
- [FR-4] Once the bill has a link, the bill page shows it in a read-only field she can select, with **Share** (the phone's share
  sheet, which offers Zalo) and **Copy**. Both buttons are hidden when the browser can't do them; the field always works. → OUT-1
- [FR-5] **Revoke** the link: from then on it shows "not available". Revoking twice changes nothing. Sharing again makes a new
  token. Both are logged. → OUT-1, OUT-4
- [FR-6] A voided bill's link shows "not available" (Q-62). Its replacement bill has no link until she shares it. → OUT-4, OUT-5
- [FR-7] A bill of a cancelled or paper-settled contract keeps a link that already exists; no new link is made for it. → OUT-1

### The public page

- [FR-8] `GET /b/{token}` with a valid, unrevoked link of a live bill shows, in this order (C1: payment first, FR-17):
  - The building name, room name and month (no address).
  - Its status and amount: Paid, X đ left, or Unpaid with "To pay".
  - The payment section of FR-9.
  - The bill's lines and adjustments as on her bill page. → OUT-2, OUT-5
- [FR-9] If anything is left (Q-60): the VietQR code for **what is left on this bill**, the bank name, account number, account
  holder and transfer message as text; the account number and the message each have Copy (C7: the renter picks the bank and the
  holder fills in by itself; the amount is shown large above). Paid (0 đ left) → "Paid", and no QR code or bank section. → OUT-2
- [FR-10] Below, as information and never in the QR amount: "Older bills still unpaid: X đ" when above 0, as on her bill page.
  Credit is not shown (it is already counted in what is left). → OUT-2
- [FR-11] The transfer message (Q-61) is the room name and month, `<room> T<MM> <YYYY>`: accents removed, đ→d, characters other
  than A–Z, 0–9 and space dropped, spaces collapsed, cut to 25 characters by shortening the room part. For example `P.101 Tầng 2`, December
  2026 → `P101 Tang 2 T12 2026`. → OUT-2, OUT-4
- [FR-12] The page never shows the representative's or occupants' names, phones or ID numbers, the landlord's phone, or the building
  address. It shows the account holder name, which she enters to be shown. → OUT-4
- [FR-13] The QR code is an inline SVG made on our server, error correction level M, with a 4-module quiet zone. The page loads
  nothing from another host. → OUT-4
- [FR-14] It opens in the language of the device's `lang` cookie, otherwise Vietnamese, and has the language switch (Q-11). It
  never reads a session (so a signed-in user's saved language doesn't apply, and an Admin session isn't extended): signed in or
  not, the same page for the same cookie. → OUT-2
- [FR-15] A wrong, malformed, revoked or voided bill's token gets one page, "This bill is not available", with status 404 and no
  detail of the cause. → OUT-4
- [FR-16] Every `/b/` response, the "not available" page and a database failure's 503 included, and the language switch's redirect
  back to a `/b/` page, sends `X-Robots-Tag: noindex, nofollow`, `Referrer-Policy: no-referrer` and `Cache-Control:
  no-store`, and the page has `<meta name="robots" content="noindex, nofollow">`. → OUT-4
- [FR-17] On a 360 px phone, the room, month, what is left, the QR code and the bank details fit on the first screen. The lines
  follow below. → OUT-3
- [FR-18] What the page shows is worked out when it is opened, with the same code as her bill page, so a payment, an adjustment or
  a void shows on the next open. → OUT-5

### Logs

- [FR-19] No token, name, phone or account number in the server log or the activity log. `log_change()` strips `token`,
  `bank_account` and `bank_holder` from its row images and records which of them changed (C2). → OUT-4

## 3. Design

### Data (migration 12)

- `banks` (reference table, like `vat_rates`): `code` (key), `bin` (6 digits, **not unique**: BAOKIM and VICASSO share 971022),
  `short_name`, `name`. `app` reads; `owner` writes it in migrations only. Seeded per DEC-3 with the 50 entries the list marks
  `transferSupported: 1`; the 28 marked 0 (for example HSBC, UOB, Standard Chartered) are left out, because the list says a VietQR
  transfer to them isn't supported (C3).
- `buildings` gains `bank_code` (→ `banks`; the QR uses its `bin`), `bank_account` (1–19 digits), `bank_holder` (1–50 characters, trimmed): all three or all
  null (a CHECK).
- `bill_links` L: `id`, `landlord_id`, `bill_id`, `token` (text, unique), `created_at`, `revoked_at`, `request_id`. Forced RLS, composite
  key to `bills`. At most one unrevoked link per bill (partial unique index). Unique (landlord_id, request_id): a delayed retry of a
  Share tap returns its own link, even if revoked since, and never makes a second one. Insert only for a live bill of a contract
  neither cancelled nor paper-settled (trigger, as `adjustments` and `payments`); `app` may update `revoked_at` from null only, on
  any contract (trigger). No deletes. Logged by `log_change()` without the token (FR-19).
- The token lookup is the one exception to the landlord policy, `database.md` §1 exception 3 (DEC-1).

### Screens and flow

- **Building page:** a "Bank details for VietQR" card: bank (select), account number, account holder, Save. A saved card shows the
  three values and Change.
- **Bill page** (live bill): a "Share with the renter" card. No link → **Create link** (a POST). With a link → the field, Share,
  Copy, and Revoke link. A voided bill shows none of it.
- **Public page** (`/b/{token}`): see FR-8 to FR-17. It uses `app.css` with no top bar or navigation, only the language switch, and
  follows the bill page's look. A mock-up with invented data, `docs/mockups/bill-public.html`, comes first and is approved before
  the page (as row 7 did).
- Errors: a link POST that fails keeps the page as it was and shows the reason. HTMX is not needed: plain forms and redirects.

### Routes

| Method + path | What | Errors |
|---|---|---|
| `POST /buildings/{id}/bank` | Save or clear bank details (FR-1) | 422 field errors re-render, typed values kept (C4, as every form); 404 other landlord's |
| `POST /bills/{id}/link` | Create the link, or return the existing one (FR-3); redirect to `/bills/{id}#share` | 404 other landlord's; 409 voided bill or closed contract with no link |
| `POST /bills/{id}/link/revoke` | Revoke it (FR-5); redirect to `/bills/{id}#share` | 404 other landlord's; revoking when none is live is a no-op |
| `GET /b/{token}` | The public page (FR-8 to FR-16), no session needed | 404 "not available" page (FR-15) |

`PUBLIC_URL` is a new setting in `server.env` (for example `https://192.168.1.5` through Caddy, or `http://localhost:8080`). It is
never taken from the request's Host header. Empty → the Share card says links need `PUBLIC_URL` and offers nothing. Not an absolute
`http`/`https` URL → the server refuses to start. A trailing `/` is removed, so links never hold `//b/`.

## 4. Edge cases (my proposal in brackets; mark each now · later · n/a)

| Category | Case here | Decision |
|---|---|---|
| Input | Account number with spaces or dashes | [now: spaces and dashes removed; anything else but digits → field error] |
| Input | Room name with accents, symbols or longer than the message allows | [now: FR-11] |
| Input | Account holder in lower case or with accents | [now: shown as typed; the QR doesn't carry it] |
| Duplicates | Two Share taps, two devices | [now: one link, FR-3] |
| Two at once | Revoke and Share at the same moment | [now: the unique index decides; at most one live link] |
| Two at once | A payment is recorded while the renter has the page open | [now: the next open shows it (FR-18); no live refresh] |
| Lifecycle | Bank details changed after a link was shared | [now: the page shows the current details when opened, not those at sharing time] |
| Lifecycle | Bank details removed | [now: FR-2] |
| Lifecycle | Bill voided, then reissued | [now: FR-6] |
| Lifecycle | Contract settled on paper or cancelled | [now: FR-7] |
| Lifecycle | A link never revoked, years later | [later: no expiry (Q-62); revisit with row 8's data retention] |
| Money | Amount left is 0, or credit covers the bill | [now: "Paid", no QR, FR-9] |
| Money | Renter pays more or less than the QR amount | [n/a: she records what arrived (row 7)] |
| Money | Older debt exists | [now: shown as information only (FR-10); she can share the older bill's link too] |
| Not logged in | Brute-forcing tokens | [later: 256-bit tokens make guessing pointless; no rate limit in this row] |
| Permissions | Landlord A's session opening B's link | [now: the page shows B's bill, as it would to anyone with the link: that is what a link is] |
| Permissions | Landlord A's routes on B's bill or building | [now: 404, isolation tests] |
| Time | Month shown | [now: the bill's period in Asia/Ho_Chi_Minh, as on her page] |
| Failure | Database down on the public page | [now: the existing error page, no detail] |

## 5. Security

- **Who may do what:** the landlord shares, revokes and sets bank details for her own bills and buildings (RLS, isolation test per
  route). Anyone with a live link sees that one bill's public fields. Admin: nothing.
- **Personal data:** the public page shows no tenant data (FR-12, test on the HTML). The account holder and number are shown on
  purpose. Tokens are stored readable (`database.md` §3 Bills: she copies the same link again); anyone who can read the table can read
  the bills anyway.
- **Abuse:** guessing tokens (256 bits, no), a token in logs or `Referer` (FR-16, FR-19), search indexing (FR-16), a stale page from a
  cache after revoking (FR-16), Host header injection in the link (FR-3: `PUBLIC_URL` only), cross-site POSTs (existing
  `CrossOriginProtection`).

## 6. Decisions (the owner decides)

- [DEC-1] **How the public page reads the bill** · options: (a) one database function takes the token and returns only that page's
  fields, computed in SQL: the bill, lines, adjustments, the spread of payments and the older debt, as `database.md` §1 exception 3
  says; (b) a function only turns a live token into (landlord, bill). The request then runs as that landlord under the normal
  policies and reuses `loadBill` and `payments.Load`, and the page template picks the public fields. · recommended: (b). The page
  then always matches her bill page (FR-18), because it is the same code. (a) repeats the balance and spread in SQL, a second copy
  that can drift. The cost of (b): the field filter is a template, not the database, so an AC checks the HTML for every personal
  field. `database.md` §1 exception 3 changes to say so · decided: (b) (owner, 2026-12-25)
- [DEC-2] **QR library (new dependency, needs your OK)** · options: (a) `rsc.io/qr`: no dependencies, small, stable since 2018, by a
  Go team author; we draw the SVG from its grid (a few lines); (b) `github.com/piglig/go-qr/v2`: no dependencies, active, built-in
  SVG, little used (4 importers); (c) `yeqown/go-qrcode/v2`: active, but pulls in two more modules · recommended: (a). QR encoding is
  a fixed standard, and wide use counts more than recent commits. A test decodes nothing; DEC-4's real scans prove it · decided: (a) (owner, 2026-12-25)
- [DEC-3] **Where the bank list comes from** (a fact) · options: (a) a `banks` table seeded by a migration from a list you approve:
  the third-party `api.vietqr.io` list, checked by you, or only the banks you name; (b) she types the 6-digit BIN herself ·
  recommended: (a) with the full list, so a wrong BIN can't be typed. I need you to approve the source. ·
  decided: (a), the `api.vietqr.io/v2/banks` list, snapshotted into the migration with its fetch date (owner, 2026-12-25); its
  `transferSupported: 1` entries only (C3, revision 2)
- [DEC-4] **Proving the QR payload without the official spec** · options: (a) a golden test against a real VietQR string: the
  "receive money" QR from your or her bank app, decoded once (I read it from a screenshot you put outside the repo; the account
  number in the test is replaced and the CRC recomputed), plus a human check: two different bank apps scan our code and show the
  right account, amount and message; (b) the human check only · recommended: (a). **Still needed: a screenshot of one real VietQR from a
  bank app**; until it comes, AC-2 stays open · decided: (a) (owner, 2026-12-25)

## 7. Acceptance

- [AC-1] (C6: the page holds exactly `vietqr.SVG(expected payload)`, so no QR decoder is needed) Building with bank details → a live bill with 1.500.000 đ left → Create link → `/b/{token}` shows room, month, lines,
  "1.500.000 đ left", the bank details and an SVG QR whose payload is exactly the expected TLV string with a valid CRC — FR-3, FR-8,
  FR-9, FR-13
- [AC-2] The payload builder against DEC-4's real string (golden test): same layout, our CRC equals the bank's — FR-9, DEC-4
- [AC-3] Create link twice, and twice concurrently → one row, the same URL — FR-3
- [AC-4] Revoke → the old URL is a 404 "not available", the same bytes as a made-up token and a malformed one; Create link again →
  a new token — FR-5, FR-15
- [AC-5] Void the bill → `links.Resolve` finds no live bill and its URL is a 404 "not available"; the reissued bill has no link;
  a void racing a Create never leaves a live link on a voided bill — FR-6
- [AC-6] Record a partial payment of 500.000 → reopening shows 1.000.000 đ left and a QR for 1.000.000; an adjustment of −100.000
  → 900.000; changed bank details → the new account; pay the rest → "Paid", no QR and no bank section — FR-9, FR-18, §4 bank
  changes
- [AC-7] December bill with November unpaid → "Older bills still unpaid" shows November's amount; the QR amount is December's only —
  FR-10
- [AC-8] Building without bank details → the page has no QR and shows the cash text — FR-2
- [AC-9] Transfer message: `P.101 Tầng 2` / 12-2026 → `P101 Tang 2 T12 2026`; a 40-character room name → at most 25 characters
  ending `T12 2026` — FR-11
- [AC-10] The public HTML contains none of: the representative's and occupants' names, phones and ID numbers, the landlord's phone, the
  building address, any `http` URL of another host — FR-12, FR-13
- [AC-11] `/b/` responses (found, not found, a 503 with the database down, the language switch's redirect) carry the noindex, no-referrer and no-store headers and the meta tag — FR-16
- [AC-12] Opened signed in as the landlord, as another landlord and signed out → the same page, except the language — FR-14
- [AC-13] Isolation: landlord A on B's `POST /bills/{id}/link`, `/link/revoke` and `POST /buildings/{id}/bank` → 404, nothing changed.
  The same routes signed out → `/login`, as Admin → 404, cross-site → 403. `app` can't read another landlord's `bill_links` row;
  the lookup returns two columns and only `app` may execute it — §5
- [AC-14] After all the above, the server log and `activity_log` contain no token, name or account number; a bank change's log entry
  says which fields changed — FR-1, FR-19
- [AC-15] Bank details: all three or none; a 20-digit account → field error; a saved change is in the activity log — FR-1
- [AC-18] `PUBLIC_URL` empty → no Create button and the explanation; `https://x/` → links start `https://x/b/`; a request with a forged
  `Host` header still gets `PUBLIC_URL` links; `PUBLIC_URL=foo` → the server won't start — §3 Routes, §5
- [AC-17] Contract settled on paper: a bill with a link keeps it working; a bill without one → Create link is 409 — FR-7
- [AC-16] Every new text exists in both languages (the existing i18n test) — hard rules
- Human checks (PLAN): two real bank apps scan the code and fill account, amount and message (DEC-4); the page on a 360 px phone and
  her iPad, both languages, as a screenshot (FR-17); Share on iPhone and Android offers Zalo (FR-4).

## 8. Trace check

- Corrections in revision 2 (from the PLAN-09 review, 2026-12-25): C1 payment section before the lines (FR-8, FR-17 agreed);
  C2 no account number or holder name in the activity log (FR-1, FR-19, AC-14); C3 `banks` keyed by code, transfer-capable entries
  only; C4 422 for field errors; C5 `bill_links` request id and insert trigger; C6 AC-1 compares the SVG, AC-5, AC-6, AC-11, AC-13
  widened, AC-18 added.
- C7 (from the C-09-003 review, approved 2026-12-25): Copy only on the account number and the message (FR-9).
- [x] every FR points to an OUT · every AC proves an FR, a "now" edge case, or a DEC · every "now" edge case has an AC or is covered by
  one (concurrency → AC-3; bank changes → AC-1, AC-8; closed contract → AC-17)
