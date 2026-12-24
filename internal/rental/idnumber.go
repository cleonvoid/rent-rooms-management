package rental

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"unicode/utf8"
)

// keyVersion is the first byte of every sealed value, so a second key can be added later (SPEC-04 DEC-1).
const keyVersion = 1

// Key opens and seals ID numbers (SPEC-04 §3, DEC-1): AES-256-GCM with a random nonce, one version byte before it.
type Key struct {
	aead cipher.AEAD
	mac  []byte // fingerprints New contract requests (migration 6); derived, so it never equals the cipher key
}

// ParseKey reads ID_KEY: 64 hex characters (32 bytes). The error never repeats the key.
func ParseKey(hexKey string) (Key, error) {
	raw, err := hex.DecodeString(hexKey)
	if err != nil || len(raw) != 32 {
		return Key{}, errors.New("ID_KEY must be 64 hex characters (openssl rand -hex 32)")
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return Key{}, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return Key{}, err
	}
	h := hmac.New(sha256.New, raw)
	h.Write([]byte("rentrooms request fingerprint v1"))
	return Key{aead: aead, mac: h.Sum(nil)}, nil
}

// fingerprint is an HMAC of a request's content, safe to store although the content holds an ID number.
func (k Key) fingerprint(content []byte) ([]byte, error) {
	if k.mac == nil {
		return nil, errors.New("no ID key")
	}
	h := hmac.New(sha256.New, k.mac)
	h.Write(content)
	return h.Sum(nil), nil
}

// NormalizeID removes spaces, upper-cases letters and accepts 6 to 20 ASCII letters or digits: a citizen ID (12 digits), an
// old ID (9) or a passport number.
func NormalizeID(s string) (string, error) {
	id := strings.ToUpper(strings.Join(strings.Fields(s), ""))
	if len(id) < 6 || len(id) > 20 {
		return "", &Error{Reason: InvalidInput, Field: "id_number"}
	}
	for _, r := range id {
		if (r < '0' || r > '9') && (r < 'A' || r > 'Z') {
			return "", &Error{Reason: InvalidInput, Field: "id_number"}
		}
	}
	return id, nil
}

// aad binds a sealed value to its row, so one copied to another tenant or landlord fails to open.
func aad(landlordID, tenantID string) []byte { return []byte(landlordID + "/" + tenantID) }

// Seal encrypts a normalized ID number for one tenant row: version ‖ nonce ‖ ciphertext ‖ tag.
func (k Key) Seal(landlordID, tenantID, id string) ([]byte, error) {
	if k.aead == nil {
		return nil, errors.New("no ID key")
	}
	return k.aead.Seal([]byte{keyVersion}, nil, []byte(id), aad(landlordID, tenantID)), nil
}

// Open decrypts what Seal made for the same row and key; anything else is Unreadable.
func (k Key) Open(landlordID, tenantID string, sealed []byte) (string, error) {
	if k.aead == nil || len(sealed) < 1 || sealed[0] != keyVersion {
		return "", &Error{Reason: Unreadable}
	}
	plain, err := k.aead.Open(nil, nil, sealed[1:], aad(landlordID, tenantID))
	if err != nil {
		return "", &Error{Reason: Unreadable}
	}
	return string(plain), nil
}

// Mask shows only the last 4 characters: "••••••••1234".
func Mask(id string) string {
	n := utf8.RuneCountInString(id)
	if n <= 4 {
		return strings.Repeat("•", n)
	}
	return strings.Repeat("•", n-4) + id[len(id)-4:]
}
