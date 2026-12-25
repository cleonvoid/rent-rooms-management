package acceptance

// SPEC-09 database acceptance tests (C-09-001). Each test function belongs to the card that turns it green (PLAN-09 §1):
// 002 the migration, the lookup, the log and bank details; 005 creating, revoking and resolving links. 006's HTTP tests are in
// links_web_test.go and 004's in internal/vietqr. Invented people and an invented account number only.
//
// Fixtures are bills_test.go's house: contract C (room Q1, building "Nhà Không Điện", h.b2) gets a seeded January bill of
// 2.000.000 rent; A (P1) is used for a second bill. Bank details are bank VCB (BIN 970436), account 0123456789, holder
// "NGUYEN THU NGAN" (invented). Races, voids and settlements commit on a fresh landlord; the rest runs in a rolled-back
// transaction.

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/cleonvoid/rent-rooms-management/internal/bills"
	"github.com/cleonvoid/rent-rooms-management/internal/db"
	"github.com/cleonvoid/rent-rooms-management/internal/links"
	"github.com/cleonvoid/rent-rooms-management/internal/testdb"
)

const (
	bankCode    = "VCB"
	bankBIN     = "970436"
	bankAccount = "0123456789"
	bankHolder  = "NGUYEN THU NGAN"
)

var tokenShape = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

// newLinkToken is a link token of the right shape; committed tests need a fresh one, since tokens are unique across landlords.
func newLinkToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// setBank sets (or, with code "", clears) a building's bank details as app in tx.
func setBank(tx pgx.Tx, t *testing.T, building, code, account, holder string) error {
	t.Helper()
	_, err := tx.Exec(t.Context(), `UPDATE buildings SET bank_code = nullif($2, ''), bank_account = nullif($3, ''), bank_holder = nullif($4, '')
		WHERE id = $1`, building, code, account, holder)
	return err
}

// insertLink is a link written straight into the table as app.
const insertLink = `INSERT INTO bill_links (landlord_id, bill_id, token, request_id) VALUES ($1, $2, $3, gen_random_uuid()) RETURNING id`

// linkedHouse is a committed house on a fresh landlord with C's January bill seeded; it returns the bill id.
func linkedHouse(t *testing.T, env *testdb.Env) (testdb.Landlord, *billHouse, string) {
	t.Helper()
	l := env.NewLandlord(t)
	h := committedHouse(t, env, l, plainLease("P7"))
	var bill string
	committedSuper(t, env, l, func(tx pgx.Tx) { bill = seedBill(t, tx, l, h.c.id, "2027-01-01", rentLine(2_000_000)) })
	return l, h, bill
}

func create(t *testing.T, env *testdb.Env, l testdb.Landlord, bill string) links.Link {
	t.Helper()
	var k links.Link
	ok(t, "create link", inTx(t, env, l, func(tx pgx.Tx) error {
		var err error
		k, err = links.Create(t.Context(), tx, newUUID(t, nil), bill)
		return err
	}))
	return k
}

func revoke(t *testing.T, env *testdb.Env, l testdb.Landlord, bill string) {
	t.Helper()
	ok(t, "revoke link", inTx(t, env, l, func(tx pgx.Tx) error { return links.Revoke(t.Context(), tx, bill) }))
}

// resolve runs links.Resolve as app with no landlord set, as the public page does.
func resolve(t *testing.T, env *testdb.Env, token string) (links.Target, bool) {
	t.Helper()
	var got links.Target
	var found bool
	ok(t, "resolve", db.InTx(t.Context(), env.App, "", "", func(tx pgx.Tx) error {
		var err error
		got, found, err = links.Resolve(t.Context(), tx, token)
		return err
	}))
	return got, found
}

func wantLinks(t *testing.T, what string, err error, reason links.Reason) {
	t.Helper()
	var le *links.Error
	if !errors.As(err, &le) || le.Reason != reason {
		t.Errorf("%s: got %v, want %s", what, err, reason)
	}
}

func liveLinks(t *testing.T, env *testdb.Env, bill string) string {
	t.Helper()
	return one(t, env, `SELECT count(*)::text FROM bill_links WHERE bill_id = $1 AND revoked_at IS NULL`, bill)
}

// ---- C-09-002: migration, lookup, log, bank details ----

// §3 Data: Down is refused while bank details or links exist, each alone; with neither it passes and migration 4's log_change
// is back.
func TestMigration12(t *testing.T) {
	env := testdb.Throwaway(t)
	ctx := t.Context()
	if err := db.Migrate(ctx, env.Owner); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	l, h, bill := linkedHouse(t, env)
	committed(t, env, l, func(tx pgx.Tx) { ok(t, "bank details", setBank(tx, t, h.b2, bankCode, bankAccount, bankHolder)) })
	if err := db.MigrateTo(ctx, env.Owner, 11); err == nil {
		t.Error("down to 11 with bank details: no error")
	}
	committed(t, env, l, func(tx pgx.Tx) {
		ok(t, "clear bank details", setBank(tx, t, h.b2, "", "", ""))
		insertID(t, tx, insertLink, l.ID, bill, strings.Repeat("a", 43))
	})
	if err := db.MigrateTo(ctx, env.Owner, 11); err == nil {
		t.Error("down to 11 with a link: no error")
	}
	if n := readOne[int](t, env, l, `SELECT count(*)::int FROM bill_links`); n != 1 {
		t.Errorf("after the refused down: %d links, want 1", n)
	}
	empty := testdb.Throwaway(t)
	if err := db.Migrate(ctx, empty.Owner); err != nil {
		t.Fatalf("migrate the empty database: %v", err)
	}
	if err := db.MigrateTo(ctx, empty.Owner, 11); err != nil {
		t.Fatalf("down to 11 with nothing: %v", err)
	}
	src := one(t, empty, `SELECT prosrc FROM pg_proc WHERE proname = 'log_change'`)
	if strings.Contains(src, "bank_account") || strings.Contains(src, "token") {
		t.Errorf("after down, log_change still strips keys: %s", src)
	}
	if n := one(t, empty, `SELECT count(*)::text FROM pg_class WHERE relname IN ('bill_links', 'banks')`); n != "0" {
		t.Errorf("after down, %s of bill_links and banks remain", n)
	}
}

// AC-13: the lookup returns exactly (landlord, bill) for a live token, runs as owner with a fixed search path, and only app may
// call it; app sees no other landlord's links.
func TestLinkLookup(t *testing.T) {
	env := testdb.Open(t)
	l, _, bill := linkedHouse(t, env)
	token := newLinkToken()
	committed(t, env, l, func(tx pgx.Tx) { insertID(t, tx, insertLink, l.ID, bill, token) })

	rows, err := env.App.Query(t.Context(), `SELECT * FROM bill_link_target($1)`, token)
	if err != nil {
		t.Fatalf("app calls the lookup: %v", err)
	}
	var cols []string
	for _, f := range rows.FieldDescriptions() {
		cols = append(cols, f.Name)
	}
	var gotL, gotB string
	found := rows.Next()
	if found {
		if err := rows.Scan(&gotL, &gotB); err != nil {
			t.Fatal(err)
		}
	}
	rows.Close()
	if strings.Join(cols, ",") != "landlord_id,bill_id" || !found || gotL != l.ID || gotB != bill {
		t.Errorf("lookup: columns %v, found %v, (%s, %s); want landlord_id,bill_id and (%s, %s)", cols, found, gotL, gotB, l.ID, bill)
	}
	var n int
	if err := env.App.QueryRow(t.Context(), `SELECT count(*) FROM bill_link_target($1)`, strings.Repeat("c", 43)).Scan(&n); err != nil || n != 0 {
		t.Errorf("unknown token: %d rows (err %v), want 0", n, err)
	}
	other := env.NewLandlord(t)
	ok(t, "read as another landlord", db.InTx(t.Context(), env.App, other.ID, other.UserID, func(tx pgx.Tx) error {
		return tx.QueryRow(t.Context(), `SELECT count(*) FROM bill_links`).Scan(&n)
	}))
	if n != 0 {
		t.Errorf("another landlord sees %d links, want 0", n)
	}
	committed(t, env, l, func(tx pgx.Tx) {
		fixture(t, tx, `UPDATE bill_links SET revoked_at = now() WHERE bill_id = $1`, bill)
	})
	if err := env.App.QueryRow(t.Context(), `SELECT count(*) FROM bill_link_target($1)`, token).Scan(&n); err != nil || n != 0 {
		t.Errorf("revoked token: %d rows (err %v), want 0", n, err)
	}
	var definer bool
	var owner, acl, config string
	if err := env.Owner.QueryRow(t.Context(), `SELECT prosecdef, pg_get_userbyid(proowner), array_to_string(proacl, ','),
			array_to_string(proconfig, ',') FROM pg_proc WHERE proname = 'bill_link_target'`).Scan(&definer, &owner, &acl, &config); err != nil {
		t.Fatal(err)
	}
	if !definer || owner != "owner" || !strings.Contains(acl, "app=X/owner") || strings.HasPrefix(acl, "=X") ||
		strings.Contains(acl, ",=X") || config != "search_path=public, pg_temp" {
		t.Errorf("lookup: definer %v, owner %s, acl %q, config %q", definer, owner, acl, config)
	}
	pol := one(t, env, `SELECT string_agg(polname || ':' || polcmd::text || ':' || array_to_string(ARRAY(SELECT rolname FROM pg_roles
		WHERE oid = ANY(polroles)), '+'), ',' ORDER BY polname) FROM pg_policy WHERE polrelid = 'bill_links'::regclass`)
	if pol != "bill_links_lookup:r:owner,bill_links_own:*:" {
		t.Errorf("bill_links policies: %q", pol)
	}
}

// AC-14: link rows are logged without their token; a bank change is logged without the account number or holder, naming
// which of them changed.
func TestLinksLog(t *testing.T) {
	tx, l, h := payHouse(t)
	bill := seedBill(t, tx, l, h.c.id, "2027-01-01", rentLine(2_000_000))
	token := newLinkToken()
	id := insertID(t, tx, insertLink, l.ID, bill, token)
	fixture(t, tx, `UPDATE bill_links SET revoked_at = now() WHERE id = $1`, id)
	ok(t, "bank details", setBank(tx, t, h.b2, bankCode, bankAccount, bankHolder))
	ok(t, "new account", setBank(tx, t, h.b2, bankCode, "9876543210", bankHolder))
	var linkLog, bankLog, changed string
	if err := tx.QueryRow(t.Context(), `SELECT coalesce(string_agg(coalesce(before::text, '') || coalesce(after::text, ''), '|'), '')
		FROM activity_log WHERE entity = 'bill_links' AND entity_id = $1`, id).Scan(&linkLog); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(t.Context(), `SELECT coalesce(string_agg(coalesce(before::text, '') || coalesce(after::text, ''), '|'), ''),
		coalesce((array_agg(after->'private_changed' ORDER BY at DESC, id DESC))[1]::text, '')
		FROM activity_log WHERE entity = 'buildings' AND entity_id = $1`, h.b2).Scan(&bankLog, &changed); err != nil {
		t.Fatal(err)
	}
	if strings.Count(linkLog, "|") != 1 || strings.Contains(linkLog, token) {
		t.Errorf("link log: want two entries without the token, got %q", linkLog)
	}
	for _, secret := range []string{bankAccount, "9876543210", bankHolder} {
		if strings.Contains(bankLog, secret) {
			t.Errorf("the activity log holds %q", secret)
		}
	}
	if changed != `["bank_account"]` {
		t.Errorf("the account change logs private_changed %s, want [\"bank_account\"]", changed)
	}
}

// AC-15: bank details are all three or none, from the list, within their limits; the list is the 50 transfer-capable entries.
func TestBankDetails(t *testing.T) {
	tx, l, h := payHouse(t)
	refused := func(what string, fn func(sp pgx.Tx) error) {
		t.Helper()
		if err := inSavepoint(t, tx, fn); err == nil {
			t.Errorf("%s: accepted", what)
		}
	}
	ok(t, "all three", inSavepoint(t, tx, func(sp pgx.Tx) error { return setBank(sp, t, h.b2, bankCode, bankAccount, bankHolder) }))
	refused("code only", func(sp pgx.Tx) error { return setBank(sp, t, h.b2, bankCode, "", "") })
	refused("no holder", func(sp pgx.Tx) error { return setBank(sp, t, h.b2, bankCode, bankAccount, "") })
	refused("20 digits", func(sp pgx.Tx) error { return setBank(sp, t, h.b2, bankCode, strings.Repeat("1", 20), bankHolder) })
	refused("letters", func(sp pgx.Tx) error { return setBank(sp, t, h.b2, bankCode, "01234A", bankHolder) })
	refused("unknown bank", func(sp pgx.Tx) error { return setBank(sp, t, h.b2, "NOPE", bankAccount, bankHolder) })
	refused("left-out bank", func(sp pgx.Tx) error { return setBank(sp, t, h.b2, "HSBC", bankAccount, bankHolder) })
	refused("blank holder", func(sp pgx.Tx) error { return setBank(sp, t, h.b2, bankCode, bankAccount, "   ") })
	refused("51-character holder", func(sp pgx.Tx) error { return setBank(sp, t, h.b2, bankCode, bankAccount, strings.Repeat("A", 51)) })
	ok(t, "none", inSavepoint(t, tx, func(sp pgx.Tx) error { return setBank(sp, t, h.b2, "", "", "") }))
	var n int
	var vcb, shared string
	if err := tx.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM banks), (SELECT bin FROM banks WHERE code = 'VCB'),
		(SELECT string_agg(code, ',' ORDER BY code) FROM banks WHERE bin = '971022')`).Scan(&n, &vcb, &shared); err != nil {
		t.Fatal(err)
	}
	if n != 50 || vcb != bankBIN || shared != "BAOKIM,VICASSO" {
		t.Errorf("banks: %d rows, VCB %s, 971022 %q; want 50, %s, BAOKIM,VICASSO", n, vcb, shared, bankBIN)
	}
	refused("app writes banks", func(sp pgx.Tx) error {
		_, err := sp.Exec(t.Context(), `INSERT INTO banks (code, bin, short_name, name) VALUES ('X', '999999', 'X', 'X')`)
		return err
	})
	_ = l
}

// ---- C-09-005: create, revoke, resolve ----

// AC-3: one link however often or concurrently she taps; a retried request returns its own link, even revoked.
func TestCreateLinkOnce(t *testing.T) {
	env := testdb.Open(t)
	l, h, bill := linkedHouse(t, env)
	first := create(t, env, l, bill)
	again := create(t, env, l, bill)
	if first.Token == "" || first.Token != again.Token || first.ID != again.ID || !tokenShape.MatchString(first.Token) {
		t.Errorf("two taps: %+v and %+v; want one link with a 43-character base64url token", first, again)
	}
	var other string
	committedSuper(t, env, l, func(tx pgx.Tx) { other = seedBill(t, tx, l, h.a.id, "2027-01-01", rentLine(3_000_000)) })
	tap := func(tx pgx.Tx) error { _, err := links.Create(t.Context(), tx, newUUID(t, nil), other); return err }
	for _, err := range race(t, env, l, tap, tap) {
		ok(t, "concurrent tap", err)
	}
	if n := liveLinks(t, env, other); n != "1" {
		t.Errorf("two concurrent taps: %s live links, want 1", n)
	}
	// A delayed retry of the first tap after a revoke returns that (revoked) link and makes none.
	revoke(t, env, l, other) // so req makes its own link rather than getting the race's
	req := newUUID(t, nil)
	var made links.Link
	ok(t, "tap", inTx(t, env, l, func(tx pgx.Tx) error {
		var err error
		made, err = links.Create(t.Context(), tx, req, other)
		return err
	}))
	revoke(t, env, l, other)
	var retried links.Link
	ok(t, "retry", inTx(t, env, l, func(tx pgx.Tx) error {
		var err error
		retried, err = links.Create(t.Context(), tx, req, other)
		return err
	}))
	if retried.ID != made.ID || retried.RevokedAt.IsZero() || liveLinks(t, env, other) != "0" {
		t.Errorf("retry after revoke: %+v, want the revoked %s and no live link", retried, made.ID)
	}
	ok(t, "reuse check", inTx(t, env, l, func(tx pgx.Tx) error {
		_, err := links.Create(t.Context(), tx, req, bill)
		wantLinks(t, "the same request id on another bill", err, links.RequestReused)
		return nil
	}))
}

// AC-4: revoked → not resolved; revoking twice changes nothing; sharing again gives a new token; a revoke racing a create
// leaves at most one live link.
func TestRevokeLink(t *testing.T) {
	env := testdb.Open(t)
	l, _, bill := linkedHouse(t, env)
	k := create(t, env, l, bill)
	if got, found := resolve(t, env, k.Token); !found || got.LandlordID != l.ID || got.BillID != bill {
		t.Errorf("live link resolves to %+v (%v), want (%s, %s)", got, found, l.ID, bill)
	}
	revoke(t, env, l, bill)
	revoke(t, env, l, bill)
	if _, found := resolve(t, env, k.Token); found {
		t.Error("a revoked link still resolves")
	}
	if n := one(t, env, `SELECT count(*)::text FROM bill_links WHERE bill_id = $1`, bill); n != "1" {
		t.Errorf("after two revokes: %s rows, want 1", n)
	}
	k2 := create(t, env, l, bill)
	if k2.Token == k.Token {
		t.Error("sharing again reused the revoked token")
	}
	for _, bad := range []string{"", "short", strings.Repeat("e", 44), strings.Repeat("!", 43)} {
		if _, found := resolve(t, env, bad); found {
			t.Errorf("malformed token %q resolves", bad)
		}
	}
	for range 3 {
		race(t, env, l,
			func(tx pgx.Tx) error { return links.Revoke(t.Context(), tx, bill) },
			func(tx pgx.Tx) error { _, err := links.Create(t.Context(), tx, newUUID(t, nil), bill); return err })
		if n := liveLinks(t, env, bill); n != "0" && n != "1" {
			t.Errorf("revoke racing create: %s live links", n)
		}
	}
}

// AC-5: a voided bill's link doesn't resolve and no link is made for it; its replacement has none; a void racing a create
// (both orders) never leaves a resolvable link on the voided bill.
func TestVoidedBillLink(t *testing.T) {
	env := testdb.Open(t)
	l, h, bill := linkedHouse(t, env)
	k := create(t, env, l, bill)
	ok(t, "void", inTx(t, env, l, func(tx pgx.Tx) error { return bills.Void(t.Context(), tx, bill, bills.VoidWrongTerms) }))
	if _, found := resolve(t, env, k.Token); found {
		t.Error("a voided bill's link resolves")
	}
	ok(t, "create on a voided bill", inTx(t, env, l, func(tx pgx.Tx) error {
		_, err := links.Create(t.Context(), tx, newUUID(t, nil), bill)
		wantLinks(t, "create on a voided bill", err, links.BillVoided)
		return nil
	}))
	var next string
	committedSuper(t, env, l, func(tx pgx.Tx) { next = seedBill(t, tx, l, h.c.id, "2027-01-01", rentLine(1_900_000)) })
	ok(t, "replacement", inTx(t, env, l, func(tx pgx.Tx) error {
		if _, has, err := links.Current(t.Context(), tx, next); err != nil || has {
			t.Errorf("the replacement bill has a link (%v, %v)", has, err)
		}
		return nil
	}))
	for i, period := range []string{"2027-02-01", "2027-03-01"} {
		var b string
		committedSuper(t, env, l, func(tx pgx.Tx) { b = seedBill(t, tx, l, h.c.id, period, rentLine(2_000_000)) })
		voidIt := func(tx pgx.Tx) error { return bills.Void(t.Context(), tx, b, bills.VoidWrongTerms) }
		var token string
		createIt := func(tx pgx.Tx) error {
			k, err := links.Create(t.Context(), tx, newUUID(t, nil), b)
			token = k.Token
			var le *links.Error
			if errors.As(err, &le) && le.Reason == links.BillVoided {
				return nil
			}
			return err
		}
		fns := []func(pgx.Tx) error{voidIt, createIt}
		if i == 1 {
			fns = []func(pgx.Tx) error{createIt, voidIt}
		}
		for _, err := range race(t, env, l, fns...) {
			ok(t, "void racing create", err)
		}
		if token != "" {
			if _, found := resolve(t, env, token); found {
				t.Errorf("order %d: a link of the voided bill resolves", i)
			}
		}
	}
}

// AC-17: on a contract settled on paper, an existing link still resolves and can be revoked; no new link is made.
func TestClosedContractLink(t *testing.T) {
	env := testdb.Open(t)
	l, h, _ := linkedHouse(t, env)
	p7 := h.extra["P7"].id
	var bill string
	committedSuper(t, env, l, func(tx pgx.Tx) { bill = seedBill(t, tx, l, p7, "2027-01-01", rentLine(1_000_000)) })
	k := create(t, env, l, bill)
	committed(t, env, l, func(tx pgx.Tx) { settleOn(t, tx, p7, day(2027, 2, 15)) })
	if _, found := resolve(t, env, k.Token); !found {
		t.Error("the settled contract's existing link no longer resolves")
	}
	if again := create(t, env, l, bill); again.ID != k.ID {
		t.Errorf("Create with a live link on a settled contract: %+v, want the existing %s", again, k.ID)
	}
	revoke(t, env, l, bill)
	ok(t, "create on a settled contract", inTx(t, env, l, func(tx pgx.Tx) error {
		_, err := links.Create(t.Context(), tx, newUUID(t, nil), bill)
		wantLinks(t, "create on a settled contract", err, links.ContractClosed)
		return nil
	}))
}

// Review of C-09-005: revoking another landlord's bill is NotFound; one request id raced on two contracts' bills (different
// locks) makes one link and answers the other RequestReused, never a raw unique violation.
func TestLinkRefusals(t *testing.T) {
	env := testdb.Open(t)
	l, h, bill := linkedHouse(t, env)
	other, _, theirs := linkedHouse(t, env)
	create(t, env, other, theirs)
	ok(t, "revoke B's link as A", inTx(t, env, l, func(tx pgx.Tx) error {
		wantLinks(t, "revoke another landlord's bill", links.Revoke(t.Context(), tx, theirs), links.NotFound)
		return nil
	}))
	if n := liveLinks(t, env, theirs); n != "1" {
		t.Errorf("after A's revoke: %s live links on B's bill, want 1", n)
	}
	for i := range 5 {
		var a string
		committedSuper(t, env, l, func(tx pgx.Tx) { a = seedBill(t, tx, l, h.a.id, fmt.Sprintf("2027-%02d-01", i+2), rentLine(3_000_000)) })
		req := newUUID(t, nil)
		tap := func(b string) func(pgx.Tx) error {
			return func(tx pgx.Tx) error { _, err := links.Create(t.Context(), tx, req, b); return err }
		}
		errs := race(t, env, l, tap(bill), tap(a))
		var made, reused int
		for _, err := range errs {
			var le *links.Error
			switch {
			case err == nil:
				made++
			case errors.As(err, &le) && le.Reason == links.RequestReused:
				reused++
			default:
				t.Errorf("round %d: %v", i, err)
			}
		}
		if made != 1 || reused != 1 {
			t.Errorf("round %d: %d made, %d reused; want 1 and 1", i, made, reused)
		}
		revoke(t, env, l, bill)
	}
}
