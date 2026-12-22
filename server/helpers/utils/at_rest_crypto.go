package utils

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

const (
	// EnvDatastoreEncryptionKey holds a base64- or hex-encoded 32-byte AES-256 key.
	EnvDatastoreEncryptionKey = "MESHERY_DATASTORE_ENCRYPTION_KEY"
	// EnvDatastoreEncryptionKeyFile holds the path to a file containing the key.
	EnvDatastoreEncryptionKeyFile = "MESHERY_DATASTORE_ENCRYPTION_KEY_FILE"
	encryptedPrefixV1             = "enc:v1:"
)

// AtRestEncryptionEnabled reports whether an operator-supplied datastore
// encryption key is configured via environment variables.
func AtRestEncryptionEnabled() bool {
	return strings.TrimSpace(os.Getenv(EnvDatastoreEncryptionKey)) != "" ||
		strings.TrimSpace(os.Getenv(EnvDatastoreEncryptionKeyFile)) != ""
}

func loadAtRestKey() ([]byte, error) {
	raw := strings.TrimSpace(os.Getenv(EnvDatastoreEncryptionKey))
	if raw == "" {
		keyFile := strings.TrimSpace(os.Getenv(EnvDatastoreEncryptionKeyFile))
		if keyFile == "" {
			return nil, nil
		}
		b, err := os.ReadFile(keyFile)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", EnvDatastoreEncryptionKeyFile, err)
		}
		raw = strings.TrimSpace(string(b))
	}
	if b, err := base64.StdEncoding.DecodeString(raw); err == nil && len(b) == 32 {
		return b, nil
	}
	if b, err := hex.DecodeString(raw); err == nil && len(b) == 32 {
		return b, nil
	}
	return nil, errors.New("datastore encryption key must be 32 bytes (base64 or hex encoded)")
}

// IsEncryptedValue reports whether v carries the enc:v1: ciphertext prefix.
func IsEncryptedValue(v string) bool {
	return strings.HasPrefix(v, encryptedPrefixV1)
}

// EncryptAtRest encrypts plaintext with AES-256-GCM when at-rest encryption is
// enabled. When disabled, it returns plaintext unchanged.
func EncryptAtRest(plaintext string) (string, error) {
	if plaintext == "" || IsEncryptedValue(plaintext) {
		return plaintext, nil
	}
	key, err := loadAtRestKey()
	if err != nil {
		return "", err
	}
	if key == nil {
		return plaintext, nil
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return encryptedPrefixV1 + base64.StdEncoding.EncodeToString(sealed), nil
}

// DecryptAtRest decrypts an enc:v1: value when at-rest encryption is enabled.
// Plaintext values (without the prefix) are returned as-is for migration compatibility.
func DecryptAtRest(value string) (string, error) {
	if !IsEncryptedValue(value) {
		return value, nil
	}
	key, err := loadAtRestKey()
	if err != nil {
		return "", err
	}
	if key == nil {
		return "", errors.New("encrypted datastore value encountered but no encryption key is configured")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(value, encryptedPrefixV1))
	if err != nil {
		return "", fmt.Errorf("decode encrypted value: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", errors.New("encrypted value too short")
	}
	nonce, ciphertext := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	pt, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", fmt.Errorf("decrypt datastore value: %w", err)
	}
	return string(pt), nil
}

// EncryptMapAtRest wraps a JSON-serializable map into an encrypted envelope
// {"__enc_v1": "enc:v1:..."} when at-rest encryption is enabled.
func EncryptMapAtRest(m map[string]interface{}) (map[string]interface{}, error) {
	if m == nil || !AtRestEncryptionEnabled() {
		return m, nil
	}
	if _, already := m["__enc_v1"]; already {
		return m, nil
	}
	b, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	enc, err := EncryptAtRest(string(b))
	if err != nil {
		return nil, err
	}
	return map[string]interface{}{"__enc_v1": enc}, nil
}

// DecryptMapAtRest unwraps an encrypted map envelope {"__enc_v1": "enc:v1:..."}.
// Unencrypted maps are returned unchanged.
func DecryptMapAtRest(m map[string]interface{}) (map[string]interface{}, error) {
	if m == nil {
		return nil, nil
	}
	raw, ok := m["__enc_v1"].(string)
	if !ok {
		return m, nil
	}
	pt, err := DecryptAtRest(raw)
	if err != nil {
		return nil, err
	}
	var out map[string]interface{}
	if err := json.Unmarshal([]byte(pt), &out); err != nil {
		return nil, err
	}
	return out, nil
}
