// Package acceptance holds SPEC-01's acceptance tests. They run the real handler over TLS against real PostgreSQL.
package acceptance

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/cleonvoid/rent-rooms-management/internal/rental"
	"github.com/cleonvoid/rent-rooms-management/internal/testdb"
	"github.com/cleonvoid/rent-rooms-management/internal/web"
)

const sessionCookie = "__Host-session"

// clock is a test clock. Each server starts at a random hour in 2030-2039, so attempts from one test never fall in
// another test's 15-minute window, even on the shared 127.0.0.1 address or across -count runs.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time          { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Advance(d time.Duration) { c.mu.Lock(); defer c.mu.Unlock(); c.t = c.t.Add(d) }

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *syncBuffer) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

type opts struct {
	noProxy bool                 // don't trust 127.0.0.1 as the proxy: the client address is the real loopback address
	pool    *pgxpool.Pool        // instead of the test app pool
	hook    func()               // web.Config.PasswordChecked
	clock   *clock               // share a clock with another server
	env     *testdb.Env          // instead of the shared test database (testdb.Solo)
	tx      func(pgx.Tx, string) // web.Config.LandlordTx
	idKey   string               // web.Config.IDKey as hex; testdb.IDKey when empty
	// publicURL is web.Config.PublicURL; testPublicURL when empty, unless noPublicURL (SPEC-09 §3 Routes).
	publicURL   string
	noPublicURL bool
}

const testPublicURL = "https://rentrooms.test"

type server struct {
	*httptest.Server
	env   *testdb.Env
	clock *clock
	logs  *syncBuffer
}

func newServer(t *testing.T, o opts) *server {
	t.Helper()
	env := o.env
	if env == nil {
		env = testdb.Open(t)
	}
	s := &server{env: env, logs: &syncBuffer{}, clock: o.clock}
	if s.clock == nil {
		s.clock = &clock{t: time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(rand.IntN(24*365*10)) * time.Hour)}
	}
	key, err := rental.ParseKey(cmp.Or(o.idKey, testdb.IDKey))
	if err != nil {
		t.Fatalf("blocked: ID key: %v", err)
	}
	cfg := web.Config{
		DB:              env.App,
		LoginKey:        testdb.LoginKey,
		IDKey:           key,
		TrustedProxy:    "127.0.0.1",
		Now:             s.clock.Now,
		Logger:          slog.New(slog.NewTextHandler(s.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		PasswordChecked: o.hook,
		LandlordTx:      o.tx,
		PublicURL:       cmp.Or(o.publicURL, testPublicURL),
	}
	if o.noPublicURL {
		cfg.PublicURL = ""
	}
	if o.noProxy {
		cfg.TrustedProxy = ""
	}
	if o.pool != nil {
		cfg.DB = o.pool
	}
	s.Server = httptest.NewTLSServer(web.New(cfg))
	t.Cleanup(s.Close)
	return s
}

// browser is one phone: its own connections, cookies and client address.
type browser struct {
	t    *testing.T
	s    *server
	c    *http.Client
	addr string // sent as X-Forwarded-For; empty sends none
}

func (s *server) browser(t *testing.T) *browser {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	return &browser{t: t, s: s, addr: randomAddr(), c: &http.Client{
		Transport:     s.Client().Transport.(*http.Transport).Clone(),
		Jar:           jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func randomAddr() string {
	return fmt.Sprintf("10.%d.%d.%d", rand.IntN(256), rand.IntN(256), 1+rand.IntN(254))
}

type resp struct {
	*http.Response
	body string
}

func (b *browser) do(method, path string, form url.Values, header map[string]string) resp {
	b.t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(b.t.Context(), method, b.s.URL+path, body)
	if err != nil {
		b.t.Fatal(err)
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if b.addr != "" {
		req.Header.Set("X-Forwarded-For", b.addr)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	r, err := b.c.Do(req)
	if err != nil {
		b.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer r.Body.Close()
	data, _ := io.ReadAll(r.Body)
	return resp{r, string(data)}
}

func (b *browser) get(path string) resp { b.t.Helper(); return b.do("GET", path, nil, nil) }
func (b *browser) post(path string, form url.Values) resp {
	b.t.Helper()
	return b.do("POST", path, form, nil)
}
func (b *browser) login(phone, password string) resp {
	b.t.Helper()
	return b.post("/login", url.Values{"phone": {phone}, "password": {password}})
}

// session returns the session cookie the browser holds, or nil.
func (b *browser) session() *http.Cookie {
	u, _ := url.Parse(b.s.URL)
	for _, c := range b.c.Jar.Cookies(u) {
		if c.Name == sessionCookie {
			return c
		}
	}
	return nil
}

// withCookie returns a fresh browser on server s holding only the given cookie: a closed and reopened browser.
func (s *server) withCookie(t *testing.T, c *http.Cookie) *browser {
	b := s.browser(t)
	u, _ := url.Parse(s.URL)
	b.c.Jar.SetCookies(u, []*http.Cookie{{Name: c.Name, Value: c.Value, Path: "/"}})
	return b
}

func wantStatus(t *testing.T, r resp, want int) {
	t.Helper()
	if r.StatusCode != want {
		t.Fatalf("%s %s: status %d, want %d; body: %.200s", r.Request.Method, r.Request.URL.Path, r.StatusCode, want, r.body)
	}
}

func wantRedirect(t *testing.T, r resp, to string) {
	t.Helper()
	wantStatus(t, r, http.StatusSeeOther)
	if got := r.Header.Get("Location"); got != to {
		t.Fatalf("redirect to %q, want %q", got, to)
	}
}

// signedIn creates a landlord and a browser signed in as its user.
func signedIn(t *testing.T, s *server) (testdb.Landlord, *browser) {
	t.Helper()
	l := s.env.NewLandlord(t)
	b := s.browser(t)
	wantRedirect(t, b.login(l.Phone, l.Password), "/")
	return l, b
}

// adminIn signs a new browser in as the Admin: POST /login → /, and / → /admin (FR-9).
func adminIn(t *testing.T, s *server, a testdb.Admin) *browser {
	t.Helper()
	b := s.browser(t)
	wantRedirect(t, b.login(a.Phone, a.Password), "/")
	wantRedirect(t, b.get("/"), "/admin")
	return b
}

var requestIDField = regexp.MustCompile(`name="request_id"\s+value="([^"]+)"`)

// requestID GETs an Admin form page and returns its fresh request_id (DEC-13).
func (b *browser) requestID(path string) string {
	b.t.Helper()
	r := b.get(path)
	wantStatus(b.t, r, http.StatusOK)
	m := requestIDField.FindStringSubmatch(r.body)
	if m == nil {
		b.t.Fatalf("GET %s: no request_id field", path)
	}
	return m[1]
}

// confirm GETs the confirmation page for action on landlord id and POSTs it with the Admin password.
func (b *browser) confirm(id, action, adminPassword string) resp {
	b.t.Helper()
	path := "/admin/landlords/" + id + "/" + action
	return b.post(path, url.Values{"admin_password": {adminPassword}, "request_id": {b.requestID(path)}})
}

// createLandlord submits the create form and returns the response.
func (b *browser) createLandlord(name, phone, adminPassword string) resp {
	b.t.Helper()
	rid := b.requestID("/admin/landlords/new")
	return b.post("/admin/landlords", url.Values{"name": {name}, "phone": {phone}, "admin_password": {adminPassword}, "request_id": {rid}})
}

// The result page carries the generated password in data-new-password (C-01-012), so tests can sign in with it.
var newPasswordAttr = regexp.MustCompile(`data-new-password="([^"]+)"`)

func newPassword(t *testing.T, r resp) string {
	t.Helper()
	m := newPasswordAttr.FindStringSubmatch(r.body)
	if m == nil {
		t.Fatalf("%s %s: no generated password on the result page", r.Request.Method, r.Request.URL.Path)
	}
	return m[1]
}

func hasNewPassword(r resp) bool { return newPasswordAttr.MatchString(r.body) }

// tokenHash is how the server stores a session: SHA-256 of the cookie's 32 bytes, base64url without padding (C-01-006).
func tokenHash(t *testing.T, c *http.Cookie) []byte {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil || len(raw) != 32 {
		t.Fatalf("session cookie is not 32 bytes of base64url: %d bytes, %v", len(raw), err)
	}
	h := sha256.Sum256(raw)
	return h[:]
}

// idle moves one Admin session back by d, as if d passed with no activity. Admin session time is the database's (PLAN-01 §1).
func (b *browser) idle(d time.Duration) {
	b.t.Helper()
	c := b.session()
	if c == nil {
		b.t.Fatal("no session cookie")
	}
	tag, err := b.s.env.Super.Exec(b.t.Context(), `UPDATE admin_sessions SET created_at = created_at - $2::interval,
		last_seen_at = last_seen_at - $2::interval, expires_at = expires_at - $2::interval WHERE token_hash = $1`,
		tokenHash(b.t, c), d.String())
	if err != nil || tag.RowsAffected() != 1 {
		b.t.Fatalf("age the Admin session: %d rows, %v", tag.RowsAffected(), err)
	}
}

// account is what an Admin action may change about a user, for "nothing changed" checks.
func account(t *testing.T, env *testdb.Env, userID string) string {
	t.Helper()
	var hash string
	var disabled *time.Time
	var epoch, sessions int64
	err := env.Super.QueryRow(t.Context(), `SELECT password_hash, disabled_at, auth_epoch,
		(SELECT count(*) FROM sessions WHERE user_id = u.id) FROM users u WHERE id = $1`, userID).Scan(&hash, &disabled, &epoch, &sessions)
	if err != nil {
		t.Fatalf("read account: %v", err)
	}
	return fmt.Sprintf("%s|%v|%d|%d", hash, disabled, epoch, sessions)
}

// audit is one account_audit row (SPEC-01 §3).
type audit struct {
	Actor, Channel, Action, Target, Outcome, Reason, RequestID string
}

// audits returns the entries for a target landlord or request_id, oldest first. Empty strings stand for NULL.
func audits(t *testing.T, env *testdb.Env, where string, arg any) []audit {
	t.Helper()
	rows, _ := env.Super.Query(t.Context(), `SELECT coalesce(actor_user_id::text, ''), channel, action,
		coalesce(target_landlord_id::text, ''), outcome, reason, coalesce(request_id::text, '')
		FROM account_audit WHERE `+where+` ORDER BY at, id`, arg)
	got, err := pgx.CollectRows(rows, pgx.RowToStructByPos[audit])
	if err != nil {
		t.Fatalf("read account_audit: %v", err)
	}
	return got
}
