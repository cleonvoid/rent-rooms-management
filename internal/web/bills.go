package web

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/cleonvoid/rent-rooms-management/internal/billing"
	"github.com/cleonvoid/rent-rooms-management/internal/bills"
	"github.com/cleonvoid/rent-rooms-management/internal/payments"
	"github.com/cleonvoid/rent-rooms-management/internal/rental"
)

// SPEC-06 §3 Screens and routes: Check and issue, the invoice, the bill, void and adjustments.

func (a *app) billRoutes() map[string]func(http.ResponseWriter, *http.Request, session) {
	return map[string]func(http.ResponseWriter, *http.Request, session){
		"GET /bills":                     a.billsPage,
		"POST /bills/issue":              a.issueBills,
		"POST /evn-invoices":             a.monthChange(saveInvoice),
		"POST /evn-invoices/{id}/review": a.monthChange(reviewInvoice),
		"POST /bills/ack":                a.monthChange(ackRoomCheck),
		"POST /bills/override":           a.monthChange(setOverride),
		"POST /bills/override/delete":    a.monthChange(removeOverride),
		"POST /bills/reconciliation":     a.monthChange(setReconciliation),
		"GET /bills/{id}":                a.billPage,
		"GET /bills/{id}/void":           a.voidPage,
		"POST /bills/{id}/void":          a.voidBill,
		"POST /bills/{id}/adjustments":   a.adjustBill,
	}
}

// billsError turns a bills refusal into what she sees: not found is 404, a field 422, anything else 409.
func billsError(err error) error {
	var be *bills.Error
	if !errors.As(err, &be) {
		return err
	}
	switch be.Reason {
	case bills.NotFound:
		return errNotFound
	case bills.InvalidInput:
		return &refusal{Status: http.StatusUnprocessableEntity, Field: be.Field, Key: "bills.error_invalid_input"}
	case bills.OutsideWindow:
		return &refusal{Status: http.StatusUnprocessableEntity, Field: "date", Key: "bills.error_outside_window"}
	}
	return conflict("bills.error_" + string(be.Reason))
}

// reasonOf is a refusal's data-reason: the bills reason in its key, else invalid_input (a field she typed).
func reasonOf(key string) string {
	if r, ok := strings.CutPrefix(key, "bills.error_"); ok {
		return r
	}
	return "invalid_input"
}

func formMonth(r *http.Request) (time.Time, error) {
	m, ok := parseMonth(r.PostFormValue("month"))
	if !ok {
		return time.Time{}, errNotFound
	}
	return m, nil
}

// signedMoney reads an adjustment: a leading minus, or "take off" chosen, makes it negative.
func signedMoney(s, dir string) (int64, bool) {
	s = strings.TrimSpace(s)
	neg := dir == "minus"
	if rest, ok := strings.CutPrefix(s, "-"); ok {
		s, neg = rest, true
	} else if rest, ok := strings.CutPrefix(s, "−"); ok {
		s, neg = rest, true
	}
	v, ok := parseMoney(s)
	if neg {
		v = -v
	}
	return v, ok && v != 0
}

// monthChange runs a change on Check and issue and goes back to the month it validated; a refusal shows the month again with
// her input.
func (a *app) monthChange(fn func(r *http.Request, tx pgx.Tx) (time.Time, error)) func(http.ResponseWriter, *http.Request, session) {
	return func(w http.ResponseWriter, r *http.Request, s session) {
		a.save(w, r, s, func(tx pgx.Tx) (string, error) {
			m, err := fn(r, tx)
			if err != nil {
				return "", billsError(err)
			}
			return "/bills?month=" + m.Format("2006-01"), nil
		}, a.showBills)
	}
}

func saveInvoice(r *http.Request, tx pgx.Tx) (time.Time, error) {
	m, err := formMonth(r)
	if err != nil {
		return m, err
	}
	kwh, ok := parseReading(r.PostFormValue("kwh"))
	amount, okAmount := parseMoney(r.PostFormValue("amount"))
	switch {
	case (!ok || kwh == nil) && !okAmount:
		return m, bad("kwh amount", "bills.field_invoice_numbers")
	case !ok || kwh == nil:
		return m, bad("kwh", "bills.field_kwh")
	case !okAmount:
		return m, bad("amount", "form.error_money")
	}
	version, err := strconv.Atoi(r.PostFormValue("version"))
	if err != nil {
		return m, conflict("bills.error_stale")
	}
	_, err = bills.SaveInvoice(r.Context(), tx, bills.InvoiceEdit{BuildingID: r.PostFormValue("building"), Month: m, KWh: *kwh, Amount: amount, Version: version})
	return m, err
}

// reviewInvoice goes back to the invoice's own month, whatever the form says.
func reviewInvoice(r *http.Request, tx pgx.Tx) (time.Time, error) {
	version, err := strconv.Atoi(r.PostFormValue("version"))
	if err != nil {
		return time.Time{}, conflict("bills.error_stale")
	}
	in := bills.ReviewInput{InvoiceID: r.PathValue("id"), Version: version, Basis: r.PostFormValue("basis"), Covered: map[string]bool{}, Seen: map[string]int64{}}
	for k, v := range r.PostForm {
		if id, ok := strings.CutPrefix(k, "covered_"); ok {
			if v[0] != "yes" && v[0] != "no" {
				return time.Time{}, bad(k, "bills.error_invalid_input")
			}
			in.Covered[id] = v[0] == "yes"
		}
		if id, ok := strings.CutPrefix(k, "seen_"); ok {
			n, err := strconv.ParseInt(v[0], 10, 64)
			if err != nil {
				return time.Time{}, conflict("bills.error_changed")
			}
			in.Seen[id] = n
		}
	}
	if _, err := bills.Review(r.Context(), tx, in); err != nil {
		return time.Time{}, err
	}
	var period time.Time
	if err := tx.QueryRow(r.Context(), `SELECT period FROM evn_invoices WHERE id = $1`, in.InvoiceID).Scan(&period); err != nil {
		return time.Time{}, noRows(err)
	}
	return billing.Date(period.Year(), period.Month(), 1), nil
}

func ackRoomCheck(r *http.Request, tx pgx.Tx) (time.Time, error) {
	m, err := formMonth(r)
	if err != nil {
		return m, err
	}
	flat, err1 := strconv.ParseInt(r.PostFormValue("flat"), 10, 64)
	comparison, err2 := strconv.ParseInt(r.PostFormValue("comparison"), 10, 64)
	if err1 != nil || err2 != nil {
		return m, conflict("bills.error_changed")
	}
	return m, bills.Acknowledge(r.Context(), tx, r.PostFormValue("contract"), m, flat, comparison)
}

func setOverride(r *http.Request, tx pgx.Tx) (time.Time, error) {
	m, err := formMonth(r)
	if err != nil {
		return m, err
	}
	amount, ok := parseMoney(r.PostFormValue("amount"))
	if !ok {
		return m, bad("amount", "form.error_money")
	}
	return m, bills.SetOverride(r.Context(), tx, r.PostFormValue("contract"), m, amount, r.PostFormValue("reason"))
}

func removeOverride(r *http.Request, tx pgx.Tx) (time.Time, error) {
	m, err := formMonth(r)
	if err != nil {
		return m, err
	}
	return m, bills.RemoveOverride(r.Context(), tx, r.PostFormValue("contract"), m)
}

func setReconciliation(r *http.Request, tx pgx.Tx) (time.Time, error) {
	m, err := formMonth(r)
	if err != nil {
		return m, err
	}
	d, ok := parseDate(r.PostFormValue("date"))
	if !ok {
		return m, bad("date", "contract.error_date")
	}
	return m, bills.SetReconciliationDate(r.Context(), tx, r.PostFormValue("contract"), m, d)
}

// ---- Check and issue ----

type billsView struct {
	Name              string
	Month, Prev, Next time.Time
	Groups            []billsGroup
	Ready             []bills.Bill // the issue form's bills, in page order
	Issued            []issuedView
	Path              string // the refused form's action, so only that form shows her input
	Form              form
	Reason            string
}

type billsGroup struct {
	ID, Name string
	Show     bool // a heading only with two or more buildings (Q-23)
	Cap      *capView
	Held     []pendingView // electricity bills held only by the invoice: one card, as the mock-up
	Waiting  []pendingView
	Ready    []pendingView
}

type capView struct {
	bills.Cap
	Month   time.Time
	Status  string // data-invoice-status: missing, ok, excess, review, stale
	Over    int64  // the total above the invoice
	Unclear []chargeView
	Fix     form // the invoice form, her input after a refusal
	Review  form
	Open    bool // the correction form is open: she just sent it
}

type chargeView struct {
	bills.Charge
	Room, Rep string
}

type pendingView struct {
	bills.Bill
	Month    time.Time
	Rep      string
	Problems []problemView
	Rent     *bills.Line // the rent line, for the rent change form
	Window   billing.Period
	Ack, Rec bool // the acknowledgement form, the reconciliation date form
	Override form
	RecForm  form
}

type problemView struct {
	Code, Key, KindKey, DetailKey, Fix, FixKey string
	VATDate                                    bool // held for the VAT date (FR-9): show the window and each rate's amount
}

// ElecAmount is what the bill charges for electricity, shown where the invoice holds it.
func (p pendingView) ElecAmount() int64 {
	var n int64
	for _, l := range p.Lines {
		if l.Electricity {
			n += l.Amount
		}
	}
	return n
}

func (g billsGroup) WaitCount() int { return len(g.Held) + len(g.Waiting) }

// signedText writes an adjustment with its sign: −20.000 đ, +20.000 đ.
func signedText(v int64) string {
	if v < 0 {
		return "−" + formatMoney(-v)
	}
	return "+" + formatMoney(v)
}

// vatText writes basis points as a percent: 800 → 8%, 1050 → 10,5% in Vietnamese style.
func vatText(bp int) string {
	if bp%100 == 0 {
		return strconv.Itoa(bp/100) + "%"
	}
	return strconv.Itoa(bp/100) + "," + strings.TrimRight(fmt.Sprintf("%02d", bp%100), "0") + "%"
}

type issuedView struct {
	bills.Issued
	Rep string
}

var readingProblems = []bills.Reason{bills.Missing, bills.StartMissing, bills.PreviousMissing, bills.BelowPrevious,
	bills.ReplacementIncomplete, bills.HighUnaccepted}

var invoiceProblems = []bills.Reason{bills.InvoiceMissing, bills.InvoiceExcess, bills.InvoiceReviewNeeded, bills.InvoiceReviewStale}

func problemOf(b bills.Bill, p bills.Problem, month time.Time) problemView {
	v := problemView{Code: string(p.Reason), Key: "problem." + string(p.Reason), FixKey: "fix.contract", VATDate: p.Detail == billing.VATDateUnconfirmed}
	switch {
	case slices.Contains(readingProblems, p.Reason):
		v.KindKey, v.Fix, v.FixKey = "problem.kind_"+p.Kind, "/readings?month="+month.Format("2006-01"), "fix.readings"
	case p.Reason == bills.Rule:
		v.Code, v.DetailKey, v.Fix, v.FixKey = v.Code+":"+string(p.Detail), "billing."+string(p.Detail), "/buildings/"+b.BuildingID, "fix.prices"
		if v.VATDate {
			v.Fix, v.FixKey = "#rec-"+b.ContractID, "fix.vat_date"
		}
	case p.Reason == bills.ComparisonHeld:
		v.Code, v.DetailKey, v.Fix = v.Code+":"+string(p.Detail), "billing."+string(p.Detail), "/contracts/"+b.ContractID
		if p.Detail == billing.VATDateUnconfirmed {
			v.Fix, v.FixKey = "#rec-"+b.ContractID, "fix.vat_date"
		}
	case p.Reason == bills.RoomCheckUnacked:
		v.Fix, v.FixKey = "#ack-"+b.ContractID, "fix.ack"
	case slices.Contains(invoiceProblems, p.Reason):
		v.Fix, v.FixKey = "#inv-"+b.BuildingID, "problem.invoice_fix"
	default: // no_rent
		v.Fix = "/contracts/" + b.ContractID
	}
	return v
}

// repName is the contract's representative on day, or "" when none.
func repName(r *http.Request, tx pgx.Tx, contractID string, day time.Time) (string, error) {
	var name string
	err := tx.QueryRow(r.Context(), `SELECT coalesce((SELECT t.full_name FROM contract_occupants o JOIN tenants t ON t.id = o.tenant_id
		WHERE o.contract_id = $1 AND o.representative AND daterange(o.valid_from, o.valid_to) @> $2::date LIMIT 1), '')`,
		contractID, day.Format(time.DateOnly)).Scan(&name)
	return name, err
}

func lastDay(p billing.Period) time.Time { return p.To.AddDate(0, 0, -1) }

// billsPage is GET /bills[?month=YYYY-MM]: Home's month when none is given (FR-23); outside the range is not found.
func (a *app) billsPage(w http.ResponseWriter, r *http.Request, s session) {
	a.showBills(w, r, s, form{}, http.StatusOK)
}

func (a *app) showBills(w http.ResponseWriter, r *http.Request, s session, f form, status int) {
	a.view(w, r, s, status, "bills.html", func(tx pgx.Tx) (any, error) {
		v := billsView{Form: f}
		if f.Key != "" {
			v.Path, v.Reason = r.URL.Path, reasonOf(f.Key)
		}
		if err := tx.QueryRow(r.Context(), `SELECT name FROM landlords WHERE id = $1`, s.landlordID).Scan(&v.Name); err != nil {
			return nil, err
		}
		setup, ok, err := rental.LoadSetup(r.Context(), tx)
		if err != nil || !ok {
			return nil, cmp.Or(err, errNotFound)
		}
		last := setup.FirstPeriod
		if now := a.monthNow(); now.After(last) {
			last = now
		}
		q := r.URL.Query().Get("month")
		if r.Method == http.MethodPost {
			q = r.PostFormValue("month")
		}
		if m, ok := parseMonth(q); ok {
			v.Month = m
		} else if q != "" && r.Method == http.MethodGet {
			return nil, errNotFound
		} else {
			h, _, err := bills.Home(r.Context(), tx, a.today())
			if err != nil {
				return nil, err
			}
			v.Month = h.Month
		}
		if v.Month.Before(setup.FirstPeriod) || v.Month.After(last) {
			return nil, errNotFound
		}
		if p := v.Month.AddDate(0, -1, 0); !p.Before(setup.FirstPeriod) {
			v.Prev = p
		}
		if n := v.Month.AddDate(0, 1, 0); !n.After(last) {
			v.Next = n
		}
		m, err := bills.Preview(r.Context(), tx, v.Month)
		if err != nil {
			return nil, billsError(err)
		}
		return v, a.fillBills(r, tx, &v, m)
	})
}

// fillBills groups the month by building: buildings with a problem first, then by name; problems first inside each (FR-13).
func (a *app) fillBills(r *http.Request, tx pgx.Tx, v *billsView, m bills.Month) error {
	ctx := r.Context()
	byID := map[string]*billsGroup{}
	group := func(id string) (*billsGroup, error) {
		if g, ok := byID[id]; ok {
			return g, nil
		}
		g := &billsGroup{ID: id}
		if err := tx.QueryRow(ctx, `SELECT name FROM buildings WHERE id = $1`, id).Scan(&g.Name); err != nil {
			return nil, err
		}
		byID[id] = g
		return g, nil
	}
	for _, b := range m.Bills {
		g, err := group(b.BuildingID)
		if err != nil {
			return err
		}
		p := pendingView{Bill: b, Month: m.Month, Window: billing.VATWindow(b.Period)}
		if p.Rep, err = repName(r, tx, b.ContractID, lastDay(b.Period)); err != nil {
			return err
		}
		onlyInvoice := len(b.Problems) > 0
		for _, pr := range b.Problems {
			p.Problems = append(p.Problems, problemOf(b, pr, m.Month))
			p.Ack = p.Ack || pr.Reason == bills.RoomCheckUnacked
			p.Rec = p.Rec || pr.Detail == billing.VATDateUnconfirmed
			onlyInvoice = onlyInvoice && slices.Contains(invoiceProblems, pr.Reason)
		}
		for i := range b.Lines {
			if b.Lines[i].Code == bills.CodeRent {
				p.Rent = &b.Lines[i]
			}
		}
		mine := v.Form.V("contract") == b.ContractID
		p.Override = form{Values: url.Values{"reason": {bills.OverrideAgreedDiscount}}}
		if p.Rent != nil {
			p.Override.Values.Set("amount", groupDigits(p.Rent.Amount))
		}
		if mine && v.Path == "/bills/override" {
			p.Override = v.Form
		}
		p.RecForm = form{Values: url.Values{"date": {lastDay(p.Window).Format(time.DateOnly)}}}
		if !b.ReconciliationDate.IsZero() {
			p.RecForm.Values.Set("date", b.ReconciliationDate.Format(time.DateOnly))
		}
		if mine && v.Path == "/bills/reconciliation" {
			p.RecForm = v.Form
		}
		switch {
		case b.Ready():
			g.Ready = append(g.Ready, p)
		case onlyInvoice && b.Priced:
			g.Held = append(g.Held, p)
		default:
			g.Waiting = append(g.Waiting, p)
		}
	}
	for _, c := range m.Caps {
		g, err := group(c.BuildingID)
		if err != nil {
			return err
		}
		cv := &capView{Cap: c, Month: m.Month, Status: map[bills.Reason]string{"": "ok", bills.InvoiceMissing: "missing", bills.InvoiceExcess: "excess",
			bills.InvoiceReviewNeeded: "review", bills.InvoiceReviewStale: "stale"}[c.Status]}
		cv.Fix = form{Values: url.Values{}}
		if c.Invoice != nil {
			cv.Over = c.Total - c.Invoice.Amount
			cv.Fix.Values.Set("kwh", groupDigits(c.Invoice.KWh))
			cv.Fix.Values.Set("amount", groupDigits(c.Invoice.Amount))
		}
		if v.Path == "/evn-invoices" && v.Form.V("building") == c.BuildingID {
			cv.Fix, cv.Open = v.Form, true
		}
		if c.Invoice != nil && v.Path == "/evn-invoices/"+c.Invoice.ID+"/review" {
			cv.Review = v.Form
		}
		for _, ch := range c.Charges {
			if ch.Covered {
				continue
			}
			x := chargeView{Charge: ch}
			if err := tx.QueryRow(ctx, `SELECT r.name FROM contracts c JOIN rooms r ON r.id = c.room_id WHERE c.id = $1`, ch.ContractID).Scan(&x.Room); err != nil {
				return err
			}
			if x.Rep, err = repName(r, tx, ch.ContractID, m.Month.AddDate(0, 1, -1)); err != nil {
				return err
			}
			cv.Unclear = append(cv.Unclear, x)
		}
		g.Cap = cv
	}
	for _, g := range byID {
		v.Groups = append(v.Groups, *g)
	}
	busy := func(g billsGroup) bool { return len(g.Held)+len(g.Waiting) > 0 }
	slices.SortFunc(v.Groups, func(x, y billsGroup) int {
		return cmp.Or(-cmp.Compare(boolInt(busy(x)), boolInt(busy(y))), cmp.Compare(x.Name, y.Name), cmp.Compare(x.ID, y.ID))
	})
	for i := range v.Groups {
		v.Groups[i].Show = len(v.Groups) > 1
		for _, p := range v.Groups[i].Ready {
			v.Ready = append(v.Ready, p.Bill)
		}
	}
	for _, b := range m.Issued {
		x := issuedView{Issued: b}
		var err error
		if x.Rep, err = repName(r, tx, b.ContractID, lastDay(b.Period)); err != nil {
			return err
		}
		v.Issued = append(v.Issued, x)
	}
	return nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ---- issue ----

type resultView struct {
	Name    string
	Month   time.Time
	Issued  []issuedView
	Skipped []skipView
}

type skipView struct {
	ContractID, Reason, Room, Rep string
}

// issueBills is POST /bills/issue (FR-15): the result page lists what this request issued and what it skipped, with why.
func (a *app) issueBills(w http.ResponseWriter, r *http.Request, s session) {
	req := bills.IssueRequest{RequestID: r.PostFormValue("request_id"), Now: a.Now()}
	m, ok := parseMonth(r.PostFormValue("month"))
	contracts, prints := r.PostForm["contract"], r.PostForm["fingerprint"]
	if !ok || len(contracts) != len(prints) {
		a.showBills(w, r, s, form{Values: r.PostForm, Key: "bills.error_invalid_input"}, http.StatusUnprocessableEntity)
		return
	}
	req.Month = m
	for i, c := range contracts {
		req.Bills = append(req.Bills, bills.Seen{ContractID: c, Fingerprint: prints[i]})
	}
	res, err := bills.Issue(r.Context(), a.DB, s.landlordID, s.userID, req)
	var ref *refusal
	switch err = billsError(err); {
	case errors.Is(err, errNotFound):
		http.NotFound(w, r)
		return
	case errors.As(err, &ref):
		a.showBills(w, r, s, form{Values: r.PostForm, Field: ref.Field, Key: ref.Key}, ref.Status)
		return
	case err != nil:
		a.unavailable(w, r, err)
		return
	}
	a.view(w, r, s, http.StatusOK, "bills_result.html", func(tx pgx.Tx) (any, error) {
		v := resultView{Month: m}
		if err := tx.QueryRow(r.Context(), `SELECT name FROM landlords WHERE id = $1`, s.landlordID).Scan(&v.Name); err != nil {
			return nil, err
		}
		for _, id := range res.Issued {
			b, err := bills.Load(r.Context(), tx, id)
			if err != nil {
				return nil, err
			}
			x := issuedView{Issued: b}
			if x.Rep, err = repName(r, tx, b.ContractID, lastDay(b.Period)); err != nil {
				return nil, err
			}
			v.Issued = append(v.Issued, x)
		}
		for _, k := range res.Skipped {
			x := skipView{ContractID: k.ContractID, Reason: string(k.Reason)}
			if err := tx.QueryRow(r.Context(), `SELECT r.name FROM contracts c JOIN rooms r ON r.id = c.room_id WHERE c.id = $1`, k.ContractID).Scan(&x.Room); err != nil {
				return nil, err
			}
			var err error
			if x.Rep, err = repName(r, tx, k.ContractID, m.AddDate(0, 1, -1)); err != nil {
				return nil, err
			}
			v.Skipped = append(v.Skipped, x)
		}
		return v, nil
	})
}

// ---- the bill ----

type billView struct {
	bills.Issued
	Month    time.Time
	Rep      string
	Adjusted int64 // the live adjustments' sum
	Count    int   // how many adjustments, for the move-out guard
	Reasons  []string
	Form     form
	Reason   string
	Pay      *payments.BillStatus // a live bill's status (SPEC-07 FR-18)
	Older    int64                // what live bills of earlier months still owe
	Balance  int64                // the contract's
	Closed   bool                 // contract cancelled or settled on paper: no payment button (FR-13)
	// SPEC-09 FR-3 to FR-5, a live bill on her page: data-share none, live or no-public-url; the link; a refused share's key.
	Share, Link, ShareAlert string
}

func (v billView) Live() bool   { return v.VoidedAt.IsZero() }
func (v billView) ToPay() int64 { return v.Total + v.Adjusted }

var adjustReasons = []string{bills.AdjustDiscount, bills.AdjustFeeWaived, bills.AdjustRentCorrection, bills.AdjustWaterCorrection, bills.AdjustOtherFee}

// loadBill is her bill page's data: the bill with its representative and, live, its link.
func (a *app) loadBill(r *http.Request, tx pgx.Tx, f form) (billView, error) {
	if strings.HasPrefix(f.Key, "share.") { // a refused share shows in the share card, not as an adjustment error
		f = form{Key: f.Key}
	}
	v, err := billStatus(r, tx, r.PathValue("id"))
	if err != nil {
		return v, err
	}
	v.Reasons, v.Form = adjustReasons, f
	if f.Key != "" && !strings.HasPrefix(f.Key, "share.") {
		v.Reason = reasonOf(f.Key)
	} else {
		v.ShareAlert = f.Key
	}
	if v.Form.Values == nil {
		v.Form.Values = url.Values{"dir": {"minus"}, "reason": {bills.AdjustDiscount}}
	}
	if v.Rep, err = repName(r, tx, v.ContractID, lastDay(v.Period)); err != nil || !v.Live() {
		return v, err
	}
	return v, a.shareOf(r, tx, &v)
}

// billStatus is a bill with its adjustments and, live, what it and older bills still owe; no names (the public page uses it).
func billStatus(r *http.Request, tx pgx.Tx, id string) (billView, error) {
	b, err := bills.Load(r.Context(), tx, id)
	if err != nil {
		return billView{}, billsError(err)
	}
	v := billView{Issued: b, Month: billing.Date(b.Period.From.Year(), b.Period.From.Month(), 1)}
	for _, x := range b.Adjustments {
		v.Adjusted += x.Amount
	}
	if !v.Live() {
		return v, nil
	}
	acct, err := payments.Load(r.Context(), tx, b.ContractID)
	if err != nil {
		return v, paymentsError(err)
	}
	v.Balance = acct.Balance
	if err := tx.QueryRow(r.Context(), `SELECT cancelled_at IS NOT NULL OR contract_settled(id) FROM contracts WHERE id = $1`, b.ContractID).Scan(&v.Closed); err != nil {
		return v, err
	}
	for _, x := range acct.Bills {
		switch {
		case x.BillID == b.ID:
			v.Pay = &x
		case x.Period.Before(v.Month):
			v.Older += x.Left
		}
	}
	return v, nil
}

// billPage is GET /bills/{id} (FR-23).
func (a *app) billPage(w http.ResponseWriter, r *http.Request, s session) {
	a.showBill(w, r, s, form{}, http.StatusOK)
}

func (a *app) showBill(w http.ResponseWriter, r *http.Request, s session, f form, status int) {
	a.view(w, r, s, status, "bill.html", func(tx pgx.Tx) (any, error) { return a.loadBill(r, tx, f) })
}

// voidPage is GET /bills/{id}/void: the confirmation lists the adjustments that stop counting (FR-20, Q-42).
func (a *app) voidPage(w http.ResponseWriter, r *http.Request, s session) {
	a.showVoid(w, r, s, form{}, http.StatusOK)
}

func (a *app) showVoid(w http.ResponseWriter, r *http.Request, s session, f form, status int) {
	if f.Values == nil {
		f.Values = url.Values{"reason": {bills.VoidWrongReading}}
	}
	a.view(w, r, s, status, "bill_void.html", func(tx pgx.Tx) (any, error) { return a.loadBill(r, tx, f) })
}

// voidBill is POST /bills/{id}/void (FR-20).
func (a *app) voidBill(w http.ResponseWriter, r *http.Request, s session) {
	id := r.PathValue("id")
	a.save(w, r, s, func(tx pgx.Tx) (string, error) {
		return "/bills/" + id, billsError(bills.Void(r.Context(), tx, id, r.PostFormValue("reason")))
	}, a.showVoid)
}

// adjustBill is POST /bills/{id}/adjustments (FR-21): a retry with the same request id has effect once.
func (a *app) adjustBill(w http.ResponseWriter, r *http.Request, s session) {
	id := r.PathValue("id")
	a.save(w, r, s, func(tx pgx.Tx) (string, error) {
		amount, ok := signedMoney(r.PostFormValue("amount"), r.PostFormValue("dir"))
		if !ok {
			return "", bad("amount", "form.error_money")
		}
		_, err := bills.Adjust(r.Context(), tx, bills.AdjustInput{RequestID: r.PostFormValue("request_id"), BillID: id,
			Reason: r.PostFormValue("reason"), Amount: amount})
		return "/bills/" + id, billsError(err)
	}, a.showBill)
}

// liveBills is a contract's live bills with what each still asks, for the move-out page (FR-22).
func liveBills(r *http.Request, tx pgx.Tx, contractID string) ([]billView, error) {
	list, err := bills.ForContract(r.Context(), tx, contractID)
	if err != nil {
		return nil, err
	}
	var out []billView
	for _, b := range list {
		if !b.VoidedAt.IsZero() {
			continue
		}
		v := billView{Issued: b, Month: b.Period.From}
		if err := tx.QueryRow(r.Context(), `SELECT coalesce(sum(amount), 0)::bigint, count(*)::int FROM adjustments WHERE bill_id = $1`, b.ID).Scan(&v.Adjusted, &v.Count); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// seenBills is the move-out page's guard: each live bill with its total, adjustments' sum and count, sorted, as one value, so
// a new bill or a new adjustment since the page was shown makes it stale (FR-22).
func seenBills(list []billView) string {
	ids := make([]string, 0, len(list))
	for _, b := range list {
		ids = append(ids, fmt.Sprintf("%s:%d:%d:%d", b.ID, b.Total, b.Adjusted, b.Count))
	}
	slices.Sort(ids)
	return strings.Join(ids, ",")
}
