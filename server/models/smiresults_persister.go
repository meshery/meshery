package models

import (
	"encoding/json"
	"errors"

	"github.com/meshery/meshkit/database"
	"github.com/meshery/schemas/models/core"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// SMIResultsPersister assists with persisting SMI results in store
type SMIResultsPersister struct {
	DB *database.Handler
}

type SmiResultWithID struct {
	ID        core.Uuid
	SmiResult `gorm:"embedded"`
}

// SmiResultPage - represents a page of meshery results
type SmiResultPage struct {
	Page       uint64             `json:"page"`
	PageSize   uint64             `json:"pageSize"`
	TotalCount int                `json:"totalCount"`
	Results    []*SmiResultWithID `json:"results"`
}

// GetResults - gets result for the page and pageSize
func (s *SMIResultsPersister) GetResults(page, pageSize uint64) ([]byte, error) {
	if s == nil || s.DB == nil {
		return nil, ErrDBConnection
	}

	total := int64(0)
	if err := s.DB.Model(&SmiResultWithID{}).Count(&total).Error; err != nil {
		return nil, ErrDBRead(err)
	}

	results := []*SmiResultWithID{}
	order := "date desc"
	query := s.DB.Model(&SmiResultWithID{}).Order(order)
	if err := Paginate(uint(page), uint(pageSize))(query).Find(&results).Error; err != nil {
		return nil, ErrDBRead(err)
	}

	bd, err := json.Marshal(&SmiResultPage{
		Page:       page,
		PageSize:   pageSize,
		TotalCount: int(total),
		Results:    results,
	})
	if err != nil {
		obj := "result data"
		return nil, ErrMarshal(err, obj)
	}

	return bd, nil
}

// WriteResult persists the result atomically using upsert
func (s *SMIResultsPersister) WriteResult(key core.Uuid, result []byte) error {
	if s == nil || s.DB == nil {
		return ErrDBConnection
	}

	if len(result) == 0 {
		return ErrResultData()
	}

	var r SmiResultWithID
	err := json.Unmarshal(result, &r.SmiResult)
	if err != nil {
		return ErrUnmarshal(err, "result data")
	}
	r.ID = key
	r.SmiResult.ID = key

	err = s.DB.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "id"}},
		UpdateAll: true,
	}).Create(&r).Error
	if err != nil {
		return ErrDBCreate(err)
	}
	return nil
}

// DeleteResult deletes a result by ID
func (s *SMIResultsPersister) DeleteResult(key core.Uuid) error {
	if s == nil || s.DB == nil {
		return ErrDBConnection
	}
	res := s.DB.Model(&SmiResultWithID{}).Where("id = ?", key).Delete(&SmiResultWithID{})
	if res.Error != nil {
		return ErrDBDelete(res.Error, key.String())
	}
	if res.RowsAffected == 0 {
		return ErrResultNotFound(gorm.ErrRecordNotFound)
	}
	return nil
}

// GetResult retrieves a single result by ID
func (s *SMIResultsPersister) GetResult(key core.Uuid) ([]byte, error) {
	if s == nil || s.DB == nil {
		return nil, ErrDBConnection
	}

	var r SmiResultWithID
	err := s.DB.Model(&SmiResultWithID{}).Where("id = ?", key).First(&r).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrResultNotFound(err)
		}
		return nil, ErrDBRead(err)
	}

	r.SmiResult.ID = r.ID
	bd, err := json.Marshal(r.SmiResult)
	if err != nil {
		return nil, ErrMarshal(err, "result data")
	}

	return bd, nil
}

// UpdateResult updates an existing result
func (s *SMIResultsPersister) UpdateResult(key core.Uuid, res SmiResultWithID) error {
	if s == nil || s.DB == nil {
		return ErrDBConnection
	}
	result := s.DB.Model(&SmiResultWithID{}).Where("id = ?", key).UpdateColumns(res)
	if result.Error != nil {
		return ErrDBPut(result.Error)
	}
	if result.RowsAffected == 0 {
		return ErrResultNotFound(gorm.ErrRecordNotFound)
	}
	return nil
}
