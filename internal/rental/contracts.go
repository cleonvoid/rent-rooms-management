package rental

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/cleonvoid/rent-rooms-management/internal/billing"
	"github.com/cleonvoid/rent-rooms-management/internal/db"
)

// Setup is the landlord's first setup (FR-1). DepositMode is "app" or "notebook".
type Setup struct {
	FirstPeriod time.Time
	DepositMode string
}

// SaveSetup creates or changes the setup; SetupFixed once any contract exists.
func SaveSetup(ctx context.Context, tx pgx.Tx, s Setup) error {
	switch {
	case !billing.IsDate(s.FirstPeriod) || s.FirstPeriod.Day() != 1:
		return &Error{Reason: InvalidInput, Field: "first_period"}
	case s.DepositMode != "app" && s.DepositMode != "notebook":
		return &Error{Reason: InvalidInput, Field: "deposit_mode"}
	}
	var fixed bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM contracts)`).Scan(&fixed); err != nil {
		return err
	}
	if fixed {
		return &Error{Reason: SetupFixed}
	}
	_, err := tx.Exec(ctx, `INSERT INTO rental_setup (landlord_id, first_period, deposit_mode)
		VALUES (nullif(current_setting('app.landlord_id', true), '')::uuid, $1::date, $2)
		ON CONFLICT (landlord_id) DO UPDATE SET first_period = EXCLUDED.first_period, deposit_mode = EXCLUDED.deposit_mode`,
		s.FirstPeriod.Format(time.DateOnly), s.DepositMode)
	if db.ErrCode(err) == "P0001" { // a contract committed while this waited for the setup row (the trigger's refusal)
		return &Error{Reason: SetupFixed}
	}
	return err
}

// LoadSetup returns the setup and whether it exists.
func LoadSetup(ctx context.Context, tx pgx.Tx) (Setup, bool, error) {
	var s Setup
	err := tx.QueryRow(ctx, `SELECT first_period, deposit_mode FROM rental_setup`).Scan(&s.FirstPeriod, &s.DepositMode)
	if errors.Is(err, pgx.ErrNoRows) {
		return Setup{}, false, nil
	}
	if err != nil {
		return Setup{}, false, err
	}
	s.FirstPeriod = billing.FromDB(s.FirstPeriod)
	return s, true, nil
}

// FirstMonth is the contract's first app month: the first period for a move-in before it, else the move-in month (FR-3, FR-6).
func FirstMonth(first, moveIn time.Time) time.Time {
	if moveIn.Before(first) {
		return first
	}
	return billing.Date(moveIn.Year(), moveIn.Month(), 1)
}

// NeededReadings lists the meter kinds ("electricity", "water") whose rule for the room is metered in the contract's first app
// month: the first period for a move-in before it, else the move-in month (FR-6).
func NeededReadings(ctx context.Context, tx pgx.Tx, roomID string, moveIn time.Time) ([]string, error) {
	if !billing.IsDate(moveIn) {
		return nil, &Error{Reason: InvalidInput, Field: "move_in"}
	}
	s, ok, err := LoadSetup(ctx, tx)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, &Error{Reason: NoSetup}
	}
	return needed(ctx, tx, roomID, FirstMonth(s.FirstPeriod, moveIn))
}

func needed(ctx context.Context, tx pgx.Tx, roomID string, month time.Time) ([]string, error) {
	rules, err := billing.LoadRules(ctx, tx, roomID, month)
	var be *billing.Error
	if errors.As(err, &be) && be.Reason == billing.NotFound {
		return nil, &Error{Reason: NotFound}
	}
	if err != nil {
		return nil, err
	}
	var kinds []string
	for _, a := range rules { // electricity first, then water (LoadRules' order)
		if (a.Kind == "electricity" || a.Kind == "water") && a.Source != billing.SourceNone &&
			(a.Rule.Method == "metered_flat" || a.Rule.Method == "metered_tiered") {
			kinds = append(kinds, a.Kind)
		}
	}
	return kinds, nil
}

// NewTenant is a tenant typed on a form. IDNumber is as typed; it is normalized and sealed.
type NewTenant struct {
	FullName, Phone, IDNumber string
}

// Occupant is a tenant in a contract: an existing TenantID, or New.
type Occupant struct {
	TenantID       string
	New            NewTenant
	Representative bool
}

// Facts are the dated EVN facts (FR-9). A nil pointer, an empty Category or a zero LeaseEnd is "not known yet".
type Facts struct {
	Category       billing.Category
	FullyDeclared  *bool
	DeclaredPeople *int64
	DirectSupplier *bool
	LeaseEnd       time.Time
}

// NewContract is the New contract form (FR-2). Opening is required for an existing contract in app mode (0 confirms zero) and
// refused otherwise; Deposit > 0 is a received entry dated today, the day she types it ("Deposit received today").
type NewContract struct {
	RequestID, RoomID string
	MoveIn            time.Time
	Rent, Vehicles    int64
	Tenants           []Occupant
	Facts             Facts
	Readings          map[string]int64
	Opening           *int64
	Deposit           int64
}

const maxMoney = 1_000_000_000

var phoneRe = regexp.MustCompile(`^\+?[0-9]{8,15}$`)

// cleanTenant trims the name, removes spaces from the phone and normalizes the ID; field names the form's inputs with suffix.
func cleanTenant(t NewTenant, suffix string) (NewTenant, error) {
	t.FullName = strings.Join(strings.Fields(t.FullName), " ")
	if t.FullName == "" || utf8.RuneCountInString(t.FullName) > 100 {
		return t, &Error{Reason: InvalidInput, Field: "tenant_name" + suffix}
	}
	t.Phone = strings.Join(strings.Fields(t.Phone), "")
	if t.Phone != "" && !phoneRe.MatchString(t.Phone) {
		return t, &Error{Reason: InvalidInput, Field: "tenant_phone" + suffix}
	}
	if strings.TrimSpace(t.IDNumber) == "" {
		t.IDNumber = "" // blank keeps a stored number on edit; it must never be sealed as one
		return t, nil
	}
	id, err := NormalizeID(t.IDNumber)
	if err != nil {
		return t, &Error{Reason: InvalidInput, Field: "tenant_id_number" + suffix}
	}
	t.IDNumber = id
	return t, nil
}

func checkFacts(f Facts, start time.Time) error {
	switch {
	case f.Category != "" && f.Category != billing.Family && f.Category != billing.Student && f.Category != billing.Worker &&
		f.Category != billing.Other:
		return &Error{Reason: InvalidInput, Field: "category"}
	case f.DeclaredPeople != nil && (*f.DeclaredPeople < 0 || *f.DeclaredPeople > 100):
		return &Error{Reason: InvalidInput, Field: "declared_people"}
	case !f.LeaseEnd.IsZero() && (!billing.IsDate(f.LeaseEnd) || !f.LeaseEnd.After(start)):
		return &Error{Reason: InvalidInput, Field: "lease_end"}
	}
	return nil
}

func landlord(ctx context.Context, tx pgx.Tx) (string, error) {
	var id string
	err := tx.QueryRow(ctx, `SELECT current_setting('app.landlord_id')`).Scan(&id)
	return id, err
}

func uuidv7(ctx context.Context, tx pgx.Tx) (string, error) {
	var id string
	err := tx.QueryRow(ctx, `SELECT uuidv7()::text`).Scan(&id)
	return id, err
}

// insertTenant stores a new tenant, the ID number sealed to the new row.
func insertTenant(ctx context.Context, tx pgx.Tx, key Key, t NewTenant) (string, error) {
	ll, err := landlord(ctx, tx)
	if err != nil {
		return "", err
	}
	id, err := uuidv7(ctx, tx)
	if err != nil {
		return "", err
	}
	var sealed []byte
	if t.IDNumber != "" {
		if sealed, err = key.Seal(ll, id, t.IDNumber); err != nil {
			return "", err
		}
	}
	_, err = tx.Exec(ctx, `INSERT INTO tenants (id, landlord_id, full_name, phone, id_number) VALUES ($1, $2, $3, nullif($4, ''), $5)`,
		id, ll, t.FullName, t.Phone, sealed)
	return id, err
}

// Elsewhere tells whether a tenant of the contract has, from day on, a stay in another contract on the same days as this
// contract's own open or coming stays. Asked before stays come back: a withdrawn end, an undone move-out. The tenants are locked, as in tenantFor.
func Elsewhere(ctx context.Context, tx pgx.Tx, contractID string, on time.Time) (bool, error) {
	if _, err := tx.Exec(ctx, `SELECT 1 FROM tenants WHERE id IN (SELECT tenant_id FROM contract_occupants WHERE contract_id = $1)
		ORDER BY id FOR NO KEY UPDATE`, contractID); err != nil {
		return false, err
	}
	var away bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM contract_occupants o
		JOIN contract_occupants x ON x.tenant_id = o.tenant_id AND x.contract_id <> o.contract_id
		JOIN contracts c ON c.id = x.contract_id AND c.cancelled_at IS NULL
		WHERE o.contract_id = $1 AND daterange(o.valid_from, o.valid_to) * daterange($2::date, NULL)
			&& daterange(x.valid_from, x.valid_to) * daterange(c.start_date, c.moved_out_on))`,
		contractID, on.Format(time.DateOnly)).Scan(&away)
	return away, err
}

// TenantName is a tenant as the pickers list them.
type TenantName struct{ ID, Name string }

// FreeTenants lists her tenants in no live contract on a day, by name: the ones tenantFor accepts then.
func FreeTenants(ctx context.Context, tx pgx.Tx, on time.Time) ([]TenantName, error) {
	rows, _ := tx.Query(ctx, `SELECT t.id::text, t.full_name FROM tenants t WHERE NOT EXISTS (
			SELECT 1 FROM contract_occupants o JOIN contracts c ON c.id = o.contract_id
			WHERE o.tenant_id = t.id AND c.cancelled_at IS NULL
			AND daterange(o.valid_from, o.valid_to) * daterange(c.start_date, c.moved_out_on) && daterange($1::date, NULL))
		ORDER BY t.full_name`, on.Format(time.DateOnly))
	return pgx.CollectRows(rows, pgx.RowToStructByPos[TenantName])
}

// tenantFor returns an existing tenant's id, or stores the new one. A picked tenant must not be in another live contract on
// the day (SPEC-04 §3 Screens, the picker's rule): someone moving rooms leaves the old one first.
func tenantFor(ctx context.Context, tx pgx.Tx, key Key, o Occupant, suffix, contractID string, on time.Time) (string, error) {
	if o.TenantID == "" {
		t, err := cleanTenant(o.New, suffix)
		if err != nil {
			return "", err
		}
		return insertTenant(ctx, tx, key, t)
	}
	var id string
	// The lock serializes two contracts picking one tenant, so the check below sees the other's committed stay.
	if err := tx.QueryRow(ctx, `SELECT id FROM tenants WHERE id = $1 FOR NO KEY UPDATE`, o.TenantID).Scan(&id); err != nil {
		return "", missing(err) // another landlord's tenant, or none: 404 (AC-13)
	}
	var busy bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM contract_occupants o JOIN contracts c ON c.id = o.contract_id
		WHERE o.tenant_id = $1 AND o.contract_id <> $2 AND c.cancelled_at IS NULL
		AND daterange(o.valid_from, o.valid_to) * daterange(c.start_date, c.moved_out_on) && daterange($3::date, NULL))`, // a coming stay counts
		id, contractID, on.Format(time.DateOnly)).Scan(&busy); err != nil {
		return "", err
	}
	if busy {
		return "", &Error{Reason: OccupantExists, Field: "tenant_pick" + suffix}
	}
	return id, nil
}

// CreateContract stores a contract with its first rows, meters, start readings and deposit. The same RequestID with the same
// content returns the first contract's id; with other content, RequestReused.
func CreateContract(ctx context.Context, tx pgx.Tx, key Key, c NewContract) (string, error) {
	reps := 0
	for _, o := range c.Tenants {
		if o.Representative {
			reps++
		}
	}
	switch {
	case !billing.IsDate(c.MoveIn):
		return "", &Error{Reason: InvalidInput, Field: "move_in"}
	case c.Rent < 0 || c.Rent > maxMoney:
		return "", &Error{Reason: InvalidInput, Field: "rent"}
	case c.Vehicles < 0 || c.Vehicles > 1000:
		return "", &Error{Reason: InvalidInput, Field: "vehicles"}
	case c.Deposit < 0 || c.Deposit > maxMoney:
		return "", &Error{Reason: InvalidInput, Field: "deposit"}
	case c.Opening != nil && (*c.Opening < 0 || *c.Opening > maxMoney):
		return "", &Error{Reason: InvalidInput, Field: "opening_deposit"}
	case len(c.Tenants) == 0:
		return "", &Error{Reason: InvalidInput, Field: "tenant_name_0"}
	case len(c.Tenants) > 5:
		return "", &Error{Reason: InvalidInput, Field: "tenants"}
	case reps != 1:
		return "", &Error{Reason: InvalidInput, Field: "representative"}
	}
	if err := checkFacts(c.Facts, c.MoveIn); err != nil {
		return "", err
	}
	c.Tenants = slices.Clone(c.Tenants) // cleaned below; the caller's slice stays as typed
	for i := range c.Tenants {          // refuse a typing mistake before anything is written
		if c.Tenants[i].TenantID == "" {
			t, err := cleanTenant(c.Tenants[i].New, fmt.Sprintf("_%d", i))
			if err != nil {
				return "", err
			}
			c.Tenants[i].New = t
		} else {
			c.Tenants[i].New = NewTenant{}
		}
	}
	for k, v := range c.Readings {
		if v < 0 || v > 100_000_000 {
			return "", &Error{Reason: InvalidInput, Field: "reading_" + k}
		}
	}
	hash, err := requestHash(key, c)
	if err != nil {
		return "", err
	}

	// The setup is locked FOR SHARE and the room FOR NO KEY UPDATE: a setup change or an archive waits for this contract, or this
	// sees theirs (PLAN-04 §4); a second create of the room waits too, then finds the first as a replay or an overlap.
	var first time.Time
	var mode string
	err = tx.QueryRow(ctx, `SELECT first_period, deposit_mode FROM rental_setup FOR SHARE`).Scan(&first, &mode)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", &Error{Reason: NoSetup}
	}
	if err != nil {
		return "", err
	}
	first = billing.FromDB(first)
	var building string
	var shut bool
	if err := tx.QueryRow(ctx, `SELECT building_id, archived_at IS NOT NULL OR under_repair FROM rooms WHERE id = $1 FOR NO KEY UPDATE`,
		c.RoomID).Scan(&building, &shut); err != nil {
		return "", missing(err)
	}

	if id, err := contractReplay(ctx, tx, c.RequestID, hash); id != "" || err != nil {
		return id, err
	}
	if shut {
		return "", &Error{Reason: RoomNotLettable}
	}
	existing := c.MoveIn.Before(first)
	app := mode == "app"
	switch {
	case existing && app && c.Opening == nil:
		return "", &Error{Reason: InvalidInput, Field: "opening_deposit"}
	case c.Opening != nil && !(existing && app):
		return "", &Error{Reason: OpeningNotAllowed}
	}
	start := FirstMonth(first, c.MoveIn)
	kinds, err := needed(ctx, tx, c.RoomID, start)
	if err != nil {
		return "", err
	}
	for _, k := range kinds {
		if _, ok := c.Readings[k]; !ok {
			return "", &Error{Reason: ReadingMissing, Field: k}
		}
	}
	var clash time.Time
	err = tx.QueryRow(ctx, `SELECT start_date FROM contracts WHERE room_id = $1 AND cancelled_at IS NULL
		AND daterange(start_date, moved_out_on) && daterange($2::date, NULL) ORDER BY start_date LIMIT 1`,
		c.RoomID, c.MoveIn.Format(time.DateOnly)).Scan(&clash)
	if err == nil {
		return "", &Error{Reason: Overlap, Day: billing.FromDB(clash)}
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}

	var id string
	err = tx.QueryRow(ctx, `INSERT INTO contracts (landlord_id, building_id, room_id, start_date, existing, request_id, request_hash)
		VALUES (nullif(current_setting('app.landlord_id', true), '')::uuid, $1, $2, $3::date, $4, $5, $6) RETURNING id`,
		building, c.RoomID, c.MoveIn.Format(time.DateOnly), existing, c.RequestID, hash).Scan(&id)
	switch db.ErrCode(err) {
	case "":
	case "23P01": // another contract for the room committed while this one waited (FR-10)
		return "", &Error{Reason: Overlap}
	case "23505":
		return "", &Error{Reason: RequestReused}
	case "22P02":
		return "", &Error{Reason: InvalidInput, Field: "request_id"}
	default:
		return "", err
	}
	on := c.MoveIn.Format(time.DateOnly)
	if _, err := tx.Exec(ctx, `INSERT INTO contract_rents (landlord_id, contract_id, rent, valid_from)
		VALUES (nullif(current_setting('app.landlord_id', true), '')::uuid, $1, $2, $3::date)`, id, c.Rent, on); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO contract_vehicles (landlord_id, contract_id, count, valid_from)
		VALUES (nullif(current_setting('app.landlord_id', true), '')::uuid, $1, $2, $3::date)`, id, c.Vehicles, on); err != nil {
		return "", err
	}
	if err := insertFacts(ctx, tx, id, c.MoveIn, c.Facts); err != nil {
		return "", err
	}
	seen := map[string]bool{}
	for i, o := range c.Tenants {
		tid, err := tenantFor(ctx, tx, key, o, fmt.Sprintf("_%d", i), id, c.MoveIn)
		if err != nil {
			return "", err
		}
		if seen[tid] {
			return "", &Error{Reason: OccupantExists, Field: fmt.Sprintf("tenant_pick_%d", i)}
		}
		seen[tid] = true
		if err := insertOccupant(ctx, tx, id, tid, c.MoveIn, o.Representative, nil); err != nil {
			return "", err
		}
	}
	for _, k := range kinds {
		if _, err := tx.Exec(ctx, `INSERT INTO meters (landlord_id, building_id, room_id, kind)
			VALUES (nullif(current_setting('app.landlord_id', true), '')::uuid, $1, $2, $3)
			ON CONFLICT (landlord_id, room_id, kind) DO NOTHING`, building, c.RoomID, k); err != nil {
			return "", err
		}
		readOn := c.MoveIn
		if existing {
			readOn = first // the last reading billed on paper, dated the first day of the first period (FR-3)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO readings (landlord_id, room_id, contract_id, meter_id, type, value, read_on, period)
			SELECT m.landlord_id, m.room_id, $2, m.id, 'start', $4, $5::date, date_trunc('month', $5::date)::date
			FROM meters m WHERE m.room_id = $1 AND m.kind = $3`,
			c.RoomID, id, k, c.Readings[k], readOn.Format(time.DateOnly)); err != nil {
			return "", err
		}
	}
	if c.Opening != nil {
		if *c.Opening == 0 {
			err = ConfirmZeroOpening(ctx, tx, id)
		} else {
			err = deposit(ctx, tx, id, "opening", *c.Opening, first)
		}
		if err != nil {
			return "", err
		}
	}
	if c.Deposit > 0 {
		if err := deposit(ctx, tx, id, "received", c.Deposit, today()); err != nil {
			return "", err
		}
	}
	return id, nil
}

// deposit adds an entry of a contract being created; the contract's own request_id guards the retry, so the entry's is fresh.
func deposit(ctx context.Context, tx pgx.Tx, contractID, typ string, amount int64, on time.Time) error {
	rid, err := uuidv7(ctx, tx)
	if err != nil {
		return err
	}
	_, err = AddDeposit(ctx, tx, NewDeposit{RequestID: rid, ContractID: contractID, Type: typ, Amount: amount, On: on})
	return err
}

func today() time.Time {
	n := time.Now().In(billing.VN)
	return billing.Date(n.Year(), n.Month(), n.Day())
}

// requestHash fingerprints the whole form as typed (tenants already cleaned), so only a true retry matches.
func requestHash(key Key, c NewContract) ([]byte, error) {
	lease := ""
	if !c.Facts.LeaseEnd.IsZero() {
		lease = c.Facts.LeaseEnd.Format(time.DateOnly)
	}
	content, err := json.Marshal(struct {
		Room, MoveIn, Lease string
		Rent, Vehicles      int64
		Tenants             []Occupant
		Facts               Facts
		Readings            map[string]int64 // encoding/json sorts map keys
		Opening             *int64
		Deposit             int64
	}{c.RoomID, c.MoveIn.Format(time.DateOnly), lease, c.Rent, c.Vehicles, c.Tenants, Facts{Category: c.Facts.Category,
		FullyDeclared: c.Facts.FullyDeclared, DeclaredPeople: c.Facts.DeclaredPeople, DirectSupplier: c.Facts.DirectSupplier},
		c.Readings, c.Opening, c.Deposit})
	if err != nil {
		return nil, err
	}
	return key.fingerprint(content)
}

// contractReplay returns the contract made with the request_id when the form's fingerprint matches (DEC-6).
func contractReplay(ctx context.Context, tx pgx.Tx, requestID string, hash []byte) (string, error) {
	var id string
	var stored []byte
	err := tx.QueryRow(ctx, `SELECT id, request_hash FROM contracts WHERE request_id = $1`, requestID).Scan(&id, &stored)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return "", nil
	case db.ErrCode(err) == "22P02":
		return "", &Error{Reason: InvalidInput, Field: "request_id"}
	case err != nil:
		return "", err
	case !bytes.Equal(stored, hash):
		return "", &Error{Reason: RequestReused}
	}
	return id, nil
}

func insertFacts(ctx context.Context, tx pgx.Tx, contractID string, from time.Time, f Facts) error {
	var lease any
	if !f.LeaseEnd.IsZero() {
		lease = f.LeaseEnd.Format(time.DateOnly)
	}
	_, err := tx.Exec(ctx, `INSERT INTO contract_evn_facts (landlord_id, contract_id, valid_from, category, fully_declared,
			declared_people, direct_supplier, lease_end)
		VALUES (nullif(current_setting('app.landlord_id', true), '')::uuid, $1, $2::date, nullif($3, ''), $4, $5, $6, $7::date)`,
		contractID, from.Format(time.DateOnly), string(f.Category), f.FullyDeclared, f.DeclaredPeople, f.DirectSupplier, lease)
	return err
}

func insertOccupant(ctx context.Context, tx pgx.Tx, contractID, tenantID string, from time.Time, rep bool, requestID *string) error {
	_, err := tx.Exec(ctx, `INSERT INTO contract_occupants (landlord_id, contract_id, tenant_id, valid_from, representative, request_id)
		VALUES (nullif(current_setting('app.landlord_id', true), '')::uuid, $1, $2, $3::date, $4, $5)`,
		contractID, tenantID, from.Format(time.DateOnly), rep, requestID)
	return err
}

// changing locks an open contract and checks that from falls inside it (FR-8).
func changing(ctx context.Context, tx pgx.Tx, contractID string, from time.Time) (contract, error) {
	if !billing.IsDate(from) {
		return contract{}, &Error{Reason: InvalidInput, Field: "from"}
	}
	c, err := lockContract(ctx, tx, contractID)
	if err != nil {
		return c, err
	}
	if err := open(ctx, tx, contractID, c); err != nil {
		return c, err
	}
	if from.Before(c.start) {
		return c, &Error{Reason: DateOutside}
	}
	return c, nil
}

// dated tables share valid_from and valid_to; their value columns differ.
var datedTables = map[string]string{"contract_rents": "rent", "contract_vehicles": "count",
	"contract_evn_facts": "category, fully_declared, declared_people, direct_supplier, lease_end"}

// closeOpen ends the contract's open row of a dated table at from, or deletes it when it starts on from (a typo fix: no
// zero-length row). A change before the open row's start is refused: valid_to is set once.
func closeOpen(ctx context.Context, tx pgx.Tx, table, contractID string, from time.Time) error {
	if _, ok := datedTables[table]; !ok {
		return fmt.Errorf("closeOpen: unknown table %q", table)
	}
	var rowID string
	var start time.Time
	err := tx.QueryRow(ctx, `SELECT id, valid_from FROM `+table+` WHERE contract_id = $1 AND valid_to IS NULL`, contractID).Scan(&rowID, &start)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return endRow(ctx, tx, table, rowID, billing.FromDB(start), from)
}

// endRow ends one dated row on a day, or deletes it when the day is its own start.
func endRow(ctx context.Context, tx pgx.Tx, table, rowID string, start, on time.Time) error {
	switch {
	case on.Before(start):
		return &Error{Reason: DateOutside}
	case on.Equal(start):
		_, err := tx.Exec(ctx, `DELETE FROM `+table+` WHERE id = $1`, rowID)
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE `+table+` SET valid_to = $2::date WHERE id = $1`, rowID, on.Format(time.DateOnly))
	return err
}

// ChangeRent starts a new rent on the first day of a month (Q-28).
func ChangeRent(ctx context.Context, tx pgx.Tx, contractID string, from time.Time, rent int64) error {
	if rent < 0 || rent > maxMoney {
		return &Error{Reason: InvalidInput, Field: "rent"}
	}
	c, err := changing(ctx, tx, contractID, from)
	if err != nil {
		return err
	}
	if from.Day() != 1 && !from.Equal(c.start) {
		return &Error{Reason: InvalidInput, Field: "from"}
	}
	if err := closeOpen(ctx, tx, "contract_rents", contractID, from); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO contract_rents (landlord_id, contract_id, rent, valid_from)
		VALUES (nullif(current_setting('app.landlord_id', true), '')::uuid, $1, $2, $3::date)`, contractID, rent, from.Format(time.DateOnly))
	return err
}

// ChangeVehicles starts a new vehicle count on any date.
func ChangeVehicles(ctx context.Context, tx pgx.Tx, contractID string, from time.Time, n int64) error {
	if n < 0 || n > 1000 {
		return &Error{Reason: InvalidInput, Field: "vehicles"}
	}
	if _, err := changing(ctx, tx, contractID, from); err != nil {
		return err
	}
	if err := closeOpen(ctx, tx, "contract_vehicles", contractID, from); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO contract_vehicles (landlord_id, contract_id, count, valid_from)
		VALUES (nullif(current_setting('app.landlord_id', true), '')::uuid, $1, $2, $3::date)`, contractID, n, from.Format(time.DateOnly))
	return err
}

// ChangeFacts starts new EVN facts on any date.
func ChangeFacts(ctx context.Context, tx pgx.Tx, contractID string, from time.Time, f Facts) error {
	c, err := changing(ctx, tx, contractID, from)
	if err != nil {
		return err
	}
	if err := checkFacts(f, c.start); err != nil {
		return err
	}
	if err := closeOpen(ctx, tx, "contract_evn_facts", contractID, from); err != nil {
		return err
	}
	return insertFacts(ctx, tx, contractID, from, f)
}

// presence is a tenant's open occupant row in a contract.
type presence struct {
	id, tenant string
	start      time.Time
	rep        bool
	requestID  *string
}

func openRow(ctx context.Context, tx pgx.Tx, query string, args ...any) (presence, error) {
	var p presence
	err := tx.QueryRow(ctx, `SELECT id, tenant_id, valid_from, representative, request_id::text FROM contract_occupants WHERE valid_to IS NULL AND `+query,
		args...).Scan(&p.id, &p.tenant, &p.start, &p.rep, &p.requestID)
	p.start = billing.FromDB(p.start)
	return p, err
}

// reissue ends an open occupant row on a day and starts the same tenant from that day with the representative flag given.
func reissue(ctx context.Context, tx pgx.Tx, contractID string, p presence, on time.Time, rep bool) error {
	if err := endRow(ctx, tx, "contract_occupants", p.id, p.start, on); err != nil {
		return err
	}
	var requestID *string
	if on.Equal(p.start) { // the row was replaced, not ended: keep its add's request id, so a retry still finds it
		requestID = p.requestID
	}
	return insertOccupant(ctx, tx, contractID, p.tenant, on, rep, requestID)
}

// AddOccupant adds a tenant from a date and returns the occupant row's id.
func AddOccupant(ctx context.Context, tx pgx.Tx, key Key, requestID, contractID string, from time.Time, o Occupant) (string, error) {
	var name string
	if o.TenantID == "" {
		t, err := cleanTenant(o.New, "")
		if err != nil {
			return "", err
		}
		name = t.FullName
	}
	if _, err := changing(ctx, tx, contractID, from); err != nil {
		return "", err
	}
	if requestID != "" { // a double tap: the same request_id is the first add (the contract lock serializes them)
		var id, cid, tenant, stored string
		var start time.Time
		var rep bool
		err := tx.QueryRow(ctx, `SELECT o.id::text, o.contract_id::text, o.valid_from, o.representative, t.id::text, t.full_name
			FROM contract_occupants o JOIN tenants t ON t.id = o.tenant_id WHERE o.request_id = $1`, requestID).
			Scan(&id, &cid, &start, &rep, &tenant, &stored)
		// The representative may have changed the same day since, so only a request that asks for one needs the row to be it.
		same := cid == contractID && billing.FromDB(start).Equal(from) && (rep || !o.Representative) &&
			(tenant == o.TenantID || o.TenantID == "" && stored == name)
		switch {
		case err == nil && same:
			return id, nil
		case err == nil:
			return "", &Error{Reason: RequestReused}
		case db.ErrCode(err) == "22P02":
			return "", &Error{Reason: InvalidInput, Field: "request_id"}
		case !errors.Is(err, pgx.ErrNoRows):
			return "", err
		}
	}
	if o.Representative { // refuse before writing: the current representative's row can't end before it starts
		cur, err := openRow(ctx, tx, `contract_id = $1 AND representative`, contractID)
		if err != nil {
			return "", err
		}
		if from.Before(cur.start) {
			return "", &Error{Reason: DateOutside}
		}
	}
	tid, err := tenantFor(ctx, tx, key, o, "", contractID, from)
	if err != nil {
		return "", err
	}
	var present bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM contract_occupants WHERE contract_id = $1 AND tenant_id = $2
		AND daterange(valid_from, valid_to) && daterange($3::date, NULL))`, contractID, tid, from.Format(time.DateOnly)).Scan(&present); err != nil {
		return "", err
	}
	if present {
		return "", &Error{Reason: OccupantExists}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO contract_occupants (landlord_id, contract_id, tenant_id, valid_from, representative, request_id)
		VALUES (nullif(current_setting('app.landlord_id', true), '')::uuid, $1, $2, $3::date, false, nullif($4, '')::uuid)`,
		contractID, tid, from.Format(time.DateOnly), requestID); err != nil {
		return "", err
	}
	if o.Representative {
		if err := ChangeRepresentative(ctx, tx, contractID, tid, from); err != nil {
			return "", err
		}
	}
	p, err := openRow(ctx, tx, `contract_id = $1 AND tenant_id = $2`, contractID, tid)
	return p.id, err
}

// EndOccupant ends a tenant's stay on a date. When the representative leaves, nextRep names the tenant who takes over.
func EndOccupant(ctx context.Context, tx pgx.Tx, contractID, occupantID string, on time.Time, nextRep string) error {
	if _, err := changing(ctx, tx, contractID, on); err != nil {
		return err
	}
	p, err := openRow(ctx, tx, `contract_id = $1 AND id = $2`, contractID, occupantID)
	if err != nil {
		return missing(err)
	}
	if !p.rep {
		return endRow(ctx, tx, "contract_occupants", p.id, p.start, on)
	}
	if nextRep == "" || nextRep == p.tenant {
		return &Error{Reason: NoRepresentative}
	}
	next, err := openRow(ctx, tx, `contract_id = $1 AND tenant_id = $2 AND valid_from <= $3::date`, contractID, nextRep, on.Format(time.DateOnly))
	if err != nil {
		if missing(err) != err {
			return &Error{Reason: NoRepresentative}
		}
		return err
	}
	if err := endRow(ctx, tx, "contract_occupants", p.id, p.start, on); err != nil {
		return err
	}
	return reissue(ctx, tx, contractID, next, on, true)
}

// ChangeRepresentative makes a present tenant the representative from a date.
func ChangeRepresentative(ctx context.Context, tx pgx.Tx, contractID, tenantID string, from time.Time) error {
	if _, err := changing(ctx, tx, contractID, from); err != nil {
		return err
	}
	next, err := openRow(ctx, tx, `contract_id = $1 AND tenant_id = $2 AND valid_from <= $3::date`, contractID, tenantID, from.Format(time.DateOnly))
	if err != nil {
		return missing(err)
	}
	if next.rep {
		return nil
	}
	cur, err := openRow(ctx, tx, `contract_id = $1 AND representative`, contractID)
	if err != nil {
		return err
	}
	if err := reissue(ctx, tx, contractID, cur, from, false); err != nil {
		return err
	}
	return reissue(ctx, tx, contractID, next, from, true)
}

// Withdraw removes the changes of one kind ("rent", "vehicles", "evn", "occupants") scheduled to start on a day after today:
// the later rows are deleted and the rows they ended are open again. For occupants every change on that day goes together
// (joins, leaves and a representative handover), so one representative always remains. The database allows clearing an end
// only while it is still ahead with nothing after it.
func Withdraw(ctx context.Context, tx pgx.Tx, contractID, kind string, on, today time.Time) error {
	table := map[string]string{"rent": "contract_rents", "vehicles": "contract_vehicles", "evn": "contract_evn_facts", "occupants": "contract_occupants"}[kind]
	if table == "" {
		return &Error{Reason: InvalidInput, Field: "kind"}
	}
	c, err := changing(ctx, tx, contractID, on)
	if err != nil {
		return err
	}
	if !on.After(today) || !on.After(c.start) {
		return &Error{Reason: InForce}
	}
	d := on.Format(time.DateOnly)
	var later bool // withdrawing an earlier day would silently drop what follows
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM `+table+` WHERE contract_id = $1 AND (valid_from > $2::date OR valid_to > $2::date))`,
		contractID, d).Scan(&later); err != nil {
		return err
	}
	if later {
		return &Error{Reason: LaterChangeFirst}
	}
	if kind != "occupants" {
		var prev string
		err := tx.QueryRow(ctx, `SELECT id FROM `+table+` WHERE contract_id = $1 AND valid_to = $2::date`, contractID, d).Scan(&prev)
		if errors.Is(err, pgx.ErrNoRows) {
			return &Error{Reason: NothingScheduled}
		}
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM `+table+` WHERE contract_id = $1 AND valid_from = $2::date AND valid_to IS NULL`, contractID, d)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return &Error{Reason: NothingScheduled}
		}
		_, err = tx.Exec(ctx, `UPDATE `+table+` SET valid_to = NULL WHERE id = $1`, prev)
		return err
	}
	// Occupants: first the stays starting that day, then reopen the stays ending that day (unless the same person has a later stay).
	del, err := tx.Exec(ctx, `DELETE FROM contract_occupants WHERE contract_id = $1 AND valid_from = $2::date`, contractID, d)
	if err != nil {
		return err
	}
	re, err := tx.Exec(ctx, `UPDATE contract_occupants o SET valid_to = NULL WHERE o.contract_id = $1 AND o.valid_to = $2::date
		AND NOT EXISTS (SELECT 1 FROM contract_occupants x WHERE x.contract_id = o.contract_id AND x.tenant_id = o.tenant_id
			AND x.valid_from >= $2::date)`, contractID, d)
	if err != nil {
		return err
	}
	if away, err := Elsewhere(ctx, tx, contractID, on); err != nil {
		return err
	} else if away {
		return &Error{Reason: OccupantExists}
	}
	if del.RowsAffected()+re.RowsAffected() == 0 {
		return &Error{Reason: NothingScheduled}
	}
	return nil
}

// UpdateTenant changes a tenant's details. An empty IDNumber keeps the stored one unless clearID.
func UpdateTenant(ctx context.Context, tx pgx.Tx, key Key, tenantID string, t NewTenant, clearID bool) error {
	t, err := cleanTenant(t, "")
	if err != nil {
		var re *Error
		if errors.As(err, &re) {
			re.Field = strings.TrimPrefix(re.Field, "tenant_")
			if re.Field == "name" {
				re.Field = "full_name"
			}
		}
		return err
	}
	ll, err := landlord(ctx, tx)
	if err != nil {
		return err
	}
	var found string
	if err := tx.QueryRow(ctx, `SELECT id FROM tenants WHERE id = $1 FOR UPDATE`, tenantID).Scan(&found); err != nil {
		return missing(err)
	}
	if t.IDNumber == "" && !clearID {
		_, err = tx.Exec(ctx, `UPDATE tenants SET full_name = $2, phone = nullif($3, '') WHERE id = $1`, tenantID, t.FullName, t.Phone)
		return err
	}
	var sealed []byte
	if t.IDNumber != "" {
		if sealed, err = key.Seal(ll, tenantID, t.IDNumber); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE tenants SET full_name = $2, phone = nullif($3, ''), id_number = $4 WHERE id = $1`,
		tenantID, t.FullName, t.Phone, sealed)
	return err
}

// DeleteTenant deletes a tenant who is in no contract.
func DeleteTenant(ctx context.Context, tx pgx.Tx, tenantID string) error {
	var used bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM contract_occupants o WHERE o.tenant_id = t.id) FROM tenants t WHERE t.id = $1 FOR UPDATE OF t`,
		tenantID).Scan(&used)
	if err != nil {
		return missing(err)
	}
	if used {
		return &Error{Reason: TenantInContract}
	}
	_, err = tx.Exec(ctx, `DELETE FROM tenants WHERE id = $1`, tenantID)
	if db.ErrCode(err) == "23503" { // added to a contract meanwhile
		return &Error{Reason: TenantInContract}
	}
	return err
}

// TenantIDNumber opens a tenant's ID number; "" when none is stored.
func TenantIDNumber(ctx context.Context, tx pgx.Tx, key Key, tenantID string) (string, error) {
	var ll string
	var sealed []byte
	if err := tx.QueryRow(ctx, `SELECT landlord_id, id_number FROM tenants WHERE id = $1`, tenantID).Scan(&ll, &sealed); err != nil {
		return "", missing(err)
	}
	if sealed == nil {
		return "", nil
	}
	return key.Open(ll, tenantID, sealed)
}
