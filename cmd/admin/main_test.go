package main

import (
	"os"
	"strings"
	"testing"
)

// FIX-26: a connection string that can't be read is refused without showing any of it: it holds the owner's password.
func TestBadDatabaseURLStaysPrivate(t *testing.T) {
	args := os.Args
	t.Cleanup(func() { os.Args = args })
	os.Args = []string{"admin", "migrate"}
	for _, bad := range []string{"postgres://owner:a@s3cret@localhost:x/rentrooms", "host=localhost port=x password = s3cret"} {
		t.Setenv("OWNER_DATABASE_URL", bad)
		err := run()
		if err == nil || strings.Contains(err.Error(), "s3cret") || !strings.Contains(err.Error(), "OWNER_DATABASE_URL") {
			t.Errorf("got %v, want an error that names OWNER_DATABASE_URL and shows no password", err)
		}
	}
}
