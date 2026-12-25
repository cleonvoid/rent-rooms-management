package web

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/cleonvoid/rent-rooms-management/internal/auth"
)

const (
	sessionCookie    = "__Host-session"
	landlordLifetime = 30 * 24 * time.Hour // DEC-3
	adminLifetime    = 12 * time.Hour      // DEC-11; the database sets the Admin row's times itself
	addressLimit     = 50                  // failures per client address in auth.Window (DEC-4)
	maxLoginBody     = 8 << 10             // a phone number and a password of at most 64 characters fit many times over
)

// loginView is what login.html shows. Phone is shown back only to the person who just typed it, never logged.
// Minutes is set only when rate-limited; Hours too when the wait is over an hour (shown as hours, SPEC-01 §3 Login).
type loginView struct {
	Phone, Error   string
	Minutes, Hours int
}

func (a *app) renderLogin(w http.ResponseWriter, r *http.Request, status int, v loginView) {
	a.render(w, status, pageLang(r, session{}), "login.html", v)
}

// loginPage is GET /login; someone signed in goes to /.
func (a *app) loginPage(w http.ResponseWriter, r *http.Request) {
	s, err := a.session(r, false)
	switch {
	case err != nil:
		a.unavailable(w, r, err)
	case s.signedIn():
		http.Redirect(w, r, "/", http.StatusSeeOther)
	default:
		a.renderLogin(w, r, http.StatusOK, loginView{})
	}
}

// attempt is the result of one sign-in: a session token, or how long to wait (429), or neither (401).
type attempt struct {
	token  string
	maxAge time.Duration
	wait   time.Duration
}

// login is POST /login (SPEC-01 FR-3, FR-4, FR-9, DEC-4).
func (a *app) login(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxLoginBody) // too big: the fields read as empty → 400
	phone, password := strings.TrimSpace(r.PostFormValue("phone")), r.PostFormValue("password")
	view := loginView{Phone: phone}
	if phone == "" || password == "" { // before any throttle or hash, and never recorded (SPEC-01 §3 Login)
		view.Error = "login.error_empty"
		a.renderLogin(w, r, http.StatusBadRequest, view)
		return
	}
	number, err := auth.NormalizePhone(phone)
	valid := err == nil
	if !valid {
		number = phone // a malformed number is an ordinary failure, throttled under what was typed
	}
	var res attempt
	err = a.passwordTx(r.Context(), func(tx pgx.Tx) error {
		var err error
		res, err = a.signIn(r.Context(), tx, auth.Key(a.LoginKey, auth.ClientAddr(r, a.TrustedProxy)),
			auth.Key(a.LoginKey, number), number, valid, password, cookieLang(r, pendingLangCookie))
		return err
	})
	switch {
	case err != nil:
		a.unavailable(w, r, err)
	case res.token != "":
		a.removeOldSignIns(r.Context())
		http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: res.token, Path: "/", MaxAge: int(res.maxAge.Seconds()),
			HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
		setLangCookie(w, pendingLangCookie, "", -1) // saved by signIn: never again from this device
		http.Redirect(w, r, "/", http.StatusSeeOther)
	case res.wait > 0:
		w.Header().Set("Retry-After", strconv.Itoa(int((res.wait+time.Second-1)/time.Second)))
		view.Error, view.Minutes = "login.error_rate_limited", int((res.wait+time.Minute-1)/time.Minute)
		if view.Minutes > 60 {
			view.Hours = int((res.wait + time.Hour - 1) / time.Hour)
		}
		a.renderLogin(w, r, http.StatusTooManyRequests, view)
	default:
		view.Error = "login.error_generic"
		a.renderLogin(w, r, http.StatusUnauthorized, view)
	}
}

// signIn runs one attempt in tx. Attempts for the same address or number wait for each other, so concurrent ones can't pass a
// limit; locks are always taken address first, then number. lang, if set, is a choice made before sign-in and is saved (FR-7).
func (a *app) signIn(ctx context.Context, tx pgx.Tx, addrKey, phoneKey []byte, number string, valid bool, password, lang string) (attempt, error) {
	wait, err := a.waitFor(ctx, tx, addrKey, phoneKey)
	if err != nil || wait > 0 {
		return attempt{wait: wait}, err
	}

	// One hash per attempt, against a dummy for an unknown or malformed number, so timing doesn't tell which numbers exist.
	// A malformed number can't belong to a user (users.phone has a CHECK), so it isn't looked up: odd input never reaches SQL as text.
	hash := a.dummyHash
	var userID string
	var landlordID *string
	var epoch int64
	var enabled, isAdmin bool
	if valid {
		err = tx.QueryRow(ctx, `SELECT u.id::text, u.password_hash, u.auth_epoch, u.disabled_at IS NULL, u.is_admin, m.landlord_id::text
		FROM users u LEFT JOIN memberships m ON m.user_id = u.id WHERE u.phone = $1`, number).
			Scan(&userID, &hash, &epoch, &enabled, &isAdmin, &landlordID)
		if errors.Is(err, pgx.ErrNoRows) {
			hash = a.dummyHash
		} else if err != nil {
			return attempt{}, err
		}
	}
	ok := auth.Verify(hash, password)
	if a.PasswordChecked != nil {
		a.PasswordChecked()
	}
	ok = ok && userID != "" && enabled && (isAdmin || landlordID != nil)
	now := a.Now() // the check took time: waits and sessions start from its end

	if ok { // FR-4: with the user row locked, the epoch read with the hash is unchanged and the user still enabled
		if _, err := tx.Exec(ctx, `SELECT set_config('app.user_id', $1, true)`, userID); err != nil {
			return attempt{}, err
		}
		err := tx.QueryRow(ctx, `SELECT auth_epoch = $2 AND disabled_at IS NULL FROM users WHERE id = $1 FOR UPDATE`, userID, epoch).Scan(&ok)
		if errors.Is(err, pgx.ErrNoRows) {
			ok = false
		} else if err != nil {
			return attempt{}, err
		}
	}
	if !ok {
		return attempt{}, a.recordFailure(ctx, tx, addrKey, phoneKey, now)
	}

	if _, err := tx.Exec(ctx, `DELETE FROM login_waits WHERE phone_key = $1`, phoneKey); err != nil {
		return attempt{}, err
	}
	if lang != "" {
		if _, err := tx.Exec(ctx, `UPDATE users SET language = $1 WHERE id = $2`, lang, userID); err != nil {
			return attempt{}, err
		}
	}
	raw := make([]byte, 32)
	rand.Read(raw)
	tokenHash := sha256.Sum256(raw)
	res := attempt{token: base64.RawURLEncoding.EncodeToString(raw), maxAge: landlordLifetime}
	if isAdmin {
		res.maxAge = adminLifetime
		_, err = tx.Exec(ctx, `INSERT INTO admin_sessions (token_hash, user_id) VALUES ($1, $2)`, tokenHash[:], userID) // times: now()
	} else {
		_, err = tx.Exec(ctx, `INSERT INTO sessions (token_hash, user_id, landlord_id, created_at, expires_at) VALUES ($1, $2, $3, $4, $5)`,
			tokenHash[:], userID, *landlordID, now, now.Add(landlordLifetime))
	}
	return res, err
}

// removeOldSignIns deletes expired sessions and attempts no limit counts any more. It runs in its own transaction, so a failure
// is only logged and she is signed in anyway. login_waits stays: its failure counts have no end (DEC-4).
func (a *app) removeOldSignIns(ctx context.Context) {
	now := a.Now()
	err := a.inTx(ctx, "", "", func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE expires_at <= least(now(), $1)`, now); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM admin_sessions WHERE expires_at <= now()`); err != nil { // times: now()
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM login_attempts WHERE at <= least(now(), $1)`, now.Add(-auth.Window))
		return err
	})
	if err != nil {
		a.Logger.Error("old sign-ins not removed", "err", err)
	}
}

// waitFor takes the locks for the address and the number, address first, so concurrent attempts can't pass a limit, and
// returns how long either must still wait (DEC-4); 0 lets the attempt go on. Used by sign-in and Admin confirmations.
func (a *app) waitFor(ctx context.Context, tx pgx.Tx, addrKey, phoneKey []byte) (time.Duration, error) {
	// Two lock classes, 1 and 2: a typed "number" that is another client's address must not take that client's lock.
	for i, k := range [][]byte{addrKey, phoneKey} {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1::int, $2::int)`, int32(i+1), int32(binary.BigEndian.Uint32(k))); err != nil {
			return 0, err
		}
	}
	// Over a limit: 429, no password check, nothing recorded, no wait extended. Judged once the locks are held.
	now := a.Now()
	var wait time.Duration
	var recent int
	var oldest *time.Time
	if err := tx.QueryRow(ctx, `SELECT count(*), min(at) FROM login_attempts WHERE address_key = $1 AND at > $2 AND at <= $3`,
		addrKey, now.Add(-auth.Window), now).Scan(&recent, &oldest); err != nil {
		return 0, err
	}
	if recent >= addressLimit {
		wait = oldest.Add(auth.Window).Sub(now)
	}
	var lockedUntil *time.Time
	err := tx.QueryRow(ctx, `SELECT locked_until FROM login_waits WHERE phone_key = $1`, phoneKey).Scan(&lockedUntil)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return 0, err
	}
	if lockedUntil != nil && lockedUntil.After(now) {
		wait = max(wait, lockedUntil.Sub(now))
	}
	return wait, nil
}

// passwordTx runs a password check's transaction, at most 4 at once (PLAN-01 §4). The slot comes before the connection, so
// waiting checks don't hold the connections pages need; a client that left stops waiting.
func (a *app) passwordTx(ctx context.Context, fn func(pgx.Tx) error) error {
	select {
	case a.hashSlots <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-a.hashSlots }()
	return a.inTx(ctx, "", "", fn)
}

// recordFailure counts a failure for the address and the number; every 5th consecutive one for the number starts a wait (DEC-4).
// The count is raised in SQL on the row as it is now, so a reset that deleted it during the check starts it again from 1.
func (a *app) recordFailure(ctx context.Context, tx pgx.Tx, addrKey, phoneKey []byte, now time.Time) error {
	if _, err := tx.Exec(ctx, `DELETE FROM login_attempts WHERE address_key = $1 AND at <= $2`, addrKey, now.Add(-auth.Window)); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO login_attempts (address_key, at) VALUES ($1, $2)`, addrKey, now); err != nil {
		return err
	}
	var failures int
	if err := tx.QueryRow(ctx, `INSERT INTO login_waits (phone_key, failures) VALUES ($1, 1)
		ON CONFLICT (phone_key) DO UPDATE SET failures = login_waits.failures + 1 RETURNING failures`, phoneKey).Scan(&failures); err != nil {
		return err
	}
	if w := auth.Wait(failures); w > 0 {
		_, err := tx.Exec(ctx, `UPDATE login_waits SET locked_until = $2 WHERE phone_key = $1`, phoneKey, now.Add(w))
		return err
	}
	return nil
}
