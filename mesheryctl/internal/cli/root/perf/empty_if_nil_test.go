package perf

import (
	"encoding/json"
	"testing"
)

// TestEmptyIfNil pins the reason emptyIfNil exists: encoding/json writes a nil
// slice as null, but the structured output of an empty list must be [].
func TestEmptyIfNil(t *testing.T) {
	var nilSlice []string

	rawNil, err := json.Marshal(nilSlice)
	if err != nil {
		t.Fatal(err)
	}
	if string(rawNil) != "null" {
		t.Fatalf("premise changed: a nil slice encodes as %s, expected null", rawNil)
	}

	got, err := json.Marshal(emptyIfNil(nilSlice))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "[]" {
		t.Fatalf("emptyIfNil(nil) encodes as %s, want []", got)
	}

	empty := []string{}
	if got, _ := json.Marshal(emptyIfNil(empty)); string(got) != "[]" {
		t.Fatalf("emptyIfNil(empty) encodes as %s, want []", got)
	}

	filled := []int{1, 2}
	if out := emptyIfNil(filled); len(out) != 2 || out[0] != 1 || out[1] != 2 {
		t.Fatalf("emptyIfNil must return a non-empty slice unchanged, got %v", out)
	}
}
