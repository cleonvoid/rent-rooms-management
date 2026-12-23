package web

import (
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/cleonvoid/rent-rooms-management/internal/auth"
)

// adminActions maps each confirmation route to its account function's action code (SPEC-01 §3 Routes, C-01-010).
var adminActions = map[string]string{"reset-password": "reset_password", "disable": "disable", "enable": "enable"}

var uuidText = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// uuidOrNil is s when it is a uuid in canonical form, else nil, so odd input never reaches a uuid parameter.
func uuidOrNil(s string) any {
	if uuidText.MatchString(s) {
		return s
	}
	return nil
}

type landlordRow struct {
	ID, Name, Phone, Code string // Phone is masked: last 3 digits only
	Disabled              bool
}

// adminView is what every Admin page shows; each page uses its part.
type adminView struct {
	Back      string // where the language switch returns
	Landlords []landlordRow
	L         landlordRow // the landlord a confirmation or result is about
	Action    string      // route action: reset-password, disable, enable
	RequestID string
	Name      string // the create form's fields, kept after an error
	Phone     string
	Error     string // message key
	Minutes   int    // rate-limited: wait in minutes; Hours too when over an hour
	Hours     int
	Result    string // created, reset-password, disable, enable, already
	Password  string // the generated password, only on a 200 result page
	Words     []word
}

// word is one word of a generated password; Dash means a dash follows it, kept on the same line so no line starts with one.
type word struct {
	Text string
	Dash bool
}

func words(pw string) []word {
	parts := strings.Split(pw, "-")
	ws := make([]word, len(parts))
	for i, p := range parts {
		ws[i] = word{p, i < len(parts)-1}
	}
	return ws
}

// admin guards every /admin route: a landlord gets 404, a signed-out request goes to /login, and both leave a refusal with no
// actor (FR-11, FR-12). Only a GET to an existing route (known) is activity. On a POST the session is only read; the account
// function records the activity after the password check (C-01-010). Unknown routes are audited as "list".
func (a *app) admin(action string, known bool, next func(http.ResponseWriter, *http.Request, session)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s, err := a.session(r, known && r.Method == http.MethodGet)
		switch {
		case err != nil:
			a.unavailable(w, r, err)
		case s.signedIn() && !s.admin:
			a.refuse(r, action, r.PathValue("id"), "refused", "no_session")
			http.NotFound(w, r)
		case !s.signedIn():
			a.refuse(r, action, r.PathValue("id"), "refused", "no_session")
			http.Redirect(w, r, "/login", http.StatusSeeOther)
		default:
			w.Header().Set("Cache-Control", "no-store")
			next(w, r, s)
		}
	}
}

// refuse writes a refused or failed entry in its own transaction, so no rollback can erase it (FR-12). It names the Admin only
// for a live Admin session. A failure to write is logged; the request is refused either way.
func (a *app) refuse(r *http.Request, action, landlordID, outcome, reason string) {
	err := a.inTx(r.Context(), "", "", func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `SELECT admin_record_refusal($1, $2, $3, $4, $5)`, tokenHash(r), action, uuidOrNil(landlordID),
			outcome, reason)
		return err
	})
	if err != nil {
		a.Logger.Error("audit refusal not written", "err", err)
	}
}

func (a *app) renderAdmin(w http.ResponseWriter, r *http.Request, s session, status int, page string, v adminView) {
	a.render(w, status, pageLang(r, s), page, v)
}

// adminList is GET /admin: every landlord, masked (FR-9). The function audits the view.
func (a *app) adminList(w http.ResponseWriter, r *http.Request, s session) {
	v := adminView{Back: "/admin"}
	err := a.inTx(r.Context(), "", "", func(tx pgx.Tx) error {
		rows, _ := tx.Query(r.Context(), `SELECT id::text, name, masked_phone, code, disabled FROM admin_list_landlords($1)`, tokenHash(r))
		var err error
		v.Landlords, err = pgx.CollectRows(rows, pgx.RowToStructByPos[landlordRow])
		return err
	})
	if err != nil {
		a.unavailable(w, r, err)
		return
	}
	a.renderAdmin(w, r, s, http.StatusOK, "admin.html", v)
}

// newRequestID is a fresh random uuid (version 4) for one form (DEC-13).
func newRequestID() string {
	b := make([]byte, 16)
	rand.Read(b)
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// createForm is GET /admin/landlords/new.
func (a *app) createForm(w http.ResponseWriter, r *http.Request, s session) {
	a.renderAdmin(w, r, s, http.StatusOK, "admin_create.html", adminView{Back: r.URL.Path, RequestID: newRequestID()})
}

// getLandlord reads one landlord for a confirmation or result page; ok is false for an unknown id or the Admin. It records
// Admin activity, so a POST calls it only after the password check (PLAN-01 §1).
func (a *app) getLandlord(r *http.Request, id string) (l landlordRow, ok bool, err error) {
	if uuidOrNil(id) == nil {
		return l, false, nil
	}
	err = a.inTx(r.Context(), "", "", func(tx pgx.Tx) error {
		return tx.QueryRow(r.Context(), `SELECT id::text, name, masked_phone, code, disabled FROM admin_get_landlord($1, $2)`,
			tokenHash(r), id).Scan(&l.ID, &l.Name, &l.Phone, &l.Code, &l.Disabled)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return l, false, nil
	}
	return l, err == nil, err
}

// fits reports whether action can apply to l now: reset always, disable only an enabled account, enable only a disabled one.
func fits(action string, l landlordRow) bool {
	return action == "reset-password" || (action == "disable") != l.Disabled
}

// confirmPage is GET /admin/landlords/{id}/{action}: 404 for an unknown id or an action that doesn't fit the status.
func (a *app) confirmPage(action string) func(http.ResponseWriter, *http.Request, session) {
	return func(w http.ResponseWriter, r *http.Request, s session) {
		l, ok, err := a.getLandlord(r, r.PathValue("id"))
		switch {
		case err != nil:
			a.unavailable(w, r, err)
		case !ok || !fits(action, l):
			http.NotFound(w, r)
		default:
			a.renderAdmin(w, r, s, http.StatusOK, "admin_confirm.html", adminView{Back: r.URL.Path, L: l, Action: action, RequestID: newRequestID()})
		}
	}
}

// checkAdminPassword checks the Admin's own password for one action under DEC-4: over the limit for the Admin's number or the
// client address it returns the wait without checking; a wrong one counts against both, never against the landlord (FR-11),
// and is audited as failed; the right one clears the Admin's wait. It runs before, and apart from, the change (PLAN-01 §1).
func (a *app) checkAdminPassword(r *http.Request, s session, action, landlordID, password string) (wait time.Duration, ok bool, err error) {
	err = a.inTx(r.Context(), "", "", func(tx pgx.Tx) error {
		var phone, hash string
		if err := tx.QueryRow(r.Context(), `SELECT phone, password_hash FROM users WHERE id = $1`, s.userID).Scan(&phone, &hash); err != nil {
			return err
		}
		addrKey, phoneKey := auth.Key(a.LoginKey, auth.ClientAddr(r, a.TrustedProxy)), auth.Key(a.LoginKey, phone)
		var err error
		if wait, err = a.waitFor(r.Context(), tx, addrKey, phoneKey); err != nil || wait > 0 {
			return err
		}
		if ok, err = a.verify(r.Context(), hash, password); err != nil {
			return err
		}
		if a.PasswordChecked != nil {
			a.PasswordChecked()
		}
		if ok {
			_, err = tx.Exec(r.Context(), `DELETE FROM login_waits WHERE phone_key = $1`, phoneKey)
			return err
		}
		return a.recordFailure(r.Context(), tx, addrKey, phoneKey, a.Now())
	})
	switch {
	case err != nil:
	case wait > 0:
		a.refuse(r, action, landlordID, "refused", "rate_limited")
	case !ok:
		a.refuse(r, action, landlordID, "failed", "bad_password")
	}
	return wait, ok, err
}

// minutesHours is a wait as Login shows it: whole minutes rounded up, and hours too when over an hour.
func minutesHours(wait time.Duration) (int, int) {
	m := int((wait + time.Minute - 1) / time.Minute)
	if m > 60 {
		return m, int((wait + time.Hour - 1) / time.Hour)
	}
	return m, 0
}

// newPassword generates a passphrase and its hash, through the same slots as every password check.
func (a *app) newPassword(r *http.Request) (string, string, error) {
	select {
	case a.hashSlots <- struct{}{}:
	case <-r.Context().Done():
		return "", "", r.Context().Err()
	}
	defer func() { <-a.hashSlots }()
	pw := auth.Passphrase()
	return pw, auth.Hash(pw), nil
}

// change runs one account function in a transaction that starts after the password check, so the database's clock judges the
// session as it is now (PLAN-01 §1). If it fails, a failed entry is written apart and the error page is shown.
func (a *app) change(w http.ResponseWriter, r *http.Request, action, landlordID, sql string, args ...any) (string, bool) {
	var res string
	err := a.inTx(r.Context(), "", "", func(tx pgx.Tx) error {
		return tx.QueryRow(r.Context(), sql, args...).Scan(&res)
	})
	if err != nil {
		a.refuse(r, action, landlordID, "failed", "error")
		a.unavailable(w, r, err)
		return "", false
	}
	return res, true
}

// requestID reads the form's request_id; a malformed one is a bad request, audited as refused (FR-12).
func (a *app) requestID(w http.ResponseWriter, r *http.Request, action, landlordID string) (string, bool) {
	rid := r.PostFormValue("request_id")
	if uuidOrNil(rid) == nil {
		a.refuse(r, action, landlordID, "refused", "bad_request")
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
		return "", false
	}
	return rid, true
}

// passwordGate lets a POST through only with the Admin's right password (FR-10, DEC-4). An empty one is refused like an
// empty Login field: 401 and audited, but no hash and no throttle. Otherwise fail shows the page again with the
// status, message key and wait. Before that, the session is checked again and the activity recorded in one step, so a
// session that expired during the check goes to /login, and a failed attempt counts as activity like any POST (FR-11).
func (a *app) passwordGate(w http.ResponseWriter, r *http.Request, s session, action, landlordID string,
	fail func(status int, errKey string, wait time.Duration)) bool {
	password := r.PostFormValue("admin_password")
	var wait time.Duration
	if password == "" {
		a.refuse(r, action, landlordID, "refused", "no_password")
	} else {
		var ok bool
		var err error
		if wait, ok, err = a.checkAdminPassword(r, s, action, landlordID, password); err != nil {
			a.unavailable(w, r, err)
			return false
		} else if ok {
			return true // the account function checks the session and records the activity
		}
	}
	now, err := a.session(r, true)
	switch {
	case err != nil:
		a.unavailable(w, r, err)
	case !now.admin:
		http.Redirect(w, r, "/login", http.StatusSeeOther)
	case wait > 0:
		w.Header().Set("Retry-After", strconv.Itoa(int((wait+time.Second-1)/time.Second)))
		fail(http.StatusTooManyRequests, "admin.error_rate_limited", wait)
	case password == "":
		fail(http.StatusUnauthorized, "admin.error_password_empty", 0)
	default:
		fail(http.StatusUnauthorized, "admin.error_password", 0)
	}
	return false
}

// textOrEmpty is s if PostgreSQL can store it as text, else "", which the account function refuses with a reason.
func textOrEmpty(s string) string {
	if !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
		return ""
	}
	return s
}

// createLandlord is POST /admin/landlords (FR-10, DEC-13).
func (a *app) createLandlord(w http.ResponseWriter, r *http.Request, s session) {
	r.Body = http.MaxBytesReader(w, r.Body, maxLoginBody)
	rid, ok := a.requestID(w, r, "create_landlord", "")
	if !ok {
		return
	}
	v := adminView{Back: "/admin/landlords/new", RequestID: rid, Name: strings.TrimSpace(r.PostFormValue("name")),
		Phone: strings.TrimSpace(r.PostFormValue("phone"))}
	show := func(status int, errKey string, wait time.Duration) {
		v.Error = errKey
		v.Minutes, v.Hours = minutesHours(wait)
		a.renderAdmin(w, r, s, status, "admin_create.html", v)
	}
	if !a.passwordGate(w, r, s, "create_landlord", "", show) {
		return
	}
	number, err := auth.NormalizePhone(v.Phone)
	if err != nil {
		number = "" // the function refuses it as bad_phone and audits the refusal
	}
	pw, hash, err := a.newPassword(r)
	if err != nil {
		a.unavailable(w, r, err)
		return
	}
	res, ok := a.change(w, r, "create_landlord", "", `SELECT admin_create_landlord($1, $2, $3, $4, $5)`,
		tokenHash(r), rid, textOrEmpty(v.Name), number, hash)
	if !ok {
		return
	}
	switch res {
	case "ok":
		v.Result, v.Password, v.Words, v.Back = "created", pw, words(pw), "/admin"
		v.L = landlordRow{Name: v.Name, Phone: "•••• ••• " + number[len(number)-3:]}
		if err := a.inTx(r.Context(), "", "", func(tx pgx.Tx) error { // the function returns no id: find the code by the new number
			return tx.QueryRow(r.Context(), `SELECT upper(right(m.landlord_id::text, 6)) FROM users u JOIN memberships m
				ON m.user_id = u.id WHERE u.phone = $1`, number).Scan(&v.L.Code)
		}); err != nil { // the landlord exists: show the result, without the code
			a.Logger.Error("result page without account code", "err", err)
		}
		a.renderAdmin(w, r, s, http.StatusOK, "admin_result.html", v)
	case "already_done":
		a.renderAdmin(w, r, s, http.StatusConflict, "admin_result.html", adminView{Back: "/admin", Result: "already"})
	case "no_session":
		http.Redirect(w, r, "/login", http.StatusSeeOther)
	case "phone_exists", "bad_phone", "bad_name":
		show(http.StatusUnprocessableEntity, "admin.error_"+res, 0)
	default:
		a.unavailable(w, r, errors.New("create landlord: "+res))
	}
}

// confirmAction is POST /admin/landlords/{id}/{action} (FR-10, DEC-13). The order is SPEC-01 §3 Routes': the Admin password
// (401, 429), then the target (unknown → 404), then a previously successful request_id (409), then the status (doesn't fit →
// 404). Each refusal is audited and nothing changes; the action is never applied twice and no password is shown again.
func (a *app) confirmAction(action string) func(http.ResponseWriter, *http.Request, session) {
	code := adminActions[action]
	return func(w http.ResponseWriter, r *http.Request, s session) {
		r.Body = http.MaxBytesReader(w, r.Body, maxLoginBody)
		id := r.PathValue("id")
		rid, ok := a.requestID(w, r, code, id)
		if !ok {
			return
		}
		if uuidOrNil(id) == nil {
			a.refuse(r, code, "", "refused", "not_found")
			http.NotFound(w, r)
			return
		}
		v := adminView{Back: r.URL.Path, Action: action, RequestID: rid}
		show := func(status int, errKey string, wait time.Duration) { // the session is live and the check done: read the landlord
			l, found, err := a.getLandlord(r, id)
			switch {
			case err != nil:
				a.unavailable(w, r, err)
			case !found:
				http.NotFound(w, r)
			default:
				v.L, v.Error = l, errKey
				v.Minutes, v.Hours = minutesHours(wait)
				a.renderAdmin(w, r, s, status, "admin_confirm.html", v)
			}
		}
		if !a.passwordGate(w, r, s, code, id, show) {
			return
		}
		var res string
		if action == "reset-password" {
			var phone, pw, hash string
			if err := a.inTx(r.Context(), "", "", func(tx pgx.Tx) error { // only for the throttle key; never shown or logged
				err := tx.QueryRow(r.Context(), `SELECT u.phone FROM memberships m JOIN users u ON u.id = m.user_id
					WHERE m.landlord_id = $1 AND NOT u.is_admin LIMIT 1`, id).Scan(&phone)
				if errors.Is(err, pgx.ErrNoRows) {
					return nil // unknown landlord: the function refuses it as not_found
				}
				return err
			}); err != nil {
				a.unavailable(w, r, err)
				return
			}
			var err error
			if pw, hash, err = a.newPassword(r); err != nil {
				a.unavailable(w, r, err)
				return
			}
			if res, ok = a.change(w, r, code, id, `SELECT admin_reset_password($1, $2, $3, $4, $5)`,
				tokenHash(r), rid, id, hash, auth.Key(a.LoginKey, phone)); !ok {
				return
			}
			v.Password, v.Words = pw, words(pw)
		} else if res, ok = a.change(w, r, code, id, `SELECT admin_`+code+`($1, $2, $3)`, tokenHash(r), rid, id); !ok {
			return
		}
		switch res {
		case "ok":
			v.Result, v.Back = action, "/admin"
			var err error
			if v.L, _, err = a.getLandlord(r, id); err != nil { // the change is committed: show the result, with less detail
				a.Logger.Error("result page without landlord details", "err", err)
			}
			a.renderAdmin(w, r, s, http.StatusOK, "admin_result.html", v)
		case "already_done":
			a.renderAdmin(w, r, s, http.StatusConflict, "admin_result.html", adminView{Back: "/admin", Result: "already"})
		case "no_session":
			http.Redirect(w, r, "/login", http.StatusSeeOther)
		case "not_found", "wrong_status":
			http.NotFound(w, r)
		default:
			a.unavailable(w, r, errors.New(code+": "+res))
		}
	}
}
