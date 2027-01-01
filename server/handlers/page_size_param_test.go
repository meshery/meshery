package handlers

import (
	"net/url"
	"testing"
)

func TestPageSizeQueryParam(t *testing.T) {
	tests := []struct {
		name  string
		query url.Values
		want  string
	}{
		{"canonical", url.Values{"pageSize": {"5"}}, "5"},
		{"legacy", url.Values{"pagesize": {"7"}}, "7"},
		{"canonical wins", url.Values{"pageSize": {"5"}, "pagesize": {"7"}}, "5"},
		{"absent", url.Values{}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := pageSizeQueryParam(tt.query); got != tt.want {
				t.Errorf("pageSizeQueryParam() = %q, want %q", got, tt.want)
			}
		})
	}
}
