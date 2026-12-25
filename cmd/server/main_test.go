package main

import (
	"strings"
	"testing"

	"github.com/cleonvoid/rent-rooms-management/internal/testdb"
)

// SPEC-09 AC-18 (C-09-001, green in C-09-006): PUBLIC_URL that isn't an absolute http(s) URL stops the server at start.
func TestServerConfig(t *testing.T) {
	t.Setenv("LOGIN_KEY", strings.Repeat("k", 32))
	t.Setenv("ID_KEY", testdb.IDKey)
	t.Setenv("APP_DATABASE_URL", "postgres://app:x@127.0.0.1:1/rentrooms_test?sslmode=disable")
	t.Setenv("ADDR", "no-such-address:x") // if the check is missing, listening fails at once instead of serving
	for _, bad := range []string{"foo", "ftp://x.test", "https://", "/relative", "/",
		"https://x.test?a=1", "https://x.test/#f", "https://u:p@x.test", "https://x.test?"} {
		t.Setenv("PUBLIC_URL", bad)
		if err := run(); err == nil || !strings.Contains(err.Error(), "PUBLIC_URL") {
			t.Errorf("PUBLIC_URL=%q: got %v, want an error naming PUBLIC_URL", bad, err)
		}
	}
}
