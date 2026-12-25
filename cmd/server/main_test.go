package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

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

// FIX-22: a stop lets a request in progress finish, then the server ends without an error.
func TestStopFinishesRequests(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	inside, release := make(chan struct{}), make(chan struct{})
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(inside)
		<-release
		io.WriteString(w, "saved")
	})}
	ended := make(chan error, 1)
	go func() { ended <- serve(ctx, srv, ln) }()
	answer := make(chan string, 1)
	go func() {
		res, err := http.Get("http://" + ln.Addr().String())
		if err != nil {
			answer <- err.Error()
			return
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		answer <- string(body)
	}()
	<-inside
	stop()
	time.Sleep(100 * time.Millisecond) // time for the stop to cut it off
	close(release)
	if got := <-answer; got != "saved" {
		t.Errorf("the request in progress got %q, want saved", got)
	}
	if err := <-ended; err != nil {
		t.Errorf("the server ended with %v", err)
	}
}
