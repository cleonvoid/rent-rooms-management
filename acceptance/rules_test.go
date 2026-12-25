package acceptance

// SPEC-03 database tests: AC-3 (query), AC-4, AC-5, AC-7, AC-8, AC-12. Each runs as app with a landlord set, in a transaction
// that is rolled back, except TestAddRuleRace (PLAN-03 §1).

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/cleonvoid/rent-rooms-management/internal/billing"
	"github.com/cleonvoid/rent-rooms-management/internal/db"
	"github.com/cleonvoid/rent-rooms-management/internal/testdb"
)

// settingsTx is a transaction acting as app for landlord l (user set too), rolled back when the test ends.
func settingsTx(t *testing.T, env *testdb.Env, l testdb.Landlord) pgx.Tx {
	t.Helper()
	tx, err := env.Super.Begin(t.Context())
	if err != nil {
		t.Fatalf("blocked setup: %v", err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	setRole(t, tx, "app")
	actAs(t, tx, l)
	return tx
}

// actAs sets the landlord and user of the transaction, as db.InTx does.
func actAs(t *testing.T, tx pgx.Tx, l testdb.Landlord) {
	t.Helper()
	fixture(t, tx, `SELECT set_config('app.landlord_id', $1, true), set_config('app.user_id', $2, true)`, l.ID, l.UserID)
}

// insertID runs an INSERT … RETURNING id that must work.
func insertID(t *testing.T, tx pgx.Tx, sql string, args ...any) string {
	t.Helper()
	var id string
	if err := tx.QueryRow(t.Context(), sql, args...).Scan(&id); err != nil {
		t.Fatalf("blocked setup: %s: %v", sql, err)
	}
	return id
}

// Invented fixtures for one landlord's building.
func building(t *testing.T, tx pgx.Tx, l testdb.Landlord, name string) string {
	return insertID(t, tx, `INSERT INTO buildings (landlord_id, name) VALUES ($1, $2) RETURNING id`, l.ID, name)
}

func room(t *testing.T, tx pgx.Tx, l testdb.Landlord, buildingID, name string) string {
	return insertID(t, tx, `INSERT INTO rooms (landlord_id, building_id, name) VALUES ($1, $2, $3) RETURNING id`, l.ID, buildingID, name)
}

func fee(t *testing.T, tx pgx.Tx, l testdb.Landlord, buildingID, name, kind string) string {
	return insertID(t, tx, `INSERT INTO fees (landlord_id, building_id, name, kind) VALUES ($1, $2, $3, $4) RETURNING id`,
		l.ID, buildingID, name, kind)
}

// rule inserts a rule; roomID "" is a building rule, price nil is no price, to "" is open.
func rule(t *testing.T, tx pgx.Tx, l testdb.Landlord, buildingID, feeID, roomID, method string, price *int64, from, to string) string {
	return insertID(t, tx, `INSERT INTO charge_rules (landlord_id, building_id, fee_id, room_id, method, price, valid_from, valid_to)
		VALUES ($1, $2, $3, nullif($4, '')::uuid, $5, $6, $7::date, nullif($8, '')::date) RETURNING id`,
		l.ID, buildingID, feeID, roomID, method, price, from, to)
}

func vnd(v int64) *int64 { return &v }

func month(y int, m time.Month) time.Time { return billing.Date(y, m, 1) }

func wantRefusal(t *testing.T, what string, err error, reason billing.Reason, day time.Time) {
	t.Helper()
	var be *billing.Error
	if !errors.As(err, &be) || be.Reason != reason || !be.Day.Equal(day) {
		t.Errorf("%s: got %v, want %s %v", what, err, reason, day.Format(time.DateOnly))
	}
}

func count(t *testing.T, tx pgx.Tx, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := tx.QueryRow(t.Context(), sql, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

// AC-4: day-1 months, a stored rule never changes except its end, once; method allowed for the fee's kind (DEC-2).
func TestRuleMonthsAndImmutability(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	tx := settingsTx(t, env, l)
	b := building(t, tx, l, "Nhà Thử")
	elec := fee(t, tx, l, b, "Điện", "electricity")
	water := fee(t, tx, l, b, "Nước", "water")
	other := fee(t, tx, l, b, "Rác", "other")
	r := rule(t, tx, l, b, elec, "", "metered_flat", vnd(3500), "2027-01-01", "")

	ins := `INSERT INTO charge_rules (landlord_id, building_id, fee_id, method, price, valid_from, valid_to)
		VALUES ($1, $2, $3, $4, $5, $6::date, $7::date)`
	sqlRefused(t, tx, "23514", ins, l.ID, b, water, "metered_flat", vnd(18000), "2027-01-15", nil)          // not day 1
	sqlRefused(t, tx, "23514", ins, l.ID, b, water, "metered_flat", vnd(18000), "2027-01-01", "2027-02-15") // end not day 1
	sqlRefused(t, tx, "23514", ins, l.ID, b, water, "metered_flat", vnd(18000), "2027-03-01", "2027-03-01") // end not after start
	sqlRefused(t, tx, "23514", ins, l.ID, b, water, "metered_flat", vnd(18000), "2027-03-01", "2027-02-01")
	sqlRefused(t, tx, "23514", ins, l.ID, b, water, "metered_flat", vnd(-1), "2027-01-01", nil)    // negative price
	sqlRefused(t, tx, "23514", ins, l.ID, b, water, "metered_flat", nil, "2027-01-01", nil)        // price required
	sqlRefused(t, tx, "23514", ins, l.ID, b, water, "metered_tiered", nil, "2027-01-01", nil)      // tiered: electricity only
	sqlRefused(t, tx, "23514", ins, l.ID, b, other, "metered_flat", vnd(1000), "2027-01-01", nil)  // other: no meter
	sqlRefused(t, tx, "23514", ins, l.ID, b, water, "per_vehicle", vnd(1000), "2027-01-01", nil)   // DEC-2 list
	sqlRefused(t, tx, "23514", ins, l.ID, b, elec, "per_room", vnd(1000), "2028-01-01", nil)       // DEC-2: electricity metered only
	sqlRefused(t, tx, "23514", ins, l.ID, b, elec, "metered_tiered", vnd(1000), "2028-01-01", nil) // tiered takes no price
	sqlRefused(t, tx, "23505", `INSERT INTO fees (landlord_id, building_id, name, kind) VALUES ($1, $2, 'Điện 2', 'electricity')`, l.ID, b)

	// Column grants: price, method and start never change; fees never change.
	sqlRefused(t, tx, "42501", `UPDATE charge_rules SET price = 4000 WHERE id = $1`, r)
	sqlRefused(t, tx, "42501", `UPDATE charge_rules SET method = 'metered_tiered', price = NULL WHERE id = $1`, r)
	sqlRefused(t, tx, "42501", `UPDATE charge_rules SET valid_from = '2026-12-01' WHERE id = $1`, r)
	sqlRefused(t, tx, "42501", `UPDATE fees SET kind = 'water' WHERE id = $1`, elec)
	// The end is set once, on a day 1 after the start.
	sqlRefused(t, tx, "23514", `UPDATE charge_rules SET valid_to = '2027-03-15' WHERE id = $1`, r)
	fixture(t, tx, `UPDATE charge_rules SET valid_to = '2027-03-01' WHERE id = $1`, r)
	sqlRefused(t, tx, "P0001", `UPDATE charge_rules SET valid_to = '2027-04-01' WHERE id = $1`, r)
	sqlRefused(t, tx, "P0001", `UPDATE charge_rules SET valid_to = NULL WHERE id = $1`, r)
}

// AC-5: one building rule and one rule per room for a fee on any day; adjacent rules and a room rule beside the building's are fine.
func TestRuleOverlap(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	tx := settingsTx(t, env, l)
	b := building(t, tx, l, "Nhà Thử")
	r1, r2 := room(t, tx, l, b, "P1"), room(t, tx, l, b, "P2")
	f := fee(t, tx, l, b, "Rác", "other")
	ins := `INSERT INTO charge_rules (landlord_id, building_id, fee_id, room_id, method, price, valid_from, valid_to)
		VALUES ($1, $2, $3, $4, 'per_room', 20000, $5::date, $6::date)`

	a := rule(t, tx, l, b, f, "", "per_room", vnd(20000), "2027-01-01", "")
	sqlRefused(t, tx, "23P01", ins, l.ID, b, f, nil, "2027-03-01", nil) // two open building rules
	fixture(t, tx, `UPDATE charge_rules SET valid_to = '2027-03-01' WHERE id = $1`, a)
	sqlRefused(t, tx, "23P01", ins, l.ID, b, f, nil, "2027-02-01", "2027-04-01") // overlaps February
	rule(t, tx, l, b, f, "", "per_room", vnd(25000), "2027-03-01", "")           // adjacent: accepted

	rule(t, tx, l, b, f, r1, "per_room", vnd(0), "2027-01-01", "2027-06-01") // beside the building rule: accepted
	sqlRefused(t, tx, "23P01", ins, l.ID, b, f, r1, "2027-05-01", nil)       // same room, same fee
	rule(t, tx, l, b, f, r1, "per_room", vnd(5000), "2027-06-01", "")        // adjacent for the room: accepted
	rule(t, tx, l, b, f, r2, "per_room", vnd(0), "2027-02-01", "")           // another room: accepted
}

// AC-7: a rule can't link a room and a fee of different buildings, or another landlord's room.
func TestRuleCrossLinks(t *testing.T) {
	env := testdb.Open(t)
	l, other := env.NewLandlord(t), env.NewLandlord(t)
	tx := settingsTx(t, env, l)
	b1, b2 := building(t, tx, l, "Nhà Một"), building(t, tx, l, "Nhà Hai")
	f1 := fee(t, tx, l, b1, "Rác", "other")
	r2 := room(t, tx, l, b2, "P1")
	actAs(t, tx, other)
	bo := building(t, tx, other, "Nhà Khác")
	ro := room(t, tx, other, bo, "P9")
	actAs(t, tx, l)

	ins := `INSERT INTO charge_rules (landlord_id, building_id, fee_id, room_id, method, price, valid_from)
		VALUES ($1, $2, $3, $4, 'per_room', 0, '2027-01-01')`
	sqlRefused(t, tx, "23503", ins, l.ID, b1, f1, r2) // room of another building
	sqlRefused(t, tx, "23503", ins, l.ID, b2, f1, r2) // fee of another building
	sqlRefused(t, tx, "23503", ins, l.ID, b1, f1, ro) // another landlord's room
	sqlRefused(t, tx, "23503", `INSERT INTO rooms (landlord_id, building_id, name) VALUES ($1, $2, 'P2')`, l.ID, bo)
}

// AC-8: one log entry per change with user, action, before and after; refused changes log nothing; the log only grows.
func TestActivityLog(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	tx := settingsTx(t, env, l)
	b := building(t, tx, l, "Nhà Thử")
	fixture(t, tx, `UPDATE buildings SET name = 'Nhà Thử Mới' WHERE id = $1`, b)
	r := room(t, tx, l, b, "P1")
	fixture(t, tx, `DELETE FROM rooms WHERE id = $1`, r)
	sqlRefused(t, tx, "23505", `INSERT INTO buildings (landlord_id, name) VALUES ($1, 'Nhà Thử Mới')`, l.ID)

	rows, _ := tx.Query(t.Context(), `
		SELECT entity || ' ' || action || ' ' || (user_id = $2::uuid)::text || ' ' || coalesce(before->>'name', '-') || ' ' || coalesce(after->>'name', '-')
		FROM activity_log WHERE landlord_id = $1 ORDER BY at, id`, l.ID, l.UserID)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"buildings insert true - Nhà Thử",
		"buildings update true Nhà Thử Nhà Thử Mới",
		"rooms insert true - P1",
		"rooms delete true P1 -",
	}
	if !slices.Equal(got, want) {
		t.Errorf("log:\n got %q\nwant %q", got, want)
	}
	if n := count(t, tx, `SELECT count(*) FROM activity_log WHERE landlord_id = $1 AND entity_id = $2`, l.ID, b); n != 2 {
		t.Errorf("entries for the building: %d, want 2", n)
	}

	sqlRefused(t, tx, "42501", `UPDATE activity_log SET action = 'x' WHERE landlord_id = $1`, l.ID)
	sqlRefused(t, tx, "42501", `DELETE FROM activity_log WHERE landlord_id = $1`, l.ID)
	sqlRefused(t, tx, "42501", `TRUNCATE activity_log`)
	setRole(t, tx, "owner") // the table owner: refused by the triggers, not by grants
	sqlRefused(t, tx, "P0001", `UPDATE activity_log SET action = 'x' WHERE landlord_id = $1`, l.ID)
	sqlRefused(t, tx, "P0001", `DELETE FROM activity_log WHERE landlord_id = $1`, l.ID)
	sqlRefused(t, tx, "P0001", `TRUNCATE activity_log`)

	// A rolled-back change leaves no entry.
	err = db.InTx(t.Context(), env.App, l.ID, l.UserID, func(tx pgx.Tx) error {
		if _, err := tx.Exec(t.Context(), `INSERT INTO buildings (landlord_id, name) VALUES ($1, 'Nhà Bỏ')`, l.ID); err != nil {
			return err
		}
		return errors.New("roll back")
	})
	if err == nil || err.Error() != "roll back" {
		t.Fatalf("rolled-back insert: %v", err)
	}
	var n int
	if err := env.Super.QueryRow(t.Context(), `SELECT count(*) FROM activity_log WHERE landlord_id = $1`, l.ID).Scan(&n); err != nil || n != 0 {
		t.Errorf("committed entries after a rollback: %d (err %v), want 0", n, err)
	}

	// testdb.Solo still empties the solo database when the log has entries (no foreign key reaches it).
	t.Run("solo with log entries", func(t *testing.T) {
		e := testdb.Solo(t)
		sl := e.NewLandlord(t)
		if err := db.InTx(t.Context(), e.App, sl.ID, sl.UserID, func(tx pgx.Tx) error {
			_, err := tx.Exec(t.Context(), `INSERT INTO buildings (landlord_id, name) VALUES ($1, 'Nhà Solo')`, sl.ID)
			return err
		}); err != nil {
			t.Fatalf("blocked setup: %v", err)
		}
	})
	t.Run("solo again", func(t *testing.T) { testdb.Solo(t) })
}

// AC-8, §5: app's exact grants on the five tables.
func TestSettingsGrants(t *testing.T) {
	env := testdb.Open(t)
	tables := []string{"activity_log", "buildings", "charge_rules", "fees", "rooms"}
	rows, _ := env.Owner.Query(t.Context(), `
		SELECT table_name || ' ' || string_agg(privilege_type, ',' ORDER BY privilege_type)
		FROM information_schema.table_privileges WHERE grantee = 'app' AND table_schema = 'public' AND table_name = ANY($1)
		GROUP BY table_name ORDER BY table_name`, tables)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"activity_log INSERT,SELECT",
		"buildings DELETE,INSERT,SELECT",
		"charge_rules DELETE,INSERT,SELECT",
		"fees DELETE,INSERT,SELECT",
		"rooms DELETE,INSERT,SELECT",
	}
	if !slices.Equal(got, want) {
		t.Errorf("app table grants:\n got %q\nwant %q", got, want)
	}
	rows, _ = env.Owner.Query(t.Context(), `
		SELECT table_name || '.' || column_name FROM information_schema.column_privileges
		WHERE grantee = 'app' AND table_schema = 'public' AND privilege_type = 'UPDATE' AND table_name = ANY($1) ORDER BY 1`, tables)
	got, err = pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	want = []string{"buildings.address", "buildings.bank_account", "buildings.bank_code", "buildings.bank_holder", "buildings.name", "charge_rules.valid_to",
		"rooms.archived_at", "rooms.list_rent", "rooms.name", "rooms.under_repair"}
	if !slices.Equal(got, want) {
		t.Errorf("app column UPDATE grants:\n got %q\nwant %q", got, want)
	}
}

// AC-3 (query): the room's own rule wins; the building's applies before and after it; a month without a rule is none.
func TestEffectiveRule(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	tx := settingsTx(t, env, l)
	b := building(t, tx, l, "Nhà Thử")
	r1, r2 := room(t, tx, l, b, "P1"), room(t, tx, l, b, "P2")
	elec := fee(t, tx, l, b, "Điện", "electricity")
	rubbish := fee(t, tx, l, b, "Rác", "other")
	rule(t, tx, l, b, elec, "", "metered_flat", vnd(3500), "2027-04-01", "")
	bRule := rule(t, tx, l, b, rubbish, "", "per_room", vnd(20000), "2027-01-01", "")
	own := rule(t, tx, l, b, rubbish, r2, "per_room", vnd(0), "2027-03-01", "2027-05-01")

	type want struct {
		room          string
		m             time.Month
		elec, rubbish billing.Source
		rubbishRule   string
	}
	for _, w := range []want{
		{r2, time.February, billing.SourceNone, billing.SourceBuilding, bRule},
		{r2, time.March, billing.SourceNone, billing.SourceOwn, own},
		{r2, time.April, billing.SourceBuilding, billing.SourceOwn, own},
		{r2, time.May, billing.SourceBuilding, billing.SourceBuilding, bRule},
		{r1, time.March, billing.SourceNone, billing.SourceBuilding, bRule},
	} {
		got, err := billing.LoadRules(t.Context(), tx, w.room, month(2027, w.m))
		if err != nil {
			t.Fatalf("LoadRules %v: %v", w.m, err)
		}
		if len(got) != 2 || got[0].FeeID != elec || got[1].FeeID != rubbish {
			t.Fatalf("LoadRules %v: %+v, want Điện then Rác", w.m, got)
		}
		if got[0].Source != w.elec || got[1].Source != w.rubbish || got[1].Rule.ID != w.rubbishRule {
			t.Errorf("room %s %v: electricity %s, rubbish %s %s; want %s, %s %s", w.room, w.m,
				got[0].Source, got[1].Source, got[1].Rule.ID, w.elec, w.rubbish, w.rubbishRule)
		}
		if w.rubbish == billing.SourceOwn && (got[1].Rule.Price == nil || *got[1].Rule.Price != 0) {
			t.Errorf("own rubbish price: %v, want 0", got[1].Rule.Price)
		}
	}
	_, err := billing.LoadRules(t.Context(), tx, r1, billing.Date(2027, 3, 15))
	wantRefusal(t, "month not on day 1", err, billing.InvalidInput, time.Time{})
}

// AC-12: the three open-rule cases, ending once, and a gap left by deleting the newer rule.
func TestAddRuleCases(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	tx := settingsTx(t, env, l)
	b := building(t, tx, l, "Nhà Thử")
	r := room(t, tx, l, b, "P1")
	f := fee(t, tx, l, b, "Nước", "water")
	add := func(roomID string, price int64, m time.Month) (string, error) {
		return billing.AddRule(t.Context(), tx, billing.NewRule{FeeID: f, RoomID: roomID, Method: "metered_flat", Price: vnd(price), From: month(2027, m)})
	}
	ends := func(id string) string {
		var to *time.Time
		if err := tx.QueryRow(t.Context(), `SELECT valid_to FROM charge_rules WHERE id = $1`, id).Scan(&to); err != nil {
			t.Fatalf("read rule: %v", err)
		}
		if to == nil {
			return "open"
		}
		return to.Format(time.DateOnly)
	}

	// (1) no open rule → inserted.
	jan, err := add("", 18000, time.January)
	if err != nil {
		t.Fatalf("first rule: %v", err)
	}
	// (2) an open rule starting earlier → closed at the new month.
	apr, err := add("", 20000, time.April)
	if err != nil {
		t.Fatalf("new price from April: %v", err)
	}
	if ends(jan) != "2027-04-01" || ends(apr) != "open" {
		t.Errorf("after April: January rule ends %s, April rule %s; want 2027-04-01, open", ends(jan), ends(apr))
	}
	// (3) the open rule starts on or after the new month → refused, nothing changed.
	_, err = add("", 19000, time.February)
	wantRefusal(t, "new rule before the open one", err, billing.LaterRuleExists, month(2027, time.April))
	_, err = add("", 19000, time.April)
	wantRefusal(t, "new rule in the open one's month", err, billing.LaterRuleExists, month(2027, time.April))
	// Deleting the newer rule leaves the older one closed: a gap from April.
	fixture(t, tx, `DELETE FROM charge_rules WHERE id = $1`, apr)
	if ends(jan) != "2027-04-01" {
		t.Errorf("after deleting April: January rule ends %s, want 2027-04-01", ends(jan))
	}
	// (1) again, no open rule: overlapping the closed one is refused with its start; from its end it's accepted.
	_, err = add("", 19000, time.March)
	wantRefusal(t, "overlap with a closed rule", err, billing.RuleOverlap, month(2027, time.January))
	if _, err := add("", 19000, time.April); err != nil {
		t.Errorf("rule from the gap: %v", err)
	}
	// A room rule closes only the room's open rule.
	own, err := add(r, 0, time.May)
	if err != nil {
		t.Fatalf("room rule: %v", err)
	}
	if _, err := add(r, 5000, time.July); err != nil {
		t.Fatalf("room rule from July: %v", err)
	}
	if ends(own) != "2027-07-01" {
		t.Errorf("room rule ends %s, want 2027-07-01", ends(own))
	}
	if n := count(t, tx, `SELECT count(*) FROM charge_rules WHERE fee_id = $1 AND room_id IS NULL AND valid_to IS NULL`, f); n != 1 {
		t.Errorf("open building rules: %d, want 1", n)
	}
	// Refusals that need no database.
	_, err = billing.AddRule(t.Context(), tx, billing.NewRule{FeeID: f, Method: "metered_flat", Price: vnd(1), From: billing.Date(2028, 1, 15)})
	wantRefusal(t, "not day 1", err, billing.InvalidInput, time.Time{})
	_, err = billing.AddRule(t.Context(), tx, billing.NewRule{FeeID: "0190a000-0000-7000-8000-000000000000", Method: "metered_flat", Price: vnd(1), From: month(2028, 1)})
	wantRefusal(t, "unknown fee", err, billing.NotFound, time.Time{})

	// EndRule: once, on a day 1 after the start.
	var open string
	if err := tx.QueryRow(t.Context(), `SELECT id FROM charge_rules WHERE fee_id = $1 AND room_id IS NULL AND valid_to IS NULL`, f).Scan(&open); err != nil {
		t.Fatal(err)
	}
	wantRefusal(t, "end before start", billing.EndRule(t.Context(), tx, open, month(2027, time.March)), billing.EmptyPeriod, time.Time{})
	wantRefusal(t, "end not day 1", billing.EndRule(t.Context(), tx, open, billing.Date(2027, 9, 2)), billing.InvalidInput, time.Time{})
	if err := billing.EndRule(t.Context(), tx, open, month(2027, time.September)); err != nil {
		t.Fatalf("end: %v", err)
	}
	wantRefusal(t, "end twice", billing.EndRule(t.Context(), tx, open, month(2027, time.October)), billing.RuleEnded, time.Time{})
}

// AC-12, §4 two people at once: two new prices from the same month at once → one wins, the other is refused.
// The one test that commits (PLAN-03 §1): its rows belong to a fresh landlord.
func TestAddRuleRace(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	var b, f string
	if err := db.InTx(t.Context(), env.App, l.ID, l.UserID, func(tx pgx.Tx) error {
		b = building(t, tx, l, "Nhà Đua")
		f = fee(t, tx, l, b, "Nước", "water")
		rule(t, tx, l, b, f, "", "metered_flat", vnd(18000), "2027-01-01", "")
		return nil
	}); err != nil {
		t.Fatalf("blocked setup: %v", err)
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make([]error, 2)
	for i := range 2 {
		wg.Go(func() {
			errs[i] = db.InTx(t.Context(), env.App, l.ID, l.UserID, func(tx pgx.Tx) error {
				if _, err := tx.Exec(t.Context(), `SELECT 1`); err != nil { // both transactions open before either adds
					return err
				}
				<-start
				_, err := billing.AddRule(t.Context(), tx, billing.NewRule{FeeID: f, Method: "metered_flat", Price: vnd(int64(20000 + i)), From: month(2027, time.March)})
				return err
			})
		})
	}
	close(start)
	wg.Wait()
	wins := 0
	for _, err := range errs {
		var be *billing.Error
		switch {
		case err == nil:
			wins++
		case errors.As(err, &be) && (be.Reason == billing.RuleOverlap || be.Reason == billing.LaterRuleExists):
		default:
			t.Errorf("loser: %v, want rule_overlap or later_rule_exists", err)
		}
	}
	if wins != 1 {
		t.Fatalf("%d additions won, want 1 (errors %v)", wins, errs)
	}
	var rules []string
	var logged int
	if err := db.InTx(t.Context(), env.App, l.ID, l.UserID, func(tx pgx.Tx) error {
		rows, _ := tx.Query(t.Context(), `SELECT valid_from::text || '..' || coalesce(valid_to::text, 'open') FROM charge_rules WHERE fee_id = $1 ORDER BY valid_from`, f)
		var err error
		if rules, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
			return err
		}
		return tx.QueryRow(t.Context(), `SELECT count(*) FROM activity_log WHERE entity = 'charge_rules' AND landlord_id = $1`, l.ID).Scan(&logged)
	}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(rules, []string{"2027-01-01..2027-03-01", "2027-03-01..open"}) {
		t.Errorf("rules after the race: %q", rules)
	}
	if logged != 3 { // the fixture's insert, then one close and one insert
		t.Errorf("rule log entries: %d, want 3", logged)
	}
}

// AC-12, §4 failure: the new rule is refused after the old one was closed → nothing changed, no log entry, transaction usable.
func TestAddRuleRollback(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	tx := settingsTx(t, env, l)
	b := building(t, tx, l, "Nhà Thử")
	elec := fee(t, tx, l, b, "Điện", "electricity")
	open := rule(t, tx, l, b, elec, "", "metered_flat", vnd(3500), "2027-01-01", "")
	before := count(t, tx, `SELECT count(*) FROM activity_log WHERE landlord_id = $1`, l.ID)

	// per_room is refused for electricity by the database (DEC-2), after AddRule has closed the open rule.
	_, err := billing.AddRule(t.Context(), tx, billing.NewRule{FeeID: elec, Method: "per_room", Price: vnd(100000), From: month(2027, time.March)})
	wantRefusal(t, "electricity per room", err, billing.MethodNotAllowed, time.Time{})
	if n := count(t, tx, `SELECT count(*) FROM charge_rules WHERE id = $1 AND valid_to IS NULL`, open); n != 1 {
		t.Error("the open rule was closed by a refused addition")
	}
	if after := count(t, tx, `SELECT count(*) FROM activity_log WHERE landlord_id = $1`, l.ID); after != before {
		t.Errorf("log entries: %d after a refused addition, want %d", after, before)
	}
}
