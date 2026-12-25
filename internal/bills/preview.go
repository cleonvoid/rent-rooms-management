package bills

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"math/big"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/cleonvoid/rent-rooms-management/internal/billing"
	"github.com/cleonvoid/rent-rooms-management/internal/readings"
	"github.com/cleonvoid/rent-rooms-management/internal/rental"
)

// contract is one contract of FR-1 for a month.
type contract struct {
	id, roomID, roomName, buildingID, buildingName string
	start                                          time.Time
	moveOut                                        time.Time   // a settlement's move-out date (row 10); zero for a monthly bill
	deductions                                     []Deduction // a settlement's deductions
}

// Preview calculates every bill of month and its invoice checks, and saves nothing (FR-1 to FR-13). A month before the first period, or before
// setup, is NotFound.
func Preview(ctx context.Context, tx pgx.Tx, month time.Time) (Month, error) {
	cs, err := toBill(ctx, tx, month)
	if err != nil {
		return Month{}, err
	}
	out := Month{Month: month}
	for _, c := range cs {
		b, err := calculate(ctx, tx, c, month)
		if err != nil {
			return Month{}, err
		}
		out.Bills = append(out.Bills, b)
	}
	if err := applyCaps(ctx, tx, &out); err != nil { // before sorting: invoice problems make ready bills wait
		return Month{}, err
	}
	if out.Issued, err = issuedWhere(ctx, tx, `b.period = $1::date ORDER BY b.issued_at, r.name`, month.Format(time.DateOnly)); err != nil {
		return Month{}, err
	}
	names := map[string]string{}
	for _, c := range cs {
		names[c.buildingID] = c.buildingName
	}
	// Problems first, then ready; each by building and room (FR-13).
	slices.SortStableFunc(out.Bills, func(a, b Bill) int {
		return cmp.Or(billing.TrueFirst(!a.Ready(), !b.Ready()), cmp.Compare(names[a.BuildingID], names[b.BuildingID]),
			cmp.Compare(a.BuildingID, b.BuildingID), cmp.Compare(a.RoomName, b.RoomName), cmp.Compare(a.ContractID, b.ContractID))
	})
	return out, nil
}

// toBill lists the contracts of FR-1 for month that have no live bill yet.
func toBill(ctx context.Context, tx pgx.Tx, month time.Time) ([]contract, error) {
	setup, ok, err := rental.LoadSetup(ctx, tx)
	if err != nil {
		return nil, err
	}
	if !ok || month.Location() != billing.VN || !month.Equal(billing.Date(month.Year(), month.Month(), 1)) || month.Before(setup.FirstPeriod) {
		return nil, &Error{Reason: NotFound}
	}
	next := month.AddDate(0, 1, 0).Format(time.DateOnly)
	// The move-out month is never billed here (FR-2, row 10); a paper-settled contract is closed (DEC-6).
	rows, err := tx.Query(ctx, `SELECT c.id::text, c.room_id::text, r.name, c.building_id::text, b.name, c.start_date
		FROM contracts c JOIN rooms r ON r.id = c.room_id JOIN buildings b ON b.id = c.building_id
		WHERE c.cancelled_at IS NULL AND NOT contract_settled(c.id) AND c.start_date < $1::date
		  AND (c.moved_out_on IS NULL OR c.moved_out_on >= $1::date)
		  AND NOT EXISTS (SELECT 1 FROM bills x WHERE x.contract_id = c.id AND x.period = $2::date AND x.voided_at IS NULL)`,
		next, month.Format(time.DateOnly))
	if err != nil {
		return nil, err
	}
	cs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (contract, error) {
		var c contract
		err := r.Scan(&c.id, &c.roomID, &c.roomName, &c.buildingID, &c.buildingName, &c.start)
		c.start = billing.Date(c.start.Year(), c.start.Month(), c.start.Day())
		return c, err
	})
	if err != nil {
		return nil, err
	}
	// Not before the contract's first app month (SPEC-05 FR-1).
	return slices.DeleteFunc(cs, func(c contract) bool {
		return month.Before(later(billing.Date(c.start.Year(), c.start.Month(), 1), setup.FirstPeriod))
	}), nil
}

// calculate is one contract's bill for month (FR-2 to FR-9).
func calculate(ctx context.Context, tx pgx.Tx, c contract, month time.Time) (Bill, error) {
	p := billing.Period{From: later(month, c.start), To: month.AddDate(0, 1, 0)}
	if !c.moveOut.IsZero() && c.moveOut.Before(p.To) {
		p.To = c.moveOut // per_person and per_vehicle count on D − 1; per_room stays full price (row 10 FR-2)
	}
	b := Bill{ContractID: c.id, RoomID: c.roomID, RoomName: c.roomName, BuildingID: c.buildingID, Period: p, Priced: true}
	problem := func(r Reason, kind string, detail billing.Reason) {
		b.Problems = append(b.Problems, Problem{Reason: r, Kind: kind, Detail: detail})
	}
	h := sha256.New()
	fmt.Fprintf(h, "%s|%s|", c.id, p.From.Format(time.DateOnly))
	if !c.moveOut.IsZero() {
		fmt.Fprintf(h, "out:%s|", c.moveOut.Format(time.DateOnly))
	}

	// Rent (FR-3, FR-14).
	var rent *int64
	if err := tx.QueryRow(ctx, `SELECT rent FROM contract_rents WHERE contract_id = $1 AND daterange(valid_from, valid_to) @> $2::date`,
		c.id, p.From.Format(time.DateOnly)).Scan(&rent); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Bill{}, err
	}
	if rent == nil {
		problem(NoRent, "", "")
		b.Priced = false
	} else {
		l, err := billing.Rent(month, *rent, c.start, c.moveOut)
		if err != nil {
			return Bill{}, err
		}
		line := fromBilling(l, billing.Applied{})
		var override *int64
		if err := tx.QueryRow(ctx, `SELECT id::text, amount, reason FROM rent_overrides WHERE contract_id = $1 AND period = $2::date`,
			c.id, month.Format(time.DateOnly)).Scan(&b.overrideID, &override, &b.overrideReason); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return Bill{}, err
		}
		if override != nil {
			line.NormalRent, line.BeforeVAT, line.Amount = line.Amount, *override, *override
			line.Overridden, line.OverrideReason = true, b.overrideReason
		}
		b.Lines = append(b.Lines, line)
	}

	rules, err := billing.LoadRules(ctx, tx, c.roomID, month)
	if err != nil {
		return Bill{}, err
	}
	var people, vehicles []billing.Count
	if slices.ContainsFunc(rules, func(a billing.Applied) bool { return a.Rule.Method == "per_person" || a.Rule.Method == "per_vehicle" }) {
		if people, vehicles, err = billing.LoadCounts(ctx, tx, c.id); err != nil {
			return Bill{}, err
		}
	}
	var room *billing.Room
	loadRoom := func() (billing.Room, error) {
		if room == nil {
			r, err := billing.LoadRoom(ctx, tx, c.id, p)
			if err != nil {
				return billing.Room{}, err
			}
			room = &r
		}
		return *room, nil
	}
	// The comparison for usage kWh, or the reason it is held or refused. Rates are loaded here: a refusal is a hold reason too.
	compare := func(kwh int64) (billing.Priced, billing.Reason, error) {
		r, err := loadRoom()
		if err != nil {
			return billing.Priced{}, "", err
		}
		rates, err := billing.LoadRates(ctx, tx, p)
		if reason, ok := refusal(err); ok {
			return billing.Priced{}, reason, nil
		} else if err != nil {
			return billing.Priced{}, "", err
		}
		// No reconciliation date goes in: until Q-18 it never releases a bill (FR-9).
		priced, err := billing.Compare(billing.Metered{Period: p, KWh: kwh}, r, rates)
		if reason, ok := refusal(err); ok {
			return billing.Priced{}, reason, nil
		} else if err != nil {
			return billing.Priced{}, "", err
		}
		if priced.Hold == billing.VATDateUnconfirmed {
			b.VATPreview, b.VATUncovered = priced.Preview, priced.Uncovered
		}
		return priced, priced.Hold, nil
	}

	for _, a := range rules {
		if a.Source == billing.SourceNone {
			continue
		}
		price := int64(0)
		if a.Rule.Price != nil {
			price = *a.Rule.Price
		}
		var lines []billing.Line
		switch a.Rule.Method {
		case "metered_flat", "metered_tiered":
			use, err := readings.Usage(ctx, tx, c.id, a.Kind, month)
			if err != nil {
				return Bill{}, err
			}
			fmt.Fprintf(h, "%s:%v:%v:%v:%v|", a.Kind, val(use.Previous), val(use.New), val(use.OldFinal), val(use.NewStart))
			b.used = append(b.used, used{Kind: a.Kind, PreviousID: use.PreviousID, NewID: use.NewID, PreviousIsStart: use.PreviousIsStart,
				Previous: use.Previous, New: use.New, OldFinal: use.OldFinal, NewStart: use.NewStart, Usage: use.Usage})
			if use.Problem != "" {
				problem(Reason(use.Problem), a.Kind, "")
				b.Priced = false
				continue
			}
			if a.Rule.Method == "metered_tiered" { // the comparison is the charge (SPEC-02 DEC-5): no room check
				priced, hold, err := compare(use.Usage)
				if err != nil {
					return Bill{}, err
				}
				if hold != "" {
					problem(Rule, a.Kind, hold)
					b.Priced = false
					continue
				}
				lines = priced.Lines
				break
			}
			l, err := billing.FlatLine(p, use.Usage, price)
			if reason, ok := refusal(err); ok {
				problem(Rule, a.Kind, reason)
				b.Priced = false
				continue
			} else if err != nil {
				return Bill{}, err
			}
			lines = []billing.Line{l}
			if a.Kind == "electricity" && l.Amount > 0 { // the room check (FR-7, FR-8); 0 đ can't be above any comparison
				priced, hold, err := compare(use.Usage)
				if err != nil {
					return Bill{}, err
				}
				if hold != "" {
					problem(ComparisonHeld, a.Kind, hold)
					break
				}
				rc, err := billing.RoomCheck(l.Amount, priced)
				if err != nil {
					return Bill{}, err
				}
				b.RoomCheck = &RoomCheck{Flat: rc.Flat, Comparison: rc.Comparison, Excess: rc.Excess, Higher: rc.Higher}
				b.comparison = &priced
				if rc.Higher {
					if b.ackID, err = acknowledged(ctx, tx, c.id, month, rc.Flat, rc.Comparison); err != nil {
						return Bill{}, err
					}
					b.RoomCheck.Acknowledged = b.ackID != ""
					if !b.RoomCheck.Acknowledged {
						problem(RoomCheckUnacked, a.Kind, "")
					}
				}
			}
		default:
			var l billing.Line
			switch a.Rule.Method {
			case "per_room": // full price in the move-in month too (DEC-3)
				l, err = billing.RoomLine(p, price)
			case "per_person":
				l, err = billing.PerPersonLine(p, price, people)
			case "per_vehicle":
				l, err = billing.PerVehicleLine(p, price, vehicles)
			default:
				return Bill{}, fmt.Errorf("bills: unknown method %q", a.Rule.Method)
			}
			if reason, ok := refusal(err); ok {
				problem(Rule, a.Kind, reason)
				b.Priced = false
				continue
			} else if err != nil {
				return Bill{}, err
			}
			lines = []billing.Line{l}
		}
		for _, l := range lines {
			line := fromBilling(l, a)
			b.Lines = append(b.Lines, line)
			b.Electricity = b.Electricity || (line.Electricity && line.Amount > 0)
		}
	}

	err = b.finish(ctx, tx, c, month, h) // before returning b: the order of b and a call in one return is unspecified
	return b, err
}

// finish adds the deductions, the total, the fingerprint and the reconciliation date.
func (b *Bill) finish(ctx context.Context, tx pgx.Tx, c contract, month time.Time, h hash.Hash) error {
	for _, d := range c.deductions {
		l := billing.Line{Code: d.Code, Quantity: big.NewRat(1, 1), UnitPrice: d.Amount, BeforeVAT: d.Amount, Amount: d.Amount, Period: b.Period}
		b.Lines = append(b.Lines, fromBilling(l, billing.Applied{}))
	}
	if b.Priced { // through billing.Total, which refuses an int64 overflow
		amounts := make([]billing.Line, len(b.Lines))
		for i, l := range b.Lines {
			amounts[i].Amount = l.Amount
		}
		total, err := billing.Total(amounts...)
		if reason, ok := refusal(err); ok {
			b.Problems = append(b.Problems, Problem{Reason: Rule, Detail: reason})
			b.Priced = false
		} else if err != nil {
			return err
		}
		b.Total = total
	}
	for _, l := range b.Lines {
		fmt.Fprintf(h, "%s:%s:%s:%s:%d:%d:%d:%d:%d|", l.Code, l.FeeID, l.RuleID, l.Quantity, l.UnitPrice, l.BeforeVAT, l.VATBP, l.Amount, l.NormalRent)
	}
	fmt.Fprintf(h, "override:%s", b.overrideReason)
	b.Fingerprint = hex.EncodeToString(h.Sum(nil))
	if err := tx.QueryRow(ctx, `SELECT agreed_on FROM reconciliation_dates WHERE contract_id = $1 AND period = $2::date
		ORDER BY entered_at DESC, id DESC LIMIT 1`, c.id, month.Format(time.DateOnly)).Scan(&b.ReconciliationDate); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if !b.ReconciliationDate.IsZero() {
		d := b.ReconciliationDate
		b.ReconciliationDate = billing.Date(d.Year(), d.Month(), d.Day())
	}
	return nil
}

// Settlement is a contract's settlement bill (row 10 FR-2, FR-6): month's charges up to moveOut, none when month is zero (a
// day-1 move-out), then the deductions. These go to Unchecked instead of Problems: for a flat electricity line an unpriced
// comparison and a missing invoice, for any electricity line a mixed excess, since no review can count a settlement not yet
// issued. A covered excess still stops it. Saves nothing.
func Settlement(ctx context.Context, tx pgx.Tx, contractID string, month, moveOut time.Time, ded []Deduction) (Bill, error) {
	c := contract{moveOut: moveOut, deductions: ded}
	b, err := settlementBill(ctx, tx, c, contractID, month)
	b.settlement = true
	return b, err
}

func settlementBill(ctx context.Context, tx pgx.Tx, c contract, contractID string, month time.Time) (Bill, error) {
	moveOut := c.moveOut
	err := tx.QueryRow(ctx, `SELECT c.id::text, c.room_id::text, r.name, c.building_id::text, b.name, c.start_date
		FROM contracts c JOIN rooms r ON r.id = c.room_id JOIN buildings b ON b.id = c.building_id WHERE c.id = $1`, contractID).
		Scan(&c.id, &c.roomID, &c.roomName, &c.buildingID, &c.buildingName, &c.start)
	if errors.Is(err, pgx.ErrNoRows) {
		return Bill{}, &Error{Reason: NotFound}
	} else if err != nil {
		return Bill{}, err
	}
	c.start = billing.Date(c.start.Year(), c.start.Month(), c.start.Day())
	if month.IsZero() { // deductions only, dated in the move-out's month
		m := billing.Date(moveOut.Year(), moveOut.Month(), 1)
		b := Bill{ContractID: c.id, RoomID: c.roomID, RoomName: c.roomName, BuildingID: c.buildingID,
			Period: billing.Period{From: m, To: moveOut}, Priced: true}
		h := sha256.New()
		fmt.Fprintf(h, "%s|out:%s|", c.id, moveOut.Format(time.DateOnly))
		err := b.finish(ctx, tx, c, m, h)
		return b, err
	}
	b, err := calculate(ctx, tx, c, month)
	if err != nil {
		return Bill{}, err
	}
	// comparison_held arises only on a flat electricity line (calculate's room check).
	b.Problems = slices.DeleteFunc(b.Problems, func(p Problem) bool {
		if p.Reason == ComparisonHeld {
			b.Unchecked = append(b.Unchecked, p)
		}
		return p.Reason == ComparisonHeld
	})
	if !b.Electricity {
		return b, nil
	}
	charges, err := counted(ctx, tx, b.BuildingID, month, []Bill{b})
	if err != nil {
		return Bill{}, err
	}
	cp, err := checkCap(ctx, tx, b.BuildingID, month, charges)
	if err != nil {
		return Bill{}, err
	}
	flat := slices.ContainsFunc(b.Lines, func(l Line) bool { return l.Electricity && l.Code == billing.CodeMeteredFlat })
	b.cap = &cp
	switch {
	case cp.Status == "":
	case cp.Status == InvoiceMissing && flat, cp.Status == InvoiceReviewNeeded, cp.Status == InvoiceReviewStale: // DEC-5
		b.Unchecked = append(b.Unchecked, Problem{Reason: cp.Status})
	default:
		b.Problems = append(b.Problems, Problem{Reason: cp.Status})
	}
	return b, nil
}

// acknowledged is the id of her latest acknowledgement for the contract and month when it has exactly these amounts (FR-8),
// else "".
func acknowledged(ctx context.Context, tx pgx.Tx, contractID string, month time.Time, flat, comparison int64) (string, error) {
	var id string
	var f, c int64
	err := tx.QueryRow(ctx, `SELECT id::text, flat_amount, comparison_amount FROM room_check_acks WHERE contract_id = $1 AND period = $2::date
		ORDER BY acked_at DESC, id DESC LIMIT 1`, contractID, month.Format(time.DateOnly)).Scan(&id, &f, &c)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (f != flat || c != comparison)) {
		return "", nil
	}
	return id, err
}

// refusal is the billing reason of a billing refusal; any other error is not one.
func refusal(err error) (billing.Reason, bool) {
	var be *billing.Error
	if errors.As(err, &be) {
		return be.Reason, true
	}
	return "", false
}

func fromBilling(l billing.Line, a billing.Applied) Line {
	return Line{Code: l.Code, FeeID: a.FeeID, RuleID: a.Rule.ID, FeeName: a.Fee, Electricity: a.Kind == "electricity",
		Quantity: l.Quantity.RatString(), UnitPrice: l.UnitPrice, BeforeVAT: l.BeforeVAT, VATBP: l.VATBP, Amount: l.Amount, src: l}
}

func val(p *int64) any {
	if p == nil {
		return "-"
	}
	return *p
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
