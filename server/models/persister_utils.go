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
		// pageSize wraps negative in the same way, and gorm treats a negative
		// limit as no limit, so clamp it as well.
		limit := math.MaxInt
		if pageSize <= uint(math.MaxInt) {
			limit = int(pageSize)
		}
		return db.Offset(offset).Limit(limit)
	}
}
