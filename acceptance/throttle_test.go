package acceptance

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/cleonvoid/rent-rooms-management/internal/admin"
	"github.com/cleonvoid/rent-rooms-management/internal/testdb"
)

const window = 15 * time.Minute // DEC-4

// AC-4: 5 failures per number in 15 minutes.
func TestPhoneLimit(t *testing.T) {
	s := newServer(t, opts{})
	l := s.env.NewLandlord(t)
	b := s.browser(t)
	for range 5 {
		wantStatus(t, b.login(l.Phone, "wrong-password-123"), http.StatusUnauthorized)
	}
	wantStatus(t, b.login(l.Phone, l.Password), http.StatusTooManyRequests)
	s.clock.Advance(window)
	wantRedirect(t, b.login(l.Phone, l.Password), "/")
}

// AC-4: 50 failures per client address in 15 minutes, across different numbers.
func TestAddressLimit(t *testing.T) {
	s := newServer(t, opts{})
	l := s.env.NewLandlord(t)
	b := s.browser(t)
	for range 50 {
		wantStatus(t, b.login(testdb.Phone(), "wrong-password-123"), http.StatusUnauthorized)
	}
	wantStatus(t, b.login(l.Phone, l.Password), http.StatusTooManyRequests)
}

// AC-4: simultaneous attempts can't get past the limit, and refused ones don't count as failures.
func TestConcurrentAttempts(t *testing.T) {
	var checks atomic.Int32
	s := newServer(t, opts{hook: func() { checks.Add(1) }})
	l := s.env.NewLandlord(t)
	b := s.browser(t)
	var unauthorized, limited atomic.Int32
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			switch b.login(l.Phone, "wrong-password-123").StatusCode {
			case http.StatusUnauthorized:
				unauthorized.Add(1)
			case http.StatusTooManyRequests:
				limited.Add(1)
			}
		})
	}
	wg.Wait()
	if checks.Load() != 5 || unauthorized.Load() != 5 || limited.Load() != 15 {
		t.Errorf("got %d password checks, %d × 401 and %d × 429; want 5, 5 and 15", checks.Load(), unauthorized.Load(), limited.Load())
	}
	s.clock.Advance(window - time.Second)
	wantStatus(t, b.login(l.Phone, l.Password), http.StatusTooManyRequests)
	s.clock.Advance(time.Second)
	wantRedirect(t, b.login(l.Phone, l.Password), "/") // one 15-minute wait, not three
}

// AC-4: the address is the IP, not IP and port.
func TestSameIPDifferentPorts(t *testing.T) {
	s := newServer(t, opts{noProxy: true})
	l := s.env.NewLandlord(t)
	b1, b2 := s.browser(t), s.browser(t) // separate transports, so separate connections and source ports
	b1.addr, b2.addr = "", ""
	for i := range 50 {
		wantStatus(t, []*browser{b1, b2}[i%2].login(testdb.Phone(), "wrong-password-123"), http.StatusUnauthorized)
	}
	wantStatus(t, b1.login(l.Phone, l.Password), http.StatusTooManyRequests)
}

// AC-4: X-Forwarded-For from anyone but the trusted proxy is ignored.
func TestForgedForwardedFor(t *testing.T) {
	s := newServer(t, opts{noProxy: true})
	l := s.env.NewLandlord(t)
	b := s.browser(t)
	for range 50 {
		b.addr = randomAddr()
		wantStatus(t, b.login(testdb.Phone(), "wrong-password-123"), http.StatusUnauthorized)
	}
	b.addr = randomAddr()
	wantStatus(t, b.login(l.Phone, l.Password), http.StatusTooManyRequests)
}

// AC-4, DEC-4: every 5th consecutive failure starts a wait that doubles up to 24 hours. Refused attempts don't extend it,
// a restart keeps it, and her signed-in session keeps working throughout.
func TestWaitGrowsAndSessionSurvives(t *testing.T) {
	s := newServer(t, opts{})
	l, phone := signedIn(t, s)
	attacker := s.browser(t)
	for round := 1; round <= 9; round++ {
		for range 5 {
			wantStatus(t, attacker.login(l.Phone, "wrong-password-123"), http.StatusUnauthorized)
		}
		wait := min(window<<(round-1), 24*time.Hour)
		s.clock.Advance(wait - time.Second)
		wantStatus(t, attacker.login(l.Phone, "wrong-password-123"), http.StatusTooManyRequests) // refused, doesn't extend the wait
		if round == 3 {
			restarted := newServer(t, opts{clock: s.clock})
			wantStatus(t, restarted.browser(t).login(l.Phone, l.Password), http.StatusTooManyRequests)
		}
		wantStatus(t, phone.get("/"), http.StatusOK)
		s.clock.Advance(time.Second)
	}
	wantRedirect(t, s.browser(t).login(l.Phone, l.Password), "/")
	for range 5 { // the correct password cleared the count: the next 5 failures start a 15-minute wait again
		wantStatus(t, attacker.login(l.Phone, "wrong-password-123"), http.StatusUnauthorized)
	}
	s.clock.Advance(window - time.Second)
	wantStatus(t, s.browser(t).login(l.Phone, l.Password), http.StatusTooManyRequests)
	s.clock.Advance(time.Second)
	wantRedirect(t, s.browser(t).login(l.Phone, l.Password), "/")
}

// AC-4, DEC-4: an owner reset ends the wait at once.
func TestResetClearsWait(t *testing.T) {
	s := newServer(t, opts{})
	l := s.env.NewLandlord(t)
	b := s.browser(t)
	for range 5 {
		wantStatus(t, b.login(l.Phone, "wrong-password-123"), http.StatusUnauthorized)
	}
	wantStatus(t, b.login(l.Phone, l.Password), http.StatusTooManyRequests)
	pw, err := admin.ResetPassword(t.Context(), s.env.Owner, testdb.LoginKey, l.Phone)
	if err != nil {
		t.Fatal(err)
	}
	wantRedirect(t, b.login(l.Phone, pw), "/")
}

// AC-4, DEC-4: an unknown number gets exactly the same responses (status, Retry-After, page), so waits don't reveal which
// numbers have an account.
func TestUnknownNumberWaitsTheSame(t *testing.T) {
	s := newServer(t, opts{})
	known := s.env.NewLandlord(t).Phone
	unknown := testdb.Phone()
	sequence := func(phone string) []string {
		b := s.browser(t)
		var got []string
		try := func() {
			r := b.login(phone, "wrong-password-123")
			// The page may show back the number its own user typed; nothing else may differ.
			got = append(got, fmt.Sprintf("%d|%s|%s", r.StatusCode, r.Header.Get("Retry-After"), strings.ReplaceAll(r.body, phone, "")))
		}
		for round := 1; round <= 3; round++ {
			for range 5 {
				try()
			}
			s.clock.Advance(window<<(round-1) - time.Second)
			try()
			s.clock.Advance(time.Second)
		}
		return got
	}
	k, u := sequence(known), sequence(unknown)
	for i := range k {
		if k[i] != u[i] {
			t.Errorf("response %d differs:\nregistered: %.300s\nunknown:    %.300s", i+1, k[i], u[i])
		}
	}
	if !strings.HasPrefix(k[5], "429|") {
		t.Errorf("6th response = %.40s, want 429 (the first wait did not start)", k[5])
	}
}

// AC-17: five failed confirmations start the DEC-4 wait for the Admin's number; the Admin's session and the landlord are untouched.
func TestFailedConfirmationsWaitOnAdminNumber(t *testing.T) {
	s, a, ab := solo(t, opts{})
	l := s.env.NewLandlord(t)
	for range 5 {
		wantStatus(t, ab.confirm(l.ID, "reset-password", a.Password+"x"), http.StatusUnauthorized)
	}
	wantStatus(t, ab.confirm(l.ID, "reset-password", a.Password), http.StatusTooManyRequests)
	wantStatus(t, s.browser(t).login(a.Phone, a.Password), http.StatusTooManyRequests)
	wantStatus(t, ab.get("/admin"), http.StatusOK)
	if n := countRows(t, s.env, `SELECT count(*) FROM login_waits`); n != 1 {
		t.Errorf("%d login_waits rows, want 1 (the Admin's only)", n)
	}
	wantRedirect(t, s.browser(t).login(l.Phone, l.Password), "/")
}

// AC-17, FR-11: failed confirmations count against the client address too.
func TestFailedConfirmationsCountForAddress(t *testing.T) {
	s, a, ab := solo(t, opts{})
	l := s.env.NewLandlord(t)
	for range 4 {
		wantStatus(t, ab.confirm(l.ID, "disable", a.Password+"x"), http.StatusUnauthorized)
	}
	b := s.browser(t)
	b.addr = ab.addr
	for range 46 {
		wantStatus(t, b.login(testdb.Phone(), "wrong-password-123"), http.StatusUnauthorized)
	}
	wantStatus(t, b.login(l.Phone, l.Password), http.StatusTooManyRequests)
}

// DEC-4, review of C-01-005: a reset that runs while the 5th failure is being checked leaves no wait behind it; the count it
// cleared isn't restored, so the new password signs in at once.
func TestResetDuringFifthFailureLeavesNoWait(t *testing.T) {
	env := testdb.Open(t)
	l := env.NewLandlord(t)
	var checks atomic.Int32
	var newPassword string
	s := newServer(t, opts{hook: func() {
		if checks.Add(1) == 5 {
			var err error
			if newPassword, err = admin.ResetPassword(t.Context(), env.Owner, testdb.LoginKey, l.Phone); err != nil {
				t.Errorf("reset: %v", err)
			}
		}
	}})
	b := s.browser(t)
	for range 4 {
		wantStatus(t, b.login(l.Phone, "wrong-password-123"), http.StatusUnauthorized)
	}
	wantStatus(t, b.login(l.Phone, l.Password), http.StatusUnauthorized) // the reset raced it: the old password no longer counts
	if newPassword == "" {
		t.Fatal("the reset did not run during the 5th check")
	}
	wantRedirect(t, s.browser(t).login(l.Phone, newPassword), "/")
}

// DEC-4, review of C-01-005: the wait starts when the 5th failure is decided, not when its request arrived, so a slow
// password check doesn't shorten it.
func TestWaitStartsAfterTheCheck(t *testing.T) {
	var checks atomic.Int32
	var s *server
	s = newServer(t, opts{hook: func() {
		if checks.Add(1) == 5 {
			s.clock.Advance(2 * time.Second) // a slow check
		}
	}})
	phone := testdb.Phone()
	b := s.browser(t)
	for range 5 {
		wantStatus(t, b.login(phone, "wrong-password-123"), http.StatusUnauthorized)
	}
	r := b.login(phone, "wrong-password-123")
	wantStatus(t, r, http.StatusTooManyRequests)
	if got := r.Header.Get("Retry-After"); got != "900" {
		t.Errorf("Retry-After %s right after the 5th failure, want 900", got)
	}
}

// FIX-14: sign-ins waiting for their password check leave database connections for the pages.
func TestSignInsLeaveConnections(t *testing.T) {
	cfg := must[*pgxpool.Config](t, "config")(pgxpool.ParseConfig(testdb.Open(t).AppURL))
	cfg.MaxConns = 6
	pool := must[*pgxpool.Pool](t, "pool")(pgxpool.NewWithConfig(t.Context(), cfg))
	t.Cleanup(pool.Close)
	var slow atomic.Bool
	release := make(chan struct{})
	s := newServer(t, opts{pool: pool, hook: func() {
		if slow.Load() {
			<-release
		}
	}})
	_, b := signedIn(t, s)
	slow.Store(true)
	var wg sync.WaitGroup
	for range 12 {
		x := s.browser(t)
		wg.Go(func() { x.login(testdb.Phone(), "wrong-password-123") })
	}
	time.Sleep(700 * time.Millisecond) // time for all of them to take what they can
	done := make(chan struct{})
	go func() { defer close(done); b.get("/buildings") }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Error("a page waits for the sign-ins")
	}
	close(release)
	<-done
	wg.Wait()
}

// FIX-24: a phone number that reads like another client's address takes no lock of that client, so two can't block each other.
func TestSignInLocksDontCross(t *testing.T) {
	s := newServer(t, opts{})
	x, y := s.browser(t), s.browser(t)
	for range 40 {
		var wg sync.WaitGroup
		var rx, ry resp
		wg.Go(func() { rx = x.login(y.addr, "wrong-password-123") })
		wg.Go(func() { ry = y.login(x.addr, "wrong-password-123") })
		wg.Wait()
		if rx.StatusCode == http.StatusServiceUnavailable || ry.StatusCode == http.StatusServiceUnavailable {
			t.Fatalf("status %d and %d: the two sign-ins blocked each other", rx.StatusCode, ry.StatusCode)
		}
	}
}
