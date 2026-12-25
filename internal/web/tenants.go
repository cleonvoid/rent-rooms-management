package web

import (
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/cleonvoid/rent-rooms-management/internal/billing"
	"github.com/cleonvoid/rent-rooms-management/internal/rental"
)

// tenantView is the tenant page (SPEC-04 §3, FR-13, DEC-2).
type tenantView struct {
	Back        string
	ID          string
	Name, Phone string
	Masked      string // the masked ID number, "unreadable", or "" when none is stored
	Full        string // after "Show" only: the full number or "unreadable"
	Contracts   []tenantContract
	Form        form
	Alert       string
}

type tenantContract struct {
	ID, Room       string
	From, MovedOut time.Time // MovedOut: the day their stay ended (they left, or the contract was settled); zero while it goes on
	Cancelled      bool
}

func (a *app) tenantRoutes() map[string]func(http.ResponseWriter, *http.Request, session) {
	return map[string]func(http.ResponseWriter, *http.Request, session){
		"GET /tenants/{id}":            a.tenant,
		"POST /tenants/{id}":           a.updateTenant,
		"POST /tenants/{id}/delete":    a.deleteTenant,
		"POST /tenants/{id}/id-number": a.revealTenant,
	}
}

func (a *app) tenant(w http.ResponseWriter, r *http.Request, s session) {
	a.showTenant(w, r, s, form{}, http.StatusOK)
}

// revealTenant is POST /tenants/{id}/id-number: the page once with the full number, never cached, never in a URL (DEC-2).
func (a *app) revealTenant(w http.ResponseWriter, r *http.Request, s session) {
	w.Header().Set("Cache-Control", "no-store")
	a.loadTenant(w, r, s, form{}, http.StatusOK, true)
}

func (a *app) showTenant(w http.ResponseWriter, r *http.Request, s session, f form, status int) {
	a.loadTenant(w, r, s, f, status, false)
}

func (a *app) loadTenant(w http.ResponseWriter, r *http.Request, s session, f form, status int, reveal bool) {
	id := r.PathValue("id")
	a.view(w, r, s, status, "tenant.html", func(tx pgx.Tx) (any, error) {
		v := tenantView{Back: "/tenants/" + id, ID: id, Form: f}
		if f.Field == "" && f.Key != "form.error_text" { // a page refusal (delete): the message on top, the edit form untouched
			v.Alert, v.Form = f.Key, form{}
		}
		var phone *string
		var sealed []byte
		if err := tx.QueryRow(r.Context(), `SELECT full_name, phone, id_number FROM tenants WHERE id = $1`, id).Scan(&v.Name, &phone, &sealed); err != nil {
			return nil, noRows(err)
		}
		if phone != nil {
			v.Phone = *phone
		}
		if sealed != nil {
			plain, err := a.IDKey.Open(s.landlordID, id, sealed)
			v.Masked = rental.Mask(plain)
			if err != nil {
				v.Masked = "unreadable"
			}
			if reveal {
				v.Full = cmpOr(plain, err)
			}
		}
		rows, _ := tx.Query(r.Context(), `SELECT c.id::text, rm.name, min(o.valid_from),
				CASE WHEN bool_and(o.valid_to IS NOT NULL) THEN max(o.valid_to) ELSE c.moved_out_on END, c.cancelled_at IS NOT NULL
			FROM contract_occupants o JOIN contracts c ON c.id = o.contract_id JOIN rooms rm ON rm.id = c.room_id
			WHERE o.tenant_id = $1 GROUP BY c.id, rm.name ORDER BY min(o.valid_from) DESC`, id)
		var err error
		if v.Contracts, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (tenantContract, error) {
			var x tenantContract
			var out *time.Time
			err := row.Scan(&x.ID, &x.Room, &x.From, &out, &x.Cancelled)
			x.From, x.MovedOut = billing.FromDB(x.From), dayOpen(out)
			return x, err
		}); err != nil {
			return nil, err
		}
		if v.Form.Values == nil {
			v.Form.Values = map[string][]string{"full_name": {v.Name}, "phone": {v.Phone}}
		}
		return v, nil
	})
}

// cmpOr is the opened number, or "unreadable" when it didn't open.
func cmpOr(plain string, err error) string {
	if err != nil {
		return "unreadable"
	}
	return plain
}

// updateTenant is POST /tenants/{id}: an empty ID number keeps the stored one; id_number_clear removes it.
func (a *app) updateTenant(w http.ResponseWriter, r *http.Request, s session) {
	id := r.PathValue("id")
	a.save(w, r, s, func(tx pgx.Tx) (string, error) {
		t := rental.NewTenant{FullName: r.PostFormValue("full_name"), Phone: r.PostFormValue("phone"), IDNumber: r.PostFormValue("id_number")}
		clear := r.PostFormValue("id_number_clear") == "on" && strings.TrimSpace(t.IDNumber) == ""
		return "/tenants/" + id, rentalError(rental.UpdateTenant(r.Context(), tx, a.IDKey, id, t, clear), "")
	}, a.showTenant)
}

// deleteTenant is POST /tenants/{id}/delete: only someone in no contract.
func (a *app) deleteTenant(w http.ResponseWriter, r *http.Request, s session) {
	id := r.PathValue("id")
	a.save(w, r, s, func(tx pgx.Tx) (string, error) {
		return "/", rentalError(rental.DeleteTenant(r.Context(), tx, id), "")
	}, a.showTenant)
}
