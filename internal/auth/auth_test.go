package auth

import (
	"regexp"
	"slices"
	"strings"
	"testing"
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
