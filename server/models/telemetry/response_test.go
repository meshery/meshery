package telemetry

import (
	"errors"
	"strings"
	"testing"
)

func TestReadBodyLimitNegative(t *testing.T) {
	data, err := ReadBodyLimit(strings.NewReader(""), -1)
	if err != nil || len(data) != 0 {
		t.Fatalf("empty body: got %q, %v", data, err)
	}
	data, err = ReadBodyLimit(strings.NewReader("x"), -1)
	if data != nil || !errors.Is(err, ErrResponseTooLarge) {
		t.Fatalf("nonempty body: got %q, %v", data, err)
	}
}
