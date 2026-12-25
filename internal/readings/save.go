package readings

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/cleonvoid/rent-rooms-management/internal/billing"
	"github.com/cleonvoid/rent-rooms-management/internal/db"
)

// Reasons given with ReadOnlyCell and LockedCell.
const (
	ReasonCancelled = "cancelled"
	ReasonSettled   = "settled"
	ReasonMovedOut  = "moved_out"
	ReasonBilled    = "billed"
)

const maxReading = 100_000_000

// Save applies an edit in tx (SPEC-05 §3 A save). Any outcome but Saved, and any error, rolls back a savepoint taken at its
// start, so a refused save leaves no meter, row or log entry. NotFound and InvalidInput come back as *Error.
func Save(ctx context.Context, tx pgx.Tx, e Edit) (Result, error) {
	for _, f := range []struct {
		name string
		v    *int64
	}{{"value", e.Value}, {"start", e.Start}, {"old_final", e.OldFinal}, {"new_start", e.NewStart}, {"accept", e.Accept}} {
		if f.v != nil && (*f.v < 0 || *f.v > maxReading) {
			return Result{}, &Error{Reason: InvalidInput, Field: f.name}
		}
	}
	if e.Version < 0 {
		return Result{}, &Error{Reason: InvalidInput, Field: "version"}
	}
	if !db.IsUUID(e.EditID) {
		return Result{}, &Error{Reason: InvalidInput, Field: "edit_id"}
	}
	first, ok, err := firstPeriod(ctx, tx)
	if err != nil {
		return Result{}, err
	}
	last := monthOf(e.Today.In(billing.VN)) // FR-2: no month after the later of the current month and the first period
	if !ok || !db.IsUUID(e.ContractID) || !isMonth(e.Month) || (e.Month.After(last) && e.Month.After(first)) ||
		(e.Kind != "electricity" && e.Kind != "water") {
		return Result{}, &Error{Reason: NotFound}
	}
	sp, err := tx.Begin(ctx)
	if err != nil {
		return Result{}, err
	}
	res, err := save(ctx, sp, first, e)
	if err != nil || res.Status != Saved {
		if rbErr := sp.Rollback(ctx); err == nil {
			err = rbErr
		}
	} else {
		err = sp.Commit(ctx)
	}
	if err != nil {
		return Result{}, err
	}
	c, err := loadContract(ctx, tx, e.ContractID)
	if err != nil {
		return Result{}, err
	}
	res.Cell, err = newCalc(ctx, tx, first).cell(c, e.Kind, e.Month)
	return res, err
}

// save does the work inside the savepoint; the caller rolls it back unless the status is Saved.
func save(ctx context.Context, tx pgx.Tx, first time.Time, e Edit) (Result, error) {
	// Lock first (cancel, settle and delete take it FOR UPDATE), then read in a new statement so the snapshot sees what they did.
	if _, err := tx.Exec(ctx, `SELECT 1 FROM contracts WHERE id = $1 FOR SHARE`, e.ContractID); err != nil {
		return Result{}, err
	}
	c, err := loadContract(ctx, tx, e.ContractID)
	if err != nil {
		return Result{}, err
	}
	k := newCalc(ctx, tx, first)
	if !hasDay(c, e.Month) || e.Month.Before(k.firstApp(c)) {
		return Result{}, &Error{Reason: NotFound}
	}
	if on, err := k.metered(c.roomID, e.Kind, e.Month); err != nil || !on {
		if err == nil {
			err = &Error{Reason: NotFound}
		}
		return Result{}, err
	}
	switch {
	case c.cancelled:
		return Result{Status: ReadOnlyCell, Reason: ReasonCancelled}, nil
	case c.settled:
		return Result{Status: ReadOnlyCell, Reason: ReasonSettled}, nil
	case c.movedOut:
		return Result{Status: ReadOnlyCell, Reason: ReasonMovedOut}, nil
	}
	needsStart, err := k.needsStart(c, e.Kind, e.Month)
	if err != nil {
		return Result{}, err
	}

	var meter string
	if err := tx.QueryRow(ctx, `INSERT INTO meters (landlord_id, building_id, room_id, kind)
		VALUES (nullif(current_setting('app.landlord_id', true), '')::uuid, $1, $2, $3)
		ON CONFLICT (landlord_id, room_id, kind) DO SELECT RETURNING id::text`, c.buildingID, c.roomID, e.Kind).Scan(&meter); err != nil {
		return Result{}, err
	}
	// The monthly row is the cell's version holder; its lock serializes saves of the cell. A first save inserts it with the
	// edit's values, a later one gets the existing row (PG 19 ON CONFLICT DO SELECT; old.id is NULL only on insert).
	month, today := e.Month.Format(time.DateOnly), billing.FromDB(e.Today.In(billing.VN)).Format(time.DateOnly)
	var (
		inserted                            bool
		monthlyID, editID                   string
		version                             int
		value, oldFinal, newStart, accepted *int64
	)
	if err := tx.QueryRow(ctx, `INSERT INTO readings (landlord_id, room_id, contract_id, meter_id, type, period, value, read_on,
			version, edit_id, old_final, new_start, accepted_usage)
		VALUES (nullif(current_setting('app.landlord_id', true), '')::uuid, $1, $2, $3, 'monthly', $4::date, $5, $6::date, 1, $7::uuid, $8, $9, $10)
		ON CONFLICT (landlord_id, contract_id, meter_id, period, type) DO SELECT FOR UPDATE
		RETURNING old.id IS NULL, id::text, version, edit_id::text, value, old_final, new_start, accepted_usage`,
		c.roomID, c.id, meter, month, e.Value, today, e.EditID, e.OldFinal, e.NewStart, e.Accept).
		Scan(&inserted, &monthlyID, &version, &editID, &value, &oldFinal, &newStart, &accepted); err != nil {
		return Result{}, err
	}
	var startID *string
	var startValue *int64
	if err := tx.QueryRow(ctx, `SELECT id::text, value FROM readings WHERE contract_id = $1 AND meter_id = $2 AND type = 'start' AND period = $3::date
		FOR UPDATE`, c.id, meter, month).Scan(&startID, &startValue); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Result{}, err
	}
	var locked bool
	if err := tx.QueryRow(ctx, `SELECT reading_locked($1::uuid) OR coalesce(reading_locked($2::uuid), false)`, monthlyID, startID).Scan(&locked); err != nil {
		return Result{}, err
	}
	if locked {
		return Result{Status: LockedCell, Reason: ReasonBilled}, nil
	}

	writeStart := needsStart && e.Start != nil && !eq(startValue, e.Start)
	switch {
	case inserted && e.Version != 0:
		return Result{Status: Stale}, nil
	case inserted:
	case version != e.Version:
		// A repeat of the edit that made this version, with the same values, is a retry after a lost response.
		if editID == e.EditID && !writeStart && eq(value, e.Value) && eq(oldFinal, e.OldFinal) && eq(newStart, e.NewStart) && eq(accepted, e.Accept) {
			return Result{Status: Saved}, nil
		}
		return Result{Status: Stale}, nil
	default:
		if _, err := tx.Exec(ctx, `UPDATE readings SET value = $2, old_final = $3, new_start = $4, accepted_usage = $5,
			version = version + 1, edit_id = $6::uuid, read_on = $7::date WHERE id = $1`,
			monthlyID, e.Value, e.OldFinal, e.NewStart, e.Accept, e.EditID, today); err != nil {
			return Result{}, err
		}
	}
	if writeStart {
		if startID == nil {
			readOn := e.Month
			if c.start.After(readOn) {
				readOn = c.start // the move-in day in the contract's first month
			}
			_, err = tx.Exec(ctx, `INSERT INTO readings (landlord_id, room_id, contract_id, meter_id, type, period, value, read_on)
				VALUES (nullif(current_setting('app.landlord_id', true), '')::uuid, $1, $2, $3, 'start', $4::date, $5, $6::date)`,
				c.roomID, c.id, meter, month, e.Start, readOn.Format(time.DateOnly))
		} else {
			_, err = tx.Exec(ctx, `UPDATE readings SET value = $2 WHERE id = $1`, *startID, e.Start)
		}
		if err != nil {
			return Result{}, err
		}
	}
	if e.Accept != nil {
		cell, err := newCalc(ctx, tx, first).cell(c, e.Kind, e.Month)
		if err != nil {
			return Result{}, err
		}
		if cell.Usage == nil || *cell.Usage != *e.Accept {
			return Result{}, &Error{Reason: InvalidInput, Field: "accept"}
		}
	}
	return Result{Status: Saved}, nil
}

func eq(a, b *int64) bool { return (a == nil && b == nil) || (a != nil && b != nil && *a == *b) }
