package billing

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/cleonvoid/rent-rooms-management/internal/db"
)

// LoadCounts returns a contract's dated occupant and vehicle counts, oldest first, for PerPersonLine and PerVehicleLine (SPEC-04 FR-8).
func LoadCounts(ctx context.Context, tx pgx.Tx, contractID string) (people, vehicles []Count, err error) {
	var found bool
	if err := tx.QueryRow(ctx, `SELECT true FROM contracts WHERE id = $1`, contractID).Scan(&found); err != nil {
		return nil, nil, notFound(err)
	}
	stays, err := dated(ctx, tx, `SELECT valid_from, valid_to, 1 FROM contract_occupants WHERE contract_id = $1`, contractID)
	if err != nil {
		return nil, nil, err
	}
	if vehicles, err = dated(ctx, tx, `SELECT valid_from, valid_to, count FROM contract_vehicles WHERE contract_id = $1
		ORDER BY valid_from`, contractID); err != nil {
		return nil, nil, err
	}
	return headcount(stays), vehicles, nil
}

func dated(ctx context.Context, tx pgx.Tx, sql, contractID string) ([]Count, error) {
	rows, err := tx.Query(ctx, sql, contractID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Count, error) {
		var c Count
		var to *time.Time
		err := r.Scan(&c.From, &to, &c.N)
		c.From, c.To = FromDB(c.From), fromDBOpen(to)
		return c, err
	})
}

// headcount turns each tenant's stay into one count per stretch between changes: N people present on every day of [From, To).
func headcount(stays []Count) []Count {
	var days []time.Time
	open := false
	for _, s := range stays {
		days = append(days, s.From)
		if s.To.IsZero() {
			open = true
		} else {
			days = append(days, s.To)
		}
	}
	slices.SortFunc(days, func(a, b time.Time) int { return a.Compare(b) })
	days = slices.CompactFunc(days, func(a, b time.Time) bool { return a.Equal(b) })
	var out []Count
	for i, d := range days {
		var to time.Time
		if i+1 < len(days) {
			to = days[i+1]
		} else if !open {
			break // the last day is where every stay has ended
		}
		n := int64(0)
		for _, s := range stays {
			if !d.Before(s.From) && (s.To.IsZero() || d.Before(s.To)) {
				n++
			}
		}
		out = append(out, Count{From: d, To: to, N: n})
	}
	return out
}

// LoadRoom returns the EVN facts of a contract for a period: the row in force on its last day, with DeclaredPeopleChanged when
// declared people differ within the period (SPEC-04 FR-9, Q-8). LeaseStart is the move-in date.
func LoadRoom(ctx context.Context, tx pgx.Tx, contractID string, p Period) (Room, error) {
	if err := p.check(); err != nil {
		return Room{}, err
	}
	var r Room
	var start time.Time
	var category *string
	var declared *int64
	var end *time.Time
	var changed bool
	err := tx.QueryRow(ctx, `SELECT c.start_date, f.category, f.fully_declared, f.declared_people, f.lease_end, f.direct_supplier,
			(SELECT count(DISTINCT coalesce(g.declared_people, -1)) > 1 FROM contract_evn_facts g
			 WHERE g.contract_id = c.id AND daterange(g.valid_from, g.valid_to) && daterange($2::date, $3::date))
		FROM contracts c LEFT JOIN contract_evn_facts f ON f.contract_id = c.id AND daterange(f.valid_from, f.valid_to) @> ($3::date - 1)
		WHERE c.id = $1`, contractID, p.From.Format(time.DateOnly), p.To.Format(time.DateOnly)).
		Scan(&start, &category, &r.FullyDeclared, &declared, &end, &r.DirectSupplier, &changed)
	if errors.Is(err, pgx.ErrNoRows) || db.ErrCode(err) == "22P02" {
		return Room{}, &Error{Reason: NotFound}
	}
	if err != nil {
		return Room{}, err
	}
	r.LeaseStart, r.PlannedEnd, r.DeclaredPeopleChanged = FromDB(start), fromDBOpen(end), changed
	if category != nil {
		r.Category = Category(*category)
	}
	if declared != nil {
		r.DeclaredPeople = *declared
	}
	return r, nil
}
