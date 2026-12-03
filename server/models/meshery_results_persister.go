package models

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/mattn/go-sqlite3"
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

// GetAllResults returns a page of results. from and to, when set, are the first
// and last days (YYYY-MM-DD) of the test start times to return.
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
	const startDay = "COALESCE(DATE(meshery_runner_start_day(result)), SUBSTR(test_start_time, 1, 10))"
	readPage := func(tx *gorm.DB) error {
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
	}
	db := mrp.DB.DB
	filtered := from != "" || to != ""
	var err error
	if filtered {
		err = db.Connection(func(conn *gorm.DB) error {
			var registered bool
			if err := conn.Raw("SELECT EXISTS (SELECT 1 FROM pragma_function_list WHERE name = 'meshery_runner_start_day')").Scan(&registered).Error; err != nil {
				return err
			}
			if !registered {
				if err := conn.Statement.ConnPool.(*sql.Conn).Raw(func(driverConn any) error {
					sqliteConn, ok := driverConn.(*sqlite3.SQLiteConn)
					if !ok {
						return errors.New("performance result date filters require SQLite")
					}
					return sqliteConn.RegisterFunc("meshery_runner_start_day", runnerStartDay, true)
				}); err != nil {
					return err
				}
			}
			return conn.Transaction(readPage)
		})
	} else {
		err = db.Transaction(readPage)
	}
	if err != nil {
		return nil, err
	}

	results := convertLocalRepresentationSliceToMesheryResultSlice(res, log)
	if filtered {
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

func runnerStartDay(payload []byte) any {
	var result map[string]interface{}
	if err := json.Unmarshal(payload, &result); err != nil {
		return nil
	}
	if start := runnerStartTime(result); !start.IsZero() {
		return start.Format(time.DateOnly)
	}
	return nil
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

	t := time.Now()
	data.TestStartTime = &t
	return mrp.DB.Table("meshery_results").Save(convertMesheryResultToLocalRepresentation(&data)).Error
}

func marshalMesheryResultsPage(mrp *MesheryResultPage) []byte {
	res, _ := json.Marshal(mrp)

	return res
}

func convertLocalRepresentationSliceToMesheryResultSlice(local []*localMesheryResultDBRepresentation, log logger.Handler) (res []*MesheryResult) {
	for _, val := range local {
		r, _ := convertLocalRepresentationToMesheryResult(val, log)
		if r != nil {
			res = append(res, r)
		}
	}

	return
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
