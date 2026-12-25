package bills

import (
	"context"
	"errors"
	"maps"
	"regexp"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/cleonvoid/rent-rooms-management/internal/billing"
	"github.com/cleonvoid/rent-rooms-management/internal/rental"
)

var uuidRE = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func isMonth(m time.Time) bool {
	return m.Location() == billing.VN && m.Equal(billing.Date(m.Year(), m.Month(), 1))
}

const invoiceColumns = `SELECT id::text, building_id::text, period, kwh, amount, version FROM evn_invoices `

func scanInvoice(row pgx.Row) (Invoice, error) {
	var inv Invoice
	err := row.Scan(&inv.ID, &inv.BuildingID, &inv.Month, &inv.KWh, &inv.Amount, &inv.Version)
	inv.Month = billing.Date(inv.Month.Year(), inv.Month.Month(), 1)
	return inv, err
}

// SaveInvoice enters or corrects a building's invoice (FR-10). A first entry (Version 0) when one exists, or a correction of a
// version that is no longer current, is Stale with the current invoice. The row is locked first (PLAN-06 §4).
func SaveInvoice(ctx context.Context, tx pgx.Tx, e InvoiceEdit) (Invoice, error) {
	switch {
	case !uuidRE.MatchString(e.BuildingID) || !isMonth(e.Month):
		return Invoice{}, &Error{Reason: NotFound}
	case e.KWh < 0 || e.KWh > 100_000_000:
		return Invoice{}, &Error{Reason: InvalidInput, Field: "kwh"}
	case e.Amount < 1 || e.Amount > 10_000_000_000:
		return Invoice{}, &Error{Reason: InvalidInput, Field: "amount"}
	case e.Version < 0:
		return Invoice{}, &Error{Reason: InvalidInput, Field: "version"}
	}
	// Another landlord's building is hidden by RLS: NotFound, whatever the version. So is a month before the first period.
	setup, ok, err := rental.LoadSetup(ctx, tx)
	if err != nil {
		return Invoice{}, err
	}
	if !ok || e.Month.Before(setup.FirstPeriod) {
		return Invoice{}, &Error{Reason: NotFound}
	}
	var found bool
	if err := tx.QueryRow(ctx, `SELECT true FROM buildings WHERE id = $1`, e.BuildingID).Scan(&found); errors.Is(err, pgx.ErrNoRows) {
		return Invoice{}, &Error{Reason: NotFound}
	} else if err != nil {
		return Invoice{}, err
	}
	month := e.Month.Format(time.DateOnly)
	if e.Version == 0 {
		// A concurrent first save waits on the conflict, then gets the committed row: one row, the other is Stale.
		var inserted bool
		var inv Invoice
		err := tx.QueryRow(ctx, `INSERT INTO evn_invoices (landlord_id, building_id, period, kwh, amount)
			VALUES (nullif(current_setting('app.landlord_id', true), '')::uuid, $1, $2::date, $3, $4)
			ON CONFLICT (landlord_id, building_id, period) DO SELECT FOR UPDATE
			RETURNING old.id IS NULL, id::text, building_id::text, period, kwh, amount, version`, e.BuildingID, month, e.KWh, e.Amount).
			Scan(&inserted, &inv.ID, &inv.BuildingID, &inv.Month, &inv.KWh, &inv.Amount, &inv.Version)
		if pgCode(err) == "23503" {
			return Invoice{}, &Error{Reason: NotFound}
		}
		if err != nil {
			return Invoice{}, err
		}
		inv.Month = e.Month
		if !inserted {
			return inv, &Error{Reason: Stale}
		}
		return inv, nil
	}
	cur, err := scanInvoice(tx.QueryRow(ctx, invoiceColumns+`WHERE building_id = $1 AND period = $2::date FOR UPDATE`, e.BuildingID, month))
	if errors.Is(err, pgx.ErrNoRows) {
		return Invoice{}, &Error{Reason: Stale}
	}
	if err != nil {
		return Invoice{}, err
	}
	if cur.Version != e.Version {
		return cur, &Error{Reason: Stale}
	}
	return scanInvoice(tx.QueryRow(ctx, `UPDATE evn_invoices SET kwh = $2, amount = $3, version = version + 1 WHERE id = $1
		RETURNING id::text, building_id::text, period, kwh, amount, version`, cur.ID, e.KWh, e.Amount))
}

// Review stores a mixed-building review and returns its id (FR-12). Seen must be exactly the counted charges now, Covered must
// judge every unclear charge and nothing else, and Version must be the invoice's current one.
func Review(ctx context.Context, tx pgx.Tx, r ReviewInput) (string, error) {
	if !slices.Contains([]string{BasisOwnEVNContract, BasisFamilyPointB, BasisCheckedWithEVN, BasisOtherChecked}, r.Basis) {
		return "", &Error{Reason: InvalidInput, Field: "basis"}
	}
	if !uuidRE.MatchString(r.InvoiceID) {
		return "", &Error{Reason: NotFound}
	}
	inv, err := scanInvoice(tx.QueryRow(ctx, invoiceColumns+`WHERE id = $1 FOR UPDATE`, r.InvoiceID))
	if errors.Is(err, pgx.ErrNoRows) {
		return "", &Error{Reason: NotFound}
	}
	if err != nil {
		return "", err
	}
	if inv.Version != r.Version {
		return "", &Error{Reason: Stale}
	}
	cs, err := toBill(ctx, tx, inv.Month)
	if err != nil {
		return "", err
	}
	var pending []Bill
	for _, c := range cs {
		if c.buildingID != inv.BuildingID {
			continue
		}
		b, err := calculate(ctx, tx, c, inv.Month)
		if err != nil {
			return "", err
		}
		pending = append(pending, b)
	}
	charges, err := counted(ctx, tx, inv.BuildingID, inv.Month, pending)
	if err != nil {
		return "", err
	}
	now := map[string]int64{}
	for _, c := range charges {
		now[c.ContractID] = c.Amount
	}
	if !maps.Equal(now, r.Seen) {
		return "", &Error{Reason: Changed}
	}
	// Only where FR-11 asks for one: total above the invoice, covered at or below it, and some charge unclear.
	var total, cov int64
	unclear := false
	for _, c := range charges {
		total += c.Amount
		if c.Covered {
			cov += c.Amount
		} else {
			unclear = true
		}
	}
	if total <= inv.Amount || cov > inv.Amount || !unclear {
		return "", &Error{Reason: Changed}
	}
	for id := range r.Covered {
		i := slices.IndexFunc(charges, func(c Charge) bool { return c.ContractID == id })
		if i < 0 || charges[i].Covered {
			return "", &Error{Reason: NotCovered}
		}
	}
	for _, c := range charges {
		if _, judged := r.Covered[c.ContractID]; !c.Covered && !judged {
			return "", &Error{Reason: InvalidInput, Field: "covered"}
		}
	}
	var id string
	if err := tx.QueryRow(ctx, `INSERT INTO invoice_reviews (landlord_id, invoice_id, invoice_version, basis, reviewed_by)
		VALUES (nullif(current_setting('app.landlord_id', true), '')::uuid, $1, $2, $3, nullif(current_setting('app.user_id', true), '')::uuid)
		RETURNING id::text`, inv.ID, inv.Version, r.Basis).Scan(&id); err != nil {
		return "", err
	}
	for _, c := range charges {
		if _, err := tx.Exec(ctx, `INSERT INTO invoice_review_items (landlord_id, review_id, contract_id, amount, covered)
			VALUES (nullif(current_setting('app.landlord_id', true), '')::uuid, $1, $2, $3, $4)`,
			id, c.ContractID, c.Amount, c.Covered || r.Covered[c.ContractID]); err != nil {
			return "", err
		}
	}
	return id, nil
}

// counted is the electricity charges under a building's invoice for month (FR-11): the live issued bills, and the pending bills
// with electricity whose only problems are invoice ones (pending carries no invoice problem yet).
func counted(ctx context.Context, tx pgx.Tx, buildingID string, month time.Time, pending []Bill) ([]Charge, error) {
	rows, err := tx.Query(ctx, `SELECT b.id::text, b.contract_id::text, sum(l.amount)::bigint
		FROM bills b JOIN contracts c ON c.id = b.contract_id JOIN bill_lines l ON l.bill_id = b.id
		JOIN fees f ON f.id = l.fee_id AND f.kind = 'electricity'
		WHERE c.building_id = $1 AND b.period = $2::date AND b.voided_at IS NULL
		GROUP BY b.id, b.contract_id HAVING sum(l.amount) > 0`, buildingID, month.Format(time.DateOnly))
	if err != nil {
		return nil, err
	}
	charges, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Charge, error) {
		var c Charge
		return c, r.Scan(&c.BillID, &c.ContractID, &c.Amount)
	})
	if err != nil {
		return nil, err
	}
	for _, b := range pending {
		if b.BuildingID != buildingID || !b.Electricity || !b.Ready() {
			continue
		}
		c := Charge{ContractID: b.ContractID}
		for _, l := range b.Lines {
			if l.Electricity {
				c.Amount += l.Amount
			}
		}
		charges = append(charges, c)
	}
	for i := range charges {
		if charges[i].Covered, err = covered(ctx, tx, charges[i].ContractID, month); err != nil {
			return nil, err
		}
	}
	return charges, nil
}

// covered: the EVN facts on the period's last day say student or worker with no direct supplier contract (DEC-1). A
// settlement's period ends at the move-out (row 10 FR-7).
func covered(ctx context.Context, tx pgx.Tx, contractID string, month time.Time) (bool, error) {
	p := billing.Period{From: month, To: month.AddDate(0, 1, 0)}
	var out *time.Time
	if err := tx.QueryRow(ctx, `SELECT moved_out_on FROM contracts WHERE id = $1`, contractID).Scan(&out); err != nil {
		return false, err
	}
	if out != nil {
		if d := billing.Date(out.Year(), out.Month(), out.Day()); d.After(month) && d.Before(p.To) {
			p.To = d
		}
	}
	r, err := billing.LoadRoom(ctx, tx, contractID, p)
	if err != nil {
		return false, err
	}
	return (r.Category == billing.Student || r.Category == billing.Worker) && r.DirectSupplier != nil && !*r.DirectSupplier, nil
}

// checkCap is the invoice check of one building (FR-11, FR-12). Equal passes.
func checkCap(ctx context.Context, tx pgx.Tx, buildingID string, month time.Time, charges []Charge) (Cap, error) {
	c := Cap{BuildingID: buildingID, Charges: charges}
	for _, ch := range charges {
		c.Total += ch.Amount
		if ch.Covered {
			c.Covered += ch.Amount
		}
	}
	inv, err := scanInvoice(tx.QueryRow(ctx, invoiceColumns+`WHERE building_id = $1 AND period = $2::date`, buildingID, month.Format(time.DateOnly)))
	if errors.Is(err, pgx.ErrNoRows) {
		c.Status = InvoiceMissing
		return c, nil
	}
	if err != nil {
		return c, err
	}
	c.Invoice = &inv
	block := func() Cap {
		if c.Covered > inv.Amount {
			c.Status, c.Excess = InvoiceExcess, c.Covered-inv.Amount
		}
		return c
	}
	if c.Covered > inv.Amount || c.Total <= inv.Amount {
		return block(), nil
	}
	// Some charge is unclear and the total is above: a review that saw exactly these charges and this version decides.
	rows, err := tx.Query(ctx, `SELECT r.id::text, r.invoice_version, i.contract_id::text, i.amount, i.covered
		FROM invoice_reviews r JOIN invoice_review_items i ON i.review_id = r.id
		WHERE r.id = (SELECT id FROM invoice_reviews WHERE invoice_id = $1 ORDER BY reviewed_at DESC, id DESC LIMIT 1)`, inv.ID)
	if err != nil {
		return c, err
	}
	type item struct {
		review   string
		version  int
		contract string
		amount   int64
		covered  bool
	}
	items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (item, error) {
		var it item
		return it, r.Scan(&it.review, &it.version, &it.contract, &it.amount, &it.covered)
	})
	if err != nil {
		return c, err
	}
	if len(items) == 0 {
		c.Status = InvoiceReviewNeeded
		return c, nil
	}
	want := map[string]int64{}
	for _, ch := range charges {
		want[ch.ContractID] = ch.Amount
	}
	// Only the latest review counts, so a superseded one can't apply again when amounts return to what it saw.
	saw, cov := map[string]int64{}, int64(0)
	for _, it := range items {
		saw[it.contract] = it.amount
		if it.covered {
			cov += it.amount
		}
	}
	if items[0].version == inv.Version && maps.Equal(saw, want) {
		c.ReviewID, c.Covered = items[0].review, cov
		return block(), nil
	}
	c.Status = InvoiceReviewStale
	return c, nil
}

// applyCaps adds the invoice check of every building with an electricity charge to m, and its problem to the bills it holds.
func applyCaps(ctx context.Context, tx pgx.Tx, m *Month) error {
	var buildings []string
	for _, b := range m.Bills {
		if b.Electricity && !slices.Contains(buildings, b.BuildingID) {
			buildings = append(buildings, b.BuildingID)
		}
	}
	rows, err := tx.Query(ctx, `SELECT DISTINCT c.building_id::text FROM bills b JOIN contracts c ON c.id = b.contract_id
		JOIN bill_lines l ON l.bill_id = b.id JOIN fees f ON f.id = l.fee_id AND f.kind = 'electricity'
		WHERE b.period = $1::date AND b.voided_at IS NULL AND l.amount > 0`, m.Month.Format(time.DateOnly))
	if err != nil {
		return err
	}
	issued, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, id := range issued {
		if !slices.Contains(buildings, id) {
			buildings = append(buildings, id)
		}
	}
	for _, id := range buildings {
		charges, err := counted(ctx, tx, id, m.Month, m.Bills)
		if err != nil {
			return err
		}
		c, err := checkCap(ctx, tx, id, m.Month, charges)
		if err != nil {
			return err
		}
		m.Caps = append(m.Caps, c)
		if c.Status == "" {
			continue
		}
		for i := range m.Bills { // a bill waits as a whole (DEC-5)
			if b := &m.Bills[i]; b.BuildingID == id && b.Electricity {
				b.Problems = append(b.Problems, Problem{Reason: c.Status})
			}
		}
	}
	return nil
}

func pgCode(err error) string {
	var pe interface{ SQLState() string }
	if errors.As(err, &pe) {
		return pe.SQLState()
	}
	return ""
}
