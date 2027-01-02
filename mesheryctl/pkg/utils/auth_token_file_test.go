package utils

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMarshalTokenFileRoundTrip pins that MarshalTokenFile writes the shape
// ReadToken and AddAuthDetails consume.
func TestMarshalTokenFileRoundTrip(t *testing.T) {
	data, err := MarshalTokenFile("Meshery", "abc<&>123")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "auth.json")
	if err := WriteTokenFile(path, data); err != nil {
		t.Fatal(err)
	}
	got, err := ReadToken(path)
	if err != nil {
		t.Fatal(err)
	}
	if got["token"] != "abc<&>123" || got["meshery-provider"] != "Meshery" {
		t.Errorf("round trip = %v", got)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}
