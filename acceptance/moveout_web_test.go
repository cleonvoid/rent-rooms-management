package acceptance

// SPEC-10 HTTP tests (C-10-001, green in C-10-007). Fixtures are moveout_test.go's: the bill house with M (P5), M's January
// billed at 120.000, a deposit of 3.000.000 received; the clock is 2027-02-20.
//
// Contract the pages and routes keep for these tests:
//   - GET /contracts/{id}/move-out[?date=YYYY-MM-DD] (today without a date): a form action="/contracts/{id}/move-out" whose
//     inputs are written exactly as name="request_id" value="…", name="date" value="YYYY-MM-DD", name="fingerprint" value="…";
//     deductions name="damage", name="cleaning", name="other_fee"; name="notebook_checked" and name="electricity_unchecked"
//     checkboxes (value="1") only when they are needed. data-ready="yes|no"; data-settlement-total="{VND}" or
//     data-settlement="none"; data-apply, data-refund, data-owed and data-credit="{VND}"; each problem data-problem="{reason}";
//     the notebook line data-notebook="yes". A cancelled, paper-settled or moved-out contract → 303 to /contracts/{id}.
//   - POST /contracts/{id}/move-out (request_id, date, fingerprint, damage, cleaning, other_fee, notebook_checked,
//     electricity_unchecked): 303 /contracts/{id}; 409 or 422 with data-reason, the typed values kept.
//   - Contract page of a moved-out contract: data-moved-out="YYYY-MM-DD" and href="/bills/{settlement id}" when it has one; no
//     href="/contracts/{id}/move-out"; the refund form action="/contracts/{id}/refund" (request_id, amount (grouped, filled with
//     what is held), method, date) while held > 0; each refund data-entry-type="refunded" with a form
//     action="/contracts/{id}/refund/{entry}/reverse" while live; the credit return form action="/contracts/{id}/credit-return"
//     while there is credit; each credit return data-payment-kind="credit_return" with a form
//     action="/contracts/{id}/credit-return/{payment}/reverse"; action="/contracts/{id}/move-out/undo" only with no bill.
//   - Bill page: a moved-out contract's monthly bill has no action="/bills/{id}/void" and no action="/bills/{id}/adjustments";
//     a settlement bill's void form carries name="request_id".
//   - POST /contracts/{id}/refund · /credit-return · …/reverse · /move-out/undo → 303 /contracts/{id}; 409 or 422 with data-reason.

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/cleonvoid/rent-rooms-management/internal/bills"
	"github.com/cleonvoid/rent-rooms-management/internal/testdb"
)

// moWebHouse is the web house on 2027-02-20 with M's January billed and 3.000.000 of deposit received.
func moWebHouse(t *testing.T) (*server, *billHouse, *browser, string) {
	t.Helper()
	s := newServer(t, opts{clock: at(2027, 2, 20)})
	h, b := webHouse(t, s, leaseM)
	c := h.extra["P5"].id
	committedSuper(t, s.env, h.l, func(tx pgx.Tx) {
		seedBill(t, tx, h.l, c, "2027-01-01", rentLine(120_000))
		receive(t, tx, c, 3_000_000)
	})
	return s, h, b, c
}

// moForm is the move-out page's form for c on date, with the electricity box ticked.
func moForm(t *testing.T, b *browser, c, date string) url.Values {
	t.Helper()
	page := b.get("/contracts/" + c + "/move-out?date=" + date)
	wantStatus(t, page, http.StatusOK)
	return url.Values{"request_id": {attr(t, page, `name="request_id" value`)}, "date": {attr(t, page, `name="date" value`)},
		"fingerprint": {attr(t, page, `name="fingerprint" value`)}, "electricity_unchecked": {"1"}}
}

// AC-11, §3 Routes: the page, refusals that keep what she typed, the move-out, the moved-out contract and its bills, the
// refund and its reversal, a rental change answered 409, the undo through the settlement's void.
func TestMovedOutRoutes(t *testing.T) {
	s, _, b, c := moWebHouse(t)
	path := "/contracts/" + c
	page := b.get(path + "/move-out?date=2027-02-16")
	wantIn(t, page, `action="`+path+`/move-out"`, `data-settlement-total="1880000"`, `data-ready="no"`, `name="electricity_unchecked"`,
		`data-problem="electricity_unconfirmed"`, `data-apply="2000000"`, `data-refund="1000000"`)

	f := moForm(t, b, c, "2027-02-16")
	f.Del("electricity_unchecked")
	r := b.send(path+"/move-out", f)
	wantStatus(t, r, http.StatusConflict)
	wantIn(t, r, "data-reason")
	late := moForm(t, b, c, "2027-02-16")
	late.Set("date", "2027-02-21")
	late.Set("cleaning", "150.000")
	refusedForm(t, b.send(path+"/move-out", late), "2027-02-21", "150.000")

	wantRedirect(t, b.send(path+"/move-out", moForm(t, b, c, "2027-02-16")), path)
	settlement := one(t, s.env, `SELECT id::text FROM bills WHERE contract_id = $1 AND type = 'settlement'`, c)
	jan := one(t, s.env, `SELECT id::text FROM bills WHERE contract_id = $1 AND type = 'monthly'`, c)
	contract := b.get(path)
	wantIn(t, contract, `data-moved-out="2027-02-16"`, `href="/bills/`+settlement+`"`, `action="`+path+`/refund"`, `name="amount" value="1.000.000"`)
	wantNotIn(t, contract, `href="`+path+`/move-out"`, `action="`+path+`/move-out/undo"`)
	wantNotIn(t, b.get("/bills/"+jan), `action="/bills/`+jan+`/void"`, `action="/bills/`+jan+`/adjustments"`)
	wantIn(t, b.get("/bills/"+settlement), `action="/bills/`+settlement+`/void"`, `name="request_id"`)
	wantRedirect(t, b.get(path+"/move-out"), path) // the page of a moved-out contract sends her back; a post is refused
	wantStatus(t, b.send(path+"/move-out", url.Values{"request_id": {newUUID(t, nil)}, "date": {"2027-02-17"}, "electricity_unchecked": {"1"}}), http.StatusConflict)

	refund := url.Values{"request_id": {b.formID(path)}, "amount": {"1.000.000"}, "method": {"cash"}, "date": {"2027-02-20"}}
	wantRedirect(t, b.send(path+"/refund", refund), path)
	entry := one(t, s.env, `SELECT id::text FROM deposit_entries WHERE contract_id = $1 AND type = 'refunded'`, c)
	wantIn(t, b.get(path), `data-entry-type="refunded"`, `action="`+path+`/refund/`+entry+`/reverse"`)
	wantStatus(t, b.send(path+"/refund", url.Values{"request_id": {b.formID(path)}, "amount": {"1"}, "method": {"cash"}, "date": {"2027-02-20"}}), http.StatusConflict)
	wantStatus(t, b.send(path+"/deposits", url.Values{"request_id": {b.formID(path)}, "type": {"received"}, "amount": {"100.000"}, "on": {"2027-02-20"}}), http.StatusConflict)
	wantRedirect(t, b.send(path+"/refund/"+entry+"/reverse", url.Values{"request_id": {b.formID(path)}}), path)

	wantRedirect(t, b.send("/bills/"+settlement+"/void", url.Values{"reason": {bills.VoidWrongReading}, "request_id": {newUUID(t, nil)}}), "/bills/"+settlement)
	wantNotIn(t, b.get(path), `data-moved-out="`)
	wantIn(t, b.get(path), `href="`+path+`/move-out"`)
}

// AC-12, FR-17: a paper-settled contract offers no move-out until its paper settlement is undone, which still works.
func TestPaperThenMoveOutPage(t *testing.T) {
	s, h, b, _ := moWebHouse(t)
	d := "/contracts/" + h.d.id
	wantRedirect(t, b.get(d+"/move-out"), d)
	sid := one(t, s.env, `SELECT id::text FROM paper_settlements WHERE contract_id = $1`, h.d.id)
	page := b.get(d)
	wantIn(t, page, `action="`+d+`/settlements/`+sid+`/undo"`)
	wantNotIn(t, page, `name="moved_out_on"`)
	wantRedirect(t, b.send(d+"/settlements/"+sid+"/undo", url.Values{"request_id": {b.formID(d)}}), d)
	wantIn(t, b.get(d+"/move-out?date=2027-01-20"), `action="`+d+`/move-out"`, `name="fingerprint"`)
}

// AC-13: after the flows, no tenant name in the server log.
func TestMoveOutNoPersonalData(t *testing.T) {
	s, _, b, c := moWebHouse(t)
	b.get("/contracts/" + c + "/move-out?date=2027-02-16")
	wantRedirect(t, b.send("/contracts/"+c+"/move-out", moForm(t, b, c, "2027-02-16")), "/contracts/"+c)
	b.get("/contracts/" + c)
	for _, name := range []string{leaseM.representName, leaseM.representName + " bạn"} {
		if strings.Contains(s.logs.String(), name) {
			t.Errorf("%q is in the server log", name)
		}
	}
}

func moData(t *testing.T, env *testdb.Env, landlordID string) func() string {
	return func() string {
		return one(t, env, `SELECT coalesce(string_agg(r, '|' ORDER BY r), '') FROM (
			SELECT to_jsonb(x)::text r FROM move_outs x WHERE landlord_id = $1 UNION ALL
			SELECT to_jsonb(x)::text FROM bills x WHERE landlord_id = $1 UNION ALL
			SELECT to_jsonb(x)::text FROM deposit_entries x WHERE landlord_id = $1 UNION ALL
			SELECT to_jsonb(x)::text FROM payments x WHERE landlord_id = $1 UNION ALL
			SELECT to_jsonb(x)::text FROM contracts x WHERE landlord_id = $1 UNION ALL
			SELECT to_jsonb(x)::text FROM activity_log x WHERE landlord_id = $1) s`, landlordID)
	}
}

// moRoutes are row 10's routes on the owner's moved-out contract c with settlement bill bill.
func moRoutes(t *testing.T, c, bill, entry, payment string) []route {
	p := "/contracts/" + c
	money := func() url.Values {
		return url.Values{"request_id": {newUUID(t, nil)}, "amount": {"1.000"}, "method": {"cash"}, "date": {"2027-02-20"}}
	}
	return []route{
		{"GET", p + "/move-out?date=2027-02-16", nil},
		{"POST", p + "/move-out", url.Values{"request_id": {newUUID(t, nil)}, "date": {"2027-02-16"}, "electricity_unchecked": {"1"}}},
		{"POST", p + "/move-out/ack", url.Values{"date": {"2027-02-16"}, "flat": {"1"}, "comparison": {"1"}}},
		{"POST", p + "/move-out/undo", url.Values{"request_id": {newUUID(t, nil)}, "move_out": {newUUID(t, nil)}}},
		{"POST", p + "/refund", money()},
		{"POST", p + "/refund/" + entry + "/reverse", url.Values{"request_id": {newUUID(t, nil)}}},
		{"POST", p + "/credit-return", money()},
		{"POST", p + "/credit-return/" + payment + "/reverse", url.Values{"request_id": {newUUID(t, nil)}}},
		{"POST", "/bills/" + bill + "/void", url.Values{"reason": {bills.VoidWrongReading}, "request_id": {newUUID(t, nil)}}},
	}
}

// movedOutWeb moves M out through the page and records a refund; it returns the settlement and the refund entry.
func movedOutWeb(t *testing.T, s *server, b *browser, c string) (bill, entry string) {
	t.Helper()
	wantRedirect(t, b.send("/contracts/"+c+"/move-out", moForm(t, b, c, "2027-02-16")), "/contracts/"+c)
	wantRedirect(t, b.send("/contracts/"+c+"/refund", url.Values{"request_id": {b.formID("/contracts/" + c)}, "amount": {"500.000"},
		"method": {"cash"}, "date": {"2027-02-20"}}), "/contracts/"+c)
	return one(t, s.env, `SELECT id::text FROM bills WHERE contract_id = $1 AND type = 'settlement'`, c),
		one(t, s.env, `SELECT id::text FROM deposit_entries WHERE contract_id = $1 AND type = 'refunded'`, c)
}

// AC-15: landlord A with B's contract, bill, entry and payment ids on every route → 404, B unchanged.
func TestMoveOutIsolation(t *testing.T) {
	s, h, b, c := moWebHouse(t)
	bill, entry := movedOutWeb(t, s, b, c)
	payment := one(t, s.env, `SELECT id::text FROM payments WHERE contract_id = $1`, c)
	_, a := signedIn(t, s)
	snapshot := moData(t, s.env, h.l.ID)
	for _, r := range moRoutes(t, c, bill, entry, payment) {
		testdb.AssertOtherLandlord404(t, a.c, r.request(t, s), snapshot)
	}
}

// AC-15: signed out → /login, Admin → 404, cross-site → 403.
func TestMoveOutNeedLandlord(t *testing.T) {
	s, h, b, c := moWebHouse(t)
	bill, entry := movedOutWeb(t, s, b, c)
	payment := one(t, s.env, `SELECT id::text FROM payments WHERE contract_id = $1`, c)
	needLandlord(t, s, b, h.l.ID, moRoutes(t, c, bill, entry, payment))
}

// C-10-007 review: a stale reverse form for a received deposit on a moved-out contract says why (409 with the message on
// top, not a silent page); the language switch on the move-out page keeps the date and deductions she picked.
func TestMovedOutStaleForms(t *testing.T) {
	s, _, b, c := moWebHouse(t)
	path := "/contracts/" + c
	page := b.get(path + "/move-out?date=2027-02-16&cleaning=150.000")
	wantIn(t, page, `value="/contracts/`+c+`/move-out?date=2027-02-16&amp;cleaning=150.000"`)
	wantRedirect(t, b.send(path+"/move-out", moForm(t, b, c, "2027-02-16")), path)
	received := one(t, s.env, `SELECT id::text FROM deposit_entries WHERE contract_id = $1 AND type = 'received'`, c)
	r := b.send(path+"/deposits/"+received+"/reverse", url.Values{"request_id": {newUUID(t, nil)}, "on": {"2027-02-20"}})
	wantStatus(t, r, http.StatusConflict)
	wantIn(t, r, `role="alert"`, messages(t, "vi")["contract.error_moved_out"])
}

// FIX-06: the move-out page itself takes her acknowledgement and comes back with the same date and deductions.
func TestMoveOutPageAck(t *testing.T) {
	s := newServer(t, opts{env: vatEnv(t), clock: at(2027, 2, 20)})
	h, b := webHouse(t, s, leaseM)
	c := h.extra["P5"].id
	committedSuper(t, s.env, h.l, func(tx pgx.Tx) {
		seedBill(t, tx, h.l, c, "2027-01-01", rentLine(120_000))
		rule(t, tx, h.l, h.b1, h.elecFee, h.extra["P5"].room, "metered_flat", vnd(5000), "2027-01-01", "")
		tier2All(t, tx, c)
	})
	path := "/contracts/" + c + "/move-out"
	page := b.get(path + "?date=2027-02-16&cleaning=150.000")
	wantIn(t, page, `data-problem="room_check_unacknowledged"`)
	f := url.Values{"date": {"2027-02-16"}, "cleaning": {"150.000"}, "flat": {attr(t, page, `name="flat" value`)}, "comparison": {"1"}}
	wantStatus(t, b.send(path+"/ack", f), http.StatusConflict)
	f.Set("comparison", attr(t, page, `name="comparison" value`))
	r := b.send(path+"/ack", f)
	wantRedirect(t, r, path+"?cleaning=150.000&date=2027-02-16")
	page = b.get(path + "?cleaning=150.000&date=2027-02-16")
	wantIn(t, page, `data-hard="0"`)
	if strings.Contains(page.body, `data-problem="room_check_unacknowledged"`) {
		t.Error("still asked after the acknowledgement")
	}
}

// FIX-11: a request id already used by a payment is refused with a message, and an adjustment from an old page says why it failed.
func TestMoveOutRefusalsShown(t *testing.T) {
	s, h, b, c := moWebHouse(t)
	p := cash(c, 1_000)
	committed(t, s.env, h.l, func(tx pgx.Tx) { pay(t, tx, p) })
	f := moForm(t, b, c, "2027-02-16")
	good := f.Get("request_id")
	f.Set("request_id", p.RequestID)
	r := b.send("/contracts/"+c+"/move-out", f)
	wantStatus(t, r, http.StatusConflict)
	wantIn(t, r, messages(t, "vi")["mo.error_request_reused"])
	f.Set("request_id", good)
	wantRedirect(t, b.send("/contracts/"+c+"/move-out", f), "/contracts/"+c)
	bill := one(t, s.env, `SELECT id::text FROM bills WHERE contract_id = $1 AND type = 'monthly'`, c)
	r = b.send("/bills/"+bill+"/adjustments", url.Values{"request_id": {newUUID(t, nil)}, "amount": {"1000"}, "dir": {"minus"}, "reason": {bills.AdjustDiscount}})
	wantStatus(t, r, http.StatusConflict)
	wantIn(t, r, `role="alert" data-reason="moved_out"`)
}

// FIX-20: the readings page says a room moved out in the app, not that it was settled on paper.
func TestReadingsSaysMovedOut(t *testing.T) {
	s, _, b, c := moWebHouse(t)
	movedOutWeb(t, s, b, c)
	page, vi := b.get("/readings?month=2027-01"), messages(t, "vi")
	wantIn(t, page, "<span>"+vi["readings.reason_moved_out"]+"</span>")
	wantNotIn(t, page, "<span>"+vi["readings.reason_settled"]+"</span>")
}
