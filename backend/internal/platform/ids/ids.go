// Package ids generates entity identifiers, opaque tokens, and booking references.
package ids

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"strings"

	"github.com/google/uuid"
)

// New returns a time-ordered UUIDv7.
func New() uuid.UUID {
	id, err := uuid.NewV7()
	if err != nil {
		panic(err) // only fails if the system random source fails
	}
	return id
}

// Token returns a 256-bit URL-safe random token and its SHA-256 hash for storage.
func Token() (token string, hash []byte) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	token = base64.RawURLEncoding.EncodeToString(b)
	return token, HashToken(token)
}

// HashToken hashes an opaque token for lookup. Tokens are never stored in plaintext.
func HashToken(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// BookingReference returns a high-entropy reference such as "HB-7K2M-Q9XD-4TRA" (60 random bits;
// 256 is a multiple of 32, so the modulo is unbiased).
func BookingReference() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	var sb strings.Builder
	sb.WriteString("HB")
	for i, v := range b {
		if i%4 == 0 {
			sb.WriteByte('-')
		}
		sb.WriteByte(crockford[int(v)%32])
	}
	return sb.String()
}

// NormalizeBookingReference upper-cases and maps ambiguous characters so user input matches.
func NormalizeBookingReference(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	return strings.NewReplacer("O", "0", "I", "1", "L", "1").Replace(s)
}

// Parse parses a UUID, returning ok=false on malformed input.
func Parse(s string) (uuid.UUID, bool) {
	id, err := uuid.Parse(s)
	if err != nil || len(s) != 36 {
		return uuid.Nil, false
	}
	return id, true
}
