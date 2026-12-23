package rental

import "crypto/cipher"

// Key opens and seals ID numbers (SPEC-04 §3, DEC-1): AES-256-GCM, one version byte before the nonce.
type Key struct {
	aead cipher.AEAD
}

// ParseKey reads ID_KEY: 64 hex characters (32 bytes).
func ParseKey(hexKey string) (Key, error) { return Key{}, ErrNotImplemented }

// NormalizeID removes spaces, upper-cases letters and accepts 6 to 20 letters or digits.
func NormalizeID(s string) (string, error) { return "", ErrNotImplemented }

// Seal encrypts a normalized ID number for one tenant row; the landlord and tenant ids are additional data.
func (k Key) Seal(landlordID, tenantID, id string) ([]byte, error) { return nil, ErrNotImplemented }

// Open decrypts what Seal made for the same row; anything else is Unreadable.
func (k Key) Open(landlordID, tenantID string, sealed []byte) (string, error) {
	return "", ErrNotImplemented
}

// Mask shows only the last 4 characters: "••••••••1234".
func Mask(id string) string { return "" }
