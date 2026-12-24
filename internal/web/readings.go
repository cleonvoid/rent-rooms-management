package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/cleonvoid/rent-rooms-management/internal/billing"
	"github.com/cleonvoid/rent-rooms-management/internal/readings"
)

// SPEC-05 §3 Routes: the month's readings and the save of one cell.

type readingsView struct {
	NeedsSetup        bool
	Name              string    // the landlord's, as on Home
	Month, Prev, Next time.Time // Prev and Next are zero outside the range
	Groups            []readingGroup
	Left              int // rows with a cell still missing a number
	LandlordID        string
}

type readingGroup struct {
	BuildingID, Name string
	Show             bool // a heading only with two or more buildings (Q-23)
	Rows             []readingRowView
}

type readingRowView struct {
	readings.Row
	Missing bool
	Cells   []readingCellView
}

type readingCellView struct {
	readings.Cell
	Contract, Room string
	ReadOnly       bool
	StartOn        time.Time // the date of the cell's start reading: day 1, or the move-in day in the first month
	Swap           bool      // a replacement is recorded, whole or half
	Below, High    bool
	Incomplete     bool
	PrevMissing    bool
}

func cellView(r readings.Row, c readings.Cell, month time.Time) readingCellView {
	v := readingCellView{Cell: c, Contract: r.ContractID, Room: r.RoomName, ReadOnly: r.ReadOnly != "",
		StartOn: month, Swap: c.OldFinal != nil || c.NewStart != nil}
	if r.Start.After(month) {
		v.StartOn = r.Start
	}
	v.Below = slices.Contains(c.Warnings, readings.BelowPrevious)
	v.High = slices.Contains(c.Warnings, readings.HighUnaccepted)
	v.Incomplete = slices.Contains(c.Warnings, readings.ReplacementIncomplete)
	v.PrevMissing = slices.Contains(c.Warnings, readings.PreviousMissing)
	return v
}

func rowMissing(r readings.Row) bool {
	return slices.ContainsFunc(r.Cells, func(c readings.Cell) bool { return c.Missing })
}

// readingsPage is GET /readings[?month=YYYY-MM] (FR-1, FR-2): a month outside the landlord's range is not found.
func (a *app) readingsPage(w http.ResponseWriter, r *http.Request, s session) {
	v := readingsView{LandlordID: s.landlordID}
	err := a.inTx(r.Context(), s.landlordID, s.userID, func(tx pgx.Tx) error {
		if err := tx.QueryRow(r.Context(), `SELECT name FROM landlords WHERE id = $1`, s.landlordID).Scan(&v.Name); err != nil {
			return err
		}
		rg, ok, err := readings.Months(r.Context(), tx, a.today())
		if err != nil || !ok {
			v.NeedsSetup = !ok
			return err
		}
		v.Month = rg.Open
		if q := r.URL.Query(); q.Has("month") {
			m, err := time.Parse("2006-01", q.Get("month"))
			if err != nil {
				return errNotFound
			}
			if v.Month = billing.Date(m.Year(), m.Month(), 1); v.Month.Before(rg.First) || v.Month.After(rg.Last) {
				return errNotFound
			}
		}
		if p := v.Month.AddDate(0, -1, 0); !p.Before(rg.First) {
			v.Prev = p
		}
		if n := v.Month.AddDate(0, 1, 0); !n.After(rg.Last) {
			v.Next = n
		}
		list, err := readings.List(r.Context(), tx, v.Month)
		for _, row := range list {
			if len(v.Groups) == 0 || v.Groups[len(v.Groups)-1].BuildingID != row.BuildingID {
				v.Groups = append(v.Groups, readingGroup{BuildingID: row.BuildingID, Name: row.BuildingName})
			}
			rv := readingRowView{Row: row, Missing: rowMissing(row)}
			for _, c := range row.Cells {
				rv.Cells = append(rv.Cells, cellView(row, c, v.Month))
			}
			if rv.Missing {
				v.Left++
			}
			g := &v.Groups[len(v.Groups)-1]
			g.Rows = append(g.Rows, rv)
		}
		for i := range v.Groups {
			v.Groups[i].Show = len(v.Groups) > 1
		}
		return err
	})
	switch {
	case errors.Is(err, errNotFound):
		http.NotFound(w, r)
	case err != nil:
		a.unavailable(w, r, err)
	default:
		a.render(w, http.StatusOK, pageLang(r, s), "readings.html", v)
	}
}

// homeReadings is Home's line (FR-12): the month /readings opens and how many rooms still miss a number, -1 when no contract
// needs readings that month.
func homeReadings(r *http.Request, tx pgx.Tx, today time.Time) (time.Time, int, error) {
	rg, ok, err := readings.Months(r.Context(), tx, today)
	if err != nil || !ok {
		return time.Time{}, 0, err
	}
	list, err := readings.List(r.Context(), tx, rg.Open)
	if len(list) == 0 {
		return rg.Open, -1, err
	}
	n := 0
	for _, row := range list {
		if rowMissing(row) {
			n++
		}
	}
	return rg.Open, n, err
}

// saveReply is POST /readings' JSON (SPEC-05 §3 Routes). No name, phone or ID number: ids and numbers only.
type saveReply struct {
	Status        string   `json:"status"`
	Reason        string   `json:"reason,omitempty"`
	Field         string   `json:"field,omitempty"`
	Version       int      `json:"version"`
	EditID        string   `json:"edit_id"`
	Value         *int64   `json:"value"`
	Start         *int64   `json:"start"`
	OldFinal      *int64   `json:"old_final"`
	NewStart      *int64   `json:"new_start"`
	AcceptedUsage *int64   `json:"accepted_usage"`
	Previous      *int64   `json:"previous"`
	Usage         *int64   `json:"usage"`
	Warnings      []string `json:"warnings"`
}

func replyJSON(w http.ResponseWriter, status int, v saveReply) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// readingNumber is a meter number as she types it: digits, optionally with dots between groups of three, spaces around (FR-3).
var readingNumber = regexp.MustCompile(`^(\d{1,3}(\.\d{3})+|\d{1,12})$`)

// parseReading reads one field: empty is nil; anything else must be a whole number (Save checks the range).
func parseReading(s string) (*int64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, true
	}
	if !readingNumber.MatchString(s) || len(s) > 15 {
		return nil, false
	}
	v, err := strconv.ParseInt(strings.ReplaceAll(s, ".", ""), 10, 64)
	return &v, err == nil
}

// saveReading is POST /readings: one cell (FR-9). Signed out → 401 JSON, so the script keeps her numbers and asks her to sign in.
func (a *app) saveReading(w http.ResponseWriter, r *http.Request) {
	s, err := a.session(r, false)
	switch {
	case err != nil:
		a.Logger.Error("reading not saved", "err", err)
		replyJSON(w, http.StatusServiceUnavailable, saveReply{Status: "error"})
		return
	case !s.signedIn():
		replyJSON(w, http.StatusUnauthorized, saveReply{Status: "signed_out"})
		return
	case s.admin:
		http.NotFound(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxSettingsBody)
	e := readings.Edit{ContractID: r.PostFormValue("contract"), Kind: r.PostFormValue("kind"), EditID: r.PostFormValue("edit_id"), Today: a.today()}
	m, err := time.Parse("2006-01", r.PostFormValue("month"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	e.Month = billing.Date(m.Year(), m.Month(), 1)
	if e.Version, err = strconv.Atoi(r.PostFormValue("version")); err != nil {
		replyJSON(w, http.StatusUnprocessableEntity, saveReply{Status: "invalid", Field: "version"})
		return
	}
	for _, f := range []struct {
		name string
		to   **int64
	}{{"value", &e.Value}, {"start", &e.Start}, {"old_final", &e.OldFinal}, {"new_start", &e.NewStart}, {"accept", &e.Accept}} {
		v, ok := parseReading(r.PostFormValue(f.name))
		if !ok {
			replyJSON(w, http.StatusUnprocessableEntity, saveReply{Status: "invalid", Field: f.name})
			return
		}
		*f.to = v
	}
	var res readings.Result
	err = a.inTx(r.Context(), s.landlordID, s.userID, func(tx pgx.Tx) (err error) {
		res, err = readings.Save(r.Context(), tx, e)
		return err
	})
	var re *readings.Error
	switch {
	case errors.As(err, &re) && re.Reason == readings.NotFound:
		http.NotFound(w, r)
		return
	case errors.As(err, &re):
		replyJSON(w, http.StatusUnprocessableEntity, saveReply{Status: "invalid", Field: re.Field})
		return
	case err != nil:
		a.Logger.Error("reading not saved", "err", err)
		replyJSON(w, http.StatusServiceUnavailable, saveReply{Status: "error"})
		return
	}
	c := res.Cell
	out := saveReply{Status: string(res.Status), Reason: res.Reason, Version: c.Version, EditID: c.EditID, Value: c.Value, Start: c.Start,
		OldFinal: c.OldFinal, NewStart: c.NewStart, AcceptedUsage: c.AcceptedUsage, Previous: c.Previous, Usage: c.Usage, Warnings: []string{}}
	for _, p := range c.Warnings {
		out.Warnings = append(out.Warnings, string(p))
	}
	status := http.StatusOK
	if res.Status != readings.Saved {
		status = http.StatusConflict
	}
	replyJSON(w, status, out)
}
