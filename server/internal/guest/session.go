// Package guest holds the pieces of Meshery's guest mode that need no HTTP or
// provider knowledge: the signed guest cookie and, in later changes, the route
// allowlist. Keeping them free of the handlers and models packages keeps them
// small and lets each be tested alone.
package guest

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"time"
)

const (
	// CookieName is the cookie that carries a guest session.
	CookieName = "meshery-guest"

	// DefaultTTL is how long a guest session is valid.
	DefaultTTL = 24 * time.Hour

	// MinKeyLen is the shortest signing key accepted: the size of the HMAC-SHA256
	// output, so a key never carries less entropy than the tag it produces.
	MinKeyLen = sha256.Size

	idLen      = 16
	expiryLen  = 8
	payloadLen = idLen + expiryLen
)

// ErrKeyTooShort is returned by NewSigner for a key under MinKeyLen bytes.
var ErrKeyTooShort = errors.New("guest: signing key is shorter than 32 bytes")

// encoding is unpadded base64url: cookie-safe, and a value of fixed length.
// Strict makes the encoding canonical, so one session has exactly one cookie
// value and a decoded value cannot hide altered trailing bits.
var encoding = base64.RawURLEncoding.Strict()

// ID identifies a guest. It is a random version 4 UUID in its 16 byte form, so
// it converts directly to the UUID type the rest of the server uses for users
// (uuid.UUID(id)) and costs nothing to compare or copy.
type ID [idLen]byte

// Session is a verified guest session.
type Session struct {
	// ID identifies the guest. It is random, and meaningful only on this server.
	ID ID
	// Expires is the instant the session stops being valid.
	Expires time.Time
}

// Signer issues and verifies guest cookies. The cookie value is
//
//	base64url( id(16) || expiry(8, unix seconds) || HMAC-SHA256(key, id || expiry) )
//
// so there is no database, no server-side state and nothing to clean up: a
// valid tag is the proof the server issued the id. A Signer is safe for
// concurrent use.
type Signer struct {
	key []byte
	ttl time.Duration
	now func() time.Time
}

// NewSigner returns a Signer for the given key. A non-positive ttl selects
// DefaultTTL. The key is copied, so the caller may reuse its slice.
func NewSigner(key []byte, ttl time.Duration) (*Signer, error) {
	if len(key) < MinKeyLen {
		return nil, ErrKeyTooShort
	}
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	return &Signer{key: append([]byte(nil), key...), ttl: ttl, now: time.Now}, nil
}

// GenerateKey returns a random key of MinKeyLen bytes, for deployments that set
// no fixed secret. Sessions signed with it end when the process does.
func GenerateKey() ([]byte, error) {
	key := make([]byte, MinKeyLen)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	return key, nil
}

// Issue creates a new guest session and returns it with its cookie value.
func (s *Signer) Issue() (Session, string, error) {
	var buf [payloadLen + sha256.Size]byte
	if _, err := rand.Read(buf[:idLen]); err != nil {
		return Session{}, "", err
	}
	buf[6] = buf[6]&0x0f | 0x40 // version 4
	buf[8] = buf[8]&0x3f | 0x80 // RFC 4122 variant

	expires := s.now().Add(s.ttl).Truncate(time.Second)
	binary.BigEndian.PutUint64(buf[idLen:payloadLen], uint64(expires.Unix()))
	copy(buf[payloadLen:], s.tag(buf[:payloadLen]))

	return Session{ID: ID(buf[:idLen]), Expires: expires}, encoding.EncodeToString(buf[:]), nil
}

// Verify checks a cookie value and returns the session it carries. It reports
// false for anything that is malformed, forged or expired, and says no more:
// the caller treats all of those the same, as a request from a new guest.
func (s *Signer) Verify(value string) (Session, bool) {
	var buf [payloadLen + sha256.Size]byte
	if encoding.DecodedLen(len(value)) != len(buf) {
		return Session{}, false
	}
	if n, err := encoding.Decode(buf[:], []byte(value)); err != nil || n != len(buf) {
		return Session{}, false
	}
	if !hmac.Equal(buf[payloadLen:], s.tag(buf[:payloadLen])) {
		return Session{}, false
	}

	expires := time.Unix(int64(binary.BigEndian.Uint64(buf[idLen:payloadLen])), 0)
	if !s.now().Before(expires) {
		return Session{}, false
	}

	return Session{ID: ID(buf[:idLen]), Expires: expires}, true
}

// tag is the HMAC-SHA256 of the payload.
func (s *Signer) tag(payload []byte) []byte {
	mac := hmac.New(sha256.New, s.key)
	mac.Write(payload)
	return mac.Sum(nil)
}
