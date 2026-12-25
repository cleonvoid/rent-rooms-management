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
	return withProvider(ctx, pool, func(p *goose.Provider) error {
		_, err := p.Up(ctx)
		return err
	})
}

// MigrateTo migrates up or down to version, for migration tests on a throwaway database. pool must be connected as owner.
func MigrateTo(ctx context.Context, pool *pgxpool.Pool, version int64) error {
	return withProvider(ctx, pool, func(p *goose.Provider) error {
		current, err := p.GetDBVersion(ctx)
		if err != nil {
			return err
		}
		if current < version {
			_, err = p.UpTo(ctx, version)
		} else if current > version {
			_, err = p.DownTo(ctx, version)
		}
		return err
	})
}

func withProvider(ctx context.Context, pool *pgxpool.Pool, fn func(*goose.Provider) error) error {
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
	return fn(p)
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

// InReadTx runs fn in one read-only REPEATABLE READ transaction with no landlord or user set, so everything fn reads is one
// snapshot (SPEC-09: the public bill page resolves its token, then reads the bill, as one consistent view).
func InReadTx(ctx context.Context, pool *pgxpool.Pool, fn func(pgx.Tx) error) error {
	return pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT set_config('app.landlord_id', '', true), set_config('app.user_id', '', true)`); err != nil {
			return err
		}
		return fn(tx)
	})
}
