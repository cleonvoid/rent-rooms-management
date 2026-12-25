package acceptance

// SPEC-02 acceptance tests for the pure calculations (PLAN-02 §1). Rates are Go values here; rates_test.go reads them from
// PostgreSQL. Every expected amount is copied from SPEC-02 §3 and §7 or domain.md §5, or computed by hand, never by the code
// under test. Every VAT rate is an invented test fixture until DEC-6 is confirmed.

import (
	"errors"
	"math"
	"math/big"
	"reflect"
	"testing"
	"time"

	"github.com/cleonvoid/rent-rooms-management/internal/billing"
)

var d = billing.Date

func period(from, to time.Time) billing.Period { return billing.Period{From: from, To: to} }

func boolp(b bool) *bool { return &b }

// Invented value fixtures, with the seeded Decision 2892 tiers.
var (
	seedTiers = []billing.Tier{{Tier: 1, Upper: 100, Price: 1901}, {Tier: 2, Upper: 200, Price: 2289}, {Tier: 3, Upper: 400, Price: 2894},
		{Tier: 4, Upper: 700, Price: 3456}, {Tier: 5, Price: 3844}}
	inventedTiers = []billing.Tier{{Tier: 1, Upper: 100, Price: 2000}, {Tier: 2, Upper: 200, Price: 2400}, {Tier: 3, Upper: 400, Price: 3000},
		{Tier: 4, Upper: 700, Price: 3600}, {Tier: 5, Price: 4000}}
	vat8  = billing.VATRate{ID: "vat-8", BP: 800, From: d(2025, 7, 1), To: d(2027, 1, 1), Source: "TEST FIXTURE (invented)"}
	vat10 = billing.VATRate{ID: "vat-10", BP: 1000, From: d(2027, 1, 1), Source: "TEST FIXTURE (invented)"}
)

// seedOnly is the seed tariff, open, with 8% and 10%.
func seedOnly() billing.Rates {
	return billing.Rates{Tariffs: []billing.Tariff{{ID: "seed", From: d(2026, 11, 1), Tiers: seedTiers}}, VAT: []billing.VATRate{vat8, vat10}}
}

// split is the seed tariff closed on change, followed by the invented tariff.
func split(change time.Time) billing.Rates {
	return billing.Rates{Tariffs: []billing.Tariff{
		{ID: "seed", From: d(2026, 11, 1), To: change, Tiers: seedTiers},
		{ID: "invented", From: change, Tiers: inventedTiers},
	}, VAT: []billing.VATRate{vat8, vat10}}
}

var nov = period(d(2026, 11, 1), d(2026, 12, 1)) // window 2026-11-30 to 2026-12-07, all 8%

// wantReason fails unless err is a billing refusal with the reason and, when day isn't zero, the day.
func wantReason(t *testing.T, err error, reason billing.Reason, day time.Time) {
	t.Helper()
	var e *billing.Error
	if !errors.As(err, &e) {
		t.Errorf("got error %v, want %s %v", err, reason, day.Format(time.DateOnly))
		return
	}
	if e.Reason != reason || (!day.IsZero() && !e.Day.Equal(day)) {
		t.Errorf("got %s %s, want %s %s", e.Reason, e.Day.Format(time.DateOnly), reason, day.Format(time.DateOnly))
	}
}

// amounts returns each line's amount.
func amounts(p billing.Priced) []int64 {
	var a []int64
	for _, l := range p.Lines {
		a = append(a, l.Amount)
	}
	return a
}

func beforeVAT(p billing.Priced) []int64 {
	var a []int64
	for _, l := range p.Lines {
		a = append(a, l.BeforeVAT)
	}
	return a
}

// priced fails unless the result is priced, not held, with these line amounts and their sum.
func priced(t *testing.T, name string, p billing.Priced, err error, want ...int64) {
	t.Helper()
	if err != nil {
		t.Errorf("%s: %v", name, err)
		return
	}
	var sum int64
	for _, w := range want {
		sum += w
	}
	if p.Hold != "" || !reflect.DeepEqual(amounts(p), want) || p.Amount != sum {
		t.Errorf("%s: hold %q, lines %v, amount %d; want lines %v, amount %d", name, p.Hold, amounts(p), p.Amount, want, sum)
		return
	}
	t.Logf("%s: lines %v (before VAT %v), amount %d", name, amounts(p), beforeVAT(p), p.Amount)
}

// AC-1 (amounts for a given basis): the four golden tests, each run twice. C-02-004.
func TestTieredPricing(t *testing.T) {
	for _, c := range []struct {
		kwh, quarters, before, after int64
	}{
		{120, 4, 235_880, 254_750},
		{120, 1, 318_570, 344_056},
		{80, 2, 163_720, 176_818},
		{350, 4, 853_100, 921_348},
	} {
		m := billing.Metered{Period: nov, KWh: c.kwh}
		b := billing.Basis{Quarters: c.quarters}
		first, err := billing.PriceTiered(m, b, seedOnly())
		priced(t, "golden", first, err, c.after)
		if err != nil || len(first.Lines) != 1 {
			continue
		}
		l := first.Lines[0]
		if l.BeforeVAT != c.before || l.VATBP != 800 || l.Code != billing.CodeMeteredTiered || l.TariffID != "seed" || l.VATRateID != "vat-8" ||
			l.Basis != b || first.VATFrom != billing.FromWindow || !l.ReconciliationDate.IsZero() {
			t.Errorf("%d kWh, %d quarters: line %+v; want before VAT %d at 800 bp, the seed tariff, the 8%% rate, from the window", c.kwh, c.quarters, l, c.before)
		}
		if l.VATWindow != period(d(2026, 11, 30), d(2026, 12, 8)) {
			t.Errorf("VAT window %v, want [2026-11-30, 2026-12-08)", l.VATWindow)
		}
		again, err := billing.PriceTiered(m, b, seedOnly())
		if err != nil || !reflect.DeepEqual(first, again) {
			t.Errorf("%d kWh, %d quarters: second run differs: %+v, %v", c.kwh, c.quarters, again, err)
		}
	}
	// Two-room example (domain.md §5): before VAT 318,570 + 245,580 = 564,150 against 534,760 on one meter.
	for _, c := range []struct{ kwh, quarters, before int64 }{{120, 1, 318_570}, {120, 3, 245_580}, {240, 4, 534_760}} {
		p, err := billing.PriceTiered(billing.Metered{Period: nov, KWh: c.kwh}, billing.Basis{Quarters: c.quarters}, seedOnly())
		if err != nil || !reflect.DeepEqual(beforeVAT(p), []int64{c.before}) {
			t.Errorf("two rooms: %d kWh at %d quarters: before VAT %v, %v; want %d", c.kwh, c.quarters, beforeVAT(p), err, c.before)
		}
	}
}

// AC-2, and the negative quota of AC-12. C-02-004.
func TestTierBoundaries(t *testing.T) {
	for _, c := range []struct{ kwh, before, after int64 }{
		{0, 0, 0}, {100, 190_100, 205_308}, {101, 192_389, 207_780}, {200, 419_000, 452_520},
		{400, 997_800, 1_077_624}, {700, 2_034_600, 2_197_368}, {701, 2_038_444, 2_201_520},
	} {
		p, err := billing.PriceTiered(billing.Metered{Period: nov, KWh: c.kwh}, billing.Full, seedOnly())
		priced(t, "quota 1", p, err, c.after)
		if err == nil && !reflect.DeepEqual(beforeVAT(p), []int64{c.before}) {
			t.Errorf("%d kWh: before VAT %v, want %d", c.kwh, beforeVAT(p), c.before)
		}
	}
	// 5 people: limits 125, 250, 500, 875. 1000 kWh uses all five tiers.
	p, err := billing.PriceTiered(billing.Metered{Period: nov, KWh: 1000}, billing.Basis{Quarters: 5}, seedOnly())
	priced(t, "5 people, 1000 kWh", p, err, 3_265_650)
	if err == nil && len(p.Lines) == 1 {
		var limits []string
		for _, r := range p.Lines[0].Tiers {
			if r.Limit != nil {
				limits = append(limits, r.Limit.RatString())
			}
		}
		if !reflect.DeepEqual(limits, []string{"125", "250", "500", "875"}) || len(p.Lines[0].Tiers) != 5 {
			t.Errorf("5 people: tier limits %v over %d tiers, want [125 250 500 875] over 5", limits, len(p.Lines[0].Tiers))
		}
	}
	_, err = billing.PriceTiered(billing.Metered{Period: nov, KWh: 100}, billing.Basis{Quarters: -1}, seedOnly())
	wantReason(t, err, billing.InvalidInput, time.Time{})
	_, err = billing.PriceTiered(billing.Metered{Period: nov, KWh: -1}, billing.Full, seedOnly())
	wantReason(t, err, billing.InvalidInput, time.Time{})
}

// AC-5 (tariff-priced lines and final prices). C-02-004.
func TestTariffSplit(t *testing.T) {
	// 2026-11-16 to 2026-12-16, 120 kWh, quota 1, invented tariff from 2026-12-01: 15 days each.
	nd := period(d(2026, 11, 16), d(2026, 12, 16))
	p, err := billing.PriceTiered(billing.Metered{Period: nd, KWh: 120}, billing.Full, split(d(2026, 12, 1)))
	priced(t, "even split", p, err, 127_375, 133_920)
	if err == nil && len(p.Lines) == 2 {
		if !reflect.DeepEqual(beforeVAT(p), []int64{117_940, 124_000}) || p.Lines[0].TariffID != "seed" || p.Lines[1].TariffID != "invented" ||
			p.Lines[0].Period != period(d(2026, 11, 16), d(2026, 12, 1)) || p.Lines[1].Period != period(d(2026, 12, 1), d(2026, 12, 16)) {
			t.Errorf("even split lines: %+v", p.Lines)
		}
	}
	// Uneven: 2026-12-01 to 2027-01-01, 101 kWh, invented tariff from 2026-12-17 (16 + 15 days), reconciliation date 2026-12-31.
	dec := period(d(2026, 12, 1), d(2027, 1, 1))
	p, err = billing.PriceTiered(billing.Metered{Period: dec, KWh: 101, ReconciliationDate: d(2026, 12, 31)}, billing.Full, split(d(2026, 12, 17)))
	priced(t, "uneven split (213,011, not 213,012)", p, err, 107_241, 105_770)
	if err == nil && p.VATFrom != billing.FromReconciliationDate {
		t.Errorf("uneven split: VAT from %q, want the reconciliation date", p.VATFrom)
	}
	// Final prices never split: 1 kWh at a final 3,001 stays one line of 3,001 (two halves would give 3,002).
	fl, err := billing.FlatLine(nd, 1, 3001)
	if err != nil || fl.Amount != 3001 || fl.VATBP != 0 || fl.Period != nd {
		t.Errorf("flat line across the change: %+v, %v; want one line of 3,001 with no VAT", fl, err)
	}
	rl, err := billing.RoomLine(nd, 50_000)
	if err != nil || rl.Amount != 50_000 || rl.Period != nd {
		t.Errorf("per-room line across the change: %+v, %v; want one line of 50,000", rl, err)
	}
	t.Logf("flat 1 kWh at 3,001: %d; per room: %d", fl.Amount, rl.Amount)
}

// AC-13 with value fixtures. C-02-004. The database cases with only the 8% fixture are in TestRatesPricing.
func TestVATWindow(t *testing.T) {
	if w := billing.VATWindow(period(d(2026, 12, 16), d(2027, 1, 16))); w != period(d(2027, 1, 15), d(2027, 1, 23)) {
		t.Errorf("VAT window of 2026-12-16 to 2027-01-16: %v, want [2027-01-15, 2027-01-23)", w)
	}
	if w := billing.VATWindow(period(d(2026, 12, 1), d(2027, 1, 1))); w != period(d(2026, 12, 31), d(2027, 1, 8)) {
		t.Errorf("VAT window of December: %v, want [2026-12-31, 2027-01-08)", w)
	}
	// Window wholly at 10%: one line.
	mid := period(d(2026, 12, 16), d(2027, 1, 16))
	p, err := billing.PriceTiered(billing.Metered{Period: mid, KWh: 120}, billing.Full, seedOnly())
	priced(t, "window wholly at 10%", p, err, 259_468)
	if err == nil && (p.VATFrom != billing.FromWindow || len(p.Lines) != 1 || p.Lines[0].VATRateID != "vat-10") {
		t.Errorf("window wholly at 10%%: %+v", p)
	}
	// Window holding 8% and 10%, no date: held, with a preview at each rate.
	dec := period(d(2026, 12, 1), d(2027, 1, 1))
	p, err = billing.PriceTiered(billing.Metered{Period: dec, KWh: 120}, billing.Full, seedOnly())
	wantPreview := []billing.PreviewAmount{{VATRateID: "vat-8", VATBP: 800, Amount: 254_750}, {VATRateID: "vat-10", VATBP: 1000, Amount: 259_468}}
	if err != nil || p.Hold != billing.VATDateUnconfirmed || len(p.Lines) != 0 || p.Amount != 0 ||
		!reflect.DeepEqual(p.Preview, wantPreview) || !p.Uncovered.IsZero() {
		t.Errorf("8%% and 10%% window, no date: %+v, %v; want held vat_date_unconfirmed with preview %v", p, err, wantPreview)
	} else {
		t.Logf("8%% and 10%% window, no date: held %s, preview %v", p.Hold, p.Preview)
	}
	// Reconciliation dates.
	for _, c := range []struct {
		date time.Time
		want int64
		id   string
	}{{d(2026, 12, 31), 254_750, "vat-8"}, {d(2027, 1, 3), 259_468, "vat-10"}} {
		p, err := billing.PriceTiered(billing.Metered{Period: dec, KWh: 120, ReconciliationDate: c.date}, billing.Full, seedOnly())
		priced(t, "reconciliation date "+c.date.Format(time.DateOnly), p, err, c.want)
		if err == nil && (p.VATFrom != billing.FromReconciliationDate || p.Lines[0].VATRateID != c.id || !p.Lines[0].ReconciliationDate.Equal(c.date)) {
			t.Errorf("reconciliation date %s: %+v; want VAT rate %s, marked as from the reconciliation date", c.date.Format(time.DateOnly), p, c.id)
		}
	}
	for _, date := range []time.Time{d(2026, 12, 30), d(2027, 1, 8)} {
		_, err := billing.PriceTiered(billing.Metered{Period: dec, KWh: 120, ReconciliationDate: date}, billing.Full, seedOnly())
		wantReason(t, err, billing.InvalidVATDate, time.Time{})
	}
	// A single-rate window still checks the date first.
	_, err = billing.PriceTiered(billing.Metered{Period: mid, KWh: 120, ReconciliationDate: d(2027, 1, 23)}, billing.Full, seedOnly())
	wantReason(t, err, billing.InvalidVATDate, time.Time{})
	// A flat electricity line in the same period gets no VAT.
	fl, err := billing.FlatLine(dec, 120, 3500)
	if err != nil || fl.VATBP != 0 || fl.Amount != 420_000 {
		t.Errorf("flat line in December: %+v, %v; want 420,000 with no VAT", fl, err)
	}
}

// AC-7. C-02-003.
func TestRent(t *testing.T) {
	jan, feb, apr := d(2027, 1, 1), d(2027, 2, 1), d(2027, 4, 1)
	for _, c := range []struct {
		name            string
		month           time.Time
		rent            int64
		moveIn, moveOut time.Time
		days, want      int64
	}{
		{"full month", jan, 3_000_000, d(2026, 6, 1), time.Time{}, 31, 3_000_000},
		{"full month, move-out on the 1st of the next", jan, 3_000_000, d(2026, 6, 1), feb, 31, 3_000_000},
		{"move-in 2027-01-16", jan, 3_000_000, d(2027, 1, 16), time.Time{}, 16, 1_548_387},
		{"move-out 2027-01-16", jan, 3_000_000, d(2026, 6, 1), d(2027, 1, 16), 15, 1_451_613},
		{"30-day month", apr, 3_000_000, d(2027, 4, 11), time.Time{}, 20, 2_000_000},
		{"February 2028 (leap)", d(2028, 2, 1), 3_000_000, d(2028, 2, 15), time.Time{}, 15, 1_551_724},
		{"February 2027", feb, 3_000_000, d(2027, 2, 15), time.Time{}, 14, 1_500_000},
		{"exactly .5 rounds up", feb, 2_800_014, d(2027, 2, 28), time.Time{}, 1, 100_001},
	} {
		l, err := billing.Rent(c.month, c.rent, c.moveIn, c.moveOut)
		if err != nil || l.Amount != c.want || l.Quantity == nil || l.Quantity.Cmp(big.NewRat(c.days, 1)) != 0 || l.VATBP != 0 || l.Code != billing.CodeRent {
			t.Errorf("%s: %+v, %v; want %d days, %d", c.name, l, err, c.days, c.want)
			continue
		}
		t.Logf("%s: %d days → %d", c.name, c.days, l.Amount)
	}
}

// AC-8. C-02-003.
func TestUsage(t *testing.T) {
	if u, err := billing.Usage(1200, 1350); err != nil || u != 150 {
		t.Errorf("1200 → 1350: %d, %v; want 150", u, err)
	}
	if u, err := billing.Usage(1350, 1350); err != nil || u != 0 {
		t.Errorf("equal readings: %d, %v; want 0", u, err)
	}
	_, err := billing.Usage(1350, 1349)
	wantReason(t, err, billing.ReadingBelowPrevious, time.Time{})
	if u, err := billing.UsageReplaced(1340, 1400, 0, 25); err != nil || u != 85 {
		t.Errorf("replacement: %d, %v; want 85", u, err)
	}
	_, err = billing.UsageReplaced(1340, 1339, 0, 25)
	wantReason(t, err, billing.ReadingBelowPrevious, time.Time{})
	_, err = billing.UsageReplaced(1340, 1400, 10, 9)
	wantReason(t, err, billing.ReadingBelowPrevious, time.Time{})
}

// AC-9. C-02-003.
func TestFinalPriceLines(t *testing.T) {
	jan := period(d(2027, 1, 1), d(2027, 2, 1))
	people := []billing.Count{{From: d(2026, 12, 1), To: d(2027, 1, 20), N: 3}, {From: d(2027, 1, 20), N: 2}}
	var lines []billing.Line
	check := func(name string, l billing.Line, err error, code string, want int64) {
		t.Helper()
		if err != nil || l.Amount != want || l.BeforeVAT != want || l.VATBP != 0 || l.Code != code {
			t.Errorf("%s: %+v, %v; want %s %d with no VAT", name, l, err, code, want)
			return
		}
		lines = append(lines, l)
		t.Logf("%s: %d", name, l.Amount)
	}
	l, err := billing.FlatLine(jan, 150, 3500)
	check("flat 150 kWh at 3,500", l, err, billing.CodeMeteredFlat, 525_000)
	l, err = billing.RoomLine(jan, 100_000)
	check("per room", l, err, billing.CodePerRoom, 100_000)
	l, err = billing.PerPersonLine(jan, 50_000, people)
	check("per person, 3 then 2 from 2027-01-20", l, err, billing.CodePerPerson, 100_000)
	l, err = billing.PerVehicleLine(jan, 70_000, people)
	check("per vehicle, 3 then 2 from 2027-01-20", l, err, billing.CodePerVehicle, 140_000)
	l, err = billing.RoomLine(jan, 0)
	check("price 0", l, err, billing.CodePerRoom, 0)
	l, err = billing.PerPersonLine(jan, 50_000, []billing.Count{{From: d(2026, 12, 1), N: 0}})
	check("0 occupants", l, err, billing.CodePerPerson, 0)
	if total, err := billing.Total(lines...); err != nil || total != 865_000 {
		t.Errorf("total of %d lines: %d, %v; want 865,000", len(lines), total, err)
	}
}

// AC-11. C-02-003.
func TestOverflow(t *testing.T) {
	jan := period(d(2027, 1, 1), d(2027, 2, 1))
	_, err := billing.FlatLine(jan, 1<<40, 1<<40)
	wantReason(t, err, billing.AmountTooLarge, time.Time{})
	_, err = billing.PerPersonLine(jan, math.MaxInt64, []billing.Count{{From: d(2026, 1, 1), N: 2}})
	wantReason(t, err, billing.AmountTooLarge, time.Time{})
	_, err = billing.Round(new(big.Rat).SetFrac(new(big.Int).Lsh(big.NewInt(1), 70), big.NewInt(1)))
	wantReason(t, err, billing.AmountTooLarge, time.Time{})
	half := billing.Line{Amount: math.MaxInt64/2 + 1}
	_, err = billing.Total(half, half)
	wantReason(t, err, billing.AmountTooLarge, time.Time{})
	if n, err := billing.Round(big.NewRat(5, 2)); err != nil || n != 3 {
		t.Errorf("Round(2.5) = %d, %v; want 3", n, err)
	}
}

// AC-12 (all but the negative quota, which is in TestTierBoundaries) and FR-10 for the final-price functions. C-02-003.
func TestInvalidInput(t *testing.T) {
	jan := period(d(2027, 1, 1), d(2027, 2, 1))
	one := []billing.Count{{From: d(2026, 1, 1), N: 1}}
	var err error
	_, err = billing.FlatLine(jan, 10, -1)
	wantReason(t, err, billing.InvalidInput, time.Time{})
	_, err = billing.FlatLine(jan, -1, 10)
	wantReason(t, err, billing.InvalidInput, time.Time{})
	_, err = billing.RoomLine(jan, -1)
	wantReason(t, err, billing.InvalidInput, time.Time{})
	_, err = billing.PerPersonLine(jan, -1, one)
	wantReason(t, err, billing.InvalidInput, time.Time{})
	_, err = billing.PerVehicleLine(jan, 10, []billing.Count{{From: d(2026, 1, 1), N: -1}})
	wantReason(t, err, billing.InvalidInput, time.Time{})
	_, err = billing.Rent(d(2027, 1, 1), -1, d(2026, 1, 1), time.Time{})
	wantReason(t, err, billing.InvalidInput, time.Time{})
	_, err = billing.Rent(d(2027, 1, 1), 3_000_000, d(2027, 1, 20), d(2027, 1, 10))
	wantReason(t, err, billing.InvalidInput, time.Time{})
	_, err = billing.Usage(-1, 5)
	wantReason(t, err, billing.InvalidInput, time.Time{})
	_, err = billing.UsageReplaced(-1, 5, 0, 1)
	wantReason(t, err, billing.InvalidInput, time.Time{})
	// Dates must be midnight in Asia/Ho_Chi_Minh.
	_, err = billing.RoomLine(period(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), d(2027, 2, 1)), 10)
	wantReason(t, err, billing.InvalidInput, time.Time{})
	_, err = billing.RoomLine(period(d(2027, 1, 1).Add(time.Hour), d(2027, 2, 1)), 10)
	wantReason(t, err, billing.InvalidInput, time.Time{})
	// FR-10.
	_, err = billing.RoomLine(period(d(2027, 1, 1), d(2027, 1, 1)), 10)
	wantReason(t, err, billing.EmptyPeriod, time.Time{})
	_, err = billing.FlatLine(period(d(2027, 2, 1), d(2027, 1, 1)), 1, 10)
	wantReason(t, err, billing.EmptyPeriod, time.Time{})
	// no_count: nothing covers the last day, or two counts overlap on it.
	_, err = billing.PerPersonLine(jan, 10, []billing.Count{{From: d(2026, 1, 1), To: d(2027, 1, 31), N: 1}})
	wantReason(t, err, billing.NoCount, time.Time{})
	_, err = billing.PerVehicleLine(jan, 10, []billing.Count{{From: d(2026, 1, 1), N: 1}, {From: d(2027, 1, 20), N: 2}})
	wantReason(t, err, billing.NoCount, time.Time{})
}

// Comparison fixtures: 120 kWh in November 2026 at 8%.
var (
	lease11 = billing.Room{Category: billing.Student, FullyDeclared: boolp(false), LeaseStart: d(2026, 6, 1), PlannedEnd: d(2027, 5, 1)}
	family  = billing.Room{Category: billing.Family, FullyDeclared: boolp(true), DeclaredPeople: 4, LeaseStart: d(2026, 1, 1)}
)

func declared(c billing.Category, people int64) billing.Room {
	return billing.Room{Category: c, FullyDeclared: boolp(true), DeclaredPeople: people, LeaseStart: d(2026, 1, 1)}
}

// AC-1 (cases chosen from room facts), DEC-5. C-02-005.
func TestComparisonGolden(t *testing.T) {
	for _, c := range []struct {
		name string
		room billing.Room
		kwh  int64
		want int64
	}{
		{"family, 120 kWh", family, 120, 254_750},
		{"student, 1 declared", declared(billing.Student, 1), 120, 344_056},
		{"worker, 2 declared", declared(billing.Worker, 2), 80, 176_818},
		{"family, 350 kWh", family, 350, 921_348},
	} {
		m := billing.Metered{Period: nov, KWh: c.kwh}
		p, err := billing.Compare(m, c.room, seedOnly())
		priced(t, c.name, p, err, c.want)
	}
	for _, c := range []struct {
		room   billing.Room
		kwh    int64
		before int64
	}{{declared(billing.Student, 1), 120, 318_570}, {declared(billing.Student, 3), 120, 245_580}, {family, 240, 534_760}} {
		p, err := billing.Compare(billing.Metered{Period: nov, KWh: c.kwh}, c.room, seedOnly())
		if err != nil || !reflect.DeepEqual(beforeVAT(p), []int64{c.before}) {
			t.Errorf("two rooms: %+v: before VAT %v, %v; want %d", c.room, beforeVAT(p), err, c.before)
		}
	}
}

// AC-3, DEC-4. C-02-005.
func TestComparisonCases(t *testing.T) {
	feb := period(d(2027, 2, 1), d(2027, 3, 1))
	noEnd := func(r billing.Room) billing.Room { r.PlannedEnd = time.Time{}; return r }
	lease := func(r billing.Room, start, end time.Time) billing.Room {
		r.LeaseStart, r.PlannedEnd = start, end
		return r
	}
	notDeclared := billing.Room{Category: billing.Worker, FullyDeclared: boolp(false)}
	blank := declared(billing.Student, 2)
	blank.FullyDeclared = nil
	changed := declared(billing.Student, 2)
	changed.DeclaredPeopleChanged = true
	familyChanged := family // Q-8 holds every category, families included, until EVN's treatment is confirmed
	familyChanged.DeclaredPeopleChanged = true
	short := lease(declared(billing.Student, 2), d(2026, 6, 1), d(2027, 5, 1))
	tier2 := billing.Basis{Tier2All: true}
	for _, c := range []struct {
		name  string
		room  billing.Room
		p     billing.Period
		basis billing.Basis
		hold  billing.Reason
	}{
		{"family", family, nov, billing.Full, ""},
		{"student, 1 declared", declared(billing.Student, 1), nov, billing.Basis{Quarters: 1}, ""},
		{"worker, 5 declared", declared(billing.Worker, 5), nov, billing.Basis{Quarters: 5}, ""},
		{"other renter outside a family", declared(billing.Other, 2), nov, billing.Basis{}, billing.CaseUnconfirmed},
		{"lease 11 months, can't declare", lease11, nov, tier2, ""},
		{"lease exactly 12 months, can't declare", lease(lease11, d(2026, 6, 1), d(2027, 6, 1)), nov, billing.Basis{}, billing.CaseUnconfirmed},
		{"short lease, fully declared", short, nov, billing.Basis{Quarters: 2}, ""},
		{"no planned end, can't declare", noEnd(lease11), nov, billing.Basis{}, billing.LeaseUnknown},
		{"no planned end, family", noEnd(family), nov, billing.Full, ""},
		{"no planned end, fully declared", noEnd(declared(billing.Student, 3)), nov, billing.Basis{Quarters: 3}, ""},
		{"2027-01-31 to 2028-01-31, can't declare", lease(notDeclared, d(2027, 1, 31), d(2028, 1, 31)), feb, billing.Basis{}, billing.CaseUnconfirmed},
		{"2028-02-29 to 2029-02-28, can't declare", lease(notDeclared, d(2028, 2, 29), d(2029, 2, 28)), period(d(2028, 3, 1), d(2028, 4, 1)), billing.Basis{}, billing.CaseUnconfirmed},
		{"2028-02-29 to 2029-02-27, can't declare", lease(notDeclared, d(2028, 2, 29), d(2029, 2, 27)), period(d(2028, 3, 1), d(2028, 4, 1)), tier2, ""},
		{"blank declaration", blank, nov, billing.Basis{}, billing.DeclarationUnknown},
		{"unknown category", billing.Room{FullyDeclared: boolp(true), DeclaredPeople: 2}, nov, billing.Basis{}, billing.CategoryUnknown},
		{"declared people changed", changed, nov, billing.Basis{}, billing.DeclaredPeopleChanged},
		{"family, declared people changed mid-period", familyChanged, nov, billing.Basis{}, billing.DeclaredPeopleChanged},
		{"fully declared, zero people", declared(billing.Student, 0), nov, billing.Basis{}, billing.ZeroQuota},
		{"irregular period, quarters", declared(billing.Student, 2), period(d(2026, 11, 15), d(2026, 12, 16)), billing.Basis{}, billing.PeriodNotRegular},
		{"irregular period, full quota", family, period(d(2026, 11, 15), d(2026, 12, 16)), billing.Basis{}, billing.PeriodNotRegular},
		{"irregular period, tier 2 for all", lease11, period(d(2026, 11, 15), d(2026, 12, 16)), tier2, ""},
	} {
		basis, hold, err := billing.ComparisonBasis(c.room, c.p)
		if err != nil || hold != c.hold || (c.hold == "" && basis != c.basis) {
			t.Errorf("%s: basis %+v, hold %q, %v; want basis %+v, hold %q", c.name, basis, hold, err, c.basis, c.hold)
			continue
		}
		t.Logf("%s: basis %+v, hold %q", c.name, basis, hold)
	}
	// Tier 2 for all, 120 kWh, 8%: 296,654.
	p, err := billing.Compare(billing.Metered{Period: nov, KWh: 120}, lease11, seedOnly())
	priced(t, "lease 11 months, tier 2 for all", p, err, 296_654)
	// A held comparison has no amount, so it holds the metered_tiered charge that uses it.
	charge, err := billing.Compare(billing.Metered{Period: nov, KWh: 120}, declared(billing.Student, 0), seedOnly())
	if err != nil || charge.Hold != billing.ZeroQuota || len(charge.Lines) != 0 || charge.Amount != 0 {
		t.Errorf("comparison with zero quota: %+v, %v; want held zero_quota", charge, err)
	}
	// DEC-4: 12 calendar months with end-of-month clamping, not AddDate.
	for _, c := range []struct{ from, want time.Time }{
		{d(2028, 2, 29), d(2029, 2, 28)}, {d(2027, 1, 31), d(2028, 1, 31)}, {d(2026, 6, 1), d(2027, 6, 1)},
	} {
		if got := billing.AddMonths(c.from, 12); !got.Equal(c.want) {
			t.Errorf("AddMonths(%s, 12) = %s, want %s", c.from.Format(time.DateOnly), got.Format(time.DateOnly), c.want.Format(time.DateOnly))
		}
	}
	if got := billing.AddMonths(d(2027, 1, 31), 1); !got.Equal(d(2027, 2, 28)) {
		t.Errorf("AddMonths(2027-01-31, 1) = %s, want 2027-02-28", got.Format(time.DateOnly))
	}
}

// AC-3 (regular-month rule on its own). C-02-005.
func TestRegularMonth(t *testing.T) {
	for _, run := range [][]time.Time{
		{d(2027, 1, 31), d(2027, 2, 28), d(2027, 3, 31), d(2027, 4, 30)},
		{d(2027, 1, 28), d(2027, 2, 28), d(2027, 3, 28)},
		{d(2026, 11, 16), d(2026, 12, 16), d(2027, 1, 16)},
	} {
		for i := 1; i < len(run); i++ {
			if !billing.RegularMonth(period(run[i-1], run[i])) {
				t.Errorf("%s → %s: not regular, want regular", run[i-1].Format(time.DateOnly), run[i].Format(time.DateOnly))
			}
		}
	}
	for _, p := range []billing.Period{
		period(d(2026, 12, 1), d(2027, 1, 1)), period(d(2027, 2, 28), d(2027, 3, 28)), period(d(2027, 1, 31), d(2027, 2, 28)),
	} {
		if !billing.RegularMonth(p) {
			t.Errorf("%v: not regular, want regular", p)
		}
	}
	for _, p := range []billing.Period{
		period(d(2026, 11, 15), d(2026, 12, 16)), period(d(2027, 1, 15), d(2027, 1, 31)), period(d(2027, 1, 1), d(2027, 3, 1)),
	} {
		if billing.RegularMonth(p) {
			t.Errorf("%v: regular, want not regular", p)
		}
	}
}

// AC-4. C-02-005.
func TestRoomCheck(t *testing.T) {
	cmp, err := billing.Compare(billing.Metered{Period: nov, KWh: 120}, family, seedOnly())
	if err != nil {
		t.Fatalf("comparison: %v", err)
	}
	for _, c := range []struct {
		flat, excess int64
		higher       bool
	}{{254_751, 1, true}, {254_750, 0, false}, {200_000, 0, false}} {
		r, err := billing.RoomCheck(c.flat, cmp)
		if err != nil || r.Flat != c.flat || r.Comparison != 254_750 || r.Higher != c.higher || r.Excess != c.excess || r.Hold != "" {
			t.Errorf("flat %d: %+v, %v; want comparison 254,750, higher %v, excess %d", c.flat, r, err, c.higher, c.excess)
			continue
		}
		t.Logf("flat %d against %d: higher %v, excess %d", c.flat, r.Comparison, r.Higher, r.Excess)
	}
	// Split comparison: the sum of its rounded lines, 148,327 + 155,520 = 303,847.
	nd := period(d(2026, 11, 16), d(2026, 12, 16))
	shortLease := lease11
	shortLease.LeaseStart, shortLease.PlannedEnd = d(2026, 11, 16), d(2027, 10, 16)
	splitCmp, err := billing.Compare(billing.Metered{Period: nd, KWh: 120}, shortLease, split(d(2026, 12, 1)))
	if err != nil {
		t.Fatalf("split comparison: %v", err)
	}
	r, err := billing.RoomCheck(303_848, splitCmp)
	if err != nil || r.Comparison != 303_847 || !r.Higher || r.Excess != 1 {
		t.Errorf("split comparison: %+v, %v; want comparison 303,847, excess 1", r, err)
	}
	held, err := billing.Compare(billing.Metered{Period: nov, KWh: 120}, declared(billing.Other, 2), seedOnly())
	if err != nil {
		t.Fatalf("held comparison: %v", err)
	}
	r, err = billing.RoomCheck(300_000, held)
	if err != nil || r.Hold != billing.CaseUnconfirmed {
		t.Errorf("held comparison: %+v, %v; want held case_unconfirmed", r, err)
	}
}

// AC-5 (the comparison split). C-02-005.
func TestComparisonSplit(t *testing.T) {
	nd := period(d(2026, 11, 16), d(2026, 12, 16))
	room := lease11
	room.LeaseStart, room.PlannedEnd = d(2026, 11, 16), d(2027, 10, 16)
	p, err := billing.Compare(billing.Metered{Period: nd, KWh: 120}, room, split(d(2026, 12, 1)))
	priced(t, "tier 2 for all, split", p, err, 148_327, 155_520)
	p, err = billing.Compare(billing.Metered{Period: nd, KWh: 120}, family, split(d(2026, 12, 1)))
	priced(t, "full quota, split", p, err, 127_375, 133_920)
}

// FIX-17: two rows with one rate are a single rate for the window: a rate extended by a new decision holds no bill.
func TestVATSameRateTwoRows(t *testing.T) {
	r := seedOnly()
	r.VAT = []billing.VATRate{vat8, {ID: "vat-8-extended", BP: 800, From: d(2027, 1, 1), Source: "TEST FIXTURE (invented)"}}
	p, err := billing.PriceTiered(billing.Metered{Period: period(d(2026, 12, 1), d(2027, 1, 1)), KWh: 120}, billing.Full, r)
	priced(t, "8% extended by a second row", p, err, 254_750)
}
