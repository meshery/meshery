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
	if matchValuesWithStrategies("x", "x", []string{"equal", "not_a_strategy"}) {
		t.Error("unknown strategy in a strategy set matched")
	}
}

func TestGetStrategyForValueAtFailsClosed(t *testing.T) {
	tests := []struct {
		name       string
		strategies [][]string
		index      int
	}{
		{name: "nil matrix", strategies: nil, index: 0},
		{name: "empty row", strategies: [][]string{{}}, index: 0},
		{name: "missing row", strategies: [][]string{{"equal"}}, index: 1},
		{name: "negative index", strategies: [][]string{{"equal"}}, index: -1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := getStrategyForValueAt(tt.strategies, tt.index)
			if len(got) != 1 || got[0] != "equal" {
				t.Errorf("getStrategyForValueAt() = %v, want [equal]", got)
			}
		})
	}

	if got := getStrategyForValueAt([][]string{{"not_a_strategy"}}, 0); len(got) != 1 || got[0] != "not_a_strategy" {
		t.Errorf("getStrategyForValueAt() changed an explicit strategy: %v", got)
	}
}
