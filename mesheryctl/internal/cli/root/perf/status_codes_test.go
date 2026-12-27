package perf

import "testing"

func TestStatusCodeSummaries(t *testing.T) {
	for _, tc := range []struct {
		name          string
		codes         map[string]int64
		failed, total int64
		column, list  string
	}{
		{"unknown", nil, 0, 0, "-", ""},
		{"all succeeded", map[string]int64{"200": 56, "204": 2}, 0, 58, "0/58", "200: 56, 204: 2"},
		{"redirect is not a failure", map[string]int64{"301": 3}, 0, 3, "0/3", "301: 3"},
		{"1xx is a failure", map[string]int64{"100": 1, "101": 2, "199": 3, "200": 4}, 6, 10, "6/10", "100: 1, 101: 2, 199: 3, 200: 4"},
		{"4xx is a failure", map[string]int64{"399": 1, "400": 2}, 2, 3, "2/3", "399: 1, 400: 2"},
		{"some failed", map[string]int64{"503": 2, "200": 5}, 2, 7, "2/7", "200: 5, 503: 2"},
		{"no response at all", map[string]int64{"-1": 5689}, 5689, 5689, "5689/5689", "no response: 5689"},
		{"gRPC", map[string]int64{"SERVING": 4, "ERROR": 1}, 1, 5, "1/5", "ERROR: 1, SERVING: 4"},
		{"TCP", map[string]int64{"OK": 4}, 0, 4, "0/4", "OK: 4"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if failed, total := countFailedRequests(tc.codes); failed != tc.failed || total != tc.total {
				t.Errorf("countFailedRequests = %d, %d, want %d, %d", failed, total, tc.failed, tc.total)
			}
			if got := formatFailedRequests(tc.codes); got != tc.column {
				t.Errorf("formatFailedRequests = %q, want %q", got, tc.column)
			}
			if got := formatStatusCodes(tc.codes); got != tc.list {
				t.Errorf("formatStatusCodes = %q, want %q", got, tc.list)
			}
		})
	}
}
