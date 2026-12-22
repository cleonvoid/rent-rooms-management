package acceptance

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/cleonvoid/rent-rooms-management/internal/admin"
	"github.com/cleonvoid/rent-rooms-management/internal/testdb"
)

// AC-8: no raw phone number, password or session token in logs or in the database, except the phone in users.phone.
func TestNoPersonalDataInLogsOrAttempts(t *testing.T) {
	s := newServer(t, opts{})
	l := s.env.NewLandlord(t)
	b := s.browser(t)
	wantStatus(t, b.login(l.Phone, "wrong-password-123"), http.StatusUnauthorized)
	wantStatus(t, b.login("+84 "+l.Phone[1:], "wrong-password-456"), http.StatusUnauthorized)
	unknown := testdb.Phone() // random: waits persist between runs (PLAN-01 §1)
	wantStatus(t, b.login(unknown, "wrong-password-789"), http.StatusUnauthorized)
	wantRedirect(t, b.login(l.Phone, l.Password), "/")
	token := b.session()
	if token == nil {
		t.Fatal("no session cookie")
	}
	secrets := map[string]string{
		"phone": l.Phone, "phone digits after 0": l.Phone[1:], "unknown phone": unknown,
		"password": l.Password, "wrong password": "wrong-password-123",
		"session token": token.Value, "client address": b.addr,
	}
	scanDatabase(t, s, secrets) // while the session exists: a reset deletes it
	newPassword, err := admin.ResetPassword(t.Context(), s.env.Owner, testdb.LoginKey, l.Phone)
	if err != nil {
		t.Fatal(err)
	}
	secrets["new password"] = newPassword
	scanDatabase(t, s, secrets)

	logs := s.logs.String()
	for what, v := range secrets {
		if strings.Contains(logs, v) {
			t.Errorf("server log contains the %s", what)
		}
	}
}

// scanDatabase searches every text and bytea column for the secrets; the phone may only be in users.phone.
func scanDatabase(t *testing.T, s *server, secrets map[string]string) {
	t.Helper()

	rows, _ := s.env.Super.Query(t.Context(), `
		SELECT table_name, column_name, data_type FROM information_schema.columns
		WHERE table_schema = 'public' AND data_type IN ('text', 'character varying', 'bytea') AND table_name <> 'goose_db_version'`)
	type column struct{ Table, Column, Type string }
	cols, err := pgx.CollectRows(rows, pgx.RowToStructByPos[column])
	if err != nil {
		t.Fatal(err)
	}
	if len(cols) == 0 {
		t.Fatal("no text columns found: schema missing")
	}
	for _, c := range cols {
		for what, v := range secrets {
			if c.Table == "users" && c.Column == "phone" && strings.Contains(what, "phone") {
				continue
			}
			id := pgx.Identifier{c.Table}.Sanitize()
			col := pgx.Identifier{c.Column}.Sanitize()
			q := fmt.Sprintf(`SELECT count(*) FROM %s WHERE strpos(%s::text, $1) > 0`, id, col)
			if c.Type == "bytea" {
				q = fmt.Sprintf(`SELECT count(*) FROM %s WHERE position(convert_to($1, 'UTF8') IN %s) > 0`, id, col)
			}
			var n int
			if err := s.env.Super.QueryRow(t.Context(), q, v).Scan(&n); err != nil {
				t.Fatalf("%s.%s: %v", c.Table, c.Column, err)
			}
			if n > 0 {
				t.Errorf("%s.%s contains the %s", c.Table, c.Column, what)
			}
		}
	}
}

// AC-8: after Admin creates, resets, disables and re-enables, no raw phone, password or token is in the log or the database
// (account_audit included), except the phones in users.phone.
func TestNoPersonalDataAfterAdminActions(t *testing.T) {
	s, a, ab := solo(t, opts{})
	l, passwords := tour(t, s, a, ab)
	secrets := map[string]string{
		"landlord phone": l.Phone, "landlord phone after 0": l.Phone[1:], "Admin phone": a.Phone,
		"Admin password": a.Password, "Admin session token": ab.session().Value, "client address": ab.addr,
	}
	for i, p := range passwords {
		secrets[fmt.Sprintf("generated password %d", i+1)] = p
	}
	scanDatabase(t, s, secrets)
	logs := s.logs.String()
	secrets["landlord name"] = l.Name
	for what, v := range secrets {
		if strings.Contains(logs, v) {
			t.Errorf("server log contains the %s", what)
		}
	}
}
