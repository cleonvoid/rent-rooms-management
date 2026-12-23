package acceptance

// SPEC-03 HTTP tests: AC-1, AC-2, AC-3 (page), AC-6, AC-8 (through the pages), AC-9, AC-11, AC-12 (forms), §4 failure.
//
// Contract the pages keep for these tests (C-03-001):
//   - form fields: name, address, list_rent, under_repair ("on"), kind, method, price, from and to (month: YYYY-MM or MM/YYYY);
//   - a successful POST answers 303; a refused form 422 with what she typed; a refused delete or a change to an archived room 409;
//   - the building page marks each listed room data-room="{id}" data-status="vacant|repair";
//   - the room page marks each fee data-fee="{id}" data-source="own|building|none"; GET /rooms/{id}?month=YYYY-MM;
//   - the fee page marks each rule data-rule="{id}".

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/cleonvoid/rent-rooms-management/internal/testdb"
)

var sameOrigin = map[string]string{"Sec-Fetch-Site": "same-origin"}

// send POSTs a form the way a browser on the app's own page does.
func (b *browser) send(path string, form url.Values) resp {
	b.t.Helper()
	return b.do("POST", path, form, sameOrigin)
}

// sent POSTs a form that must succeed (303).
func (b *browser) sent(path string, form url.Values) {
	b.t.Helper()
	wantStatus(b.t, b.send(path, form), http.StatusSeeOther)
}

// one reads a single value as the superuser (tests only; it bypasses RLS).
func one(t *testing.T, env *testdb.Env, sql string, args ...any) string {
	t.Helper()
	var v string
	if err := env.Super.QueryRow(t.Context(), sql, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return v
}

func buildingID(t *testing.T, env *testdb.Env, l testdb.Landlord, name string) string {
	return one(t, env, `SELECT id::text FROM buildings WHERE landlord_id = $1 AND name = $2`, l.ID, name)
}

func roomID(t *testing.T, env *testdb.Env, buildingID, name string) string {
	return one(t, env, `SELECT id::text FROM rooms WHERE building_id = $1 AND name = $2 AND archived_at IS NULL`, buildingID, name)
}

func feeID(t *testing.T, env *testdb.Env, buildingID, name string) string {
	return one(t, env, `SELECT id::text FROM fees WHERE building_id = $1 AND name = $2`, buildingID, name)
}

// landlordData is everything a landlord owns in the five tables, for before/after comparison.
func landlordData(t *testing.T, env *testdb.Env, landlordID string) func() string {
	return func() string {
		return one(t, env, `SELECT coalesce(string_agg(r, '|' ORDER BY r), '') FROM (
			SELECT to_jsonb(x)::text r FROM buildings x WHERE landlord_id = $1 UNION ALL
			SELECT to_jsonb(x)::text FROM rooms x WHERE landlord_id = $1 UNION ALL
			SELECT to_jsonb(x)::text FROM fees x WHERE landlord_id = $1 UNION ALL
			SELECT to_jsonb(x)::text FROM charge_rules x WHERE landlord_id = $1 UNION ALL
			SELECT to_jsonb(x)::text FROM activity_log x WHERE landlord_id = $1) s`, landlordID)
	}
}

// route is one request of SPEC-03 §3 Routes.
type route struct {
	method, path string
	form         url.Values
}

func (r route) request(t *testing.T, s *server) *http.Request {
	t.Helper()
	var body *strings.Reader
	if r.form != nil {
		body = strings.NewReader(r.form.Encode())
	} else {
		body = strings.NewReader("")
	}
	req, err := http.NewRequestWithContext(t.Context(), r.method, s.URL+r.path, body)
	if err != nil {
		t.Fatal(err)
	}
	if r.form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	return req
}

// isolated checks each route in order: a with the owner's ids → 404, owner's data unchanged; then owner → success (PLAN-03 §1).
func isolated(t *testing.T, s *server, a, owner *browser, ownerID string, routes []route) {
	t.Helper()
	snapshot := landlordData(t, s.env, ownerID)
	for _, r := range routes {
		testdb.AssertOtherLandlord404(t, a.c, r.request(t, s), snapshot)
		res := owner.do(r.method, r.path, r.form, sameOrigin)
		if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusSeeOther {
			t.Errorf("%s %s as its owner: status %d, want 200 or 303", r.method, r.path, res.StatusCode)
		}
	}
}

// needLandlord: signed out → /login, Admin → 404, cross-site POST → 403; nothing changes.
func needLandlord(t *testing.T, s *server, owner *browser, ownerID string, routes []route) {
	t.Helper()
	snapshot := landlordData(t, s.env, ownerID)
	before := snapshot()
	out := s.browser(t)
	admin := adminIn(t, s, s.env.SharedAdmin(t))
	for _, r := range routes {
		res := out.do(r.method, r.path, r.form, sameOrigin)
		if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/login" {
			t.Errorf("%s %s signed out: %d → %q, want 303 → /login", r.method, r.path, res.StatusCode, res.Header.Get("Location"))
		}
		if res := admin.do(r.method, r.path, r.form, sameOrigin); res.StatusCode != http.StatusNotFound {
			t.Errorf("%s %s as Admin: %d, want 404", r.method, r.path, res.StatusCode)
		}
		if r.method == "POST" {
			if res := owner.do(r.method, r.path, r.form, map[string]string{"Sec-Fetch-Site": "cross-site"}); res.StatusCode != http.StatusForbidden {
				t.Errorf("cross-site %s %s: %d, want 403", r.method, r.path, res.StatusCode)
			}
		}
	}
	if snapshot() != before {
		t.Error("a refused request changed the landlord's data")
	}
}

func wantIn(t *testing.T, r resp, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(r.body, p) {
			t.Errorf("%s %s: page lacks %q", r.Request.Method, r.Request.URL, p)
		}
	}
}

func wantNotIn(t *testing.T, r resp, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if strings.Contains(r.body, p) {
			t.Errorf("%s %s: page has %q", r.Request.Method, r.Request.URL, p)
		}
	}
}

// refusedForm: 422, her input still in the form, no database text.
func refusedForm(t *testing.T, r resp, kept ...string) {
	t.Helper()
	if r.StatusCode != http.StatusUnprocessableEntity {
		t.Errorf("%s %s: status %d, want 422", r.Request.Method, r.Request.URL.Path, r.StatusCode)
		return
	}
	for _, k := range kept {
		wantIn(t, r, `value="`+k+`"`)
	}
	wantNotIn(t, r, "violates", "SQLSTATE", "23P01", "23505", "pgx")
}

func roomStatus(id, status string) string {
	return fmt.Sprintf(`data-room="%s" data-status="%s"`, id, status)
}
func feeSource(id, source string) string {
	return fmt.Sprintf(`data-fee="%s" data-source="%s"`, id, source)
}

// ---- C-03-004: buildings and rooms ----

// AC-1: a building, three rooms, status in words, the one-building redirect, and a second building.
func TestBuildingsAndRooms(t *testing.T) {
	s := newServer(t, opts{})
	l, b := signedIn(t, s)
	wantStatus(t, b.get("/buildings"), http.StatusOK) // empty state

	b.sent("/buildings", url.Values{"name": {"Nhà Thử Một"}, "address": {"12 Đường Thử, Quận 3"}})
	bid := buildingID(t, s.env, l, "Nhà Thử Một")
	wantRedirect(t, b.get("/buildings"), "/buildings/"+bid)

	b.sent("/buildings/"+bid+"/rooms", url.Values{"name": {"P1"}, "list_rent": {"3.000.000"}})
	b.sent("/buildings/"+bid+"/rooms", url.Values{"name": {"P2"}})
	b.sent("/buildings/"+bid+"/rooms", url.Values{"name": {"P3"}, "under_repair": {"on"}})
	p1, p2, p3 := roomID(t, s.env, bid, "P1"), roomID(t, s.env, bid, "P2"), roomID(t, s.env, bid, "P3")
	if rent := one(t, s.env, `SELECT coalesce(list_rent::text, '-') FROM rooms WHERE id = $1`, p1); rent != "3000000" {
		t.Errorf("P1 list rent %s, want 3000000", rent)
	}
	page := b.get("/buildings/" + bid)
	wantStatus(t, page, http.StatusOK)
	wantIn(t, page, roomStatus(p1, "vacant"), roomStatus(p2, "vacant"), roomStatus(p3, "repair"), "Trống", "Đang sửa", "3.000.000 đ")

	b.sent("/rooms/"+p2, url.Values{"name": {"P2b"}, "list_rent": {"2500000"}})
	if v := one(t, s.env, `SELECT name || ' ' || list_rent FROM rooms WHERE id = $1`, p2); v != "P2b 2500000" {
		t.Errorf("edited room: %q", v)
	}
	b.sent("/rooms/"+p3, url.Values{"name": {"P3"}}) // under repair unticked
	wantIn(t, b.get("/buildings/"+bid), roomStatus(p3, "vacant"))
	b.sent("/buildings/"+bid, url.Values{"name": {"Nhà Thử Một A"}, "address": {""}})

	refusedForm(t, b.send("/buildings/"+bid+"/rooms", url.Values{"name": {"P1"}}), "P1")                              // duplicate
	refusedForm(t, b.send("/buildings/"+bid+"/rooms", url.Values{"name": {"   "}}))                                   // blank
	refusedForm(t, b.send("/buildings/"+bid+"/rooms", url.Values{"name": {"P4"}, "list_rent": {"abc"}}), "P4", "abc") // not money
	refusedForm(t, b.send("/buildings/"+bid+"/rooms", url.Values{"name": {"P4"}, "list_rent": {"-5"}}), "P4", "-5")
	refusedForm(t, b.send("/buildings/"+bid+"/rooms", url.Values{"name": {"P4"}, "list_rent": {"1000000001"}}), "P4", "1000000001")

	// A second building after the redirect (Q-23).
	wantStatus(t, b.get("/buildings?all=1"), http.StatusOK)
	b.sent("/buildings", url.Values{"name": {"Nhà Thử Hai"}})
	list := b.get("/buildings")
	wantStatus(t, list, http.StatusOK)
	wantIn(t, list, "Nhà Thử Một A", "Nhà Thử Hai")
	refusedForm(t, b.send("/buildings", url.Values{"name": {"Nhà Thử Hai"}}), "Nhà Thử Hai")

	// English. (C-03-004: P3 was unticked above, so mark it under repair again; needs the owner's OK as a test change.)
	b.sent("/rooms/"+p3, url.Values{"name": {"P3"}, "under_repair": {"on"}})
	wantStatus(t, b.send("/lang", url.Values{"lang": {"en"}, "back": {"/buildings/" + bid}}), http.StatusSeeOther)
	wantIn(t, b.get("/buildings/"+bid), "Vacant", "Under repair")
}

// AC-6: landlord A with B's building and room ids → 404 and nothing of B's changes; then B succeeds.
func TestBuildingsRoomsIsolation(t *testing.T) {
	s := newServer(t, opts{})
	_, a := signedIn(t, s)
	lb, b := signedIn(t, s)
	b.sent("/buildings", url.Values{"name": {"Nhà B"}})
	b.sent("/buildings", url.Values{"name": {"Nhà B Trống"}})
	bid, empty := buildingID(t, s.env, lb, "Nhà B"), buildingID(t, s.env, lb, "Nhà B Trống")
	for _, n := range []string{"P1", "P2", "P3"} {
		b.sent("/buildings/"+bid+"/rooms", url.Values{"name": {n}})
	}
	p1, p2, p3 := roomID(t, s.env, bid, "P1"), roomID(t, s.env, bid, "P2"), roomID(t, s.env, bid, "P3")
	isolated(t, s, a, b, lb.ID, []route{
		{"GET", "/buildings/" + bid, nil},
		{"POST", "/buildings/" + bid, url.Values{"name": {"Nhà B Đổi"}}},
		{"POST", "/buildings/" + bid + "/rooms", url.Values{"name": {"P9"}}},
		{"GET", "/rooms/" + p1, nil},
		{"POST", "/rooms/" + p1, url.Values{"name": {"P1 Đổi"}}},
		{"POST", "/rooms/" + p2 + "/archive", nil},
		{"POST", "/rooms/" + p3 + "/delete", nil},
		{"POST", "/buildings/" + empty + "/delete", nil},
	})
	if strings.Contains(a.get("/buildings?all=1").body, "Nhà B") {
		t.Error("A's building list shows B's building")
	}
}

// AC-8 through the pages: one entry per change, with the signed-in user.
func TestBuildingsRoomsLogged(t *testing.T) {
	s := newServer(t, opts{})
	l, b := signedIn(t, s)
	b.sent("/buildings", url.Values{"name": {"Nhà Nhật Ký"}})
	bid := buildingID(t, s.env, l, "Nhà Nhật Ký")
	b.sent("/buildings/"+bid+"/rooms", url.Values{"name": {"P1"}})
	b.sent("/buildings/"+bid+"/rooms", url.Values{"name": {"P2"}})
	p1, p2 := roomID(t, s.env, bid, "P1"), roomID(t, s.env, bid, "P2")
	b.sent("/rooms/"+p1, url.Values{"name": {"P1"}, "list_rent": {"2000000"}})
	b.sent("/rooms/"+p1+"/archive", nil)
	b.sent("/rooms/"+p2+"/delete", nil)
	refusedForm(t, b.send("/buildings/"+bid+"/rooms", url.Values{"name": {""}}))

	rows, _ := s.env.Super.Query(t.Context(), `
		SELECT entity || ' ' || action || ' ' || count(*) || ' ' || bool_and(user_id = $2::uuid)
		FROM activity_log WHERE landlord_id = $1 GROUP BY entity, action ORDER BY 1`, l.ID, l.UserID)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"buildings insert 1 true", "rooms delete 1 true", "rooms insert 2 true", "rooms update 2 true"}
	if !slices.Equal(got, want) {
		t.Errorf("log:\n got %q\nwant %q", got, want)
	}
}

// AC-9 (buildings and rooms): delete only what nothing refers to; an archived room leaves the list and turns read-only.
func TestBuildingsRoomsDeleteAndArchive(t *testing.T) {
	s := newServer(t, opts{})
	l, b := signedIn(t, s)
	b.sent("/buildings", url.Values{"name": {"Nhà Xóa"}})
	b.sent("/buildings", url.Values{"name": {"Nhà Có Phòng"}})
	gone, full := buildingID(t, s.env, l, "Nhà Xóa"), buildingID(t, s.env, l, "Nhà Có Phòng")
	b.sent("/buildings/"+gone+"/delete", nil)
	if n := one(t, s.env, `SELECT count(*)::text FROM buildings WHERE id = $1`, gone); n != "0" {
		t.Error("empty building not deleted")
	}
	b.sent("/buildings/"+full+"/rooms", url.Values{"name": {"P1"}})
	b.sent("/buildings/"+full+"/rooms", url.Values{"name": {"P2"}})
	wantStatus(t, b.send("/buildings/"+full+"/delete", nil), http.StatusConflict)
	p1, p2 := roomID(t, s.env, full, "P1"), roomID(t, s.env, full, "P2")
	b.sent("/rooms/"+p2+"/delete", nil)
	if n := one(t, s.env, `SELECT count(*)::text FROM rooms WHERE id = $1`, p2); n != "0" {
		t.Error("unused room not deleted")
	}

	b.sent("/buildings/"+full+"/fees", url.Values{"name": {"Rác"}, "kind": {"other"}, "method": {"per_room"}, "price": {"20000"}, "from": {"2027-01"}})
	f := feeID(t, s.env, full, "Rác")
	b.sent("/rooms/"+p1+"/fees/"+f+"/rules", url.Values{"method": {"per_room"}, "price": {"0"}, "from": {"2027-02"}})
	own := one(t, s.env, `SELECT id::text FROM charge_rules WHERE room_id = $1`, p1)

	b.sent("/rooms/"+p1+"/archive", nil)
	wantNotIn(t, b.get("/buildings/"+full), `data-room="`+p1+`"`)
	// its rule stays in the fee history, with no end or delete, and both routes refuse
	history := b.get("/fees/" + f)
	wantIn(t, history, `data-rule="`+own+`"`)
	wantNotIn(t, history, `/rules/`+own+`/end`, `/rules/`+own+`/delete`)
	wantStatus(t, b.send("/rules/"+own+"/end", url.Values{"to": {"2027-05"}}), http.StatusConflict)
	wantStatus(t, b.send("/rules/"+own+"/delete", nil), http.StatusConflict)
	if n := one(t, s.env, `SELECT count(*)::text FROM charge_rules WHERE id = $1 AND valid_to IS NULL`, own); n != "1" {
		t.Error("an archived room's rule was ended or deleted")
	}
	page := b.get("/rooms/" + p1)
	wantStatus(t, page, http.StatusOK)
	wantNotIn(t, page, `action="/rooms/`+p1+`"`)
	wantStatus(t, b.send("/rooms/"+p1, url.Values{"name": {"P1 Mới"}}), http.StatusConflict)
	wantStatus(t, b.send("/rooms/"+p1+"/archive", nil), http.StatusConflict)
	b.sent("/buildings/"+full+"/rooms", url.Values{"name": {"P1"}}) // the name is free again
}

// AC-11 (buildings and rooms).
func TestBuildingsRoomsNeedLandlord(t *testing.T) {
	s := newServer(t, opts{})
	l, b := signedIn(t, s)
	b.sent("/buildings", url.Values{"name": {"Nhà Khóa"}})
	bid := buildingID(t, s.env, l, "Nhà Khóa")
	b.sent("/buildings/"+bid+"/rooms", url.Values{"name": {"P1"}})
	p1 := roomID(t, s.env, bid, "P1")
	needLandlord(t, s, b, l.ID, []route{
		{"GET", "/buildings", nil},
		{"POST", "/buildings", url.Values{"name": {"Nhà Lạ"}}},
		{"GET", "/buildings/" + bid, nil},
		{"POST", "/buildings/" + bid, url.Values{"name": {"Nhà Lạ"}}},
		{"POST", "/buildings/" + bid + "/delete", nil},
		{"POST", "/buildings/" + bid + "/rooms", url.Values{"name": {"P9"}}},
		{"GET", "/rooms/" + p1, nil},
		{"POST", "/rooms/" + p1, url.Values{"name": {"P9"}}},
		{"POST", "/rooms/" + p1 + "/archive", nil},
		{"POST", "/rooms/" + p1 + "/delete", nil},
	})
}

// §4 failure: with the database unreachable the new pages show the error page in her language and leak nothing.
func TestSettingsDatabaseDown(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), "postgres://app:x@127.0.0.1:1/rentrooms_test?connect_timeout=1&sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	live := newServer(t, opts{})
	_, signed := signedIn(t, live)
	s := newServer(t, opts{pool: pool})
	b := s.withCookie(t, signed.session())
	for _, r := range []resp{b.get("/buildings"), b.send("/buildings", url.Values{"name": {"Nhà Mất Mạng"}})} {
		wantStatus(t, r, http.StatusServiceUnavailable)
		if !pageIn(r.body, "vi") {
			t.Errorf("%s %s: error page not in her language", r.Request.Method, r.Request.URL.Path)
		}
		wantNotIn(t, r, "127.0.0.1", "dial", "goroutine", "pgx", "panic", "Nhà Mất Mạng")
	}
}

// ---- C-03-006: fees and rules ----

// setupFees signs a landlord in with one building, rooms P1 and P2, and returns their ids.
func setupFees(t *testing.T, s *server) (testdb.Landlord, *browser, string, string, string) {
	t.Helper()
	l, b := signedIn(t, s)
	b.sent("/buildings", url.Values{"name": {"Nhà Phí"}})
	bid := buildingID(t, s.env, l, "Nhà Phí")
	b.sent("/buildings/"+bid+"/rooms", url.Values{"name": {"P1"}})
	b.sent("/buildings/"+bid+"/rooms", url.Values{"name": {"P2"}})
	return l, b, bid, roomID(t, s.env, bid, "P1"), roomID(t, s.env, bid, "P2")
}

func ruleRows(t *testing.T, env *testdb.Env, feeID string) []string {
	t.Helper()
	rows, _ := env.Super.Query(t.Context(), `
		SELECT method || ' ' || coalesce(price::text, '-') || ' ' || valid_from || '..' || coalesce(valid_to::text, 'open')
		FROM charge_rules WHERE fee_id = $1 AND room_id IS NULL ORDER BY valid_from`, feeID)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// AC-2: one fee per method; switching electricity to the EVN tiers asks no price; refusals keep her input.
func TestFeesPerMethod(t *testing.T) {
	s := newServer(t, opts{})
	_, b, bid, _, _ := setupFees(t, s)
	add := func(name, kind, method, price, from string) resp {
		return b.send("/buildings/"+bid+"/fees", url.Values{"name": {name}, "kind": {kind}, "method": {method}, "price": {price}, "from": {from}})
	}
	for _, f := range [][5]string{
		{"Điện", "electricity", "metered_flat", "3.500", "2027-01"},
		{"Nước", "water", "metered_flat", "18.000", "2027-01"},
		{"Rác", "other", "per_room", "20.000", "2027-01"},
		{"Vệ sinh", "other", "per_person", "50000", "2027-01"},
		{"Giữ xe", "other", "per_vehicle", "100.000", "01/2027"},
	} {
		wantStatus(t, add(f[0], f[1], f[2], f[3], f[4]), http.StatusSeeOther)
	}
	elec := feeID(t, s.env, bid, "Điện")
	for name, want := range map[string]string{
		"Điện": "metered_flat 3500", "Nước": "metered_flat 18000", "Rác": "per_room 20000",
		"Vệ sinh": "per_person 50000", "Giữ xe": "per_vehicle 100000",
	} {
		if got := ruleRows(t, s.env, feeID(t, s.env, bid, name)); !slices.Equal(got, []string{want + " 2027-01-01..open"}) {
			t.Errorf("%s rules: %q", name, got)
		}
	}
	b.sent("/fees/"+elec+"/rules", url.Values{"method": {"metered_tiered"}, "from": {"2027-02"}})
	if got := ruleRows(t, s.env, elec); !slices.Equal(got, []string{"metered_flat 3500 2027-01-01..2027-02-01", "metered_tiered - 2027-02-01..open"}) {
		t.Errorf("electricity after switching to tiers: %q", got)
	}
	wantIn(t, b.get("/buildings/"+bid), "Điện", "Nước", "Rác", "Vệ sinh", "Giữ xe")

	rules := one(t, s.env, `SELECT count(*)::text FROM charge_rules WHERE building_id = $1`, bid)
	refusedForm(t, add("Điện 2", "electricity", "metered_flat", "3000", "2027-01"), "Điện 2", "3000") // a second electricity fee
	refusedForm(t, add("Điện Phòng", "electricity", "per_room", "100000", "2027-01"), "Điện Phòng")   // DEC-2
	refusedForm(t, add("Rác 2", "other", "per_room", "", "2027-01"), "Rác 2")                         // price required
	refusedForm(t, add("Rác 3", "other", "per_room", "abc", "2027-01"), "Rác 3", "abc")
	refusedForm(t, add("Rác 4", "other", "per_room", "1000", "13/2027"), "Rác 4", "13/2027")
	refusedForm(t, b.send("/fees/"+elec+"/rules", url.Values{"method": {"metered_tiered"}, "price": {"1000"}, "from": {"2027-05"}}), "1000")
	if n := one(t, s.env, `SELECT count(*)::text FROM charge_rules WHERE building_id = $1`, bid); n != rules {
		t.Errorf("refused forms changed the rules: %s, want %s", n, rules)
	}
}

// AC-3 (page): the room's own rule wins for its months; the building's applies before and after; other rooms keep it.
func TestRoomRuleWins(t *testing.T) {
	s := newServer(t, opts{})
	_, b, bid, p1, p2 := setupFees(t, s)
	b.sent("/buildings/"+bid+"/fees", url.Values{"name": {"Rác"}, "kind": {"other"}, "method": {"per_room"}, "price": {"20000"}, "from": {"2027-01"}})
	f := feeID(t, s.env, bid, "Rác")
	b.sent("/rooms/"+p2+"/fees/"+f+"/rules", url.Values{"method": {"per_room"}, "price": {"0"}, "from": {"2027-03"}})
	own := one(t, s.env, `SELECT id::text FROM charge_rules WHERE room_id = $1`, p2)

	at := func(room, m, source string) {
		t.Helper()
		page := b.get("/rooms/" + room + "?month=" + m)
		wantStatus(t, page, http.StatusOK)
		wantIn(t, page, feeSource(f, source))
	}
	at(p2, "2027-02", "building")
	at(p2, "2027-03", "own")
	at(p1, "2027-03", "building")
	at(p1, "2027-02", "building")
	b.sent("/rules/"+own+"/end", url.Values{"to": {"2027-05"}})
	at(p2, "2027-04", "own")
	at(p2, "2027-05", "building")
	at(p2, "2026-12", "none")
}

// AC-6: A with B's fee, rule and room ids → 404, B unchanged; then B succeeds. A room and a fee of different buildings → 404.
func TestFeesRulesIsolation(t *testing.T) {
	s := newServer(t, opts{})
	la, a, _, ap1, _ := setupFees(t, s)
	lb, b, bid, p1, p2 := setupFees(t, s)
	for _, n := range []string{"Rác", "Xe", "Bỏ"} {
		b.sent("/buildings/"+bid+"/fees", url.Values{"name": {n}, "kind": {"other"}, "method": {"per_room"}, "price": {"1000"}, "from": {"2027-01"}})
	}
	f, fend := feeID(t, s.env, bid, "Rác"), feeID(t, s.env, bid, "Xe")
	gone := feeID(t, s.env, bid, "Bỏ")
	b.sent("/rooms/"+p2+"/fees/"+f+"/rules", url.Values{"method": {"per_room"}, "price": {"0"}, "from": {"2027-02"}})
	roomRule := one(t, s.env, `SELECT id::text FROM charge_rules WHERE room_id = $1`, p2)
	endRule := one(t, s.env, `SELECT id::text FROM charge_rules WHERE fee_id = $1`, fend)
	goneRule := one(t, s.env, `SELECT id::text FROM charge_rules WHERE fee_id = $1`, gone)
	isolated(t, s, a, b, lb.ID, []route{
		{"GET", "/fees/" + f, nil},
		{"GET", "/rooms/" + p1 + "?month=2027-02", nil},
		{"POST", "/buildings/" + bid + "/fees", url.Values{"name": {"Mới"}, "kind": {"other"}, "method": {"per_room"}, "price": {"1"}, "from": {"2027-01"}}},
		{"POST", "/fees/" + f + "/rules", url.Values{"method": {"per_room"}, "price": {"2000"}, "from": {"2027-06"}}},
		{"POST", "/rooms/" + p1 + "/fees/" + f + "/rules", url.Values{"method": {"per_room"}, "price": {"0"}, "from": {"2027-03"}}},
		{"POST", "/rules/" + endRule + "/end", url.Values{"to": {"2027-04"}}},
		{"POST", "/rules/" + roomRule + "/delete", nil},
		{"POST", "/rules/" + goneRule + "/delete", nil},
		{"POST", "/fees/" + gone + "/delete", nil},
	})
	// A's own room with B's fee, and A's room with a fee of A's other building.
	before := landlordData(t, s.env, la.ID)()
	wantStatus(t, a.send("/rooms/"+ap1+"/fees/"+f+"/rules", url.Values{"method": {"per_room"}, "price": {"0"}, "from": {"2027-03"}}), http.StatusNotFound)
	if landlordData(t, s.env, la.ID)() != before {
		t.Error("B's fee on A's room changed A's data")
	}
	a.sent("/buildings", url.Values{"name": {"Nhà Phí Hai"}})
	other := buildingID(t, s.env, la, "Nhà Phí Hai")
	a.sent("/buildings/"+other+"/fees", url.Values{"name": {"Rác"}, "kind": {"other"}, "method": {"per_room"}, "price": {"1000"}, "from": {"2027-01"}})
	before = landlordData(t, s.env, la.ID)()
	wantStatus(t, a.send("/rooms/"+ap1+"/fees/"+feeID(t, s.env, other, "Rác")+"/rules", url.Values{"method": {"per_room"}, "price": {"0"}, "from": {"2027-03"}}), http.StatusNotFound)
	if landlordData(t, s.env, la.ID)() != before {
		t.Error("a fee of another building changed A's data")
	}
}

// AC-8 through the pages (fees and rules).
func TestFeesRulesLogged(t *testing.T) {
	s := newServer(t, opts{})
	l, b, bid, p1, _ := setupFees(t, s)
	b.sent("/buildings/"+bid+"/fees", url.Values{"name": {"Nước"}, "kind": {"water"}, "method": {"metered_flat"}, "price": {"18000"}, "from": {"2027-01"}})
	f := feeID(t, s.env, bid, "Nước")
	b.sent("/fees/"+f+"/rules", url.Values{"method": {"metered_flat"}, "price": {"20000"}, "from": {"2027-04"}}) // close + insert
	b.sent("/rooms/"+p1+"/fees/"+f+"/rules", url.Values{"method": {"per_room"}, "price": {"100000"}, "from": {"2027-02"}})
	own := one(t, s.env, `SELECT id::text FROM charge_rules WHERE room_id = $1`, p1)
	b.sent("/rules/"+own+"/end", url.Values{"to": {"2027-06"}})
	b.sent("/rules/"+own+"/delete", nil)
	refusedForm(t, b.send("/fees/"+f+"/rules", url.Values{"method": {"metered_flat"}, "price": {"1"}, "from": {"2027-02"}}), "1")

	rows, _ := s.env.Super.Query(t.Context(), `
		SELECT entity || ' ' || action || ' ' || count(*) || ' ' || bool_and(user_id = $2::uuid)
		FROM activity_log WHERE landlord_id = $1 AND entity IN ('fees', 'charge_rules') GROUP BY entity, action ORDER BY 1`, l.ID, l.UserID)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"charge_rules delete 1 true", "charge_rules insert 3 true", "charge_rules update 2 true", "fees insert 1 true"}
	if !slices.Equal(got, want) {
		t.Errorf("log:\n got %q\nwant %q", got, want)
	}
}

// AC-9 (fees and rules): an unused rule deletes; a fee with rules doesn't; an archived room's rules stay in the history.
func TestFeesRulesDelete(t *testing.T) {
	s := newServer(t, opts{})
	_, b, bid, p1, _ := setupFees(t, s)
	b.sent("/buildings/"+bid+"/fees", url.Values{"name": {"Rác"}, "kind": {"other"}, "method": {"per_room"}, "price": {"20000"}, "from": {"2027-01"}})
	f := feeID(t, s.env, bid, "Rác")
	b.sent("/rooms/"+p1+"/fees/"+f+"/rules", url.Values{"method": {"per_room"}, "price": {"0"}, "from": {"2027-02"}})
	own := one(t, s.env, `SELECT id::text FROM charge_rules WHERE room_id = $1`, p1)
	building := one(t, s.env, `SELECT id::text FROM charge_rules WHERE fee_id = $1 AND room_id IS NULL`, f)

	b.sent("/rooms/"+p1+"/archive", nil)
	wantIn(t, b.get("/fees/"+f), `data-rule="`+own+`"`)
	wantStatus(t, b.send("/rooms/"+p1+"/fees/"+f+"/rules", url.Values{"method": {"per_room"}, "price": {"1"}, "from": {"2027-05"}}), http.StatusConflict)

	wantStatus(t, b.send("/fees/"+f+"/delete", nil), http.StatusConflict)
	wantStatus(t, b.send("/rules/"+own+"/delete", nil), http.StatusConflict) // an archived room's rule is history (SPEC-03 §3)
	b.sent("/rules/"+building+"/delete", nil)
	wantStatus(t, b.send("/fees/"+f+"/delete", nil), http.StatusConflict) // the archived room's rule still refers to it

	b.sent("/buildings/"+bid+"/fees", url.Values{"name": {"Wifi"}, "kind": {"other"}, "method": {"per_room"}, "price": {"50000"}, "from": {"2027-01"}})
	wifi := feeID(t, s.env, bid, "Wifi")
	b.sent("/rules/"+one(t, s.env, `SELECT id::text FROM charge_rules WHERE fee_id = $1`, wifi)+"/delete", nil)
	b.sent("/fees/"+wifi+"/delete", nil)
	if n := one(t, s.env, `SELECT count(*)::text FROM fees WHERE id = $1`, wifi); n != "0" {
		t.Error("fee without rules not deleted")
	}
}

// AC-11 (fees and rules).
func TestFeesRulesNeedLandlord(t *testing.T) {
	s := newServer(t, opts{})
	l, b, bid, p1, _ := setupFees(t, s)
	b.sent("/buildings/"+bid+"/fees", url.Values{"name": {"Rác"}, "kind": {"other"}, "method": {"per_room"}, "price": {"20000"}, "from": {"2027-01"}})
	f := feeID(t, s.env, bid, "Rác")
	r := one(t, s.env, `SELECT id::text FROM charge_rules WHERE fee_id = $1`, f)
	needLandlord(t, s, b, l.ID, []route{
		{"GET", "/fees/" + f, nil},
		{"GET", "/rooms/" + p1 + "?month=2027-01", nil},
		{"POST", "/buildings/" + bid + "/fees", url.Values{"name": {"Lạ"}, "kind": {"other"}, "method": {"per_room"}, "price": {"1"}, "from": {"2027-01"}}},
		{"POST", "/fees/" + f + "/rules", url.Values{"method": {"per_room"}, "price": {"1"}, "from": {"2027-06"}}},
		{"POST", "/rooms/" + p1 + "/fees/" + f + "/rules", url.Values{"method": {"per_room"}, "price": {"1"}, "from": {"2027-06"}}},
		{"POST", "/rules/" + r + "/end", url.Values{"to": {"2027-06"}}},
		{"POST", "/rules/" + r + "/delete", nil},
		{"POST", "/fees/" + f + "/delete", nil},
	})
}

// AC-12 (forms): each refusal is a 422 that keeps her input and names the month to act on.
func TestRuleFormErrors(t *testing.T) {
	s := newServer(t, opts{})
	_, b, bid, _, _ := setupFees(t, s)
	b.sent("/buildings/"+bid+"/fees", url.Values{"name": {"Nước"}, "kind": {"water"}, "method": {"metered_flat"}, "price": {"18000"}, "from": {"2027-01"}})
	f := feeID(t, s.env, bid, "Nước")
	b.sent("/fees/"+f+"/rules", url.Values{"method": {"metered_flat"}, "price": {"20000"}, "from": {"2027-06"}})
	later := b.send("/fees/"+f+"/rules", url.Values{"method": {"metered_flat"}, "price": {"19000"}, "from": {"2027-03"}})
	refusedForm(t, later, "19000")
	wantIn(t, later, "06/2027") // the later price to delete first
	open := one(t, s.env, `SELECT id::text FROM charge_rules WHERE fee_id = $1 AND valid_to IS NULL`, f)
	b.sent("/rules/"+open+"/delete", nil) // a gap from June
	clash := b.send("/fees/"+f+"/rules", url.Values{"method": {"metered_flat"}, "price": {"19500"}, "from": {"2027-03"}})
	refusedForm(t, clash, "19500")
	wantIn(t, clash, "01/2027") // the closed rule it overlaps
	closed := one(t, s.env, `SELECT id::text FROM charge_rules WHERE fee_id = $1`, f)
	refusedForm(t, b.send("/rules/"+closed+"/end", url.Values{"to": {"2027-09"}}), "2027-09") // already ended
	b.sent("/fees/"+f+"/rules", url.Values{"method": {"metered_flat"}, "price": {"21000"}, "from": {"2027-06"}})
	newer := one(t, s.env, `SELECT id::text FROM charge_rules WHERE fee_id = $1 AND valid_to IS NULL`, f)
	refusedForm(t, b.send("/rules/"+newer+"/end", url.Values{"to": {"2027-05"}}), "2027-05") // before its start
}
