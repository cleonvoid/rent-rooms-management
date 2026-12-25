package acceptance

// SPEC-09 HTTP tests (C-09-001, green in C-09-006). Fixtures are payments_web_test.go's: the clock is 2027-02-03 and C's
// January bill (room Q1, building "Nhà Không Điện", 2.030.000) is issued through the page. Bank details are links_test.go's
// invented ones.
//
// Contract the pages and routes keep for these tests:
//   - POST /buildings/{id}/bank (bank_code, bank_account, bank_holder): 303 → /buildings/{id}; all three empty clears them;
//     422 with data-reason and the typed values kept. The building page shows a saved account as data-bank-account="{digits}".
//   - Bill page, live bill: a section data-share="none|live|no-public-url". "none": a form action="/bills/{id}/link" with
//     name="request_id" value="…". "live": an input data-link value="{PUBLIC_URL}/b/{token}" and a form
//     action="/bills/{id}/link/revoke". "no-public-url": neither form. A voided bill: no data-share at all.
//   - POST /bills/{id}/link (request_id) and POST /bills/{id}/link/revoke → 303 → /bills/{id}#share.
//   - GET /b/{token}: 200, data-public-status="paid|partly|unpaid", data-left="{VND}", data-older="{VND}" only when above 0;
//     with bank details and something left: the inline SVG of vietqr.SVG(payload), data-bank-account="{digits}",
//     data-transfer-message="{message}"; without bank details: data-no-bank; paid: no <svg and no data-bank-account.
//   - Anything else under /b/: 404 with data-not-available, one body for every cause.
//   - Every /b/ response: X-Robots-Tag "noindex, nofollow", Referrer-Policy "no-referrer", Cache-Control "no-store", and the
//     page has <meta name="robots" content="noindex, nofollow">.

import (
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/cleonvoid/rent-rooms-management/internal/bills"
	"github.com/cleonvoid/rent-rooms-management/internal/testdb"
	"github.com/cleonvoid/rent-rooms-management/internal/vietqr"
)

// Payloads of C's bill to the invented account, computed independently (internal/vietqr's test comment).
const (
	payload2030000 = "00020101021238540010A00000072701240006970436011001234567890208QRIBFTTA5303704540720300005802VN62150811Q1 T01 202763046B46"
	payload1500000 = "00020101021238540010A00000072701240006970436011001234567890208QRIBFTTA5303704540715000005802VN62150811Q1 T01 202763044F0B"
)

var linkValue = regexp.MustCompile(`data-link[^>]*value="([^"]+)"`)

func bankForm(code, account, holder string) url.Values {
	return url.Values{"bank_code": {code}, "bank_account": {account}, "bank_holder": {holder}}
}

// shareOnPage creates the bill's link through the bill page and returns its path, /b/{token}.
func shareOnPage(t *testing.T, b *browser, bill, base string) string {
	t.Helper()
	page := b.get("/bills/" + bill)
	wantIn(t, page, `data-share="none"`)
	wantRedirect(t, b.send("/bills/"+bill+"/link", url.Values{"request_id": {attr(t, page, `name="request_id" value`)}}), "/bills/"+bill+"#share")
	page = b.get("/bills/" + bill)
	wantIn(t, page, `data-share="live"`)
	m := linkValue.FindStringSubmatch(page.body)
	if m == nil || !strings.HasPrefix(m[1], base+"/b/") {
		t.Fatalf("bill page link: %v, want %s/b/…", m, base)
	}
	return strings.TrimPrefix(m[1], base)
}

// sharedBill is payWebHouse with bank details on C's building and C's January bill shared; it returns the public path.
func sharedBill(t *testing.T) (*server, *billHouse, *browser, string, string) {
	t.Helper()
	s, h, b, jan := payWebHouse(t)
	b.sent("/buildings/"+h.b2+"/bank", bankForm(bankCode, bankAccount, bankHolder))
	return s, h, b, jan, shareOnPage(t, b, jan, testPublicURL)
}

func svgOf(t *testing.T, payload string) string {
	t.Helper()
	svg, err := vietqr.SVG(payload)
	if err != nil {
		t.Fatalf("SVG: %v", err)
	}
	return string(svg)
}

func wantPrivate(t *testing.T, r resp) {
	t.Helper()
	for k, v := range map[string]string{"X-Robots-Tag": "noindex, nofollow", "Referrer-Policy": "no-referrer", "Cache-Control": "no-store"} {
		if got := r.Header.Get(k); got != v {
			t.Errorf("%s %s: %s %q, want %q", r.Request.Method, r.Request.URL.Path, k, got, v)
		}
	}
}

// AC-1: the public page shows the bill, what is left, the bank details and exactly the QR of the expected payload.
func TestPublicBill(t *testing.T) {
	s, _, _, _, path := sharedBill(t)
	r := s.browser(t).get(path)
	wantStatus(t, r, http.StatusOK)
	wantIn(t, r, "Q1", "Nhà Không Điện", `data-public-status="unpaid"`, `data-left="2030000"`, `data-bank-account="`+bankAccount+`"`,
		bankHolder, `data-transfer-message="Q1 T01 2027"`, svgOf(t, payload2030000))
	if strings.Count(r.body, "<svg") != 1 {
		t.Errorf("want exactly one QR code, got %d <svg", strings.Count(r.body, "<svg"))
	}
}

// AC-4, AC-5, FR-15: revoked, made-up, malformed and voided links get one 404 page.
func TestNotAvailable(t *testing.T) {
	s, h, b, jan, path := sharedBill(t)
	anon := s.browser(t)
	madeUp := anon.get("/b/" + strings.Repeat("x", 43))
	wantStatus(t, madeUp, http.StatusNotFound)
	wantIn(t, madeUp, "data-not-available")
	for _, p := range []string{"/b/abc", "/b/" + strings.Repeat("!", 43), "/b/"} {
		if r := anon.get(p); r.StatusCode != http.StatusNotFound || r.body != madeUp.body {
			t.Errorf("GET %s: %d, or a different body from a made-up token", p, r.StatusCode)
		}
	}
	wantRedirect(t, b.send("/bills/"+jan+"/link/revoke", url.Values{}), "/bills/"+jan+"#share")
	if r := anon.get(path); r.StatusCode != http.StatusNotFound || r.body != madeUp.body {
		t.Errorf("revoked link: %d, or a different body", r.StatusCode)
	}
	path2 := shareOnPage(t, b, jan, testPublicURL)
	if path2 == path {
		t.Error("sharing again reused the revoked token")
	}
	wantRedirect(t, b.send("/bills/"+jan+"/void", url.Values{"reason": {bills.VoidWrongTerms}}), "/bills/"+jan)
	if r := anon.get(path2); r.StatusCode != http.StatusNotFound || r.body != madeUp.body {
		t.Errorf("voided bill's link: %d, or a different body", r.StatusCode)
	}
	wantNotIn(t, b.get("/bills/"+jan), `data-share="`)
	_ = h
}

// AC-6, FR-18: a payment, an adjustment and new bank details show on the next open; paid → no QR and no bank section.
func TestPublicBillChanges(t *testing.T) {
	s, h, b, jan, path := sharedBill(t)
	anon := s.browser(t)
	payOnPage(t, b, h.c.id, "530.000")
	r := anon.get(path)
	wantIn(t, r, `data-public-status="partly"`, `data-left="1500000"`, svgOf(t, payload1500000))
	b.sent("/bills/"+jan+"/adjustments", url.Values{"request_id": {newUUID(t, nil)}, "dir": {"minus"}, "amount": {"100.000"},
		"reason": {bills.AdjustDiscount}})
	wantIn(t, anon.get(path), `data-left="1400000"`)
	b.sent("/buildings/"+h.b2+"/bank", bankForm(bankCode, "9876543210", bankHolder))
	r = anon.get(path)
	wantIn(t, r, `data-bank-account="9876543210"`)
	wantNotIn(t, r, bankAccount)
	payOnPage(t, b, h.c.id, "1.400.000")
	r = anon.get(path)
	wantIn(t, r, `data-public-status="paid"`)
	wantNotIn(t, r, "<svg", "data-bank-account")
}

// AC-7, FR-10: older unpaid bills are information; the QR amount is this bill's.
func TestPublicBillOlder(t *testing.T) {
	s, h, b, _ := payWebHouse(t)
	b.sent("/buildings/"+h.b2+"/bank", bankForm(bankCode, bankAccount, bankHolder))
	ids := issuedIDs(issueOnPage(t, b, "2027-02"))
	if len(ids) != 1 {
		t.Fatalf("issued %v for February, want C", ids)
	}
	r := s.browser(t).get(shareOnPage(t, b, ids[0], testPublicURL))
	wantIn(t, r, `data-left="2030000"`, `data-older="2030000"`, `data-transfer-message="Q1 T02 2027"`)
	wantNotIn(t, r, svgOf(t, payload2030000)) // January's payload is not in February's page
}

// AC-8, FR-2: without bank details, no QR and the cash text.
func TestPublicBillNoBank(t *testing.T) {
	s, _, b, jan := payWebHouse(t)
	r := s.browser(t).get(shareOnPage(t, b, jan, testPublicURL))
	wantStatus(t, r, http.StatusOK)
	wantIn(t, r, "data-no-bank", `data-left="2030000"`)
	wantNotIn(t, r, "<svg", "data-bank-account")
}

// AC-10, FR-12, FR-13: no tenant name, phone or ID number, no landlord phone or name, no address, nothing from another host.
func TestPublicBillNoPersonalData(t *testing.T) {
	s, h, _, _, path := sharedBill(t)
	if _, err := s.env.Super.Exec(t.Context(), `UPDATE tenants SET phone = '0911222333' WHERE landlord_id = $1`, h.l.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.env.Super.Exec(t.Context(), `UPDATE buildings SET address = '12 Đường Thử, Quận Mẫu' WHERE id = $1`, h.b2); err != nil {
		t.Fatal(err)
	}
	r := s.browser(t).get(path)
	wantStatus(t, r, http.StatusOK)
	wantNotIn(t, r, leaseA.representName, leaseB.representName, leaseC.representName, "0911222333", "911222333",
		h.l.Phone, h.l.Name, "12 Đường Thử")
	if m := regexp.MustCompile(`(?i)(src|href|action)\s*=\s*"(https?:)?//`).FindString(r.body); m != "" {
		t.Errorf("the page loads or links another host: %s", m)
	}
}

// AC-11, FR-16: the privacy headers on found, not found, a database failure and the language switch back.
func TestPublicBillHeaders(t *testing.T) {
	s, _, _, _, path := sharedBill(t)
	anon := s.browser(t)
	found := anon.get(path)
	wantPrivate(t, found)
	wantIn(t, found, `<meta name="robots" content="noindex, nofollow">`)
	missing := anon.get("/b/" + strings.Repeat("x", 43))
	wantPrivate(t, missing)
	wantIn(t, missing, `<meta name="robots" content="noindex, nofollow">`)
	back := anon.do("POST", "/lang", url.Values{"lang": {"en"}, "back": {path}}, sameOrigin)
	wantRedirect(t, back, path)
	wantPrivate(t, back)

	pool, err := pgxpool.New(t.Context(), "postgres://app:x@127.0.0.1:1/rentrooms_test?connect_timeout=1&sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	down := newServer(t, opts{pool: pool})
	r := down.browser(t).get(path)
	wantStatus(t, r, http.StatusServiceUnavailable)
	wantPrivate(t, r)
}

// AC-12, FR-14: the same page for its landlord, another landlord with English saved, an Admin and a stranger; the Admin's
// session isn't touched.
func TestPublicBillAnyViewer(t *testing.T) {
	s, _, owner, _, path := sharedBill(t)
	stranger := s.browser(t).get(path)
	wantStatus(t, stranger, http.StatusOK)
	if !pageIn(stranger.body, "vi") {
		t.Error("the public page doesn't open in Vietnamese")
	}
	other, ob := signedIn(t, s)
	if _, err := s.env.Super.Exec(t.Context(), `UPDATE users SET language = 'en' WHERE id = $1`, other.UserID); err != nil {
		t.Fatal(err)
	}
	a := s.env.SharedAdmin(t)
	ab := adminIn(t, s, a)
	seen := func() string {
		return one(t, s.env, `SELECT coalesce(max(last_seen_at)::text, '') FROM admin_sessions s JOIN users u ON u.id = s.user_id WHERE u.phone = $1`, a.Phone)
	}
	before := seen()
	s.clock.Advance(2 * time.Minute)
	for who, b := range map[string]*browser{"its landlord": owner, "another landlord": ob, "the Admin": ab} {
		if r := b.get(path); r.StatusCode != http.StatusOK || r.body != stranger.body {
			t.Errorf("%s: %d, or a different page from a stranger's", who, r.StatusCode)
		}
	}
	if seen() != before {
		t.Error("opening a public page extended the Admin session")
	}
}

// linksData is everything of a landlord in the row 9 tables and its buildings, for before/after checks.
func linksData(t *testing.T, env *testdb.Env, landlordID string) func() string {
	return func() string {
		return one(t, env, `SELECT coalesce(string_agg(r, '|' ORDER BY r), '') FROM (
			SELECT to_jsonb(x)::text r FROM bill_links x WHERE landlord_id = $1 UNION ALL
			SELECT to_jsonb(x)::text FROM buildings x WHERE landlord_id = $1 UNION ALL
			SELECT to_jsonb(x)::text FROM activity_log x WHERE landlord_id = $1) s`, landlordID)
	}
}

func linkRoutes(t *testing.T, h *billHouse, bill string) []route {
	return []route{
		{"POST", "/bills/" + bill + "/link", url.Values{"request_id": {newUUID(t, nil)}}},
		{"POST", "/bills/" + bill + "/link/revoke", url.Values{}},
		{"POST", "/buildings/" + h.b2 + "/bank", bankForm(bankCode, "1111111111", bankHolder)},
	}
}

// AC-13: landlord A with B's bill and building → 404, B unchanged.
func TestLinksIsolation(t *testing.T) {
	s, h, _, jan, _ := sharedBill(t)
	_, a := signedIn(t, s)
	snapshot := linksData(t, s.env, h.l.ID)
	for _, r := range linkRoutes(t, h, jan) {
		testdb.AssertOtherLandlord404(t, a.c, r.request(t, s), snapshot)
	}
}

// AC-13: signed out → /login, Admin → 404, cross-site → 403.
func TestLinksNeedLandlord(t *testing.T) {
	s, h, owner, jan, _ := sharedBill(t)
	needLandlord(t, s, owner, h.l.ID, linkRoutes(t, h, jan))
}

// AC-14: after the flows, no token, name or account number in the server log, and no token or account in the activity log.
func TestLinksNoPersonalData(t *testing.T) {
	s, h, b, jan, path := sharedBill(t)
	s.browser(t).get(path)
	s.browser(t).get("/b/" + strings.Repeat("x", 43))
	b.sent("/buildings/"+h.b2+"/bank", bankForm(bankCode, "9876543210", bankHolder))
	wantRedirect(t, b.send("/bills/"+jan+"/link/revoke", url.Values{}), "/bills/"+jan+"#share")
	token := strings.TrimPrefix(path, "/b/")
	stored := one(t, s.env, `SELECT coalesce(string_agg(coalesce(before::text, '') || coalesce(after::text, ''), '|'), '') FROM activity_log WHERE landlord_id = $1`, h.l.ID)
	for _, secret := range []string{token, bankAccount, "9876543210", bankHolder} {
		if strings.Contains(stored, secret) {
			t.Errorf("%q is in the activity log", secret)
		}
	}
	for _, secret := range []string{token, bankAccount, "9876543210", bankHolder, leaseC.representName} {
		if strings.Contains(s.logs.String(), secret) {
			t.Errorf("%q is in the server log", secret)
		}
	}
}

// AC-15: the bank form: spaces and dashes removed, refusals 422 with what she typed, clearing, a logged change.
func TestBankForm(t *testing.T) {
	s, h, b, _ := payWebHouse(t)
	path := "/buildings/" + h.b2 + "/bank"
	wantRedirect(t, b.send(path, bankForm(bankCode, "0123 456-789", bankHolder)), "/buildings/"+h.b2)
	if got := one(t, s.env, `SELECT coalesce(bank_account, '') FROM buildings WHERE id = $1`, h.b2); got != bankAccount {
		t.Errorf("stored account %q, want %q", got, bankAccount)
	}
	wantIn(t, b.get("/buildings/"+h.b2), `data-bank-account="`+bankAccount+`"`)
	for what, f := range map[string]url.Values{
		"letters":      bankForm(bankCode, "12ab34", bankHolder),
		"20 digits":    bankForm(bankCode, strings.Repeat("1", 20), bankHolder),
		"code only":    bankForm(bankCode, "", ""),
		"unknown bank": bankForm("NOPE", bankAccount, bankHolder),
		"long holder":  bankForm(bankCode, bankAccount, strings.Repeat("A", 51)),
	} {
		r := b.send(path, f)
		if r.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(r.body, "data-reason") {
			t.Errorf("%s: %d, want 422 with data-reason", what, r.StatusCode)
		}
		if acct := f.Get("bank_account"); acct != "" && !strings.Contains(r.body, `value="`+acct+`"`) {
			t.Errorf("%s: the typed account isn't kept", what)
		}
	}
	if got := one(t, s.env, `SELECT coalesce(bank_account, '') FROM buildings WHERE id = $1`, h.b2); got != bankAccount {
		t.Errorf("a refused form changed the account to %q", got)
	}
	wantRedirect(t, b.send(path, bankForm("", "", "")), "/buildings/"+h.b2)
	if got := one(t, s.env, `SELECT (bank_code IS NULL AND bank_account IS NULL AND bank_holder IS NULL)::text FROM buildings WHERE id = $1`, h.b2); got != "true" {
		t.Error("clearing left bank details")
	}
	if n := one(t, s.env, `SELECT count(*)::text FROM activity_log WHERE entity = 'buildings' AND entity_id = $1 AND after ? 'private_changed'`, h.b2); n != "2" {
		t.Errorf("%s logged bank changes, want 2", n)
	}
}

// AC-18: no PUBLIC_URL → no sharing; a trailing slash never makes //b/; a forged Host header doesn't change the link.
func TestPublicURL(t *testing.T) {
	s := newServer(t, opts{clock: at(2027, 2, 3), noPublicURL: true})
	_, b := webHouse(t, s)
	jan := issuedIDs(issueOnPage(t, b, "2027-01"))[0]
	page := b.get("/bills/" + jan)
	wantIn(t, page, `data-share="no-public-url"`)
	wantNotIn(t, page, `action="/bills/`+jan+`/link"`)

	s2 := newServer(t, opts{clock: at(2027, 2, 3), publicURL: "https://x.test/"})
	_, b2 := webHouse(t, s2)
	jan2 := issuedIDs(issueOnPage(t, b2, "2027-01"))[0]
	shareOnPage(t, b2, jan2, "https://x.test")
	req, err := http.NewRequestWithContext(t.Context(), "GET", s2.URL+"/bills/"+jan2, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "evil.test"
	for _, c := range b2.c.Jar.Cookies(req.URL) { // the client takes jar cookies by req.Host, which is now evil.test
		req.AddCookie(c)
	}
	res, err := b2.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if m := linkValue.FindStringSubmatch(string(body)); m == nil || !strings.HasPrefix(m[1], "https://x.test/b/") {
		t.Errorf("with Host evil.test the link is %v, want https://x.test/b/…", m)
	}
}

// FIX-16: a form over the size limit is refused, never read as a blank one that clears what is saved.
func TestOversizedFormKeepsBank(t *testing.T) {
	s, h, b, _ := payWebHouse(t)
	path := "/buildings/" + h.b2 + "/bank"
	b.sent(path, bankForm(bankCode, bankAccount, bankHolder))
	wantStatus(t, b.send(path, bankForm(bankCode, bankAccount, strings.Repeat("x", 17<<10))), http.StatusRequestEntityTooLarge)
	if got := one(t, s.env, `SELECT coalesce(bank_code, '') FROM buildings WHERE id = $1`, h.b2); got != bankCode {
		t.Errorf("bank %q after the refused form, want %q", got, bankCode)
	}
}
