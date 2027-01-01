package guest

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

var testKey = bytes.Repeat([]byte{0x42}, MinKeyLen)

// newTestSigner returns a Signer whose clock the test controls.
func newTestSigner(t *testing.T, key []byte, ttl time.Duration, now *time.Time) *Signer {
	t.Helper()
	s, err := NewSigner(key, ttl)
	if err != nil {
		t.Fatalf("NewSigner: %v", err)
	}
	s.now = func() time.Time { return *now }
	return s
}

func TestNewSigner(t *testing.T) {
	tests := []struct {
		name    string
		key     []byte
		wantErr error
	}{
		{"nil key", nil, ErrKeyTooShort},
		{"one byte short", make([]byte, MinKeyLen-1), ErrKeyTooShort},
		{"minimum length", make([]byte, MinKeyLen), nil},
		{"longer key", make([]byte, 64), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := NewSigner(tt.key, time.Hour); err != tt.wantErr {
				t.Fatalf("NewSigner error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestNewSignerDefaultsTTL(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	for _, ttl := range []time.Duration{0, -time.Minute} {
		s := newTestSigner(t, testKey, ttl, &now)
		session, _, err := s.Issue()
		if err != nil {
			t.Fatalf("Issue: %v", err)
		}
		if want := now.Add(DefaultTTL); !session.Expires.Equal(want) {
			t.Errorf("ttl %v: Expires = %v, want %v", ttl, session.Expires, want)
		}
	}
}

func TestNewSignerCopiesKey(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	key := bytes.Clone(testKey)
	s := newTestSigner(t, key, time.Hour, &now)
	_, value, err := s.Issue()
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}

	clear(key) // the caller reuses its slice
	if _, ok := s.Verify(value); !ok {
		t.Fatal("Verify failed after the caller changed its key slice")
	}
}

func TestGenerateKey(t *testing.T) {
	a, err := GenerateKey()
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	b, _ := GenerateKey()
	if len(a) != MinKeyLen || bytes.Equal(a, b) {
		t.Fatalf("GenerateKey gave len %d and equal keys %v", len(a), bytes.Equal(a, b))
	}
	if _, err := NewSigner(a, time.Hour); err != nil {
		t.Fatalf("a generated key must be accepted: %v", err)
	}
}

func TestIssueVerifyRoundTrip(t *testing.T) {
	now := time.Unix(1_800_000_000, 123_000_000) // sub-second part must not leak into the expiry
	s := newTestSigner(t, testKey, time.Hour, &now)

	issued, value, err := s.Issue()
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if want := time.Unix(1_800_003_600, 0); !issued.Expires.Equal(want) {
		t.Errorf("Expires = %v, want %v", issued.Expires, want)
	}
	if len(value) != 75 || strings.ContainsAny(value, "+/=") {
		t.Errorf("cookie value %q should be 75 URL-safe characters", value)
	}

	got, ok := s.Verify(value)
	if !ok {
		t.Fatal("Verify rejected a cookie it just issued")
	}
	if got.ID != issued.ID || !got.Expires.Equal(issued.Expires) {
		t.Errorf("Verify = %+v, want %+v", got, issued)
	}
}

func TestIssueGivesDistinctSessions(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	s := newTestSigner(t, testKey, time.Hour, &now)

	seenIDs, seenValues := make(map[ID]bool), make(map[string]bool)
	for range 100 {
		session, value, err := s.Issue()
		if err != nil {
			t.Fatalf("Issue: %v", err)
		}
		if seenIDs[session.ID] || seenValues[value] {
			t.Fatalf("duplicate session %x", session.ID)
		}
		seenIDs[session.ID], seenValues[value] = true, true

		// A valid version 4 UUID, so it is usable wherever the server expects one.
		if v := session.ID[6] >> 4; v != 4 {
			t.Fatalf("UUID version = %d, want 4", v)
		}
		if variant := session.ID[8] >> 6; variant != 0b10 {
			t.Fatalf("UUID variant bits = %02b, want 10", variant)
		}
	}
}

func TestVerifyExpiry(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	s := newTestSigner(t, testKey, time.Hour, &now)
	_, value, err := s.Issue()
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}

	tests := []struct {
		name  string
		later time.Duration
		want  bool
	}{
		{"just issued", 0, true},
		{"one second before expiry", time.Hour - time.Second, true},
		{"at the expiry instant", time.Hour, false},
		{"after expiry", time.Hour + time.Second, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			at := now.Add(tt.later)
			s.now = func() time.Time { return at }
			if _, ok := s.Verify(value); ok != tt.want {
				t.Errorf("Verify at +%v = %v, want %v", tt.later, ok, tt.want)
			}
		})
	}
}

func TestVerifyRejects(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	s := newTestSigner(t, testKey, time.Hour, &now)
	_, value, err := s.Issue()
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}

	other := newTestSigner(t, bytes.Repeat([]byte{0x24}, MinKeyLen), time.Hour, &now)
	_, otherValue, _ := other.Issue()

	// flip changes one character of the value, leaving its length alone.
	flip := func(i int) string {
		b := []byte(value)
		if b[i] == 'A' {
			b[i] = 'B'
		} else {
			b[i] = 'A'
		}
		return string(b)
	}

	// nonCanonical keeps every data bit and sets the two spare bits in the last
	// character. A lenient decoder reads the same bytes, so only a strict one
	// rejects it.
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	last := strings.IndexByte(alphabet, value[len(value)-1])
	nonCanonical := value[:len(value)-1] + string(alphabet[last|1])

	tests := []struct {
		name  string
		value string
	}{
		{"empty", ""},
		{"not base64", "!!!not-a-cookie!!!"},
		{"too short", value[:len(value)-1]},
		{"too long", value + "A"},
		{"padded", value + "="},
		{"id altered", flip(0)},
		{"expiry altered", flip(24)},
		{"tag altered", flip(40)},
		{"last character altered", flip(len(value) - 1)},
		{"spare trailing bits set", nonCanonical},
		{"signed with another key", otherValue},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if session, ok := s.Verify(tt.value); ok || session != (Session{}) {
				t.Errorf("Verify(%q) = %+v, %v; want a zero Session and false", tt.value, session, ok)
			}
		})
	}
}

func BenchmarkIssue(b *testing.B) {
	s, _ := NewSigner(testKey, time.Hour)
	b.ReportAllocs()
	for b.Loop() {
		if _, _, err := s.Issue(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkVerify(b *testing.B) {
	s, _ := NewSigner(testKey, time.Hour)
	_, value, _ := s.Issue()
	b.ReportAllocs()
	for b.Loop() {
		if _, ok := s.Verify(value); !ok {
			b.Fatal("Verify failed")
		}
	}
}
