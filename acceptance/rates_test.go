package acceptance

// SPEC-02 acceptance tests against PostgreSQL (PLAN-02 §1). Each test opens a transaction on the superuser pool, inserts
// invented fixtures as owner, loads as app, runs every expected refusal in its own savepoint, and always rolls back: the
// no-edit trigger refuses delete and truncate, so a committed fixture could never be removed.

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/cleonvoid/rent-rooms-management/internal/billing"
	"github.com/cleonvoid/rent-rooms-management/internal/testdb"
)

const fixtureSource = "TEST FIXTURE (invented)"

// ratesTx is a transaction acting as owner, rolled back when the test ends.
func ratesTx(t *testing.T) pgx.Tx {
	t.Helper()
	env := testdb.Open(t)
	tx, err := env.Super.Begin(t.Context())
	if err != nil {
		t.Fatalf("blocked setup: %v", err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	setRole(t, tx, "owner")
	return tx
}

func setRole(t *testing.T, tx pgx.Tx, role string) {
	t.Helper()
	if _, err := tx.Exec(t.Context(), "SET LOCAL ROLE "+pgx.Identifier{role}.Sanitize()); err != nil {
		t.Fatalf("blocked setup: set role %s: %v", role, err)
	}
}

// fixture runs setup SQL that must work.
func fixture(t *testing.T, tx pgx.Tx, sql string, args ...any) {
	t.Helper()
	if _, err := tx.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("blocked setup: %s: %v", sql, err)
	}
}

// sqlRefused runs sql in its own savepoint and fails unless PostgreSQL refuses it with the SQLSTATE code.
func sqlRefused(t *testing.T, tx pgx.Tx, code, sql string, args ...any) {
	t.Helper()
	sp, err := tx.Begin(t.Context())
	if err != nil {
		t.Fatalf("savepoint: %v", err)
	}
	defer func() { _ = sp.Rollback(t.Context()) }()
	_, err = sp.Exec(t.Context(), sql, args...)
	var pe *pgconn.PgError
	if !errors.As(err, &pe) || pe.Code != code {
		t.Errorf("%s: got %v, want SQLSTATE %s", sql, err, code)
		return
	}
	t.Logf("refused %s: %s", pe.Code, sql)
}

func seedID(t *testing.T, tx pgx.Tx) string {
	t.Helper()
	var id string
	if err := tx.QueryRow(t.Context(), `SELECT id FROM tariffs WHERE valid_from = '2026-11-01'`).Scan(&id); err != nil {
		t.Fatalf("blocked setup: seed tariff: %v", err)
	}
	return id
}

// closeSeed closes the open seed tariff on day and returns its id.
func closeSeed(t *testing.T, tx pgx.Tx, day string) string {
	t.Helper()
	id := seedID(t, tx)
	fixture(t, tx, `UPDATE tariffs SET valid_to = $1::date WHERE id = $2`, day, id)
	return id
}

type tierRow struct {
	tier         int
	upper, price int64 // upper 0 = none
}

var inventedRows = []tierRow{{1, 100, 2000}, {2, 200, 2400}, {3, 400, 3000}, {4, 700, 3600}, {5, 0, 4000}}

// addTariff inserts an invented tariff; to "" is open.
func addTariff(t *testing.T, tx pgx.Tx, from, to string, tiers []tierRow) string {
	t.Helper()
	var id string
	err := tx.QueryRow(t.Context(), `INSERT INTO tariffs (decision, valid_from, valid_to) VALUES ($1, $2::date, NULLIF($3, '')::date) RETURNING id`,
		fixtureSource, from, to).Scan(&id)
	if err != nil {
		t.Fatalf("blocked setup: add tariff %s: %v", from, err)
	}
	for _, r := range tiers {
		var upper *int64
		if r.upper != 0 {
			upper = &r.upper
		}
		fixture(t, tx, `INSERT INTO tariff_tiers (tariff_id, tier, upper_kwh, price) VALUES ($1, $2, $3, $4)`, id, r.tier, upper, r.price)
	}
	return id
}

// addVAT inserts an invented, confirmed VAT rate; to "" is open.
func addVAT(t *testing.T, tx pgx.Tx, bp int, from, to string) string {
	t.Helper()
	var id string
	err := tx.QueryRow(t.Context(), `INSERT INTO vat_rates (rate_bp, valid_from, valid_to, source, confirmed_on)
		VALUES ($1, $2::date, NULLIF($3, '')::date, $4, '2026-12-23') RETURNING id`, bp, from, to, fixtureSource).Scan(&id)
	if err != nil {
		t.Fatalf("blocked setup: add VAT %d from %s: %v", bp, from, err)
	}
	return id
}

// load reads the rates as app, then switches back to owner.
func load(t *testing.T, tx pgx.Tx, p billing.Period) (billing.Rates, error) {
	t.Helper()
	setRole(t, tx, "app")
	defer setRole(t, tx, "owner")
	return billing.LoadRates(t.Context(), tx, p)
}

func tariffIDs(r billing.Rates) []string {
	var ids []string
	for _, tr := range r.Tariffs {
		ids = append(ids, tr.ID)
	}
	return ids
}

func vatIDs(r billing.Rates) []string {
	var ids []string
	for _, v := range r.VAT {
		ids = append(ids, v.ID)
	}
	return ids
}

// AC-6 (loader part), FR-8, FR-10. C-02-002.
func TestRatesLoader(t *testing.T) {
	t.Run("migrated database", func(t *testing.T) {
		tx := ratesTx(t)
		seed := seedID(t, tx)
		r, err := load(t, tx, nov)
		if err != nil || !reflect.DeepEqual(tariffIDs(r), []string{seed}) || len(r.VAT) != 0 {
			t.Fatalf("November: %+v, %v; want the seed tariff and no VAT row, not refused", r, err)
		}
		tr := r.Tariffs[0]
		want := []billing.Tier{{Tier: 1, Upper: 100, Price: 1901}, {Tier: 2, Upper: 200, Price: 2289}, {Tier: 3, Upper: 400, Price: 2894},
			{Tier: 4, Upper: 700, Price: 3456}, {Tier: 5, Price: 3844}}
		if !tr.From.Equal(d(2026, 11, 1)) || !tr.To.IsZero() || !reflect.DeepEqual(tr.Tiers, want) {
			t.Errorf("seed tariff: %+v; want from 2026-11-01, open, tiers %v", tr, want)
		}
		t.Logf("seed tariff %s: %s, tiers %v", tr.ID, tr.Decision, tr.Tiers)
		_, err = load(t, tx, period(d(2026, 10, 15), d(2026, 11, 15)))
		wantReason(t, err, billing.NoTariff, d(2026, 10, 15))
		_, err = load(t, tx, period(d(2027, 1, 1), d(2027, 1, 1)))
		wantReason(t, err, billing.EmptyPeriod, time.Time{})
		_, err = load(t, tx, period(d(2027, 2, 1), d(2027, 1, 1)))
		wantReason(t, err, billing.EmptyPeriod, time.Time{})
	})
	t.Run("VAT rows over the window", func(t *testing.T) {
		tx := ratesTx(t)
		v8 := addVAT(t, tx, 800, "2025-07-01", "2027-01-01")
		v10 := addVAT(t, tx, 1000, "2027-01-01", "")
		for _, c := range []struct {
			name string
			p    billing.Period
			want []string
		}{
			{"November (window all 8%)", nov, []string{v8}},
			{"December (window 8% and 10%)", period(d(2026, 12, 1), d(2027, 1, 1)), []string{v8, v10}},
			{"January (window all 10%)", period(d(2027, 1, 1), d(2027, 2, 1)), []string{v10}},
		} {
			r, err := load(t, tx, c.p)
			if err != nil || !reflect.DeepEqual(vatIDs(r), c.want) {
				t.Errorf("%s: VAT rows %v, %v; want %v", c.name, vatIDs(r), err, c.want)
			}
		}
	})
	t.Run("VAT window partly or not covered is not refused", func(t *testing.T) {
		tx := ratesTx(t)
		v8 := addVAT(t, tx, 800, "2025-07-01", "2027-01-01")
		r, err := load(t, tx, period(d(2026, 12, 1), d(2027, 1, 1)))
		if err != nil || !reflect.DeepEqual(vatIDs(r), []string{v8}) {
			t.Errorf("December, only 8%%: %v, %v; want [%s], not refused", vatIDs(r), err, v8)
		}
		r, err = load(t, tx, period(d(2027, 1, 1), d(2027, 2, 1)))
		if err != nil || len(r.VAT) != 0 || len(r.Tariffs) != 1 {
			t.Errorf("January, no rate: %+v, %v; want the tariff and no VAT row, not refused", r, err)
		}
	})
	t.Run("gap between tariffs", func(t *testing.T) {
		tx := ratesTx(t)
		closeSeed(t, tx, "2030-01-01")
		addTariff(t, tx, "2030-01-10", "", inventedRows)
		_, err := load(t, tx, period(d(2029, 12, 16), d(2030, 1, 16)))
		wantReason(t, err, billing.NoTariff, d(2030, 1, 1))
	})
	t.Run("broken tiers", func(t *testing.T) {
		for _, c := range []struct {
			name  string
			tiers []tierRow
		}{
			{"gap in tier numbers", []tierRow{{1, 100, 1901}, {3, 0, 2289}}},
			{"falling upper limit", []tierRow{{1, 200, 1901}, {2, 100, 2289}, {3, 0, 2894}}},
			{"empty upper before the last tier", []tierRow{{1, 0, 1901}, {2, 200, 2289}}},
			{"single tier", []tierRow{{1, 0, 1901}}},
		} {
			t.Run(c.name, func(t *testing.T) {
				tx := ratesTx(t)
				closeSeed(t, tx, "2030-01-01")
				addTariff(t, tx, "2030-01-01", "", c.tiers)
				_, err := load(t, tx, period(d(2030, 1, 1), d(2030, 2, 1)))
				wantReason(t, err, billing.TariffInvalid, time.Time{})
			})
		}
	})
}

// AC-10 (database part), §4 Duplicates, Permissions and Lifecycle. C-02-002.
func TestRatesGrantsAndImmutability(t *testing.T) {
	t.Run("app reads only", func(t *testing.T) {
		tx := ratesTx(t)
		seed := seedID(t, tx)
		v8 := addVAT(t, tx, 800, "2025-07-01", "2027-01-01")
		setRole(t, tx, "app")
		for _, table := range []string{"tariffs", "tariff_tiers", "vat_rates"} {
			var n int
			if err := tx.QueryRow(t.Context(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
				t.Errorf("app SELECT %s: %v", table, err)
			}
		}
		const denied = "42501"
		sqlRefused(t, tx, denied, `INSERT INTO tariffs (decision, valid_from) VALUES ('x', '2040-01-01')`)
		sqlRefused(t, tx, denied, `INSERT INTO tariff_tiers (tariff_id, tier, upper_kwh, price) VALUES ($1, 9, NULL, 1)`, seed)
		sqlRefused(t, tx, denied, `INSERT INTO vat_rates (rate_bp, valid_from, source, confirmed_on) VALUES (800, '2040-01-01', 'x', '2026-12-23')`)
		sqlRefused(t, tx, denied, `UPDATE tariffs SET valid_to = '2040-01-01' WHERE id = $1`, seed)
		sqlRefused(t, tx, denied, `UPDATE tariff_tiers SET price = 1 WHERE tariff_id = $1`, seed)
		sqlRefused(t, tx, denied, `UPDATE vat_rates SET rate_bp = 1000 WHERE id = $1`, v8)
		sqlRefused(t, tx, denied, `DELETE FROM tariffs WHERE id = $1`, seed)
		sqlRefused(t, tx, denied, `DELETE FROM tariff_tiers WHERE tariff_id = $1`, seed)
		sqlRefused(t, tx, denied, `DELETE FROM vat_rates WHERE id = $1`, v8)
		sqlRefused(t, tx, denied, `TRUNCATE tariffs CASCADE`)
		sqlRefused(t, tx, denied, `TRUNCATE tariff_tiers`)
		sqlRefused(t, tx, denied, `TRUNCATE vat_rates`)
	})
	t.Run("owner: database rules", func(t *testing.T) {
		tx := ratesTx(t)
		addVAT(t, tx, 800, "2025-07-01", "2027-01-01")
		sqlRefused(t, tx, "23P01", `INSERT INTO tariffs (decision, valid_from) VALUES ($1, '2027-01-01')`, fixtureSource) // overlaps the open seed
		sqlRefused(t, tx, "23P01", `INSERT INTO vat_rates (rate_bp, valid_from, valid_to, source, confirmed_on)
			VALUES (1000, '2026-12-01', '2027-02-01', $1, '2026-12-23')`, fixtureSource)
		sqlRefused(t, tx, "23502", `INSERT INTO vat_rates (rate_bp, valid_from, source) VALUES (1000, '2030-01-01', $1)`, fixtureSource)
		sqlRefused(t, tx, "23514", `INSERT INTO vat_rates (rate_bp, valid_from, valid_to, source, confirmed_on)
			VALUES (1000, '2030-01-01', '2030-01-01', $1, '2026-12-23')`, fixtureSource)
		sqlRefused(t, tx, "23514", `INSERT INTO tariffs (decision, valid_from, valid_to) VALUES ($1, '2020-01-01', '2020-01-01')`, fixtureSource)
		sqlRefused(t, tx, "23514", `INSERT INTO vat_rates (rate_bp, valid_from, source, confirmed_on) VALUES (1000, '2030-01-01', ' ', '2026-12-23')`)
		sqlRefused(t, tx, "23514", `INSERT INTO tariffs (decision, valid_from, valid_to) VALUES ('', '2020-01-01', '2020-02-01')`)
	})
	t.Run("owner: no edits but one close", func(t *testing.T) {
		tx := ratesTx(t)
		seed := seedID(t, tx)
		v8 := addVAT(t, tx, 800, "2025-07-01", "2027-01-01")
		const trigger = "P0001"
		sqlRefused(t, tx, trigger, `UPDATE tariff_tiers SET price = 1 WHERE tariff_id = $1 AND tier = 1`, seed)
		sqlRefused(t, tx, trigger, `UPDATE tariff_tiers SET upper_kwh = 101 WHERE tariff_id = $1 AND tier = 1`, seed)
		sqlRefused(t, tx, trigger, `UPDATE tariffs SET valid_from = '2026-10-01' WHERE id = $1`, seed)
		sqlRefused(t, tx, trigger, `UPDATE tariffs SET decision = 'x' WHERE id = $1`, seed)
		sqlRefused(t, tx, trigger, `UPDATE vat_rates SET rate_bp = 1000 WHERE id = $1`, v8)
		sqlRefused(t, tx, trigger, `UPDATE vat_rates SET valid_to = '2027-02-01' WHERE id = $1`, v8) // end already set
		sqlRefused(t, tx, trigger, `DELETE FROM tariff_tiers WHERE tariff_id = $1`, seed)
		sqlRefused(t, tx, trigger, `DELETE FROM tariffs WHERE id = $1`, seed)
		sqlRefused(t, tx, trigger, `DELETE FROM vat_rates WHERE id = $1`, v8)
		sqlRefused(t, tx, trigger, `TRUNCATE tariff_tiers`)
		sqlRefused(t, tx, trigger, `TRUNCATE tariffs CASCADE`)
		sqlRefused(t, tx, trigger, `TRUNCATE vat_rates`)
		// The one allowed change: close the open seed, then add a successor from that day.
		closeSeed(t, tx, "2026-12-17")
		sqlRefused(t, tx, trigger, `UPDATE tariffs SET valid_to = '2026-12-20' WHERE id = $1`, seed) // closed once only
		next := addTariff(t, tx, "2026-12-17", "", inventedRows)
		r, err := load(t, tx, nov)
		if err != nil || !reflect.DeepEqual(tariffIDs(r), []string{seed}) {
			t.Errorf("before the change: tariffs %v, %v; want [%s]", tariffIDs(r), err, seed)
		}
		r, err = load(t, tx, period(d(2026, 12, 1), d(2027, 1, 1)))
		if err != nil || !reflect.DeepEqual(tariffIDs(r), []string{seed, next}) || !r.Tariffs[0].To.Equal(d(2026, 12, 17)) {
			t.Errorf("across the change: %+v, %v; want [%s to 2026-12-17, %s]", r.Tariffs, err, seed, next)
		}
	})
}

// Risk (PLAN-02 §4): dates come back as the same calendar day at midnight in Asia/Ho_Chi_Minh. C-02-002.
func TestRatesDateRoundTrip(t *testing.T) {
	tx := ratesTx(t)
	closeSeed(t, tx, "2027-03-01")
	addTariff(t, tx, "2027-03-01", "", inventedRows)
	addVAT(t, tx, 800, "2027-03-01", "2027-04-01")
	addVAT(t, tx, 1000, "2027-04-01", "")
	r, err := load(t, tx, period(d(2027, 2, 1), d(2027, 4, 1)))
	if err != nil || len(r.Tariffs) != 2 || len(r.VAT) != 2 {
		t.Fatalf("load: %+v, %v; want two tariffs and two VAT rows", r, err)
	}
	same := func(name string, got, want time.Time) {
		t.Helper()
		if !got.Equal(want) || got.Location() != billing.VN || got.Hour() != 0 {
			t.Errorf("%s: %v, want %v (midnight Asia/Ho_Chi_Minh)", name, got, want)
		}
	}
	same("seed tariff end", r.Tariffs[0].To, d(2027, 3, 1))
	same("new tariff start", r.Tariffs[1].From, d(2027, 3, 1))
	same("8% start", r.VAT[0].From, d(2027, 3, 1))
	same("8% end", r.VAT[0].To, d(2027, 4, 1))
	same("10% start", r.VAT[1].From, d(2027, 4, 1))
	t.Logf("seed to %v, new from %v, VAT %v → %v", r.Tariffs[0].To, r.Tariffs[1].From, r.VAT[0].From, r.VAT[1].From)
}

// AC-6 (pricing part), AC-10 (pricing across a tariff change), AC-13 (database cases). C-02-004.
func TestRatesPricing(t *testing.T) {
	price := func(t *testing.T, tx pgx.Tx, m billing.Metered) (billing.Priced, error) {
		t.Helper()
		r, err := load(t, tx, m.Period)
		if err != nil {
			return billing.Priced{}, err
		}
		return billing.PriceTiered(m, billing.Full, r)
	}
	dec := period(d(2026, 12, 1), d(2027, 1, 1))
	jan := period(d(2027, 1, 1), d(2027, 2, 1))
	t.Run("migrated database, no VAT row", func(t *testing.T) {
		tx := ratesTx(t)
		_, err := price(t, tx, billing.Metered{Period: nov, KWh: 120})
		wantReason(t, err, billing.NoVATRate, d(2026, 11, 30))
		_, err = billing.PriceTiered(billing.Metered{Period: period(d(2026, 11, 1), d(2026, 11, 1)), KWh: 1}, billing.Full, billing.Rates{})
		wantReason(t, err, billing.EmptyPeriod, time.Time{})
	})
	t.Run("only the 8% fixture", func(t *testing.T) {
		tx := ratesTx(t)
		seed := seedID(t, tx)
		v8 := addVAT(t, tx, 800, "2025-07-01", "2027-01-01")
		p, err := price(t, tx, billing.Metered{Period: nov, KWh: 120})
		priced(t, "November", p, err, 254_750)
		if err == nil && len(p.Lines) == 1 {
			l := p.Lines[0]
			if l.TariffID != seed || l.VATRateID != v8 || l.Basis != billing.Full || len(l.Tiers) != 2 {
				t.Errorf("November line: tariff %s, VAT rate %s, basis %+v, %d tier rows; want %s, %s, full quota, 2", l.TariffID, l.VATRateID, l.Basis, len(l.Tiers), seed, v8)
			}
		}
		// December: the window 2026-12-31 to 2027-01-07 has 8% only on its first day.
		p, err = price(t, tx, billing.Metered{Period: dec, KWh: 120})
		want := []billing.PreviewAmount{{VATRateID: v8, VATBP: 800, Amount: 254_750}}
		if err != nil || p.Hold != billing.VATDateUnconfirmed || !reflect.DeepEqual(p.Preview, want) || !p.Uncovered.Equal(d(2027, 1, 1)) {
			t.Errorf("December, no date: %+v, %v; want held vat_date_unconfirmed, preview %v, first day without a rate 2027-01-01", p, err, want)
		} else {
			t.Logf("December, no date: held %s, preview %v, no rate from %s", p.Hold, p.Preview, p.Uncovered.Format(time.DateOnly))
		}
		_, err = price(t, tx, billing.Metered{Period: dec, KWh: 120, ReconciliationDate: d(2027, 1, 3)})
		wantReason(t, err, billing.NoVATRate, d(2027, 1, 3))
		p, err = price(t, tx, billing.Metered{Period: dec, KWh: 120, ReconciliationDate: d(2026, 12, 31)})
		priced(t, "December, reconciliation date 2026-12-31", p, err, 254_750)
		if err == nil && p.VATFrom != billing.FromReconciliationDate {
			t.Errorf("December, 2026-12-31: VAT from %q, want the reconciliation date", p.VATFrom)
		}
		// January 2027: no day of the window has a rate.
		_, err = price(t, tx, billing.Metered{Period: jan, KWh: 120})
		wantReason(t, err, billing.NoVATRate, d(2027, 1, 31))
		_, err = price(t, tx, billing.Metered{Period: jan, KWh: 120, ReconciliationDate: d(2027, 2, 3)})
		wantReason(t, err, billing.NoVATRate, d(2027, 2, 3))
		_, err = price(t, tx, billing.Metered{Period: jan, KWh: 120, ReconciliationDate: d(2027, 2, 8)})
		wantReason(t, err, billing.InvalidVATDate, time.Time{})
	})
	t.Run("successor tariff", func(t *testing.T) {
		tx := ratesTx(t)
		addVAT(t, tx, 800, "2025-07-01", "2027-01-01")
		seed := closeSeed(t, tx, "2026-12-17")
		next := addTariff(t, tx, "2026-12-17", "", inventedRows)
		p, err := price(t, tx, billing.Metered{Period: nov, KWh: 120})
		priced(t, "before the change", p, err, 254_750)
		if err == nil && p.Lines[0].TariffID != seed {
			t.Errorf("before the change: tariff %s, want %s", p.Lines[0].TariffID, seed)
		}
		p, err = price(t, tx, billing.Metered{Period: dec, KWh: 101, ReconciliationDate: d(2026, 12, 31)})
		priced(t, "across the change (213,011)", p, err, 107_241, 105_770)
		if err == nil && len(p.Lines) == 2 && (p.Lines[0].TariffID != seed || p.Lines[1].TariffID != next) {
			t.Errorf("across the change: tariffs %s, %s; want %s, %s", p.Lines[0].TariffID, p.Lines[1].TariffID, seed, next)
		}
	})
}
