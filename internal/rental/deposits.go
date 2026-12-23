package rental

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// Opening states of an existing contract in app mode (FR-4); "" for any other contract.
const (
	OpeningEntered = "entered" // a live opening entry
	OpeningZero    = "zero"    // confirmed 0 đ, no live opening entry
	OpeningMissing = "missing" // neither yet
)

// DepositState is what a contract's deposit and settlement look like now.
type DepositState struct {
	Held        int64  // opening + received − reversed
	Notebook    bool   // an old deposit is kept in the notebook
	Opening     string // OpeningEntered, OpeningZero, OpeningMissing or ""
	LastEntryID string // the newest deposit entry, for the settlement confirmation
	Settlement  string // the current paper settlement's id, or ""
	SettledOn   time.Time
	Cancelled   bool
}

// LoadDeposit returns a contract's deposit state.
func LoadDeposit(ctx context.Context, tx pgx.Tx, contractID string) (DepositState, error) {
	return DepositState{}, ErrNotImplemented
}

// NewDeposit is an opening or received entry.
type NewDeposit struct {
	RequestID, ContractID string
	Type                  string // "opening" or "received"
	Amount                int64
	On                    time.Time
}

// AddDeposit records an entry under the contract lock and returns its id; a replayed RequestID returns the original.
func AddDeposit(ctx context.Context, tx pgx.Tx, d NewDeposit) (string, error) {
	return "", ErrNotImplemented
}

// ReverseDeposit records the one reversal of an opening or received entry and returns its id.
func ReverseDeposit(ctx context.Context, tx pgx.Tx, requestID, contractID, entryID string, on time.Time) (string, error) {
	return "", ErrNotImplemented
}

// ConfirmZeroOpening records that an existing app-mode contract holds 0 đ from before.
func ConfirmZeroOpening(ctx context.Context, tx pgx.Tx, contractID string) error {
	return ErrNotImplemented
}

// Settlement is the move-out before row 10 (FR-11). SeenHeld and SeenLastEntry are what the confirmation showed.
type Settlement struct {
	RequestID, ContractID string
	MoveOut               time.Time
	SeenHeld              int64
	SeenLastEntry         string
}

// Settle records the move-out and the paper settlement and returns the settlement's id.
func Settle(ctx context.Context, tx pgx.Tx, s Settlement) (string, error) {
	return "", ErrNotImplemented
}

// UndoSettlement undoes the current settlement, named by its id.
func UndoSettlement(ctx context.Context, tx pgx.Tx, requestID, contractID, settlementID string) error {
	return ErrNotImplemented
}

// Cancel reasons (DEC-5).
const (
	CancelMistake   = "entered_by_mistake"
	CancelWrongRoom = "wrong_room"
	CancelDuplicate = "duplicate"
)

// CancelContract cancels a contract that holds nothing.
func CancelContract(ctx context.Context, tx pgx.Tx, contractID, reason string) error {
	return ErrNotImplemented
}

// DeleteContract deletes a contract with no deposit entry and no reading but its start readings.
func DeleteContract(ctx context.Context, tx pgx.Tx, contractID string) error {
	return ErrNotImplemented
}
