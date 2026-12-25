// Package vietqr builds the VietQR payload of a bank transfer and draws it as an SVG QR code (SPEC-09 §1, FR-9, FR-11, FR-13).
package vietqr

import (
	"errors"
	"html/template"
	"time"
)

// ErrNotImplemented is returned by the C-09-001 skeleton.
var ErrNotImplemented = errors.New("vietqr: not implemented")

// ErrInvalid is returned for a transfer the payload can't carry (SPEC-09 §1 limits).
var ErrInvalid = errors.New("vietqr: invalid transfer")

// Transfer is one transfer to a bank account: a fixed amount in whole VND and a message.
type Transfer struct {
	BIN     string // the bank's 6-digit BIN
	Account string // 1 to 19 digits
	Amount  int64  // whole VND, 1 to 13 digits
	Message string // at most 25 ASCII characters, see Message
}

// Payload is the VietQR string for t, ending in its CRC.
func Payload(t Transfer) (string, error) { return "", ErrNotImplemented }

// Message is the transfer message for a room's bill of month (FR-11): "<room> T<MM> <YYYY>" in ASCII, at most 25 characters.
func Message(room string, month time.Time) string { return "" }

// SVG draws payload as a QR code, error correction level M, with a 4-module quiet zone, as inline SVG.
func SVG(payload string) (template.HTML, error) { return "", ErrNotImplemented }
