package acceptance

// SPEC-04 personal data: AC-11 (cipher, key, tenant page, no leaks), AC-13 and AC-14 for the tenant routes.
//
// Contract the tenant page keeps (C-04-001): GET /tenants/{id} shows the name, phone and data-id-masked="{masked}" (or
// data-id-masked="unreadable"); POST /tenants/{id} full_name, phone, id_number (empty keeps it), id_number_clear ("on");
// POST /tenants/{id}/delete; POST /tenants/{id}/id-number answers 200 with data-id-number="{full}" (or "unreadable").

import (
	"bytes"
	"context"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cleonvoid/rent-rooms-management/internal/rental"
	"github.com/cleonvoid/rent-rooms-management/internal/testdb"
)

// ---- C-04-004: the cipher and the key ----

// AC-11, DEC-1: normalize, seal with a version byte and the row as additional data, open only for that row and key, mask.
func TestIDNumberCipher(t *testing.T) {
	k := testKey(t)
	for in, want := range map[string]string{" 079 300 001234 ": "079300001234", "c1234567": "C1234567", "123456789": "123456789"} {
		if got, err := rental.NormalizeID(in); err != nil || got != want {
			t.Errorf("NormalizeID(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "12345", "079-300-001234", "079300001234079300001", "Ấ123456"} {
		if got, err := rental.NormalizeID(in); err == nil {
			t.Errorf("NormalizeID(%q) = %q, want a refusal", in, got)
		}
	}
	const l, tn, other = "0190a5e2-0000-7000-8000-000000000001", "0190a5e2-0000-7000-8000-000000000002", "0190a5e2-0000-7000-8000-000000000003"
	sealed, err := k.Seal(l, tn, "079300001234")
	if err != nil {
		t.Fatal(err)
	}
	if len(sealed) != 1+12+12+16 || sealed[0] != 1 {
		t.Errorf("sealed: %d bytes, version %d; want 41 bytes, version 1", len(sealed), sealed[0])
	}
	if bytes.Contains(sealed, []byte("079300001234")) || bytes.Contains(sealed, []byte("1234")) {
		t.Error("the sealed value contains the plain digits")
	}
	again, _ := k.Seal(l, tn, "079300001234")
	if bytes.Equal(sealed, again) {
		t.Error("two seals of one number are equal: the nonce isn't random")
	}
	if got, err := k.Open(l, tn, sealed); err != nil || got != "079300001234" {
		t.Errorf("Open = %q, %v", got, err)
	}
	_, err = k.Open(l, other, sealed)
	wantRental(t, "opened as another tenant's row", err, rental.Unreadable)
	_, err = k.Open(other, tn, sealed)
	wantRental(t, "opened under another landlord", err, rental.Unreadable)
	wrong, err := rental.ParseKey(strings.Repeat("ab", 32))
	if err != nil {
		t.Fatal(err)
	}
	_, err = wrong.Open(l, tn, sealed)
	wantRental(t, "opened with another key", err, rental.Unreadable)
	tampered := bytes.Clone(sealed)
	tampered[20] ^= 1
	_, err = k.Open(l, tn, tampered)
	wantRental(t, "tampered value", err, rental.Unreadable)
	v2 := bytes.Clone(sealed)
	v2[0] = 2
	_, err = k.Open(l, tn, v2)
	wantRental(t, "unknown key version", err, rental.Unreadable)
	if got := rental.Mask("079300001234"); got != "••••••••1234" {
		t.Errorf("Mask = %q", got)
	}
	if got := rental.Mask("C1234567"); got != "••••4567" {
		t.Errorf("Mask = %q", got)
	}
	for _, bad := range []string{"", "abcd", strings.Repeat("ab", 31), strings.Repeat("zz", 32), strings.Repeat("ab", 33)} {
		if _, err := rental.ParseKey(bad); err == nil {
			t.Errorf("ParseKey(%q) accepted", bad)
		}
	}
}

// AC-11: the server refuses to start without a valid ID_KEY, before it touches the database.
func TestServerNeedsIDKey(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "server")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", bin, "../cmd/server")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	for name, key := range map[string]string{"missing": "", "short": "abcd", "not hex": strings.Repeat("zz", 32)} {
		env := []string{"PATH=" + os.Getenv("PATH"), "LOGIN_KEY=" + string(testdb.LoginKey),
			"APP_DATABASE_URL=postgres://app:x@127.0.0.1:1/none?connect_timeout=1", "ADDR=127.0.0.1:0"}
		if key != "" {
			env = append(env, "ID_KEY="+key)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second) // a server that starts anyway is killed, and fails below
		cmd := exec.CommandContext(ctx, bin)
		cmd.Env = env
		cmd.WaitDelay = 5 * time.Second
		out, err := cmd.CombinedOutput()
		cancel()
		if err == nil {
			t.Errorf("%s ID_KEY: the server exited cleanly", name)
		}
		if !strings.Contains(string(out), "ID_KEY") {
			t.Errorf("%s ID_KEY: output doesn't name ID_KEY: %.300s", name, out)
		}
		if key != "" && strings.Contains(string(out), key) {
			t.Errorf("%s ID_KEY: the output repeats the key", name)
		}
	}
}

// ---- C-04-008: the tenant page and the whole flow ----

// tenantOf returns the id of the tenant with name in landlord l's data.
func tenantOf(t *testing.T, env *testdb.Env, l testdb.Landlord, name string) string {
	return one(t, env, `SELECT id::text FROM tenants WHERE landlord_id = $1 AND full_name = $2`, l.ID, name)
}

// AC-11, DEC-2: masked by default, revealed only by POST with no-store, edited, deleted only outside a contract; a wrong key
// shows "can't be read" and the page still works.
func TestTenantPage(t *testing.T) {
	s := newServer(t, opts{})
	h := newHouse(t, s, "app")
	c := h.let(t, h.p1, h.letForm(t, h.p1, "2027-03-05", url.Values{"tenant_name_0": {"Lê Thị Trang"}, "tenant_id_number_0": {"079300005678"}}))
	tid := tenantOf(t, s.env, h.l, "Lê Thị Trang")
	page := h.b.get("/tenants/" + tid)
	wantStatus(t, page, http.StatusOK)
	wantIn(t, page, "Lê Thị Trang", `data-id-masked="••••••••5678"`, `href="/contracts/`+c+`"`)
	wantNotIn(t, page, "079300005678")
	reveal := h.b.send("/tenants/"+tid+"/id-number", nil)
	wantStatus(t, reveal, http.StatusOK)
	wantIn(t, reveal, `data-id-number="079300005678"`)
	if cc := reveal.Header.Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Errorf("reveal Cache-Control %q, want no-store", cc)
	}
	if reveal.Header.Get("Location") != "" {
		t.Error("the reveal redirects")
	}

	h.b.sent("/tenants/"+tid, url.Values{"full_name": {"Lê Thị Trang Mới"}, "phone": {"0900000077"}, "id_number": {""}})
	wantIn(t, h.b.get("/tenants/"+tid), "Lê Thị Trang Mới", "0900000077", `data-id-masked="••••••••5678"`) // empty keeps the ID
	bad := h.b.send("/tenants/"+tid, url.Values{"full_name": {"Lê Thị Trang Mới"}, "phone": {"0900000077"}, "id_number": {"12"}})
	refusedForm(t, bad, "Lê Thị Trang Mới")
	wantNotIn(t, bad, `value="12"`)
	refusedForm(t, h.b.send("/tenants/"+tid, url.Values{"full_name": {"  "}}))
	inUse := h.b.send("/tenants/"+tid+"/delete", nil)
	wantStatus(t, inUse, http.StatusConflict)
	wantNotIn(t, inUse, `id="edit" open`) // a refused delete leaves the edit form closed

	// A roommate who left while the contract goes on shows when their stay ended.
	h.b.sent("/contracts/"+c+"/occupants", url.Values{"from": {"2027-04-01"}, "tenant_name": {"Lê Văn Ở"}})
	oid := one(t, s.env, `SELECT o.id::text FROM contract_occupants o JOIN tenants t ON t.id = o.tenant_id WHERE t.full_name = 'Lê Văn Ở'`)
	h.b.sent("/contracts/"+c+"/occupants/"+oid+"/end", url.Values{"on": {"2027-06-01"}})
	wantIn(t, h.b.get("/tenants/"+tenantOf(t, s.env, h.l, "Lê Văn Ở")), "01/04/2027 – 01/06/2027")

	// Wrong key: same database and session, another ID_KEY.
	other := newServer(t, opts{env: s.env, clock: s.clock, idKey: strings.Repeat("cd", 32)}) // same clock: the session stays valid
	ob := other.withCookie(t, h.b.session())
	wrong := ob.get("/tenants/" + tid)
	wantStatus(t, wrong, http.StatusOK)
	wantIn(t, wrong, `data-id-masked="unreadable"`)
	wrongReveal := ob.send("/tenants/"+tid+"/id-number", nil)
	wantStatus(t, wrongReveal, http.StatusOK)
	wantIn(t, wrongReveal, `data-id-number="unreadable"`)

	// Clearing the ID, then deleting the tenant once no contract holds them.
	h.b.sent("/tenants/"+tid, url.Values{"full_name": {"Lê Thị Trang Mới"}, "id_number_clear": {"on"}})
	wantNotIn(t, h.b.get("/tenants/"+tid), `data-id-masked="••••••••5678"`)
	h.b.sent("/contracts/"+c+"/delete", nil)
	h.b.sent("/tenants/"+tid+"/delete", nil)
	wantStatus(t, h.b.get("/tenants/"+tid), http.StatusNotFound)
}

// AC-11, FR-15: drive the whole flow with an invented tenant, then search the server log, every redirect and the activity log.
func TestNoPersonalDataLeaks(t *testing.T) {
	const name, phone, idNumber = "Trần Thị Thử", "0900000099", "079300001234"
	s := newServer(t, opts{})
	h := newHouse(t, s, "notebook")
	var locations []string
	keep := func(r resp) resp { locations = append(locations, r.Header.Get("Location")); return r }
	person := url.Values{"tenant_name_0": {name}, "tenant_phone_0": {phone}, "tenant_id_number_0": {idNumber}}

	bad := h.letForm(t, h.p1, "2025-06-10", person)
	bad.Set("rent", "abc")
	keep(h.b.send("/rooms/"+h.p1+"/contracts", bad)) // a refused form
	f := h.letForm(t, h.p1, "2025-06-10", person)
	r := keep(h.b.send("/rooms/"+h.p1+"/contracts", f))
	wantStatus(t, r, http.StatusSeeOther)
	c := contractPath.FindStringSubmatch(r.Header.Get("Location"))[1]
	path := "/contracts/" + c
	keep(h.b.send(path+"/deposits", url.Values{"request_id": {h.b.formID(path)}, "type": {"received"}, "amount": {"700.000"}, "on": {"2027-01-05"}}))
	keep(h.b.send(path+"/occupants", url.Values{"from": {"2027-02-01"}, "tenant_name": {name + " Hai"}, "tenant_phone": {phone}}))
	tid := tenantOf(t, s.env, h.l, name)
	keep(h.b.get("/tenants/" + tid))
	keep(h.b.send("/tenants/"+tid+"/id-number", nil))
	keep(h.b.send("/tenants/"+tid, url.Values{"full_name": {name}, "phone": {phone}, "id_number": {"12"}})) // refused
	keep(h.b.send("/tenants/"+tid, url.Values{"full_name": {name}, "phone": {phone}, "id_number": {idNumber}}))
	confirm := h.b.get(path + "/move-out")
	keep(h.b.send(path+"/move-out", url.Values{"request_id": {attr(t, confirm, `name="request_id" value`)}, "moved_out_on": {"2027-03-01"},
		"seen_held": {attr(t, confirm, `name="seen_held" value`)}, "seen_entry": {attr(t, confirm, `name="seen_entry" value`)}}))
	sid := attr(t, h.b.get(path), `data-settlement`)
	keep(h.b.send(path+"/settlements/"+sid+"/undo", url.Values{"request_id": {h.b.formID(path)}}))

	secrets := map[string]string{"name": name, "phone": phone, "phone without 0": phone[1:], "ID number": idNumber, "ID digits": idNumber[3:]}
	logs := s.logs.String()
	journal := one(t, s.env, `SELECT coalesce(string_agg(coalesce(before::text, '') || coalesce(after::text, ''), ' '), '')
		FROM activity_log WHERE landlord_id = $1`, h.l.ID)
	for what, v := range secrets {
		if strings.Contains(logs, v) {
			t.Errorf("server log contains the tenant's %s", what)
		}
		if strings.Contains(journal, v) {
			t.Errorf("activity_log contains the tenant's %s", what)
		}
		for _, loc := range locations {
			if strings.Contains(loc, v) || strings.Contains(loc, url.QueryEscape(v)) {
				t.Errorf("a redirect contains the tenant's %s: %q", what, loc)
			}
		}
	}
	if journal == "" {
		t.Error("no activity_log entries: the flow didn't run")
	}
}

// AC-13: landlord A with B's tenant ids → 404, B unchanged; then B succeeds.
func TestTenantsIsolation(t *testing.T) {
	s := newServer(t, opts{})
	a := newHouse(t, s, "app")
	b := newHouse(t, s, "app")
	c := b.let(t, b.p1, b.letForm(t, b.p1, "2027-03-05", url.Values{"tenant_name_0": {"Phạm Văn Bê"}, "tenant_id_number_0": {"079300009999"}}))
	tid := tenantOf(t, s.env, b.l, "Phạm Văn Bê")
	isolatedSteps(t, s, a.b, b.b, b.l.ID, []step{
		func() route { return route{"GET", "/tenants/" + tid, nil} },
		func() route { return route{"POST", "/tenants/" + tid + "/id-number", nil} },
		func() route {
			return route{"POST", "/tenants/" + tid, url.Values{"full_name": {"Phạm Văn Bê"}, "phone": {"0900000088"}}}
		},
		func() route {
			b.b.sent("/contracts/"+c+"/delete", nil) // so the owner's delete succeeds
			return route{"POST", "/tenants/" + tid + "/delete", nil}
		},
	})
}

// AC-14: signed out → /login, Admin → 404, cross-site POST → 403 on the tenant routes.
func TestTenantsNeedLandlord(t *testing.T) {
	s := newServer(t, opts{})
	h := newHouse(t, s, "app")
	h.let(t, h.p1, h.letForm(t, h.p1, "2027-03-05", url.Values{"tenant_name_0": {"Võ Thị Cần"}}))
	tid := tenantOf(t, s.env, h.l, "Võ Thị Cần")
	snapshot := contractData(t, s.env, h.l.ID)
	before := snapshot()
	out := s.browser(t)
	admin := adminIn(t, s, s.env.SharedAdmin(t))
	for _, r := range []route{
		{"GET", "/tenants/" + tid, nil}, {"POST", "/tenants/" + tid, url.Values{"full_name": {"X"}}},
		{"POST", "/tenants/" + tid + "/delete", nil}, {"POST", "/tenants/" + tid + "/id-number", nil},
	} {
		res := out.do(r.method, r.path, r.form, sameOrigin)
		if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/login" {
			t.Errorf("%s %s signed out: %d → %q", r.method, r.path, res.StatusCode, res.Header.Get("Location"))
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
