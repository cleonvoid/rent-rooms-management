// Package readings is row 5's monthly readings (SPEC-05): which contracts and meter kinds a month asks for, the months a
// landlord may open, the usage row 6 bills, and the save of one cell. Every function runs in the caller's transaction, as app
// with the landlord set (db.InTx).
package readings

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/cleonvoid/rent-rooms-management/internal/billing"
	"github.com/cleonvoid/rent-rooms-management/internal/rental"
)

// Problem is why a cell can't be billed yet (FR-13). Cell.Warnings uses the same names.
type Problem string

const (
	NotMetered            Problem = "not_metered"            // the kind's rule in force for the room that month isn't metered
	ReadOnly              Problem = "read_only"              // the contract is cancelled or settled on paper (FR-11)
	MovedOut              Problem = "moved_out"              // Row.ReadOnly of a contract moved out in the app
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
	Missing       bool      // the new reading, or a start the cell needs, is empty and the cell can still be saved

	previousID, newID string // the readings Previous and Value came from, for a bill's links (SPEC-06 FR-18)
	previousStart     bool   // Previous is a start reading
}

// Row is one contract in a month's list.
type Row struct {
	ContractID, BuildingID, BuildingName, RoomID, RoomName string
	Representative                                         string    // on the last day the contract covers in the month
	Start                                                  time.Time // the contract's move-in day
	ReadOnly                                               Problem   // "", ReadOnly or MovedOut
	Cells                                                  []Cell    // electricity first, then water
}

// List gives the month's rows (FR-1), grouped by building, rows with a missing value first, then by room name. A month
// before the first period, or not midnight of a day 1 in Asia/Ho_Chi_Minh, is NotFound; the caller checks the end of the
// range with Months.
func List(ctx context.Context, tx pgx.Tx, month time.Time) ([]Row, error) {
	first, ok, err := firstPeriod(ctx, tx)
	if err != nil {
		return nil, err
	}
	if !ok || !isMonth(month) || month.Before(first) {
		return nil, &Error{Reason: NotFound}
	}
	out, err := list(newCalc(ctx, tx, first), month)
	if err != nil {
		return nil, err
	}
	return out, representatives(ctx, tx, out, month)
}

// representatives fills in each row's representative, on the last day its contract covers in the month.
func representatives(ctx context.Context, tx pgx.Tx, out []Row, month time.Time) error {
	ids := make([]string, len(out))
	for i, r := range out {
		ids[i] = r.ContractID
	}
	rows, err := tx.Query(ctx, `SELECT c.id::text, t.full_name FROM contracts c
		JOIN contract_occupants o ON o.contract_id = c.id AND o.representative
			AND daterange(o.valid_from, o.valid_to) @> least(c.moved_out_on, $2::date) - 1
		JOIN tenants t ON t.id = o.tenant_id WHERE c.id = ANY($1::uuid[])`, ids, addMonths(month, 1).Format(time.DateOnly))
	if err != nil {
		return err
	}
	names := map[string]string{}
	var id, name string
	if _, err := pgx.ForEachRow(rows, []any{&id, &name}, func() error { names[id] = name; return nil }); err != nil {
		return err
	}
	for i := range out {
		out[i].Representative = names[out[i].ContractID]
	}
	return nil
}

// list is List without the representatives, which Months doesn't need.
func list(k *calc, month time.Time) ([]Row, error) {
	next := addMonths(month, 1).Format(time.DateOnly)
	rows, err := k.tx.Query(k.ctx, contractColumns+`WHERE c.cancelled_at IS NULL AND c.start_date < $1::date
		AND (c.moved_out_on IS NULL OR c.moved_out_on >= $1::date)`, next)
	if err != nil {
		return nil, err
	}
	contracts, err := pgx.CollectRows(rows, scanContract)
	if err != nil {
		return nil, err
	}
	var out []Row
	for _, c := range contracts {
		if month.Before(k.firstApp(c)) {
			continue
		}
		r := Row{ContractID: c.id, BuildingID: c.buildingID, BuildingName: c.buildingName, RoomID: c.roomID, RoomName: c.roomName, Start: c.start}
		if c.readOnly() {
			r.ReadOnly = ReadOnly
			if c.movedOut && !c.settled {
				r.ReadOnly = MovedOut
			}
		}
		for _, kind := range []string{"electricity", "water"} {
			on, err := k.metered(c.roomID, kind, month)
			if err != nil {
				return nil, err
			}
			if !on {
				continue
			}
			cell, err := k.cell(c, kind, month)
			if err != nil {
				return nil, err
			}
			r.Cells = append(r.Cells, cell)
		}
		if len(r.Cells) == 0 {
			continue // nothing metered for this contract this month
		}
		out = append(out, r)
	}
	slices.SortStableFunc(out, func(a, b Row) int {
		return cmp.Or(cmp.Compare(a.BuildingName, b.BuildingName), cmp.Compare(a.BuildingID, b.BuildingID),
			billing.TrueFirst(missing(a), missing(b)), cmp.Compare(a.RoomName, b.RoomName), cmp.Compare(a.ContractID, b.ContractID))
	})
	return out, nil
}

// missing reports whether a row has a cell that still needs a number and can be saved.
func missing(r Row) bool {
	for _, c := range r.Cells {
		if c.Missing {
			return true
		}
	}
	return false
}

// firstPeriod is the landlord's first period; ok is false before setup.
func firstPeriod(ctx context.Context, tx pgx.Tx) (time.Time, bool, error) {
	s, ok, err := rental.LoadSetup(ctx, tx)
	return s.FirstPeriod, ok, err
}

// Range is the months a landlord may open on a day (FR-2): First is the first period, Last the later of the current month
// and First, Open the earliest with a cell that can still be saved and is Missing (new reading or needed start), else Last.
type Range struct {
	First, Last, Open time.Time
}

// Months gives the range for today, a date in Asia/Ho_Chi_Minh; ok is false before setup.
// shortcut: lists every month from the first period to find the open one; keep the earliest complete month when it gets slow.
func Months(ctx context.Context, tx pgx.Tx, today time.Time) (r Range, ok bool, err error) {
	first, ok, err := firstPeriod(ctx, tx)
	if err != nil || !ok {
		return Range{}, ok, err
	}
	r = Range{First: first, Last: monthOf(today.In(billing.VN))}
	if r.Last.Before(first) {
		r.Last = first
	}
	r.Open = r.Last
	k := newCalc(ctx, tx, first)
	for m := first; !m.After(r.Last); m = addMonths(m, 1) {
		rows, err := list(k, m)
		if err != nil {
			return r, true, err
		}
		if slices.ContainsFunc(rows, missing) {
			r.Open = m
			break
		}
	}
	return r, true, nil
}

// Bill is what row 6 bills for a contract, kind and month (FR-13): the numbers, and the usage or the Problem that stops it.
type Bill struct {
	Previous, New, OldFinal, NewStart *int64
	Usage                             int64
	Problem                           Problem // "" when the usage can be billed

	// The readings used, for the bill's links (SPEC-06 FR-18): Previous's row (a start reading when PreviousIsStart) and New's.
	PreviousID, NewID string
	PreviousIsStart   bool
}

// Edit is one save of a cell (FR-9): the version she last saw (0 = never saved), a new edit id and all the cell's values. Start counts
// only when the cell needs one; nil keeps the stored start. Accept is the usage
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
