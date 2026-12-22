// Package db runs transactions as a landlord.
package db

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// InLandlordTx runs fn in a transaction whose landlord is landlordID, for that transaction only.
func InLandlordTx(ctx context.Context, pool *pgxpool.Pool, landlordID string, fn func(pgx.Tx) error) error {
	return errors.New("not implemented")
}
