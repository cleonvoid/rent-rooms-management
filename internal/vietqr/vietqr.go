// Package vietqr builds the VietQR payload of a bank transfer and draws it as an SVG QR code (SPEC-09 §1, FR-9, FR-11, FR-13).
//
// The layout follows NAPAS's VietQR profile of the EMVCo merchant-presented QR as three third-party sources agree on it; it is
// unverified against the official document until SPEC-09 DEC-4's golden sample and real scans pass.
package vietqr

import (
	"errors"
	"fmt"
	"html/template"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"rsc.io/qr"
)

// ErrInvalid is returned for a transfer the payload can't carry (SPEC-09 §1 limits).
var ErrInvalid = errors.New("vietqr: invalid transfer")

// Transfer is one transfer to a bank account: a fixed amount in whole VND and a message.
type Transfer struct {
	BIN     string // the bank's 6-digit BIN
	Account string // 1 to 19 digits
	Amount  int64  // whole VND, 1 to 13 digits
	Message string // at most 25 characters of A–Z, a–z, 0–9 and space, see Message
}

var (
	binShape     = regexp.MustCompile(`^[0-9]{6}$`)
	accountShape = regexp.MustCompile(`^[0-9]{1,19}$`)
	messageShape = regexp.MustCompile(`^[A-Za-z0-9 ]{0,25}$`)
)

// tlv is one field: a 2-digit tag, a 2-digit length and the value (ASCII only, so bytes = characters).
func tlv(tag, value string) string { return fmt.Sprintf("%s%02d%s", tag, len(value), value) }

// Payload is the VietQR string for t, ending in its CRC.
func Payload(t Transfer) (string, error) {
	if !binShape.MatchString(t.BIN) || !accountShape.MatchString(t.Account) || !messageShape.MatchString(t.Message) ||
		t.Amount < 1 || t.Amount > 9_999_999_999_999 {
		return "", ErrInvalid
	}
	beneficiary := tlv("00", t.BIN) + tlv("01", t.Account)
	p := tlv("00", "01") + // payload format
		tlv("01", "12") + // dynamic: the amount is fixed
		tlv("38", tlv("00", "A000000727")+tlv("01", beneficiary)+tlv("02", "QRIBFTTA")) + // NAPAS, to an account
		tlv("53", "704") + // VND
		tlv("54", strconv.FormatInt(t.Amount, 10)) +
		tlv("58", "VN")
	if t.Message != "" {
		p += tlv("62", tlv("08", t.Message))
	}
	p += "6304"
	return p + fmt.Sprintf("%04X", crc16(p)), nil
}

// crc16 is CRC-16/CCITT-FALSE: polynomial 0x1021, initial 0xFFFF, no reflection, no final XOR.
func crc16(s string) uint16 {
	crc := uint16(0xFFFF)
	for i := range len(s) {
		crc ^= uint16(s[i]) << 8
		for range 8 {
			if crc&0x8000 != 0 {
				crc = crc<<1 ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

// plain maps each Vietnamese letter with a mark to its letter without one; đ is d.
var plain = func() map[rune]rune {
	m := map[rune]rune{'đ': 'd', 'Đ': 'D'}
	for base, marked := range map[rune]string{
		'a': "àáảãạăằắẳẵặâầấẩẫậ", 'e': "èéẻẽẹêềếểễệ", 'i': "ìíỉĩị", 'o': "òóỏõọôồốổỗộơờớởỡợ", 'u': "ùúủũụưừứửữự", 'y': "ỳýỷỹỵ",
	} {
		for _, r := range marked {
			m[r] = base
			m[unicode.ToUpper(r)] = unicode.ToUpper(base)
		}
	}
	return m
}()

// Message is the transfer message for a room's bill of month (FR-11): "<room> T<MM> <YYYY>", marks removed, characters other
// than A–Z, a–z, 0–9 and space dropped, spaces collapsed, and the room part shortened so the whole is at most 25 characters.
func Message(room string, month time.Time) string {
	var b strings.Builder
	for _, r := range room {
		if p, ok := plain[r]; ok {
			r = p
		}
		switch {
		case r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)):
			b.WriteRune(r)
		case unicode.IsSpace(r):
			b.WriteByte(' ')
		} // anything else, combining marks of a decomposed letter included, is dropped
	}
	suffix := fmt.Sprintf("T%02d %d", int(month.Month()), month.Year())
	r := strings.Join(strings.Fields(b.String()), " ")
	if limit := 25 - 1 - len(suffix); len(r) > limit {
		r = strings.TrimRight(r[:limit], " ")
	}
	if r == "" {
		return suffix
	}
	return r + " " + suffix
}

// quiet is the blank border around the code, in modules (FR-13).
const quiet = 4

// SVG draws payload as a QR code, error correction level M, with a 4-module quiet zone, as inline SVG: one path of unit squares
// on a white square, so it scans the same in light and dark mode.
func SVG(payload string) (template.HTML, error) {
	c, err := qr.Encode(payload, qr.M)
	if err != nil {
		return "", err
	}
	n := c.Size + 2*quiet
	var d strings.Builder
	for y := range c.Size {
		for x := range c.Size {
			if c.Black(x, y) {
				fmt.Fprintf(&d, "M%d %dh1v1h-1z", x+quiet, y+quiet)
			}
		}
	}
	// Only numbers and fixed text go into the markup, so it is safe to mark as HTML.
	return template.HTML(fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" shape-rendering="crispEdges" `+
		`aria-hidden="true" focusable="false"><rect width="%d" height="%d" fill="#fff"/><path fill="#000" d="%s"/></svg>`,
		n, n, n, n, d.String())), nil
}
