package billing

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/cleonvoid/rent-rooms-management/internal/db"
)

// Refusals of the charge rule functions (SPEC-03 §3 Data). Day names the clashing rule's first month where one is involved.
const (
	RuleOverlap      Reason = "rule_overlap"       // the new rule would cover a month a closed rule covers; Day = that rule's start
	LaterRuleExists  Reason = "later_rule_exists"  // the open rule starts on or after the new rule's month; Day = its start
	MethodNotAllowed Reason = "method_not_allowed" // the method isn't allowed for the fee's kind (SPEC-03 DEC-2)
	RuleEnded        Reason = "rule_ended"         // the rule already has an end month
	NotFound         Reason = "not_found"          // no such fee, room or rule for this landlord
)

// Source says where the rule that applies to a room came from (SPEC-03 FR-10).
type Source string

const (
	SourceOwn      Source = "own"      // the room's own rule
	SourceBuilding Source = "building" // the building's rule
	SourceNone     Source = "none"     // no rule covers the month
)

// Rule is one stored charge rule. RoomID is empty for a building rule; Price is nil for metered_tiered; a zero To is open.
type Rule struct {
	ID, FeeID, RoomID string
	Method            string
	Price             *int64
	From, To          time.Time
}

// Applied is the rule that applies to one fee of a room in a month. Rule is the zero value when Source is SourceNone.
type Applied struct {
	FeeID, Fee, Kind string
	Source           Source
	Rule             Rule
}

// LoadRules returns, for every fee of the room's building (electricity, water, then the others, each by name), the rule that
// applies in month (the first day of a month, Asia/Ho_Chi_Minh): the room's own rule, else the building's, else none (FR-10).
// It runs on the caller's transaction.
func LoadRules(ctx context.Context, tx pgx.Tx, roomID string, month time.Time) ([]Applied, error) {
	if !monthStart(month) {
		return nil, &Error{Reason: InvalidInput}
	}
	// The room's rule sorts before the building's; the overlap checks allow at most one of each on a day.
	rows, err := tx.Query(ctx, `
		SELECT f.id, f.name, f.kind, r.id, r.room_id, r.method, r.price, r.valid_from, r.valid_to
		FROM fees f
		LEFT JOIN LATERAL (
			SELECT c.* FROM charge_rules c
			WHERE c.fee_id = f.id AND (c.room_id = $1 OR c.room_id IS NULL) AND daterange(c.valid_from, c.valid_to) @> $2::date
			ORDER BY c.room_id IS NULL LIMIT 1) r ON true
		WHERE f.building_id = (SELECT building_id FROM rooms WHERE id = $1)
		ORDER BY array_position(ARRAY['electricity', 'water', 'other'], f.kind), f.name`, roomID, month.Format(time.DateOnly))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Applied
	for rows.Next() {
		var (
			a              Applied
			id, room, meth *string
			price          *int64
			from, to       *time.Time
		)
		if err := rows.Scan(&a.FeeID, &a.Fee, &a.Kind, &id, &room, &meth, &price, &from, &to); err != nil {
			return nil, err
		}
		a.Source = SourceNone
		if id != nil {
			a.Rule = Rule{ID: *id, FeeID: a.FeeID, Method: *meth, Price: price, From: FromDB(*from), To: fromDBOpen(to)}
			a.Source = SourceBuilding
			if room != nil {
				a.Rule.RoomID, a.Source = *room, SourceOwn
			}
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil || len(out) > 0 {
		return out, err
	}
	var x int // a building without fees, or no such room for this landlord
	return nil, notFound(tx.QueryRow(ctx, `SELECT 1 FROM rooms WHERE id = $1`, roomID).Scan(&x))
}

// monthStart reports whether t is the first day of a month at midnight in Asia/Ho_Chi_Minh (FR-7).
func monthStart(t time.Time) bool { return IsDate(t) && t.Day() == 1 }

func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return &Error{Reason: NotFound}
	}
	return err
}

// ruleRefusal turns what the database refuses into a reason; other errors pass through.
func ruleRefusal(err error) error {
	var pe *pgconn.PgError
	if !errors.As(err, &pe) {
		return err
	}
	switch {
	case pe.Code == "23514" && pe.ConstraintName == "charge_rules_method_for_kind":
		return &Error{Reason: MethodNotAllowed}
	case pe.Code == "23514" || pe.Code == "22P02": // a price the method doesn't take, an unknown method, a malformed id
		return &Error{Reason: InvalidInput}
	case pe.Code == "23503": // a room outside the fee's building, or another landlord's
		return &Error{Reason: NotFound}
	}
	return err
}

// NewRule is a rule to add from the first day of a month. RoomID empty adds a building rule.
type NewRule struct {
	FeeID, RoomID string
	Method        string
	Price         *int64
	From          time.Time
}

// AddRule adds a rule from r.From and closes the open rule at the same level at r.From (SPEC-03 §3 Data, open rule). It is
// all or nothing inside the caller's transaction: a refusal leaves no change and no log entry, and the transaction stays usable.
// It returns the new rule's id.
func AddRule(ctx context.Context, tx pgx.Tx, r NewRule) (string, error) {
	if !monthStart(r.From) {
		return "", &Error{Reason: InvalidInput}
	}
	sp, err := tx.Begin(ctx) // a savepoint: a refusal undoes the close too, and the caller's transaction stays usable
	if err != nil {
		return "", err
	}
	defer func() { _ = sp.Rollback(ctx) }()
	id, err := addRule(ctx, sp, r)
	if err != nil {
		if db.ErrCode(err) != "23P01" {
			return "", ruleRefusal(err)
		}
		if err := sp.Rollback(ctx); err != nil {
			return "", err
		}
		return "", &Error{Reason: RuleOverlap, Day: clash(ctx, tx, r)}
	}
	return id, sp.Commit(ctx)
}

// addRule closes the open rule at the same level at r.From, or refuses when it starts on or after r.From, then inserts.
func addRule(ctx context.Context, tx pgx.Tx, r NewRule) (string, error) {
	var building string
	if err := tx.QueryRow(ctx, `SELECT building_id FROM fees WHERE id = $1`, r.FeeID).Scan(&building); err != nil {
		return "", notFound(err)
	}
	room := any(nil)
	if r.RoomID != "" {
		room = r.RoomID
	}
	var open string
	var start time.Time
	err := tx.QueryRow(ctx, `SELECT id, valid_from FROM charge_rules
		WHERE fee_id = $1 AND room_id IS NOT DISTINCT FROM $2::uuid AND valid_to IS NULL FOR UPDATE`, r.FeeID, room).Scan(&open, &start)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return "", err
	case !FromDB(start).Before(r.From):
		return "", &Error{Reason: LaterRuleExists, Day: FromDB(start)}
	default:
		if _, err := tx.Exec(ctx, `UPDATE charge_rules SET valid_to = $2::date WHERE id = $1`, open, r.From.Format(time.DateOnly)); err != nil {
			return "", err
		}
	}
	var id string
	err = tx.QueryRow(ctx, `INSERT INTO charge_rules (landlord_id, building_id, fee_id, room_id, method, price, valid_from)
		VALUES (nullif(current_setting('app.landlord_id', true), '')::uuid, $1, $2, $3::uuid, $4, $5, $6::date) RETURNING id`,
		building, r.FeeID, room, r.Method, r.Price, r.From.Format(time.DateOnly)).Scan(&id)
	return id, err
}

// clash is the start of the earliest rule at the same level that covers r.From or later; zero if it has gone meanwhile.
func clash(ctx context.Context, tx pgx.Tx, r NewRule) time.Time {
	room := any(nil)
	if r.RoomID != "" {
		room = r.RoomID
	}
	var from time.Time
	if err := tx.QueryRow(ctx, `SELECT valid_from FROM charge_rules
		WHERE fee_id = $1 AND room_id IS NOT DISTINCT FROM $2::uuid AND daterange(valid_from, valid_to) && daterange($3::date, NULL)
		ORDER BY valid_from LIMIT 1`, r.FeeID, room, r.From.Format(time.DateOnly)).Scan(&from); err != nil {
		return time.Time{}
	}
	return FromDB(from)
}

// EndRule sets an open rule's end to the first day of a month (exclusive), once.
func EndRule(ctx context.Context, tx pgx.Tx, ruleID string, to time.Time) error {
	if !monthStart(to) {
		return &Error{Reason: InvalidInput}
	}
	var from time.Time
	var end *time.Time
	if err := tx.QueryRow(ctx, `SELECT valid_from, valid_to FROM charge_rules WHERE id = $1 FOR UPDATE`, ruleID).Scan(&from, &end); err != nil {
		return ruleRefusal(notFound(err))
	}
	switch {
	case end != nil:
		return &Error{Reason: RuleEnded}
	case !to.After(FromDB(from)):
		return &Error{Reason: EmptyPeriod}
	}
	_, err := tx.Exec(ctx, `UPDATE charge_rules SET valid_to = $2::date WHERE id = $1`, ruleID, to.Format(time.DateOnly))
	return err
}
