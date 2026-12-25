# INTENT-09: Bill page, VietQR, sharing

Status: Done 2026-12-25
Roadmap: ROADMAP-01 row 9
Asked by: the owner · Written: 2026-12-25 · Approved: 2026-12-25 (§5 answered by the owner, all as the defaults)

## 1. Problem today

- [PRB-1] To collect, she screenshots the bill page (`/bills/{id}`, row 6) and sends it on Zalo. That page is for her: it shows the
  representative's name, the adjustment form and her own buttons. The renter can't open a link to it, because it needs her sign-in.
- [PRB-2] A renter who pays by transfer types her bank account number, the amount and a message by hand. A typo sends the wrong
  amount, or a transfer she can't match to a room (`RENT_ROOM_KICKOFF.md` §3 item 7, `PRODUCT.md` "Bills are shared to Zalo").
- [PRB-3] A link anyone can open is a public door to personal and money data. It must show only what the renter needs, be impossible
  to guess, and stop working when she takes it back (`RENT_ROOM_KICKOFF.md` §7).

## 2. Outcome: what "better" looks like

- [OUT-1] On a bill, one tap shares a link: through the phone's share sheet to Zalo, or copied. The same link comes back each time
  until she revokes it ← PRB-1 · look at: the bill page on her iPad and a 360 px phone
- [OUT-2] The renter opens the link without signing in and sees room, period, charges, earlier unpaid debt, what is left to pay, her
  bank details and a VietQR code. Scanning it in a Vietnamese banking app fills in the account, the amount and a message that names
  the room and month ← PRB-2 · look at: roadmap row 9 "done when", a real banking app scanning the code
- [OUT-3] The page also works as a screenshot: everything needed to pay fits on one phone screen, with the QR code readable ← PRB-1 ·
  look at: a screenshot from a 360 px phone
- [OUT-4] The public page never shows a name, phone or ID number. The QR code is made on our server, and no bill data goes to another
  service. Search engines don't index it. A wrong, revoked or voided bill's link shows the same "not available" page. A link of
  landlord A never shows B's data. Tokens never appear in logs ← PRB-3 · look at: the page's HTML, the server log, the isolation
  tests, a revoked link
- [OUT-5] What the page shows always matches her bill page: after a payment, an adjustment or a void, reopening the link shows the
  new state ← PRB-2 · look at: a payment recorded, then the link reopened

## 3. Who and what it touches

- People: the landlord (shares, revokes, enters her bank details). Renters (open the page, scan, pay). Admin sees none of it.
- Data: new `bill_links` (`database.md` §3 Bills); bank details on `buildings` (`database.md` §3 Buildings and prices). **Personal
  data:** her bank account holder name and number are shown publicly on purpose; the renter's are never shown. **Money:** the amount
  in the QR code. **Access:** the first page anyone can open without signing in.
- Existing code this row changes: the bill page (share and revoke), the building settings (bank details), and one database function
  that takes a token and returns only that page's fields (`database.md` §1 exception 3).

## 4. Out of scope

- Opening the link from outside her Wi-Fi: needs row 8 (deploy). Until then it is tested locally and on devices through `dev/PHONE.md`.
- Matching transfers to payments automatically, bank webhooks, Zalo API: not in v1 (brief). She still records each payment (row 7).
- A tenant portal or a list of all a renter's bills: not in v1 (brief). One link opens one bill.
- Payment links for deposits or move-out refunds: row 10 if needed.

## 5. Open questions (answered before the SPEC)

One per message, in this order. Each has a default unless it is a fact; the owner may answer "all defaults".

- [Q-59] Where do bank details live? Default: on each building (`database.md` already plans this): bank, account number, account
  holder name. A building without them shows the page without a QR code and with "pay in cash or ask the landlord" → answer: the default (owner, 2026-12-25)
- [Q-60] What amount goes into the QR code? Default: what is left to pay on this bill. Earlier unpaid debt shows below as information,
  as on her bill page (Q-51), not in the QR amount. A paid bill shows "Paid" and no QR code → answer: the default (owner, 2026-12-25)
- [Q-61] What does the transfer message say? Default: room and month only, for example `P101 T12 2026`, without accents. No name, so
  the message shown in both bank apps holds no personal data → answer: the default (owner, 2026-12-25)
- [Q-62] When is a link made, and how long does it work? Default: made on the first Share tap, not on issue. It works until she
  revokes it or the bill is voided. Revoking and sharing again gives a new link. No expiry date → answer: the default (owner, 2026-12-25)
- [Q-11] Which language does the page open in? Default (already recorded): Vietnamese, with a switch to English → answer: the default (owner, 2026-12-25)
