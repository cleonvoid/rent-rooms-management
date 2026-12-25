package web

import (
	"errors"
	"html/template"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/cleonvoid/rent-rooms-management/internal/db"
	"github.com/cleonvoid/rent-rooms-management/internal/links"
	"github.com/cleonvoid/rent-rooms-management/internal/vietqr"
)

// SPEC-09 §3 Routes: bank details, sharing a bill, and the public bill page.

func (a *app) linkRoutes() map[string]func(http.ResponseWriter, *http.Request, session) {
	return map[string]func(http.ResponseWriter, *http.Request, session){
		"POST /buildings/{id}/bank":    a.saveBank,
		"POST /bills/{id}/link":        a.shareBill,
		"POST /bills/{id}/link/revoke": a.revokeLink,
	}
}

// ---- bank details (FR-1) ----

var accountRE = regexp.MustCompile(`^[0-9]{1,19}$`)

// bankRow is a building's saved bank details; Code is "" when it has none.
type bankRow struct{ Code, Name, Account, Holder string }

type bankOption struct{ Code, Name string }

// loadBank is the building's bank details and the banks to choose from.
func loadBank(r *http.Request, tx pgx.Tx, buildingID string) (bankRow, []bankOption, error) {
	var b bankRow
	if err := tx.QueryRow(r.Context(), `SELECT coalesce(d.bank_code, ''), coalesce(k.short_name, ''), coalesce(d.bank_account, ''),
		coalesce(d.bank_holder, '') FROM buildings d LEFT JOIN banks k ON k.code = d.bank_code WHERE d.id = $1`, buildingID).
		Scan(&b.Code, &b.Name, &b.Account, &b.Holder); err != nil {
		return b, nil, noRows(err)
	}
	rows, _ := tx.Query(r.Context(), `SELECT code, short_name FROM banks ORDER BY short_name, code`)
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[bankOption])
	return b, list, err
}

// saveBank is POST /buildings/{id}/bank: all three fields, or all three empty to clear them. Spaces and dashes in the account
// number are dropped. log_change() records that they changed, never their values (FR-19).
func (a *app) saveBank(w http.ResponseWriter, r *http.Request, s session) {
	id := r.PathValue("id")
	a.save(w, r, s, func(tx pgx.Tx) (string, error) {
		if err := buildingExists(r, tx, id); err != nil {
			return "", err
		}
		code := strings.TrimSpace(r.PostFormValue("bank_code"))
		account := strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(r.PostFormValue("bank_account")))
		holder := strings.TrimSpace(r.PostFormValue("bank_holder"))
		var args [3]any // all nil: clear
		if code != "" || account != "" || holder != "" {
			var known bool
			if err := tx.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM banks WHERE code = $1)`, code).Scan(&known); err != nil {
				return "", err
			}
			switch {
			case !known:
				return "", bad("bank_code", "bank.error_bank")
			case !accountRE.MatchString(account):
				return "", bad("bank_account", "bank.error_account")
			case holder == "" || utf8.RuneCountInString(holder) > 50:
				return "", bad("bank_holder", "bank.error_holder")
			}
			args = [3]any{code, account, holder}
		}
		_, err := tx.Exec(r.Context(), `UPDATE buildings SET bank_code = $2, bank_account = $3, bank_holder = $4 WHERE id = $1`,
			id, args[0], args[1], args[2])
		return "/buildings/" + id, err
	}, a.showBuilding)
}

// ---- sharing a bill (FR-3 to FR-7) ----

// shareOf fills the bill page's share card: no PUBLIC_URL, the live link, a closed contract with none, or none yet.
func (a *app) shareOf(r *http.Request, tx pgx.Tx, v *billView) error {
	if a.PublicURL == "" {
		v.Share = "no-public-url"
		return nil
	}
	k, has, err := links.Current(r.Context(), tx, v.ID)
	switch {
	case err != nil:
		return err
	case has:
		v.Share, v.Link = "live", a.PublicURL+"/b/"+k.Token
	case v.Closed:
		v.Share = "closed" // FR-7: no new link
	default:
		v.Share = "none"
	}
	return nil
}

// linksError turns a links refusal into what she sees: not found is 404, anything else 409 in the share card.
func linksError(err error) error {
	var le *links.Error
	if !errors.As(err, &le) {
		return err
	}
	if le.Reason == links.NotFound {
		return errNotFound
	}
	return conflict("share.error_" + string(le.Reason))
}

// shareBill is POST /bills/{id}/link: makes the link, or finds the one there is.
func (a *app) shareBill(w http.ResponseWriter, r *http.Request, s session) {
	id := r.PathValue("id")
	a.save(w, r, s, func(tx pgx.Tx) (string, error) {
		_, err := links.Create(r.Context(), tx, r.PostFormValue("request_id"), id)
		if err == nil && a.PublicURL == "" {
			return "", conflict("share.error_no_public_url") // checked after Create, so another landlord's bill is still 404
		}
		return "/bills/" + id + "#share", linksError(err)
	}, a.showBill)
}

// revokeLink is POST /bills/{id}/link/revoke; with no live link it changes nothing.
func (a *app) revokeLink(w http.ResponseWriter, r *http.Request, s session) {
	id := r.PathValue("id")
	a.save(w, r, s, func(tx pgx.Tx) (string, error) {
		return "/bills/" + id + "#share", linksError(links.Revoke(r.Context(), tx, id))
	}, a.showBill)
}

// ---- the public bill page (FR-8 to FR-18) ----

// privateHeaders keep a /b/ response out of search engines, other sites' referrers and caches (FR-16).
func privateHeaders(h http.Header) {
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
}

// publicView is what the renter sees. It holds no name, phone or address (FR-12): billStatus reads none.
type publicView struct {
	billView
	Building string
	Status   string // paid, partly or unpaid
	Bank     *publicBank
	Back     string // the language switch returns here
}

type publicBank struct {
	Name, Account, Holder, Message string
	QR                             template.HTML
}

// publicBill is GET /b/{token}. It never reads a session (FR-14). Everything is read in one snapshot: the token, then, as the
// link's landlord, the bill (PLAN-09 §4). Every cause of failure gets the same 404 page (FR-15).
func (a *app) publicBill(w http.ResponseWriter, r *http.Request) {
	privateHeaders(w.Header())
	lang := pageLang(r, session{})
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		a.render(w, http.StatusNotFound, lang, "not_available.html", nil) // no database for a method that opens nothing
		return
	}
	var v publicView
	found := false
	err := db.InReadTx(r.Context(), a.DB, func(tx pgx.Tx) error {
		t, ok, err := links.Resolve(r.Context(), tx, strings.TrimPrefix(r.URL.Path, "/b/"))
		if err != nil || !ok {
			return err
		}
		if v.billView, err = billStatus(r, tx, t.BillID); err != nil || v.Pay == nil {
			return ignoreNotFound(err)
		}
		v.Status, v.Back = payStatus(*v.Pay), r.URL.Path
		var bin, name, account, holder string
		if err := tx.QueryRow(r.Context(), `SELECT d.name, coalesce(k.bin, ''), coalesce(k.short_name, ''), coalesce(d.bank_account, ''),
			coalesce(d.bank_holder, '') FROM contracts c JOIN rooms m ON m.id = c.room_id JOIN buildings d ON d.id = m.building_id
			LEFT JOIN banks k ON k.code = d.bank_code WHERE c.id = $1`, v.ContractID).Scan(&v.Building, &bin, &name, &account, &holder); err != nil {
			return err
		}
		found = true
		if bin == "" || v.Pay.Left <= 0 {
			return nil
		}
		b := publicBank{Name: name, Account: account, Holder: holder, Message: vietqr.Message(v.RoomName, v.Month)}
		payload, err := vietqr.Payload(vietqr.Transfer{BIN: bin, Account: account, Amount: v.Pay.Left, Message: b.Message})
		if err != nil {
			return err
		}
		if b.QR, err = vietqr.SVG(payload); err != nil {
			return err
		}
		v.Bank = &b
		return nil
	})
	switch {
	case err != nil:
		a.unavailable(w, r, err)
	case !found:
		a.render(w, http.StatusNotFound, lang, "not_available.html", nil)
	default:
		a.render(w, http.StatusOK, lang, "bill_public.html", v)
	}
}

// ignoreNotFound makes a bill that isn't there the 404 page, not an error.
func ignoreNotFound(err error) error {
	if errors.Is(err, errNotFound) {
		return nil
	}
	return err
}
