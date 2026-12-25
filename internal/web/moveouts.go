package web

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/cleonvoid/rent-rooms-management/internal/bills"
	"github.com/cleonvoid/rent-rooms-management/internal/moveouts"
	"github.com/cleonvoid/rent-rooms-management/internal/payments"
	"github.com/cleonvoid/rent-rooms-management/internal/readings"
	"github.com/cleonvoid/rent-rooms-management/internal/rental"
)

// SPEC-10 §3 Screens and routes: the move-out page, the move-out, its undo, the refund and the credit return.

func (a *app) moveOutRoutes() map[string]func(http.ResponseWriter, *http.Request, session) {
	return map[string]func(http.ResponseWriter, *http.Request, session){
		"GET /contracts/{id}/move-out":                     a.moveOutPage,
		"POST /contracts/{id}/move-out":                    a.moveOut,
		"POST /contracts/{id}/move-out/ack":                a.ackSettlement,
		"POST /contracts/{id}/move-out/undo":               a.contractChange(a.undoMoveOut),
		"POST /contracts/{id}/refund":                      a.contractChange(a.refund),
		"POST /contracts/{id}/refund/{eid}/reverse":        a.contractChange(a.reverseRefund),
		"POST /contracts/{id}/credit-return":               a.contractChange(a.returnCredit),
		"POST /contracts/{id}/credit-return/{pid}/reverse": a.contractChange(a.reverseCreditReturn),
	}
}

// moveoutsError turns a moveouts refusal into what she sees; a bills or payments refusal from inside it as theirs.
func moveoutsError(err error) error {
	var me *moveouts.Error
	if !errors.As(err, &me) {
		return billsError(paymentsError(err))
	}
	switch me.Reason {
	case moveouts.NotFound:
		return errNotFound
	case moveouts.InvalidInput:
		switch me.Field {
		case "request_id":
			return conflict("mo.error_request_reused")
		case "moved_out_on":
			return bad("date", "mo.error_date")
		case "on":
			return bad("date", "mo.error_money_date")
		case "amount":
			return bad("amount", "mo.error_amount")
		case "method", "reason":
			return bad(me.Field, "contract.error_choice")
		}
		return bad(me.Field, "form.error_money") // damage, cleaning, other_fee
	case moveouts.BillLive, moveouts.ChangesAfter:
		if me.Field != "" { // the date she picked (FR-10)
			return bad("date", "mo.error_"+string(me.Reason))
		}
		return conflict("mo.error_settlement_live") // an undo while the settlement is live: void it instead
	}
	return conflict("mo.error_" + string(me.Reason))
}

// moveOutInput reads the date and deductions the page sends, by GET (the preview) or POST (the move-out).
func moveOutInput(vals url.Values, contractID string, today time.Time) (moveouts.Input, error) {
	in := moveouts.Input{ContractID: contractID, Today: today, MoveOut: today,
		NotebookChecked: vals.Get("notebook_checked") == "1", ElectricityUnchecked: vals.Get("electricity_unchecked") == "1"}
	if s := vals.Get("date"); s != "" {
		d, ok := parseDate(s)
		if !ok {
			return in, bad("date", "mo.error_date")
		}
		in.MoveOut = d
	}
	for _, x := range []struct {
		name string
		to   *int64
	}{{"damage", &in.Deductions.Damage}, {"cleaning", &in.Deductions.Cleaning}, {"other_fee", &in.Deductions.OtherFee}} {
		if s := vals.Get(x.name); s != "" {
			v, ok := parseMoney(s)
			if !ok {
				return in, bad(x.name, "form.error_money")
			}
			*x.to = v
		}
	}
	return in, nil
}

type moveOutView struct {
	ID, Back      string
	Room          roomRow
	Title         string // the representative on D − 1
	Form          form   // the date and deductions as typed, and a refusal
	Alert, Reason string // a refusal with no field: its key and data-reason
	S             *moveouts.Settlement
	In            moveouts.Input
	Last          time.Time // D − 1, the settlement's last day
	Days          int
	Month         time.Time // the readings' month, zero with no cells
	Cells         []readingCellView
	LandlordID    string
	Opening       string // rental's OpeningMissing: the old deposit isn't in the app, so held isn't the whole deposit (AC-4)
	Problems      []moProblem
	Hard          int      // problems no box releases: Move out stays disabled
	Unchecked     []string // why electricity issues "not checked" (FR-6), as message keys
	RentCalc      *rentCalc
}

// rentCalc is a part month's rent as the mock-up shows it: monthly rent × days / days in the month (Q-7).
type rentCalc struct {
	Rent            int64
	Days, MonthDays int
}

// moProblem is what stops the move-out (FR-4): a bill's problem as Check and issue shows it, or the settlement's own.
type moProblem struct {
	problemView
	Arg, Body string
}

// problems fills the page's problem lines from the preview.
func (v *moveOutView) problems() {
	for _, p := range v.S.Problems {
		x := moProblem{problemView: problemView{Code: string(p.Reason), Key: "mo.p_" + string(p.Reason)}}
		switch p.Reason {
		case moveouts.MonthsUnbilled:
			var months []string
			for _, m := range v.S.UnbilledMonths {
				months = append(months, monthText(m))
			}
			x.Arg, x.Body = strings.Join(months, ", "), "mo.p_months_unbilled_body"
			x.Fix, x.FixKey = "/bills?month="+v.S.UnbilledMonths[0].Format("2006-01"), "mo.p_months_unbilled_fix"
		case moveouts.NotebookUnchecked, moveouts.ElectricityUnconfirmed:
			x.Body = "mo.p_" + string(p.Reason) + "_body"
		default:
			x.problemView = problemOf(*v.S.Bill, p, v.S.Month)
			if strings.HasPrefix(x.Fix, "#") { // that form is on Check and issue
				x.Fix, x.FixKey = "/bills?month="+v.S.Month.Format("2006-01"), "mo.fix_bills"
			}
			if p.Reason == bills.RoomCheckUnacked { // acknowledged on this page
				x.Fix = ""
			}
			v.Hard++
		}
		if p.Reason == moveouts.MonthsUnbilled {
			v.Hard++
		}
		v.Problems = append(v.Problems, x)
	}
	for _, p := range v.S.Unchecked {
		k := "problem." + string(p.Reason)
		if p.Detail != "" {
			k = "billing." + string(p.Detail)
		}
		v.Unchecked = append(v.Unchecked, k)
	}
}

// Earlier is what earlier bills still owe: the balance without this settlement.
func (v moveOutView) Earlier() int64 {
	if v.S.Bill != nil && v.S.Bill.Priced {
		return v.S.Balance - v.S.Bill.Total
	}
	return v.S.Balance
}

// moveOutPage is GET /contracts/{id}/move-out[?date=&damage=&cleaning=&other_fee=] (C6): today with no date.
func (a *app) moveOutPage(w http.ResponseWriter, r *http.Request, s session) {
	a.showMoveOut(w, r, s, form{Values: r.URL.Query()}, http.StatusOK)
}

func (a *app) showMoveOut(w http.ResponseWriter, r *http.Request, s session, f form, status int) {
	id := r.PathValue("id")
	v := moveOutView{ID: id, Back: "/contracts/" + id + "/move-out", Form: f, LandlordID: s.landlordID}
	if r.Method == http.MethodGet {
		v.Back = r.URL.RequestURI() // the language switch keeps the date and deductions she picked
	}
	if f.Key != "" {
		v.Reason = reasonKey(f.Key)
		if f.Field == "" {
			v.Alert = f.Key
		}
	}
	closed := false
	err := a.inTx(r.Context(), s.landlordID, s.userID, func(tx pgx.Tx) error {
		var roomID string
		var out bool
		if err := tx.QueryRow(r.Context(), `SELECT room_id::text, cancelled_at IS NOT NULL OR contract_settled(id) OR contract_moved_out(id)
			FROM contracts WHERE id = $1`, id).Scan(&roomID, &out); err != nil {
			return noRows(err)
		}
		if out && r.Method == http.MethodGet { // nothing to move out: back to the contract
			closed = true
			return nil
		}
		var err error
		if v.Room, err = loadRoom(r, tx, roomID); err != nil {
			return err
		}
		dep, err := rental.LoadDeposit(r.Context(), tx, id)
		if err != nil {
			return err
		}
		v.Opening = dep.Opening
		if v.Form.V("date") == "" {
			v.Form.Values = cloneWith(v.Form.Values, "date", a.today().Format(time.DateOnly))
		}
		in, err := moveOutInput(v.Form.Values, id, a.today())
		if v.In = in; err != nil {
			return keepField(&v, err)
		}
		v.Last = in.MoveOut.AddDate(0, 0, -1)
		if v.Title, err = repName(r, tx, id, v.Last); err != nil {
			return err
		}
		if out { // a POST to a closed contract: the reason only
			return nil
		}
		st, err := moveouts.Preview(r.Context(), tx, in)
		if err != nil {
			return keepField(&v, moveoutsError(err))
		}
		v.S = &st
		v.problems()
		if st.Bill != nil && !st.Month.IsZero() {
			v.Days = int(st.Bill.Period.To.Sub(st.Bill.Period.From).Hours()/24 + 0.5)
			monthDays := st.Month.AddDate(0, 1, -1).Day()
			for _, l := range st.Bill.Lines {
				if days, err := strconv.Atoi(l.Quantity); err == nil && l.Code == "rent" && !l.Overridden && days != monthDays {
					v.RentCalc = &rentCalc{Rent: l.UnitPrice, Days: days, MonthDays: monthDays}
				}
			}
		}
		if !st.Month.IsZero() { // the final readings (FR-3): the month's cells as /readings shows them
			list, err := readings.List(r.Context(), tx, st.Month)
			if err != nil {
				return err
			}
			for _, row := range list {
				if row.ContractID == id {
					v.Month = st.Month
					for _, c := range row.Cells {
						v.Cells = append(v.Cells, cellView(row, c, st.Month))
					}
				}
			}
		}
		return nil
	})
	switch {
	case closed:
		http.Redirect(w, r, "/contracts/"+id, http.StatusSeeOther)
	case errors.Is(err, errNotFound):
		http.NotFound(w, r)
	case err != nil:
		a.unavailable(w, r, err)
	default:
		a.render(w, status, pageLang(r, s), "move_out.html", v)
	}
}

// keepField puts a refusal on the page instead of failing it: the field's message, or the alert on top.
func keepField(v *moveOutView, err error) error {
	var ref *refusal
	if !errors.As(err, &ref) {
		return err
	}
	v.Form.Field, v.Form.Key, v.Form.Arg, v.Reason = ref.Field, ref.Key, ref.Arg, reasonKey(ref.Key)
	if ref.Field == "" {
		v.Alert = ref.Key
	}
	return nil
}

// reasonKey is a refusal's data-reason: its key after "error_".
func reasonKey(key string) string {
	if _, r, ok := strings.Cut(key, ".error_"); ok {
		return r
	}
	return key
}

func cloneWith(v url.Values, k, val string) url.Values {
	out := url.Values{}
	for key, x := range v {
		out[key] = append([]string(nil), x...)
	}
	out.Set(k, val)
	return out
}

// moveOut is POST /contracts/{id}/move-out (FR-8): one tap moves out, issues the settlement and applies the deposit.
func (a *app) moveOut(w http.ResponseWriter, r *http.Request, s session) {
	id := r.PathValue("id")
	a.save(w, r, s, func(tx pgx.Tx) (string, error) {
		if err := r.ParseForm(); err != nil {
			return "", bad("date", "mo.error_date")
		}
		in, err := moveOutInput(r.PostForm, id, a.today())
		if err != nil {
			return "", err
		}
		if r.PostFormValue("date") == "" {
			return "", bad("date", "mo.error_date")
		}
		_, err = moveouts.MoveOut(r.Context(), tx, moveouts.Request{Input: in, RequestID: r.PostFormValue("request_id"),
			Fingerprint: r.PostFormValue("fingerprint"), UserID: s.userID})
		return "/contracts/" + id, moveoutsError(err)
	}, a.showMoveOut)
}

// ackSettlement is POST /contracts/{id}/move-out/ack (FR-6): back to the page with the same date and deductions.
func (a *app) ackSettlement(w http.ResponseWriter, r *http.Request, s session) {
	id := r.PathValue("id")
	a.save(w, r, s, func(tx pgx.Tx) (string, error) {
		flat, err1 := strconv.ParseInt(r.PostFormValue("flat"), 10, 64)
		comparison, err2 := strconv.ParseInt(r.PostFormValue("comparison"), 10, 64)
		in, err := moveOutInput(r.PostForm, id, a.today())
		if err != nil {
			return "", err
		}
		if err1 != nil || err2 != nil {
			return "", conflict("mo.error_changed")
		}
		back := url.Values{}
		for _, k := range []string{"date", "damage", "cleaning", "other_fee"} {
			if v := r.PostFormValue(k); v != "" {
				back.Set(k, v)
			}
		}
		return "/contracts/" + id + "/move-out?" + back.Encode(), moveoutsError(moveouts.Acknowledge(r.Context(), tx, in, flat, comparison))
	}, a.showMoveOut)
}

func (a *app) undoMoveOut(r *http.Request, tx pgx.Tx, id string) error {
	return moveoutsError(moveouts.Undo(r.Context(), tx, r.PostFormValue("request_id"), id, r.PostFormValue("move_out"), a.today()))
}

// money reads a refund or credit return form (FR-13, FR-14).
func (a *app) money(r *http.Request, id string) (moveouts.Money, error) {
	m := moveouts.Money{RequestID: r.PostFormValue("request_id"), ContractID: id, Method: r.PostFormValue("method"), Today: a.today()}
	v, ok := parseMoney(r.PostFormValue("amount"))
	if !ok || v == 0 {
		return m, bad("amount", "mo.error_amount")
	}
	d, ok := parseDate(r.PostFormValue("date"))
	if !ok {
		return m, bad("date", "mo.error_money_date")
	}
	m.Amount, m.On = v, d
	return m, nil
}

func (a *app) refund(r *http.Request, tx pgx.Tx, id string) error {
	m, err := a.money(r, id)
	if err != nil {
		return err
	}
	_, err = moveouts.Refund(r.Context(), tx, m)
	return moveoutsError(err)
}

func (a *app) reverseRefund(r *http.Request, tx pgx.Tx, id string) error {
	_, err := moveouts.ReverseRefund(r.Context(), tx, r.PostFormValue("request_id"), id, r.PathValue("eid"), a.today())
	return moveoutsError(err)
}

func (a *app) returnCredit(r *http.Request, tx pgx.Tx, id string) error {
	m, err := a.money(r, id)
	if err != nil {
		return err
	}
	_, err = moveouts.ReturnCredit(r.Context(), tx, m)
	return moveoutsError(err)
}

func (a *app) reverseCreditReturn(r *http.Request, tx pgx.Tx, id string) error {
	_, err := moveouts.ReverseCreditReturn(r.Context(), tx, r.PostFormValue("request_id"), id, r.PathValue("pid"), a.today())
	return moveoutsError(err)
}

// voidAny voids a bill: a settlement through moveouts, which also undoes its move-out (FR-16), else as row 6.
func (a *app) voidAny(r *http.Request, tx pgx.Tx, id string) error {
	var typ string
	if err := tx.QueryRow(r.Context(), `SELECT type FROM bills WHERE id = $1`, id).Scan(&typ); err != nil {
		return noRows(err)
	}
	if typ == "settlement" {
		return moveoutsError(moveouts.VoidSettlement(r.Context(), tx, id, r.PostFormValue("reason"), r.PostFormValue("request_id"), a.today()))
	}
	return billsError(bills.Void(r.Context(), tx, id, r.PostFormValue("reason")))
}

// movedOutView is the contract page's moved-out state (FR-12 to FR-16).
type movedOutView struct {
	moveouts.Current
	Refund, Credit int64 // what the refund and credit return forms are filled with: the most one entry takes (DEC-6)
}

func loadMovedOut(r *http.Request, tx pgx.Tx, id string, acct payments.Account, held int64) (*movedOutView, error) {
	cur, ok, err := moveouts.Load(r.Context(), tx, id)
	if err != nil || !ok {
		return nil, err
	}
	return &movedOutView{Current: cur, Refund: min(held, payments.MaxAmount), Credit: min(acct.Credit(), payments.MaxAmount)}, nil
}

// moneyBackView is the amount, method and day of a refund or credit return form (template "money-back").
type moneyBackView struct {
	F    form
	P    string // the message prefix and id prefix: refund or credit
	Max  int64
	From time.Time // the move-out day: no earlier day
}

func moneyBack(f form, p string, max int64, from time.Time) moneyBackView {
	return moneyBackView{F: f, P: p, Max: max, From: from}
}
