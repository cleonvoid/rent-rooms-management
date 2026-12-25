// Package payments records money received for a contract and works out what is still owed (SPEC-07): the balance, the
// oldest-first spread over live bills, payments and their reversals, deposits applied to a debt, and who owes.
package payments

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/cleonvoid/rent-rooms-management/internal/billing"
	"github.com/cleonvoid/rent-rooms-management/internal/rental"
)

// Reason says why a change was refused.
type Reason string

const (
	NotFound        Reason = "not_found"        // no such contract, payment or deposit entry for this landlord
	InvalidInput    Reason = "invalid_input"    // Field names the input
	ContractClosed  Reason = "contract_closed"  // cancelled or settled on paper (FR-13)
	RequestReused   Reason = "request_reused"   // the request id was used with other details (FR-7)
	ConfirmCredit   Reason = "confirm_credit"   // above what is owed: Credit and CreditAfter say what to confirm (FR-5)
	AlreadyReversed Reason = "already_reversed" // a payment is reversed at most once (FR-8)
	NotReversible   Reason = "not_reversible"   // a reversal, or a deposit entry that isn't an application (FR-8, FR-10)
	AboveHeld       Reason = "above_held"       // more than the deposit held in the app (FR-9)
	AboveBalance    Reason = "above_balance"    // more than the balance owed (FR-9)
	Changed         Reason = "changed"          // held or balance changed since the form was shown (FR-9)
	CreditReturned  Reason = "credit_returned"  // the reversal would leave net paid below 0: the credit was returned (row 10 FR-14)
)

// Methods a payment can have; MethodDeposit is written only by ApplyDeposit.
const (
	MethodCash     = "cash"
	MethodTransfer = "transfer"
	MethodDeposit  = "deposit"
)

// Kinds of payment row (row 10 DEC-2): a credit return is money handed back, written only by moveouts.
const (
	KindPayment      = "payment"
	KindCreditReturn = "credit_return"
)

// MaxAmount is the largest payment or application (FR-3).
const MaxAmount = 1_000_000_000

// Error is a refusal.
type Error struct {
	Reason              Reason
	Field               string
	Credit, CreditAfter int64 // ConfirmCredit: the part of this payment kept as credit (X), and the credit after it (Y)
}

func (e *Error) Error() string {
	if e.Field != "" {
		return "payments: " + string(e.Reason) + " (" + e.Field + ")"
	}
	return "payments: " + string(e.Reason)
}

// BillStatus is one live bill with what the payments cover of it, oldest first (FR-2).
type BillStatus struct {
	BillID string
	Period time.Time // the bill's month, day 1
	Due    int64     // total + adjustments
	Paid   int64     // the part payments cover
	Left   int64     // Due - Paid
}

// IsPaid is true when nothing is left; a 0 đ bill is paid.
func (b BillStatus) IsPaid() bool { return b.Left == 0 }

// Account is a contract's money: Balance > 0 is owed, < 0 is credit (FR-1).
type Account struct {
	Balance       int64
	Bills         []BillStatus // live bills, oldest first
	LastPaymentID string       // the newest payment or reversal; "" when none
}

// Owed is what is owed now, 0 with credit.
func (a Account) Owed() int64 { return max(a.Balance, 0) }

// Credit is the credit now, 0 when something is owed.
func (a Account) Credit() int64 { return max(-a.Balance, 0) }

// liveBills is every live bill with its adjustments, oldest first (FR-2); Owes repeats this order in SQL.
const liveBills = `SELECT b.id, b.period, b.total + coalesce((SELECT sum(a.amount) FROM adjustments a WHERE a.bill_id = b.id), 0)::bigint
	FROM bills b WHERE b.contract_id = $1 AND b.voided_at IS NULL ORDER BY b.period, b.issued_at, b.id`

// netPaid is payments less their reversals, less credit returned plus its reversals (row 10 DEC-2); Owes repeats it in SQL, and
// migration 13's payments trigger keeps it at 0 or more.
const netPaid = `coalesce(sum(CASE WHEN (p.kind = 'payment') = (p.reverses_id IS NULL) THEN p.amount ELSE -p.amount END), 0)::bigint`

// Load gives a contract's account. The balance and spread are worked out every time; nothing stores them (FR-1, FR-2).
func Load(ctx context.Context, tx pgx.Tx, contractID string) (Account, error) {
	var a Account
	var paid int64
	// From contracts, so a missing or other landlord's contract is NotFound rather than an empty account.
	err := tx.QueryRow(ctx, `SELECT `+netPaid+`,
			coalesce((SELECT id::text FROM payments WHERE contract_id = $1 ORDER BY id DESC LIMIT 1), '')
		FROM contracts c LEFT JOIN payments p ON p.contract_id = c.id WHERE c.id = $1 GROUP BY c.id`, contractID).Scan(&paid, &a.LastPaymentID)
	if err != nil {
		return a, missing(err)
	}
	rows, err := tx.Query(ctx, liveBills, contractID)
	if err != nil {
		return a, err
	}
	for rows.Next() {
		var b BillStatus
		if err := rows.Scan(&b.BillID, &b.Period, &b.Due); err != nil {
			rows.Close()
			return a, err
		}
		b.Period = fromDB(b.Period)
		a.Bills = append(a.Bills, b)
	}
	if err := rows.Err(); err != nil {
		return a, err
	}
	a.Balance = -paid
	left := max(paid, 0) // what the payments still cover, spread oldest first; never below 0 (row 10 FR-14)
	for i := range a.Bills {
		b := &a.Bills[i]
		b.Paid = min(left, max(b.Due, 0))
		b.Left = b.Due - b.Paid
		left -= b.Paid
		a.Balance += b.Due
	}
	return a, nil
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

// contract is the locked contract row as payments need it.
type contract struct {
	first  time.Time // the first app month (FR-4)
	closed bool      // cancelled or settled on paper (FR-13)
}

// lockContract locks the contract row, the only lock payments take (PLAN-06 §4 order: invoice, contract, bill).
func lockContract(ctx context.Context, tx pgx.Tx, id string) (contract, error) {
	var c contract
	var start, first time.Time
	err := tx.QueryRow(ctx, `SELECT c.start_date, s.first_period, c.cancelled_at IS NOT NULL OR contract_settled(c.id)
		FROM contracts c JOIN rental_setup s ON s.landlord_id = c.landlord_id WHERE c.id = $1 FOR UPDATE OF c`, id).
		Scan(&start, &first, &c.closed)
	if err != nil {
		return c, missing(err)
	}
	c.first = rental.FirstMonth(fromDB(first), fromDB(start))
	return c, nil
}

// stored is a payment row as the replay check needs it.
type stored struct {
	id, contractID, method, reverses, kind string
	amount                                 int64
	on                                     time.Time
}

// replayed finds the payment already written with requestID; found is false when there is none.
func replayed(ctx context.Context, tx pgx.Tx, requestID string) (p stored, found bool, err error) {
	err = tx.QueryRow(ctx, `SELECT id, contract_id, method, coalesce(reverses_id::text, ''), kind, amount, received_on
		FROM payments WHERE request_id = $1`, requestID).Scan(&p.id, &p.contractID, &p.method, &p.reverses, &p.kind, &p.amount, &p.on)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return p, false, nil
	case pgCode(err) == "22P02":
		return p, false, &Error{Reason: InvalidInput, Field: "request_id"}
	case err != nil:
		return p, false, err
	}
	p.on = fromDB(p.on)
	return p, true, nil
}

// insert writes one payment row; a request_id taken meanwhile is RequestReused.
func insert(ctx context.Context, tx pgx.Tx, requestID, contractID, method string, amount int64, on time.Time, reverses, entry any) (string, error) {
	var id string
	err := tx.QueryRow(ctx, `INSERT INTO payments (landlord_id, contract_id, amount, method, received_on, reverses_id, deposit_entry_id, request_id, recorded_by)
		VALUES (nullif(current_setting('app.landlord_id', true), '')::uuid, $1, $2, $3, $4::date, $5, $6, $7,
			nullif(current_setting('app.user_id', true), '')::uuid) RETURNING id`,
		contractID, amount, method, on.Format(time.DateOnly), reverses, entry, requestID).Scan(&id)
	if pgCode(err) == "23505" {
		return "", &Error{Reason: RequestReused}
	}
	return id, err
}

// Payment is a stored payment or reversal.
type Payment struct {
	ID, ContractID, Method string
	Kind                   string // KindPayment or KindCreditReturn (row 10)
	Amount                 int64
	ReceivedOn             time.Time
	ReversesID             string // a reversal names its payment
	ReversedBy             string // the reversal of this payment, "" when none
	DepositEntryID         string // a deposit payment's entry
	At                     time.Time
}

// List gives a contract's payments and reversals, newest first.
func List(ctx context.Context, tx pgx.Tx, contractID string) ([]Payment, error) {
	rows, err := tx.Query(ctx, `SELECT p.id, p.contract_id, p.method, p.kind, p.amount, p.received_on, coalesce(p.reverses_id::text, ''),
			coalesce((SELECT r.id::text FROM payments r WHERE r.reverses_id = p.id), ''), coalesce(p.deposit_entry_id::text, ''), p.at
		FROM payments p WHERE p.contract_id = $1 ORDER BY p.id DESC`, contractID)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Payment, error) {
		var p Payment
		err := r.Scan(&p.ID, &p.ContractID, &p.Method, &p.Kind, &p.Amount, &p.ReceivedOn, &p.ReversesID, &p.ReversedBy, &p.DepositEntryID, &p.At)
		p.ReceivedOn = fromDB(p.ReceivedOn)
		return p, err
	})
	return out, missing(err)
}

// NewPayment is one cash or transfer payment (FR-3 to FR-5). Confirmed is the credit (X) she confirmed; 0 when none.
type NewPayment struct {
	RequestID, ContractID, Method string
	Amount                        int64
	ReceivedOn                    time.Time
	Today                         time.Time // the server's date in Asia/Ho_Chi_Minh (FR-4)
	Confirmed                     int64
}

// Record saves a payment and returns its id; a replayed RequestID returns the original (FR-7).
func Record(ctx context.Context, tx pgx.Tx, p NewPayment) (string, error) {
	switch {
	case p.Amount < 1 || p.Amount > MaxAmount:
		return "", &Error{Reason: InvalidInput, Field: "amount"}
	case p.Method != MethodCash && p.Method != MethodTransfer: // deposit only through ApplyDeposit
		return "", &Error{Reason: InvalidInput, Field: "method"}
	case !isDate(p.ReceivedOn) || !isDate(p.Today):
		return "", &Error{Reason: InvalidInput, Field: "received_on"}
	}
	c, err := lockContract(ctx, tx, p.ContractID)
	if err != nil {
		return "", err
	}
	// The replay check comes first, before the credit confirmation, so a retry never asks again (FR-7).
	if old, found, err := replayed(ctx, tx, p.RequestID); err != nil || found {
		if err == nil && (old.contractID != p.ContractID || old.method != p.Method || old.amount != p.Amount ||
			!old.on.Equal(p.ReceivedOn) || old.reverses != "" || old.kind != KindPayment) {
			return "", &Error{Reason: RequestReused}
		}
		return old.id, err
	}
	if c.closed {
		return "", &Error{Reason: ContractClosed}
	}
	// Not after today; not before the first app month, except that today is always allowed (FR-4).
	if p.ReceivedOn.After(p.Today) || (p.ReceivedOn.Before(c.first) && !p.ReceivedOn.Equal(p.Today)) {
		return "", &Error{Reason: InvalidInput, Field: "received_on"}
	}
	a, err := Load(ctx, tx, p.ContractID)
	if err != nil {
		return "", err
	}
	if p.Amount > a.Owed() {
		if credit := p.Amount - a.Owed(); p.Confirmed != credit { // FR-5: X, and Y the credit after it
			return "", &Error{Reason: ConfirmCredit, Credit: credit, CreditAfter: p.Amount - a.Balance}
		}
	}
	return insert(ctx, tx, p.RequestID, p.ContractID, p.Method, p.Amount, p.ReceivedOn, nil, nil)
}

// Reverse records the one reversal of a payment, dated today, and returns its id. A deposit payment is reversed with its
// deposit entry (FR-8, FR-10).
func Reverse(ctx context.Context, tx pgx.Tx, requestID, paymentID string, today time.Time) (string, error) {
	if !isDate(today) {
		return "", &Error{Reason: InvalidInput, Field: "today"}
	}
	var contractID, entry string
	var reversal bool
	if err := tx.QueryRow(ctx, `SELECT contract_id, coalesce(deposit_entry_id::text, ''), reverses_id IS NOT NULL FROM payments WHERE id = $1`,
		paymentID).Scan(&contractID, &entry, &reversal); err != nil {
		return "", missing(err)
	}
	// A deposit payment goes back with its deposit entry (FR-10); a reversal of one falls through to NotReversible below.
	if entry != "" && !reversal {
		return ReverseApplication(ctx, tx, requestID, contractID, entry, today)
	}
	c, err := lockContract(ctx, tx, contractID)
	if err != nil {
		return "", err
	}
	if old, found, err := replayed(ctx, tx, requestID); err != nil || found {
		if err == nil && (old.contractID != contractID || old.reverses != paymentID) {
			return "", &Error{Reason: RequestReused}
		}
		return old.id, err
	}
	if c.closed {
		return "", &Error{Reason: ContractClosed}
	}
	t, err := target(ctx, tx, paymentID)
	if err != nil {
		return "", err
	}
	if err := keepsPaid(ctx, tx, contractID, t.amount); err != nil {
		return "", err
	}
	return insert(ctx, tx, requestID, contractID, t.method, t.amount, today, paymentID, nil)
}

// keepsPaid refuses a payment reversal of amount that would leave net paid below 0: credit it made was returned (row 10
// FR-14). The payments trigger refuses it too; this gives the reason.
func keepsPaid(ctx context.Context, tx pgx.Tx, contractID string, amount int64) error {
	var paid int64
	if err := tx.QueryRow(ctx, `SELECT `+netPaid+` FROM payments p WHERE p.contract_id = $1`, contractID).Scan(&paid); err != nil {
		return err
	}
	if paid-amount < 0 {
		return &Error{Reason: CreditReturned}
	}
	return nil
}

// target is a payment that can still be reversed: not a reversal, not reversed yet.
func target(ctx context.Context, tx pgx.Tx, paymentID string) (stored, error) {
	var p stored
	var reversed bool
	err := tx.QueryRow(ctx, `SELECT p.method, p.amount, coalesce(p.reverses_id::text, ''), coalesce(p.deposit_entry_id::text, ''),
			EXISTS (SELECT 1 FROM payments r WHERE r.reverses_id = p.id), p.kind
		FROM payments p WHERE p.id = $1`, paymentID).Scan(&p.method, &p.amount, &p.reverses, &p.id, &reversed, &p.kind)
	switch {
	case err != nil:
		return p, missing(err)
	case p.reverses != "" || p.kind != KindPayment: // a credit return is reversed by moveouts
		return p, &Error{Reason: NotReversible}
	case reversed:
		return p, &Error{Reason: AlreadyReversed}
	}
	return p, nil // p.id holds the deposit entry, "" for cash and transfer
}

// Application applies deposit money to the debt (FR-9). SeenHeld and SeenBalance are what the form showed.
type Application struct {
	RequestID, ContractID string
	Amount                int64
	Today                 time.Time
	SeenHeld, SeenBalance int64
}

// Offer is the amount the apply form fills in: the smaller of held and owed, 0 when nothing can be applied (FR-9).
func Offer(ctx context.Context, tx pgx.Tx, contractID string) (int64, error) {
	a, err := Load(ctx, tx, contractID)
	if err != nil {
		return 0, err
	}
	held, err := depositHeld(ctx, tx, contractID)
	return max(min(held, a.Owed()), 0), err
}

func depositHeld(ctx context.Context, tx pgx.Tx, contractID string) (n int64, err error) {
	err = tx.QueryRow(ctx, `SELECT deposit_held($1)`, contractID).Scan(&n)
	return n, err
}

// insertEntry writes one deposit entry with the form's request id; an id taken meanwhile is RequestReused.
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

// ApplyDeposit writes the applied deposit entry and its deposit payment and returns the payment's id.
func ApplyDeposit(ctx context.Context, tx pgx.Tx, a Application) (string, error) {
	switch {
	case a.Amount < 1 || a.Amount > MaxAmount:
		return "", &Error{Reason: InvalidInput, Field: "amount"}
	case !isDate(a.Today):
		return "", &Error{Reason: InvalidInput, Field: "today"}
	}
	c, err := lockContract(ctx, tx, a.ContractID)
	if err != nil {
		return "", err
	}
	// Replay first, before the seen figures, which the first attempt changed (FR-7).
	if old, found, err := replayed(ctx, tx, a.RequestID); err != nil || found {
		if err == nil && (old.contractID != a.ContractID || old.method != MethodDeposit || old.amount != a.Amount || old.reverses != "" ||
			old.kind != KindPayment) {
			return "", &Error{Reason: RequestReused}
		}
		return old.id, err
	}
	if c.closed {
		return "", &Error{Reason: ContractClosed}
	}
	held, err := depositHeld(ctx, tx, a.ContractID)
	if err != nil {
		return "", err
	}
	acct, err := Load(ctx, tx, a.ContractID)
	if err != nil {
		return "", err
	}
	switch {
	case held != a.SeenHeld || acct.Balance != a.SeenBalance:
		return "", &Error{Reason: Changed}
	case a.Amount > held:
		return "", &Error{Reason: AboveHeld}
	case a.Amount > acct.Owed():
		return "", &Error{Reason: AboveBalance}
	}
	entry, err := insertEntry(ctx, tx, a.RequestID, a.ContractID, "applied", a.Amount, a.Today, nil)
	if err != nil {
		return "", err
	}
	return insert(ctx, tx, a.RequestID, a.ContractID, MethodDeposit, a.Amount, a.Today, nil, entry)
}

// ReverseApplication reverses an applied deposit entry, named by its id, with its payment (FR-10), and returns the
// payment reversal's id.
func ReverseApplication(ctx context.Context, tx pgx.Tx, requestID, contractID, entryID string, today time.Time) (string, error) {
	if !isDate(today) {
		return "", &Error{Reason: InvalidInput, Field: "today"}
	}
	c, err := lockContract(ctx, tx, contractID)
	if err != nil {
		return "", err
	}
	var typ, paymentID string
	err = tx.QueryRow(ctx, `SELECT e.type, coalesce((SELECT p.id::text FROM payments p WHERE p.deposit_entry_id = e.id), '')
		FROM deposit_entries e WHERE e.id = $1 AND e.contract_id = $2`, entryID, contractID).Scan(&typ, &paymentID)
	if err != nil {
		return "", missing(err)
	}
	if old, found, err := replayed(ctx, tx, requestID); err != nil || found {
		if err == nil && (old.contractID != contractID || paymentID == "" || old.reverses != paymentID) {
			return "", &Error{Reason: RequestReused}
		}
		return old.id, err
	}
	if c.closed {
		return "", &Error{Reason: ContractClosed}
	}
	if typ != "applied" {
		return "", &Error{Reason: NotReversible}
	}
	t, err := target(ctx, tx, paymentID)
	if err != nil {
		return "", err
	}
	if err := keepsPaid(ctx, tx, contractID, t.amount); err != nil {
		return "", err
	}
	// Both reversals, linked, with the form's one request id; the pairing trigger checks them at commit.
	rev, err := insertEntry(ctx, tx, requestID, contractID, "reversal", t.amount, today, entryID)
	if err != nil {
		return "", err
	}
	return insert(ctx, tx, requestID, contractID, MethodDeposit, t.amount, today, paymentID, rev)
}

// Owing is one row of Who owes (FR-16).
type Owing struct {
	ContractID, RoomID, RoomName, BuildingID, BuildingName string
	Representative                                         string // today's, for the page only
	Balance                                                int64
	Oldest                                                 time.Time // the oldest unpaid bill's month
}

// Owes lists every open contract with a balance above 0: buildings by name, oldest unpaid month first, then room (FR-16).
func Owes(ctx context.Context, tx pgx.Tx, today time.Time) ([]Owing, error) {
	// The same balance and oldest-first spread as Load, for every open contract in one query.
	rows, err := tx.Query(ctx, `WITH due AS (
			SELECT b.contract_id, b.period, sum(b.total + coalesce((SELECT sum(a.amount) FROM adjustments a WHERE a.bill_id = b.id), 0))
				OVER (PARTITION BY b.contract_id ORDER BY b.period, b.issued_at, b.id) AS upto, -- due up to and including this bill
				b.total + coalesce((SELECT sum(a.amount) FROM adjustments a WHERE a.bill_id = b.id), 0) AS due
			FROM bills b WHERE b.voided_at IS NULL),
		paid AS (SELECT p.contract_id, `+netPaid+` AS paid FROM payments p GROUP BY p.contract_id),
		acct AS (SELECT d.contract_id, sum(d.due) - coalesce(min(p.paid), 0) AS balance,
				min(d.period) FILTER (WHERE d.upto > coalesce(p.paid, 0)) AS oldest
			FROM due d LEFT JOIN paid p USING (contract_id) GROUP BY d.contract_id)
		SELECT c.id, r.id, r.name, bl.id, bl.name, coalesce(t.full_name, ''), a.balance::bigint, a.oldest
		FROM acct a JOIN contracts c ON c.id = a.contract_id JOIN rooms r ON r.id = c.room_id JOIN buildings bl ON bl.id = r.building_id
		CROSS JOIN LATERAL (SELECT least($1::date, c.moved_out_on - 1) AS on_day) d -- a moved-out contract's last day (row 10 FR-12)
		LEFT JOIN contract_occupants o ON o.contract_id = c.id AND o.representative AND o.valid_from <= d.on_day
			AND (o.valid_to IS NULL OR o.valid_to > d.on_day)
		LEFT JOIN tenants t ON t.id = o.tenant_id
		WHERE a.balance > 0 AND c.cancelled_at IS NULL AND NOT contract_settled(c.id)
		ORDER BY bl.name, a.oldest, r.name, c.id`, today.Format(time.DateOnly))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Owing, error) {
		var o Owing
		err := r.Scan(&o.ContractID, &o.RoomID, &o.RoomName, &o.BuildingID, &o.BuildingName, &o.Representative, &o.Balance, &o.Oldest)
		o.Oldest = fromDB(o.Oldest)
		return o, err
	})
}

// HomeLine is Home's owes line (FR-17).
type HomeLine struct {
	Rooms int
	Total int64
}

// Home gives how many contracts owe and the total.
func Home(ctx context.Context, tx pgx.Tx, today time.Time) (HomeLine, error) {
	owes, err := Owes(ctx, tx, today)
	var h HomeLine
	for _, o := range owes {
		h.Rooms++
		h.Total += o.Balance
	}
	return h, err
}
