// Package auth holds password hashing, generated passphrases, phone numbers and login keys (SPEC-01 DEC-1, DEC-2, DEC-5, DEC-8).
package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Argon2id cost (DEC-2). Stored in every hash, so raising it later keeps old hashes readable.
const (
	argonTime    = 2
	argonMemory  = 19456 // KiB
	argonThreads = 1
	argonKeyLen  = 32
)

// Hash returns the Argon2id PHC string of password with a fresh 16-byte salt.
func Hash(password string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	b64 := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime, argonThreads,
		b64.EncodeToString(salt), b64.EncodeToString(key))
}

// words are unaccented Vietnamese words (DEC-8): easy to read aloud and to type on any phone.
var words = strings.Fields(`
	an ba ban bao bay be ben bien binh bo bong ca cam canh cao cay chuoi chuong coc com con cua bep
	dao ghe dat den dep dia doi dong dua duong em ga gao gio go hai hang hat hoa hoc hong hop huong kem keo khe
	khoai la lan lang le linh loa long lua mai man mang may me meo mia minh moc mua muoi nam nang nga nha nhan
	nhung non nui nuoc oc ong phao phong qua quat que ram rau rong rung sach sang sao sen son song sua suoi tam tao tra
	tay thanh thom chanh thu thuyen tien tim toi tom tre trang trau trong tu tuyet vai van vang vit vuon xanh xe xoai
`)

// Passphrase returns a generated password: four random words and a two-digit number joined by hyphens, 15 to 64 characters
// of unaccented letters, digits and hyphens (DEC-1, DEC-6, DEC-8). It can't hold a phone number or be a common password.
func Passphrase() string {
	for {
		parts := make([]string, 0, 5)
		for range 4 {
			parts = append(parts, words[randInt(len(words))])
		}
		parts = append(parts, fmt.Sprintf("%02d", randInt(100)))
		if p := strings.Join(parts, "-"); len(p) >= 15 && len(p) <= 64 {
			return p
		}
	}
}

func randInt(n int) int {
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		panic(err) // crypto/rand doesn't fail on supported platforms
	}
	return int(v.Int64())
}

var (
	ErrPhone  = errors.New("not a Vietnamese mobile number")
	mobile    = regexp.MustCompile(`^0[35789][0-9]{8}$`)
	separator = strings.NewReplacer(" ", "", ".", "", "-", "", "(", "", ")", "")
)

// NormalizePhone turns a Vietnamese mobile number as people write it ("+84 912 345 678", "0912.345.678") into 0XXXXXXXXX (DEC-5).
func NormalizePhone(s string) (string, error) {
	p := separator.Replace(strings.TrimSpace(s))
	switch {
	case strings.HasPrefix(p, "+84"):
		p = "0" + p[3:]
	case strings.HasPrefix(p, "84") && len(p) == 11:
		p = "0" + p[2:]
	}
	if !mobile.MatchString(p) {
		return "", ErrPhone
	}
	return p, nil
}

// Key is the HMAC-SHA-256 of s under the server's LOGIN_KEY: how a phone number or address is stored for throttling (DEC-4).
func Key(loginKey []byte, s string) []byte {
	m := hmac.New(sha256.New, loginKey)
	m.Write([]byte(s))
	return m.Sum(nil)
}
