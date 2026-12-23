package billing

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// LoadCounts returns a contract's dated occupant and vehicle counts, oldest first, for PerPersonLine and PerVehicleLine (SPEC-04 FR-8).
func LoadCounts(ctx context.Context, tx pgx.Tx, contractID string) (people, vehicles []Count, err error) {
	return nil, nil, ErrNotImplemented
}

// LoadRoom returns the EVN facts of a contract for a period: the row in force on its last day, with DeclaredPeopleChanged when
// declared people differ within the period (SPEC-04 FR-9, Q-8). LeaseStart is the move-in date.
func LoadRoom(ctx context.Context, tx pgx.Tx, contractID string, p Period) (Room, error) {
	return Room{}, ErrNotImplemented
}
