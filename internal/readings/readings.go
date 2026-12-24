// Package readings is row 5's monthly readings (SPEC-05): which contracts and meter kinds a month asks for, the months a
// landlord may open, the usage row 6 bills, and the save of one cell. Every function runs in the caller's transaction, as app
// with the landlord set (db.InTx).
package readings

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// ErrNotImplemented is returned by the skeleton (C-05-001) until C-05-004 and C-05-005 build the functions.
var ErrNotImplemented = errors.New("readings: not implemented")

// Problem is why a cell can't be billed yet (FR-13). Cell.Warnings uses the same names.
type Problem string

const (
	NotMetered            Problem = "not_metered"            // the kind's rule in force for the room that month isn't metered
	ReadOnly              Problem = "read_only"              // the contract is cancelled or settled on paper (FR-11)
	Missing               Problem = "missing"                // no new reading for the month
	StartMissing          Problem = "start_missing"          // the cell needs a start reading and has none (FR-6)
	PreviousMissing       Problem = "previous_missing"       // last month's new reading is missing (FR-4)
	BelowPrevious         Problem = "below_previous"         // new below previous without a replacement, or a replacement end below its start (FR-5, FR-7)
	ReplacementIncomplete Problem = "replacement_incomplete" // one of old final and new start is empty (FR-7)
	HighUnaccepted        Problem = "high_unaccepted"        // more than twice last month's usage, not accepted (FR-5)
)

// Error is a refusal: Reason NotFound (the HTTP layer answers 404) or InvalidInput with the Field (422).
type Error struct {
	Reason string
	Field  string
}

func (e *Error) Error() string {
	if e.Field != "" {
		return "readings: " + e.Reason + ": " + e.Field
	}
	return "readings: " + e.Reason
}

const (
	NotFound     = "not_found"
	InvalidInput = "invalid_input"
)

// Values are a cell's stored numbers; nil is empty. Start is the start reading of the cell's month, when it has one.
type Values struct {
	Value, Start, OldFinal, NewStart, AcceptedUsage *int64
}

// Cell is one meter kind of one contract in a month (FR-1, FR-3, FR-4, FR-5).
type Cell struct {
	Kind string // "electricity" or "water"
	Values
	Version       int    // 0 = never saved
	EditID        string // the edit that made Version
	NeedsStart    bool   // the month is the contract's first app month, or the kind wasn't metered the month before (FR-4)
	Previous      *int64 // the start of the month, last month's new reading, or the latest earlier one of the stretch (FR-4)
	PreviousMonth time.Time
	Usage         *int64    // nil while it can't be calculated
	Warnings      []Problem // what stops a bill, in FR-13's names
	Missing       bool      // the new reading is empty and the cell can still be saved
}

// Row is one contract in a month's list.
type Row struct {
	ContractID, BuildingID, BuildingName, RoomID, RoomName string
	Representative                                         string  // on the last day the contract covers in the month
	ReadOnly                                               Problem // "" or ReadOnly
	Cells                                                  []Cell  // electricity first, then water
}

// List gives the month's rows (FR-1), grouped by building, rows with a missing value first, then by room name. A month
// before the first period is NotFound; the caller checks the end of the range with Months.
func List(ctx context.Context, tx pgx.Tx, month time.Time) ([]Row, error) {
	return nil, ErrNotImplemented
}

// Range is the months a landlord may open on a day (FR-2): First is the first period, Last the later of the current month
// and First, Open the earliest with a missing value in a cell that can still be saved, else Last.
type Range struct {
	First, Last, Open time.Time
}

// Months gives the range for today, a date in Asia/Ho_Chi_Minh; ok is false before setup.
func Months(ctx context.Context, tx pgx.Tx, today time.Time) (r Range, ok bool, err error) {
	return Range{}, false, ErrNotImplemented
}

// Bill is what row 6 bills for a contract, kind and month (FR-13): the numbers, and the usage or the Problem that stops it.
type Bill struct {
	Previous, New, OldFinal, NewStart *int64
	Usage                             int64
	Problem                           Problem // "" when the usage can be billed
}

// Usage gives the Bill for contract, kind and month (FR-4, FR-5, FR-7, FR-13).
func Usage(ctx context.Context, tx pgx.Tx, contractID, kind string, month time.Time) (Bill, error) {
	return Bill{}, ErrNotImplemented
}

// Edit is one save of a cell (FR-9): the version she last saw, a new edit id and all the cell's values. Accept is the usage
// she accepts as high, or nil. Today is the day of the save in Asia/Ho_Chi_Minh, for the monthly row's read_on.
type Edit struct {
	ContractID, Kind string
	Month            time.Time
	Version          int
	EditID           string
	Value, Start     *int64
	OldFinal         *int64
	NewStart         *int64
	Accept           *int64
	Today            time.Time
}

// Status is a save's outcome.
type Status string

const (
	Saved        Status = "saved"
	Stale        Status = "stale"     // the version didn't match; Cell holds the current values
	ReadOnlyCell Status = "read_only" // the contract is cancelled or settled on paper
	LockedCell   Status = "locked"    // a row of the cell is used by a live bill (reading_locked)
)

// Result is a save's outcome and the cell after it (Saved) or as it stands (the others). Reason explains a refusal.
type Result struct {
	Status Status
	Reason string
	Cell   Cell
}

// Save applies an edit in tx (SPEC-05 §3 A save). Any outcome but Saved, and any error, rolls back a savepoint taken at its
// start, so a refused save leaves no meter, row or log entry. NotFound and InvalidInput come back as *Error.
func Save(ctx context.Context, tx pgx.Tx, e Edit) (Result, error) {
	return Result{}, ErrNotImplemented
}
