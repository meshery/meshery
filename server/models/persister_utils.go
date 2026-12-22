package models

import (
	"math"

	"gorm.io/gorm"
)

// Paginate is the utility for paginating the results
func Paginate(page, pageSize uint) func(db *gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		// page and pageSize come straight from query parameters, so their
		// product can exceed what an int holds. A wrapped negative offset is
		// ignored by gorm and would return the first page instead of an empty
		// one, so clamp it to the largest offset instead.
		offset := math.MaxInt
		if pageSize == 0 || page <= uint(math.MaxInt)/pageSize {
			offset = int(page * pageSize)
		}
		return db.Offset(offset).Limit(int(pageSize))
	}
}
