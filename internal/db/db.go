// Package db runs transactions as a landlord and applies the migrations.
package db

import (
	"context"
	"embed"
	"io/fs"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Migrate applies the pending migrations. pool must be connected as the owner role.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	sub, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return err
	}
	sqlDB := stdlib.OpenDBFromPool(pool) // closing it leaves the pool open
	p, err := goose.NewProvider(goose.DialectPostgres, sqlDB, sub)
	if err != nil {
		sqlDB.Close()
		return err
	}
	defer p.Close()
	_, err = p.Up(ctx)
	return err
}

// InTx runs fn in a transaction with app.landlord_id and app.user_id set for that transaction only (set_config(..., true)),
// so a pooled connection never carries them into the next transaction. An empty id sets none.
func InTx(ctx context.Context, pool *pgxpool.Pool, landlordID, userID string, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT set_config('app.landlord_id', $1, true), set_config('app.user_id', $2, true)`,
			landlordID, userID); err != nil {
			return err
		}
		return fn(tx)
	})
}

// InLandlordTx runs fn in a transaction whose landlord is landlordID, for that transaction only.
func InLandlordTx(ctx context.Context, pool *pgxpool.Pool, landlordID string, fn func(pgx.Tx) error) error {
	return InTx(ctx, pool, landlordID, "", fn)
}
