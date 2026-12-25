package rental

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/cleonvoid/rent-rooms-management/internal/billing"
)

// Opening states of an existing contract in app mode (FR-4); "" for any other contract.
const (
	OpeningEntered = "entered" // a live opening entry
	OpeningZero    = "zero"    // confirmed 0 đ, no live opening entry
	OpeningMissing = "missing" // neither yet
)

// DepositState is what a contract's deposit and settlement look like now.
type DepositState struct {
	Held        int64  // opening + received − applied, each net of its reversals
	Notebook    bool   // an old deposit is kept in the notebook
	Opening     string // OpeningEntered, OpeningZero, OpeningMissing or ""
	LastEntryID string // the newest deposit entry, for the settlement confirmation
	Settlement  string // the current paper settlement's id, or ""
	SettledOn   time.Time
	Cancelled   bool
}

// contract is a contract row as the deposit and settlement actions need it.
type contract struct {
	roomID           string
	start            time.Time
	existing         bool
	openingConfirmed bool
	cancelled        bool
	appMode          bool
}

// lockContract locks the contract row first, as every action here does (SPEC-04 §3 Data), so actions on one contract run one
// after another and each statement after the lock sees what the previous action committed.
func lockContract(ctx context.Context, tx pgx.Tx, id string) (contract, error) {
	var c contract
	err := tx.QueryRow(ctx, `SELECT c.room_id, c.start_date, c.existing, c.opening_confirmed, c.cancelled_at IS NOT NULL,
			coalesce(s.deposit_mode = 'app', false)
		FROM contracts c LEFT JOIN rental_setup s ON s.landlord_id = c.landlord_id WHERE c.id = $1 FOR UPDATE OF c`, id).
		Scan(&c.roomID, &c.start, &c.existing, &c.openingConfirmed, &c.cancelled, &c.appMode)
	if err != nil {
		return c, missing(err)
	}
	c.start = fromDB(c.start)
	return c, nil
}

// missing turns no row, or an id that isn't a uuid, into NotFound.
func missing(err error) error {
	if errors.Is(err, pgx.ErrNoRows) || pgCode(err) == "22P02" {
		return &Error{Reason: NotFound}
	}
	return err
}

func pgCode(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}

// fromDB turns a scanned date (midnight UTC) into the same calendar day in Asia/Ho_Chi_Minh.
func fromDB(t time.Time) time.Time { return billing.Date(t.Year(), t.Month(), t.Day()) }

func isDate(t time.Time) bool { return !t.IsZero() && t.Equal(fromDB(t)) && t.Location() == billing.VN }

// current is the contract's live settlement, "" when it isn't settled.
func current(ctx context.Context, tx pgx.Tx, contractID string) (id string, on time.Time, err error) {
	err = tx.QueryRow(ctx, `SELECT s.id, s.moved_out_on FROM paper_settlements s WHERE s.contract_id = $1 AND s.undoes_id IS NULL
		AND NOT EXISTS (SELECT 1 FROM paper_settlements u WHERE u.undoes_id = s.id)`, contractID).Scan(&id, &on)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", time.Time{}, nil
	}
	if err != nil {
		return "", time.Time{}, err
	}
	return id, fromDB(on), nil
}

func held(ctx context.Context, tx pgx.Tx, contractID string) (n int64, last string, err error) {
	err = tx.QueryRow(ctx, `SELECT deposit_held($1), -- the one formula (SPEC-07 FR-11)
			coalesce((SELECT id::text FROM deposit_entries WHERE contract_id = $1 ORDER BY id DESC LIMIT 1), '')`, contractID).Scan(&n, &last)
	return n, last, err
}

func liveOpening(ctx context.Context, tx pgx.Tx, contractID string) (bool, error) {
	var ok bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM deposit_entries e WHERE e.contract_id = $1 AND e.type = 'opening'
		AND NOT EXISTS (SELECT 1 FROM deposit_entries r WHERE r.reverses_id = e.id))`, contractID).Scan(&ok)
	return ok, err
}

// LoadDeposit returns a contract's deposit state.
func LoadDeposit(ctx context.Context, tx pgx.Tx, contractID string) (DepositState, error) {
	var s DepositState
	var existing, confirmed, app bool
	err := tx.QueryRow(ctx, `SELECT c.existing, c.opening_confirmed, c.cancelled_at IS NOT NULL, coalesce(s.deposit_mode = 'app', false)
		FROM contracts c LEFT JOIN rental_setup s ON s.landlord_id = c.landlord_id WHERE c.id = $1`, contractID).
		Scan(&existing, &confirmed, &s.Cancelled, &app)
	if err != nil {
		return s, missing(err)
	}
	if s.Held, s.LastEntryID, err = held(ctx, tx, contractID); err != nil {
		return s, err
	}
	if s.Settlement, s.SettledOn, err = current(ctx, tx, contractID); err != nil {
		return s, err
	}
	s.Notebook = existing && !app
	if existing && app {
		live, err := liveOpening(ctx, tx, contractID)
		if err != nil {
			return s, err
		}
		switch {
		case live:
			s.Opening = OpeningEntered
		case confirmed:
			s.Opening = OpeningZero
		default:
			s.Opening = OpeningMissing
		}
	}
	return s, nil
}

// open refuses any change to a cancelled, settled or moved-out contract.
func open(ctx context.Context, tx pgx.Tx, id string, c contract) error {
	if c.cancelled {
		return &Error{Reason: ContractClosed}
	}
	s, _, err := current(ctx, tx, id)
	if err != nil {
		return err
	}
	if s != "" {
		return &Error{Reason: ContractClosed}
	}
	return notMovedOut(ctx, tx, id)
}

// notMovedOut refuses a contract with a live move-out in the app (SPEC-10 FR-12). Called after the contract lock, in a new
// statement, so a move-out that committed first is seen.
func notMovedOut(ctx context.Context, tx pgx.Tx, id string) error {
	var out bool
	if err := tx.QueryRow(ctx, `SELECT contract_moved_out($1)`, id).Scan(&out); err != nil {
		return err
	}
	if out {
		return &Error{Reason: MovedOut}
	}
	return nil
}

// NewDeposit is an opening or received entry.
type NewDeposit struct {
	RequestID, ContractID string
	Type                  string // "opening" or "received"
	Amount                int64
	On                    time.Time
}

// replayed finds an entry already made with requestID. same says whether it matches what is asked now.
func replayed(ctx context.Context, tx pgx.Tx, requestID string, same func(contractID, typ string, amount int64, on time.Time, reverses string) bool) (string, error) {
	var id, contractID, typ, reverses string
	var amount int64
	var on time.Time
	err := tx.QueryRow(ctx, `SELECT id, contract_id, type, amount, entry_date, coalesce(reverses_id::text, '')
		FROM deposit_entries WHERE request_id = $1`, requestID).Scan(&id, &contractID, &typ, &amount, &on, &reverses)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return "", nil
	case pgCode(err) == "22P02":
		return "", &Error{Reason: InvalidInput, Field: "request_id"}
	case err != nil:
		return "", err
	case !same(contractID, typ, amount, fromDB(on), reverses):
		return "", &Error{Reason: RequestReused}
	}
	return id, nil
}

// insertEntry adds one entry; a request_id taken meanwhile under another contract is RequestReused.
func insertEntry(ctx context.Context, tx pgx.Tx, requestID, contractID, typ string, amount int64, on time.Time, reverses any) (string, error) {
	var id string
	err := tx.QueryRow(ctx, `INSERT INTO deposit_entries (landlord_id, contract_id, type, amount, entry_date, reverses_id, request_id)
		VALUES (nullif(current_setting('app.landlord_id', true), '')::uuid, $1, $2, $3, $4::date, $5, $6) RETURNING id`,
		contractID, typ, amount, on.Format(time.DateOnly), reverses, requestID).Scan(&id)
	if pgCode(err) == "23505" {
		return "", &Error{Reason: RequestReused}
	}
	return id, err
}

// AddDeposit records an entry under the contract lock and returns its id; a replayed RequestID returns the original.
func AddDeposit(ctx context.Context, tx pgx.Tx, d NewDeposit) (string, error) {
	switch {
	case d.Type != "opening" && d.Type != "received":
		return "", &Error{Reason: InvalidInput, Field: "type"}
	case d.Amount < 1 || d.Amount > 1_000_000_000:
		return "", &Error{Reason: InvalidInput, Field: "amount"}
	case !isDate(d.On):
		return "", &Error{Reason: InvalidInput, Field: "on"}
	}
	c, err := lockContract(ctx, tx, d.ContractID)
	if err != nil {
		return "", err
	}
	id, err := replayed(ctx, tx, d.RequestID, func(contractID, typ string, amount int64, on time.Time, _ string) bool {
		return contractID == d.ContractID && typ == d.Type && amount == d.Amount && on.Equal(d.On)
	})
	if id != "" || err != nil {
		return id, err
	}
	if err := open(ctx, tx, d.ContractID, c); err != nil {
		return "", err
	}
	if d.Type == "opening" {
		if !c.existing || !c.appMode {
			return "", &Error{Reason: OpeningNotAllowed}
		}
		live, err := liveOpening(ctx, tx, d.ContractID)
		if err != nil {
			return "", err
		}
		if live {
			return "", &Error{Reason: OpeningExists}
		}
		if c.openingConfirmed { // the amount replaces a 0 confirmed by mistake (FR-4)
			if _, err := tx.Exec(ctx, `UPDATE contracts SET opening_confirmed = false WHERE id = $1`, d.ContractID); err != nil {
				return "", err
			}
		}
	}
	return insertEntry(ctx, tx, d.RequestID, d.ContractID, d.Type, d.Amount, d.On, nil)
}

// ReverseDeposit records the one reversal of an opening or received entry and returns its id; an applied entry goes through
// payments.ReverseApplication.
func ReverseDeposit(ctx context.Context, tx pgx.Tx, requestID, contractID, entryID string, on time.Time) (string, error) {
	if !isDate(on) {
		return "", &Error{Reason: InvalidInput, Field: "on"}
	}
	c, err := lockContract(ctx, tx, contractID)
	if err != nil {
		return "", err
	}
	id, err := replayed(ctx, tx, requestID, func(cid, typ string, _ int64, d time.Time, reverses string) bool {
		return cid == contractID && typ == "reversal" && reverses == entryID && d.Equal(on)
	})
	if id != "" || err != nil {
		return id, err
	}
	if err := open(ctx, tx, contractID, c); err != nil {
		return "", err
	}
	var typ string
	var amount int64
	var reversed bool
	err = tx.QueryRow(ctx, `SELECT type, amount, EXISTS (SELECT 1 FROM deposit_entries r WHERE r.reverses_id = e.id)
		FROM deposit_entries e WHERE e.id = $1 AND e.contract_id = $2`, entryID, contractID).Scan(&typ, &amount, &reversed)
	switch {
	case err != nil:
		return "", missing(err)
	case typ == "reversal":
		return "", &Error{Reason: NotReversible}
	case typ == "applied":
		return "", &Error{Reason: ApplicationEntry} // goes back with its payment (SPEC-07 FR-10)
	case reversed:
		return "", &Error{Reason: AlreadyReversed}
	}
	n, _, err := held(ctx, tx, contractID)
	if err != nil {
		return "", err
	}
	if n < amount {
		return "", &Error{Reason: BelowApplied} // reverse the deposit used for the bill first (SPEC-07 FR-11)
	}
	return insertEntry(ctx, tx, requestID, contractID, "reversal", amount, on, entryID)
}

// ConfirmZeroOpening records that an existing app-mode contract holds 0 đ from before.
func ConfirmZeroOpening(ctx context.Context, tx pgx.Tx, contractID string) error {
	c, err := lockContract(ctx, tx, contractID)
	if err != nil {
		return err
	}
	if err := open(ctx, tx, contractID, c); err != nil {
		return err
	}
	if !c.existing || !c.appMode {
		return &Error{Reason: OpeningNotAllowed}
	}
	live, err := liveOpening(ctx, tx, contractID)
	if err != nil {
		return err
	}
	if live {
		return &Error{Reason: OpeningExists}
	}
	_, err = tx.Exec(ctx, `UPDATE contracts SET opening_confirmed = true WHERE id = $1`, contractID)
	return err
}

// Settlement is the move-out before row 10 (FR-11). SeenHeld and SeenLastEntry are what the confirmation showed.
type Settlement struct {
	RequestID, ContractID string
	MoveOut               time.Time
	SeenHeld              int64
	SeenLastEntry         string
}

// settlementReplay finds a settlement or undo already made with requestID.
func settlementReplay(ctx context.Context, tx pgx.Tx, requestID string) (id, contractID, undoes string, on *time.Time, err error) {
	err = tx.QueryRow(ctx, `SELECT id, contract_id, coalesce(undoes_id::text, ''), moved_out_on FROM paper_settlements WHERE request_id = $1`,
		requestID).Scan(&id, &contractID, &undoes, &on)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return "", "", "", nil, nil
	case pgCode(err) == "22P02":
		return "", "", "", nil, &Error{Reason: InvalidInput, Field: "request_id"}
	}
	return id, contractID, undoes, on, err
}

// Settle records the move-out and the paper settlement and returns the settlement's id.
func Settle(ctx context.Context, tx pgx.Tx, s Settlement) (string, error) {
	if !isDate(s.MoveOut) {
		return "", &Error{Reason: InvalidInput, Field: "moved_out_on"}
	}
	c, err := lockContract(ctx, tx, s.ContractID)
	if err != nil {
		return "", err
	}
	id, cid, undoes, on, err := settlementReplay(ctx, tx, s.RequestID)
	if err != nil {
		return "", err
	}
	if id != "" {
		if cid != s.ContractID || undoes != "" || on == nil || !fromDB(*on).Equal(s.MoveOut) {
			return "", &Error{Reason: RequestReused}
		}
		return id, nil
	}
	if c.cancelled {
		return "", &Error{Reason: ContractClosed}
	}
	if cur, _, err := current(ctx, tx, s.ContractID); err != nil || cur != "" {
		if err == nil {
			err = &Error{Reason: AlreadySettled}
		}
		return "", err
	}
	if err := notMovedOut(ctx, tx, s.ContractID); err != nil {
		return "", err
	}
	if !s.MoveOut.After(c.start) {
		return "", &Error{Reason: InvalidInput, Field: "moved_out_on"}
	}
	// The move-out month and later are row 10's to bill: a live bill there must be voided first (SPEC-06 FR-22).
	var billed bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM bills WHERE contract_id = $1 AND voided_at IS NULL
		AND period >= date_trunc('month', $2::date)::date)`, s.ContractID, s.MoveOut.Format(time.DateOnly)).Scan(&billed); err != nil {
		return "", err
	}
	if billed {
		return "", &Error{Reason: BillLive, Field: "moved_out_on"}
	}
	// Changes lock the contract too, so none can be scheduled after this check.
	var later bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM contract_rents WHERE contract_id = $1 AND valid_from >= $2::date)
		OR EXISTS (SELECT 1 FROM contract_vehicles WHERE contract_id = $1 AND valid_from >= $2::date)
		OR EXISTS (SELECT 1 FROM contract_evn_facts WHERE contract_id = $1 AND valid_from >= $2::date)
		OR EXISTS (SELECT 1 FROM contract_occupants WHERE contract_id = $1 AND (valid_from >= $2::date OR valid_to > $2::date))`,
		s.ContractID, s.MoveOut.Format(time.DateOnly)).Scan(&later); err != nil {
		return "", err
	}
	if later {
		return "", &Error{Reason: ChangesAfter, Field: "moved_out_on"}
	}
	n, last, err := held(ctx, tx, s.ContractID)
	if err != nil {
		return "", err
	}
	if n != s.SeenHeld || last != s.SeenLastEntry {
		return "", &Error{Reason: AmountsChanged}
	}
	// No later contract can exist: an open contract covers every day after its move-in (FR-10).
	if _, err := tx.Exec(ctx, `UPDATE contracts SET moved_out_on = $2::date WHERE id = $1`, s.ContractID, s.MoveOut.Format(time.DateOnly)); err != nil {
		return "", err
	}
	err = tx.QueryRow(ctx, `INSERT INTO paper_settlements (landlord_id, contract_id, moved_out_on, request_id)
		VALUES (nullif(current_setting('app.landlord_id', true), '')::uuid, $1, $2::date, $3) RETURNING id`,
		s.ContractID, s.MoveOut.Format(time.DateOnly), s.RequestID).Scan(&id)
	if pgCode(err) == "23505" {
		return "", &Error{Reason: RequestReused}
	}
	return id, err
}

// UndoSettlement undoes the current settlement, named by its id.
func UndoSettlement(ctx context.Context, tx pgx.Tx, requestID, contractID, settlementID string) error {
	c, err := lockContract(ctx, tx, contractID)
	if err != nil {
		return err
	}
	id, cid, undoes, _, err := settlementReplay(ctx, tx, requestID)
	if err != nil {
		return err
	}
	if id != "" {
		if cid != contractID || undoes != settlementID {
			return &Error{Reason: RequestReused}
		}
		return &Error{Reason: NotCurrent} // the same undo again: 409, nothing changes (SPEC-04 §4)
	}
	var found int
	if err := tx.QueryRow(ctx, `SELECT 1 FROM paper_settlements WHERE id = $1 AND contract_id = $2 AND undoes_id IS NULL`,
		settlementID, contractID).Scan(&found); err != nil {
		return missing(err) // another contract's or landlord's settlement, or none: 404 (AC-13)
	}
	cur, on, err := current(ctx, tx, contractID)
	if err != nil {
		return err
	}
	if cur != settlementID {
		return &Error{Reason: NotCurrent}
	}
	var later bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM contracts WHERE room_id = $1 AND id <> $2 AND cancelled_at IS NULL
		AND start_date >= $3::date)`, c.roomID, contractID, on.Format(time.DateOnly)).Scan(&later); err != nil {
		return err
	}
	if later {
		return &Error{Reason: LaterContract}
	}
	// FOR SHARE waits for an archive in progress and keeps one from starting (PLAN-04 §3 Archive eligibility).
	var archived bool
	if err := tx.QueryRow(ctx, `SELECT archived_at IS NOT NULL FROM rooms WHERE id = $1 FOR SHARE`, c.roomID).Scan(&archived); err != nil {
		return err
	}
	if archived {
		return &Error{Reason: RoomArchived}
	}
	if _, err := tx.Exec(ctx, `UPDATE contracts SET moved_out_on = NULL WHERE id = $1`, contractID); err != nil {
		if pgCode(err) == "23P01" { // a contract created meanwhile starts after the move-out; room FOR SHARE doesn't stop it
			return &Error{Reason: LaterContract}
		}
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO paper_settlements (landlord_id, contract_id, undoes_id, request_id)
		VALUES (nullif(current_setting('app.landlord_id', true), '')::uuid, $1, $2, $3)`, contractID, settlementID, requestID)
	if pgCode(err) == "23505" {
		return &Error{Reason: RequestReused}
	}
	return err
}

// Cancel reasons (DEC-5).
const (
	CancelMistake   = "entered_by_mistake"
	CancelWrongRoom = "wrong_room"
	CancelDuplicate = "duplicate"
)

// CancelContract cancels a contract that holds nothing.
func CancelContract(ctx context.Context, tx pgx.Tx, contractID, reason string) error {
	if reason != CancelMistake && reason != CancelWrongRoom && reason != CancelDuplicate {
		return &Error{Reason: InvalidInput, Field: "reason"}
	}
	c, err := lockContract(ctx, tx, contractID)
	if err != nil {
		return err
	}
	if c.cancelled {
		return &Error{Reason: ContractClosed}
	}
	if cur, _, err := current(ctx, tx, contractID); err != nil || cur != "" {
		if err == nil {
			err = &Error{Reason: AlreadySettled}
		}
		return err
	}
	if err := notMovedOut(ctx, tx, contractID); err != nil {
		return err
	}
	n, _, err := held(ctx, tx, contractID)
	if err != nil {
		return err
	}
	if n != 0 {
		return &Error{Reason: DepositHeld}
	}
	var billed bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM bills WHERE contract_id = $1 AND voided_at IS NULL)`, contractID).Scan(&billed); err != nil {
		return err
	}
	if billed {
		return &Error{Reason: BillLive} // SPEC-06 FR-22
	}
	var paid bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM payments p WHERE p.contract_id = $1 AND p.reverses_id IS NULL
		AND NOT EXISTS (SELECT 1 FROM payments r WHERE r.reverses_id = p.id))`, contractID).Scan(&paid); err != nil {
		return err
	}
	if paid {
		return &Error{Reason: PaymentLive} // SPEC-07 FR-14
	}
	_, err = tx.Exec(ctx, `UPDATE contracts SET cancelled_at = now(), cancel_reason = $2 WHERE id = $1`, contractID, reason)
	return err
}

// Deletable reports whether a contract has no deposit entry, no settlement or move-out (undone ones count), no bill, no payment
// (reversed ones count) and no reading but its start readings.
func Deletable(ctx context.Context, tx pgx.Tx, contractID string) (bool, error) {
	var history bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM deposit_entries WHERE contract_id = $1)
		OR EXISTS (SELECT 1 FROM paper_settlements WHERE contract_id = $1)
		OR EXISTS (SELECT 1 FROM readings WHERE contract_id = $1 AND type <> 'start')
		OR EXISTS (SELECT 1 FROM bills WHERE contract_id = $1)
		OR EXISTS (SELECT 1 FROM payments WHERE contract_id = $1)
		OR EXISTS (SELECT 1 FROM invoice_review_items WHERE contract_id = $1)
		OR EXISTS (SELECT 1 FROM move_outs WHERE contract_id = $1)`, contractID).Scan(&history) // a bill, voided too (SPEC-06 FR-22); a review item restricts the delete
	return !history, err
}

// DeleteContract deletes a contract with no deposit entry, no settlement and no reading but its start readings.
func DeleteContract(ctx context.Context, tx pgx.Tx, contractID string) error {
	if _, err := lockContract(ctx, tx, contractID); err != nil {
		return err
	}
	if err := notMovedOut(ctx, tx, contractID); err != nil {
		return err
	}
	ok, err := Deletable(ctx, tx, contractID)
	if err != nil {
		return err
	}
	if !ok {
		return &Error{Reason: HasHistory}
	}
	_, err = tx.Exec(ctx, `DELETE FROM contracts WHERE id = $1`, contractID)
	if pgCode(err) == "23503" { // a row a later row adds that blocks the delete
		return &Error{Reason: HasHistory}
	}
	return err
}
