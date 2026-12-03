package registry

import (
	"google.golang.org/api/sheets/v4"
)

func GetSheetIDFromTitle(s *sheets.Spreadsheet, title string) int64 {
	if s == nil {
		return -1
	}
	for _, sheet := range s.Sheets {
		if sheet == nil || sheet.Properties == nil {
			continue
		}
		if sheet.Properties.Title == title {
			return sheet.Properties.SheetId
		}
	}
	return -1
}
