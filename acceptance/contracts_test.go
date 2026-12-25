package acceptance

// SPEC-04 HTTP tests (C-04-007): AC-1, AC-2, AC-4, AC-5, AC-7, AC-8, AC-9, AC-10, AC-12, AC-13, AC-14, §4 failure.
//
// Contract the pages keep for these tests (C-04-001):
//   - setup: POST /setup first_period (month), deposit_mode (app|notebook); Home links href="/setup" until it is done.
//   - New contract: GET /rooms/{id}/contracts/new[?move_in=YYYY-MM-DD] has a request_id field; POST /rooms/{id}/contracts with
//     request_id, move_in, rent, vehicles, tenant_name_N, tenant_phone_N, tenant_id_number_N or tenant_pick_N (a tenant id),
//     representative (N), category, fully_declared (yes|no|""), declared_people, direct_supplier (yes|no|""), lease_end,
//     reading_electricity, reading_water, opening_deposit, deposit; N is 0 to 4. Success → 303 /contracts/{id}.
//   - Dates: YYYY-MM-DD or DD/MM/YYYY. Months and money as SPEC-03.
//   - The building page marks rooms data-status="vacant|repair|occupied|occupied-repair|coming".
//   - The contract page marks data-contract="{id}", data-deposit-held="{VND}" (absent when nothing is held in the app),
//     data-deposit="notebook" for an old deposit kept in the notebook, data-opening="missing|zero|entered", each entry
//     data-entry="{id}" data-type="opening|received|reversal", each occupant data-occupant="{id}" data-tenant="{tenant id}",
//     the current settlement data-settlement="{id}", and data-cancelled when cancelled. Every form carries a fresh request_id.
//   - The paper move-out page is retired (SPEC-10 FR-17): tests settle on paper with settleOnPaper.
//   - A refused form: 422 with what she typed, except the ID number field, which is left empty. A refused action: 409.

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/cleonvoid/rent-rooms-management/internal/billing"
	"github.com/cleonvoid/rent-rooms-management/internal/db"
	"github.com/cleonvoid/rent-rooms-management/internal/rental"
	"github.com/cleonvoid/rent-rooms-management/internal/testdb"
)

// house is a signed-in landlord with one building (electricity metered_flat, water metered_flat from 2027-01), rooms P1 to P3,
// and setup done in mode.
type house struct {
	l               testdb.Landlord
	b               *browser
	bid, p1, p2, p3 string
}

func newHouse(t *testing.T, s *server, mode string) house {
	t.Helper()
	l, b := signedIn(t, s)
	b.sent("/buildings", url.Values{"name": {"Nhà Cho Thuê"}})
	bid := buildingID(t, s.env, l, "Nhà Cho Thuê")
	for _, n := range []string{"P1", "P2", "P3"} {
		b.sent("/buildings/"+bid+"/rooms", url.Values{"name": {n}})
	}
	b.sent("/buildings/"+bid+"/fees", url.Values{"name": {"Điện"}, "kind": {"electricity"}, "method": {"metered_flat"}, "price": {"3.500"}, "from": {"2027-01"}})
	b.sent("/buildings/"+bid+"/fees", url.Values{"name": {"Nước"}, "kind": {"water"}, "method": {"metered_flat"}, "price": {"18.000"}, "from": {"2027-01"}})
	if mode != "" {
		b.sent("/setup", url.Values{"first_period": {"2027-01"}, "deposit_mode": {mode}})
	}
	return house{l, b, bid, roomID(t, s.env, bid, "P1"), roomID(t, s.env, bid, "P2"), roomID(t, s.env, bid, "P3")}
}

// formID GETs a page and returns the first request_id on it.
func (b *browser) formID(path string) string {
	b.t.Helper()
	return b.requestID(path)
}

// letForm is a valid New contract form for room, with a fresh request_id; extra overrides fields.
func (h house) letForm(t *testing.T, room, moveIn string, extra url.Values) url.Values {
	t.Helper()
	f := url.Values{
		"request_id": {h.b.formID("/rooms/" + room + "/contracts/new?move_in=" + moveIn)},
		"move_in":    {moveIn}, "rent": {"3.000.000"}, "vehicles": {"1"},
		"tenant_name_0": {"Người Thuê Thử"}, "tenant_phone_0": {"0900000011"}, "representative": {"0"},
		"category": {"worker"}, "reading_electricity": {"1250"}, "reading_water": {"340"},
	}
	for k, v := range extra {
		f[k] = v
	}
	return f
}

var contractPath = regexp.MustCompile(`^/contracts/([0-9a-f-]{36})$`)

// let submits a New contract form that must succeed and returns the contract id.
func (h house) let(t *testing.T, room string, f url.Values) string {
	t.Helper()
	r := h.b.send("/rooms/"+room+"/contracts", f)
	wantStatus(t, r, http.StatusSeeOther)
	m := contractPath.FindStringSubmatch(r.Header.Get("Location"))
	if m == nil {
		t.Fatalf("New contract redirected to %q", r.Header.Get("Location"))
	}
	return m[1]
}

func attr(t *testing.T, r resp, name string) string {
	t.Helper()
	m := regexp.MustCompile(name + `="([^"]*)"`).FindStringSubmatch(r.body)
	if m == nil {
		t.Fatalf("%s %s: no %s", r.Request.Method, r.Request.URL.Path, name)
	}
	return m[1]
}

// contractData is everything a landlord owns in the row 4 tables (and row 3's, through landlordData), for before/after checks.
func contractData(t *testing.T, env *testdb.Env, landlordID string) func() string {
	base := landlordData(t, env, landlordID)
	return func() string {
		return base() + one(t, env, `SELECT coalesce(string_agg(r, '|' ORDER BY r), '') FROM (
			SELECT to_jsonb(x)::text r FROM rental_setup x WHERE landlord_id = $1 UNION ALL
			SELECT to_jsonb(x)::text FROM tenants x WHERE landlord_id = $1 UNION ALL
			SELECT to_jsonb(x)::text FROM contracts x WHERE landlord_id = $1 UNION ALL
			SELECT to_jsonb(x)::text FROM contract_rents x WHERE landlord_id = $1 UNION ALL
			SELECT to_jsonb(x)::text FROM contract_vehicles x WHERE landlord_id = $1 UNION ALL
			SELECT to_jsonb(x)::text FROM contract_occupants x WHERE landlord_id = $1 UNION ALL
			SELECT to_jsonb(x)::text FROM contract_evn_facts x WHERE landlord_id = $1 UNION ALL
			SELECT to_jsonb(x)::text FROM meters x WHERE landlord_id = $1 UNION ALL
			SELECT to_jsonb(x)::text FROM readings x WHERE landlord_id = $1 UNION ALL
			SELECT to_jsonb(x)::text FROM deposit_entries x WHERE landlord_id = $1 UNION ALL
			SELECT to_jsonb(x)::text FROM paper_settlements x WHERE landlord_id = $1) s`, landlordID)
	}
}

// step is one isolation check whose route may depend on what earlier steps did.
type step func() route

// isolatedSteps: for each step, a with the owner's ids → 404 and nothing of the owner's changes; then the owner → 200 or 303.
func isolatedSteps(t *testing.T, s *server, a, owner *browser, ownerID string, steps []step) {
	t.Helper()
	snapshot := contractData(t, s.env, ownerID)
	for _, st := range steps {
		r := st()
		testdb.AssertOtherLandlord404(t, a.c, r.request(t, s), snapshot)
		res := owner.do(r.method, r.path, r.form, sameOrigin)
		if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusSeeOther {
			t.Errorf("%s %s as its owner: status %d, want 200 or 303; %.300s", r.method, r.path, res.StatusCode, res.body)
		}
	}
}

// AC-1: Home points to setup; no contract before it; setup changes until a contract exists, then 409.
func TestSetupPage(t *testing.T) {
	s := newServer(t, opts{})
	h := newHouse(t, s, "")
	wantIn(t, h.b.get("/"), `href="/setup"`)
	wantStatus(t, h.b.get("/rooms/"+h.p1+"/contracts/new"), http.StatusConflict)
	wantStatus(t, h.b.get("/setup"), http.StatusOK)
	refusedForm(t, h.b.send("/setup", url.Values{"first_period": {"2027-13"}, "deposit_mode": {"app"}}), "2027-13")
	refusedForm(t, h.b.send("/setup", url.Values{"first_period": {"2027-01"}, "deposit_mode": {"paper"}}), "2027-01")
	h.b.sent("/setup", url.Values{"first_period": {"2027-01"}, "deposit_mode": {"app"}})
	h.b.sent("/setup", url.Values{"first_period": {"02/2027"}, "deposit_mode": {"notebook"}}) // still free to change
	page := h.b.get("/setup")
	wantIn(t, page, `value="2027-02"`, `value="notebook" checked`)
	h.let(t, h.p1, h.letForm(t, h.p1, "2027-03-05", nil))
	wantStatus(t, h.b.send("/setup", url.Values{"first_period": {"2027-01"}, "deposit_mode": {"notebook"}}), http.StatusConflict)
	wantNotIn(t, h.b.get("/"), `href="/setup"`)
}

// AC-2, AC-7: let a room; it shows as occupied with tenant, rent and deposit, in both languages; refusals keep her input.
func TestNewContract(t *testing.T) {
	s := newServer(t, opts{})
	h := newHouse(t, s, "app")
	f := h.letForm(t, h.p1, "2027-03-05", url.Values{
		"tenant_name_1": {"Người Ở Cùng Thử"}, "deposit": {"3.000.000"}, "fully_declared": {""}, "lease_end": {"05/09/2027"},
	})
	c := h.let(t, h.p1, f)
	wantIn(t, h.b.get("/buildings/"+h.bid), roomStatus(h.p1, "occupied"), "Đang thuê")
	room := h.b.get("/rooms/" + h.p1)
	wantStatus(t, room, http.StatusOK)
	wantIn(t, room, "Người Thuê Thử", "3.000.000 đ", `href="/contracts/`+c+`"`)
	page := h.b.get("/contracts/" + c)
	wantIn(t, page, `data-contract="`+c+`"`, `data-deposit-held="3000000"`, "Người Thuê Thử", "Người Ở Cùng Thử", "05/03/2027", "1.250", "340")
	wantNotIn(t, page, `data-opening=`) // a new contract has no opening deposit
	if n := countRows(t, s.env, `SELECT count(*) FROM contract_occupants WHERE contract_id = $1`, c); n != 2 {
		t.Errorf("%d occupants, want 2", n)
	}
	h.b.sent("/lang", url.Values{"lang": {"en"}, "back": {"/"}})
	wantIn(t, h.b.get("/buildings/"+h.bid), "Occupied")
	h.b.sent("/lang", url.Values{"lang": {"vi"}, "back": {"/"}})

	// Overlap (AC-7) and field refusals: 422, her input kept.
	refusedForm(t, h.b.send("/rooms/"+h.p1+"/contracts", h.letForm(t, h.p1, "2027-04-01", url.Values{"rent": {"2.800.000"}})), "2.800.000")
	for name, extra := range map[string]url.Values{
		"blank name":        {"tenant_name_0": {"   "}},
		"no representative": {"representative": {""}},
		"rent not money":    {"rent": {"abc"}},
		"missing reading":   {"reading_water": {""}},
		"no move-in":        {"move_in": {""}},
		"bad move-in":       {"move_in": {"31/02/2027"}},
		"vehicles negative": {"vehicles": {"-1"}},
	} {
		r := h.b.send("/rooms/"+h.p2+"/contracts", h.letForm(t, h.p2, "2027-03-05", extra))
		if r.StatusCode != http.StatusUnprocessableEntity {
			t.Errorf("%s: status %d, want 422", name, r.StatusCode)
		}
		wantNotIn(t, r, "violates", "SQLSTATE", "pgx")
	}
	// A room under repair or archived can't be let.
	h.b.sent("/rooms/"+h.p2, url.Values{"name": {"P2"}, "under_repair": {"on"}})
	wantStatus(t, h.b.send("/rooms/"+h.p2+"/contracts", h.letForm(t, h.p3, "2027-03-05", nil)), http.StatusConflict)
	h.b.sent("/rooms/"+h.p3+"/archive", nil)
	wantStatus(t, h.b.send("/rooms/"+h.p3+"/contracts", h.letForm(t, h.p1, "2027-03-05", nil)), http.StatusConflict)
}

// AC-2 retry: a lost response replayed gives the first contract; the same request_id with other content is refused.
func TestNewContractRetry(t *testing.T) {
	s := newServer(t, opts{})
	h := newHouse(t, s, "app")
	f := h.letForm(t, h.p1, "2027-03-05", url.Values{"deposit": {"2.000.000"}})
	first := h.b.send("/rooms/"+h.p1+"/contracts", f)
	again := h.b.send("/rooms/"+h.p1+"/contracts", f)
	wantStatus(t, first, http.StatusSeeOther)
	wantStatus(t, again, http.StatusSeeOther)
	if first.Header.Get("Location") != again.Header.Get("Location") {
		t.Errorf("replay went to %q, first to %q", again.Header.Get("Location"), first.Header.Get("Location"))
	}
	if n := countRows(t, s.env, `SELECT count(*) FROM contracts WHERE room_id = $1`, h.p1); n != 1 {
		t.Errorf("%d contracts after a replay, want 1", n)
	}
	if n := countRows(t, s.env, `SELECT count(*) FROM deposit_entries d JOIN contracts c ON c.id = d.contract_id WHERE c.room_id = $1`, h.p1); n != 1 {
		t.Errorf("%d deposit entries after a replay, want 1", n)
	}
	f.Set("rent", "9.000.000")
	wantStatus(t, h.b.send("/rooms/"+h.p1+"/contracts", f), http.StatusConflict)
}

// AC-2, §4 Input: name, ID number, phone and money parsing; typed input kept, the ID field cleared.
func TestContractFormInput(t *testing.T) {
	s := newServer(t, opts{})
	h := newHouse(t, s, "app")
	bad := h.b.send("/rooms/"+h.p1+"/contracts", h.letForm(t, h.p1, "2027-03-05", url.Values{
		"tenant_name_0": {"Trần Thị Nhập"}, "tenant_id_number_0": {"12"},
	}))
	refusedForm(t, bad, "Trần Thị Nhập", "3.000.000")
	wantNotIn(t, bad, `value="12"`)
	for name, extra := range map[string]url.Values{
		"phone with letters":  {"tenant_phone_0": {"09abc"}},
		"ID with punctuation": {"tenant_id_number_0": {"079-300-001234"}},
		"rent too large":      {"rent": {"1.000.000.001"}},
		"rent negative":       {"rent": {"-5"}},
		"deposit not money":   {"deposit": {"ba triệu"}},
	} {
		if r := h.b.send("/rooms/"+h.p1+"/contracts", h.letForm(t, h.p1, "2027-03-05", extra)); r.StatusCode != http.StatusUnprocessableEntity {
			t.Errorf("%s: status %d, want 422", name, r.StatusCode)
		}
	}
	c := h.let(t, h.p1, h.letForm(t, h.p1, "2027-03-05", url.Values{
		"tenant_name_0": {"  Trần Thị Nhập  "}, "tenant_phone_0": {"+84 900 000 012"}, "tenant_id_number_0": {" 079 300 001234 "},
		"rent": {"0"},
	}))
	if v := one(t, s.env, `SELECT t.full_name || '|' || t.phone FROM tenants t JOIN contract_occupants o ON o.tenant_id = t.id
		WHERE o.contract_id = $1`, c); v != "Trần Thị Nhập|+84900000012" {
		t.Errorf("stored tenant: %q", v)
	}
	page := h.b.get("/contracts/" + c)
	wantIn(t, page, "••••••••1234")
	wantNotIn(t, page, "079300001234")
}

// AC-4: the opening deposit over HTTP in both modes; crafted POSTs on the wrong contract are refused.
func TestOpeningDepositPages(t *testing.T) {
	s := newServer(t, opts{})
	h := newHouse(t, s, "app")
	form := h.b.get("/rooms/" + h.p1 + "/contracts/new?move_in=2025-06-10")
	wantIn(t, form, `name="opening_deposit"`)
	refusedForm(t, h.b.send("/rooms/"+h.p1+"/contracts", h.letForm(t, h.p1, "2025-06-10", nil)), "3.000.000")
	zero := h.let(t, h.p1, h.letForm(t, h.p1, "2025-06-10", url.Values{"opening_deposit": {"0"}}))
	wantIn(t, h.b.get("/contracts/"+zero), `data-opening="zero"`)
	entered := h.let(t, h.p2, h.letForm(t, h.p2, "2025-06-10", url.Values{"opening_deposit": {"2.000.000"}}))
	wantIn(t, h.b.get("/contracts/"+entered), `data-opening="entered"`, `data-deposit-held="2000000"`)
	fresh := h.let(t, h.p3, h.letForm(t, h.p3, "2027-03-05", nil))
	wantStatus(t, h.b.send("/contracts/"+fresh+"/opening/confirm-zero", nil), http.StatusConflict)
	wantStatus(t, h.b.send("/contracts/"+fresh+"/deposits", url.Values{"request_id": {h.b.formID("/contracts/" + fresh)},
		"type": {"opening"}, "amount": {"1.000.000"}, "on": {"2027-03-05"}}), http.StatusConflict)

	n := newHouse(t, s, "notebook")
	wantNotIn(t, n.b.get("/rooms/"+n.p1+"/contracts/new?move_in=2025-06-10"), `name="opening_deposit"`)
	old := n.let(t, n.p1, n.letForm(t, n.p1, "2025-06-10", nil))
	page := n.b.get("/contracts/" + old)
	wantIn(t, page, `data-deposit="notebook"`)
	wantNotIn(t, page, `data-deposit-held=`, `data-opening=`)
	n.b.sent("/contracts/"+old+"/deposits", url.Values{"request_id": {n.b.formID("/contracts/" + old)}, "type": {"received"},
		"amount": {"500.000"}, "on": {"2027-01-05"}})
	wantIn(t, n.b.get("/contracts/"+old), `data-deposit="notebook"`, `data-deposit-held="500000"`)
	wantStatus(t, n.b.send("/contracts/"+old+"/opening/confirm-zero", nil), http.StatusConflict)
}

// FIX-02: money can't be received after today; today is fine.
func TestDepositReceivedInFuture(t *testing.T) {
	s := newServer(t, opts{})
	h := newHouse(t, s, "app")
	c := h.let(t, h.p1, h.letForm(t, h.p1, "2027-03-05", nil))
	path := "/contracts/" + c
	today := s.clock.Now().In(billing.VN)
	send := func(on time.Time) resp {
		return h.b.send(path+"/deposits", url.Values{"request_id": {h.b.formID(path)}, "type": {"received"}, "amount": {"500.000"}, "on": {on.Format(time.DateOnly)}})
	}
	r := send(today.AddDate(0, 0, 1))
	wantStatus(t, r, http.StatusUnprocessableEntity)
	wantIn(t, r, `value="500.000"`, `id="deposits" open`)
	if n := countRows(t, s.env, `SELECT count(*) FROM deposit_entries WHERE contract_id = $1`, c); n != 0 {
		t.Errorf("%d entries after a deposit received tomorrow, want 0", n)
	}
	wantStatus(t, send(today), http.StatusSeeOther)
	undo := path + "/deposits/" + attr(t, h.b.get(path), `data-entry`) + "/reverse"
	back := func(on time.Time) resp {
		return h.b.send(undo, url.Values{"request_id": {h.b.formID(path)}, "on": {on.Format(time.DateOnly)}})
	}
	wantStatus(t, back(today.AddDate(0, 0, 1)), http.StatusUnprocessableEntity)
	if n := countRows(t, s.env, `SELECT count(*) FROM deposit_entries WHERE contract_id = $1`, c); n != 1 {
		t.Errorf("%d entries after an undo dated tomorrow, want 1", n)
	}
	wantStatus(t, back(today), http.StatusSeeOther)
}

// FIX-04: a name too long for the database's index, or text it can't store, is refused on the form, never with the error page.
func TestOddNames(t *testing.T) {
	s := newServer(t, opts{})
	h := newHouse(t, s, "app")
	fee := url.Values{"kind": {"other"}, "method": {"per_room"}, "price": {"1000"}, "from": {"2027-01"}}
	for i, c := range []struct {
		path string
		form url.Values
	}{{"/buildings", nil}, {"/buildings/" + h.bid, nil}, {"/buildings/" + h.bid + "/rooms", nil}, {"/rooms/" + h.p1, nil}, {"/buildings/" + h.bid + "/fees", fee}} {
		for what, name := range map[string]string{"101 characters": strings.Repeat("ấ", 101), "zero byte": "A\x00B", "not UTF-8": "A\xffB"} {
			f := url.Values{"name": {name}}
			for k, v := range c.form {
				f[k] = v
			}
			want := "100 ký tự"
			if what != "101 characters" {
				want = "Có ký tự không đọc được"
			}
			if r := h.b.send(c.path, f); r.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(r.body, want) {
				t.Errorf("%s, %s: status %d, want 422 with %q", c.path, what, r.StatusCode, want)
			}
		}
		f := url.Values{"name": {strings.Repeat("ấ", 99) + string(rune('a'+i))}}
		for k, v := range c.form {
			f[k] = v
		}
		wantStatus(t, h.b.send(c.path, f), http.StatusSeeOther)
	}
	c := h.let(t, h.p1, h.letForm(t, h.p1, "2027-03-05", nil))
	tenant := one(t, s.env, `SELECT tenant_id::text FROM contract_occupants WHERE contract_id = $1`, c)
	wantStatus(t, h.b.send("/tenants/"+tenant, url.Values{"full_name": {"A\x00B"}}), http.StatusUnprocessableEntity)
	// FIX-27: what she typed in the other fields stays.
	r := h.b.send("/tenants/"+tenant, url.Values{"full_name": {"A\x00B"}, "phone": {"0912 000 111"}})
	wantIn(t, r, `value="0912 000 111"`, `id="edit" open`, messages(t, "vi")["form.error_text"])
	r = h.b.send("/rooms/"+h.p1, url.Values{"name": {"A\x00B"}, "list_rent": {"3.210.000"}})
	wantStatus(t, r, http.StatusUnprocessableEntity)
	wantIn(t, r, `value="3.210.000"`, messages(t, "vi")["form.error_text"])
}

// AC-5: deposit routes: received, replay, mismatch, reversal and its refusals, input errors.
func TestDepositPages(t *testing.T) {
	s := newServer(t, opts{})
	h := newHouse(t, s, "app")
	c := h.let(t, h.p1, h.letForm(t, h.p1, "2027-03-05", nil))
	path := "/contracts/" + c
	rid := h.b.formID(path)
	f := url.Values{"request_id": {rid}, "type": {"received"}, "amount": {"500.000"}, "on": {"2027-03-05"}}
	first := h.b.send(path+"/deposits", f)
	wantStatus(t, first, http.StatusSeeOther)
	wantStatus(t, h.b.send(path+"/deposits", f), http.StatusSeeOther) // replay
	if n := countRows(t, s.env, `SELECT count(*) FROM deposit_entries WHERE contract_id = $1`, c); n != 1 {
		t.Errorf("%d entries after a replay, want 1", n)
	}
	f.Set("amount", "600.000")
	wantStatus(t, h.b.send(path+"/deposits", f), http.StatusConflict)
	for name, amount := range map[string]string{"letters": "abc", "zero": "0", "negative": "-1"} {
		r := h.b.send(path+"/deposits", url.Values{"request_id": {h.b.formID(path)}, "type": {"received"}, "amount": {amount}, "on": {"2027-03-05"}})
		if r.StatusCode != http.StatusUnprocessableEntity {
			t.Errorf("amount %s: status %d, want 422", name, r.StatusCode)
		}
	}
	page := h.b.get(path)
	entry := attr(t, page, `data-entry`)
	h.b.sent(path+"/deposits/"+entry+"/reverse", url.Values{"request_id": {h.b.formID(path)}, "on": {"2027-03-06"}})
	wantStatus(t, h.b.send(path+"/deposits/"+entry+"/reverse", url.Values{"request_id": {h.b.formID(path)}, "on": {"2027-03-06"}}), http.StatusConflict)
	reversal := one(t, s.env, `SELECT id::text FROM deposit_entries WHERE contract_id = $1 AND type = 'reversal'`, c)
	wantStatus(t, h.b.send(path+"/deposits/"+reversal+"/reverse", url.Values{"request_id": {h.b.formID(path)}, "on": {"2027-03-06"}}), http.StatusConflict)
	wantNotIn(t, h.b.get(path), `data-deposit-held="500000"`)
}

// AC-7, FR-7: a contract starting later leaves the room vacant today, shown as coming, and the room can't be archived.
func TestFutureContract(t *testing.T) {
	s := newServer(t, opts{})
	h := newHouse(t, s, "app")
	h.let(t, h.p1, h.letForm(t, h.p1, "2045-01-01", nil)) // after the test clock's today (2030s) and the database's
	wantIn(t, h.b.get("/buildings/"+h.bid), roomStatus(h.p1, "coming"))
	wantStatus(t, h.b.send("/rooms/"+h.p1+"/archive", nil), http.StatusConflict)
}

// AC-8: the change routes parse, refuse with her input kept, and redirect.
func TestContractChangePages(t *testing.T) {
	s := newServer(t, opts{})
	h := newHouse(t, s, "app")
	c := h.let(t, h.p1, h.letForm(t, h.p1, "2027-03-05", url.Values{"tenant_name_1": {"Người Ở Cùng Thử"}}))
	path := "/contracts/" + c
	h.b.sent(path+"/rent", url.Values{"from": {"2027-05"}, "rent": {"4.000.000"}})
	refusedForm(t, h.b.send(path+"/rent", url.Values{"from": {"15/05/2027"}, "rent": {"4.100.000"}}), "4.100.000")
	h.b.sent(path+"/vehicles", url.Values{"from": {"20/04/2027"}, "vehicles": {"2"}})
	refusedForm(t, h.b.send(path+"/vehicles", url.Values{"from": {"2027-04-21"}, "vehicles": {"x"}}), "x")
	refusedForm(t, h.b.send(path+"/vehicles", url.Values{"from": {"2027-01-01"}, "vehicles": {"3"}}), "3") // before move-in
	h.b.sent(path+"/evn", url.Values{"from": {"2027-04-01"}, "category": {"worker"}, "fully_declared": {"no"}, "lease_end": {"2028-01-01"}})
	h.b.sent(path+"/occupants", url.Values{"from": {"2027-04-02"}, "tenant_name": {"Người Mới Thử"}})
	page := h.b.get(path)
	wantIn(t, page, "Người Mới Thử", "4.000.000 đ")
	rep := one(t, s.env, `SELECT id::text FROM contract_occupants WHERE contract_id = $1 AND representative AND valid_to IS NULL`, c)
	next := one(t, s.env, `SELECT t.id::text FROM tenants t JOIN contract_occupants o ON o.tenant_id = t.id
		WHERE o.contract_id = $1 AND t.full_name = 'Người Mới Thử'`, c)
	refusedForm(t, h.b.send(path+"/occupants/"+rep+"/end", url.Values{"on": {"2027-05-10"}}), "2027-05-10")
	h.b.sent(path+"/occupants/"+rep+"/end", url.Values{"on": {"2027-05-10"}, "next_representative": {next}})
	other := one(t, s.env, `SELECT t.id::text FROM tenants t JOIN contract_occupants o ON o.tenant_id = t.id
		WHERE o.contract_id = $1 AND t.full_name = 'Người Ở Cùng Thử'`, c)
	h.b.sent(path+"/representative", url.Values{"from": {"2027-06-01"}, "tenant": {other}})
}

// AC-9: a paper settlement's undo rules over HTTP. The paper confirmation page itself is retired (SPEC-10 FR-17).
func TestMoveOutPages(t *testing.T) {
	s := newServer(t, opts{})
	h := newHouse(t, s, "notebook")
	c := h.let(t, h.p1, h.letForm(t, h.p1, "2025-06-10", nil))
	path := "/contracts/" + c
	h.b.sent(path+"/deposits", url.Values{"request_id": {h.b.formID(path)}, "type": {"received"}, "amount": {"1.000.000"}, "on": {"2027-01-05"}})
	ok(t, "settle on paper", h.settleOnPaper(t, s.env, c, "2027-02-15"))
	wantIn(t, h.b.get("/buildings/"+h.bid), roomStatus(h.p1, "vacant"))
	sid := attr(t, h.b.get(path), `data-settlement`)
	wantStatus(t, h.b.send(path+"/deposits", url.Values{"request_id": {h.b.formID(path)}, "type": {"received"}, "amount": {"1"}, "on": {"2027-02-01"}}), http.StatusConflict)
	h.b.sent(path+"/settlements/"+sid+"/undo", url.Values{"request_id": {h.b.formID(path)}})
	wantStatus(t, h.b.send(path+"/settlements/"+sid+"/undo", url.Values{"request_id": {h.b.formID(path)}}), http.StatusConflict)

	ok(t, "settle on paper again", h.settleOnPaper(t, s.env, c, "2027-02-20"))
	sid = attr(t, h.b.get(path), `data-settlement`)
	h.let(t, h.p1, h.letForm(t, h.p1, "2027-03-01", nil)) // the next tenant is scheduled
	wantStatus(t, h.b.send(path+"/settlements/"+sid+"/undo", url.Values{"request_id": {h.b.formID(path)}}), http.StatusConflict)
}

// AC-10, FR-7, Q-33: occupied rooms can't be archived or deleted; an ended one can; cancel and delete over HTTP.
func TestRoomLifecycleWithContracts(t *testing.T) {
	s := newServer(t, opts{})
	h := newHouse(t, s, "app")
	c := h.let(t, h.p1, h.letForm(t, h.p1, "2027-03-05", nil))
	wantStatus(t, h.b.send("/rooms/"+h.p1+"/archive", nil), http.StatusConflict)
	wantStatus(t, h.b.send("/rooms/"+h.p1+"/delete", nil), http.StatusConflict)
	h.b.sent("/rooms/"+h.p1, url.Values{"name": {"P1"}, "under_repair": {"on"}})
	wantIn(t, h.b.get("/buildings/"+h.bid), roomStatus(h.p1, "occupied-repair"))
	h.b.sent("/contracts/"+c+"/cancel", url.Values{"reason": {"entered_by_mistake"}})
	wantIn(t, h.b.get("/contracts/"+c), `data-cancelled`)
	wantIn(t, h.b.get("/buildings/"+h.bid), roomStatus(h.p1, "repair"))

	fresh := h.let(t, h.p2, h.letForm(t, h.p2, "2027-03-05", nil))
	h.b.sent("/contracts/"+fresh+"/delete", nil)
	wantStatus(t, h.b.get("/contracts/"+fresh), http.StatusNotFound)

	old := h.let(t, h.p3, h.letForm(t, h.p3, "2025-06-10", url.Values{"opening_deposit": {"0"}}))
	ok(t, "settle on paper", h.settleOnPaper(t, s.env, old, "2026-06-01"))
	h.b.sent("/rooms/"+h.p3+"/archive", nil)                                                                       // ended in the past
	wantStatus(t, h.b.send("/contracts/"+old+"/cancel", url.Values{"reason": {"duplicate"}}), http.StatusConflict) // settled
}

// AC-12: changes made through the pages are logged with the signed-in user; tenants never.
func TestContractsLogged(t *testing.T) {
	s := newServer(t, opts{})
	h := newHouse(t, s, "app")
	c := h.let(t, h.p1, h.letForm(t, h.p1, "2027-03-05", url.Values{"deposit": {"1.000.000"}}))
	h.b.sent("/contracts/"+c+"/rent", url.Values{"from": {"2027-05"}, "rent": {"4.000.000"}})
	for entity, min := range map[string]int{"rental_setup": 1, "contracts": 1, "contract_rents": 3, "contract_vehicles": 1,
		"contract_occupants": 1, "contract_evn_facts": 1, "meters": 2, "readings": 2, "deposit_entries": 1} {
		if n := countRows(t, s.env, `SELECT count(*) FROM activity_log WHERE landlord_id = $1 AND entity = $2 AND user_id = $3`, h.l.ID, entity, h.l.UserID); n < min {
			t.Errorf("%s: %d entries with the user, want at least %d", entity, n, min)
		}
	}
	if n := countRows(t, s.env, `SELECT count(*) FROM activity_log WHERE landlord_id = $1 AND (entity = 'tenants' OR user_id IS NULL)`, h.l.ID); n != 0 {
		t.Errorf("%d log entries for tenants or without a user", n)
	}
}

// AC-13: landlord A with B's ids on every route → 404, B unchanged, then B succeeds; nested and mismatched ids → 404.
func TestContractsIsolation(t *testing.T) {
	s := newServer(t, opts{})
	a := newHouse(t, s, "app")
	b := newHouse(t, s, "app")
	c := b.let(t, b.p1, b.letForm(t, b.p1, "2025-06-10", url.Values{"opening_deposit": {"0"}, "tenant_name_1": {"Người B Hai"}}))
	path := "/contracts/" + c
	occupant := func(name string) string {
		return one(t, s.env, `SELECT o.id::text FROM contract_occupants o JOIN tenants t ON t.id = o.tenant_id
			WHERE o.contract_id = $1 AND t.full_name = $2 AND o.valid_to IS NULL`, c, name)
	}
	entry := func() string {
		return one(t, s.env, `SELECT id::text FROM deposit_entries WHERE contract_id = $1 AND type = 'received'`, c)
	}
	var c2 string
	isolatedSteps(t, s, a.b, b.b, b.l.ID, []step{
		func() route { return route{"GET", "/rooms/" + b.p2 + "/contracts/new", nil} },
		func() route { return route{"GET", path, nil} },
		func() route {
			return route{"POST", path + "/rent", url.Values{"from": {"2027-06"}, "rent": {"3.500.000"}}}
		},
		func() route {
			return route{"POST", path + "/vehicles", url.Values{"from": {"2027-06-02"}, "vehicles": {"2"}}}
		},
		func() route {
			return route{"POST", path + "/evn", url.Values{"from": {"2027-06-02"}, "category": {"worker"}}}
		},
		func() route {
			b.b.sent(path+"/rent", url.Values{"from": {"2044-01"}, "rent": {"3.500.000"}}) // B schedules a change to withdraw
			return route{"POST", path + "/withdraw", url.Values{"kind": {"rent"}, "on": {"2044-01-01"}}}
		},
		func() route {
			return route{"POST", path + "/occupants", url.Values{"from": {"2027-06-03"}, "tenant_name": {"Người B Ba"}}}
		},
		func() route {
			tid := one(t, s.env, `SELECT id::text FROM tenants WHERE landlord_id = $1 AND full_name = 'Người B Ba'`, b.l.ID)
			return route{"POST", path + "/representative", url.Values{"from": {"2027-06-04"}, "tenant": {tid}}}
		},
		func() route {
			return route{"POST", path + "/occupants/" + occupant("Người B Hai") + "/end", url.Values{"on": {"2027-06-05"}}}
		},
		func() route {
			return route{"POST", path + "/deposits", url.Values{"request_id": {b.b.formID(path)}, "type": {"received"}, "amount": {"100.000"}, "on": {"2027-06-05"}}}
		},
		func() route {
			return route{"POST", path + "/deposits/" + entry() + "/reverse", url.Values{"request_id": {b.b.formID(path)}, "on": {"2027-06-06"}}}
		},
		func() route { return route{"POST", path + "/opening/confirm-zero", nil} },
		func() route { return route{"GET", path + "/move-out", nil} },
		func() route {
			ok(t, "B settles on paper", b.settleOnPaper(t, s.env, c, "2027-07-01")) // the paper page is retired (SPEC-10 FR-17)
			sid := attr(t, b.b.get(path), `data-settlement`)
			return route{"POST", path + "/settlements/" + sid + "/undo", url.Values{"request_id": {b.b.formID(path)}}}
		},
		func() route { return route{"POST", path + "/cancel", url.Values{"reason": {"entered_by_mistake"}}} },
		func() route {
			return route{"POST", "/rooms/" + b.p2 + "/contracts", b.letForm(t, b.p2, "2027-03-05", nil)}
		},
		func() route {
			c2 = one(t, s.env, `SELECT id::text FROM contracts WHERE room_id = $1`, b.p2)
			return route{"POST", "/contracts/" + c2 + "/delete", nil}
		},
	})

	// Nested: A's own contract with B's occupant, entry and settlement ids → 404, nothing changes.
	ca := a.let(t, a.p1, a.letForm(t, a.p1, "2027-03-05", url.Values{"deposit": {"200.000"}}))
	ca2 := a.let(t, a.p2, a.letForm(t, a.p2, "2027-03-05", nil))
	bOcc := occupant("Người Thuê Thử")
	bEntry := one(t, s.env, `SELECT id::text FROM deposit_entries WHERE contract_id = $1 LIMIT 1`, c)
	bSettle := one(t, s.env, `SELECT id::text FROM paper_settlements WHERE contract_id = $1 LIMIT 1`, c)
	aEntry := one(t, s.env, `SELECT id::text FROM deposit_entries WHERE contract_id = $1`, ca)
	snapA, snapB := contractData(t, s.env, a.l.ID), contractData(t, s.env, b.l.ID)
	beforeA, beforeB := snapA(), snapB()
	for _, r := range []route{
		{"POST", "/contracts/" + ca + "/occupants/" + bOcc + "/end", url.Values{"on": {"2027-06-01"}}},
		{"POST", "/contracts/" + ca + "/deposits/" + bEntry + "/reverse", url.Values{"request_id": {a.b.formID("/contracts/" + ca)}, "on": {"2027-06-01"}}},
		{"POST", "/contracts/" + ca + "/settlements/" + bSettle + "/undo", url.Values{"request_id": {a.b.formID("/contracts/" + ca)}}},
		{"POST", "/contracts/" + ca2 + "/deposits/" + aEntry + "/reverse", url.Values{"request_id": {a.b.formID("/contracts/" + ca2)}, "on": {"2027-06-01"}}},
	} {
		if res := a.b.do(r.method, r.path, r.form, sameOrigin); res.StatusCode != http.StatusNotFound {
			t.Errorf("%s %s: status %d, want 404", r.method, r.path, res.StatusCode)
		}
	}
	if snapA() != beforeA || snapB() != beforeB {
		t.Error("a nested or mismatched id changed data")
	}
}

// AC-14: signed out → /login, Admin → 404, cross-site POST → 403 on every new route.
func TestContractsNeedLandlord(t *testing.T) {
	s := newServer(t, opts{})
	h := newHouse(t, s, "app")
	c := h.let(t, h.p1, h.letForm(t, h.p1, "2027-03-05", url.Values{"deposit": {"100.000"}}))
	e := one(t, s.env, `SELECT id::text FROM deposit_entries WHERE contract_id = $1`, c)
	o := one(t, s.env, `SELECT id::text FROM contract_occupants WHERE contract_id = $1`, c)
	path := "/contracts/" + c
	snapshot := contractData(t, s.env, h.l.ID)
	before := snapshot()
	routes := []route{
		{"GET", "/setup", nil}, {"POST", "/setup", url.Values{"first_period": {"2027-01"}, "deposit_mode": {"app"}}},
		{"GET", "/rooms/" + h.p2 + "/contracts/new", nil}, {"POST", "/rooms/" + h.p2 + "/contracts", url.Values{"move_in": {"2027-03-05"}}},
		{"GET", path, nil}, {"POST", path + "/rent", url.Values{"from": {"2027-06"}, "rent": {"1"}}},
		{"POST", path + "/vehicles", url.Values{"from": {"2027-06-01"}, "vehicles": {"1"}}},
		{"POST", path + "/evn", url.Values{"from": {"2027-06-01"}}},
		{"POST", path + "/withdraw", url.Values{"kind": {"rent"}, "on": {"2044-01-01"}}},
		{"POST", path + "/occupants", url.Values{"from": {"2027-06-01"}, "tenant_name": {"X"}}},
		{"POST", path + "/occupants/" + o + "/end", url.Values{"on": {"2027-06-01"}}},
		{"POST", path + "/representative", url.Values{"from": {"2027-06-01"}}},
		{"POST", path + "/deposits", url.Values{"type": {"received"}, "amount": {"1"}}},
		{"POST", path + "/deposits/" + e + "/reverse", nil},
		{"POST", path + "/opening/confirm-zero", nil},
		{"GET", path + "/move-out", nil}, {"POST", path + "/move-out", url.Values{"moved_out_on": {"2027-06-01"}}},
		{"POST", path + "/settlements/" + e + "/undo", nil},
		{"POST", path + "/cancel", url.Values{"reason": {"duplicate"}}}, {"POST", path + "/delete", nil},
	}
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
			if res := h.b.do(r.method, r.path, r.form, map[string]string{"Sec-Fetch-Site": "cross-site"}); res.StatusCode != http.StatusForbidden {
				t.Errorf("cross-site %s %s: %d, want 403", r.method, r.path, res.StatusCode)
			}
		}
	}
	if snapshot() != before {
		t.Error("a refused request changed the landlord's data")
	}
}

// §4 failure: with the database unreachable the new pages show the error page and leak nothing.
func TestContractsDatabaseDown(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), "postgres://app:x@127.0.0.1:1/rentrooms_test?connect_timeout=1&sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	live := newServer(t, opts{})
	h := newHouse(t, live, "app")
	s := newServer(t, opts{pool: pool})
	b := s.withCookie(t, h.b.session())
	for _, r := range []resp{b.get("/setup"), b.get("/rooms/" + h.p1 + "/contracts/new"),
		b.send("/rooms/"+h.p1+"/contracts", url.Values{"move_in": {"2027-03-05"}, "tenant_name_0": {"Người Mất Mạng"}})} {
		wantStatus(t, r, http.StatusServiceUnavailable)
		if !pageIn(r.body, "vi") {
			t.Errorf("%s %s: error page not in her language", r.Request.Method, r.Request.URL.Path)
		}
		wantNotIn(t, r, "127.0.0.1", "dial", "goroutine", "pgx", "panic", "Người Mất Mạng")
	}
	if strings.Contains(s.logs.String(), "Người Mất Mạng") {
		t.Error("the server log holds the tenant's name")
	}
}

// settleOnPaper settles c on day as the retired paper page did (SPEC-10 FR-17) and returns its refusal.
func (h house) settleOnPaper(t *testing.T, env *testdb.Env, c, day string) error {
	t.Helper()
	d, err := time.Parse(time.DateOnly, day)
	if err != nil {
		t.Fatal(err)
	}
	return db.InTx(t.Context(), env.App, h.l.ID, h.l.UserID, func(tx pgx.Tx) error {
		st, err := rental.LoadDeposit(t.Context(), tx, c)
		if err != nil {
			return err
		}
		_, err = rental.Settle(t.Context(), tx, rental.Settlement{RequestID: newUUID(t, tx), ContractID: c,
			MoveOut: billing.Date(d.Year(), d.Month(), d.Day()), SeenHeld: st.Held, SeenLastEntry: st.LastEntryID})
		return err
	})
}

// C-04-007 review: an unknown deposit never reads 0 đ; retries, refusals and scheduled changes behave on the pages.
func TestContractPageReview(t *testing.T) {
	s := newServer(t, opts{})

	// A notebook deposit and a reversed opening are unknown, not 0 đ (AC-4).
	n := newHouse(t, s, "notebook")
	old := n.let(t, n.p1, n.letForm(t, n.p1, "2025-06-10", nil))
	wantNotIn(t, n.b.get("/contracts/"+old), `>0 đ<`)
	wantNotIn(t, n.b.get("/rooms/"+n.p1), `>0 đ<`)
	h := newHouse(t, s, "app")
	c := h.let(t, h.p1, h.letForm(t, h.p1, "2025-06-10", url.Values{"opening_deposit": {"2.000.000"}}))
	page := h.b.get("/contracts/" + c)
	h.b.sent("/contracts/"+c+"/deposits/"+attr(t, page, `data-entry`)+"/reverse",
		url.Values{"request_id": {h.b.formID("/contracts/" + c)}, "on": {attr(t, page, `name="on" value`)}})
	page = h.b.get("/contracts/" + c)
	wantIn(t, page, `data-opening="missing"`)
	wantNotIn(t, page, `>0 đ<`)
	wantIn(t, h.b.get("/contracts/"+c+"/move-out"), `data-opening="missing"`)

	// A form shown for a new tenancy and posted with an earlier move-in is shown again with the old-deposit field.
	shape := attr(t, h.b.get("/rooms/"+h.p3+"/contracts/new"), `name="shown_for" value`)
	again := h.b.send("/rooms/"+h.p3+"/contracts", h.letForm(t, h.p3, "2025-06-10", url.Values{"shown_for": {shape}}))
	wantStatus(t, again, http.StatusUnprocessableEntity)
	wantIn(t, again, `name="opening_deposit"`, `aria-describedby="c-in-err"`)

	// A refusal in the third tenant slot shows beside that slot, with the roommates' section open.
	third := h.b.send("/rooms/"+h.p3+"/contracts", h.letForm(t, h.p3, "2027-03-05",
		url.Values{"tenant_name_2": {"Người Thứ Ba"}, "tenant_phone_2": {"09abc"}}))
	wantStatus(t, third, http.StatusUnprocessableEntity)
	wantIn(t, third, `aria-describedby="t2-phone-err"`, `<details class="inline-card" open>`)

	// Add occupant twice with one request_id: one occupant. Two people with the same name, no phone and other ID numbers,
	// each from their own form: two occupants.
	c2 := h.let(t, h.p2, h.letForm(t, h.p2, "2027-03-05", nil))
	p2 := "/contracts/" + c2
	add := url.Values{"request_id": {h.b.formID(p2)}, "from": {"2027-04-01"}, "tenant_name": {"Người Ở Cùng Thử"}, "tenant_phone": {"0900000099"}}
	h.b.sent(p2+"/occupants", add)
	h.b.sent(p2+"/occupants", add)
	if n := one(t, s.env, `SELECT count(*) FROM contract_occupants WHERE contract_id = $1`, c2); n != "2" {
		t.Errorf("occupants after a double tap: %s, want 2", n)
	}
	for _, id := range []string{"079300000001", "079300000002"} {
		h.b.sent(p2+"/occupants", url.Values{"request_id": {h.b.formID(p2)}, "from": {"2027-04-02"}, "tenant_name": {"Người Trùng Tên"},
			"tenant_id_number": {id}})
	}
	if n := one(t, s.env, `SELECT count(*) FROM contract_occupants WHERE contract_id = $1`, c2); n != "4" {
		t.Errorf("occupants after two people with one name: %s, want 4", n)
	}

	// Another landlord's tenant, picked or named as representative: 404 and nothing changes (AC-13).
	foreign := one(t, s.env, `SELECT tenant_id::text FROM contract_occupants WHERE contract_id = $1`, old)
	before := contractData(t, s.env, h.l.ID)()
	wantStatus(t, h.b.send(p2+"/occupants", url.Values{"from": {"2027-05-01"}, "tenant_pick": {foreign}}), http.StatusNotFound)
	wantStatus(t, h.b.send(p2+"/representative", url.Values{"from": {"2027-05-01"}, "tenant": {foreign}}), http.StatusNotFound)
	wantStatus(t, h.b.send("/rooms/"+h.p3+"/contracts", h.letForm(t, h.p3, "2027-03-05", url.Values{"tenant_name_0": {""}, "tenant_pick_0": {foreign}})),
		http.StatusNotFound)
	if contractData(t, s.env, h.l.ID)() != before {
		t.Error("a foreign tenant id changed her data")
	}

	// A representative from a later day doesn't title the page yet.
	other := one(t, s.env, `SELECT t.id::text FROM tenants t JOIN contract_occupants o ON o.tenant_id = t.id
		WHERE o.contract_id = $1 AND t.full_name = 'Người Ở Cùng Thử'`, c2)
	h.b.sent(p2+"/representative", url.Values{"from": {"2045-01-01"}, "tenant": {other}})
	wantIn(t, h.b.get(p2), `<h1 class="page-title">P2 · Người Thuê Thử</h1>`)

	// A 409 on a sub-form keeps the form open with what she typed.
	rid := h.b.formID(p2)
	h.b.sent(p2+"/deposits", url.Values{"request_id": {rid}, "type": {"received"}, "amount": {"100.000"}, "on": {"2027-03-05"}})
	reused := h.b.send(p2+"/deposits", url.Values{"request_id": {rid}, "type": {"received"}, "amount": {"777.000"}, "on": {"2027-03-05"}})
	wantStatus(t, reused, http.StatusConflict)
	wantIn(t, reused, `value="777.000"`, `id="deposits" open`)

	// A move-out before a scheduled change is refused; withdrawing the scheduled changes lets it through.
	h.b.sent(p2+"/rent", url.Values{"from": {"2044-01"}, "rent": {"3.500.000"}})
	wantRental(t, "settle before a scheduled change", h.settleOnPaper(t, s.env, c2, "2028-01-01"), rental.ChangesAfter)
	wantIn(t, h.b.get(p2), `name="kind" value="rent"`, `name="kind" value="occupants"`)
	wantStatus(t, h.b.send(p2+"/withdraw", url.Values{"kind": {"vehicles"}, "on": {"2027-03-05"}}), http.StatusConflict) // in force
	h.b.sent(p2+"/withdraw", url.Values{"kind": {"rent"}, "on": {"2044-01-01"}})
	wantStatus(t, h.b.send(p2+"/withdraw", url.Values{"kind": {"rent"}, "on": {"2044-01-01"}}), http.StatusConflict) // already gone
	h.b.sent(p2+"/withdraw", url.Values{"kind": {"occupants"}, "on": {"2045-01-01"}})
	if v := one(t, s.env, `SELECT count(*) || '|' || min(rent) FROM contract_rents WHERE contract_id = $1 AND valid_to IS NULL`, c2); v != "1|3000000" {
		t.Errorf("open rent rows after withdrawing: %s, want 1|3000000", v)
	}
	if v := one(t, s.env, `SELECT t.full_name FROM contract_occupants o JOIN tenants t ON t.id = o.tenant_id
		WHERE o.contract_id = $1 AND o.representative AND o.valid_to IS NULL`, c2); v != "Người Thuê Thử" {
		t.Errorf("representative after withdrawing: %q", v)
	}
	ok(t, "settle after withdrawing", h.settleOnPaper(t, s.env, c2, "2028-01-01"))

	// Setup refused once fixed shows what is stored, not the attempt.
	fixed := h.b.send("/setup", url.Values{"first_period": {"2030-05"}, "deposit_mode": {"notebook"}})
	wantStatus(t, fixed, http.StatusConflict)
	wantIn(t, fixed, "01/2027")
	wantNotIn(t, fixed, "05/2030", "2030-05")

	// After a move-out is undone, delete is no longer offered.
	c3 := h.let(t, h.p3, h.letForm(t, h.p3, "2027-03-05", nil))
	wantIn(t, h.b.get("/contracts/"+c3), `/contracts/`+c3+`/delete"`)
	ok(t, "settle on paper", h.settleOnPaper(t, s.env, c3, "2027-06-01"))
	h.b.sent("/contracts/"+c3+"/settlements/"+attr(t, h.b.get("/contracts/"+c3), `data-settlement`)+"/undo",
		url.Values{"request_id": {h.b.formID("/contracts/" + c3)}})
	wantNotIn(t, h.b.get("/contracts/"+c3), `/contracts/`+c3+`/delete"`)
}
