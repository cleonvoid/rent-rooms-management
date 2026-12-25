package web

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/cleonvoid/rent-rooms-management/internal/db"
	"github.com/cleonvoid/rent-rooms-management/internal/payments"
)

// SPEC-07 §3 Routes: Who owes, the payment page, reversals and deposit applications.

func (a *app) paymentRoutes() map[string]func(http.ResponseWriter, *http.Request, session) {
	return map[string]func(http.ResponseWriter, *http.Request, session){
		"GET /owes":                           a.owesPage,
		"GET /contracts/{id}/payments/new":    a.payPage,
		"POST /contracts/{id}/payments":       a.recordPayment,
		"POST /payments/{id}/reverse":         a.reversePayment,
		"POST /contracts/{id}/deposits/apply": a.contractChange(a.applyDeposit),
	}
}

// paymentsError turns a payments refusal into what she sees: not found is 404, a field 422, anything else 409.
func paymentsError(err error) error {
	var pe *payments.Error
	if !errors.As(err, &pe) {
		return err
	}
	switch {
	case pe.Reason == payments.NotFound:
		return errNotFound
	case pe.Reason == payments.InvalidInput && pe.Field == "request_id":
		return conflict("pay.error_request_reused")
	case pe.Reason == payments.InvalidInput && pe.Field == "amount":
		return bad("amount", "pay.error_amount")
	case pe.Reason == payments.InvalidInput && pe.Field == "received_on":
		return bad("received_on", "pay.error_date")
	case pe.Reason == payments.InvalidInput && pe.Field == "method":
		return bad("method", "pay.error_method")
	case pe.Reason == payments.InvalidInput:
		return bad(pe.Field, "pay.error_invalid_input")
	}
	return conflict("pay.error_" + string(pe.Reason))
}

// payReason is a refusal's data-reason on the payment page.
func payReason(key string) string {
	if r, ok := strings.CutPrefix(key, "pay.error_"); ok {
		return r
	}
	return key
}

// ---- Who owes ----

type owesGroup struct {
	ID, Name string
	Rows     []payments.Owing
}

type owesView struct {
	Groups []owesGroup
	Show   bool // building headings only with two or more (FR-16)
}

// owesPage is GET /owes (FR-16).
func (a *app) owesPage(w http.ResponseWriter, r *http.Request, s session) {
	a.view(w, r, s, http.StatusOK, "owes.html", func(tx pgx.Tx) (any, error) {
		list, err := payments.Owes(r.Context(), tx, a.today())
		var v owesView
		for _, o := range list { // already in building order
			if n := len(v.Groups); n == 0 || v.Groups[n-1].ID != o.BuildingID {
				v.Groups = append(v.Groups, owesGroup{ID: o.BuildingID, Name: o.BuildingName})
			}
			g := &v.Groups[len(v.Groups)-1]
			g.Rows = append(g.Rows, o)
		}
		v.Show = len(v.Groups) > 1
		return v, err
	})
}

// ---- the payment page ----

type payView struct {
	ContractID, RoomID, RoomName, Rep string
	Account                           payments.Account
	From, Bill                        string // where to go back, already checked
	Back, BackKey                     string
	Form                              form
	Reason                            string
	Credit, CreditAfter               int64 // asking to confirm credit (FR-5)
	Today                             time.Time
}

// fromOf is the page the form came from, as one of the fixed codes; a bill must be a live or voided bill of this contract.
// Nothing from the request is used as a URL (SPEC-07 §3 Routes).
func fromOf(r *http.Request, tx pgx.Tx, contractID, from, bill string) (string, string, error) {
	switch from {
	case "owes", "room", "contract":
		return from, "", nil
	case "bill":
		if !db.IsUUID(bill) {
			return "contract", "", nil
		}
		var ok bool
		err := tx.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM bills WHERE id = $1 AND contract_id = $2)`, bill, contractID).Scan(&ok)
		if !ok {
			return "contract", "", err
		}
		return "bill", bill, err
	}
	return "contract", "", nil
}

// backTo is the path for a from code.
func backTo(from, bill, contractID, roomID string) (path, key string) {
	switch from {
	case "owes":
		return "/owes", "owes.title"
	case "room":
		return "/rooms/" + roomID, "pay.back_room"
	case "bill":
		return "/bills/" + bill, "pay.back_bill"
	}
	return "/contracts/" + contractID, "contract.eyebrow"
}

// payPage is GET /contracts/{id}/payments/new?from=…: the amount is filled with what is owed (FR-6).
func (a *app) payPage(w http.ResponseWriter, r *http.Request, s session) {
	a.showPay(w, r, s, form{}, http.StatusOK, nil)
}

func (a *app) showPay(w http.ResponseWriter, r *http.Request, s session, f form, status int, credit *payments.Error) {
	id := r.PathValue("id")
	a.view(w, r, s, status, "pay.html", func(tx pgx.Tx) (any, error) {
		v := payView{ContractID: id, Form: f, Today: a.today()}
		if f.Key != "" && credit == nil {
			v.Reason = payReason(f.Key)
		}
		if credit != nil {
			v.Credit, v.CreditAfter = credit.Credit, credit.CreditAfter
		}
		if err := tx.QueryRow(r.Context(), `SELECT r.id::text, r.name FROM contracts c JOIN rooms r ON r.id = c.room_id WHERE c.id = $1`, id).
			Scan(&v.RoomID, &v.RoomName); err != nil {
			return nil, noRows(err)
		}
		var err error
		if v.Account, err = payments.Load(r.Context(), tx, id); err != nil {
			return nil, paymentsError(err)
		}
		if v.Rep, err = repName(r, tx, id, a.today()); err != nil {
			return nil, err
		}
		from, bill := r.URL.Query().Get("from"), r.URL.Query().Get("bill")
		if r.Method == http.MethodPost {
			from, bill = r.PostFormValue("from"), r.PostFormValue("bill")
		}
		if v.From, v.Bill, err = fromOf(r, tx, id, from, bill); err != nil {
			return nil, err
		}
		v.Back, v.BackKey = backTo(v.From, v.Bill, id, v.RoomID)
		if v.Form.Values == nil {
			v.Form.Values = url.Values{"method": {payments.MethodCash}, "received_on": {v.Today.Format(time.DateOnly)}}
			if owed := v.Account.Owed(); owed > 0 {
				v.Form.Values.Set("amount", groupDigits(owed))
			}
		}
		return v, nil
	})
}

// recordPayment is POST /contracts/{id}/payments: above what is owed, the page asks to confirm the credit (200, FR-5).
func (a *app) recordPayment(w http.ResponseWriter, r *http.Request, s session) {
	id := r.PathValue("id")
	var credit *payments.Error
	a.save(w, r, s, func(tx pgx.Tx) (string, error) {
		amount, ok := parseMoney(r.PostFormValue("amount"))
		if !ok || amount == 0 {
			return "", bad("amount", "pay.error_amount")
		}
		on, ok := parseDate(r.PostFormValue("received_on"))
		if !ok {
			return "", bad("received_on", "pay.error_date")
		}
		confirmed, _ := strconv.ParseInt(r.PostFormValue("confirm_credit"), 10, 64) // absent or garbled: 0, so it asks
		_, err := payments.Record(r.Context(), tx, payments.NewPayment{RequestID: r.PostFormValue("request_id"), ContractID: id,
			Method: r.PostFormValue("method"), Amount: amount, ReceivedOn: on, Today: a.today(), Confirmed: confirmed})
		var pe *payments.Error
		if errors.As(err, &pe) && pe.Reason == payments.ConfirmCredit {
			credit = pe
			return "", &refusal{Status: http.StatusOK, Key: "pay.credit_title"}
		}
		if err != nil {
			return "", paymentsError(err)
		}
		var room string
		if err := tx.QueryRow(r.Context(), `SELECT room_id::text FROM contracts WHERE id = $1`, id).Scan(&room); err != nil {
			return "", err
		}
		from, bill, err := fromOf(r, tx, id, r.PostFormValue("from"), r.PostFormValue("bill"))
		to, _ := backTo(from, bill, id, room)
		return to, err
	}, func(w http.ResponseWriter, r *http.Request, s session, f form, status int) {
		a.showPay(w, r, s, f, status, credit)
	})
}

// reversePayment is POST /payments/{id}/reverse (FR-8; a deposit payment goes back with its entry, FR-10). A refusal shows the
// contract page with the message on top.
func (a *app) reversePayment(w http.ResponseWriter, r *http.Request, s session) {
	paymentID := r.PathValue("id")
	var contractID string
	err := a.inTx(r.Context(), s.landlordID, s.userID, func(tx pgx.Tx) error {
		return noRows(tx.QueryRow(r.Context(), `SELECT contract_id::text FROM payments WHERE id = $1`, paymentID).Scan(&contractID))
	})
	switch {
	case errors.Is(err, errNotFound):
		http.NotFound(w, r)
		return
	case err != nil:
		a.unavailable(w, r, err)
		return
	}
	r.SetPathValue("id", contractID) // the contract page shown on a refusal
	a.save(w, r, s, func(tx pgx.Tx) (string, error) {
		_, err := payments.Reverse(r.Context(), tx, r.PostFormValue("request_id"), paymentID, a.today())
		return "/contracts/" + contractID, paymentsError(err)
	}, a.showContract)
}

// applyDeposit is POST /contracts/{id}/deposits/apply (FR-9).
func (a *app) applyDeposit(r *http.Request, tx pgx.Tx, id string) error {
	amount, ok := parseMoney(r.PostFormValue("amount"))
	if !ok || amount == 0 {
		return bad("amount", "pay.error_amount")
	}
	held, err1 := strconv.ParseInt(r.PostFormValue("seen_held"), 10, 64)
	balance, err2 := strconv.ParseInt(r.PostFormValue("seen_balance"), 10, 64)
	if err1 != nil || err2 != nil {
		return conflict("pay.error_changed")
	}
	_, err := payments.ApplyDeposit(r.Context(), tx, payments.Application{RequestID: r.PostFormValue("request_id"), ContractID: id,
		Amount: amount, Today: a.today(), SeenHeld: held, SeenBalance: balance})
	return paymentsError(err)
}

// payRow is a payment as the contract page lists it; reversals show on the payment they undo.
type payRow struct {
	payments.Payment
	ReversedOn time.Time
}

// payRows is the contract's payments, newest first, with the date each was reversed.
func payRows(list []payments.Payment) []payRow {
	on := map[string]time.Time{}
	for _, p := range list {
		if p.ReversesID != "" {
			on[p.ReversesID] = p.ReceivedOn
		}
	}
	var out []payRow
	for _, p := range list {
		if p.ReversesID == "" {
			out = append(out, payRow{Payment: p, ReversedOn: on[p.ID]})
		}
	}
	return out
}

// billPay is a bill as the contract page lists it, with its payment status while live.
type billPay struct {
	ID       string
	Period   time.Time
	Total    int64
	IssuedAt time.Time
	Voided   bool
	Pay      *payments.BillStatus
	Settle   bool // a move-out settlement (SPEC-10)
}

// payStatus is data-pay-status: paid, partly or unpaid (FR-2).
func payStatus(b payments.BillStatus) string {
	switch {
	case b.Left <= 0:
		return "paid"
	case b.Paid > 0:
		return "partly"
	}
	return "unpaid"
}
