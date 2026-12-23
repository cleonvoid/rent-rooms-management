package billing

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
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

// LoadRules returns, for every fee of the room's building ordered by fee name, the rule that applies in month (the first day
// of a month, Asia/Ho_Chi_Minh): the room's own rule, else the building's, else none. It runs on the caller's transaction.
func LoadRules(ctx context.Context, tx pgx.Tx, roomID string, month time.Time) ([]Applied, error) {
	return nil, ErrNotImplemented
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
	return "", ErrNotImplemented
}

// EndRule sets an open rule's end to the first day of a month (exclusive), once.
func EndRule(ctx context.Context, tx pgx.Tx, ruleID string, to time.Time) error {
	return ErrNotImplemented
}
