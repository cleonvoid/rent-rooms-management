// Package web serves the landlord pages.
package web

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Config is everything the web app needs. The landlord always comes from the session, never from here.
type Config struct {
	DB           *pgxpool.Pool    // connected as the app role
	LoginKey     []byte           // HMAC key for login_attempts digests
	TrustedProxy string           // IP of the reverse proxy whose X-Forwarded-For is used; empty trusts none
	Now          func() time.Time // clock; time.Now in production
	Logger       *slog.Logger
	// PasswordChecked runs after every password check, whatever its result, and before a session is stored.
	// Tests use it to count checks and to force a race; nil in production.
	PasswordChecked func()
	// LandlordTx runs inside every request transaction, after its landlord is set ("" for none), with that transaction.
	// Tests use it to query what an Admin request can see (AC-13); nil in production.
	LandlordTx func(tx pgx.Tx, landlordID string)
}

// New returns the app's handler.
func New(cfg Config) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "not implemented", http.StatusNotImplemented)
	})
}
