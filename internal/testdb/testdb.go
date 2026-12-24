// Package testdb connects tests to the real test database.
package testdb

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/cleonvoid/rent-rooms-management/internal/admin"
)

// Env holds one pool per role. Super bypasses RLS: tests use it only to set up and inspect, never to act as the app.
type Env struct {
	Owner, App, Super *pgxpool.Pool
	AppURL            string
}

// dbURL is the connection string for user on database name; the RR_TEST_*_URL variables override the shared database's.
func dbURL(name, env, user, pass string) string {
	u, err := url.Parse(cmp.Or(os.Getenv(env), fmt.Sprintf("postgres://%s:%s@localhost:5432/rentrooms_test?sslmode=disable", user, pass)))
	if err != nil {
		panic(err)
	}
	u.Path = "/" + name
	q := u.Query() // pgx lets these override the path; Solo must never empty another database
	q.Del("dbname")
	q.Del("database")
	u.RawQuery = q.Encode()
	return u.String()
}

func openEnv(name string, migrate bool) (*Env, error) {
	ctx := context.Background()
	e := &Env{AppURL: dbURL(name, "RR_TEST_APP_URL", "app", "app_dev")}
	var err error
	if e.Owner, err = pgxpool.New(ctx, dbURL(name, "RR_TEST_OWNER_URL", "owner", "owner_dev")); err != nil {
		return nil, err
	}
	if e.App, err = pgxpool.New(ctx, e.AppURL); err != nil {
		return nil, err
	}
	if e.Super, err = pgxpool.New(ctx, dbURL(name, "RR_TEST_SUPER_URL", "postgres", "postgres_dev")); err != nil {
		return nil, err
	}
	for _, p := range []*pgxpool.Pool{e.Owner, e.App, e.Super} {
		var got string
		if err := p.QueryRow(ctx, `SELECT current_database()`).Scan(&got); err != nil {
			return nil, fmt.Errorf("database %s not reachable (docker compose up -d db; roles.sh creates it): %w", name, err)
		}
		if got != name {
			return nil, fmt.Errorf("connected to database %q, want %q", got, name)
		}
	}
	if !migrate {
		return e, nil
	}
	return e, admin.Migrate(ctx, e.Owner)
}

var (
	open     = sync.OnceValues(func() (*Env, error) { return openEnv("rentrooms_test", true) })
	openSolo = sync.OnceValues(func() (*Env, error) { return openEnv("rentrooms_test_solo", true) })
	soloMu   sync.Mutex
)

// Open returns the shared test environment, migrated once per test binary.
func Open(t testing.TB) *Env {
	t.Helper()
	e, err := open()
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	return e
}

// Solo returns the solo test database, empty of accounts, for this test alone (PLAN-01 §1): tests that need no Admin, change
// the Admin, or send a wrong Admin password. It holds a lock until the test ends, so solo tests never overlap.
func Solo(t testing.TB) *Env {
	t.Helper()
	e, err := openSolo()
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	soloMu.Lock()
	t.Cleanup(soloMu.Unlock)
	// The superuser bypasses RLS; this database holds nothing but test data. Check the database on the same connection first.
	err = pgx.BeginFunc(t.Context(), e.Super, func(tx pgx.Tx) error {
		var db string
		if err := tx.QueryRow(t.Context(), `SELECT current_database()`).Scan(&db); err != nil {
			return err
		}
		if db != "rentrooms_test_solo" {
			return fmt.Errorf("refusing to empty database %q", db)
		}
		_, err := tx.Exec(t.Context(), `TRUNCATE landlords, users, memberships, sessions, admin_sessions, login_attempts, login_waits CASCADE`)
		return err
	})
	if err != nil {
		t.Fatalf("blocked: empty the solo database: %v", err)
	}
	return e
}

// Throwaway creates an empty database of its own for this test, owned by owner with CONNECT for owner and app as roles.sh
// grants, and not migrated: migration tests move it up and down with db.MigrateTo. It is dropped when the test ends.
func Throwaway(t testing.TB) *Env {
	t.Helper()
	shared := Open(t)
	name := fmt.Sprintf("rentrooms_test_tmp_%08x", rand.Uint32())
	ident := pgx.Identifier{name}.Sanitize()
	for _, sql := range []string{`CREATE DATABASE ` + ident + ` OWNER owner`, `REVOKE ALL ON DATABASE ` + ident + ` FROM PUBLIC`,
		`GRANT CONNECT ON DATABASE ` + ident + ` TO owner, app`} {
		if _, err := shared.Super.Exec(t.Context(), sql); err != nil {
			t.Fatalf("blocked: throwaway database: %s: %v", sql, err)
		}
	}
	e, err := openEnv(name, false)
	t.Cleanup(func() {
		if e != nil {
			e.Owner.Close()
			e.App.Close()
			e.Super.Close()
		}
		if _, err := shared.Super.Exec(context.Background(), `DROP DATABASE IF EXISTS `+ident+` WITH (FORCE)`); err != nil {
			t.Errorf("drop throwaway database %s: %v", name, err)
		}
	})
	if err != nil {
		t.Fatalf("blocked: throwaway database: %v", err)
	}
	return e
}

// LoginKey is the test servers' LOGIN_KEY.
var LoginKey = []byte("test-login-key-32-bytes-long!!!!")

// IDKey is the test servers' ID_KEY (SPEC-04 DEC-1). Never used outside tests.
const IDKey = "74657374206964206b6579206f6e6c79203332206279746573206c6f6e672121"

// Phone returns a random, valid Vietnamese mobile number, so tests never share one.
func Phone() string { return fmt.Sprintf("09%08d", rand.IntN(100_000_000)) }

// Landlord is an invented landlord with one user.
type Landlord struct {
	ID, UserID, Name, Phone, Password string
}

// NewLandlord creates an invented landlord through the owner command's code.
func (e *Env) NewLandlord(t testing.TB) Landlord {
	t.Helper()
	l := Landlord{Name: fmt.Sprintf("Nhà trọ Thử %06d", rand.IntN(1_000_000))}
	var err error
	// Phones are random and the test database keeps old users, so a collision is retried with a new number.
	for range 5 {
		l.Phone = Phone()
		if l.Password, err = admin.CreateLandlord(t.Context(), e.Owner, l.Name, l.Phone); !errors.Is(err, admin.Refused{Reason: "phone_exists"}) {
			break
		}
	}
	if err != nil {
		t.Fatalf("blocked: create landlord: %v", err)
	}
	err = e.Owner.QueryRow(t.Context(),
		`SELECT u.id::text, m.landlord_id::text FROM users u JOIN memberships m ON m.user_id = u.id WHERE u.phone = $1`,
		l.Phone).Scan(&l.UserID, &l.ID)
	if err != nil {
		t.Fatalf("find landlord: %v", err)
	}
	return l
}

// Admin is the one Admin user of a test database (DEC-10).
type Admin struct {
	UserID, Phone, Password string
}

var sharedAdmin = sync.OnceValues(func() (Admin, error) {
	ctx := context.Background()
	e, err := open()
	if err != nil {
		return Admin{}, err
	}
	var a Admin
	err = e.Owner.QueryRow(ctx, `SELECT phone FROM users WHERE is_admin`).Scan(&a.Phone)
	switch {
	case err == nil: // left by an earlier run: give it a known password, which also clears its wait and sessions
		a.Password, err = admin.ResetPassword(ctx, e.Owner, LoginKey, a.Phone)
	case errors.Is(err, pgx.ErrNoRows):
		a.Phone = Phone()
		a.Password, err = admin.CreateAdmin(ctx, e.Owner, a.Phone)
	}
	if err != nil {
		return Admin{}, err
	}
	return a, e.Owner.QueryRow(ctx, `SELECT id::text FROM users WHERE phone = $1`, a.Phone).Scan(&a.UserID)
})

// SharedAdmin returns the shared database's Admin with a known password. Tests that use it never disable, reset or throttle it.
func (e *Env) SharedAdmin(t testing.TB) Admin {
	t.Helper()
	if s, _ := open(); e != s {
		t.Fatal("SharedAdmin is for the shared database; use NewAdmin in the solo database")
	}
	a, err := sharedAdmin()
	if err != nil {
		t.Fatalf("blocked: shared Admin: %v", err)
	}
	return a
}

// NewAdmin creates the Admin through the owner command's code. Only in the solo database, which Solo leaves without one.
func (e *Env) NewAdmin(t testing.TB) Admin {
	t.Helper()
	a := Admin{Phone: Phone()}
	var err error
	if a.Password, err = admin.CreateAdmin(t.Context(), e.Owner, a.Phone); err != nil {
		t.Fatalf("blocked: create Admin: %v", err)
	}
	if err := e.Owner.QueryRow(t.Context(), `SELECT id::text FROM users WHERE phone = $1`, a.Phone).Scan(&a.UserID); err != nil {
		t.Fatalf("find Admin: %v", err)
	}
	return a
}

// AssertOtherLandlord404 is FR-6's one-call check: landlord A's client c sends req, which names landlord B's row; the answer
// must be 404 and B's data, as read by snapshot before and after, unchanged. It reports with t.Errorf only.
func AssertOtherLandlord404(t testing.TB, c *http.Client, req *http.Request, snapshot func() string) {
	t.Helper()
	before := snapshot()
	r, err := c.Do(req)
	if err != nil {
		t.Errorf("%s %s: %v", req.Method, req.URL.Path, err)
		return
	}
	r.Body.Close()
	if r.StatusCode != http.StatusNotFound {
		t.Errorf("%s %s as another landlord: status %d, want 404", req.Method, req.URL.Path, r.StatusCode)
	}
	if after := snapshot(); after != before {
		t.Errorf("%s %s as another landlord changed the other landlord's data", req.Method, req.URL.Path)
	}
}
