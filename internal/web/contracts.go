package web

// Setup, New contract, the contract page with its change and deposit forms, and the move-out confirmation (SPEC-04 §3,
// C-04-007). Every route goes through landlord(); rental does the work under its locks, and its refusals become a 422 beside the
// field or a 409 with the reason. Tenants' names, phones and ID numbers never reach a URL or the log.

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/cleonvoid/rent-rooms-management/internal/billing"
	"github.com/cleonvoid/rent-rooms-management/internal/bills"
	"github.com/cleonvoid/rent-rooms-management/internal/payments"
	"github.com/cleonvoid/rent-rooms-management/internal/rental"
)

const maxSlots = 5 // tenants on the New contract form: tenant_*_0 to tenant_*_4

// today is today's date in Asia/Ho_Chi_Minh, by the app's clock.
func (a *app) today() time.Time {
	t := a.Now().In(billing.VN)
	return billing.Date(t.Year(), t.Month(), t.Day())
}

// parseDate reads a date as the date picker sends it (YYYY-MM-DD) or as typed (DD/MM/YYYY).
func parseDate(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{time.DateOnly, "02/01/2006"} {
		if t, err := time.Parse(layout, s); err == nil && t.Year() >= 1990 && t.Year() < 2100 {
			return billing.Date(t.Year(), t.Month(), t.Day()), true
		}
	}
	return time.Time{}, false
}

// dateText writes a date as 05/03/2027 in both languages (ux.md §1).
func dateText(t time.Time) string { return t.In(billing.VN).Format("02/01/2006") } // an issue time is a moment, not a date

func bad(field, key string) error {
	return &refusal{Status: http.StatusUnprocessableEntity, Field: field, Key: key}
}

func conflict(key string) error { return &refusal{Status: http.StatusConflict, Key: key} }

// fieldKey is the message beside a field rental refused as invalid.
func fieldKey(field string) string {
	base := strings.TrimRight(field, "_01234")
	switch {
	case strings.HasPrefix(field, "reading_"), base == "vehicles", base == "declared_people":
		return "contract.error_number"
	case base == "rent", base == "deposit", base == "opening_deposit", base == "amount":
		return "form.error_money"
	case base == "tenant_name", base == "full_name":
		return "tenant.error_name"
	case base == "tenant_phone", base == "phone":
		return "tenant.error_phone"
	case base == "tenant_id_number", base == "id_number":
		return "tenant.error_id"
	case base == "tenant_pick":
		return "contract.error_pick"
	case base == "representative":
		return "contract.error_representative"
	case base == "first_period":
		return "rule.error_month"
	case base == "deposit_mode":
		return "setup.error_mode"
	case base == "lease_end":
		return "contract.error_lease_end"
	case base == "category", base == "reason", base == "type":
		return "contract.error_choice"
	}
	return "contract.error_date" // move_in, from, on, moved_out_on
}

// rentalError turns a rental refusal into what she sees. dateField is the form's date input, for refusals about the date.
func rentalError(err error, dateField string) error {
	var re *rental.Error
	if !errors.As(err, &re) {
		return err
	}
	switch re.Reason {
	case rental.NotFound:
		return errNotFound
	case rental.InvalidInput:
		if re.Field == "request_id" {
			return conflict("contract.error_request_reused")
		}
		if re.Field == "from" || re.Field == "on" || re.Field == "moved_out_on" {
			re.Field = dateField
		}
		return bad(re.Field, fieldKey(re.Field))
	case rental.ReadingMissing:
		return bad("reading_"+re.Field, "contract.error_reading")
	case rental.Overlap:
		if re.Day.IsZero() {
			return bad("move_in", "contract.error_overlap_now")
		}
		return &refusal{Status: http.StatusUnprocessableEntity, Field: "move_in", Key: "contract.error_overlap", Arg: dateText(re.Day)}
	case rental.DateOutside:
		return bad(dateField, "contract.error_date_outside")
	case rental.ChangesAfter:
		return bad(dateField, "contract.error_changes_after")
	case rental.NoRepresentative:
		return bad("next_representative", "contract.error_next_representative")
	case rental.OccupantExists:
		field := re.Field
		if field == "" {
			field = "tenant_name"
		}
		return bad(field, "contract.error_occupant_exists")
	}
	return conflict("contract.error_" + string(re.Reason))
}

// ---- setup ----

type setupView struct {
	Back  string
	Form  form
	Fixed bool
	First time.Time // the stored first period, shown when fixed
}

// setup is GET /setup.
func (a *app) setup(w http.ResponseWriter, r *http.Request, s session) {
	a.showSetup(w, r, s, form{}, http.StatusOK)
}

func (a *app) showSetup(w http.ResponseWriter, r *http.Request, s session, f form, status int) {
	a.view(w, r, s, status, "setup.html", func(tx pgx.Tx) (any, error) {
		v := setupView{Back: "/setup", Form: f}
		if err := tx.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM contracts)`).Scan(&v.Fixed); err != nil {
			return nil, err
		}
		if v.Fixed { // show what is stored, never the refused attempt
			key := f.Key
			if f.Field != "" {
				key = "contract.error_setup_fixed"
			}
			v.Form = form{Key: key}
		}
		if v.Form.Values == nil {
			st, ok, err := rental.LoadSetup(r.Context(), tx)
			if err != nil {
				return nil, err
			}
			v.Form.Values = url.Values{"first_period": {a.monthNow().AddDate(0, 1, 0).Format("2006-01")}, "deposit_mode": {"app"}}
			if ok {
				v.Form.Values = url.Values{"first_period": {st.FirstPeriod.Format("2006-01")}, "deposit_mode": {st.DepositMode}}
				v.First = st.FirstPeriod
			}
		}
		return v, nil
	})
}

// saveSetup is POST /setup.
func (a *app) saveSetup(w http.ResponseWriter, r *http.Request, s session) {
	a.save(w, r, s, func(tx pgx.Tx) (string, error) {
		first, ok := parseMonth(r.PostFormValue("first_period"))
		if !ok {
			return "", bad("first_period", "rule.error_month")
		}
		return "/", rentalError(rental.SaveSetup(r.Context(), tx, rental.Setup{FirstPeriod: first, DepositMode: r.PostFormValue("deposit_mode")}), "first_period")
	}, a.showSetup)
}

// ---- New contract ----

type pickRow struct{ ID, Name string }

type newContractView struct {
	Back       string
	Room       roomRow
	Building   buildingRow
	Form       form
	Alert      string
	NoSetup    bool
	Existing   bool // the move-in is before the first period
	AppMode    bool
	First      time.Time
	Readings   []string
	Picks      []pickRow
	Slots      []int
	Others     []int // slots behind "add a roommate"
	Choices    []string
	Tri        []string
	MoveInSet  bool
	Shape      string // what the form asks for this move-in; a POST for another shape is shown again
	OthersOpen bool   // slots 1 to 4 hold input or a refusal
}

// newContract is GET /rooms/{id}/contracts/new[?move_in=].
func (a *app) newContract(w http.ResponseWriter, r *http.Request, s session) {
	f := form{Values: url.Values{"move_in": {r.URL.Query().Get("move_in")}, "representative": {"0"}, "vehicles": {"0"}}}
	var ok bool
	if err := a.inTx(r.Context(), s.landlordID, s.userID, func(tx pgx.Tx) (err error) {
		_, ok, err = rental.LoadSetup(r.Context(), tx)
		return err
	}); err != nil {
		a.unavailable(w, r, err)
		return
	}
	status := http.StatusOK
	if !ok {
		status = http.StatusConflict // no contract before setup (FR-1); the page says so and links to it
	}
	a.showNewContract(w, r, s, f, status)
}

func (a *app) showNewContract(w http.ResponseWriter, r *http.Request, s session, f form, status int) {
	id := r.PathValue("id")
	a.view(w, r, s, status, "contract_new.html", func(tx pgx.Tx) (any, error) {
		v := newContractView{Back: "/rooms/" + id + "/contracts/new", Form: f, Slots: []int{0}, Others: []int{1, 2, 3, 4},
			Choices: []string{"family", "student", "worker", "other"}, Tri: []string{"", "yes", "no"}}
		var err error
		if v.Room, err = loadRoom(r, tx, id); err != nil {
			return nil, err
		}
		if err := tx.QueryRow(r.Context(), `SELECT id::text, name FROM buildings WHERE id = $1`, v.Room.BuildingID).Scan(&v.Building.ID, &v.Building.Name); err != nil {
			return nil, err
		}
		if f.Field == "" {
			v.Alert = f.Key
		}
		st, ok, err := rental.LoadSetup(r.Context(), tx)
		if err != nil {
			return nil, err
		}
		if !ok {
			v.NoSetup, v.Alert = true, "contract.error_no_setup"
			return v, nil
		}
		v.First, v.AppMode = st.FirstPeriod, st.DepositMode == "app"
		moveIn, set := parseDate(f.V("move_in"))
		v.MoveInSet = set
		if !set {
			moveIn = a.today()
		}
		v.Existing = set && moveIn.Before(st.FirstPeriod) // no date yet: don't ask for an old deposit
		if v.Readings, err = rental.NeededReadings(r.Context(), tx, id, moveIn); err != nil {
			return nil, rentalError(err, "move_in")
		}
		v.Shape = fmt.Sprintf("%t:%s", v.Existing, strings.Join(v.Readings, ","))
		for i := 1; i < maxSlots; i++ {
			n := strconv.Itoa(i)
			for _, name := range []string{"tenant_pick_", "tenant_name_", "tenant_phone_", "tenant_id_number_"} {
				if strings.TrimSpace(f.V(name+n)) != "" || f.Field == name+n {
					v.OthersOpen = true
				}
			}
		}
		rows, _ := tx.Query(r.Context(), `SELECT t.id::text, t.full_name FROM tenants t WHERE NOT EXISTS (
				SELECT 1 FROM contract_occupants o JOIN contracts c ON c.id = o.contract_id
				WHERE o.tenant_id = t.id AND c.cancelled_at IS NULL
				AND daterange(o.valid_from, o.valid_to) @> $1::date AND daterange(c.start_date, c.moved_out_on) @> $1::date)
			ORDER BY t.full_name`, moveIn.Format(time.DateOnly))
		if v.Picks, err = pgx.CollectRows(rows, pgx.RowToStructByPos[pickRow]); err != nil {
			return nil, err
		}
		return v, nil
	})
}

// contractForm reads the New contract form; a value that can't be read is refused beside its field.
func contractForm(r *http.Request, roomID string) (rental.NewContract, []int, error) {
	var slots []int // the form slot of each entry in c.Tenants
	c, err := readContractForm(r, roomID, &slots)
	return c, slots, err
}

func readContractForm(r *http.Request, roomID string, slots *[]int) (rental.NewContract, error) {
	c := rental.NewContract{RequestID: r.PostFormValue("request_id"), RoomID: roomID, Readings: map[string]int64{}}
	var ok bool
	if c.MoveIn, ok = parseDate(r.PostFormValue("move_in")); !ok {
		return c, bad("move_in", "contract.error_date")
	}
	if c.Rent, ok = parseMoney(r.PostFormValue("rent")); !ok {
		return c, bad("rent", "form.error_money")
	}
	var err error
	if c.Vehicles, err = count(r.PostFormValue("vehicles"), "vehicles"); err != nil {
		return c, err
	}
	if v := strings.TrimSpace(r.PostFormValue("deposit")); v != "" {
		if c.Deposit, ok = parseMoney(v); !ok {
			return c, bad("deposit", "form.error_money")
		}
	}
	if v := strings.TrimSpace(r.PostFormValue("opening_deposit")); v != "" {
		n, ok := parseMoney(v)
		if !ok {
			return c, bad("opening_deposit", "form.error_money")
		}
		c.Opening = &n
	}
	for _, kind := range []string{"electricity", "water"} {
		if v := strings.TrimSpace(r.PostFormValue("reading_" + kind)); v != "" {
			n, err := count(v, "reading_"+kind)
			if err != nil {
				return c, err
			}
			c.Readings[kind] = n
		}
	}
	rep := r.PostFormValue("representative")
	for i := range maxSlots {
		n := strconv.Itoa(i)
		o := rental.Occupant{TenantID: r.PostFormValue("tenant_pick_" + n), Representative: rep == n,
			New: rental.NewTenant{FullName: r.PostFormValue("tenant_name_" + n), Phone: r.PostFormValue("tenant_phone_" + n),
				IDNumber: r.PostFormValue("tenant_id_number_" + n)}}
		if o.TenantID == "" && strings.TrimSpace(o.New.FullName+o.New.Phone+o.New.IDNumber) == "" {
			continue // an empty slot
		}
		if o.TenantID != "" && !uuidText.MatchString(o.TenantID) {
			return c, bad("tenant_pick_"+n, "contract.error_pick")
		}
		c.Tenants = append(c.Tenants, o)
		*slots = append(*slots, i)
	}
	if c.Facts, err = factsForm(r); err != nil {
		return c, err
	}
	return c, nil
}

// count reads a whole number ≥ 0; blank is 0.
func count(s, field string) (int64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 || n > 100_000_000 {
		return 0, bad(field, "contract.error_number")
	}
	return n, nil
}

func tri(s, field string) (*bool, error) {
	switch s {
	case "":
		return nil, nil
	case "yes", "no":
		v := s == "yes"
		return &v, nil
	}
	return nil, bad(field, "contract.error_choice")
}

// factsForm reads the EVN facts; blank is "not known yet" (Q-29).
func factsForm(r *http.Request) (rental.Facts, error) {
	f := rental.Facts{Category: billing.Category(r.PostFormValue("category"))}
	var err error
	if f.FullyDeclared, err = tri(r.PostFormValue("fully_declared"), "fully_declared"); err != nil {
		return f, err
	}
	if f.DirectSupplier, err = tri(r.PostFormValue("direct_supplier"), "direct_supplier"); err != nil {
		return f, err
	}
	if v := strings.TrimSpace(r.PostFormValue("declared_people")); v != "" {
		n, err := count(v, "declared_people")
		if err != nil {
			return f, err
		}
		f.DeclaredPeople = &n
	}
	if v := strings.TrimSpace(r.PostFormValue("lease_end")); v != "" {
		var ok bool
		if f.LeaseEnd, ok = parseDate(v); !ok {
			return f, bad("lease_end", "contract.error_lease_end")
		}
	}
	return f, nil
}

// createContract is POST /rooms/{id}/contracts.
func (a *app) createContract(w http.ResponseWriter, r *http.Request, s session) {
	id := r.PathValue("id")
	a.save(w, r, s, func(tx pgx.Tx) (string, error) {
		if _, err := loadRoom(r, tx, id); err != nil { // another landlord's room is not found before anything else
			return "", err
		}
		c, slots, err := contractForm(r, id)
		if err != nil {
			return "", err
		}
		// The form's fields depend on the move-in (old deposit, which readings); a date changed after it was shown is shown again.
		if shown, ok := r.PostForm["shown_for"]; ok && !c.MoveIn.IsZero() {
			now, err := a.formShape(r, tx, id, c.MoveIn)
			if err != nil {
				return "", rentalError(err, "move_in")
			}
			if now != "" && now != shown[0] {
				return "", bad("move_in", "contract.error_move_in_changed")
			}
		}
		cid, err := rental.CreateContract(r.Context(), tx, a.IDKey, c)
		var re *rental.Error
		if errors.As(err, &re) {
			if m := slotField.FindStringSubmatch(re.Field); m != nil {
				if i, _ := strconv.Atoi(m[2]); i < len(slots) {
					re.Field = m[1] + "_" + strconv.Itoa(slots[i])
				}
			}
		}
		return "/contracts/" + cid, rentalError(err, "move_in")
	}, a.showNewContract)
}

var slotField = regexp.MustCompile(`^(tenant_[a-z_]+?)_([0-9])$`)

// formShape names what the New contract form asks for a move-in: existing or not, and which readings. "" without setup.
func (a *app) formShape(r *http.Request, tx pgx.Tx, roomID string, moveIn time.Time) (string, error) {
	st, ok, err := rental.LoadSetup(r.Context(), tx)
	if err != nil || !ok {
		return "", err
	}
	kinds, err := rental.NeededReadings(r.Context(), tx, roomID, moveIn)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%t:%s", moveIn.Before(st.FirstPeriod), strings.Join(kinds, ",")), nil
}

// ---- the contract page ----

type datedRow struct {
	ID       string
	From, To time.Time
	Value    int64
}

// inForce is the value of the row covering day, or 0.
func inForce(rows []datedRow, day time.Time) int64 {
	for _, x := range rows {
		if !x.From.After(day) && (x.To.IsZero() || x.To.After(day)) {
			return x.Value
		}
	}
	return 0
}

type factsRow struct {
	From, To                      time.Time
	Category                      string
	FullyDeclared, DirectSupplier *bool
	DeclaredPeople                *int64
	LeaseEnd                      time.Time
}

type occupantRow struct {
	ID, TenantID, Name string
	MaskedID           string // "" when none is stored
	Unreadable         bool   // stored but can't be opened with this ID_KEY
	Rep                bool
	From, To           time.Time
}

type entryRow struct {
	ID, Type   string
	Amount     int64
	On         time.Time
	ReversedOn time.Time // zero while not reversed
}

// readingRow is a start reading with its month (SPEC-05 FR-14): a restart is its own line.
type readingRow struct {
	Kind   string
	Value  int64
	Period time.Time
}

const startReadings = `SELECT m.kind, r.value, r.period FROM readings r JOIN meters m ON m.id = r.meter_id
	WHERE r.contract_id = $1 AND r.type = 'start' ORDER BY m.kind, r.period`

type contractView struct {
	Back                 string
	ID                   string
	Room                 roomRow
	Building             buildingRow
	Title                string // the representative's name
	Start                time.Time
	Existing             bool
	Dep                  rental.DepositState
	Closed               bool // settled on paper or cancelled
	Deletable            bool
	Bills                []billPay // newest first (SPEC-06 FR-23), with each live bill's payment status (SPEC-07 FR-19)
	Acct                 payments.Account
	Pays                 []payRow
	Offer                int64 // the apply form's amount; 0 hides the form (FR-9)
	Rents, Vehicles      []datedRow
	Rent, VehicleCount   int64 // in force today, or on the first or last day when today is outside the contract
	Facts                []factsRow
	Occupants            []occupantRow
	Present              []occupantRow // open rows, for the change forms
	Entries              []entryRow
	Readings             []readingRow
	Picks                []pickRow
	Form                 form
	FormName             string
	Alert, AlertArg      string
	Choices, Tri, Reason []string
	Today                time.Time // changes starting after it can be withdrawn
	OccupantsNext        time.Time // the last day an occupant change is scheduled after today, or zero
}

// F is the refused form named name, or an empty one.
func (v contractView) F(name string) form {
	if v.FormName == name {
		return v.Form
	}
	return form{}
}

// contract is GET /contracts/{id}.
func (a *app) contract(w http.ResponseWriter, r *http.Request, s session) {
	a.showContract(w, r, s, form{}, http.StatusOK)
}

// formName is which form on the contract page a POST came from: the path after /contracts/{id}/.
func formName(r *http.Request) string {
	rest := strings.TrimPrefix(r.URL.Path, "/contracts/"+r.PathValue("id"))
	rest = strings.Trim(rest, "/")
	switch {
	case strings.HasPrefix(rest, "occupants/") && strings.HasSuffix(rest, "/end"):
		return "end-" + r.PathValue("oid")
	case rest == "deposits/apply":
		return "apply"
	case strings.HasPrefix(rest, "deposits/"):
		return "reverse-" + r.PathValue("eid")
	}
	return rest
}

// inlineForm reports whether the contract page shows the form named name with its own message.
func inlineForm(name string) bool {
	switch name {
	case "occupants", "representative", "rent", "vehicles", "evn", "deposits", "cancel", "apply":
		return true
	}
	return strings.HasPrefix(name, "end-") || strings.HasPrefix(name, "reverse-")
}

// formShown mirrors contract.html: whether the inline form named FormName is rendered.
func (v contractView) formShown() bool {
	if v.Closed {
		return false // every inline form sits behind "not .Closed"
	}
	switch {
	case v.FormName == "apply":
		return v.Offer > 0
	case strings.HasPrefix(v.FormName, "reverse-"):
		for _, e := range v.Entries {
			if "reverse-"+e.ID == v.FormName {
				return e.ReversedOn.IsZero() && e.Type != "reversal"
			}
		}
		return false
	}
	return true
}

func (a *app) showContract(w http.ResponseWriter, r *http.Request, s session, f form, status int) {
	id := r.PathValue("id")
	a.view(w, r, s, status, "contract.html", func(tx pgx.Tx) (any, error) {
		v := contractView{Back: "/contracts/" + id, ID: id, Choices: []string{"family", "student", "worker", "other"},
			Tri: []string{"", "yes", "no"}, Reason: []string{rental.CancelMistake, rental.CancelWrongRoom, rental.CancelDuplicate}}
		if r.Method == http.MethodPost {
			// A refused form stays open with what she typed and its message; a button without a form gets the message on top.
			v.Form, v.FormName = f, formName(r)
			if f.Field == "" && !inlineForm(v.FormName) {
				v.Alert, v.AlertArg = f.Key, f.Arg
			}
		}
		var roomID string
		if err := tx.QueryRow(r.Context(), `SELECT room_id::text, start_date, existing FROM contracts WHERE id = $1`, id).
			Scan(&roomID, &v.Start, &v.Existing); err != nil {
			return nil, noRows(err)
		}
		v.Start = billing.Date(v.Start.Year(), v.Start.Month(), v.Start.Day())
		var err error
		if v.Room, err = loadRoom(r, tx, roomID); err != nil {
			return nil, err
		}
		if err := tx.QueryRow(r.Context(), `SELECT id::text, name FROM buildings WHERE id = $1`, v.Room.BuildingID).Scan(&v.Building.ID, &v.Building.Name); err != nil {
			return nil, err
		}
		if v.Dep, err = rental.LoadDeposit(r.Context(), tx, id); err != nil {
			return nil, err
		}
		v.Closed = v.Dep.Cancelled || v.Dep.Settlement != ""
		if v.Rents, err = loadDated(r, tx, `SELECT id::text, valid_from, valid_to, rent FROM contract_rents WHERE contract_id = $1 ORDER BY valid_from DESC`, id); err != nil {
			return nil, err
		}
		if v.Vehicles, err = loadDated(r, tx, `SELECT id::text, valid_from, valid_to, count FROM contract_vehicles WHERE contract_id = $1 ORDER BY valid_from DESC`, id); err != nil {
			return nil, err
		}
		rows, _ := tx.Query(r.Context(), `SELECT valid_from, valid_to, coalesce(category, ''), fully_declared, direct_supplier, declared_people, lease_end
			FROM contract_evn_facts WHERE contract_id = $1 ORDER BY valid_from DESC`, id)
		if v.Facts, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (factsRow, error) {
			var x factsRow
			var to, end *time.Time
			err := row.Scan(&x.From, &to, &x.Category, &x.FullyDeclared, &x.DirectSupplier, &x.DeclaredPeople, &end)
			x.From, x.To, x.LeaseEnd = day(x.From), dayOpen(to), dayOpen(end)
			return x, err
		}); err != nil {
			return nil, err
		}
		rows, _ = tx.Query(r.Context(), `SELECT o.id::text, o.tenant_id::text, t.full_name, t.id_number, o.representative, o.valid_from, o.valid_to
			FROM contract_occupants o JOIN tenants t ON t.id = o.tenant_id WHERE o.contract_id = $1
			ORDER BY o.valid_to IS NOT NULL, o.representative DESC, o.valid_from, t.full_name`, id)
		if v.Occupants, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (occupantRow, error) {
			var x occupantRow
			var to *time.Time
			var sealed []byte
			if err := row.Scan(&x.ID, &x.TenantID, &x.Name, &sealed, &x.Rep, &x.From, &to); err != nil {
				return x, err
			}
			x.From, x.To = day(x.From), dayOpen(to)
			if sealed != nil {
				plain, err := a.IDKey.Open(s.landlordID, x.TenantID, sealed)
				x.MaskedID, x.Unreadable = rental.Mask(plain), err != nil
			}
			return x, nil
		}); err != nil {
			return nil, err
		}
		for _, o := range v.Occupants {
			if o.To.IsZero() {
				v.Present = append(v.Present, o)
			}
		}
		rows, _ = tx.Query(r.Context(), `SELECT e.id::text, e.type, e.amount, e.entry_date, x.entry_date FROM deposit_entries e
			LEFT JOIN deposit_entries x ON x.reverses_id = e.id WHERE e.contract_id = $1 ORDER BY e.id`, id)
		if v.Entries, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (entryRow, error) {
			var x entryRow
			var rev *time.Time
			err := row.Scan(&x.ID, &x.Type, &x.Amount, &x.On, &rev)
			x.On, x.ReversedOn = day(x.On), dayOpen(rev)
			return x, err
		}); err != nil {
			return nil, err
		}
		rows, _ = tx.Query(r.Context(), startReadings, id)
		if v.Readings, err = pgx.CollectRows(rows, pgx.RowToStructByPos[readingRow]); err != nil {
			return nil, err
		}
		list, err := bills.ForContract(r.Context(), tx, id)
		if err != nil {
			return nil, err
		}
		if v.Acct, err = payments.Load(r.Context(), tx, id); err != nil {
			return nil, paymentsError(err)
		}
		live := map[string]payments.BillStatus{}
		for _, b := range v.Acct.Bills {
			live[b.BillID] = b
		}
		for _, b := range list {
			x := billPay{ID: b.ID, Period: b.Period.From, Total: b.Total, IssuedAt: b.IssuedAt, Voided: !b.VoidedAt.IsZero()}
			if st, ok := live[b.ID]; ok {
				x.Pay = &st
			}
			v.Bills = append(v.Bills, x)
		}
		pays, err := payments.List(r.Context(), tx, id)
		if err != nil {
			return nil, err
		}
		v.Pays = payRows(pays)
		if !v.Closed {
			if v.Offer, err = payments.Offer(r.Context(), tx, id); err != nil {
				return nil, err
			}
		}
		if v.Deletable, err = rental.Deletable(r.Context(), tx, id); err != nil {
			return nil, err
		}
		// A refusal whose inline form is no longer on the page (closed, nothing to apply, entry reversed) goes on top.
		if v.Form.Key != "" && v.Alert == "" && inlineForm(v.FormName) && !v.formShown() {
			v.Alert, v.AlertArg = v.Form.Key, v.Form.Arg
		}
		on := a.today()
		if on.Before(v.Start) {
			on = v.Start
		}
		if !v.Dep.SettledOn.IsZero() {
			if last := v.Dep.SettledOn.AddDate(0, 0, -1); on.After(last) {
				on = last
			}
			// A settled contract's open rows ended at the move-out.
			for i := range v.Rents {
				v.Rents[i].To = cmp.Or(v.Rents[i].To, v.Dep.SettledOn)
			}
			for i := range v.Vehicles {
				v.Vehicles[i].To = cmp.Or(v.Vehicles[i].To, v.Dep.SettledOn)
			}
			for i := range v.Facts {
				v.Facts[i].To = cmp.Or(v.Facts[i].To, v.Dep.SettledOn)
			}
			for i := range v.Occupants {
				v.Occupants[i].To = cmp.Or(v.Occupants[i].To, v.Dep.SettledOn)
			}
		}
		v.Rent, v.VehicleCount = inForce(v.Rents, on), inForce(v.Vehicles, on)
		v.Today = a.today()
		for _, o := range v.Occupants {
			for _, d := range []time.Time{o.From, o.To} {
				if d.After(v.Today) && d.After(v.Start) && d.After(v.OccupantsNext) {
					v.OccupantsNext = d
				}
			}
		}
		for _, o := range v.Occupants {
			if o.Rep && !o.From.After(on) && (o.To.IsZero() || o.To.After(on)) {
				v.Title = o.Name
			}
		}
		if !v.Closed {
			pickOn := a.today() // her tenants free on the joining date she typed, else today
			if d, ok := parseDate(f.V("from")); ok && v.FormName == "occupants" {
				pickOn = d
			}
			rows, _ = tx.Query(r.Context(), `SELECT t.id::text, t.full_name FROM tenants t WHERE NOT EXISTS (
				SELECT 1 FROM contract_occupants o JOIN contracts c ON c.id = o.contract_id
				WHERE o.tenant_id = t.id AND c.cancelled_at IS NULL
				AND daterange(o.valid_from, o.valid_to) @> $1::date AND daterange(c.start_date, c.moved_out_on) @> $1::date)
				ORDER BY t.full_name`, pickOn.Format(time.DateOnly))
			if v.Picks, err = pgx.CollectRows(rows, pgx.RowToStructByPos[pickRow]); err != nil {
				return nil, err
			}
		}
		return v, nil
	})
}

// ptrSlice is p as a slice of zero or one value.
func ptrSlice[T any](p *T) []T {
	if p == nil {
		return nil
	}
	return []T{*p}
}

func day(t time.Time) time.Time { return billing.Date(t.Year(), t.Month(), t.Day()) }

func dayOpen(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return day(*t)
}

func loadDated(r *http.Request, tx pgx.Tx, sql, id string) ([]datedRow, error) {
	rows, _ := tx.Query(r.Context(), sql, id)
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (datedRow, error) {
		var x datedRow
		var to *time.Time
		err := row.Scan(&x.ID, &x.From, &to, &x.Value)
		x.From, x.To = day(x.From), dayOpen(to)
		return x, err
	})
}

// contractChange runs one contract change and returns to the contract page; a refusal shows the page with that form open.
func (a *app) contractChange(fn func(r *http.Request, tx pgx.Tx, id string) error) func(http.ResponseWriter, *http.Request, session) {
	return func(w http.ResponseWriter, r *http.Request, s session) {
		id := r.PathValue("id")
		a.save(w, r, s, func(tx pgx.Tx) (string, error) {
			return "/contracts/" + id, fn(r, tx, id)
		}, a.showContract)
	}
}

func formDate(r *http.Request, field string) (time.Time, error) {
	d, ok := parseDate(r.PostFormValue(field))
	if !ok {
		return d, bad(field, "contract.error_date")
	}
	return d, nil
}

// changeRent is POST /contracts/{id}/rent: from is a month, or a date that must be a day 1.
func changeRent(r *http.Request, tx pgx.Tx, id string) error {
	from, ok := parseMonth(r.PostFormValue("from"))
	if !ok {
		if from, ok = parseDate(r.PostFormValue("from")); !ok {
			return bad("from", "contract.error_month")
		}
	}
	rent, ok := parseMoney(r.PostFormValue("rent"))
	if !ok {
		return bad("rent", "form.error_money")
	}
	err := rental.ChangeRent(r.Context(), tx, id, from, rent)
	var re *rental.Error
	if errors.As(err, &re) && re.Reason == rental.InvalidInput && re.Field == "from" {
		return bad("from", "contract.error_rent_day1")
	}
	return rentalError(err, "from")
}

// withdrawView is the "withdraw this change" button (template "withdraw").
type withdrawView struct {
	ID, Kind string
	On       time.Time
	Label    string // a message with the day as %s
}

// withdraw is POST /contracts/{id}/withdraw: kind and on name the scheduled change to remove.
func (a *app) withdraw(r *http.Request, tx pgx.Tx, id string) error {
	on, ok := parseDate(r.PostFormValue("on"))
	if !ok {
		return conflict("contract.error_nothing_scheduled")
	}
	return rentalError(rental.Withdraw(r.Context(), tx, id, r.PostFormValue("kind"), on, a.today()), "on")
}

func changeVehicles(r *http.Request, tx pgx.Tx, id string) error {
	from, err := formDate(r, "from")
	if err != nil {
		return err
	}
	n, err := count(r.PostFormValue("vehicles"), "vehicles")
	if err != nil {
		return err
	}
	return rentalError(rental.ChangeVehicles(r.Context(), tx, id, from, n), "from")
}

func changeFacts(r *http.Request, tx pgx.Tx, id string) error {
	from, err := formDate(r, "from")
	if err != nil {
		return err
	}
	f, err := factsForm(r)
	if err != nil {
		return err
	}
	return rentalError(rental.ChangeFacts(r.Context(), tx, id, from, f), "from")
}

func (a *app) addOccupant(r *http.Request, tx pgx.Tx, id string) error {
	from, err := formDate(r, "from")
	if err != nil {
		return err
	}
	o := rental.Occupant{TenantID: r.PostFormValue("tenant_pick"), New: rental.NewTenant{FullName: r.PostFormValue("tenant_name"),
		Phone: r.PostFormValue("tenant_phone"), IDNumber: r.PostFormValue("tenant_id_number")}}
	if o.TenantID != "" && !uuidText.MatchString(o.TenantID) {
		return bad("tenant_pick", "contract.error_pick")
	}
	rid := r.PostFormValue("request_id")
	if rid != "" && !uuidText.MatchString(rid) {
		return conflict("contract.error_request_reused")
	}
	_, err = rental.AddOccupant(r.Context(), tx, a.IDKey, rid, id, from, o)
	return rentalError(err, "from")
}

func endOccupant(r *http.Request, tx pgx.Tx, id string) error {
	on, err := formDate(r, "on")
	if err != nil {
		return err
	}
	next := r.PostFormValue("next_representative")
	if next != "" && !uuidText.MatchString(next) {
		return bad("next_representative", "contract.error_next_representative")
	}
	return rentalError(rental.EndOccupant(r.Context(), tx, id, r.PathValue("oid"), on, next), "on")
}

func changeRepresentative(r *http.Request, tx pgx.Tx, id string) error {
	from, err := formDate(r, "from")
	if err != nil {
		return err
	}
	tenant := r.PostFormValue("tenant")
	if !uuidText.MatchString(tenant) {
		return bad("tenant", "contract.error_pick")
	}
	err = rental.ChangeRepresentative(r.Context(), tx, id, tenant, from)
	var re *rental.Error
	if errors.As(err, &re) && re.Reason == rental.NotFound {
		// Her own tenant who isn't in this contract: refused beside the field. Another landlord's (invisible here): 404 (AC-13).
		var x int
		if tx.QueryRow(r.Context(), `SELECT 1 FROM tenants WHERE id = $1`, tenant).Scan(&x) == nil {
			return bad("tenant", "contract.error_pick")
		}
	}
	return rentalError(err, "from")
}

func addDeposit(r *http.Request, tx pgx.Tx, id string) error {
	typ := r.PostFormValue("type")
	if typ != "opening" && typ != "received" {
		return bad("type", "contract.error_choice")
	}
	amount, ok := parseMoney(r.PostFormValue("amount"))
	if !ok || amount == 0 {
		return bad("amount", "deposit.error_amount")
	}
	on, err := formDate(r, "on")
	if err != nil {
		return err
	}
	_, err = rental.AddDeposit(r.Context(), tx, rental.NewDeposit{RequestID: r.PostFormValue("request_id"), ContractID: id, Type: typ,
		Amount: amount, On: on})
	return rentalError(err, "on")
}

// reverseDeposit reverses a deposit entry; one used for a bill goes back with its payment (SPEC-07 FR-10).
func (a *app) reverseDeposit(r *http.Request, tx pgx.Tx, id string) error {
	var typ string
	if err := tx.QueryRow(r.Context(), `SELECT type FROM deposit_entries WHERE id = $1 AND contract_id = $2`, r.PathValue("eid"), id).Scan(&typ); err != nil {
		return noRows(err)
	}
	if typ == "applied" {
		_, err := payments.ReverseApplication(r.Context(), tx, r.PostFormValue("request_id"), id, r.PathValue("eid"), a.today())
		return paymentsError(err)
	}
	on, err := formDate(r, "on")
	if err != nil {
		return err
	}
	_, err = rental.ReverseDeposit(r.Context(), tx, r.PostFormValue("request_id"), id, r.PathValue("eid"), on)
	return rentalError(err, "on")
}

func confirmZero(r *http.Request, tx pgx.Tx, id string) error {
	return rentalError(rental.ConfirmZeroOpening(r.Context(), tx, id), "")
}

func undoSettlement(r *http.Request, tx pgx.Tx, id string) error {
	return rentalError(rental.UndoSettlement(r.Context(), tx, r.PostFormValue("request_id"), id, r.PathValue("sid")), "")
}

func cancelContract(r *http.Request, tx pgx.Tx, id string) error {
	return rentalError(rental.CancelContract(r.Context(), tx, id, r.PostFormValue("reason")), "")
}

// deleteContract is POST /contracts/{id}/delete: back to the room, which may now be free.
func (a *app) deleteContract(w http.ResponseWriter, r *http.Request, s session) {
	id := r.PathValue("id")
	a.save(w, r, s, func(tx pgx.Tx) (string, error) {
		var room string
		if err := tx.QueryRow(r.Context(), `SELECT room_id::text FROM contracts WHERE id = $1`, id).Scan(&room); err != nil {
			return "", noRows(err)
		}
		return "/rooms/" + room, rentalError(rental.DeleteContract(r.Context(), tx, id), "")
	}, a.showContract)
}

// ---- move-out ----

type moveOutView struct {
	Back     string
	ID       string
	Room     roomRow
	Dep      rental.DepositState
	Form     form
	Alert    string
	Closed   bool
	Existing bool
	Bills    []billView // live bills with their adjustments (SPEC-06 FR-22)
	Acct     payments.Account
	Seen     string // the bills, the balance and the newest payment, for the stale-page guard
}

// moveOutSeen is the move-out guard: the live bills (SPEC-06 FR-22), plus the balance and the newest payment, so a payment,
// reversal or application since the page was shown makes it stale too (SPEC-07 FR-15).
func moveOutSeen(r *http.Request, tx pgx.Tx, id string) ([]billView, payments.Account, string, error) {
	live, err := liveBills(r, tx, id)
	if err != nil {
		return nil, payments.Account{}, "", err
	}
	acct, err := payments.Load(r.Context(), tx, id)
	if err != nil {
		return nil, acct, "", paymentsError(err)
	}
	if len(live) == 0 && acct.LastPaymentID == "" { // nothing to go stale: empty, as before payments existed
		return live, acct, "", nil
	}
	return live, acct, seenBills(live) + ";" + strconv.FormatInt(acct.Balance, 10) + ";" + acct.LastPaymentID, nil
}

// moveOut is GET /contracts/{id}/move-out.
func (a *app) moveOut(w http.ResponseWriter, r *http.Request, s session) {
	a.showMoveOut(w, r, s, form{}, http.StatusOK)
}

func (a *app) showMoveOut(w http.ResponseWriter, r *http.Request, s session, f form, status int) {
	id := r.PathValue("id")
	a.view(w, r, s, status, "move_out.html", func(tx pgx.Tx) (any, error) {
		v := moveOutView{Back: "/contracts/" + id + "/move-out", ID: id, Form: f}
		if f.Field == "" {
			v.Alert = f.Key
		}
		var roomID string
		if err := tx.QueryRow(r.Context(), `SELECT room_id::text, existing FROM contracts WHERE id = $1`, id).Scan(&roomID, &v.Existing); err != nil {
			return nil, noRows(err)
		}
		var err error
		if v.Room, err = loadRoom(r, tx, roomID); err != nil {
			return nil, err
		}
		if v.Dep, err = rental.LoadDeposit(r.Context(), tx, id); err != nil {
			return nil, err
		}
		v.Closed = v.Dep.Cancelled || v.Dep.Settlement != ""
		if v.Bills, v.Acct, v.Seen, err = moveOutSeen(r, tx, id); err != nil {
			return nil, err
		}
		if v.Form.V("moved_out_on") == "" {
			v.Form.Values = url.Values{"moved_out_on": {a.today().Format(time.DateOnly)}}
		}
		return v, nil
	})
}

// settle is POST /contracts/{id}/move-out: a stale confirmation is shown again with the new amounts (409).
func (a *app) settle(w http.ResponseWriter, r *http.Request, s session) {
	id := r.PathValue("id")
	a.save(w, r, s, func(tx pgx.Tx) (string, error) {
		out, err := formDate(r, "moved_out_on")
		if err != nil {
			return "", err
		}
		held, err := strconv.ParseInt(r.PostFormValue("seen_held"), 10, 64)
		if err != nil {
			return "", conflict("contract.error_amounts_changed")
		}
		// Under the contract lock, as Settle takes it: a bill issued since the page was shown makes it stale (SPEC-06 FR-22).
		if err := tx.QueryRow(r.Context(), `SELECT 1 FROM contracts WHERE id = $1 FOR UPDATE`, id).Scan(new(int)); err != nil {
			return "", noRows(err)
		}
		_, _, seen, err := moveOutSeen(r, tx, id)
		if err != nil {
			return "", err
		}
		if seen != r.PostFormValue("seen_bills") {
			return "", conflict("move_out.error_bills_changed")
		}
		_, err = rental.Settle(r.Context(), tx, rental.Settlement{RequestID: r.PostFormValue("request_id"), ContractID: id, MoveOut: out,
			SeenHeld: held, SeenLastEntry: r.PostFormValue("seen_entry")})
		var re *rental.Error
		if errors.As(err, &re) && re.Reason == rental.InvalidInput && re.Field == "moved_out_on" {
			return "", bad("moved_out_on", "contract.error_move_out")
		}
		return "/contracts/" + id, rentalError(err, "moved_out_on")
	}, a.showMoveOut)
}

// ---- room and building ----

// roomStatus is a room's status today (FR-7): occupied when a contract covers today, coming when one starts later.
type roomStatus struct {
	Occupied, Coming bool
	Name             string    // the current representative, when occupied
	Rent             int64     // the current rent, when occupied
	ComingOn         time.Time // the next move-in, when coming
}

// roomStatuses is each let or booked room's status today, with what the building list shows beside it.
func (a *app) roomStatuses(r *http.Request, tx pgx.Tx, buildingID string) (map[string]roomStatus, error) {
	rows, _ := tx.Query(r.Context(), `SELECT c.room_id::text, c.start_date, c.start_date <= $2::date,
			coalesce((SELECT t.full_name FROM contract_occupants o JOIN tenants t ON t.id = o.tenant_id WHERE o.contract_id = c.id
				AND o.representative AND daterange(o.valid_from, o.valid_to) @> $2::date LIMIT 1), ''),
			coalesce((SELECT rent FROM contract_rents WHERE contract_id = c.id AND valid_from <= $2::date ORDER BY valid_from DESC LIMIT 1), 0)
		FROM contracts c WHERE c.building_id = $1 AND c.cancelled_at IS NULL AND (c.moved_out_on IS NULL OR c.moved_out_on > $2::date)
		ORDER BY c.start_date DESC`, buildingID, a.today().Format(time.DateOnly))
	out := map[string]roomStatus{}
	var room, name string
	var start time.Time
	var cur bool
	var rent int64
	_, err := pgx.ForEachRow(rows, []any{&room, &start, &cur, &name, &rent}, func() error {
		st := out[room]
		if cur {
			st.Occupied, st.Name, st.Rent = true, name, rent
		} else {
			st.Coming, st.ComingOn = true, day(start) // newest first, so the last seen is the next one
		}
		out[room] = st
		return nil
	})
	return out, err
}

// statusOf is the data-status value: occupied, occupied-repair, repair, coming or vacant.
func statusOf(st roomStatus, repair bool) string {
	switch {
	case st.Occupied && repair:
		return "occupied-repair"
	case st.Occupied:
		return "occupied"
	case repair:
		return "repair"
	case st.Coming:
		return "coming"
	}
	return "vacant"
}

// roomContract is a contract as the room page lists it.
type roomContract struct {
	ID              string
	Start, MovedOut time.Time
	Cancelled       bool
	Coming          bool     // live and starting after today
	Names           []string // representative first
	Readings        []readingRow
	Rent, Vehicles  int64
	Dep             rental.DepositState
	Balance         int64 // the current contract's, > 0 owed, < 0 credit (SPEC-07 FR-19)
}

// roomContracts loads the room's contracts: the current or coming one first, then the others, newest first.
func (a *app) roomContracts(r *http.Request, tx pgx.Tx, roomID string) (current *roomContract, earlier []roomContract, err error) {
	today := a.today()
	rows, _ := tx.Query(r.Context(), `SELECT id::text, start_date, moved_out_on, cancelled_at IS NOT NULL FROM contracts
		WHERE room_id = $1 ORDER BY start_date DESC`, roomID)
	all, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (roomContract, error) {
		var x roomContract
		var out *time.Time
		err := row.Scan(&x.ID, &x.Start, &out, &x.Cancelled)
		x.Start, x.MovedOut = day(x.Start), dayOpen(out)
		return x, err
	})
	if err != nil {
		return nil, nil, err
	}
	// The current contract covers today; with none, the next coming one (rows are newest first).
	cur := -1
	for i, x := range all {
		if live := !x.Cancelled && (x.MovedOut.IsZero() || x.MovedOut.After(today)); live && (cur < 0 || all[cur].Start.After(today)) {
			cur = i
		}
	}
	for i := range all {
		x := &all[i]
		x.Coming = !x.Cancelled && x.Start.After(today)
		on := today
		if x.Start.After(today) {
			on = x.Start
		}
		if !x.MovedOut.IsZero() && !on.Before(x.MovedOut) {
			on = x.MovedOut.AddDate(0, 0, -1)
		}
		d := on.Format(time.DateOnly)
		rows, _ := tx.Query(r.Context(), `SELECT t.full_name FROM contract_occupants o JOIN tenants t ON t.id = o.tenant_id
			WHERE o.contract_id = $1 AND daterange(o.valid_from, o.valid_to) @> $2::date ORDER BY o.representative DESC, t.full_name`, x.ID, d)
		if x.Names, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
			return nil, nil, err
		}
		if i == cur {
			if err := tx.QueryRow(r.Context(), `SELECT
					coalesce((SELECT rent FROM contract_rents WHERE contract_id = $1 AND valid_from <= $2::date ORDER BY valid_from DESC LIMIT 1),
					         (SELECT rent FROM contract_rents WHERE contract_id = $1 ORDER BY valid_from LIMIT 1), 0),
					coalesce((SELECT count FROM contract_vehicles WHERE contract_id = $1 AND valid_from <= $2::date ORDER BY valid_from DESC LIMIT 1),
					         (SELECT count FROM contract_vehicles WHERE contract_id = $1 ORDER BY valid_from LIMIT 1), 0)`, x.ID, d).
				Scan(&x.Rent, &x.Vehicles); err != nil {
				return nil, nil, err
			}
			if x.Dep, err = rental.LoadDeposit(r.Context(), tx, x.ID); err != nil {
				return nil, nil, err
			}
			acct, err := payments.Load(r.Context(), tx, x.ID)
			if err != nil {
				return nil, nil, err
			}
			x.Balance = acct.Balance
			rows, _ := tx.Query(r.Context(), startReadings, x.ID)
			if x.Readings, err = pgx.CollectRows(rows, pgx.RowToStructByPos[readingRow]); err != nil {
				return nil, nil, err
			}
			current = x
			continue
		}
		earlier = append(earlier, *x)
	}
	return current, earlier, nil
}

// contractRoute adds the SPEC-04 routes to the landlord routes.
func (a *app) contractRoutes() map[string]func(http.ResponseWriter, *http.Request, session) {
	return map[string]func(http.ResponseWriter, *http.Request, session){
		"GET /setup":                                  a.setup,
		"POST /setup":                                 a.saveSetup,
		"GET /rooms/{id}/contracts/new":               a.newContract,
		"POST /rooms/{id}/contracts":                  a.createContract,
		"GET /contracts/{id}":                         a.contract,
		"POST /contracts/{id}/rent":                   a.contractChange(changeRent),
		"POST /contracts/{id}/withdraw":               a.contractChange(a.withdraw),
		"POST /contracts/{id}/vehicles":               a.contractChange(changeVehicles),
		"POST /contracts/{id}/evn":                    a.contractChange(changeFacts),
		"POST /contracts/{id}/occupants":              a.contractChange(a.addOccupant),
		"POST /contracts/{id}/occupants/{oid}/end":    a.contractChange(endOccupant),
		"POST /contracts/{id}/representative":         a.contractChange(changeRepresentative),
		"POST /contracts/{id}/deposits":               a.contractChange(addDeposit),
		"POST /contracts/{id}/deposits/{eid}/reverse": a.contractChange(a.reverseDeposit),
		"POST /contracts/{id}/opening/confirm-zero":   a.contractChange(confirmZero),
		"GET /contracts/{id}/move-out":                a.moveOut,
		"POST /contracts/{id}/move-out":               a.settle,
		"POST /contracts/{id}/settlements/{sid}/undo": a.contractChange(undoSettlement),
		"POST /contracts/{id}/cancel":                 a.contractChange(cancelContract),
		"POST /contracts/{id}/delete":                 a.deleteContract,
	}
}

// fieldView is one labelled input of the contract forms (template "field").
type fieldView struct {
	F                       form
	ID, Name, Label, Type   string
	Hint, Default           string // Default is shown until the form comes back
	Optional, Money, NoEcho bool
}

// field builds a fieldView; flags are "optional", "money", "noecho" (the ID number: never shown back) and "hint=<key>".
func field(f form, id, name, label, typ string, flags ...string) fieldView {
	v := fieldView{F: f, ID: id, Name: name, Label: label, Type: typ}
	for _, fl := range flags {
		switch {
		case fl == "optional":
			v.Optional = true
		case fl == "money":
			v.Money = true
		case fl == "noecho":
			v.NoEcho = true
		case strings.HasPrefix(fl, "default="):
			v.Default = strings.TrimPrefix(fl, "default=")
		case strings.HasPrefix(fl, "hint="):
			v.Hint = strings.TrimPrefix(fl, "hint=")
		default:
			panic(fmt.Sprintf("field: unknown flag %q", fl))
		}
	}
	return v
}

// slotView is one tenant block of the New contract form (template "tenant-slot").
type slotView struct {
	F     form
	N     string // the slot number in the input names
	Picks []pickRow
}

func slotOf(v newContractView, i int) slotView {
	return slotView{F: v.Form, N: strconv.Itoa(i), Picks: v.Picks}
}

// evnView is the EVN facts fields (template "evn-fields"); P prefixes the input ids.
type evnView struct {
	F            form
	Choices, Tri []string
	P            string
}

func evnOf(f form, choices, tri []string, prefix string) evnView {
	return evnView{f, choices, tri, prefix}
}
