// Package links makes, revokes and resolves the public links of bills (SPEC-09 FR-3, FR-5 to FR-7).
package links

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// ErrNotImplemented is returned by the C-09-001 skeleton.
var ErrNotImplemented = errors.New("links: not implemented")

// Reason says why a link can't be made.
type Reason string

const (
	NotFound       Reason = "not_found"       // no such bill of this landlord
	BillVoided     Reason = "bill_voided"     // FR-6
	ContractClosed Reason = "contract_closed" // FR-7: cancelled or settled on paper, and no link yet
	RequestReused  Reason = "request_reused"  // the request id belongs to another bill
)

// Error is a refusal with its reason.
type Error struct{ Reason Reason }

func (e *Error) Error() string { return "links: " + string(e.Reason) }

// Link is one bill's link.
type Link struct {
	ID, BillID, Token string
	CreatedAt         time.Time
	RevokedAt         time.Time // zero while live
}

// Create returns the bill's live link, making one if it has none. A retry with the same request id returns the link that
// request made, even if it was revoked since. tx acts as the bill's landlord.
func Create(ctx context.Context, tx pgx.Tx, requestID, billID string) (Link, error) {
	return Link{}, ErrNotImplemented
}

// Revoke revokes the bill's live link; with none, it does nothing.
func Revoke(ctx context.Context, tx pgx.Tx, billID string) error { return ErrNotImplemented }

// Current is the bill's live link, if any.
func Current(ctx context.Context, tx pgx.Tx, billID string) (Link, bool, error) {
	return Link{}, false, ErrNotImplemented
}

// Target is what a token opens.
type Target struct{ LandlordID, BillID string }

// Resolve turns a token into its landlord and bill when the link is unrevoked and the bill live; otherwise found is false.
// tx starts with no landlord set; on success it is left acting as the target's landlord, so the caller reads the bill under
// the normal policies.
func Resolve(ctx context.Context, tx pgx.Tx, token string) (t Target, found bool, err error) {
	return Target{}, false, ErrNotImplemented
}
