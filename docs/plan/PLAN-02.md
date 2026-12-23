# PLAN-02: Billing calculations

Status: Done 2026-12-23 — DEC-6, Q-18, Q-19 and Q-2 open, held by their safeguards; no VAT rate seeded
Spec: docs/spec/SPEC-02.md (approved 2026-12-23, revision 5)
Branch: `feat/02-billing-calculations`

## 1. Acceptance tests — written first, seen failing

Two test files in `acceptance/`, written in C-02-001 against a compiling skeleton of `internal/billing` whose functions return
"not implemented". **Each test function belongs to exactly one card**, and turns green at that card's stop. Pure calculations get their
rates as Go values.

Database tests follow one pattern (risks in §4):
- open a transaction on `env.Super`, `SET LOCAL ROLE owner`, insert invented fixtures (source `TEST FIXTURE (invented)`);
- `SET LOCAL ROLE app` and call the loader, so it runs with `app`'s real grants and sees the uncommitted fixtures;
- run each statement that is expected to fail inside its own savepoint (`tx.Begin`), so the transaction stays usable;
- always roll back. The no-edit trigger refuses delete and truncate, so a committed fixture could never be removed.

| AC | Test (card that turns it green) | Fails now? (real output) |
|---|---|---|
| AC-1 | `TestTieredPricing` (004): the four golden amounts for a given basis, each run twice · `TestComparisonGolden` (005): the same cases chosen from room facts, the two-room example, `metered_tiered` = comparison | yes at C-02-001 (see card); passes now |
| AC-2 | `TestTierBoundaries` (004) | yes at C-02-001 (see card); passes now |
| AC-3 | `TestComparisonCases` (005): every case and hold, lease boundaries, zero quota, other renters · `TestRegularMonth` (005): consecutive schedules | yes at C-02-001 (see card); passes now |
| AC-4 | `TestRoomCheck` (005) | yes at C-02-001 (see card); passes now |
| AC-5 | `TestTariffSplit` (004): 127,375 / 133,920, uneven 107,241 / 105,770 = 213,011, flat 3,001 and a per-room line stay one line · `TestComparisonSplit` (005): tier 2 for all 148,327 / 155,520 | yes at C-02-001 (see card); passes now |
| AC-6 | `TestRatesLoader` (002): `no_tariff` 2026-10-15, a gap, four broken tariffs → `tariff_invalid`, an uncovered VAT window is returned empty, not refused · `TestRatesPricing` (004): `no_vat_rate` on the migrated database (2026-11-30); January 2027 with the fixture → `no_vat_rate` 2027-01-31, with date 2027-02-03 → `no_vat_rate` 2027-02-03, with 2027-02-08 → `invalid_vat_date`; with the 8% fixture, 2026-11-01 to 2026-12-01 prices and the line carries tariff id, VAT rate id, quota and tier rows; `empty_period` | yes at C-02-001 (see card); passes now |
| AC-7 | `TestRent` (003) | yes at C-02-001 (see card); passes now |
| AC-8 | `TestUsage` (003) | yes at C-02-001 (see card); passes now |
| AC-9 | `TestFinalPriceLines` (003) | yes at C-02-001 (see card); passes now |
| AC-10 | `TestRatesGrantsAndImmutability` (002): `app` can only read; overlap, missing `confirmed_on`, zero-length row, every forbidden change, delete and truncate refused; closing the seed and adding a successor works, and the loader returns the right tariff before and across the change · `TestLoginTableGrants` (002, updated there) · `TestRatesPricing` (004): those periods price from the right rows | yes at C-02-001 (see card); passes now |
| AC-11 | `TestOverflow` (003) | yes at C-02-001 (see card); passes now |
| AC-12 | `TestInvalidInput` (003) · `TestTierBoundaries` (004): negative quota | yes at C-02-001 (see card); passes now |
| AC-13 | `TestVATWindow` (004, value fixtures) · `TestRatesPricing` (004, the database cases with only the 8% fixture) | yes at C-02-001 (see card); passes now |
| (risk) | `TestRatesDateRoundTrip` (002): a tariff and a VAT row starting and ending on given dates come back from the loader as the same calendar dates at midnight `Asia/Ho_Chi_Minh` | yes at C-02-001 (see card); passes now |

At each stop the card runs its own tests with `-v`, and the tests log the amounts SPEC-02 §3 names, so the numbers are visible in the
output shown to the owner.

## 2. Files that change

| File | New / Modify | Why (FR) |
|---|---|---|
| `acceptance/billing_test.go` | New | AC-1 to AC-5, AC-7 to AC-9, AC-11 to AC-13 |
| `acceptance/rates_test.go` | New | AC-6, AC-10, AC-13, date round trip |
| `acceptance/isolation_test.go` | Modify (C-02-002) | `TestLoginTableGrants` lists `tariffs`, `tariff_tiers`, `vat_rates` with `SELECT` (AC-10, SPEC-02 §3 "For PLAN-02") |
| `internal/db/migrations/00003_rates.sql` | New | tables, checks, no-overlap, no-edit triggers, grants, tariff seed, **no VAT row** (FR-8, DEC-6, DEC-7) |
| `internal/billing/` | New | `money.go` (exact arithmetic, rounding, overflow), `lines.go` (FR-1, FR-6, FR-7, FR-10, FR-12), `electricity.go` (FR-2, FR-3, FR-9, FR-11), `comparison.go` (FR-4, FR-5, DEC-4, regular month), `rates.go` (loader and tier checks, FR-8), `reasons.go` (reason codes) |
| `docs/database.md` | Modify | the three tables as built (columns, checks, triggers, no VAT seed) |
| `docs/roadmap/ROADMAP-01.md` | Modify | row 2 status |

No route, template, message or dependency changes. `math/big` is the standard library.

## 3. Cards

Every card after C-02-001 touches money calculations or a migration, so every one stops before its commit (WORKFLOW §4). Cards run
strictly in order, each after the previous one is approved and committed: 001 → 002 → 003 → 004 → 005.

| Card | Job | Serves | Depends on | Model | Stops |
|---|---|---|---|---|---|
| C-02-001 | Acceptance tests from the SPEC on a compiling `internal/billing` skeleton; seen failing for the right reason | AC-1 … AC-13 | | strongest | no: tests and empty signatures only |
| C-02-002 | Migration 3, the rate loader and the grant test update | AC-6, AC-10, FR-8, DEC-6, DEC-7 | 001 | strongest | **yes**: migration, money data |
| C-02-003 | Final-price lines: exact money helpers, rounding, overflow, input checks, `metered_flat`, per room / person / vehicle with last-day counts, rent, usage | AC-7, AC-8, AC-9, AC-11, AC-12, FR-1, FR-3, FR-6, FR-7, FR-10, FR-12 | 002 | strongest | **yes**: money calculations |
| C-02-004 | Tiered electricity for a given basis: quota scaling, tier pricing, tariff split by days (tariff-priced lines only), VAT window, reconciliation date, priced-from marker, preview amounts | AC-1, AC-2, AC-5, AC-6, AC-10, AC-13, FR-2, FR-3, FR-8, FR-9, FR-11 | 003 | strongest | **yes**: money calculations |
| C-02-005 | EVN comparison and room check: the Article 12(5) cases and holds, lease months (DEC-4), regular month, zero quota, split comparison, `metered_tiered` = comparison (DEC-5) | AC-1, AC-3, AC-4, AC-5, FR-4, FR-5, DEC-4, DEC-5, DEC-8 | 004 | strongest | **yes**: money calculations |

Rough time for the whole build: 6–8 hours of agent time, plus the waits at four stops.

## 4. Risks

- **Fixtures that can't be removed.** The no-edit trigger refuses delete and truncate, so a committed fixture would stay in the test
  database forever and break overlap checks for every later test. Limit: fixtures only inside a rolled-back transaction (§1 pattern).
- **Expected failures abort a transaction.** In PostgreSQL an error ends the surrounding transaction, so later assertions would test
  nothing. Every expected refusal runs in its own savepoint
  ([PostgreSQL 19 transactions](https://www.postgresql.org/docs/19/tutorial-transactions.html)).
- **Role in fixture tests.** `owner` is not a member of `app`, so an `env.Owner` transaction can't test the loader under `app`'s grants.
  Fixture tests use `env.Super` with `SET LOCAL ROLE owner` to insert, then `SET LOCAL ROLE app` to read.
- **Dates from the database.** pgx v5.13.0 decodes a `date` as midnight UTC. The loader rebuilds the same calendar date at midnight
  `Asia/Ho_Chi_Minh` before comparing it with a period. `TestRatesDateRoundTrip` checks boundary dates.
- **Shared test database.** Other packages run at the same time. Rolled-back fixtures are invisible to them, and the seed tariff is only
  read, never closed outside a rolled-back transaction.
- **Hidden rounding.** A helper that rounds a part, or converts to `int64` before the end, would pass the even examples. The uneven split
  (213,011 against 213,012) and the flat 3,001 example catch it. Every line goes through one rounding function.
- **Dates in.** A `time.Time` that isn't midnight in `Asia/Ho_Chi_Minh` shifts a day count. The skeleton fixes one constructor for dates,
  and the functions refuse others (`invalid_input`).
- **Overflow.** `big.Rat` doesn't overflow, but converting the result to `int64` can. The conversion refuses (`amount_too_large`).
- **Legal holds are frequent at first.** With no VAT row, every electricity price is refused until DEC-6 is confirmed, and first and
  last months hold under Q-19. That is the approved behaviour, not a bug. It matters for row 6, not here.
- Conflict with the project's rules: none. No dependency is added; billing tests run against real PostgreSQL where rates are involved,
  and the pure tests need no database.

## 5. Trace check

- [x] every FR has at least one AC (SPEC-02 §8) · every AC has a row in §1 · every AC is served by a card · every "now" edge case has an AC

## 6. PROOF log (step 5)

Run on 2026-12-23, branch `feat/02-billing-calculations` at `8292d0f`, macOS, Go 1.27.5, `postgres:19.0-alpine3.25`.

- Review round: no page changed, so none was due.
- Checks:
  - `go vet ./...` → ok · `gofmt -l .` → empty
  - `go test -shuffle=on -count=1 ./...` → acceptance ok 15.3s, internal/auth ok, internal/web ok
  - `go test -race -shuffle=on -count=1 ./...` → acceptance ok 108.4s, internal/auth ok, internal/web ok
- Real database (development, after `migrate`): the seed tariff has 5 tiers, `vat_rates` has 0 rows (C-02-002 stop).
- Human checks: none. This row has no screen. The owner read the worked examples against the test output at each card's stop.
- Attack (access): `psql -U app -d rentrooms`: `INSERT INTO vat_rates` → `permission denied for table vat_rates`; `UPDATE
  tariff_tiers` → `permission denied`; `DELETE FROM tariffs` → `permission denied`; `SELECT count(*) FROM tariff_tiers` → 5.
  No personal data in this row.
- Every AC, from `go test -v` on the 19 tests (all PASS):

| AC | Result | Evidence |
|---|---|---|
| AC-1 | pass | `TestTieredPricing`: 254,750 · 344,056 · 176,818 · 921,348, each run twice; two rooms 318,570 + 245,580 against 534,760 · `TestComparisonGolden`: the same from room facts, `metered_tiered` = comparison |
| AC-2 | pass | `TestTierBoundaries`: 0 · 205,308 · 207,780 · 452,520 · 1,077,624 · 2,197,368 · 2,201,520; 5 people limits 125/250/500/875 |
| AC-3 | pass | `TestComparisonCases`: 21 cases incl. the family with changed declared people (owner's request); 296,654 · `TestRegularMonth` |
| AC-4 | pass | `TestRoomCheck`: excess 1 · 0 · 0; split 303,847; held → `case_unconfirmed` |
| AC-5 | pass | `TestTariffSplit`: 127,375 / 133,920; 107,241 + 105,770 = 213,011; flat 3,001 one line · `TestComparisonSplit`: 148,327 / 155,520 |
| AC-6 | pass | `TestRatesLoader`: `no_tariff` 2026-10-15, gap 2030-01-01, four broken tariffs, empty period · `TestRatesPricing`: `no_vat_rate` 2026-11-30, 2027-01-31, 2027-02-03; `invalid_vat_date` 2027-02-08; ids, quota and tier rows on the line |
| AC-7 | pass | `TestRent`: 1,548,387 · 1,451,613 · 2,000,000 · 1,551,724 · 1,500,000 · .5 → 100,001 |
| AC-8 | pass | `TestUsage` |
| AC-9 | pass | `TestFinalPriceLines`: 525,000 · 100,000 · 100,000 · 140,000 · 0 · 0; total 865,000 |
| AC-10 | pass | `TestRatesGrantsAndImmutability`: 12 × `42501` for `app`, `23P01`/`23502`/`23514`, 13 × `P0001`, close once + successor · `TestLoginTableGrants` · `TestRatesPricing`: 254,750 before and 107,241 + 105,770 across the change |
| AC-11 | pass | `TestOverflow` |
| AC-12 | pass | `TestInvalidInput` · `TestTierBoundaries` (negative quota) |
| AC-13 | pass | `TestVATWindow`: 259,468; held with preview 254,750 / 259,468; dates → 254,750 / 259,468 / `invalid_vat_date` · `TestRatesPricing`: only 8% → held, preview 254,750, no rate from 2027-01-01 |
| (risk) | pass | `TestRatesDateRoundTrip`: `2027-03-01 00:00:00 +0700` |

- Result: pass. Open, outside this row: DEC-6 (8% confirmed against her EVN invoice, then a migration), Q-18, Q-19, Q-2.
