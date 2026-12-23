package web

// The landlord's settings (SPEC-03): buildings and rooms (C-03-004). Every route goes through landlord(); the landlord comes from
// the session only, and the database's row policies decide what exists, so another landlord's id reads as not found.

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// maxSettingsBody bounds a settings form; a larger body reads as empty and is refused like a blank form.
const maxSettingsBody = 16 << 10

// errNotFound answers 404: no such row for this landlord.
var errNotFound = errors.New("not found")

// refusal is a change the landlord can fix: the page is shown again with Status, her input and the message Key beside Field.
type refusal struct {
	Status     int
	Field, Key string
}

func (e *refusal) Error() string { return e.Key }

// form is what she typed, shown again after a refusal.
type form struct {
	Values     url.Values
	Field, Key string // the marked input and its message key
}

func (f form) V(name string) string { return f.Values.Get(name) }
func (f form) Bad(name string) bool { return f.Field == name }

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
			for _, name := range []string{"id", "fee"} { // a malformed id is not found, never a database error
				if v := r.PathValue(name); v != "" && !uuidText.MatchString(v) {
					http.NotFound(w, r)
					return
				}
			}
			w.Header().Set("Cache-Control", "no-store")
			r.Body = http.MaxBytesReader(w, r.Body, maxSettingsBody)
			next(w, r, s)
		}
	}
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
		show(w, r, s, form{Values: r.PostForm, Field: ref.Field, Key: ref.Key}, ref.Status)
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
func pgCode(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}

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
	RoomForm form // add a room
	EditForm form // edit the building
	Alert    string
	EditOpen bool
}

type roomView struct {
	Back     string
	Room     roomRow
	Building buildingRow
	Form     form
	Alert    string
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

// buildingFields checks the building form.
func buildingFields(r *http.Request) (name string, address *string, err error) {
	name = strings.TrimSpace(r.PostFormValue("name"))
	if name == "" {
		return "", nil, &refusal{http.StatusUnprocessableEntity, "name", "building.error_name"}
	}
	if v := strings.TrimSpace(r.PostFormValue("address")); v != "" {
		address = &v
	}
	return name, address, nil
}

func nameTaken(err error, key string) error {
	if pgCode(err) == "23505" {
		return &refusal{http.StatusUnprocessableEntity, "name", key}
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
		switch {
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
		case pgCode(err) == "23503":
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
	name = strings.TrimSpace(r.PostFormValue("name"))
	if name == "" {
		return "", nil, false, &refusal{http.StatusUnprocessableEntity, "name", "room.error_name"}
	}
	if v := strings.TrimSpace(r.PostFormValue("list_rent")); v != "" {
		n, ok := parseMoney(v)
		if !ok {
			return "", nil, false, &refusal{http.StatusUnprocessableEntity, "list_rent", "form.error_money"}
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
		v.Form = f
		if f.Field == "" {
			v.Alert = f.Key
		}
		if v.Form.Values == nil || f.Field == "" {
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
		if pgCode(err) == "23503" {
			return "", &refusal{Status: http.StatusConflict, Key: "room.error_in_use"}
		}
		return "/buildings/" + v.BuildingID, err
	}, a.showRoom)
}
