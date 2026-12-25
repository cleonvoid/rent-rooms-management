package acceptance

// SPEC-07 HTTP tests (C-07-001, green in C-07-007). Fixtures are bills_test.go's and payments_test.go's. The clock is
// 2027-02-03; C's January bill (2.030.000) is issued through the page (issueOnPage), as row 6's tests do.
//
// Contract the pages and routes keep for these tests:
//   - GET /owes: each row data-owes-row="{contract id}" data-balance="{VND}" data-oldest="YYYY-MM" with a link
//     href="/contracts/{id}/payments/new?from=owes"; empty → data-owes="none".
//   - Home, after setup: data-owes-rooms="N" data-owes-total="{VND}" with href="/owes"; nobody owes → data-owes="none".
//     Before setup: none of these.
//   - GET /contracts/{id}/payments/new?from=owes|room|contract|bill[&bill={id}]: a form action="/contracts/{id}/payments"
//     whose inputs are written exactly as name="request_id" value="…", name="amount" value="{grouped VND, or empty}",
//     name="received_on" value="YYYY-MM-DD", name="from" value="…", name="bill" value="…".
//   - POST /contracts/{id}/payments (request_id, amount, method, received_on, from, bill, confirm_credit): 303 to the page
//     from names (/owes, /rooms/{room}, /contracts/{id}, /bills/{bill}), /contracts/{id} for anything else; 200 asking to confirm
//     with data-confirm-credit="{X}" data-credit-after="{Y}" and name="confirm_credit" value="{X}"; 409 or 422 with data-reason.
//   - POST /payments/{id}/reverse (request_id) and POST /contracts/{id}/deposits/apply (request_id, amount, seen_held,
//     seen_balance) → 303 /contracts/{id}.
//   - Contract page: data-balance="{VND, negative for credit}"; each payment data-payment="{id}" data-method="…"
//     data-reversed="yes|no", with a form action="/payments/{id}/reverse" while it can be reversed; the apply form
//     action="/contracts/{id}/deposits/apply" only when an application is possible, with name="amount" value="{grouped VND}";
//     each applied deposit entry data-entry-type="applied". Room page: data-balance for its current contract.
//   - Bill page, live bill: data-pay-status="paid|partly|unpaid", data-left="{VND}", data-contract-balance="{VND}", and
//     data-older="{VND}" only when earlier months still owe; a link to the payment page. A voided bill: none of these.
//   - Move-out page: data-line="balance" data-balance="{VND}", also with no live bill; seen_bills covers payments.
//   - Money is typed with dot grouping.

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/cleonvoid/rent-rooms-management/internal/bills"
	"github.com/cleonvoid/rent-rooms-management/internal/payments"
	"github.com/cleonvoid/rent-rooms-management/internal/testdb"
)

// payWebHouse is the web house on 2027-02-03 with C's January bill issued; it returns the bill id.
func payWebHouse(t *testing.T, extra ...lease) (*server, *billHouse, *browser, string) {
	t.Helper()
	s := newServer(t, opts{clock: at(2027, 2, 3)})
	h, b := webHouse(t, s, extra...)
	ids := issuedIDs(issueOnPage(t, b, "2027-01"))
	if len(ids) != 1 {
		t.Fatalf("issued %v, want C", ids)
	}
	return s, h, b, ids[0]
}

// payForm is the payment page's form for contract c, with amount and method set.
func payForm(t *testing.T, b *browser, c, from, amount string) url.Values {
	t.Helper()
	page := b.get("/contracts/" + c + "/payments/new?from=" + from)
	wantStatus(t, page, http.StatusOK)
	return url.Values{"request_id": {attr(t, page, `name="request_id" value`)}, "amount": {amount}, "method": {payments.MethodCash},
		"received_on": {attr(t, page, `name="received_on" value`)}, "from": {attr(t, page, `name="from" value`)}}
}

// payOnPage records a payment that needs no confirmation and expects the redirect.
func payOnPage(t *testing.T, b *browser, c, amount string) {
	t.Helper()
	r := b.send("/contracts/"+c+"/payments", payForm(t, b, c, "contract", amount))
	wantRedirect(t, r, "/contracts/"+c)
}

// payAheadOnPage records a payment that asks to confirm credit, then confirms it.
func payAheadOnPage(t *testing.T, b *browser, c, amount string) {
	t.Helper()
	f := payForm(t, b, c, "contract", amount)
	r := b.send("/contracts/"+c+"/payments", f)
	wantStatus(t, r, http.StatusOK)
	f.Set("confirm_credit", attr(t, r, `name="confirm_credit" value`))
	wantRedirect(t, b.send("/contracts/"+c+"/payments", f), "/contracts/"+c)
}

// AC-5, AC-12, §3 Routes: the form, its redirects, refused input kept, the confirmation, closed contracts.
func TestPaymentRoutes(t *testing.T) {
	s, h, b, bill := payWebHouse(t)
	c := h.c.id
	wantIn(t, b.get("/contracts/"+c+"/payments/new?from=owes"), `action="/contracts/`+c+`/payments"`, `name="amount" value="2.030.000"`,
		`name="received_on" value="2027-02-03"`)
	f := payForm(t, b, c, "room", "1.000.000")
	wantRedirect(t, b.send("/contracts/"+c+"/payments", f), "/rooms/"+h.c.room)
	if got := one(t, s.env, `SELECT amount::text || ' ' || method || ' ' || received_on FROM payments WHERE contract_id = $1`, c); got != "1000000 cash 2027-02-03" {
		t.Errorf("stored payment %q", got)
	}
	for _, amount := range []string{"abc", "0", "-5", "1.000.000.001", "12,5"} {
		r := b.send("/contracts/"+c+"/payments", payForm(t, b, c, "contract", amount))
		refusedForm(t, r, amount)
	}
	dep := payForm(t, b, c, "contract", "1.000")
	dep.Set("method", payments.MethodDeposit)
	wantStatus(t, b.send("/contracts/"+c+"/payments", dep), http.StatusUnprocessableEntity)
	late := payForm(t, b, c, "contract", "1.000")
	late.Set("received_on", "2027-02-04")
	refusedForm(t, b.send("/contracts/"+c+"/payments", late), "2027-02-04")
	// from and bill come from a fixed list; another contract's bill or an unknown code goes back to the contract.
	viaBill := payForm(t, b, c, "bill&bill="+bill, "10.000")
	viaBill.Set("bill", bill)
	wantRedirect(t, b.send("/contracts/"+c+"/payments", viaBill), "/bills/"+bill)
	odd := payForm(t, b, c, "bill", "10.000")
	odd.Set("bill", newUUID(t, nil)) // not a bill of this contract
	wantRedirect(t, b.send("/contracts/"+c+"/payments", odd), "/contracts/"+c)
	evil := payForm(t, b, c, "contract", "10.000")
	evil.Set("from", "https://example.com/")
	wantRedirect(t, b.send("/contracts/"+c+"/payments", evil), "/contracts/"+c)
	// Above what is owed: 1.000.000 owed after 1.030.000 paid, so 5.000.000 keeps 4.000.000 as credit.
	over := payForm(t, b, c, "contract", "5.000.000")
	ask := b.send("/contracts/"+c+"/payments", over)
	wantStatus(t, ask, http.StatusOK)
	wantIn(t, ask, `data-confirm-credit="4000000"`, `data-credit-after="4000000"`, `name="confirm_credit" value="4000000"`)
	over.Set("confirm_credit", "4000000")
	wantRedirect(t, b.send("/contracts/"+c+"/payments", over), "/contracts/"+c)
	// A settled contract: payment, reversal and application answer 409.
	bb := h.bb.id
	payAheadOnPage(t, b, bb, "500.000")
	paid := one(t, s.env, `SELECT id::text FROM payments WHERE contract_id = $1`, bb)
	committed(t, s.env, h.l, func(tx pgx.Tx) { receive(t, tx, bb, 1_000_000); settleOn(t, tx, bb, day(2027, 2, 10)) })
	closed := b.send("/contracts/"+bb+"/payments", payForm(t, b, bb, "contract", "1.000"))
	wantStatus(t, closed, http.StatusConflict)
	wantIn(t, closed, `data-reason="contract_closed"`)
	wantStatus(t, b.send("/payments/"+paid+"/reverse", url.Values{"request_id": {newUUID(t, nil)}}), http.StatusConflict)
	applied := b.send("/contracts/"+bb+"/deposits/apply", url.Values{"request_id": {newUUID(t, nil)}, "amount": {"1.000"},
		"seen_held": {"1000000"}, "seen_balance": {"-500000"}})
	wantStatus(t, applied, http.StatusConflict)
	// The apply form is gone from a settled contract, so its refusal shows on top.
	wantIn(t, applied, `role="alert"`, "Hợp đồng đã trả phòng hoặc đã hủy nên không ghi tiền được.")
}

// AC-14: the move-out page shows the balance, also with no live bill; a payment since the page was shown is stale.
func TestMoveOutPagePayments(t *testing.T) {
	_, h, b, _ := payWebHouse(t)
	settle := func(path string, page resp) resp {
		return b.send(path, url.Values{"request_id": {attr(t, page, `name="request_id" value`)}, "moved_out_on": {"2027-02-15"},
			"seen_held": {attr(t, page, `name="seen_held" value`)}, "seen_entry": {attr(t, page, `name="seen_entry" value`)},
			"seen_bills": {attr(t, page, `name="seen_bills" value`)}})
	}
	c := "/contracts/" + h.c.id + "/move-out"
	shown := b.get(c)
	wantIn(t, shown, `data-line="balance"`, `data-balance="2030000"`)
	payOnPage(t, b, h.c.id, "30.000")
	wantStatus(t, settle(c, shown), http.StatusConflict)
	wantIn(t, b.get(c), `data-balance="2000000"`)
	// B has no live bill: a payment ahead since the page was shown is stale too.
	bb := "/contracts/" + h.bb.id + "/move-out"
	empty := b.get(bb)
	wantIn(t, empty, `data-line="balance"`, `data-balance="0"`)
	payAheadOnPage(t, b, h.bb.id, "100.000")
	wantStatus(t, settle(bb, empty), http.StatusConflict)
	fresh := b.get(bb)
	wantIn(t, fresh, `data-balance="-100000"`)
	wantRedirect(t, settle(bb, fresh), "/contracts/"+h.bb.id)
}

// AC-15: Who owes lists who owes, each row opening the payment page with the balance; Home's line and its other texts.
func TestOwesPage(t *testing.T) {
	s, h, b, _ := payWebHouse(t)
	r := b.get("/owes")
	wantStatus(t, r, http.StatusOK)
	wantIn(t, r, `data-owes-row="`+h.c.id+`"`, `data-balance="2030000"`, `data-oldest="2027-01"`,
		`href="/contracts/`+h.c.id+`/payments/new?from=owes"`)
	wantNotIn(t, r, `data-owes-row="`+h.a.id+`"`, `data-owes-row="`+h.d.id+`"`)
	wantIn(t, b.get("/contracts/"+h.c.id+"/payments/new?from=owes"), `name="amount" value="2.030.000"`)
	wantIn(t, b.get("/"), `data-owes-rooms="1"`, `data-owes-total="2030000"`, `href="/owes"`)
	payOnPage(t, b, h.c.id, "2.030.000")
	wantIn(t, b.get("/owes"), `data-owes="none"`)
	wantIn(t, b.get("/"), `data-owes="none"`)
	_, before := signedIn(t, s)
	wantNotIn(t, before.get("/"), `data-owes-rooms`, `data-owes="`)
}

// AC-16: a bill's status, older debt from earlier months only, the contract's balance; a voided bill shows none.
func TestBillPagePayments(t *testing.T) {
	_, h, b, jan := payWebHouse(t)
	wantIn(t, b.get("/bills/"+jan), `data-pay-status="unpaid"`, `data-left="2030000"`, `data-contract-balance="2030000"`,
		`/contracts/`+h.c.id+`/payments/new?from=bill`)
	wantNotIn(t, b.get("/bills/"+jan), `data-older="`)
	febIDs := issuedIDs(issueOnPage(t, b, "2027-02"))
	if len(febIDs) != 1 {
		t.Fatalf("issued %v for February, want C", febIDs)
	}
	feb := febIDs[0]
	payOnPage(t, b, h.c.id, "1.000.000")
	wantIn(t, b.get("/bills/"+jan), `data-pay-status="partly"`, `data-left="1030000"`, `data-contract-balance="3060000"`)
	wantNotIn(t, b.get("/bills/"+jan), `data-older="`)
	wantIn(t, b.get("/bills/"+feb), `data-pay-status="unpaid"`, `data-older="1030000"`)
	payOnPage(t, b, h.c.id, "1.030.000")
	wantIn(t, b.get("/bills/"+jan), `data-pay-status="paid"`)
	wantNotIn(t, b.get("/bills/"+feb), `data-older="`)
	wantRedirect(t, b.send("/bills/"+feb+"/void", url.Values{"reason": {bills.VoidWrongTerms}}), "/bills/"+feb)
	wantNotIn(t, b.get("/bills/"+feb), `data-pay-status="`, `data-contract-balance="`)
}

// AC-17, AC-8: the Contract page's balance, payments, reverse buttons and apply form (only when allowed); Room's balance.
func TestContractPayments(t *testing.T) {
	s, h, b, _ := payWebHouse(t)
	c := h.c.id
	page := b.get("/contracts/" + c)
	wantIn(t, page, `data-balance="2030000"`)
	wantNotIn(t, page, `action="/contracts/`+c+`/deposits/apply"`) // nothing held
	payOnPage(t, b, c, "30.000")
	paid := one(t, s.env, `SELECT id::text FROM payments WHERE contract_id = $1`, c)
	committed(t, s.env, h.l, func(tx pgx.Tx) { receive(t, tx, c, 3_000_000) })
	page = b.get("/contracts/" + c)
	wantIn(t, page, `data-balance="2000000"`, `data-payment="`+paid+`"`, `data-method="cash"`, `data-reversed="no"`,
		`action="/payments/`+paid+`/reverse"`, `action="/contracts/`+c+`/deposits/apply"`, `name="amount" value="2.000.000"`)
	wantIn(t, b.get("/rooms/"+h.c.room), `data-balance="2000000"`)
	wantRedirect(t, b.send("/contracts/"+c+"/deposits/apply", url.Values{"request_id": {newUUID(t, nil)}, "amount": {"2.000.000"},
		"seen_held": {"3000000"}, "seen_balance": {"2000000"}}), "/contracts/"+c)
	page = b.get("/contracts/" + c)
	wantIn(t, page, `data-balance="0"`, `data-method="deposit"`, `data-entry-type="applied"`)
	wantNotIn(t, page, `action="/contracts/`+c+`/deposits/apply"`) // nothing owed
	wantRedirect(t, b.send("/payments/"+paid+"/reverse", url.Values{"request_id": {newUUID(t, nil)}}), "/contracts/"+c)
	page = b.get("/contracts/" + c)
	wantIn(t, page, `data-balance="30000"`, `data-reversed="yes"`)
	wantNotIn(t, page, `action="/payments/`+paid+`/reverse"`)
	// The applied entry reversed from the deposit list puts the money back.
	entry := one(t, s.env, `SELECT id::text FROM deposit_entries WHERE contract_id = $1 AND type = 'applied'`, c)
	wantRedirect(t, b.send("/contracts/"+c+"/deposits/"+entry+"/reverse", url.Values{"request_id": {newUUID(t, nil)}}), "/contracts/"+c)
	wantIn(t, b.get("/contracts/"+c), `data-balance="2030000"`)
}

// AC-18: after the flows, no tenant name in the activity log or the server log.
func TestPaymentsNoPersonalData(t *testing.T) {
	s, h, b, _ := payWebHouse(t)
	payOnPage(t, b, h.c.id, "1.000.000")
	paid := one(t, s.env, `SELECT id::text FROM payments WHERE contract_id = $1`, h.c.id)
	b.sent("/payments/"+paid+"/reverse", url.Values{"request_id": {newUUID(t, nil)}})
	b.get("/owes")
	stored := one(t, s.env, `SELECT coalesce(string_agg(before::text || after::text, '|'), '') FROM activity_log WHERE landlord_id = $1`, h.l.ID)
	for _, name := range []string{leaseA.representName, leaseB.representName, leaseC.representName} {
		if strings.Contains(stored, name) {
			t.Errorf("%q is in the activity log", name)
		}
		if strings.Contains(s.logs.String(), name) {
			t.Errorf("%q is in the server log", name)
		}
	}
}

// paymentsData is everything of a landlord in the money tables, for before/after checks.
func paymentsData(t *testing.T, env *testdb.Env, landlordID string) func() string {
	return func() string {
		return one(t, env, `SELECT coalesce(string_agg(r, '|' ORDER BY r), '') FROM (
			SELECT to_jsonb(x)::text r FROM payments x WHERE landlord_id = $1 UNION ALL
			SELECT to_jsonb(x)::text FROM deposit_entries x WHERE landlord_id = $1 UNION ALL
			SELECT to_jsonb(x)::text FROM activity_log x WHERE landlord_id = $1) s`, landlordID)
	}
}

// paymentRoutes are the row 7 routes with h's ids.
func paymentRoutes(t *testing.T, h *billHouse, payment, entry string) []route {
	return []route{
		{"GET", "/contracts/" + h.c.id + "/payments/new?from=owes", nil},
		{"POST", "/contracts/" + h.c.id + "/payments", url.Values{"request_id": {newUUID(t, nil)}, "amount": {"1.000"},
			"method": {payments.MethodCash}, "received_on": {"2027-02-03"}, "from": {"contract"}}},
		{"POST", "/payments/" + payment + "/reverse", url.Values{"request_id": {newUUID(t, nil)}}},
		{"POST", "/contracts/" + h.c.id + "/deposits/apply", url.Values{"request_id": {newUUID(t, nil)}, "amount": {"1.000"},
			"seen_held": {"2000000"}, "seen_balance": {"1030000"}}},
		{"POST", "/contracts/" + h.c.id + "/deposits/" + entry + "/reverse", url.Values{"request_id": {newUUID(t, nil)}}},
	}
}

// AC-19: landlord A with B's ids on every route → 404, B unchanged; B's rows aren't on A's Who owes.
func TestPaymentsIsolation(t *testing.T) {
	s, h, owner, _ := payWebHouse(t)
	payOnPage(t, owner, h.c.id, "1.000.000")
	paid := one(t, s.env, `SELECT id::text FROM payments WHERE contract_id = $1`, h.c.id)
	committed(t, s.env, h.l, func(tx pgx.Tx) { receive(t, tx, h.c.id, 3_000_000) })
	owner.sent("/contracts/"+h.c.id+"/deposits/apply", url.Values{"request_id": {newUUID(t, nil)}, "amount": {"1.000.000"},
		"seen_held": {"3000000"}, "seen_balance": {"1030000"}})
	entry := one(t, s.env, `SELECT id::text FROM deposit_entries WHERE contract_id = $1 AND type = 'applied'`, h.c.id)
	_, a := signedIn(t, s)
	snapshot := paymentsData(t, s.env, h.l.ID)
	for _, r := range paymentRoutes(t, h, paid, entry) {
		testdb.AssertOtherLandlord404(t, a.c, r.request(t, s), snapshot)
	}
	if strings.Contains(a.get("/owes").body, h.c.id) {
		t.Error("another landlord's contract is on A's Who owes")
	}
}

// AC-19: signed out → /login, Admin → 404, cross-site POST → 403.
func TestPaymentsNeedLandlord(t *testing.T) {
	s, h, owner, _ := payWebHouse(t)
	payOnPage(t, owner, h.c.id, "1.000.000")
	paid := one(t, s.env, `SELECT id::text FROM payments WHERE contract_id = $1`, h.c.id)
	routes := append([]route{{"GET", "/owes", nil}}, paymentRoutes(t, h, paid, "00000000-0000-0000-0000-000000000000")...)
	needLandlord(t, s, owner, h.l.ID, routes)
}
