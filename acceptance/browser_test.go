package acceptance

// The readings screen in a real browser: headless Chrome driven over its debugging pipe, so it needs no dependency. Skipped
// when Chrome isn't installed (RR_CHROME names another path).

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// tab is one page of a headless Chrome.
type tab struct {
	t       *testing.T
	in      io.Writer
	out     *bufio.Reader
	id      int
	session string
}

func chromePath() string {
	if p := os.Getenv("RR_CHROME"); p != "" {
		return p
	}
	for _, p := range []string{"google-chrome", "chromium", "chromium-browser"} {
		if p, err := exec.LookPath(p); err == nil {
			return p
		}
	}
	if p := "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"; runtime.GOOS == "darwin" {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func openTab(t *testing.T) *tab {
	t.Helper()
	path := chromePath()
	if path == "" {
		t.Skip("Chrome is not installed: static/readings.js is not checked")
	}
	toR, toW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	fromR, fromW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(path, "--headless=new", "--remote-debugging-pipe", "--ignore-certificate-errors", "--no-first-run",
		"--disable-gpu", "--user-data-dir="+t.TempDir(), "about:blank")
	cmd.ExtraFiles = []*os.File{toR, fromW} // Chrome reads commands on fd 3 and answers on fd 4
	if err := cmd.Start(); err != nil {
		t.Fatalf("blocked: start Chrome: %v", err)
	}
	toR.Close()
	fromW.Close()
	_ = fromR.SetReadDeadline(time.Now().Add(time.Minute)) // a hung browser fails the test instead of blocking it
	b := &tab{t: t, in: toW, out: bufio.NewReader(fromR)}
	t.Cleanup(func() { // before TempDir's own cleanup, which needs Chrome gone
		b.session = ""
		_, _ = io.WriteString(toW, `{"id":0,"method":"Browser.close"}`+"\x00")
		kill := time.AfterFunc(5*time.Second, func() { _ = cmd.Process.Kill() })
		_ = cmd.Wait()
		kill.Stop()
		toW.Close()
		fromR.Close()
	})
	var target struct{ TargetID string }
	b.call("Target.createTarget", map[string]any{"url": "about:blank"}, &target)
	var attached struct{ SessionID string }
	b.call("Target.attachToTarget", map[string]any{"targetId": target.TargetID, "flatten": true}, &attached)
	b.session = attached.SessionID
	return b
}

// call sends one command and waits for its answer, skipping events.
func (b *tab) call(method string, params, result any) {
	b.t.Helper()
	b.id++
	msg := map[string]any{"id": b.id, "method": method, "params": params}
	if b.session != "" {
		msg["sessionId"] = b.session
	}
	raw, err := json.Marshal(msg)
	if err != nil {
		b.t.Fatal(err)
	}
	if _, err := b.in.Write(append(raw, 0)); err != nil {
		b.t.Fatalf("%s: %v", method, err)
	}
	for {
		raw, err := b.out.ReadBytes(0)
		if err != nil {
			b.t.Fatalf("%s: %v", method, err)
		}
		var r struct {
			ID     int
			Result json.RawMessage
			Error  *struct{ Message string }
		}
		if err := json.Unmarshal(raw[:len(raw)-1], &r); err != nil {
			b.t.Fatalf("%s: %v", method, err)
		}
		if r.ID != b.id {
			continue
		}
		if r.Error != nil {
			b.t.Fatalf("%s: %s", method, r.Error.Message)
		}
		if result != nil {
			if err := json.Unmarshal(r.Result, result); err != nil {
				b.t.Fatalf("%s: %v", method, err)
			}
		}
		return
	}
}

// eval runs a JavaScript expression in the page and returns its value as text.
func (b *tab) eval(js string) string {
	b.t.Helper()
	var r struct {
		Result           struct{ Value any }
		ExceptionDetails json.RawMessage
	}
	b.call("Runtime.evaluate", map[string]any{"expression": "String(" + js + ")", "returnByValue": true}, &r)
	if r.ExceptionDetails != nil {
		return "exception: " + string(r.ExceptionDetails) // the page is still loading, or the script is wrong: until shows it
	}
	s, _ := r.Result.Value.(string)
	return s
}

// until waits for a JavaScript expression to give want.
func (b *tab) until(what, js, want string) {
	b.t.Helper()
	var got string
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if got = b.eval(js); got == want {
			return
		}
	}
	b.t.Fatalf("%s: %s = %.300q, want %q", what, js, got, want)
}

// A number typed without a signal stays on the device over a reload, is sent again, and is saved once even when the reply to
// the save is lost (SPEC-05 FR-9 to FR-11).
func TestReadingsScriptKeepsUnsentNumber(t *testing.T) {
	b := openTab(t)
	s := newServer(t, opts{})
	l := s.env.NewLandlord(t)
	var p, p2 cellRef
	committed(t, s.env, l, func(tx pgx.Tx) {
		house, _ := meteredHouse(t, tx, l)
		p, p2 = existingRoom(t, tx, l, house, "P1", 1100), existingRoom(t, tx, l, house, "P2", 2100)
		mon(t, tx, l, p, "2027-01-01", 1200)
		mon(t, tx, l, p2, "2027-01-01", 2200)
	})
	signIn := s.browser(t)
	wantRedirect(t, signIn.login(l.Phone, l.Password), "/")

	const down, replyLost, up = 0, 1, 2
	var signal, posts atomic.Int32 // the network between the phone and the server, for saves only
	front := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/readings" {
			posts.Add(1)
			switch signal.Load() {
			case down:
				panic(http.ErrAbortHandler)
			case replyLost:
				s.Config.Handler.ServeHTTP(httptest.NewRecorder(), r)
				panic(http.ErrAbortHandler)
			}
		}
		s.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(front.Close)
	savedIn := func(c cellRef) string {
		return readOne[string](t, s.env, l, `SELECT coalesce(string_agg(r.value || ' v' || r.version, ','), 'none') FROM readings r
			JOIN meters m ON m.id = r.meter_id WHERE r.contract_id = $1 AND r.type = 'monthly' AND r.period = '2027-02-01' AND m.kind = 'electricity'`, c.contract)
	}
	saved := func() string { return savedIn(p) }

	b.call("Network.setCookie", map[string]any{"name": sessionCookie, "value": signIn.session().Value, "url": front.URL, "secure": true, "httpOnly": true, "path": "/"}, nil)
	open := func() { b.call("Page.navigate", map[string]any{"url": front.URL + "/readings?month=2027-02"}, nil) }
	inputOf := func(c cellRef) string {
		return `document.querySelector('[data-cell="` + c.contract + ` electricity"] [data-input]')`
	}
	input := inputOf(p)
	const (
		pending = `document.readyState === "complete" && !document.querySelector("[data-pending]").hidden`
		kept    = `Object.keys(localStorage).filter(k => k.startsWith("rr-readings:")).length`
	)
	open()
	b.until("page loaded", `document.readyState + " " + !!`+input, "complete true")
	b.eval(input + ".focus()")
	b.call("Input.insertText", map[string]any{"text": "1250"}, nil)
	b.eval(input + ".blur()")
	b.until("typed without a signal", pending, "true")
	if got := saved(); got != "none" {
		t.Fatalf("saved without a signal: %s", got)
	}

	b.eval(`window.beforeReload = true`)
	open()
	b.until("after a reload the number is still there", `!window.beforeReload && document.readyState === "complete" && `+input+`.value`, "1250")
	b.until("and marked unsaved", pending, "true")

	signal.Store(replyLost)
	sent := posts.Load()
	online := func() { b.eval(`window.dispatchEvent(new Event("online"))`) }
	for end := time.Now().Add(10 * time.Second); saved() == "none" && time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		online()
	}
	if got := saved(); got != "1250 v1" {
		t.Fatalf("the signal is back: saved %q after %d more tries, want 1250 v1", got, posts.Load()-sent)
	}
	b.until("the reply was lost, so the device copy stays", kept, "1")

	signal.Store(up)
	b.until("sent again and confirmed", `(window.dispatchEvent(new Event("online")), `+kept+`)`, "0")
	b.until("no longer marked unsaved", `document.querySelector("[data-pending]").hidden`, "true")
	if got := saved(); got != "1250 v1" {
		t.Errorf("after the lost reply: saved %q, want 1250 v1 (once)", got)
	}

	// The storage fills up while a number restored after a reload still waits: both are sent without another reload (FIX-03).
	typeIn := func(c cellRef, v string) {
		b.eval(inputOf(c) + ".focus()")
		b.eval(inputOf(c) + ".select()")
		b.call("Input.insertText", map[string]any{"text": v}, nil)
		b.eval(inputOf(c) + ".blur()")
	}
	signal.Store(down)
	typeIn(p, "1260")
	b.until("waiting again", pending, "true")
	b.eval(`window.beforeReload = true`)
	open()
	b.until("restored", `!window.beforeReload && document.readyState === "complete" && `+input+`.value`, "1260")
	b.eval(`void (Storage.prototype.setItem = function () { throw new Error("full"); })`)
	typeIn(p2, "2250")
	b.until("she is told", `document.querySelector("[data-storage-alert]").hidden`, "false")
	signal.Store(up)
	b.until("nothing waits", `(window.dispatchEvent(new Event("online")), document.querySelector("[data-pending]").hidden)`, "true")
	if a, c := saved(), savedIn(p2); a != "1260 v2" || c != "2250 v1" {
		t.Errorf("after the storage filled up: P1 %q, P2 %q; want 1260 v2 and 2250 v1", a, c)
	}
	if strings.Contains(s.logs.String(), "level=ERROR") {
		t.Errorf("server errors: %s", s.logs.String())
	}
}
