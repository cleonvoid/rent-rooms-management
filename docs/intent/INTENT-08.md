# INTENT-08: Deploy, backup, tested restore

Status: Draft (revision 2, after one review)
Roadmap: ROADMAP-01 row 8
Asked by: the owner · Written: 2026-12-25

## 1. Problem today

- [PRB-1] The app runs only on the owner's computer. She can't use it on her iPad or phone at home, so real use (beside her notebook)
  can't start. The roadmap puts this row **before any real data goes in**.
- [PRB-2] Once she relies on it, losing the server or the database loses her bills, payments and who owes. The brief: "A backup counts
  only after a restore has been tested" (`RENT_ROOM_KICKOFF.md` §7). There is no backup today.
- [PRB-3] A backup holds personal data: tenants' names and phones in plain text and their ID numbers sealed with `ID_KEY`, and the
  landlord's and Admin's names, phones and password hashes. A leaked backup exposes it. A lost `ID_KEY` makes every ID number
  unreadable forever (`database.md` §3 Tenants and contracts, SPEC-04 §4 and §8).
- [PRB-4] What exists is built for development, and earlier rows left work for this row:
  - Production passwords and keys (`compose.yaml`, `.env.example`, `server.env.example`, `admin.env.example`).
  - `db/init/roles.sh` also creates the test databases `rentrooms_test` and `rentrooms_test_solo`.
  - No role can back up the database: the landlord tables have forced row-level security, and `owner` and `app` can't bypass it.
  - `cmd/server` doesn't handle SIGTERM, so a restart drops requests that are in flight.
  - The trusted proxy address for sign-in limits (SPEC-01 §3 Data, "Client address").
  - Timing the password hash cost on the real VPS (SPEC-01 DEC-2).
- [PRB-5] No VAT rate for electricity is in the database: SPEC-02 DEC-6 left even 2026's 8% unseeded until it is checked against her
  EVN invoice, and the rate from 2027-01-01 is unknown (Q-2). A bill whose VAT window crosses 1 January is held unless both rates
  are confirmed (Q-18, SPEC-02 DEC-9). A bill waits as a whole (SPEC-06 DEC-5), so **no monthly bill with electricity can be issued**
  until then: rent and water wait too. Her real rooms and prices aren't in yet (Q-5).
- [PRB-6] Proving the deployed app (OUT-1, OUT-3) and the human checks left from rows 1 to 7 need data on the server before her real
  data goes in. The app has no way to delete a landlord account (SPEC-01 §4), so that test data would stay beside hers.

## 2. Outcome: what "better" looks like

- [OUT-1] She opens the app over HTTPS at a real address on her iPad and phone, signs in, and does what rows 1 to 7 do. It runs on
  the VPS, without the owner's computer ← PRB-1 · look at: her devices, both languages
- [OUT-2] A backup of the database is made every night and stored away from the VPS. The owner can see when the last one succeeded,
  and **is told** within a day, without having to look, when one fails or doesn't happen ← PRB-2 · look at: the backup store, the
  last-backup time, a backup made to fail on purpose
- [OUT-3] A backup is restored on another machine and the numbers match the live app: rooms, bills, payments, who owes, the activity
  log and `account_audit`. On the restored copy, the landlord can sign in, and a tenant's ID number opens with the safe copy of
  `ID_KEY` (not the server's). The owner can repeat it from a written runbook ← PRB-2, PRB-3 · look at: roadmap row 8 "done when",
  the runbook
- [OUT-4] A stolen backup file reveals no personal data on its own. The VPS never holds the key that opens a backup. `ID_KEY`,
  `LOGIN_KEY` and the backup key each have a safe copy kept apart from the backups, and the runbook says where. Each process still
  holds only its own credentials (SPEC-01 §5) ← PRB-3 · look at: an attempt to read a backup without the key, the runbook
- [OUT-5] Deploying a new version and running migrations is one written procedure that doesn't lose data, sign-ins or a request in
  flight. Every item in PRB-4 is done ← PRB-4 · look at: the procedure, a deploy during a save
- [OUT-6] Before her real data goes in, the server holds nothing from testing (Q-58). She starts in the month Q-57 decides, and the
  VAT rates that month needs are confirmed dated data or its bills are held, as today ← PRB-5, PRB-6 · look at: the database after
  the switch, `docs/open-questions.md`

## 3. Who and what it touches

- People: the owner (runs the server, deploys, restores). The landlord (first real use). Tenants are affected only through their data.
- Data: all of it, for backup and restore. **Personal data:** names, phones, sealed ID numbers, password hashes. **Money:** bills and
  payments must survive a restore exactly. **Deleting:** test data on the server before real use (Q-58), old backups (Q-54). Secrets:
  database passwords, `LOGIN_KEY`, `ID_KEY`, the backup key, the backup store's token.

## 4. Out of scope

- Uptime monitoring, staging servers, CI pipelines and automatic deploys: not asked for. One small VPS, deployed by the owner.
- Several servers or high availability: one landlord at first.
- Importing her old notebook data: debt and credit stay in the notebook (Q-15).
- Deleting a landlord account in the app: still later (SPEC-01 §4).
- Tenant bill pages and sharing links: row 9.

## 5. Open questions (answered before the SPEC)

One per message, in this order. Each has a default unless it is a fact; the owner may answer "all defaults".

- [Q-52] Do you already have the VPS, the domain and the Cloudflare R2 account? Which provider and domain? Default: none yet; the
  SPEC lists exactly what to create → answer:
- [Q-57] Which month does she start with in the app, and does row 8 wait for its VAT rates? Default: row 8 is done when its own
  "done when" passes (a restore matches). Real use starts with the first month whose rates are confirmed. Until then she uses the app
  for readings, and bills stay held → answer:
- [Q-53] How much entered data may be lost, and how long may the app be down after a disaster? Default: up to one day of entries
  (nightly backup; she still has the notebook), back within one day → answer:
- [Q-54] How long are backups kept? Default: the last 30 nightly ones and one per month for 12 months. Older ones are deleted
  automatically, which also limits how long a moved-out tenant's data lives in backups → answer:
- [Q-55] How often is a full restore tested, and where is "another machine"? Default: on your Mac, once before real data goes in,
  then every 3 months from the runbook. Each night the server also checks the backup it just made before it is sealed, and checks
  the upload arrived whole; it can't open a stored backup (OUT-4) → answer:
- [Q-56] How should the owner be told that a backup failed or didn't happen? It has to work even when the VPS is down. Default: the
  backup job pings a free outside check service after each success; if no ping arrives within 26 hours, the service emails you. The
  ping carries no data → answer:
- [Q-58] How is test data cleared before her real data goes in? Default: with your OK, the server's database is deleted and made
  fresh once, after OUT-3 passes and the human checks are done. Her account and building are created on the fresh database →
  answer:
- [Q-2] The VAT rate on electricity from 2027-01-01, and her EVN invoice's rate for 2026 (SPEC-02 DEC-6). A fact, no default: until
  each is confirmed, bills that need it are held → answer:
- [Q-5] Her real rooms, rent, prices and fees: entered on the deployed app, after Q-58, never in development or a commit? Default:
  yes → answer:
