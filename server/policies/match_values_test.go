package policies

import "testing"

func TestMatchValuesFailsClosed(t *testing.T) {
	for _, s := range []string{"equal", "equal_as_strings", "to_contains_from", "not_null"} {
		if matchValues(nil, nil, s) || matchValues(nil, "x", s) || matchValues("x", nil, s) {
			t.Errorf("%s matched an absent value", s)
		}
	}
	if matchValues("x", "x", "not_nul") {
		t.Error("unknown strategy matched")
	}
}
