package utils

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setTestBase64Key(t *testing.T, seed byte) {
	t.Helper()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i) + seed
	}
	t.Setenv(EnvDatastoreEncryptionKey, base64.StdEncoding.EncodeToString(key))
	t.Setenv(EnvDatastoreEncryptionKeyFile, "")
}

func TestAtRestEncryptionDisabledByDefault(t *testing.T) {
	t.Setenv(EnvDatastoreEncryptionKey, "")
	t.Setenv(EnvDatastoreEncryptionKeyFile, "")

	if AtRestEncryptionEnabled() {
		t.Fatal("expected AtRestEncryptionEnabled() to be false when no key is set")
	}
	if err := ValidateAtRestEncryptionConfig(); err != nil {
		t.Fatalf("ValidateAtRestEncryptionConfig: %v", err)
	}
	got, err := EncryptAtRest("secret-token")
	if err != nil {
		t.Fatalf("EncryptAtRest: %v", err)
	}
	if got != "secret-token" {
		t.Fatalf("expected plaintext unchanged when disabled, got %q", got)
	}
	dec, err := DecryptAtRest("secret-token")
	if err != nil || dec != "secret-token" {
		t.Fatalf("DecryptAtRest plaintext: got (%q, %v)", dec, err)
	}
}

func TestAtRestEncryptionRoundTrip(t *testing.T) {
	setTestBase64Key(t, 1)

	if !AtRestEncryptionEnabled() {
		t.Fatal("expected AtRestEncryptionEnabled() to be true")
	}
	if err := ValidateAtRestEncryptionConfig(); err != nil {
		t.Fatalf("ValidateAtRestEncryptionConfig: %v", err)
	}

	plain := "kubeconfig-secret-material"
	enc, err := EncryptAtRest(plain)
	if err != nil {
		t.Fatalf("EncryptAtRest: %v", err)
	}
	if !IsEncryptedValue(enc) || strings.Contains(enc, plain) {
		t.Fatalf("expected encrypted value without plaintext, got %q", enc)
	}
	// Idempotent on already-encrypted values.
	enc2, err := EncryptAtRest(enc)
	if err != nil || enc2 != enc {
		t.Fatalf("expected idempotent EncryptAtRest, got (%q, %v)", enc2, err)
	}

	dec, err := DecryptAtRest(enc)
	if err != nil || dec != plain {
		t.Fatalf("DecryptAtRest: got (%q, %v), want %q", dec, err, plain)
	}
}

func TestAtRestEncryptionMalformedPrefixNotTreatedAsEncrypted(t *testing.T) {
	setTestBase64Key(t, 1)

	for _, malformed := range []string{"enc:v1:!", "enc:v1:c2hvcnQ="} {
		if IsEncryptedValue(malformed) {
			t.Fatalf("IsEncryptedValue(%q) = true, want false", malformed)
		}
		enc, err := EncryptAtRest(malformed)
		if err != nil {
			t.Fatalf("EncryptAtRest(%q): %v", malformed, err)
		}
		if enc == malformed {
			t.Fatalf("EncryptAtRest(%q) returned input unchanged", malformed)
		}
		dec, err := DecryptAtRest(enc)
		if err != nil || dec != malformed {
			t.Fatalf("round-trip %q: got (%q, %v)", malformed, dec, err)
		}
		if _, err := DecryptAtRest(malformed); err == nil {
			t.Fatalf("DecryptAtRest(%q) succeeded, want error", malformed)
		}
	}
}

func TestAtRestEncryptionKeyValidationAndConflicts(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "key.hex")
	if err := os.WriteFile(keyPath, []byte(strings.Repeat("ab", 32)), 0600); err != nil {
		t.Fatal(err)
	}

	t.Run("both env vars set is rejected", func(t *testing.T) {
		setTestBase64Key(t, 1)
		t.Setenv(EnvDatastoreEncryptionKeyFile, keyPath)

		if err := ValidateAtRestEncryptionConfig(); err == nil {
			t.Fatal("expected error when both env vars are set")
		}
		if _, err := EncryptAtRest("secret"); err == nil {
			t.Fatal("expected EncryptAtRest error when both env vars are set")
		}
	})

	t.Run("invalid key is rejected", func(t *testing.T) {
		t.Setenv(EnvDatastoreEncryptionKey, "not-a-valid-32-byte-key")
		t.Setenv(EnvDatastoreEncryptionKeyFile, "")

		if err := ValidateAtRestEncryptionConfig(); err == nil {
			t.Fatal("expected error for invalid key")
		}
		if _, err := EncryptAtRest("secret"); err == nil {
			t.Fatal("expected EncryptAtRest error for invalid key")
		}
	})

	t.Run("missing key file is rejected", func(t *testing.T) {
		t.Setenv(EnvDatastoreEncryptionKey, "")
		t.Setenv(EnvDatastoreEncryptionKeyFile, filepath.Join(dir, "missing.key"))

		if err := ValidateAtRestEncryptionConfig(); err == nil {
			t.Fatal("expected error for missing key file")
		}
	})
}

func TestAtRestEncryptionFailureCases(t *testing.T) {
	setTestBase64Key(t, 1)
	enc, err := EncryptAtRest("top-secret")
	if err != nil {
		t.Fatalf("EncryptAtRest: %v", err)
	}

	t.Run("wrong key fails decryption", func(t *testing.T) {
		setTestBase64Key(t, 99)
		if _, err := DecryptAtRest(enc); err == nil {
			t.Fatal("expected error decrypting with wrong key")
		}
	})

	t.Run("tampered ciphertext fails decryption", func(t *testing.T) {
		setTestBase64Key(t, 1)
		raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(enc, encryptedPrefixV1))
		if err != nil {
			t.Fatal(err)
		}
		raw[len(raw)-1] ^= 0xff
		tampered := encryptedPrefixV1 + base64.StdEncoding.EncodeToString(raw)
		if _, err := DecryptAtRest(tampered); err == nil {
			t.Fatal("expected error decrypting tampered ciphertext")
		}
	})

	t.Run("missing key fails decryption of ciphertext", func(t *testing.T) {
		t.Setenv(EnvDatastoreEncryptionKey, "")
		t.Setenv(EnvDatastoreEncryptionKeyFile, "")
		if _, err := DecryptAtRest(enc); err == nil {
			t.Fatal("expected error decrypting ciphertext without key")
		}
	})
}

func TestAtRestEncryptionKeyFileAndMap(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "key.hex")
	if err := os.WriteFile(keyPath, []byte(strings.Repeat("ab", 32)), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvDatastoreEncryptionKey, "")
	t.Setenv(EnvDatastoreEncryptionKeyFile, keyPath)

	orig := map[string]interface{}{"token": "s3cr3t", "username": "admin"}
	encMap, err := EncryptMapAtRest(orig)
	if err != nil {
		t.Fatalf("EncryptMapAtRest: %v", err)
	}
	if _, ok := encMap["token"]; ok {
		t.Fatal("expected plaintext key to be absent from encrypted map")
	}
	// Caller's original map must not be mutated.
	if orig["token"] != "s3cr3t" {
		t.Fatalf("caller map was mutated: %#v", orig)
	}
	// Idempotent on genuine envelope.
	encMap2, err := EncryptMapAtRest(encMap)
	if err != nil || encMap2["__enc_v1"] != encMap["__enc_v1"] {
		t.Fatalf("expected idempotent EncryptMapAtRest, got (%#v, %v)", encMap2, err)
	}

	decMap, err := DecryptMapAtRest(encMap)
	if err != nil {
		t.Fatalf("DecryptMapAtRest: %v", err)
	}
	if decMap["token"] != "s3cr3t" || decMap["username"] != "admin" {
		t.Fatalf("unexpected decrypted map: %#v", decMap)
	}
	if !IsEncryptedMapAtRest(encMap) {
		t.Fatalf("expected valid envelope to be recognized: %#v", encMap)
	}

	t.Run("mixed map with __enc_v1 and other keys is encrypted not bypassed", func(t *testing.T) {
		mixed := map[string]interface{}{
			"__enc_v1": "enc:v1:not-an-envelope",
			"apiKey":   "plain-secret",
		}
		encMixed, err := EncryptMapAtRest(mixed)
		if err != nil {
			t.Fatalf("EncryptMapAtRest mixed: %v", err)
		}
		if _, hasPlain := encMixed["apiKey"]; hasPlain {
			t.Fatalf("expected mixed map to be encrypted, got %#v", encMixed)
		}
		decMixed, err := DecryptMapAtRest(encMixed)
		if err != nil {
			t.Fatalf("DecryptMapAtRest mixed: %v", err)
		}
		if decMixed["apiKey"] != "plain-secret" || decMixed["__enc_v1"] != "enc:v1:not-an-envelope" {
			t.Fatalf("unexpected decrypted mixed map: %#v", decMixed)
		}
		// Unencrypted mixed map passes through DecryptMapAtRest intact.
		pass, err := DecryptMapAtRest(mixed)
		if err != nil || pass["apiKey"] != "plain-secret" {
			t.Fatalf("expected unencrypted mixed map passthrough, got (%#v, %v)", pass, err)
		}
	})

	t.Run("malformed single-key envelope remains plaintext", func(t *testing.T) {
		malformed := map[string]interface{}{"__enc_v1": "enc:v1:!"}
		if IsEncryptedMapAtRest(malformed) {
			t.Fatalf("malformed envelope was recognized as encrypted: %#v", malformed)
		}
		got, err := DecryptMapAtRest(malformed)
		if err != nil || got["__enc_v1"] != malformed["__enc_v1"] {
			t.Fatalf("expected malformed envelope-like map passthrough, got (%#v, %v)", got, err)
		}
		encrypted, err := EncryptMapAtRest(malformed)
		if err != nil {
			t.Fatalf("EncryptMapAtRest malformed: %v", err)
		}
		if !IsEncryptedMapAtRest(encrypted) {
			t.Fatalf("expected malformed input to be encrypted as ordinary data: %#v", encrypted)
		}
		roundTrip, err := DecryptMapAtRest(encrypted)
		if err != nil || roundTrip["__enc_v1"] != malformed["__enc_v1"] {
			t.Fatalf("malformed input round-trip = (%#v, %v)", roundTrip, err)
		}
	})

	t.Run("empty map is not wrapped in envelope", func(t *testing.T) {
		empty := map[string]interface{}{}
		got, err := EncryptMapAtRest(empty)
		if err != nil {
			t.Fatalf("EncryptMapAtRest empty: %v", err)
		}
		if len(got) != 0 {
			t.Fatalf("expected empty map unchanged, got %#v", got)
		}
	})
}
