package registry

import (
	"testing"

	"google.golang.org/api/sheets/v4"
)

func TestGetSheetIDFromTitle(t *testing.T) {
	tests := []struct {
		name        string
		spreadsheet *sheets.Spreadsheet
		title       string
		want        int64
	}{
		{
			name:        "nil spreadsheet returns -1",
			spreadsheet: nil,
			title:       "Models",
			want:        -1,
		},
		{
			name:        "empty sheets list returns -1",
			spreadsheet: &sheets.Spreadsheet{},
			title:       "Models",
			want:        -1,
		},
		{
			name: "matching title returns sheet ID",
			spreadsheet: &sheets.Spreadsheet{
				Sheets: []*sheets.Sheet{
					{Properties: &sheets.SheetProperties{Title: "Components", SheetId: 101}},
					{Properties: &sheets.SheetProperties{Title: "Models", SheetId: 202}},
				},
			},
			title: "Models",
			want:  202,
		},
		{
			name: "matching title with zero sheet ID returns 0",
			spreadsheet: &sheets.Spreadsheet{
				Sheets: []*sheets.Sheet{
					{Properties: &sheets.SheetProperties{Title: "Models", SheetId: 0}},
				},
			},
			title: "Models",
			want:  0,
		},
		{
			name: "skips nil sheet and nil properties entries",
			spreadsheet: &sheets.Spreadsheet{
				Sheets: []*sheets.Sheet{
					nil,
					{Properties: nil},
					{Properties: &sheets.SheetProperties{Title: "Relationships", SheetId: 303}},
				},
			},
			title: "Relationships",
			want:  303,
		},
		{
			name: "non-matching title returns -1",
			spreadsheet: &sheets.Spreadsheet{
				Sheets: []*sheets.Sheet{
					{Properties: &sheets.SheetProperties{Title: "Models", SheetId: 202}},
				},
			},
			title: "Unknown",
			want:  -1,
		},
		{
			name: "case-sensitive mismatch returns -1",
			spreadsheet: &sheets.Spreadsheet{
				Sheets: []*sheets.Sheet{
					{Properties: &sheets.SheetProperties{Title: "Models", SheetId: 202}},
				},
			},
			title: "models",
			want:  -1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := GetSheetIDFromTitle(tc.spreadsheet, tc.title); got != tc.want {
				t.Errorf("GetSheetIDFromTitle(%q) = %d, want %d", tc.title, got, tc.want)
			}
		})
	}
}
