// Package testdb connects tests to the real test database.
package testdb

import (
	"cmp"
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/cleonvoid/rent-rooms-management/internal/admin"
)

// Env holds one pool per role. Super bypasses RLS: tests use it only to inspect, never to act as the app.
type Env struct {
	Owner, App, Super *pgxpool.Pool
	AppURL            string
}

var open = sync.OnceValues(func() (*Env, error) {
	ctx := context.Background()
	url := func(env, user, pass string) string {
		return cmp.Or(os.Getenv(env), fmt.Sprintf("postgres://%s:%s@localhost:5432/rentrooms_test?sslmode=disable", user, pass))
	}
	e := &Env{AppURL: url("RR_TEST_APP_URL", "app", "app_dev")}
	var err error
	if e.Owner, err = pgxpool.New(ctx, url("RR_TEST_OWNER_URL", "owner", "owner_dev")); err != nil {
		return nil, err
	}
	if e.App, err = pgxpool.New(ctx, e.AppURL); err != nil {
		return nil, err
	}
	if e.Super, err = pgxpool.New(ctx, url("RR_TEST_SUPER_URL", "postgres", "postgres_dev")); err != nil {
		return nil, err
	}
	if err := e.Owner.Ping(ctx); err != nil {
		return nil, fmt.Errorf("test database not reachable (docker compose up -d db): %w", err)
	}
	return e, admin.Migrate(ctx, e.Owner)
})

// Open returns the shared test environment, migrated once per test binary.
func Open(t testing.TB) *Env {
	t.Helper()
	e, err := open()
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	return e
}

// LoginKey is the test servers' LOGIN_KEY.
var LoginKey = []byte("test-login-key-32-bytes-long!!!!")

// Phone returns a random, valid Vietnamese mobile number, so tests never share one.
func Phone() string { return fmt.Sprintf("09%08d", rand.IntN(100_000_000)) }

// Landlord is an invented landlord with one user.
type Landlord struct {
	ID, UserID, Name, Phone, Password string
}

// NewLandlord creates an invented landlord through the owner command's code.
func (e *Env) NewLandlord(t testing.TB) Landlord {
	t.Helper()
	l := Landlord{Name: fmt.Sprintf("Nhà trọ Thử %06d", rand.IntN(1_000_000)), Phone: Phone()}
	var err error
	if l.Password, err = admin.CreateLandlord(t.Context(), e.Owner, l.Name, l.Phone); err != nil {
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
