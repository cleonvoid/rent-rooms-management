package db

import (
	"errors"
	"regexp"

	"github.com/jackc/pgx/v5/pgconn"
)

// ErrCode is the PostgreSQL error code in err, or "".
func ErrCode(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}

var uuidRE = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// IsUUID reports whether s is an id as the app writes it: lower case, with dashes.
func IsUUID(s string) bool { return uuidRE.MatchString(s) }
