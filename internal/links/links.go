// Package links makes, revokes and resolves the public links of bills (SPEC-09 FR-3, FR-5 to FR-7).
package links

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	uuidRE  = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	tokenRE = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
)

const cols = `id::text, bill_id::text, token, created_at, revoked_at`

func scan(row pgx.Row) (Link, error) {
	var k Link
	var revoked *time.Time
	err := row.Scan(&k.ID, &k.BillID, &k.Token, &k.CreatedAt, &revoked)
	if revoked != nil {
		k.RevokedAt = *revoked
	}
	return k, err
}

// Reason says why a link can't be made.
type Reason string

const (
	NotFound       Reason = "not_found"       // no such bill of this landlord
	BillVoided     Reason = "bill_voided"     // FR-6
	ContractClosed Reason = "contract_closed" // FR-7: cancelled or settled on paper, and no link yet
	RequestReused  Reason = "request_reused"  // the request id belongs to another bill
	InvalidInput   Reason = "invalid_input"   // the request id is not a UUID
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
	if !uuidRE.MatchString(billID) {
		return Link{}, &Error{Reason: NotFound}
	}
	if !uuidRE.MatchString(requestID) {
		return Link{}, &Error{Reason: InvalidInput}
	}
	cancelled, err := lockContract(ctx, tx, billID)
	if err != nil {
		return Link{}, err
	}
	// Under the lock, in new statements: a void, settle or create that committed first is seen.
	if k, err := scan(tx.QueryRow(ctx, `SELECT `+cols+` FROM bill_links WHERE request_id = $1`, requestID)); err == nil {
		if k.BillID != billID {
			return Link{}, &Error{Reason: RequestReused}
		}
		return k, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return Link{}, err
	}
	var voided, closed bool
	if err := tx.QueryRow(ctx, `SELECT b.voided_at IS NOT NULL, $2 OR contract_settled(b.contract_id) FROM bills b WHERE b.id = $1`,
		billID, cancelled).Scan(&voided, &closed); err != nil {
		return Link{}, err
	}
	if voided {
		return Link{}, &Error{Reason: BillVoided}
	}
	if k, has, err := Current(ctx, tx, billID); err != nil || has {
		return k, err // FR-7: an existing link stays, even on a closed contract
	}
	if closed {
		return Link{}, &Error{Reason: ContractClosed}
	}
	b := make([]byte, 32)
	rand.Read(b) // never fails (crypto/rand, Go 1.24+)
	k, err := scan(tx.QueryRow(ctx, `INSERT INTO bill_links (landlord_id, bill_id, token, request_id)
		VALUES (current_setting('app.landlord_id')::uuid, $1, $2, $3) RETURNING `+cols,
		billID, base64.RawURLEncoding.EncodeToString(b), requestID))
	// The same request id taken meanwhile on another contract's bill, under a different lock.
	if pe, ok := errors.AsType[*pgconn.PgError](err); ok && pe.Code == "23505" && pe.ConstraintName == "bill_links_landlord_id_request_id_key" {
		return Link{}, &Error{Reason: RequestReused}
	}
	return k, err
}

// lockContract locks the bill's contract row, first, as every money path does (PLAN-06 §4); it serializes creates, revokes,
// voids and settles. An unknown bill, or another landlord's, is NotFound.
func lockContract(ctx context.Context, tx pgx.Tx, billID string) (cancelled bool, err error) {
	var contractID string
	err = tx.QueryRow(ctx, `SELECT contract_id::text FROM bills WHERE id = $1`, billID).Scan(&contractID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, &Error{Reason: NotFound}
	} else if err != nil {
		return false, err
	}
	err = tx.QueryRow(ctx, `SELECT cancelled_at IS NOT NULL FROM contracts WHERE id = $1 FOR UPDATE`, contractID).Scan(&cancelled)
	return cancelled, err
}

// Revoke revokes the bill's live link; with none, it does nothing. Another landlord's bill is NotFound.
func Revoke(ctx context.Context, tx pgx.Tx, billID string) error {
	if !uuidRE.MatchString(billID) {
		return &Error{Reason: NotFound}
	}
	if _, err := lockContract(ctx, tx, billID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE bill_links SET revoked_at = now() WHERE bill_id = $1 AND revoked_at IS NULL`, billID)
	return err
}

// Current is the bill's live link, if any.
func Current(ctx context.Context, tx pgx.Tx, billID string) (Link, bool, error) {
	if !uuidRE.MatchString(billID) {
		return Link{}, false, nil
	}
	k, err := scan(tx.QueryRow(ctx, `SELECT `+cols+` FROM bill_links WHERE bill_id = $1 AND revoked_at IS NULL`, billID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Link{}, false, nil
	}
	return k, err == nil, err
}

// Target is what a token opens.
type Target struct{ LandlordID, BillID string }

// Resolve turns a token into its landlord and bill when the link is unrevoked and the bill live; otherwise found is false.
// tx starts with no landlord set; on success it is left acting as the target's landlord, so the caller reads the bill under
// the normal policies.
func Resolve(ctx context.Context, tx pgx.Tx, token string) (t Target, found bool, err error) {
	if !tokenRE.MatchString(token) {
		return Target{}, false, nil // refused before any query
	}
	err = tx.QueryRow(ctx, `SELECT landlord_id::text, bill_id::text FROM bill_link_target($1)`, token).Scan(&t.LandlordID, &t.BillID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Target{}, false, nil
	} else if err != nil {
		return Target{}, false, err
	}
	if _, err := tx.Exec(ctx, `SELECT set_config('app.landlord_id', $1, true)`, t.LandlordID); err != nil {
		return Target{}, false, err
	}
	// Again under the landlord's own policies: the link unrevoked and the bill live.
	err = tx.QueryRow(ctx, `SELECT true FROM bill_links k JOIN bills b ON b.id = k.bill_id
		WHERE k.token = $1 AND k.revoked_at IS NULL AND b.voided_at IS NULL`, token).Scan(&found)
	if errors.Is(err, pgx.ErrNoRows) {
		_, err = tx.Exec(ctx, `SELECT set_config('app.landlord_id', '', true)`) // not found leaves no landlord behind
		return Target{}, false, err
	} else if err != nil {
		return Target{}, false, err
	}
	return t, true, nil
}
