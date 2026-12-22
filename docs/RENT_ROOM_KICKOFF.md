# Kickoff: rent-room management web app (quản lý nhà trọ)

You are helping me, a solo backend developer, build a small web app for Vietnamese landlords.

**This session is planning only. Do not write application code.** Read this whole brief, push back on anything wrong or overbuilt, then produce the files listed in "Deliverables" and STOP.

## 1. Users and goal

- **First user:** my aunt, a landlord in Ho Chi Minh City. She records tenants, electricity, water and maintenance fees in a paper notebook.
- **Next users:** several other landlords in my neighbourhood, if it works for her.
- **Rule:** design the data for many landlords; build the screens for her.
- **What we must beat:** a notebook. It is fast, free and familiar.

Success for v1:
1. She enters all rooms' monthly readings on her phone faster than on paper.
2. Bills match her own notebook totals for two consecutive months, or every difference is explained.
3. She can see who still owes money in one tap.

## 2. Stack

I already run this stack in production, so reuse it:

- Go standard library HTTP server, `html/template`, HTMX
- PostgreSQL, raw SQL through pgx/v5 (native interface, pgxpool), golang-migrate
- Docker Compose, Caddy, Singapore VPS, nightly `pg_dump` to Cloudflare R2
- Mobile-first web app. No SPA framework, no ORM, no Node build step.

Prefer the standard library. Every new dependency needs a one-line justification and my OK.

## 3. v1 scope

1. **Login** for a landlord. I create accounts with a CLI command; no public sign-up.
2. **Buildings and rooms:** name, rent, status (vacant, occupied, under maintenance).
3. **Tenants and contracts:** occupants, one representative, phone, optional ID number, vehicle count, start and end dates, rent, deposit, starting meter readings.
4. **Charge rules:** configurable fees per building, with an optional room override.
5. **Monthly meter entry:** the most important screen. One list of all rooms with the previous reading shown; she types only the new electricity and water numbers. Autosave each row, numeric keyboard. Warn on lower-than-previous or unusually high readings.
6. **Bills:** preview all, fix problems, then issue all occupied rooms at once.
7. **Bill sharing:** a clean mobile bill page with a VietQR code, opened through an unguessable link that can be revoked, easy to screenshot or share to Zalo.
8. **Payments:** full or partial, cash or transfer, recorded by hand. List of who owes what.
9. **Move-out:** final readings, prorated rent, deductions, deposit refund.
10. **CSV export** of issued bills and payments per building and period, for tax records.

### Not in v1

Do not build these or add scaffolding for them: tenant portal, staff roles UI, Zalo API, bank webhooks, dashboards and charts, maintenance tickets, repair-expense tracking, Excel import, contract PDFs or e-signing, ID photo upload, room listings, native apps, AI features, subscriptions, short stays, renting by the bed.

## 4. Data rules

- Every landlord-owned row has `landlord_id`. Enforce isolation in the database (row-level security or composite foreign keys; recommend one and explain why), not only in handlers. Test that landlord A cannot read or change landlord B's data through any route.
- `users` and `landlords` are separate, linked by `memberships`. v1 has only the `owner` role.
- Bills belong to a **contract**, never directly to a room. A new tenant must never inherit the previous tenant's debt.
- A room cannot have two overlapping active contracts. Enforce this with a database constraint.
- Money is integer VND (`BIGINT` / `int64`). Never use floats for money.
- Billing dates use `Asia/Ho_Chi_Minh`.
- Money changes go in an append-only activity log: who, when, what, before, after.

## 5. Billing rules

- **Charge methods:** metered flat rate, metered tiered electricity, fixed per room, per person, per vehicle.
- Every charge rule and tariff has an effective date range. Old bills never change when prices change.
- "Maintenance fee" is a fixed monthly charge to the tenant. Repair costs the landlord pays are an expense and out of v1.
- An issued bill is **immutable** and stores a snapshot of readings, quantities, prices, tariff and VAT rate. Correct it with an adjustment, or void and reissue; never edit it.
- Issuing is idempotent: a double tap or retry cannot create two bills for the same contract and period. Move-out settlement is a separate bill type.
- **Debt is calculated, not billed again:** balance = issued bills + adjustments - payments. Show the previous balance on the bill as information, never as a new charge line.
- Apply payments to the oldest unpaid bill first. Keep overpayments as credit.
- Deposits are held money, recorded separately from revenue. Money taken from a deposit to settle a debt must be traceable to that debt.
- Prorate rent by days occupied / days in that month. Make the default overridable per bill, with a note.
- Meter replacement: record the old meter's final reading and the new meter's start; usage is the sum of both parts.
- Round half up to whole VND once per bill line, after VAT.

## 6. Electricity (legal risk: treat carefully)

Vietnam can fine landlords for charging tenants more than the regulated electricity price. Tariffs change, so they are **data, not code**.

Seed this residential tariff, effective 2026-11-01, Decision 2892/QĐ-BCT, before VAT:

| Tier | kWh per full household quota | VND/kWh |
|---|---|---|
| 1 | 0-100 | 1901 |
| 2 | 101-200 | 2289 |
| 3 | 201-400 | 2894 |
| 4 | 401-700 | 3456 |
| 5 | 701+ | 3844 |

- VAT is a separate dated setting. Use 8% for 2026. **Do not assume it for January 2027 onward; I must confirm it.** Refuse to issue a bill if no confirmed rate covers the period.
- A renting family gets one full quota. For individual renters, each person counts as 1/4 of a quota (4 people = 1). Tier limits scale by the quota: one person has 25 kWh in tier 1.
- Reported conditions for individual renters include a lease of 12 months or more and registered residence. **The correct treatment when these are not met is unverified. List it as an open question; do not guess.**
- Flat-rate electricity is allowed as a setting, but compare it with the tiered amount for the same usage. If it is higher, show a clear warning before issuing and log the acknowledgement.

Golden tests (8% VAT):

| Usage | Occupants | Before VAT | After VAT |
|---|---|---|---|
| 120 kWh | 4 (quota 1) | 235,880 | 254,750 |
| 120 kWh | 1 (quota 1/4) | 318,570 | 344,056 |
| 80 kWh | 2 (quota 1/2) | 163,720 | 176,818 |
| 350 kWh | 4 (quota 1) | 853,100 | 921,348 |

Also cover: zero usage, exact tier boundaries, 5 or more occupants, a tariff change inside a billing period (propose a rule and ask me), and a missing tariff.

## 7. Security and privacy

- Encrypt ID numbers at the application level and mask them in the UI. Do not collect ID photos in v1.
- Public bill pages show only room, period, charges, balance and payment details. No ID number or phone. Send `noindex`.
- Generate VietQR codes on our server; do not send bill data to a third-party image service.
- Hashed passwords, secure session cookies, CSRF protection, login rate limiting. No personal data in logs.
- Use fake data in fixtures. Never commit real tenant data or secrets.
- A backup counts only after a restore has been tested.

## 8. UX

- Vietnamese UI only, written naturally for local landlords, not translated from English.
- Design for a 360 px phone, one hand, an older user: body text at least 18 px, tap targets at least 48 px, strong contrast.
- Format money as `3.000.000 đ` and dates as `22/12/2026`.
- Weak signal is common in hallways: show save status per row, never lose typed numbers, and make retries safe. Full offline mode is out of scope.
- Home screen: this month's progress, rooms missing readings, unpaid rooms. No charts.

## 9. How we work

- Work is split into **cards**. One card is one session and one reviewable, working change.
- I plan with Opus and implement with Sonnet, so each card must be clear enough for a fresh session with no memory of this one.
- **Stop after every card and wait for my OK.** Never start the next one yourself.
- Keep context under about 40%. Read only the files a card names.
- Write billing tests before billing code. Run tests against real PostgreSQL, not mocks.
- If a card conflicts with the docs, or a legal or money rule is unclear, stop and ask.
- Do not commit, push, deploy or delete data without my OK.

End every card with:
1. What changed, and which files
2. Test commands run and their real results
3. How I can check it by hand in under 2 minutes
4. **Heads-up:** risks, assumptions, anything I should decide before the next card

## 10. Deliverables for this session

1. `CLAUDE.md`: under 80 lines. Stack, commands, hard rules, and links to the docs below.
2. `docs/domain.md`: terms (Vietnamese and English) and the billing rules.
3. `docs/database.md`: tables, keys, constraints, isolation approach. Design only, no migrations yet.
4. `docs/ux.md`: screen list and the monthly billing flow.
5. `docs/open-questions.md`: each question with your default and what it would change. Mark the ones that block work.
6. `docs/cards/NN-name.md`: one file per card with goal, scope, out of scope, files to read, acceptance criteria, tests, and dependencies.
7. `STATUS.md`: current card, done, next, decisions.

Suggested card order; improve it if you have a reason:

1. Project skeleton, Docker Compose, migrations, health check
2. Billing engine as pure Go functions, with the golden tests
3. Landlords, users, login, isolation tests
4. Buildings, rooms, charge rules
5. Tenants, contracts, deposits
6. Monthly meter entry
7. Bill preview, issue, adjust, void
8. Bill page, VietQR, sharing
9. Payments, balances, who owes
10. Move-out settlement
11. CSV export
12. Deploy, backup, tested restore

Before writing files, tell me in at most 10 bullets what you would change, cut or question in this brief, and ask only the questions that block planning. Wait for my answer. Then write the files, summarise the cards in a table, and STOP.
