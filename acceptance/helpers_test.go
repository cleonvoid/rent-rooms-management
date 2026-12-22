// Package acceptance holds SPEC-01's acceptance tests. They run the real handler over TLS against real PostgreSQL.
package acceptance

import (
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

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
	noProxy bool          // don't trust 127.0.0.1 as the proxy: the client address is the real loopback address
	pool    *pgxpool.Pool // instead of the test app pool
	hook    func()        // web.Config.PasswordChecked
	clock   *clock        // share a clock with another server
}

type server struct {
	*httptest.Server
	env   *testdb.Env
	clock *clock
	logs  *syncBuffer
}

func newServer(t *testing.T, o opts) *server {
	t.Helper()
	env := testdb.Open(t)
	s := &server{env: env, logs: &syncBuffer{}, clock: o.clock}
	if s.clock == nil {
		s.clock = &clock{t: time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(rand.IntN(24*365*10)) * time.Hour)}
	}
	cfg := web.Config{
		DB:              env.App,
		LoginKey:        testdb.LoginKey,
		TrustedProxy:    "127.0.0.1",
		Now:             s.clock.Now,
		Logger:          slog.New(slog.NewTextHandler(s.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		PasswordChecked: o.hook,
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
