package bills

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/cleonvoid/rent-rooms-management/internal/db"
)

// lockBill takes the contract row, then the bill row, FOR UPDATE (PLAN-06 §4), so a void, an adjustment and a settle of the
// contract run one after another. It refuses a contract settled on paper or cancelled (DEC-6).
func lockBill(ctx context.Context, tx pgx.Tx, billID string) (contractID string, total int64, voided bool, err error) {
	if !db.IsUUID(billID) {
		return "", 0, false, &Error{Reason: NotFound}
	}
	if err := tx.QueryRow(ctx, `SELECT contract_id::text FROM bills WHERE id = $1`, billID).Scan(&contractID); errors.Is(err, pgx.ErrNoRows) {
		return "", 0, false, &Error{Reason: NotFound}
	} else if err != nil {
		return "", 0, false, err
	}
	var closed bool
	if err := tx.QueryRow(ctx, `SELECT cancelled_at IS NOT NULL FROM contracts WHERE id = $1 FOR UPDATE`, contractID).Scan(&closed); err != nil {
		return "", 0, false, err
	}
	// After the lock, in a new statement: a settle that committed first is seen.
	if err := tx.QueryRow(ctx, `SELECT $2 OR contract_settled($1)`, contractID, closed).Scan(&closed); err != nil {
		return "", 0, false, err
	}
	if closed {
		return "", 0, false, &Error{Reason: Settled}
	}
	err = tx.QueryRow(ctx, `SELECT total, voided_at IS NOT NULL FROM bills WHERE id = $1 FOR UPDATE`, billID).Scan(&total, &voided)
	return contractID, total, voided, err
}

// Void voids a live bill (FR-20): it stays visible, its adjustments stop counting, and its readings unlock unless another live
// bill links them.
func Void(ctx context.Context, tx pgx.Tx, billID, reason string) error {
	return void(ctx, tx, billID, reason, false)
}

// VoidSettlementBill voids a live settlement bill; only moveouts calls it, under the contract lock, as it undoes the move-out
// (row 10 FR-16).
func VoidSettlementBill(ctx context.Context, tx pgx.Tx, billID, reason string) error {
	return void(ctx, tx, billID, reason, true)
}

// kind says whether a bill is a settlement, and whether its contract has moved out.
func kind(ctx context.Context, tx pgx.Tx, billID string) (settlement, movedOut bool, err error) {
	err = tx.QueryRow(ctx, `SELECT type = 'settlement', contract_moved_out(contract_id) FROM bills WHERE id = $1`, billID).Scan(&settlement, &movedOut)
	return settlement, movedOut, err
}

// void voids a live bill of the kind the caller handles: a settlement, or a monthly bill of a contract that hasn't moved out.
func void(ctx context.Context, tx pgx.Tx, billID, reason string, settlement bool) error {
	if !slices.Contains([]string{VoidWrongReading, VoidWrongTerms, VoidIssuedByMistake}, reason) {
		return &Error{Reason: InvalidInput, Field: "reason"}
	}
	_, _, voided, err := lockBill(ctx, tx, billID)
	if err != nil {
		return err
	}
	isSettlement, out, err := kind(ctx, tx, billID)
	switch {
	case err != nil:
		return err
	case isSettlement && !settlement:
		return &Error{Reason: SettlementBill}
	case !isSettlement && settlement:
		return &Error{Reason: InvalidInput}
	case out && !settlement:
		return &Error{Reason: MovedOut}
	case voided:
		return &Error{Reason: Voided}
	}
	_, err = tx.Exec(ctx, `UPDATE bills SET voided_at = now(), voided_by = nullif(current_setting('app.user_id', true), '')::uuid,
		void_reason = $2 WHERE id = $1`, billID, reason)
	return err
}

// Adjust adds an adjustment to a live bill and returns its id (FR-21). A retry with the same request id, bill, amount and reason
// returns the first one; any other detail with that id is RequestReused.
func Adjust(ctx context.Context, tx pgx.Tx, a AdjustInput) (string, error) {
	switch {
	case !slices.Contains([]string{AdjustDiscount, AdjustFeeWaived, AdjustRentCorrection, AdjustWaterCorrection, AdjustOtherFee}, a.Reason):
		return "", &Error{Reason: InvalidInput, Field: "reason"} // no electricity reason (Q-41)
	case a.Amount == 0 || a.Amount < -1_000_000_000 || a.Amount > 1_000_000_000:
		return "", &Error{Reason: InvalidInput, Field: "amount"}
	case !db.IsUUID(a.RequestID):
		return "", &Error{Reason: InvalidInput, Field: "request_id"}
	}
	contractID, total, voided, err := lockBill(ctx, tx, a.BillID)
	var e *Error
	settled := errors.As(err, &e) && e.Reason == Settled // the contract is locked: a lost response is still answered below
	if err != nil && !settled {
		return "", err
	}
	// Under the locks, so a concurrent retry sees the first one.
	var id, bill, reason string
	var amount int64
	err = tx.QueryRow(ctx, `SELECT id::text, bill_id::text, reason, amount FROM adjustments WHERE request_id = $1`, a.RequestID).
		Scan(&id, &bill, &reason, &amount)
	if err == nil {
		if bill != a.BillID || reason != a.Reason || amount != a.Amount {
			return "", &Error{Reason: RequestReused}
		}
		return id, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	if settled {
		return "", e
	}
	if settlement, out, err := kind(ctx, tx, a.BillID); err != nil {
		return "", err
	} else if out && !settlement { // the settlement itself takes adjustments (row 10 FR-12)
		return "", &Error{Reason: MovedOut}
	}
	if voided {
		return "", &Error{Reason: Voided}
	}
	var sum int64
	if err := tx.QueryRow(ctx, `SELECT coalesce(sum(amount), 0)::bigint FROM adjustments WHERE bill_id = $1`, a.BillID).Scan(&sum); err != nil {
		return "", err
	}
	if total+sum+a.Amount < 0 {
		return "", &Error{Reason: BelowZero}
	}
	err = tx.QueryRow(ctx, `INSERT INTO adjustments (landlord_id, contract_id, bill_id, amount, reason, request_id, adjusted_by)
		VALUES (nullif(current_setting('app.landlord_id', true), '')::uuid, $1, $2, $3, $4, $5, nullif(current_setting('app.user_id', true), '')::uuid)
		RETURNING id::text`, contractID, a.BillID, a.Amount, a.Reason, a.RequestID).Scan(&id)
	if db.ErrCode(err) == "23505" { // the same request id taken meanwhile on another contract's bill, under a different lock
		return "", &Error{Reason: RequestReused}
	}
	return id, err
}
