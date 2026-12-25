package readings

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/cleonvoid/rent-rooms-management/internal/billing"
)

// contract is what the calculation needs of one contract.
type contract struct {
	id, roomID, roomName, buildingID, buildingName string
	start                                          time.Time
	out                                            *time.Time // moved_out_on, exclusive
	cancelled, settled, movedOut                   bool       // movedOut: a live move-out in the app (row 10 FR-12)
}

func (c contract) readOnly() bool { return c.cancelled || c.settled || c.movedOut }

// row is one stored reading of a contract and meter kind.
type row struct {
	id, typ                             string
	period                              time.Time
	value, oldFinal, newStart, accepted *int64
	version                             *int
	editID                              *string
}

// calc computes cells for one landlord in the caller's transaction, caching rules and readings per call.
type calc struct {
	ctx   context.Context
	tx    pgx.Tx
	first time.Time // the landlord's first period
	rules map[string][]billing.Applied
	rows  map[string][]row
}

func newCalc(ctx context.Context, tx pgx.Tx, first time.Time) *calc {
	return &calc{ctx: ctx, tx: tx, first: first, rules: map[string][]billing.Applied{}, rows: map[string][]row{}}
}

func dateOf(t time.Time) time.Time           { return billing.Date(t.Year(), t.Month(), t.Day()) }
func monthOf(t time.Time) time.Time          { return billing.Date(t.Year(), t.Month(), 1) }
func addMonths(m time.Time, n int) time.Time { return m.AddDate(0, n, 0) }

// isMonth: the first day of a month at midnight in Asia/Ho_Chi_Minh, the only form the calculation compares with stored dates.
func isMonth(m time.Time) bool { return m.Location() == billing.VN && m.Equal(monthOf(m)) }

// firstApp is the contract's first month billed in the app (row 4 FR-3).
func (k *calc) firstApp(c contract) time.Time {
	if m := monthOf(c.start); m.After(k.first) {
		return m
	}
	return k.first
}

// hasDay reports whether the contract covers a day of month m.
func hasDay(c contract, m time.Time) bool {
	return c.start.Before(addMonths(m, 1)) && (c.out == nil || c.out.After(m))
}

// metered reports whether kind's rule in force for the room in month m is metered (the room's own rule wins).
func (k *calc) metered(roomID, kind string, m time.Time) (bool, error) {
	key := roomID + m.Format("2006-01")
	rules, ok := k.rules[key]
	if !ok {
		var err error
		if rules, err = billing.LoadRules(k.ctx, k.tx, roomID, m); err != nil {
			return false, err
		}
		k.rules[key] = rules
	}
	for _, a := range rules {
		if a.Kind == kind && a.Source != billing.SourceNone && (a.Rule.Method == "metered_flat" || a.Rule.Method == "metered_tiered") {
			return true, nil
		}
	}
	return false, nil
}

func (k *calc) readings(c contract, kind string) ([]row, error) {
	key := c.id + kind
	if rs, ok := k.rows[key]; ok {
		return rs, nil
	}
	rows, err := k.tx.Query(k.ctx, `SELECT r.id::text, r.type, r.period, r.value, r.old_final, r.new_start, r.accepted_usage, r.version, r.edit_id::text
		FROM readings r JOIN meters m ON m.id = r.meter_id WHERE r.contract_id = $1 AND m.kind = $2`, c.id, kind)
	if err != nil {
		return nil, err
	}
	rs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (row, error) {
		var x row
		err := r.Scan(&x.id, &x.typ, &x.period, &x.value, &x.oldFinal, &x.newStart, &x.accepted, &x.version, &x.editID)
		x.period = dateOf(x.period)
		return x, err
	})
	if err != nil {
		return nil, err
	}
	k.rows[key] = rs
	return rs, nil
}

func find(rs []row, typ string, m time.Time) *row {
	for i := range rs {
		if rs[i].typ == typ && rs[i].period.Equal(m) {
			return &rs[i]
		}
	}
	return nil
}

// needsStart: m is the contract's first app month, or kind wasn't metered for it the month before (FR-4).
func (k *calc) needsStart(c contract, kind string, m time.Time) (bool, error) {
	if !m.After(k.firstApp(c)) {
		return true, nil
	}
	on, err := k.metered(c.roomID, kind, addMonths(m, -1))
	return !on, err
}

// base is a cell without the high-usage check: values, previous, usage and the other warnings (FR-4, FR-6, FR-7).
// Usage is set only when nothing stops it.
func (k *calc) base(c contract, kind string, m time.Time) (Cell, error) {
	cell := Cell{Kind: kind}
	rs, err := k.readings(c, kind)
	if err != nil {
		return cell, err
	}
	if r := find(rs, "monthly", m); r != nil {
		cell.newID = r.id
		cell.Value, cell.OldFinal, cell.NewStart, cell.AcceptedUsage = r.value, r.oldFinal, r.newStart, r.accepted
		if r.version != nil {
			cell.Version = *r.version
		}
		if r.editID != nil {
			cell.EditID = *r.editID
		}
	}
	if cell.NeedsStart, err = k.needsStart(c, kind, m); err != nil {
		return cell, err
	}
	previousMissing := false
	if cell.NeedsStart {
		if s := find(rs, "start", m); s != nil {
			cell.Start, cell.Previous, cell.PreviousMonth = s.value, s.value, m
			cell.previousID, cell.previousStart = s.id, true
		} else {
			cell.Warnings = append(cell.Warnings, StartMissing)
		}
	} else {
		// Last month's new reading; when it is missing, the latest earlier one of the same metered stretch (Q-38).
		for p := addMonths(m, -1); ; p = addMonths(p, -1) {
			if r := find(rs, "monthly", p); r != nil && r.value != nil {
				cell.Previous, cell.PreviousMonth, cell.previousID = r.value, p, r.id
				break
			}
			previousMissing = true
			stretchStart, err := k.needsStart(c, kind, p)
			if err != nil {
				return cell, err
			}
			if stretchStart {
				if s := find(rs, "start", p); s != nil {
					cell.Previous, cell.PreviousMonth = s.value, p
					cell.previousID, cell.previousStart = s.id, true
				}
				break
			}
		}
		if previousMissing {
			cell.Warnings = append(cell.Warnings, PreviousMissing)
		}
	}
	cell.Missing = !c.readOnly() && (cell.Value == nil || (cell.NeedsStart && cell.Start == nil))
	swap := cell.OldFinal != nil || cell.NewStart != nil
	if swap && (cell.OldFinal == nil || cell.NewStart == nil) {
		cell.Warnings = append(cell.Warnings, ReplacementIncomplete)
		return cell, nil
	}
	if cell.Value == nil || cell.Previous == nil || previousMissing {
		return cell, nil
	}
	var use int64
	if swap {
		use, err = billing.UsageReplaced(*cell.Previous, *cell.OldFinal, *cell.NewStart, *cell.Value)
	} else {
		use, err = billing.Usage(*cell.Previous, *cell.Value)
	}
	var be *billing.Error
	if errors.As(err, &be) && be.Reason == billing.ReadingBelowPrevious {
		cell.Warnings = append(cell.Warnings, BelowPrevious)
		return cell, nil
	}
	if err != nil {
		return cell, err
	}
	cell.Usage = &use
	return cell, nil
}

// cell is base plus FR-5's high-usage check: more than twice last month's usage, when last month has one above 0 (a usage
// with no problem but its own high), unless the stored acceptance equals this usage.
func (k *calc) cell(c contract, kind string, m time.Time) (Cell, error) {
	cell, err := k.base(c, kind, m)
	if err != nil || cell.Usage == nil || cell.NeedsStart {
		return cell, err
	}
	last, err := k.base(c, kind, addMonths(m, -1))
	if err != nil {
		return cell, err
	}
	if last.Usage != nil && *last.Usage > 0 && *cell.Usage > 2**last.Usage &&
		(cell.AcceptedUsage == nil || *cell.AcceptedUsage != *cell.Usage) {
		cell.Warnings = append(cell.Warnings, HighUnaccepted)
	}
	return cell, nil
}

const contractColumns = `SELECT c.id::text, c.room_id::text, r.name, b.id::text, b.name, c.start_date, c.moved_out_on,
	c.cancelled_at IS NOT NULL, contract_settled(c.id), contract_moved_out(c.id)
	FROM contracts c JOIN rooms r ON r.id = c.room_id JOIN buildings b ON b.id = c.building_id `

func scanContract(r pgx.CollectableRow) (contract, error) {
	var c contract
	err := r.Scan(&c.id, &c.roomID, &c.roomName, &c.buildingID, &c.buildingName, &c.start, &c.out, &c.cancelled, &c.settled, &c.movedOut)
	c.start = dateOf(c.start)
	if c.out != nil {
		o := dateOf(*c.out)
		c.out = &o
	}
	return c, err
}

// loadContract finds one of the landlord's contracts; NotFound when it doesn't exist (or isn't hers: RLS).
func loadContract(ctx context.Context, tx pgx.Tx, id string) (contract, error) {
	rows, err := tx.Query(ctx, contractColumns+`WHERE c.id = $1::uuid`, id)
	if err != nil {
		return contract{}, err
	}
	c, err := pgx.CollectExactlyOneRow(rows, scanContract)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, &Error{Reason: NotFound}
	}
	return c, err
}

// Usage gives the Bill for contract, kind and month (FR-4, FR-5, FR-7, FR-13). A contract that doesn't exist, has no day in
// the month, or a month before its first app month is NotFound.
func Usage(ctx context.Context, tx pgx.Tx, contractID, kind string, month time.Time) (Bill, error) {
	first, ok, err := firstPeriod(ctx, tx)
	if err != nil {
		return Bill{}, err
	}
	if !ok || !validID(contractID) || !isMonth(month) {
		return Bill{}, &Error{Reason: NotFound}
	}
	c, err := loadContract(ctx, tx, contractID)
	if err != nil {
		return Bill{}, err
	}
	k := newCalc(ctx, tx, first)
	if !hasDay(c, month) || month.Before(k.firstApp(c)) {
		return Bill{}, &Error{Reason: NotFound}
	}
	if on, err := k.metered(c.roomID, kind, month); err != nil || !on {
		return Bill{Problem: NotMetered}, err
	}
	cell, err := k.cell(c, kind, month)
	if err != nil {
		return Bill{}, err
	}
	b := Bill{Previous: cell.Previous, New: cell.Value, OldFinal: cell.OldFinal, NewStart: cell.NewStart,
		PreviousID: cell.previousID, PreviousIsStart: cell.previousStart, NewID: cell.newID}
	has := func(p Problem) bool {
		for _, w := range cell.Warnings {
			if w == p {
				return true
			}
		}
		return false
	}
	switch {
	case c.readOnly():
		b.Problem = ReadOnly
	case has(StartMissing):
		b.Problem = StartMissing
	case cell.Value == nil:
		b.Problem = Missing
	case has(PreviousMissing):
		b.Problem = PreviousMissing
	case has(ReplacementIncomplete):
		b.Problem = ReplacementIncomplete
	case has(BelowPrevious):
		b.Problem = BelowPrevious
	case has(HighUnaccepted):
		b.Problem = HighUnaccepted
	case cell.Usage != nil:
		b.Usage = *cell.Usage
	}
	return b, nil
}
