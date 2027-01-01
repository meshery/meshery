package models

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/schemas/models/core"
	"gorm.io/gorm"
)

type MesheryResultsPersister struct {
	DB *database.Handler
}

// ErrInvalidPerformanceResultDate indicates a malformed date filter.
var ErrInvalidPerformanceResultDate = errors.New("invalid performance result date")

// MesheryResultPage - represents a page of meshery results
type MesheryResultPage struct {
	Page       uint64           `json:"page"`
	PageSize   uint64           `json:"pageSize"`
	TotalCount int              `json:"totalCount"`
	Results    []*MesheryResult `json:"results"`
}

type localMesheryResultDBRepresentation struct {
	ID                 core.Uuid  `json:"mesheryId,omitempty"`
	Name               string     `json:"name,omitempty"`
	Mesh               string     `json:"mesh,omitempty"`
	PerformanceProfile *core.Uuid `json:"performanceProfile,omitempty"`
	Result             []byte     `json:"runnerResults,omitempty" gorm:"type:JSONB"`

	ServerMetrics     interface{} `json:"serverMetrics,omitempty" gorm:"type:JSONB"`
	ServerBoardConfig interface{} `json:"serverBoardConfig,omitempty" gorm:"type:JSONB"`

	TestStartTime          *time.Time         `json:"testStartTime,omitempty"`
	PerformanceProfileInfo PerformanceProfile `json:"-" gorm:"constraint:OnDelete:SET NULL;foreignKey:PerformanceProfile"`
}

func (mrp *MesheryResultsPersister) GetResults(page, pageSize uint64, profileID string, log logger.Handler) ([]byte, error) {
	var res []*localMesheryResultDBRepresentation
	var count int64
	query := mrp.DB.Where("performance_profile = ?", profileID)

	err := query.Table("meshery_results").Count(&count).Error
	if err != nil {
		return nil, err
	}
	err = Paginate(uint(page), uint(pageSize))(query).Find(&res).Error

	resultPage := &MesheryResultPage{
		Page:       page,
		PageSize:   pageSize,
		TotalCount: int(count),
		Results:    convertLocalRepresentationSliceToMesheryResultSlice(res, log),
	}

	return marshalMesheryResultsPage(resultPage), err
}

// GetAllResults returns a page of results. Nonempty from and to bounds are
// inclusive calendar days in YYYY-MM-DD format.
func (mrp *MesheryResultsPersister) GetAllResults(page, pageSize uint64, from, to string, log logger.Handler) ([]byte, error) {
	if from != "" {
		if _, err := time.Parse(time.DateOnly, from); err != nil {
			return nil, fmt.Errorf("%w: from must use YYYY-MM-DD", ErrInvalidPerformanceResultDate)
		}
	}
	if to != "" {
		if _, err := time.Parse(time.DateOnly, to); err != nil {
			return nil, fmt.Errorf("%w: to must use YYYY-MM-DD", ErrInvalidPerformanceResultDate)
		}
	}

	var res []*localMesheryResultDBRepresentation
	var count int64
	const runnerStart = "json_extract(CASE WHEN json_valid(result) THEN result END, '$.StartTime')"
	const runnerDay = "SUBSTR(" + runnerStart + ", 1, 10)"
	const runnerClock = "SUBSTR(" + runnerStart + ", 1, 19)"
	// Round-trip the calendar day because SQLite can normalize impossible dates.
	const startDay = "CASE WHEN DATE(" + runnerDay + ") = " + runnerDay +
		" AND DATETIME(" + runnerClock + ", '+0 seconds') = REPLACE(" + runnerClock + ", 'T', ' ')" +
		" AND SUBSTR(" + runnerStart + ", 11, 1) = 'T'" +
		" AND DATETIME(" + runnerStart + ") IS NOT NULL" +
		" AND (SUBSTR(" + runnerStart + ", -1) = 'Z' OR SUBSTR(" + runnerStart + ", -6) GLOB '[+-][0-9][0-9]:[0-9][0-9]')" +
		" AND " + runnerStart + " <> '0001-01-01T00:00:00Z' THEN " + runnerDay +
		" ELSE SUBSTR(test_start_time, 1, 10) END"
	err := mrp.DB.Transaction(func(tx *gorm.DB) error {
		query := tx.Table("meshery_results")
		if from != "" {
			query = query.Where(startDay+" >= ?", from)
		}
		if to != "" {
			query = query.Where(startDay+" <= ?", to)
		}
		if err := query.Count(&count).Error; err != nil {
			return err
		}
		return Paginate(uint(page), uint(pageSize))(query).Find(&res).Error
	})
	if err != nil {
		return nil, err
	}

	results := convertLocalRepresentationSliceToMesheryResultSlice(res, log)
	if from != "" || to != "" {
		if results == nil {
			results = []*MesheryResult{}
		}
		for _, result := range results {
			if start := runnerStartTime(result.Result); !start.IsZero() {
				result.TestStartTime = &start
			}
		}
	}
	resultPage := &MesheryResultPage{
		Page:       page,
		PageSize:   pageSize,
		TotalCount: int(count),
		Results:    results,
	}

	return marshalMesheryResultsPage(resultPage), nil
}

func runnerStartTime(result map[string]interface{}) time.Time {
	raw, _ := result["StartTime"].(string)
	start, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}
	}
	return start
}

func (mrp *MesheryResultsPersister) GetResult(key core.Uuid, log logger.Handler) (*MesheryResult, error) {
	var lres localMesheryResultDBRepresentation

	err := mrp.DB.Table("meshery_results").Where("id = ?", key).First(&lres).Error
	if err != nil {
		return nil, err
	}
	res, err := convertLocalRepresentationToMesheryResult(&lres, log)
	return res, err
}

func (mrp *MesheryResultsPersister) WriteResult(key core.Uuid, result []byte) error {
	var data MesheryResult
	if err := json.Unmarshal(result, &data); err != nil {
		return err
	}

	data.ID = key

	// Runner results include the measured start time. Saving happens after the
	// run completes, so prefer that timestamp over the persistence time.
	if data.TestStartTime == nil {
		if startTime, ok := data.Result["StartTime"].(string); ok {
			if parsedStartTime, err := time.Parse(time.RFC3339Nano, startTime); err == nil {
				data.TestStartTime = &parsedStartTime
			}
		}
	}
	if data.TestStartTime == nil {
		savedAt := time.Now()
		data.TestStartTime = &savedAt
	}
	return mrp.DB.Table("meshery_results").Save(convertMesheryResultToLocalRepresentation(&data)).Error
}

func marshalMesheryResultsPage(mrp *MesheryResultPage) []byte {
	res, _ := json.Marshal(mrp)

	return res
}

func convertLocalRepresentationSliceToMesheryResultSlice(local []*localMesheryResultDBRepresentation, log logger.Handler) []*MesheryResult {
	// Not nil, so that a page without results encodes as [] and not as null.
	res := make([]*MesheryResult, 0, len(local))
	for _, val := range local {
		r, _ := convertLocalRepresentationToMesheryResult(val, log)
		if r != nil {
			res = append(res, r)
		}
	}

	return res
}

func convertLocalRepresentationToMesheryResult(local *localMesheryResultDBRepresentation, log logger.Handler) (*MesheryResult, error) {
	var jsonmap map[string]interface{}
	if err := json.Unmarshal(local.Result, &jsonmap); err != nil {
		err = ErrUnmarshal(err, "MesheryResult")
		if log != nil {
			log.Error(err)
		}
		return nil, err
	}

	res := &MesheryResult{
		ID:                 local.ID,
		Name:               local.Name,
		Mesh:               local.Mesh,
		PerformanceProfile: local.PerformanceProfile,
		Result:             jsonmap,
		ServerMetrics:      local.ServerMetrics,
		ServerBoardConfig:  local.ServerMetrics,
		TestStartTime:      local.TestStartTime,
	}

	return res, nil
}

func convertMesheryResultToLocalRepresentation(mr *MesheryResult) *localMesheryResultDBRepresentation {
	byt, _ := json.Marshal(mr.Result)

	res := &localMesheryResultDBRepresentation{
		ID:                 mr.ID,
		Name:               mr.Name,
		Mesh:               mr.Mesh,
		PerformanceProfile: mr.PerformanceProfile,
		Result:             byt,
		ServerMetrics:      mr.ServerMetrics,
		ServerBoardConfig:  mr.ServerMetrics,
		TestStartTime:      mr.TestStartTime,
	}

	return res
}
