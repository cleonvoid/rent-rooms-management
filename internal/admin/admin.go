// Package admin holds the owner-only operations behind cmd/admin.
package admin

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/cleonvoid/rent-rooms-management/internal/db"
)

var errNotImplemented = errors.New("not implemented")

// Migrate applies the database migrations. Runs as the owner role.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	return db.Migrate(ctx, pool)
}

// CreateLandlord creates a landlord with its first user and returns the generated password.
func CreateLandlord(ctx context.Context, pool *pgxpool.Pool, name, phone string) (password string, err error) {
	return "", errNotImplemented
}

// ResetPassword sets a new generated password for any user, the Admin included, ends the user's sessions and clears the
// number's wait.
// loginKey is the server's LOGIN_KEY, which keys the wait.
func ResetPassword(ctx context.Context, pool *pgxpool.Pool, loginKey []byte, phone string) (password string, err error) {
	return "", errNotImplemented
}

// CreateAdmin creates the one Admin user and returns the generated password. It is refused when an Admin exists (FR-13).
func CreateAdmin(ctx context.Context, pool *pgxpool.Pool, phone string) (password string, err error) {
	return "", errNotImplemented
}
