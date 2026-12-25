package web

// The landlord's settings (SPEC-03): buildings and rooms (C-03-004). Every route goes through landlord(); the landlord comes from
// the session only, and the database's row policies decide what exists, so another landlord's id reads as not found.

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/cleonvoid/rent-rooms-management/internal/billing"
	"github.com/cleonvoid/rent-rooms-management/internal/bills"
	"github.com/cleonvoid/rent-rooms-management/internal/db"
)

// maxSettingsBody bounds a settings form; a larger body is refused: read as empty, it could clear what is saved.
const maxSettingsBody = 16 << 10

// errNotFound answers 404: no such row for this landlord.
var errNotFound = errors.New("not found")

// refusal is a change the landlord can fix: the page is shown again with Status, her input and the message Key beside Field.
type refusal struct {
	Status          int
	Field, Key, Arg string // Arg fills the message's %s, such as a month
}

func (e *refusal) Error() string { return e.Key }

// form is what she typed, shown again after a refusal.
type form struct {
	Values          url.Values
	Field, Key, Arg string // the marked input, its message key and the key's argument
}

func (f form) V(name string) string { return f.Values.Get(name) }
func (f form) Bad(name string) bool { return slices.Contains(strings.Fields(f.Field), name) } // Field may name several

// landlord guards every landlord route: signed out → /login, an Admin → 404 (SPEC-03 §3 Routes).
func (a *app) landlord(next func(http.ResponseWriter, *http.Request, session)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s, err := a.session(r, false)
		switch {
		case err != nil:
			a.unavailable(w, r, err)
		case !s.signedIn():
			http.Redirect(w, r, "/login", http.StatusSeeOther)
		case s.admin:
			http.NotFound(w, r)
		default:
			for _, name := range []string{"id", "fee", "oid", "eid", "sid", "pid"} { // a malformed id is not found, never a database error
				if v := r.PathValue(name); v != "" && !db.IsUUID(v) {
					http.NotFound(w, r)
					return
				}
			}
			w.Header().Set("Cache-Control", "no-store")
			r.Body = http.MaxBytesReader(w, r.Body, maxSettingsBody)
			if err := parseForm(r); err != nil {
				status := http.StatusBadRequest
				if _, big := errors.AsType[*http.MaxBytesError](err); big {
					status = http.StatusRequestEntityTooLarge
				}
				http.Error(w, http.StatusText(status), status)
				return
			}
			next(w, r, s)
		}
	}
}

// parseForm reads the whole form, so PostFormValue never hides a body that couldn't be read as empty fields.
func parseForm(r *http.Request) error {
	if err := r.ParseForm(); err != nil {
		return err
	}
	if err := r.ParseMultipartForm(maxSettingsBody); err != nil && !errors.Is(err, http.ErrNotMultipart) {
		return err
	}
	return nil
}

// save runs fn as the landlord and redirects to the path it returns. A refusal shows the page again (show), not found is
// 404, anything else the error page. Nothing of a refused change is kept: the transaction rolls back.
func (a *app) save(w http.ResponseWriter, r *http.Request, s session, fn func(pgx.Tx) (string, error),
	show func(http.ResponseWriter, *http.Request, session, form, int)) {
	var to string
	err := a.inTx(r.Context(), s.landlordID, s.userID, func(tx pgx.Tx) (err error) {
		to, err = fn(tx)
		return err
	})
	var ref *refusal
	switch {
	case err == nil:
		http.Redirect(w, r, to, http.StatusSeeOther)
	case errors.As(err, &ref):
		show(w, r, s, form{Values: r.PostForm, Field: ref.Field, Key: ref.Key, Arg: ref.Arg}, ref.Status)
	case db.ErrCode(err) == "22021": // a zero byte or text that isn't UTF-8, in any field: PostgreSQL refuses to store it
		show(w, r, s, form{Values: r.PostForm, Key: "form.error_text"}, http.StatusUnprocessableEntity)
	case errors.Is(err, errNotFound):
		http.NotFound(w, r)
	default:
		a.unavailable(w, r, err)
	}
}

// view loads a page as the landlord and renders it; not found is 404.
func (a *app) view(w http.ResponseWriter, r *http.Request, s session, status int, page string, load func(pgx.Tx) (any, error)) {
	var v any
	err := a.inTx(r.Context(), s.landlordID, s.userID, func(tx pgx.Tx) (err error) {
		v, err = load(tx)
		return err
	})
	switch {
	case errors.Is(err, errNotFound):
		http.NotFound(w, r)
	case err != nil:
		a.unavailable(w, r, err)
	default:
		a.render(w, status, pageLang(r, s), page, v)
	}
}

// pgCode is the SQLSTATE of a database error, or "".
// noRows turns "no row" into errNotFound.
func noRows(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotFound
	}
	return err
}

// parseMoney reads whole VND as she types it, dots or spaces between thousands allowed (SPEC-03 §3), up to the typo guard.
func parseMoney(s string) (int64, bool) {
	s = strings.NewReplacer(".", "", " ", "").Replace(strings.TrimSpace(s))
	if s == "" || len(s) > 10 || strings.Trim(s, "0123456789") != "" {
		return 0, false
	}
	v, err := strconv.ParseInt(s, 10, 64)
	return v, err == nil && v <= 1_000_000_000
}

// formatMoney writes 3000000 as "3.000.000 đ" in both languages (ux.md §1).
func formatMoney(v int64) string { return groupDigits(v) + " đ" }

// groupDigits writes 3000000 as "3.000.000", as she types it into a money field.
func groupDigits(v int64) string {
	d := strconv.FormatInt(v, 10)
	var b strings.Builder
	for i, c := range d {
		if i > 0 && (len(d)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(c)
	}
	return b.String()
}

// ---- buildings ----

type buildingRow struct{ ID, Name, Address string }

type roomRow struct {
	ID, BuildingID, Name string
	ListRent             *int64
	UnderRepair          bool
	Archived             bool
}

type buildingsView struct {
	Back      string
	Buildings []buildingRow
	Form      form
}

type buildingView struct {
	Back     string
	Building buildingRow
	Rooms    []roomRow
	Statuses map[string]string     // room id → data-status (FR-7)
	Lets     map[string]roomStatus // room id → who lives there or moves in
	RoomForm form                  // add a room
	EditForm form                  // edit the building
	Alert    string
	EditOpen bool
	Month    time.Time // the month the fees' prices are for
	Fees     []feeRow
	FeeForm  form // add a fee
	FeeOpen  bool
	Kinds    []string
	Methods  []string
	Bank     bankRow // SPEC-09 FR-1
	Banks    []bankOption
	BankForm form
	BankOpen bool
}

type roomView struct {
	Back              string
	Room              roomRow
	Building          buildingRow
	Form              form
	Alert             string
	Month, Prev, Next time.Time
	Fees              []appliedRow
	RuleForm          form // a refused room rule, for fee RuleFee
	RuleFee           string
	Contract          *roomContract  // the contract covering today, or the coming one
	Bills             []bills.Issued // the current contract's bills, newest first (SPEC-06 FR-23)
	Earlier           []roomContract
	Status            string
	CanLet            bool // not archived and no contract without a move-out (a room settled for a later day can be booked, FR-10)
}

// buildings is GET /buildings: exactly one building opens it, unless ?all=1 (Q-23).
func (a *app) buildings(w http.ResponseWriter, r *http.Request, s session) {
	a.showBuildings(w, r, s, form{}, http.StatusOK)
}

func (a *app) showBuildings(w http.ResponseWriter, r *http.Request, s session, f form, status int) {
	var list []buildingRow
	err := a.inTx(r.Context(), s.landlordID, s.userID, func(tx pgx.Tx) error {
		rows, _ := tx.Query(r.Context(), `SELECT id::text, name, coalesce(address, '') FROM buildings ORDER BY name`)
		var err error
		list, err = pgx.CollectRows(rows, pgx.RowToStructByPos[buildingRow])
		return err
	})
	switch {
	case err != nil:
		a.unavailable(w, r, err)
	case r.Method == http.MethodGet && len(list) == 1 && r.URL.Query().Get("all") == "":
		http.Redirect(w, r, "/buildings/"+list[0].ID, http.StatusSeeOther)
	default:
		a.render(w, status, pageLang(r, s), "buildings.html", buildingsView{Back: "/buildings?all=1", Buildings: list, Form: f})
	}
}

// nameField reads a building's, room's or fee's name: 1 to 100 characters, as a tenant's (the unique indexes hold about 2,700 bytes).
func nameField(r *http.Request, key string) (string, error) {
	name := strings.TrimSpace(r.PostFormValue("name"))
	if name == "" || utf8.RuneCountInString(name) > 100 {
		return "", &refusal{Status: http.StatusUnprocessableEntity, Field: "name", Key: key}
	}
	return name, nil
}

// buildingFields checks the building form.
func buildingFields(r *http.Request) (name string, address *string, err error) {
	if name, err = nameField(r, "building.error_name"); err != nil {
		return "", nil, err
	}
	if v := strings.TrimSpace(r.PostFormValue("address")); v != "" {
		address = &v
	}
	return name, address, nil
}

func nameTaken(err error, key string) error {
	if db.ErrCode(err) == "23505" {
		return &refusal{Status: http.StatusUnprocessableEntity, Field: "name", Key: key}
	}
	return err
}

// addBuilding is POST /buildings.
func (a *app) addBuilding(w http.ResponseWriter, r *http.Request, s session) {
	a.save(w, r, s, func(tx pgx.Tx) (string, error) {
		name, address, err := buildingFields(r)
		if err != nil {
			return "", err
		}
		var id string
		err = tx.QueryRow(r.Context(), `INSERT INTO buildings (landlord_id, name, address) VALUES ($1, $2, $3) RETURNING id::text`,
			s.landlordID, name, address).Scan(&id)
		return "/buildings/" + id, nameTaken(err, "building.error_name_taken")
	}, a.showBuildings)
}

// building is GET /buildings/{id}.
func (a *app) building(w http.ResponseWriter, r *http.Request, s session) {
	a.showBuilding(w, r, s, form{}, http.StatusOK)
}

// showBuilding renders the building page; after a refusal the form she used is filled in again.
func (a *app) showBuilding(w http.ResponseWriter, r *http.Request, s session, f form, status int) {
	id := r.PathValue("id")
	a.view(w, r, s, status, "building.html", func(tx pgx.Tx) (any, error) {
		v := buildingView{Back: "/buildings/" + id}
		if err := tx.QueryRow(r.Context(), `SELECT id::text, name, coalesce(address, '') FROM buildings WHERE id = $1`, id).
			Scan(&v.Building.ID, &v.Building.Name, &v.Building.Address); err != nil {
			return nil, noRows(err)
		}
		rows, _ := tx.Query(r.Context(), `SELECT id::text, building_id::text, name, list_rent, under_repair, archived_at IS NOT NULL
			FROM rooms WHERE building_id = $1 AND archived_at IS NULL ORDER BY name`, id)
		var err error
		if v.Rooms, err = pgx.CollectRows(rows, pgx.RowToStructByPos[roomRow]); err != nil {
			return nil, err
		}
		st, err := a.roomStatuses(r, tx, id)
		if err != nil {
			return nil, err
		}
		v.Statuses, v.Lets = map[string]string{}, st
		for _, x := range v.Rooms {
			v.Statuses[x.ID] = statusOf(st[x.ID], x.UnderRepair)
		}
		v.Month, v.Kinds, v.Methods = a.monthNow(), []string{"electricity", "water", "other"}, allMethods
		if v.Fees, err = loadFees(r, tx, id, v.Month); err != nil {
			return nil, err
		}
		if v.Bank, v.Banks, err = loadBank(r, tx, id); err != nil {
			return nil, err
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/bank"):
			v.BankForm, v.BankOpen = f, true
		case strings.HasSuffix(r.URL.Path, "/fees"):
			v.FeeForm, v.FeeOpen = f, true
		case strings.HasSuffix(r.URL.Path, "/rooms"):
			v.RoomForm = f
		case strings.HasSuffix(r.URL.Path, "/delete"):
			v.Alert = f.Key
		case r.Method == http.MethodPost:
			v.EditForm, v.EditOpen = f, true
		}
		if v.EditForm.Values == nil {
			v.EditForm.Values = url.Values{"name": {v.Building.Name}, "address": {v.Building.Address}}
		}
		if v.BankForm.Values == nil {
			v.BankForm.Values = url.Values{"bank_code": {v.Bank.Code}, "bank_account": {v.Bank.Account}, "bank_holder": {v.Bank.Holder}}
		}
		return v, nil
	})
}

// editBuilding is POST /buildings/{id}.
func (a *app) editBuilding(w http.ResponseWriter, r *http.Request, s session) {
	id := r.PathValue("id")
	a.save(w, r, s, func(tx pgx.Tx) (string, error) {
		if err := buildingExists(r, tx, id); err != nil {
			return "", err
		}
		name, address, err := buildingFields(r)
		if err != nil {
			return "", err
		}
		_, err = tx.Exec(r.Context(), `UPDATE buildings SET name = $2, address = $3 WHERE id = $1`, id, name, address)
		return "/buildings/" + id, nameTaken(err, "building.error_name_taken")
	}, a.showBuilding)
}

func buildingExists(r *http.Request, tx pgx.Tx, id string) error {
	var x int
	return noRows(tx.QueryRow(r.Context(), `SELECT 1 FROM buildings WHERE id = $1`, id).Scan(&x))
}

// deleteBuilding is POST /buildings/{id}/delete: only with no rooms and no fees (FR-11).
func (a *app) deleteBuilding(w http.ResponseWriter, r *http.Request, s session) {
	id := r.PathValue("id")
	a.save(w, r, s, func(tx pgx.Tx) (string, error) {
		tag, err := tx.Exec(r.Context(), `DELETE FROM buildings WHERE id = $1`, id)
		switch {
		case db.ErrCode(err) == "23503":
			return "", &refusal{Status: http.StatusConflict, Key: "building.error_in_use"}
		case err != nil:
			return "", err
		case tag.RowsAffected() == 0:
			return "", errNotFound
		}
		return "/buildings?all=1", nil
	}, a.showBuilding)
}

// ---- rooms ----

// roomFields checks the room form.
func roomFields(r *http.Request) (name string, rent *int64, repair bool, err error) {
	if name, err = nameField(r, "room.error_name"); err != nil {
		return "", nil, false, err
	}
	if v := strings.TrimSpace(r.PostFormValue("list_rent")); v != "" {
		n, ok := parseMoney(v)
		if !ok {
			return "", nil, false, &refusal{Status: http.StatusUnprocessableEntity, Field: "list_rent", Key: "form.error_money"}
		}
		rent = &n
	}
	return name, rent, r.PostFormValue("under_repair") != "", nil
}

// addRoom is POST /buildings/{id}/rooms.
func (a *app) addRoom(w http.ResponseWriter, r *http.Request, s session) {
	id := r.PathValue("id")
	a.save(w, r, s, func(tx pgx.Tx) (string, error) {
		if err := buildingExists(r, tx, id); err != nil {
			return "", err
		}
		name, rent, repair, err := roomFields(r)
		if err != nil {
			return "", err
		}
		_, err = tx.Exec(r.Context(), `INSERT INTO rooms (landlord_id, building_id, name, list_rent, under_repair) VALUES ($1, $2, $3, $4, $5)`,
			s.landlordID, id, name, rent, repair)
		return "/buildings/" + id, nameTaken(err, "room.error_name_taken")
	}, a.showBuilding)
}

func loadRoom(r *http.Request, tx pgx.Tx, id string) (roomRow, error) {
	var v roomRow
	err := tx.QueryRow(r.Context(), `SELECT id::text, building_id::text, name, list_rent, under_repair, archived_at IS NOT NULL
		FROM rooms WHERE id = $1`, id).Scan(&v.ID, &v.BuildingID, &v.Name, &v.ListRent, &v.UnderRepair, &v.Archived)
	return v, noRows(err)
}

// openRoom loads a room that isn't archived, locked for the change; an archived room is refused with 409 (SPEC-03 §3).
func openRoom(r *http.Request, tx pgx.Tx, id string) (roomRow, error) {
	var x int
	if err := tx.QueryRow(r.Context(), `SELECT 1 FROM rooms WHERE id = $1 FOR UPDATE`, id).Scan(&x); err != nil {
		return roomRow{}, noRows(err)
	}
	v, err := loadRoom(r, tx, id)
	if err == nil && v.Archived {
		err = &refusal{Status: http.StatusConflict, Key: "room.error_archived"}
	}
	return v, err
}

// room is GET /rooms/{id}.
func (a *app) room(w http.ResponseWriter, r *http.Request, s session) {
	a.showRoom(w, r, s, form{}, http.StatusOK)
}

func (a *app) showRoom(w http.ResponseWriter, r *http.Request, s session, f form, status int) {
	id := r.PathValue("id")
	a.view(w, r, s, status, "room.html", func(tx pgx.Tx) (any, error) {
		v := roomView{Back: "/rooms/" + id}
		var err error
		if v.Room, err = loadRoom(r, tx, id); err != nil {
			return nil, err
		}
		if err := tx.QueryRow(r.Context(), `SELECT id::text, name, coalesce(address, '') FROM buildings WHERE id = $1`, v.Room.BuildingID).
			Scan(&v.Building.ID, &v.Building.Name, &v.Building.Address); err != nil {
			return nil, err
		}
		v.Month = a.monthNow()
		if m := r.URL.Query().Get("month"); m != "" {
			var ok bool
			if v.Month, ok = parseMonth(m); !ok {
				return nil, errNotFound
			}
		}
		if v.Contract, v.Earlier, err = a.roomContracts(r, tx, id); err != nil {
			return nil, err
		}
		if v.Contract != nil {
			if v.Bills, err = bills.ForContract(r.Context(), tx, v.Contract.ID); err != nil {
				return nil, err
			}
		}
		v.CanLet = !v.Room.Archived
		for _, c := range append(v.Earlier, ptrSlice(v.Contract)...) {
			if !c.Cancelled && c.MovedOut.IsZero() {
				v.CanLet = false
			}
		}
		st, err := a.roomStatuses(r, tx, v.Room.BuildingID)
		if err != nil {
			return nil, err
		}
		v.Status = statusOf(st[id], v.Room.UnderRepair)
		v.Back = "/rooms/" + id + "?month=" + v.Month.Format("2006-01")
		v.Prev, v.Next = v.Month.AddDate(0, -1, 0), v.Month.AddDate(0, 1, 0)
		applied, err := billing.LoadRules(r.Context(), tx, id, v.Month)
		if err != nil {
			return nil, err
		}
		for _, x := range applied {
			v.Fees = append(v.Fees, appliedRow{x, methodsFor[x.Kind]})
		}
		switch {
		case f.Field == "" && f.Key != "form.error_text":
			v.Alert = f.Key
		case r.PathValue("fee") != "":
			v.RuleForm, v.RuleFee = f, r.PathValue("fee")
		default:
			v.Form = f
		}
		if v.Form.Values == nil {
			rent := ""
			if v.Room.ListRent != nil {
				rent = groupDigits(*v.Room.ListRent)
			}
			repair := ""
			if v.Room.UnderRepair {
				repair = "on"
			}
			v.Form.Values = url.Values{"name": {v.Room.Name}, "list_rent": {rent}, "under_repair": {repair}}
		}
		return v, nil
	})
}

// editRoom is POST /rooms/{id}.
func (a *app) editRoom(w http.ResponseWriter, r *http.Request, s session) {
	id := r.PathValue("id")
	a.save(w, r, s, func(tx pgx.Tx) (string, error) {
		if _, err := openRoom(r, tx, id); err != nil {
			return "", err
		}
		name, rent, repair, err := roomFields(r)
		if err != nil {
			return "", err
		}
		_, err = tx.Exec(r.Context(), `UPDATE rooms SET name = $2, list_rent = $3, under_repair = $4 WHERE id = $1`, id, name, rent, repair)
		return "/rooms/" + id, nameTaken(err, "room.error_name_taken")
	}, a.showRoom)
}

// archiveRoom is POST /rooms/{id}/archive: gone from lists, history kept (Q-22).
func (a *app) archiveRoom(w http.ResponseWriter, r *http.Request, s session) {
	id := r.PathValue("id")
	a.save(w, r, s, func(tx pgx.Tx) (string, error) {
		v, err := openRoom(r, tx, id)
		if err != nil {
			return "", err
		}
		_, err = tx.Exec(r.Context(), `UPDATE rooms SET archived_at = now() WHERE id = $1`, id)
		if db.ErrCode(err) == "P0001" { // a live or coming contract (FR-7, the rooms_archive_free trigger)
			return "", &refusal{Status: http.StatusConflict, Key: "room.error_let"}
		}
		return "/buildings/" + v.BuildingID, err
	}, a.showRoom)
}

// deleteRoom is POST /rooms/{id}/delete: only while nothing refers to it (FR-11).
func (a *app) deleteRoom(w http.ResponseWriter, r *http.Request, s session) {
	id := r.PathValue("id")
	a.save(w, r, s, func(tx pgx.Tx) (string, error) {
		v, err := openRoom(r, tx, id)
		if err != nil {
			return "", err
		}
		_, err = tx.Exec(r.Context(), `DELETE FROM rooms WHERE id = $1`, id)
		if db.ErrCode(err) == "23503" {
			return "", &refusal{Status: http.StatusConflict, Key: "room.error_in_use"}
		}
		return "/buildings/" + v.BuildingID, err
	}, a.showRoom)
}

// ---- fees and rules (C-03-006) ----

// methodsFor is SPEC-03 DEC-2, in the order the forms list them. The database enforces the same list.
var methodsFor = map[string][]string{
	"electricity": {"metered_flat", "metered_tiered"},
	"water":       {"metered_flat", "per_person", "per_room"},
	"other":       {"per_room", "per_person", "per_vehicle"},
}

var allMethods = []string{"metered_flat", "metered_tiered", "per_room", "per_person", "per_vehicle"}

// monthNow is the first day of this month in Asia/Ho_Chi_Minh.
func (a *app) monthNow() time.Time {
	t := a.Now().In(billing.VN)
	return billing.Date(t.Year(), t.Month(), 1)
}

// parseMonth reads a month as the month picker sends it (YYYY-MM) or as typed where there is none (MM/YYYY).
func parseMonth(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{"2006-01", "01/2006"} {
		if t, err := time.Parse(layout, s); err == nil && t.Year() >= 2000 && t.Year() < 2100 {
			return billing.Date(t.Year(), t.Month(), 1), true
		}
	}
	return time.Time{}, false
}

// monthText writes a month as 01/2027 in both languages (ux.md §1).
func monthText(t time.Time) string { return t.Format("01/2006") }

// ruleFields reads method, price and month from a rule form. The kind decides nothing here: the database refuses a method
// the fee's kind doesn't allow, and AddRule reports it.
func ruleFields(r *http.Request) (billing.NewRule, error) {
	var n billing.NewRule
	n.Method = r.PostFormValue("method")
	if !slices.Contains(allMethods, n.Method) {
		return n, &refusal{Status: http.StatusUnprocessableEntity, Field: "method", Key: "rule.error_method"}
	}
	price := strings.TrimSpace(r.PostFormValue("price"))
	switch {
	case n.Method == "metered_tiered" && price != "":
		return n, &refusal{Status: http.StatusUnprocessableEntity, Field: "price", Key: "rule.error_no_price"}
	case n.Method != "metered_tiered":
		v, ok := parseMoney(price)
		if !ok {
			return n, &refusal{Status: http.StatusUnprocessableEntity, Field: "price", Key: "form.error_money"}
		}
		n.Price = &v
	}
	var ok bool
	if n.From, ok = parseMonth(r.PostFormValue("from")); !ok {
		return n, &refusal{Status: http.StatusUnprocessableEntity, Field: "from", Key: "rule.error_month"}
	}
	return n, nil
}

// ruleError turns a billing refusal into what she sees; field is the form's month field.
func ruleError(err error, field string) error {
	var be *billing.Error
	if !errors.As(err, &be) {
		return err
	}
	ref := &refusal{Status: http.StatusUnprocessableEntity, Field: field}
	switch be.Reason {
	case billing.NotFound:
		return errNotFound
	case billing.LaterRuleExists:
		ref.Key, ref.Arg = "rule.error_later", monthText(be.Day)
	case billing.RuleOverlap:
		ref.Key, ref.Arg = "rule.error_overlap", monthText(be.Day)
	case billing.MethodNotAllowed:
		ref.Field, ref.Key = "method", "rule.error_method_kind"
	case billing.RuleEnded:
		ref.Key = "rule.error_ended"
	case billing.EmptyPeriod:
		ref.Key = "rule.error_end_before"
	default:
		ref.Key = "rule.error_month"
	}
	return ref
}

type feeRow struct {
	ID, Name, Kind string
	Method         string // this month's building rule; "" when none
	Price          *int64
}

type ruleRow struct {
	ID, RoomID, RoomName string
	RoomArchived         bool
	Method               string
	Price                *int64
	From, To             time.Time
}

type feeView struct {
	Back          string
	Fee           feeRow
	Building      buildingRow
	Methods       []string
	BuildingRules []ruleRow // the building's rules, newest first
	RoomRules     []ruleRow // rooms' own rules, by room, newest first
	Form          form      // new price
	EndForm       form      // the end form of rule EndRule, after a refusal
	EndRule       string
	Alert         string
}

type appliedRow struct {
	billing.Applied
	Methods []string
}

// loadFees lists a building's fees with the building's rule in month.
func loadFees(r *http.Request, tx pgx.Tx, buildingID string, month time.Time) ([]feeRow, error) {
	rows, _ := tx.Query(r.Context(), `
		SELECT f.id::text, f.name, f.kind, coalesce(c.method, ''), c.price
		FROM fees f LEFT JOIN charge_rules c ON c.fee_id = f.id AND c.room_id IS NULL AND daterange(c.valid_from, c.valid_to) @> $2::date
		WHERE f.building_id = $1
		ORDER BY array_position(ARRAY['electricity', 'water', 'other'], f.kind), f.name`, buildingID, month.Format(time.DateOnly))
	return pgx.CollectRows(rows, pgx.RowToStructByPos[feeRow])
}

// addFee is POST /buildings/{id}/fees: the fee and its first rule, together or not at all.
func (a *app) addFee(w http.ResponseWriter, r *http.Request, s session) {
	id := r.PathValue("id")
	a.save(w, r, s, func(tx pgx.Tx) (string, error) {
		if err := buildingExists(r, tx, id); err != nil {
			return "", err
		}
		name, err := nameField(r, "fee.error_name")
		if err != nil {
			return "", err
		}
		kind := r.PostFormValue("kind")
		if methodsFor[kind] == nil {
			return "", &refusal{Status: http.StatusUnprocessableEntity, Field: "kind", Key: "fee.error_kind"}
		}
		n, err := ruleFields(r)
		if err != nil {
			return "", err
		}
		err = tx.QueryRow(r.Context(), `INSERT INTO fees (landlord_id, building_id, name, kind) VALUES ($1, $2, $3, $4) RETURNING id::text`,
			s.landlordID, id, name, kind).Scan(&n.FeeID)
		var pe *pgconn.PgError
		switch {
		case errors.As(err, &pe) && pe.Code == "23505" && strings.HasPrefix(pe.ConstraintName, "fees_one_"):
			return "", &refusal{Status: http.StatusUnprocessableEntity, Field: "kind", Key: "fee.error_kind_taken"}
		case err != nil:
			return "", nameTaken(err, "fee.error_name_taken")
		}
		if _, err := billing.AddRule(r.Context(), tx, n); err != nil {
			return "", ruleError(err, "from")
		}
		return "/fees/" + n.FeeID, nil
	}, a.showBuilding)
}

// fee is GET /fees/{id}: the fee's price history.
func (a *app) fee(w http.ResponseWriter, r *http.Request, s session) {
	a.showFee(w, r, s, form{}, http.StatusOK)
}

func (a *app) showFee(w http.ResponseWriter, r *http.Request, s session, f form, status int) {
	feeID, ruleID := r.PathValue("id"), ""
	if strings.HasPrefix(r.URL.Path, "/rules/") {
		ruleID = feeID
	}
	a.view(w, r, s, status, "fee.html", func(tx pgx.Tx) (any, error) {
		if ruleID != "" { // a refused end or delete of a rule shows its fee's page
			if err := tx.QueryRow(r.Context(), `SELECT fee_id::text FROM charge_rules WHERE id = $1`, ruleID).Scan(&feeID); err != nil {
				return nil, noRows(err)
			}
		}
		v := feeView{Back: "/fees/" + feeID, Form: f}
		if err := tx.QueryRow(r.Context(), `SELECT f.id::text, f.name, f.kind, b.id::text, b.name FROM fees f JOIN buildings b ON b.id = f.building_id
			WHERE f.id = $1`, feeID).Scan(&v.Fee.ID, &v.Fee.Name, &v.Fee.Kind, &v.Building.ID, &v.Building.Name); err != nil {
			return nil, noRows(err)
		}
		v.Methods = methodsFor[v.Fee.Kind]
		rows, _ := tx.Query(r.Context(), `
			SELECT c.id::text, coalesce(c.room_id::text, ''), coalesce(m.name, ''), m.archived_at IS NOT NULL, c.method, c.price,
			       c.valid_from, coalesce(c.valid_to, '0001-01-01')
			FROM charge_rules c LEFT JOIN rooms m ON m.id = c.room_id
			WHERE c.fee_id = $1 ORDER BY c.room_id IS NOT NULL, m.name, c.valid_from DESC`, feeID)
		all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[ruleRow])
		if err != nil {
			return nil, err
		}
		for _, x := range all {
			x.From = billing.Date(x.From.Year(), x.From.Month(), 1)
			if x.To.Year() == 1 {
				x.To = time.Time{}
			} else {
				x.To = billing.Date(x.To.Year(), x.To.Month(), 1)
			}
			if x.RoomID == "" {
				v.BuildingRules = append(v.BuildingRules, x)
			} else {
				v.RoomRules = append(v.RoomRules, x)
			}
		}
		switch {
		case f.Key != "" && f.Field == "":
			v.Alert, v.Form = f.Key, form{}
		case ruleID != "":
			v.EndForm, v.EndRule, v.Form = f, ruleID, form{}
		}
		if v.Form.Values == nil && len(v.BuildingRules) > 0 { // a new price keeps the latest method unless she picks another
			v.Form.Values = url.Values{"method": {v.BuildingRules[0].Method}}
		}
		return v, nil
	})
}

// addBuildingRule is POST /fees/{id}/rules: a new building price from a month.
func (a *app) addBuildingRule(w http.ResponseWriter, r *http.Request, s session) {
	id := r.PathValue("id")
	a.save(w, r, s, func(tx pgx.Tx) (string, error) {
		var x int
		if err := tx.QueryRow(r.Context(), `SELECT 1 FROM fees WHERE id = $1`, id).Scan(&x); err != nil {
			return "", noRows(err)
		}
		n, err := ruleFields(r)
		if err != nil {
			return "", err
		}
		n.FeeID = id
		if _, err := billing.AddRule(r.Context(), tx, n); err != nil {
			return "", ruleError(err, "from")
		}
		return "/fees/" + id, nil
	}, a.showFee)
}

// addRoomRule is POST /rooms/{id}/fees/{fee}/rules: the room's own rule for a fee of its building.
func (a *app) addRoomRule(w http.ResponseWriter, r *http.Request, s session) {
	roomID, feeID := r.PathValue("id"), r.PathValue("fee")
	a.save(w, r, s, func(tx pgx.Tx) (string, error) {
		room, err := openRoom(r, tx, roomID)
		if err != nil {
			return "", err
		}
		var x int
		if err := tx.QueryRow(r.Context(), `SELECT 1 FROM fees WHERE id = $1 AND building_id = $2`, feeID, room.BuildingID).Scan(&x); err != nil {
			return "", noRows(err) // another landlord's fee, or one of another building
		}
		n, err := ruleFields(r)
		if err != nil {
			return "", err
		}
		n.FeeID, n.RoomID = feeID, roomID
		if _, err := billing.AddRule(r.Context(), tx, n); err != nil {
			return "", ruleError(err, "from")
		}
		return "/rooms/" + roomID + "?month=" + n.From.Format("2006-01"), nil
	}, a.showRoom)
}

// ruleOwner is where a rule's page is: its room's page for a room rule, else its fee's.
func ruleOwner(r *http.Request, tx pgx.Tx, id string) (string, error) {
	var fee, room string
	if err := tx.QueryRow(r.Context(), `SELECT fee_id::text, coalesce(room_id::text, '') FROM charge_rules WHERE id = $1`, id).Scan(&fee, &room); err != nil {
		return "", noRows(err)
	}
	if room != "" { // an archived room's rules are history: no end, no delete (SPEC-03 §3 → 409)
		_, err := openRoom(r, tx, room)
		return "/rooms/" + room, err
	}
	return "/fees/" + fee, nil
}

// endRule is POST /rules/{id}/end.
func (a *app) endRule(w http.ResponseWriter, r *http.Request, s session) {
	id := r.PathValue("id")
	a.save(w, r, s, func(tx pgx.Tx) (string, error) {
		to, err := ruleOwner(r, tx, id)
		if err != nil {
			return "", err
		}
		end, ok := parseMonth(r.PostFormValue("to"))
		if !ok {
			return "", &refusal{Status: http.StatusUnprocessableEntity, Field: "to", Key: "rule.error_month"}
		}
		return to, ruleError(billing.EndRule(r.Context(), tx, id, end), "to")
	}, a.showFee)
}

// deleteRule is POST /rules/{id}/delete: a price typed by mistake, while nothing refers to it (FR-11).
func (a *app) deleteRule(w http.ResponseWriter, r *http.Request, s session) {
	id := r.PathValue("id")
	a.save(w, r, s, func(tx pgx.Tx) (string, error) {
		to, err := ruleOwner(r, tx, id)
		if err != nil {
			return "", err
		}
		_, err = tx.Exec(r.Context(), `DELETE FROM charge_rules WHERE id = $1`, id)
		if db.ErrCode(err) == "23503" {
			return "", &refusal{Status: http.StatusConflict, Key: "rule.error_in_use"}
		}
		return to, err
	}, a.showFee)
}

// deleteFee is POST /fees/{id}/delete: only with no rules left (FR-11).
func (a *app) deleteFee(w http.ResponseWriter, r *http.Request, s session) {
	id := r.PathValue("id")
	a.save(w, r, s, func(tx pgx.Tx) (string, error) {
		var building string
		err := tx.QueryRow(r.Context(), `DELETE FROM fees WHERE id = $1 RETURNING building_id::text`, id).Scan(&building)
		if db.ErrCode(err) == "23503" {
			return "", &refusal{Status: http.StatusConflict, Key: "fee.error_in_use"}
		}
		return "/buildings/" + building, noRows(err)
	}, a.showFee)
}

// ruleFormView is what the shared rule fields need: the form, the methods to offer and a prefix for input ids.
type ruleFormView struct {
	Form    form
	Methods []string
	ID      string
}

// unitKey is the message key of a price's unit: per kWh or m³ by meter, else per room, person or vehicle.
func unitKey(method, kind string) string {
	if method == "metered_flat" {
		if kind == "electricity" {
			return "unit.kwh"
		}
		return "unit.m3"
	}
	return "unit." + method
}

// ruleRowView is one stored rule on the fee page, with its end form when that form was refused.
type ruleRowView struct {
	Rule    ruleRow
	Kind    string
	EndRule string
	EndForm form
}
