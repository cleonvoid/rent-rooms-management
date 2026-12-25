// Package web serves the landlord pages.
package web

import (
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/cleonvoid/rent-rooms-management/internal/auth"
	"github.com/cleonvoid/rent-rooms-management/internal/rental"
)

// Config is everything the web app needs. The landlord always comes from the session, never from here.
type Config struct {
	DB           *pgxpool.Pool    // connected as the app role
	LoginKey     []byte           // HMAC key for login_attempts digests
	IDKey        rental.Key       // seals tenants' ID numbers (SPEC-04 DEC-1)
	TrustedProxy string           // IP of the reverse proxy whose X-Forwarded-For is used; empty trusts none
	Now          func() time.Time // clock; time.Now in production
	Logger       *slog.Logger
	// PasswordChecked runs after every password check (sign-in and Admin confirmation), whatever its result, before anything
	// is stored.
	// Tests use it to count checks and to force a race; nil in production.
	PasswordChecked func()
	// LandlordTx runs inside every request transaction, after its landlord is set ("" for none), with that transaction.
	// Tests use it to query what an Admin request can see (AC-13); nil in production.
	LandlordTx func(tx pgx.Tx, landlordID string)
	// PublicURL is where bill links point, an absolute http(s) URL without a trailing slash; empty disables sharing
	// (SPEC-09 §3 Routes). Never taken from a request's Host header.
	PublicURL string
}

//go:embed templates/*.html
var templateFiles embed.FS

//go:embed messages/*.json
var messageFiles embed.FS

//go:embed static
var staticFiles embed.FS

type app struct {
	Config
	pages     map[string]*template.Template // one set per language, each with its own t
	hashSlots chan struct{}                 // at most 4 password hashes at once (PLAN-01)
	dummyHash string                        // checked for unknown numbers, so timing doesn't reveal which exist (SPEC-01 §3)
}

// New returns the app's handler.
func New(cfg Config) http.Handler {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	cfg.PublicURL = strings.TrimRight(cfg.PublicURL, "/") // links never hold //b/
	a := &app{Config: cfg, hashSlots: make(chan struct{}, 4), dummyHash: auth.Hash(auth.Passphrase())}
	a.pages = map[string]*template.Template{}
	for lang, other := range map[string]string{"vi": "en", "en": "vi"} {
		t := messages(lang)
		funcs := template.FuncMap{"t": t, "lang": func() string { return lang }, "other": func() string { return other },
			"bar": func(brand, back string) topbar { return topbar{brand, back} }, "money": formatMoney,
			"moneyKeep": func(v int64) string { return groupDigits(v) + "\u00a0đ" }, // inside a sentence: never split from its đ
			"deref":     func(p *int64) int64 { return *p }, "month": monthText, "groupDigits": groupDigits, "unit": unitKey,
			"lastMonth": func(t time.Time) time.Time { return t.AddDate(0, -1, 0) }, // a rule's end is exclusive
			"ruleForm":  func(f form, methods []string, id string) ruleFormView { return ruleFormView{f, methods, id} },
			"form0":     func() form { return form{} },
			"ruleRowOf": func(r ruleRow, v feeView) ruleRowView { return ruleRowView{r, v.Fee.Kind, v.EndRule, v.EndForm} },
			"rid":       newRequestID, // a fresh request_id for each form shown (SPEC-04 §3 Routes)
			"date":      dateText, "field": field, "iso": func(t time.Time) string { return t.Format(time.DateOnly) },
			"derefb": func(p *bool) bool { return *p }, "vat": vatText, "signed": signedText, "trimSign": func(s string) string { return strings.TrimLeft(strings.TrimSpace(s), "-−") },
			"today": func() string { return a.today().Format(time.DateOnly) }, "hasPrefix": strings.HasPrefix, "moneyBack": moneyBack, "payStatus": payStatus,
			"neg":     func(v int64) int64 { return -v },
			"lastDay": func(t time.Time) time.Time { return t.AddDate(0, 0, -1) }, // periods end exclusive
			"withdrawOf": func(id, kind string, on time.Time, label string) withdrawView {
				return withdrawView{id, kind, on, label}
			},
			"slotOf": slotOf, "evnOf": evnOf, "add1": func(i int) int { return i + 1 }, "list": func(s ...string) []string { return s },
			"slot": func(prefix string, i int) string { return fmt.Sprintf("%s_%d", prefix, i) },
			"tn": func(key string, n int, arg string) string { // a count: key_one for 1, then %d and an optional %s
				if n == 1 {
					key += "_one"
				}
				if arg == "" {
					return fmt.Sprintf(t(key), n)
				}
				return fmt.Sprintf(t(key), n, arg)
			},
			"num": func(p *int64) string { // a stored reading as she typed it, "" when empty
				if p == nil {
					return ""
				}
				return groupDigits(*p)
			},
			"tf": func(key, arg string) string { // a message with one %s, such as a month
				if arg == "" {
					return t(key)
				}
				return fmt.Sprintf(t(key), arg)
			}}
		a.pages[lang] = template.Must(template.New("").Funcs(funcs).ParseFS(templateFiles, "templates/*.html"))
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /login", a.loginPage)
	mux.HandleFunc("POST /login", a.login)
	mux.HandleFunc("POST /logout", a.logout)
	mux.HandleFunc("POST /lang", a.setLang)
	mux.HandleFunc("GET /{$}", a.home)
	mux.Handle("GET /static/", http.FileServerFS(staticFiles))
	// SPEC-03 §3 Routes: the landlord's buildings, rooms, fees and rules.
	for pattern, h := range map[string]func(http.ResponseWriter, *http.Request, session){
		"GET /buildings":                    a.buildings,
		"POST /buildings":                   a.addBuilding,
		"GET /buildings/{id}":               a.building,
		"POST /buildings/{id}":              a.editBuilding,
		"POST /buildings/{id}/delete":       a.deleteBuilding,
		"POST /buildings/{id}/rooms":        a.addRoom,
		"GET /rooms/{id}":                   a.room,
		"POST /rooms/{id}":                  a.editRoom,
		"POST /rooms/{id}/archive":          a.archiveRoom,
		"POST /rooms/{id}/delete":           a.deleteRoom,
		"POST /buildings/{id}/fees":         a.addFee,
		"GET /fees/{id}":                    a.fee,
		"POST /fees/{id}/rules":             a.addBuildingRule,
		"POST /fees/{id}/delete":            a.deleteFee,
		"POST /rooms/{id}/fees/{fee}/rules": a.addRoomRule,
		"POST /rules/{id}/end":              a.endRule,
		"POST /rules/{id}/delete":           a.deleteRule,
	} {
		mux.HandleFunc(pattern, a.landlord(h))
	}
	for pattern, h := range a.contractRoutes() { // SPEC-04 §3 Routes
		mux.HandleFunc(pattern, a.landlord(h))
	}
	mux.HandleFunc("GET /readings", a.landlord(a.readingsPage)) // SPEC-05 §3 Routes
	mux.HandleFunc("POST /readings", a.saveReading)             // its own session check: 401 JSON when signed out
	for pattern, h := range a.billRoutes() {                    // SPEC-06 §3 Routes
		mux.HandleFunc(pattern, a.landlord(h))
	}
	for pattern, h := range a.moveOutRoutes() { // SPEC-10 §3 Routes
		mux.HandleFunc(pattern, a.landlord(h))
	}
	for pattern, h := range a.paymentRoutes() { // SPEC-07 §3 Routes
		mux.HandleFunc(pattern, a.landlord(h))
	}
	for pattern, h := range a.linkRoutes() { // SPEC-09 §3 Routes
		mux.HandleFunc(pattern, a.landlord(h))
	}
	mux.HandleFunc("/b/", a.publicBill) // no session: anyone with the link (FR-14)
	for pattern, h := range a.tenantRoutes() {
		mux.HandleFunc(pattern, a.landlord(h))
	}
	mux.HandleFunc("GET /admin", a.admin("list", true, a.adminList))
	mux.HandleFunc("GET /admin/landlords/new", a.admin("create_landlord", true, a.createForm))
	mux.HandleFunc("POST /admin/landlords", a.admin("create_landlord", true, a.createLandlord))
	for path, action := range adminActions {
		mux.HandleFunc("GET /admin/landlords/{id}/"+path, a.admin(action, true, a.confirmPage(path)))
		mux.HandleFunc("POST /admin/landlords/{id}/"+path, a.admin(action, true, a.confirmAction(path)))
	}
	unknown := a.admin("list", false, func(w http.ResponseWriter, r *http.Request, _ session) { http.NotFound(w, r) })
	mux.HandleFunc("/admin", unknown) // any other method or path under /admin is still guarded: 404 for a landlord, not 405
	mux.HandleFunc("/admin/", unknown)
	return securityHeaders(http.NewCrossOriginProtection().Handler(mux)) // every route, before any session check (SPEC-01 §3)
}

// securityHeaders lets a page run and load only the app's own files (icons in the CSS are data: images) and keeps every page
// out of another site's frame. Strict-Transport-Security belongs to the HTTPS proxy (row 8).
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}

// messages returns the template function t for lang.
func messages(lang string) func(string) string {
	data, err := messageFiles.ReadFile("messages/" + lang + ".json")
	if err != nil {
		panic(err)
	}
	var m map[string]string
	if err := json.Unmarshal(data, &m); err != nil {
		panic(err)
	}
	return func(key string) string {
		if s, ok := m[key]; ok {
			return s
		}
		panic("missing message " + key) // the i18n test catches this before it ships
	}
}

// unavailable answers a database failure with the error page, without leaking it; the error is logged without request data.
// It follows the lang cookie, since the database may be what failed. Its language switch returns to the page on a GET; after a
// POST it returns to / instead, because a POST path may have no page (POST /logout).
func (a *app) unavailable(w http.ResponseWriter, r *http.Request, err error) {
	a.Logger.Error("request failed", "err", err)
	back := "/"
	if r.Method == http.MethodGet {
		back = r.URL.Path
	}
	a.render(w, http.StatusServiceUnavailable, pageLang(r, session{}), "error.html", back)
}

// topbar is what layout.html's top bar shows: the brand's message key and the path the language switch returns to.
type topbar struct{ Brand, Back string }

// pageLang is the signed-in user's language, else the lang cookie's, else Vietnamese (FR-7).
func pageLang(r *http.Request, s session) string {
	if s.language != "" {
		return s.language
	}
	if l := cookieLang(r, langCookie); l != "" {
		return l
	}
	return "vi"
}

// cookieLang is the language this device shows when signed out (langCookie), or the switch made while signed out that sign-in
// still has to save (pendingLangCookie); "" if none.
func cookieLang(r *http.Request, name string) string {
	if c, err := r.Cookie(name); err == nil && (c.Value == "vi" || c.Value == "en") {
		return c.Value
	}
	return ""
}
