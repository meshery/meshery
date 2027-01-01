package guest

import (
	"errors"
	"strings"
	"testing"
)

func TestConfigNewSigner(t *testing.T) {
	long := strings.Repeat("k", MinKeyLen)

	tests := []struct {
		name          string
		cfg           Config
		wantSigner    bool
		wantGenerated bool
		wantErr       error
	}{
		{"off", Config{}, false, false, nil},
		{"off ignores a short secret", Config{Secret: "short"}, false, false, nil},
		{"on without a secret generates a key", Config{Enabled: true}, true, true, nil},
		{"on with a secret", Config{Enabled: true, Secret: long}, true, false, nil},
		{"on with a longer secret", Config{Enabled: true, Secret: long + long}, true, false, nil},
		{"on with a short secret", Config{Enabled: true, Secret: long[:MinKeyLen-1]}, false, false, ErrKeyTooShort},
		{"on with a blank secret is not unset", Config{Enabled: true, Secret: " "}, false, false, ErrKeyTooShort},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			signer, generated, err := tt.cfg.NewSigner()
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			}
			if (signer != nil) != tt.wantSigner {
				t.Fatalf("signer present = %v, want %v", signer != nil, tt.wantSigner)
			}
			if generated != tt.wantGenerated {
				t.Fatalf("generated = %v, want %v", generated, tt.wantGenerated)
			}
		})
	}
}

// Two servers given the same secret must accept each other's cookies, which is
// what makes more than one replica work. Two generated keys must not.
func TestConfigSecretIsSharedAcrossServers(t *testing.T) {
	secret := Config{Enabled: true, Secret: strings.Repeat("s", MinKeyLen)}
	a, _, err := secret.NewSigner()
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := secret.NewSigner()
	if err != nil {
		t.Fatal(err)
	}
	_, cookie, err := a.Issue()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := b.Verify(cookie); !ok {
		t.Fatal("a server with the same secret rejected the cookie")
	}

	generated := Config{Enabled: true}
	c, _, _ := generated.NewSigner()
	d, _, _ := generated.NewSigner()
	_, cookie, err = c.Issue()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := d.Verify(cookie); ok {
		t.Fatal("a server with a different generated key accepted the cookie")
	}
}
