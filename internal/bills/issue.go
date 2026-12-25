package bills

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/cleonvoid/rent-rooms-management/internal/billing"
	"github.com/cleonvoid/rent-rooms-management/internal/db"
)

// Issue issues the bills of r, each invoice group in its own transaction, bills without electricity each alone (FR-15, FR-16).
// A retry with the same request id returns what that request issued and never issues a contract whose bill from it was voided.
func Issue(ctx context.Context, pool *pgxpool.Pool, landlordID, userID string, r IssueRequest) (IssueResult, error) {
	if !db.IsUUID(r.RequestID) || !isMonth(r.Month) {
		return IssueResult{}, &Error{Reason: InvalidInput}
	}
	seen := map[string]string{}
	for _, s := range r.Bills {
		if _, dup := seen[s.ContractID]; dup || !db.IsUUID(s.ContractID) {
			return IssueResult{}, &Error{Reason: InvalidInput, Field: "contract"}
		}
		seen[s.ContractID] = s.Fingerprint
	}
	// Group by a first look; each group is checked again under its locks.
	var groups [][]string
	err := db.InTx(ctx, pool, landlordID, userID, func(tx pgx.Tx) error {
		var other bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM bills WHERE request_id = $1 AND (period <> $2::date OR type <> 'monthly'))`,
			r.RequestID, r.Month.Format(time.DateOnly)).Scan(&other); err != nil {
			return err
		}
		if other {
			return &Error{Reason: RequestReused}
		}
		// Another landlord's contract is hidden by RLS: the whole request is NotFound, never a quiet skip.
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*)::int FROM contracts WHERE id = ANY($1::uuid[])`, slices.Collect(maps.Keys(seen))).Scan(&n); err != nil {
			return err
		}
		if n != len(seen) {
			return &Error{Reason: NotFound}
		}
		m, err := Preview(ctx, tx, r.Month)
		if err != nil {
			return err
		}
		byBuilding := map[string]int{}
		for _, id := range slices.Sorted(maps.Keys(seen)) {
			i := slices.IndexFunc(m.Bills, func(b Bill) bool { return b.ContractID == id })
			if i < 0 || !m.Bills[i].Electricity {
				groups = append(groups, []string{id}) // alone: a retry, a bill without electricity, or one that's gone
				continue
			}
			g, ok := byBuilding[m.Bills[i].BuildingID]
			if !ok {
				g = len(groups)
				byBuilding[m.Bills[i].BuildingID] = g
				groups = append(groups, nil)
			}
			groups[g] = append(groups[g], id)
		}
		return nil
	})
	if err != nil {
		return IssueResult{}, err
	}
	var out IssueResult
	for _, g := range groups {
		var res IssueResult
		if err := db.InTx(ctx, pool, landlordID, userID, func(tx pgx.Tx) error {
			var err error
			res, err = issueGroup(ctx, tx, userID, r, g, seen)
			return err
		}); err != nil {
			return out, err
		}
		out.Issued = append(out.Issued, res.Issued...)
		out.Skipped = append(out.Skipped, res.Skipped...)
	}
	return out, nil
}

// issueGroup issues one group under its locks: the building, the invoice row, then the contracts by id (PLAN-06 §4).
func issueGroup(ctx context.Context, tx pgx.Tx, userID string, r IssueRequest, group []string, seen map[string]string) (IssueResult, error) {
	var out IssueResult
	month := r.Month.Format(time.DateOnly)
	skip := func(c string, reason Reason) { out.Skipped = append(out.Skipped, Skip{ContractID: c, Reason: reason}) }

	// Locks first, so a concurrent tap with the same request id waits here and then sees what the first one did.
	var building string
	if err := tx.QueryRow(ctx, `SELECT building_id::text FROM contracts WHERE id = $1`, group[0]).Scan(&building); err != nil {
		return out, err
	}
	// The building first: with no invoice yet there is no invoice row to wait on, and its first save may come before the checks.
	if _, err := tx.Exec(ctx, `SELECT 1 FROM buildings WHERE id = $1 FOR NO KEY UPDATE`, building); err != nil {
		return out, err
	}
	if _, err := tx.Exec(ctx, `SELECT 1 FROM evn_invoices WHERE building_id = $1 AND period = $2::date FOR UPDATE`, building, month); err != nil {
		return out, err
	}
	if _, err := tx.Exec(ctx, `SELECT 1 FROM contracts WHERE id = ANY($1::uuid[]) ORDER BY id FOR UPDATE`, group); err != nil {
		return out, err
	}
	var other bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM bills WHERE request_id = $1 AND (period <> $2::date OR type <> 'monthly'))`, r.RequestID, month).Scan(&other); err != nil {
		return out, err
	}
	if other {
		return out, &Error{Reason: RequestReused}
	}
	// What this request already did: a retry returns it (FR-16).
	var todo []string
	for _, c := range group {
		var id string
		var voided bool
		err := tx.QueryRow(ctx, `SELECT id::text, voided_at IS NOT NULL FROM bills WHERE request_id = $1 AND contract_id = $2`,
			r.RequestID, c).Scan(&id, &voided)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			todo = append(todo, c)
		case err != nil:
			return out, err
		case voided:
			skip(c, Voided)
		default:
			out.Issued = append(out.Issued, id)
		}
	}
	if len(todo) == 0 {
		return out, nil
	}

	// Recalculate in new statements, after the locks, so a save, cancel or settle that committed first is seen.
	cs, err := toBill(ctx, tx, r.Month)
	if err != nil {
		return out, err
	}
	var batch []Bill
	for _, c := range todo {
		i := slices.IndexFunc(cs, func(x contract) bool { return x.id == c })
		if i < 0 {
			var live bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM bills WHERE contract_id = $1 AND period = $2::date AND voided_at IS NULL)`,
				c, month).Scan(&live); err != nil {
				return out, err
			}
			if live {
				skip(c, BillLive) // another request issued it meanwhile
			} else {
				skip(c, Settled) // cancelled or settled meanwhile
			}
			continue
		}
		b, err := calculate(ctx, tx, cs[i], r.Month)
		if err != nil {
			return out, err
		}
		if !b.Ready() || b.Fingerprint != seen[c] {
			skip(c, Changed)
			continue
		}
		batch = append(batch, b)
	}

	// The invoice check of the group as a whole: issued bills plus this batch (FR-11).
	var capUsed *Cap
	if slices.ContainsFunc(batch, func(b Bill) bool { return b.Electricity }) {
		charges, err := counted(ctx, tx, building, r.Month, batch)
		if err != nil {
			return out, err
		}
		c, err := checkCap(ctx, tx, building, r.Month, charges)
		if err != nil {
			return out, err
		}
		if c.Status != "" {
			for _, b := range batch {
				if b.Electricity {
					skip(b.ContractID, c.Status)
				}
			}
			batch = slices.DeleteFunc(batch, func(b Bill) bool { return b.Electricity })
		} else {
			capUsed = &c
		}
	}

	issuedAt := r.Now
	if issuedAt.IsZero() {
		issuedAt = time.Now()
	}
	for _, b := range batch {
		id, err := insertBill(ctx, tx, userID, r, b, capUsed, issuedAt)
		if err != nil {
			return out, err
		}
		out.Issued = append(out.Issued, id)
	}
	return out, nil
}

// snapshot is what issue freezes (FR-17): ids and numbers only, never a name.
type snapshot struct {
	Period      billing.Period `json:"period"`
	Lines       []snapLine     `json:"lines"`
	Readings    []snapReading  `json:"readings"`
	RoomCheck   *RoomCheck     `json:"room_check,omitempty"`
	AckID       string         `json:"acknowledgement_id,omitempty"`
	Comparison  []snapLine     `json:"comparison,omitempty"` // the room check's EVN comparison, line by line
	OverrideID  string         `json:"override_id,omitempty"`
	Override    string         `json:"override_reason,omitempty"`
	Unchecked   []Problem      `json:"unchecked,omitempty"` // a settlement's flat electricity issued "not checked", and why (row 10 FR-6)
	InvoiceID   string         `json:"invoice_id,omitempty"`
	InvoiceVer  int            `json:"invoice_version,omitempty"`
	InvoiceAmt  int64          `json:"invoice_amount,omitempty"`
	ReviewID    string         `json:"review_id,omitempty"`
	Fingerprint string         `json:"fingerprint"`
	ReplacesID  string         `json:"replaces_id,omitempty"`
}

type snapLine struct {
	Code       string            `json:"code"`
	FeeID      string            `json:"fee_id,omitempty"`
	FeeName    string            `json:"fee_name,omitempty"` // the landlord's fee name (FR-17), never a person's
	RuleID     string            `json:"rule_id,omitempty"`
	Quantity   string            `json:"quantity"`
	UnitPrice  int64             `json:"unit_price"`
	BeforeVAT  int64             `json:"before_vat"`
	VATBP      int               `json:"vat_bp"`
	Amount     int64             `json:"amount"`
	NormalRent int64             `json:"normal_rent,omitempty"`
	TariffID   string            `json:"tariff_id,omitempty"`
	VATRateID  string            `json:"vat_rate_id,omitempty"`
	VATWindow  *billing.Period   `json:"vat_window,omitempty"`
	Basis      *billing.Basis    `json:"basis,omitempty"`
	Tiers      []billing.TierRow `json:"tiers,omitempty"`
	Period     billing.Period    `json:"period"`
}

type snapReading struct {
	Kind            string `json:"kind"`
	PreviousID      string `json:"previous_id"`
	PreviousIsStart bool   `json:"previous_is_start"`
	NewID           string `json:"new_id"`
	Previous        *int64 `json:"previous"`
	New             *int64 `json:"new"`
	OldFinal        *int64 `json:"old_final,omitempty"`
	NewStart        *int64 `json:"new_start,omitempty"`
	Usage           int64  `json:"usage"`
}

// snapOf is one line as frozen, with its tariff and VAT detail when it was priced from the tariff.
func snapOf(l Line) snapLine {
	sl := snapLine{Code: l.Code, FeeID: l.FeeID, FeeName: l.FeeName, RuleID: l.RuleID, Quantity: l.Quantity, UnitPrice: l.UnitPrice,
		BeforeVAT: l.BeforeVAT, VATBP: l.VATBP, Amount: l.Amount, NormalRent: l.NormalRent, Period: l.src.Period}
	if l.src.TariffID != "" {
		w, basis := l.src.VATWindow, l.src.Basis
		sl.TariffID, sl.VATRateID, sl.VATWindow, sl.Basis, sl.Tiers = l.src.TariffID, l.src.VATRateID, &w, &basis, l.src.Tiers
	}
	return sl
}

// insertBill stores one bill with its lines and reading links in the transaction that created it (FR-17 to FR-19).
func insertBill(ctx context.Context, tx pgx.Tx, userID string, r IssueRequest, b Bill, c *Cap, issuedAt time.Time) (string, error) {
	month := r.Month.Format(time.DateOnly)
	typ := "monthly"
	var replaces *string
	if b.settlement {
		typ, c = "settlement", b.cap // a settlement replaces nothing (SPEC-10 §3)
	} else if err := tx.QueryRow(ctx, `SELECT id::text FROM bills x WHERE contract_id = $1 AND period = $2::date AND type = 'monthly'
		AND voided_at IS NOT NULL AND NOT EXISTS (SELECT 1 FROM bills y WHERE y.replaces_id = x.id) ORDER BY voided_at DESC, id DESC LIMIT 1`,
		b.ContractID, month).Scan(&replaces); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	s := snapshot{Period: b.Period, RoomCheck: b.RoomCheck, OverrideID: b.overrideID, Override: b.overrideReason, Fingerprint: b.Fingerprint,
		Unchecked: b.Unchecked}
	if replaces != nil {
		s.ReplacesID = *replaces
	}
	s.AckID = b.ackID
	if b.comparison != nil {
		for _, l := range b.comparison.Lines {
			s.Comparison = append(s.Comparison, snapOf(fromBilling(l, billing.Applied{})))
		}
	}
	if b.Electricity && c != nil && c.Invoice != nil {
		s.InvoiceID, s.InvoiceVer, s.InvoiceAmt, s.ReviewID = c.Invoice.ID, c.Invoice.Version, c.Invoice.Amount, c.ReviewID
	}
	for _, l := range b.Lines {
		s.Lines = append(s.Lines, snapOf(l))
	}
	for _, u := range b.used {
		s.Readings = append(s.Readings, snapReading{Kind: u.Kind, PreviousID: u.PreviousID, PreviousIsStart: u.PreviousIsStart, NewID: u.NewID,
			Previous: u.Previous, New: u.New, OldFinal: u.OldFinal, NewStart: u.NewStart, Usage: u.Usage})
	}
	snap, err := json.Marshal(s)
	if err != nil {
		return "", err
	}
	var id string
	if err := tx.QueryRow(ctx, `INSERT INTO bills (landlord_id, contract_id, period, type, total, snapshot, issued_at, issued_by, request_id, replaces_id)
		VALUES (nullif(current_setting('app.landlord_id', true), '')::uuid, $1, $2::date, $9, $3, $4, $5, $6, $7, $8) RETURNING id::text`,
		b.ContractID, month, b.Total, snap, issuedAt, userID, r.RequestID, replaces, typ).Scan(&id); err != nil {
		return "", err
	}
	for i, l := range b.Lines {
		var normal *int64
		if l.Overridden {
			normal = &l.NormalRent
		}
		if _, err := tx.Exec(ctx, `INSERT INTO bill_lines (landlord_id, bill_id, position, code, fee_id, charge_rule_id, quantity, unit_price,
			before_vat, vat_bp, amount, normal_rent)
			VALUES (nullif(current_setting('app.landlord_id', true), '')::uuid, $1, $2, $3, nullif($4, '')::uuid, nullif($5, '')::uuid, $6, $7, $8, $9, $10, $11)`,
			id, i+1, l.Code, l.FeeID, l.RuleID, l.Quantity, l.UnitPrice, l.BeforeVAT, l.VATBP, l.Amount, normal); err != nil {
			return "", err
		}
	}
	for _, u := range b.used {
		role := "previous"
		if u.PreviousIsStart {
			role = "start"
		}
		for _, link := range [][2]string{{u.PreviousID, role}, {u.NewID, "new"}} {
			if link[0] == "" {
				continue
			}
			if _, err := tx.Exec(ctx, `INSERT INTO bill_readings (landlord_id, bill_id, contract_id, reading_id, role)
				VALUES (nullif(current_setting('app.landlord_id', true), '')::uuid, $1, $2, $3, $4)`, id, b.ContractID, link[0], link[1]); err != nil {
				return "", err
			}
		}
	}
	return id, nil
}

// IssueSettlement stores a bill made by Settlement with the move-out's request id; only moveouts calls it, under its locks,
// after it rechecked the fingerprint (row 10 FR-8).
func IssueSettlement(ctx context.Context, tx pgx.Tx, userID, requestID string, b Bill) (string, error) {
	if !b.settlement {
		return "", &Error{Reason: InvalidInput}
	}
	m := billing.Date(b.Period.From.Year(), b.Period.From.Month(), 1)
	return insertBill(ctx, tx, userID, IssueRequest{RequestID: requestID, Month: m}, b, nil, time.Now())
}

// pending finds the bill of a contract for month, with the contract row locked first; NotFound when it has none to make, BillLive
// when its bill is issued.
func pending(ctx context.Context, tx pgx.Tx, contractID string, month time.Time) (Bill, error) {
	if !db.IsUUID(contractID) || !isMonth(month) {
		return Bill{}, &Error{Reason: NotFound}
	}
	var found bool
	if err := tx.QueryRow(ctx, `SELECT true FROM contracts WHERE id = $1 FOR UPDATE`, contractID).Scan(&found); errors.Is(err, pgx.ErrNoRows) {
		return Bill{}, &Error{Reason: NotFound}
	} else if err != nil {
		return Bill{}, err
	}
	var live bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM bills WHERE contract_id = $1 AND period = $2::date AND voided_at IS NULL)`,
		contractID, month.Format(time.DateOnly)).Scan(&live); err != nil {
		return Bill{}, err
	}
	if live {
		return Bill{}, &Error{Reason: BillLive}
	}
	cs, err := toBill(ctx, tx, month)
	if err != nil {
		return Bill{}, err
	}
	i := slices.IndexFunc(cs, func(c contract) bool { return c.id == contractID })
	if i < 0 {
		return Bill{}, &Error{Reason: NotFound}
	}
	return calculate(ctx, tx, cs[i], month)
}

// Acknowledge stores her acknowledgement of a flat charge above its comparison (FR-8), only with the amounts the bill has now.
func Acknowledge(ctx context.Context, tx pgx.Tx, contractID string, month time.Time, flat, comparison int64) error {
	b, err := pending(ctx, tx, contractID, month)
	if err != nil {
		return err
	}
	return AcknowledgeBill(ctx, tx, b, month, flat, comparison)
}

// AcknowledgeBill is Acknowledge for a bill just calculated under the contract's lock: a monthly one, or a settlement, whose
// comparison can be priced when the full month's is held (row 10 FR-6).
func AcknowledgeBill(ctx context.Context, tx pgx.Tx, b Bill, month time.Time, flat, comparison int64) error {
	if b.RoomCheck == nil || !b.RoomCheck.Higher || b.RoomCheck.Flat != flat || b.RoomCheck.Comparison != comparison {
		return &Error{Reason: Changed}
	}
	if b.RoomCheck.Acknowledged { // a double tap
		return nil
	}
	_, err := tx.Exec(ctx, `INSERT INTO room_check_acks (landlord_id, contract_id, period, flat_amount, comparison_amount, acked_by)
		VALUES (nullif(current_setting('app.landlord_id', true), '')::uuid, $1, $2::date, $3, $4, nullif(current_setting('app.user_id', true), '')::uuid)`,
		b.ContractID, month.Format(time.DateOnly), flat, comparison)
	return err
}

// SetOverride sets the rent of one contract and month before issuing (FR-14), replacing an earlier one.
func SetOverride(ctx context.Context, tx pgx.Tx, contractID string, month time.Time, amount int64, reason string) error {
	if !slices.Contains([]string{OverrideAgreedDiscount, OverridePartialMonth, OverrideOther}, reason) {
		return &Error{Reason: InvalidInput, Field: "reason"}
	}
	if amount < 0 || amount > 1_000_000_000 {
		return &Error{Reason: InvalidInput, Field: "amount"}
	}
	if _, err := pending(ctx, tx, contractID, month); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM rent_overrides WHERE contract_id = $1 AND period = $2::date`, contractID, month.Format(time.DateOnly)); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO rent_overrides (landlord_id, contract_id, period, amount, reason)
		VALUES (nullif(current_setting('app.landlord_id', true), '')::uuid, $1, $2::date, $3, $4)`, contractID, month.Format(time.DateOnly), amount, reason)
	return err
}

// RemoveOverride removes it.
func RemoveOverride(ctx context.Context, tx pgx.Tx, contractID string, month time.Time) error {
	if _, err := pending(ctx, tx, contractID, month); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM rent_overrides WHERE contract_id = $1 AND period = $2::date`, contractID, month.Format(time.DateOnly))
	return err
}

// SetReconciliationDate stores the date she and the renter agreed the readings (FR-9). It never releases a bill.
func SetReconciliationDate(ctx context.Context, tx pgx.Tx, contractID string, month, date time.Time) error {
	if _, err := pending(ctx, tx, contractID, month); err != nil {
		return err
	}
	w := billing.VATWindow(billing.Period{From: month, To: month.AddDate(0, 1, 0)})
	d := billing.Date(date.Year(), date.Month(), date.Day())
	if !date.Equal(d) || d.Before(w.From) || !d.Before(w.To) {
		return &Error{Reason: OutsideWindow}
	}
	_, err := tx.Exec(ctx, `INSERT INTO reconciliation_dates (landlord_id, contract_id, period, agreed_on, entered_by)
		VALUES (nullif(current_setting('app.landlord_id', true), '')::uuid, $1, $2::date, $3::date, nullif(current_setting('app.user_id', true), '')::uuid)`,
		contractID, month.Format(time.DateOnly), d.Format(time.DateOnly))
	return err
}

// Load gives one stored bill with its lines and adjustments.
func Load(ctx context.Context, tx pgx.Tx, billID string) (Issued, error) {
	if !db.IsUUID(billID) {
		return Issued{}, &Error{Reason: NotFound}
	}
	var b Issued
	var period time.Time
	var voidedAt *time.Time
	var reason, replaces *string
	var start time.Time
	err := tx.QueryRow(ctx, `SELECT b.id::text, b.contract_id::text, r.name, b.period, c.start_date, b.total, b.issued_at, b.voided_at, b.void_reason,
			b.replaces_id::text
		FROM bills b JOIN contracts c ON c.id = b.contract_id JOIN rooms r ON r.id = c.room_id WHERE b.id = $1`, billID).
		Scan(&b.ID, &b.ContractID, &b.RoomName, &period, &start, &b.Total, &b.IssuedAt, &voidedAt, &reason, &replaces)
	if errors.Is(err, pgx.ErrNoRows) {
		return Issued{}, &Error{Reason: NotFound}
	}
	if err != nil {
		return Issued{}, err
	}
	m := billing.Date(period.Year(), period.Month(), 1)
	b.Period = billing.Period{From: later(m, billing.Date(start.Year(), start.Month(), start.Day())), To: m.AddDate(0, 1, 0)} // FR-2
	if voidedAt != nil {
		b.VoidedAt = *voidedAt
	}
	if reason != nil {
		b.VoidReason = *reason
	}
	if replaces != nil {
		b.ReplacesID = *replaces
	}
	rows, err := tx.Query(ctx, `SELECT l.code, coalesce(l.fee_id::text, ''), coalesce(l.charge_rule_id::text, ''), coalesce(f.name, ''),
			coalesce(f.kind = 'electricity', false), l.quantity, l.unit_price, l.before_vat, l.vat_bp, l.amount, l.normal_rent
		FROM bill_lines l LEFT JOIN fees f ON f.id = l.fee_id WHERE l.bill_id = $1 ORDER BY l.position`, billID)
	if err != nil {
		return Issued{}, err
	}
	if b.Lines, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Line, error) {
		var l Line
		var normal *int64
		err := r.Scan(&l.Code, &l.FeeID, &l.RuleID, &l.FeeName, &l.Electricity, &l.Quantity, &l.UnitPrice, &l.BeforeVAT, &l.VATBP, &l.Amount, &normal)
		if normal != nil {
			l.NormalRent, l.Overridden = *normal, true
		}
		return l, err
	}); err != nil {
		return Issued{}, err
	}
	rows, err = tx.Query(ctx, `SELECT id::text, bill_id::text, reason, amount, at FROM adjustments WHERE bill_id = $1 ORDER BY at, id`, billID)
	if err != nil {
		return Issued{}, err
	}
	b.Adjustments, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Adjustment, error) {
		var a Adjustment
		return a, r.Scan(&a.ID, &a.BillID, &a.Reason, &a.Amount, &a.At)
	})
	return b, err
}
