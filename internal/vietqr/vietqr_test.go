package vietqr_test

// SPEC-09 AC-1, AC-2, AC-9 (C-09-001, green in C-09-004). The expected payloads were computed by an independent script on
// 2026-12-25 (CRC-16/CCITT-FALSE, whose check value for "123456789" is 29B1). The account numbers are invented.

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cleonvoid/rent-rooms-management/internal/billing"
	"github.com/cleonvoid/rent-rooms-management/internal/vietqr"
)

// AC-1: the TLV layout and CRC of SPEC-09 §1, exactly.
func TestPayload(t *testing.T) {
	for _, c := range []struct {
		in   vietqr.Transfer
		want string
	}{
		{vietqr.Transfer{BIN: "970436", Account: "0123456789", Amount: 1_500_000, Message: "Q1 T01 2027"},
			"00020101021238540010A00000072701240006970436011001234567890208QRIBFTTA5303704540715000005802VN62150811Q1 T01 202763044F0B"},
		{vietqr.Transfer{BIN: "970407", Account: "9876543210", Amount: 900_000, Message: "Q1 T01 2027"},
			"00020101021238540010A00000072701240006970407011098765432100208QRIBFTTA530370454069000005802VN62150811Q1 T01 20276304F48E"},
	} {
		got, err := vietqr.Payload(c.in)
		if err != nil || got != c.want {
			t.Errorf("Payload(%+v):\n got %q, %v\nwant %q", c.in, got, err, c.want)
		}
	}
	ok := vietqr.Transfer{BIN: "970436", Account: "0123456789", Amount: 1, Message: "Q1 T01 2027"}
	for what, bad := range map[string]func(*vietqr.Transfer){
		"amount 0":            func(x *vietqr.Transfer) { x.Amount = 0 },
		"negative amount":     func(x *vietqr.Transfer) { x.Amount = -5 },
		"14-digit amount":     func(x *vietqr.Transfer) { x.Amount = 10_000_000_000_000 },
		"5-digit BIN":         func(x *vietqr.Transfer) { x.BIN = "97043" },
		"BIN with a letter":   func(x *vietqr.Transfer) { x.BIN = "97043A" },
		"empty account":       func(x *vietqr.Transfer) { x.Account = "" },
		"20-digit account":    func(x *vietqr.Transfer) { x.Account = strings.Repeat("1", 20) },
		"account with a dash": func(x *vietqr.Transfer) { x.Account = "0123-456" },
		"26-character note":   func(x *vietqr.Transfer) { x.Message = strings.Repeat("A", 26) },
		"accented note":       func(x *vietqr.Transfer) { x.Message = "Phòng 1" },
	} {
		x := ok
		bad(&x)
		if _, err := vietqr.Payload(x); !errors.Is(err, vietqr.ErrInvalid) {
			t.Errorf("%s: got %v, want ErrInvalid", what, err)
		}
	}
	if _, err := vietqr.Payload(ok); err != nil {
		t.Errorf("1 đ: %v", err)
	}
}

// AC-2 (DEC-4): our payload against a real bank app's VietQR, decoded once from the owner's screenshot.
func TestPayloadGolden(t *testing.T) {
	t.Skip("DEC-4: no real VietQR sample yet; AC-2 stays open until the owner sends one")
}

// AC-9: the transfer message of FR-11.
func TestMessage(t *testing.T) {
	dec, jan := billing.Date(2026, time.December, 1), billing.Date(2027, time.January, 1)
	for _, c := range []struct {
		room  string
		month time.Time
		want  string
	}{
		{"P.101 Tầng 2", dec, "P101 Tang 2 T12 2026"},
		{"Q1", jan, "Q1 T01 2027"},
		{"Phòng Đôi", jan, "Phong Doi T01 2027"},
		{"  A   –  B  ", jan, "A B T01 2027"},
		{"Phòng rất dài ở cuối dãy nhà số hai", dec, "Phong rat dai o T12 2026"}, // room part cut to 16, trailing space dropped
		{"★", jan, "T01 2027"},
	} {
		got := vietqr.Message(c.room, c.month)
		if got != c.want {
			t.Errorf("Message(%q, %s) = %q, want %q", c.room, c.month.Format("2006-01"), got, c.want)
		}
		if len(got) > 25 {
			t.Errorf("Message(%q): %d characters, want at most 25", c.room, len(got))
		}
	}
}

// FR-13: an inline SVG, the same for the same payload, different for another.
func TestSVG(t *testing.T) {
	p := "00020101021238540010A00000072701240006970436011001234567890208QRIBFTTA5303704540715000005802VN62150811Q1 T01 202763044F0B"
	a, err := vietqr.SVG(p)
	if err != nil {
		t.Fatalf("SVG: %v", err)
	}
	b, _ := vietqr.SVG(p)
	c, _ := vietqr.SVG(strings.Replace(p, "1500000", "1500001", 1))
	if !strings.HasPrefix(string(a), "<svg") || !strings.Contains(string(a), "viewBox=") || a != b || a == c {
		t.Errorf("SVG: not a stable inline SVG of its payload: %.80q", a)
	}
	if strings.Contains(string(a), "http") && !strings.Contains(string(a), `xmlns="http://www.w3.org/2000/svg"`) {
		t.Error("SVG refers to another host")
	}
}
