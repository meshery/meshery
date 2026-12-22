package utils

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAtRestEncryptionDisabledByDefault(t *testing.T) {
	t.Setenv(EnvDatastoreEncryptionKey, "")
	t.Setenv(EnvDatastoreEncryptionKeyFile, "")

	if AtRestEncryptionEnabled() {
		t.Fatal("expected AtRestEncryptionEnabled() to be false when no key is set")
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
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	t.Setenv(EnvDatastoreEncryptionKey, base64.StdEncoding.EncodeToString(key))
	t.Setenv(EnvDatastoreEncryptionKeyFile, "")

	if !AtRestEncryptionEnabled() {
		t.Fatal("expected AtRestEncryptionEnabled() to be true")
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
	decMap, err := DecryptMapAtRest(encMap)
	if err != nil {
		t.Fatalf("DecryptMapAtRest: %v", err)
	}
	if decMap["token"] != "s3cr3t" || decMap["username"] != "admin" {
		t.Fatalf("unexpected decrypted map: %#v", decMap)
	}
}
