package sql

import (
	"database/sql/driver"
	"encoding"
	"testing"
)

// Test cases for sql.Map
func TestSMap(t *testing.T) {
	// Test sql.Map.Scan
	m := Map{}
	err := m.Scan([]byte(`{"foo": "bar"}`))
	if err != nil {
		t.Errorf("Scan error: %v", err)
	}
	if m["foo"] != "bar" {
		t.Errorf("Scan error: expected %v, got %v", "bar", m["foo"])
	}

	// Test sql.Map.Value
	v, err := m.Value()
	if err != nil {
		t.Errorf("Value error: %v", err)
	}

	if v != driver.Value(`{"foo":"bar"}`) {
		t.Errorf("Value error: expected %v, got %v", `{"foo":"bar"}`, string(v.([]byte)))
	}

	// Test sql.Map.UnmarshalJSON
	err = m.UnmarshalJSON([]byte(`{"foo": "bar"}`))
	if err != nil {
		t.Errorf("UnmarshalJSON error: %v", err)
	}
	if m["foo"] != "bar" {
		t.Errorf("UnmarshalJSON error: expected %v, got %v", "bar", m["foo"])
	}
}

func TestMapUnmarshalText(t *testing.T) {
	t.Run("nil map is allocated", func(t *testing.T) {
		var got Map
		var unmarshaler encoding.TextUnmarshaler = &got

		if err := unmarshaler.UnmarshalText([]byte(`{"foo":"bar"}`)); err != nil {
			t.Fatalf("UnmarshalText error: %v", err)
		}

		if got["foo"] != "bar" {
			t.Fatalf("expected foo=bar, got map %v", got)
		}
	})

	t.Run("initialized map is updated", func(t *testing.T) {
		got := Map{"existing": "value"}
		var unmarshaler encoding.TextUnmarshaler = &got

		if err := unmarshaler.UnmarshalText([]byte(`{"foo":"bar"}`)); err != nil {
			t.Fatalf("UnmarshalText error: %v", err)
		}

		if got["foo"] != "bar" || got["existing"] != "value" {
			t.Fatalf("unexpected map contents: %v", got)
		}
	})
}
