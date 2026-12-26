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

func TestMapScan(t *testing.T) {
	t.Run("nil source clears populated map", func(t *testing.T) {
		m := Map{"existing": "value"}
		if err := m.Scan(nil); err != nil {
			t.Fatalf("Scan(nil) error: %v", err)
		}
		if m != nil {
			t.Fatalf("expected nil map after Scan(nil), got %v", m)
		}
	})

	t.Run("nil source on nil map succeeds", func(t *testing.T) {
		var m Map
		if err := m.Scan(nil); err != nil {
			t.Fatalf("Scan(nil) error: %v", err)
		}
		if m != nil {
			t.Fatalf("expected nil map after Scan(nil), got %v", m)
		}
	})

	t.Run("string source is unmarshaled", func(t *testing.T) {
		var m Map
		if err := m.Scan(`{"foo":"bar"}`); err != nil {
			t.Fatalf("Scan(string) error: %v", err)
		}
		if m["foo"] != "bar" {
			t.Fatalf("expected foo=bar, got %v", m)
		}
	})

	t.Run("unsupported source type returns error", func(t *testing.T) {
		var m Map
		if err := m.Scan(123); err == nil {
			t.Fatal("expected error for unsupported type, got nil")
		}
	})

	t.Run("nil receiver returns error", func(t *testing.T) {
		var m *Map
		if err := m.Scan(nil); err == nil {
			t.Fatal("expected error for nil receiver, got nil")
		}
	})

	t.Run("typed nil byte slice clears populated map", func(t *testing.T) {
		m := Map{"existing": "value"}
		if err := m.Scan([]byte(nil)); err != nil {
			t.Fatalf("Scan([]byte(nil)) error: %v", err)
		}
		if m != nil {
			t.Fatalf("expected nil map after Scan([]byte(nil)), got %v", m)
		}
	})

	t.Run("json null string clears populated map", func(t *testing.T) {
		m := Map{"existing": "value"}
		if err := m.Scan("null"); err != nil {
			t.Fatalf(`Scan("null") error: %v`, err)
		}
		if m != nil {
			t.Fatalf(`expected nil map after Scan("null"), got %v`, m)
		}
	})
}
