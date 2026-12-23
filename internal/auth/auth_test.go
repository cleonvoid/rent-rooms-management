package auth

import (
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestNormalizePhone(t *testing.T) {
	for in, want := range map[string]string{
		"0912345678": "0912345678", "+84 912 345 678": "0912345678", "84912345678": "0912345678",
		"0912.345.678": "0912345678", "(+84) 39-123-4567": "0391234567", " 0708 123 456 ": "0708123456",
	} {
		if got, err := NormalizePhone(in); got != want || err != nil {
			t.Errorf("NormalizePhone(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "0212345678", "091234567", "09123456789", "+1 912 345 678", "0912abc678", "840912345678"} {
		if got, err := NormalizePhone(in); err == nil {
			t.Errorf("NormalizePhone(%q) = %q, want an error", in, got)
		}
	}
}

func TestPassphraseRules(t *testing.T) {
	allowed := regexp.MustCompile(`^[a-z0-9-]{15,64}$`)
	seen := map[string]bool{}
	for range 1000 {
		p := Passphrase()
		if !allowed.MatchString(p) {
			t.Fatalf("passphrase %q: want 15-64 unaccented letters, digits and hyphens", p)
		}
		seen[p] = true
	}
	if len(seen) < 990 {
		t.Errorf("%d different passphrases in 1000, want nearly all", len(seen))
	}
	if d := slices.Compact(slices.Sorted(slices.Values(words))); len(d) != len(words) {
		t.Errorf("word list has duplicates: %d unique of %d", len(d), len(words))
	}
}

func TestHashFormat(t *testing.T) {
	h1, h2 := Hash("mua-xuan-ca-phe-42"), Hash("mua-xuan-ca-phe-42")
	if !strings.HasPrefix(h1, "$argon2id$v=19$m=19456,t=2,p=1$") || len(strings.Split(h1, "$")) != 6 {
		t.Errorf("hash %q: want a PHC string with DEC-2's parameters", h1)
	}
	if h1 == h2 {
		t.Error("two hashes of one password are equal: the salt is not random")
	}
}

func TestVerify(t *testing.T) {
	h := Hash("mua-xuan-ca-phe-42")
	if !Verify(h, "mua-xuan-ca-phe-42") || Verify(h, "mua-xuan-ca-phe-43") || Verify("garbage", "") || Verify(h[:len(h)-4], "mua-xuan-ca-phe-42") {
		t.Error("Verify accepts a wrong password or a broken hash, or rejects the right one")
	}
}

func TestWait(t *testing.T) {
	for failures, want := range map[int]time.Duration{1: 0, 4: 0, 5: 15 * time.Minute, 6: 0, 10: 30 * time.Minute,
		35: 16 * time.Hour, 40: 24 * time.Hour, 500: 24 * time.Hour} {
		if got := Wait(failures); got != want {
			t.Errorf("Wait(%d) = %v, want %v", failures, got, want)
		}
	}
}

func TestClientAddr(t *testing.T) {
	cases := []struct{ remote, xff, proxy, want string }{
		{"10.0.0.5:1234", "", "", "10.0.0.5"},
		{"10.0.0.5:1234", "1.2.3.4", "", "10.0.0.5"},                  // no trusted proxy: header ignored
		{"10.0.0.5:1234", "1.2.3.4", "127.0.0.1", "10.0.0.5"},         // not from the proxy: ignored
		{"127.0.0.1:999", "6.6.6.6, 1.2.3.4", "127.0.0.1", "1.2.3.4"}, // the proxy appends the last entry
		{"127.0.0.1:999", "not-an-ip", "127.0.0.1", "127.0.0.1"},
		{"[2001:db8:1:2:3:4:5:6]:443", "", "", "2001:db8:1:2::/64"},
		{"[::ffff:10.0.0.5]:1", "", "", "10.0.0.5"},
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		if c.xff != "" {
			r.Header.Set("X-Forwarded-For", c.xff)
		}
		if got := ClientAddr(r, c.proxy); got != c.want {
			t.Errorf("ClientAddr(%s, xff %q, proxy %q) = %q, want %q", c.remote, c.xff, c.proxy, got, c.want)
		}
	}
}
