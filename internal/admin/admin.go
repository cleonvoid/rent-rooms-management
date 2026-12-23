// Package admin holds the owner-only operations behind cmd/admin. Every change goes through the inner account functions
// (SPEC-01 DEC-9), which check status, write the audit entry with channel cli and refuse without raising.
package admin

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/cleonvoid/rent-rooms-management/internal/auth"
	"github.com/cleonvoid/rent-rooms-management/internal/db"
)

// Migrate applies the database migrations. Runs as the owner role.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	return db.Migrate(ctx, pool)
}

// Refused is a change the account functions refused; Reason is their fixed code, never personal data.
type Refused struct{ Reason string }

func (r Refused) Error() string { return "refused: " + r.Reason }

// CreateLandlord creates a landlord with its first user and returns the generated password.
func CreateLandlord(ctx context.Context, pool *pgxpool.Pool, name, phone string) (password string, err error) {
	p, err := phoneOrRefuse(ctx, pool, "create_landlord", phone)
	if err != nil {
		return "", err
	}
	return withNewPassword(ctx, pool, `SELECT account_create_landlord($1, $3, $4, $2)`, strings.TrimSpace(name), p)
}

// ResetPassword sets a new generated password for any user, the Admin included, ends the user's sessions and clears the
// number's wait.
// loginKey is the server's LOGIN_KEY, which keys the wait.
func ResetPassword(ctx context.Context, pool *pgxpool.Pool, loginKey []byte, phone string) (password string, err error) {
	if len(loginKey) < 32 { // a wrong key would leave the number's wait in place (DEC-4)
		return "", errors.New("LOGIN_KEY must be the server's key, at least 32 bytes")
	}
	p, err := phoneOrRefuse(ctx, pool, "reset_password", phone)
	if err != nil {
		return "", err
	}
	return withNewPassword(ctx, pool, `SELECT account_reset_password($1, $3, $2, $4)`, p, auth.Key(loginKey, p))
}

// CreateAdmin creates the one Admin user and returns the generated password. It is refused when an Admin exists (FR-13).
func CreateAdmin(ctx context.Context, pool *pgxpool.Pool, phone string) (password string, err error) {
	p, err := phoneOrRefuse(ctx, pool, "create_admin", phone)
	if err != nil {
		return "", err
	}
	return withNewPassword(ctx, pool, `SELECT account_create_admin($1, $3, $2)`, p)
}

// phoneOrRefuse normalizes phone; a number that isn't one is refused and audited like the functions' own refusals (FR-12).
func phoneOrRefuse(ctx context.Context, pool *pgxpool.Pool, action, phone string) (string, error) {
	p, err := auth.NormalizePhone(phone)
	if errors.Is(err, auth.ErrPhone) {
		if _, err := pool.Exec(ctx, `SELECT account_record_cli_refusal($1, NULL, 'refused', 'bad_phone')`, action); err != nil {
			return "", fmt.Errorf("audit the refusal: %w", err)
		}
		return "", Refused{"bad_phone"}
	}
	return p, err
}

// withNewPassword runs one inner function with a fresh request_id ($1) and a new passphrase's hash ($2), each call in its own
// transaction. The passphrase is returned only after that transaction commits with 'ok'; a refusal is already audited.
func withNewPassword(ctx context.Context, pool *pgxpool.Pool, sql string, args ...any) (string, error) {
	pw := auth.Passphrase()
	var result string
	if err := pool.QueryRow(ctx, sql, append([]any{uuid.New().String(), auth.Hash(pw)}, args...)...).Scan(&result); err != nil {
		return "", err
	}
	if result != "ok" {
		return "", Refused{result}
	}
	return pw, nil
}
