package perf

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// countFailedRequests returns how many of the counted requests failed, and how
// many there were. codes is what the load generator reports: HTTP status codes
// (-1 when no response arrived), or names such as SERVING for gRPC and OK for
// TCP. An empty map gives 0, 0, which means unknown rather than no failures.
func countFailedRequests(codes map[string]int64) (failed, total int64) {
	for code, count := range codes {
		total += count
		if !isSuccessCode(code) {
			failed += count
		}
	}
	return failed, total
}

// isSuccessCode treats every 1xx code as a failure, also 101. Fortio does not
// count them as OK either, and a load test does not use an upgraded connection.
func isSuccessCode(code string) bool {
	if n, err := strconv.Atoi(code); err == nil {
		return n >= 200 && n < 400
	}
	return code == "SERVING" || code == "OK"
}

// formatFailedRequests is the FAILED column of the results table.
func formatFailedRequests(codes map[string]int64) string {
	failed, total := countFailedRequests(codes)
	if total == 0 {
		return "-"
	}
	return fmt.Sprintf("%d/%d", failed, total)
}

// formatStatusCodes lists the counts in a stable order, like "200: 5, 503: 2".
func formatStatusCodes(codes map[string]int64) string {
	names := make([]string, 0, len(codes))
	for code := range codes {
		names = append(names, code)
	}
	slices.Sort(names)

	parts := make([]string, 0, len(names))
	for _, code := range names {
		label := code
		if code == "-1" {
			label = "no response"
		}
		parts = append(parts, fmt.Sprintf("%s: %d", label, codes[code]))
	}
	return strings.Join(parts, ", ")
}
