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
	keyFile := strings.TrimSpace(os.Getenv(EnvDatastoreEncryptionKeyFile))
	if raw != "" && keyFile != "" {
		return nil, fmt.Errorf("both %s and %s are set; specify only one", EnvDatastoreEncryptionKey, EnvDatastoreEncryptionKeyFile)
	}
	if raw == "" && keyFile == "" {
		return nil, nil
	}
	if keyFile != "" {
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

// ValidateAtRestEncryptionConfig validates the at-rest encryption configuration
// at startup so invalid or conflicting key settings fail fast.
func ValidateAtRestEncryptionConfig() error {
	_, err := loadAtRestKey()
	return err
}

// minSealedLenV1 is the minimum byte length of a valid AES-256-GCM sealed payload
// (12-byte standard nonce + 16-byte authentication tag).
const minSealedLenV1 = 12 + 16

// IsEncryptedValue reports whether v carries the enc:v1: prefix followed by a
// base64-encoded payload of at least the minimum AES-GCM nonce+tag length.
func IsEncryptedValue(v string) bool {
	if !strings.HasPrefix(v, encryptedPrefixV1) {
		return false
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(v, encryptedPrefixV1))
	return err == nil && len(raw) >= minSealedLenV1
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
	if !strings.HasPrefix(value, encryptedPrefixV1) {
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

func isEncryptedMapEnvelope(m map[string]interface{}) (string, bool) {
	if len(m) != 1 {
		return "", false
	}
	raw, ok := m["__enc_v1"].(string)
	if !ok || !IsEncryptedValue(raw) {
		return "", false
	}
	return raw, true
}

// EncryptMapAtRest wraps a non-empty JSON-serializable map into an encrypted
// envelope {"__enc_v1": "enc:v1:..."} when at-rest encryption is enabled.
func EncryptMapAtRest(m map[string]interface{}) (map[string]interface{}, error) {
	if len(m) == 0 || !AtRestEncryptionEnabled() {
		return m, nil
	}
	if _, already := isEncryptedMapEnvelope(m); already {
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
// Unencrypted maps (including mixed maps where __enc_v1 is not the sole key)
// are returned unchanged.
func DecryptMapAtRest(m map[string]interface{}) (map[string]interface{}, error) {
	if m == nil {
		return nil, nil
	}
	raw, ok := isEncryptedMapEnvelope(m)
	if !ok {
		if len(m) == 1 {
			if candidate, isStr := m["__enc_v1"].(string); isStr && strings.HasPrefix(candidate, encryptedPrefixV1) {
				raw = candidate
				ok = true
			}
		}
		if !ok {
			return m, nil
		}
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
