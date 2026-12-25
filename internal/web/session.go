package web

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/cleonvoid/rent-rooms-management/internal/bills"
	"github.com/cleonvoid/rent-rooms-management/internal/db"
	"github.com/cleonvoid/rent-rooms-management/internal/payments"
)

// session is who sent the request. A landlord session carries a landlord; an Admin session never does (FR-5, FR-11).
type session struct {
	userID, landlordID string
	language           string // users.language
	admin              bool
}

func (s session) signedIn() bool { return s.userID != "" }

// tokenHash returns the SHA-256 of the cookie's 32 bytes, or nil when there is no well-formed cookie.
func tokenHash(r *http.Request) []byte {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil || len(raw) != 32 {
		return nil
	}
	h := sha256.Sum256(raw)
	return h[:]
}

// session looks the cookie up in sessions, then admin_sessions. Landlord expiry uses the injected clock (DEC-3); Admin expiry
// and activity use the database's now() (DEC-11, PLAN-01 §1), checked before activity is recorded. activity is set only for a
// GET to an existing /admin route. A disabled user or an expired session counts as signed out.
func (a *app) session(r *http.Request, activity bool) (session, error) {
	var s session
	token := tokenHash(r)
	if token == nil {
		return s, nil
	}
	err := a.inTx(r.Context(), "", "", func(tx pgx.Tx) error {
		err := tx.QueryRow(r.Context(), `SELECT s.user_id::text, s.landlord_id::text, u.language FROM sessions s JOIN users u ON u.id = s.user_id
			WHERE s.token_hash = $1 AND s.expires_at > $2 AND u.disabled_at IS NULL`, token, a.Now()).Scan(&s.userID, &s.landlordID, &s.language)
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		live := `s.token_hash = $1 AND u.id = s.user_id AND u.is_admin AND u.disabled_at IS NULL
			AND s.expires_at > now() AND s.last_seen_at > now() - interval '30 minutes'`
		q := `SELECT s.user_id::text, u.language FROM admin_sessions s, users u WHERE ` + live
		if activity { // checked and recorded in one statement: a session deleted meanwhile is refused, and an older
			// request (earlier now()) never moves a newer request's activity back
			q = `UPDATE admin_sessions s SET last_seen_at = greatest(s.last_seen_at, now()) FROM users u WHERE ` + live +
				` RETURNING s.user_id::text, u.language`
		}
		err = tx.QueryRow(r.Context(), q, token).Scan(&s.userID, &s.language)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		s.admin = err == nil
		return err
	})
	return s, err
}

// inTx runs fn in a transaction as the given landlord and user ("" for none) and reports it to Config.LandlordTx.
func (a *app) inTx(ctx context.Context, landlordID, userID string, fn func(pgx.Tx) error) error {
	return db.InTx(ctx, a.DB, landlordID, userID, func(tx pgx.Tx) error {
		if a.LandlordTx != nil {
			a.LandlordTx(tx, landlordID)
		}
		return fn(tx)
	})
}

type pageView struct {
	Name       string
	NeedsSetup bool   // Home shows "Start here" until setup is done (SPEC-04 §3)
	LandlordID string // the device copy's key for logout.js (SPEC-05 FR-10): an id, no personal data
	// SPEC-05 FR-12: the month /readings opens and the rooms still missing a number; -1 when none needs readings that month.
	ReadingsMonth time.Time
	ReadingsLeft  int
	Bills         bills.HomeCount   // SPEC-06 FR-23
	Owes          payments.HomeLine // SPEC-07 FR-17
}

func (a *app) render(w http.ResponseWriter, status int, lang, page string, v any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := a.pages[lang].ExecuteTemplate(w, page, v); err != nil {
		a.Logger.Error("render", "page", page, "err", err)
	}
}

// home is GET /: the landlord's Home; the Admin goes to /admin, anyone else to /login.
func (a *app) home(w http.ResponseWriter, r *http.Request) {
	s, err := a.session(r, false)
	switch {
	case err != nil:
		a.unavailable(w, r, err)
		return
	case !s.signedIn():
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	case s.admin:
		http.Redirect(w, r, "/admin", http.StatusSeeOther)
		return
	}
	v := pageView{LandlordID: s.landlordID}
	if err := a.inTx(r.Context(), s.landlordID, s.userID, func(tx pgx.Tx) (err error) {
		if err = tx.QueryRow(r.Context(), `SELECT name, NOT EXISTS (SELECT 1 FROM rental_setup) FROM landlords WHERE id = $1`,
			s.landlordID).Scan(&v.Name, &v.NeedsSetup); err != nil || v.NeedsSetup {
			return err
		}
		if v.ReadingsMonth, v.ReadingsLeft, err = homeReadings(r, tx, a.today()); err != nil {
			return err
		}
		if v.Bills, _, err = bills.Home(r.Context(), tx, a.today()); err != nil {
			return err
		}
		v.Owes, err = payments.Home(r.Context(), tx, a.today())
		return err
	}); err != nil {
		a.unavailable(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	a.render(w, http.StatusOK, pageLang(r, s), "home.html", v)
}

// logout is POST /logout: this session only, whichever role it belongs to.
func (a *app) logout(w http.ResponseWriter, r *http.Request) {
	if token := tokenHash(r); token != nil {
		if err := a.inTx(r.Context(), "", "", func(tx pgx.Tx) error {
			if _, err := tx.Exec(r.Context(), `DELETE FROM sessions WHERE token_hash = $1`, token); err != nil {
				return err
			}
			_, err := tx.Exec(r.Context(), `DELETE FROM admin_sessions WHERE token_hash = $1`, token)
			return err
		}); err != nil {
			a.unavailable(w, r, err)
			return
		}
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: true,
		SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

const (
	langCookie        = "lang"         // what this device shows when signed out
	pendingLangCookie = "lang_pending" // a switch made while signed out, saved to users.language at the next sign-in (FR-7)
)

// setLang is POST /lang: remembers vi or en in a cookie and, when signed in, for that user only; then goes back to a local
// path (FR-7). It is not Admin activity. If the database fails, the cookie still switches this device, so the error page follows.
func (a *app) setLang(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxLoginBody) // too big: lang reads as empty → 400
	lang := r.PostFormValue("lang")
	if lang != "vi" && lang != "en" {
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
		return
	}
	s, err := a.session(r, false)
	if err == nil && s.signedIn() {
		err = a.inTx(r.Context(), "", s.userID, func(tx pgx.Tx) error { // the users policy limits the change to app.user_id
			_, err := tx.Exec(r.Context(), `UPDATE users SET language = $1 WHERE id = $2`, lang, s.userID)
			return err
		})
	}
	if err != nil {
		a.Logger.Error("language not saved", "err", err)
	}
	setLangCookie(w, langCookie, lang, int((365 * 24 * time.Hour).Seconds()))
	if err == nil && !s.signedIn() {
		setLangCookie(w, pendingLangCookie, lang, 0) // until the browser closes: an old choice shouldn't wait for someone else's sign-in
	}
	back := localPath(r.PostFormValue("back"))
	if strings.HasPrefix(back, "/b/") {
		privateHeaders(w.Header()) // the redirect holds a bill's token (SPEC-09 FR-16)
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

func setLangCookie(w http.ResponseWriter, name, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", MaxAge: maxAge, HttpOnly: true, Secure: true,
		SameSite: http.SameSiteLaxMode})
}

// localPath returns back if it is a path on this site, else "/": no scheme, no host, no "//" or "/\" that browsers read as a host.
func localPath(back string) string {
	u, err := url.Parse(back)
	if err != nil || u.Scheme != "" || u.Host != "" || !strings.HasPrefix(back, "/") || strings.HasPrefix(back, "//") ||
		strings.HasPrefix(back, `/\`) || strings.ContainsAny(back, "\\\r\n") {
		return "/"
	}
	return back
}
