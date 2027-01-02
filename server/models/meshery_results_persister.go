package models

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/schemas/models/core"
	"gorm.io/gorm"
)

type MesheryResultsPersister struct {
	DB *database.Handler
}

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

func (mrp *MesheryResultsPersister) GetResults(page, pageSize uint64, search, order, profileID string, log logger.Handler) ([]byte, error) {
	var res []*localMesheryResultDBRepresentation
	var count int64

	buildQuery := func() *gorm.DB {
		query := mrp.DB.Table("meshery_results").Where("performance_profile = ?", profileID)
		if search != "" {
			escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.ToLower(search))
			query = query.Where(`lower(name) like ? escape '\'`, "%"+escaped+"%")
		}
		return query
	}

	err := buildQuery().Count(&count).Error
	if err != nil {
		return nil, err
	}

	query := buildQuery()
	switch SanitizeOrderInput(order, []string{"name", "mesh", "test_start_time"}) {
	case "name asc":
		query = query.Order("lower(name) asc")
	case "name desc":
		query = query.Order("lower(name) desc")
	case "mesh asc":
		query = query.Order("lower(mesh) asc")
	case "mesh desc":
		query = query.Order("lower(mesh) desc")
	case "test_start_time asc":
		query = query.Order("julianday(test_start_time) asc nulls last")
	case "test_start_time desc":
		query = query.Order("julianday(test_start_time) desc nulls last")
	default:
		query = query.Order("julianday(test_start_time) desc nulls last")
	}
	query = query.Order("id asc")

	err = Paginate(uint(page), uint(pageSize))(query).Find(&res).Error

	resultPage := &MesheryResultPage{
		Page:       page,
		PageSize:   pageSize,
		TotalCount: int(count),
		Results:    convertLocalRepresentationSliceToMesheryResultSlice(res, log),
	}

	return marshalMesheryResultsPage(resultPage), err
}

// GetAllResults returns a page of results, newest test first. from and to are
// YYYY-MM-DD dates, both inclusive, compared against the date each test was
// recorded on in its own offset, which is the date the performance calendar
// displays it on. A bound that is empty or not a valid date is not applied; a
// non-empty one that does not parse is logged.
func (mrp *MesheryResultsPersister) GetAllResults(page, pageSize uint64, from, to string, log logger.Handler) ([]byte, error) {
	var res []*localMesheryResultDBRepresentation
	var count int64
	query := mrp.DB.Table("meshery_results")

	// test_start_time is stored as text in the offset it was recorded in: its
	// first ten characters are the recorded date.
	if resultsDateBoundValid("from", from, log) {
		query = query.Where("substr(test_start_time, 1, 10) >= ?", from)
	}
	if resultsDateBoundValid("to", to, log) {
		query = query.Where("substr(test_start_time, 1, 10) <= ?", to)
	}
	// The results DB is SQLite. julianday reads the stored offset and keeps
	// fractional seconds, so runs in the same second still sort by start time.
	query = query.Order("julianday(test_start_time) desc").Order("id desc")

	err := query.Count(&count).Error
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

// resultsDateBoundValid reports whether value is a YYYY-MM-DD date, and logs a
// non-empty value that is not, so a bad caller shows up instead of the query
// quietly covering every result.
func resultsDateBoundValid(name, value string, log logger.Handler) bool {
	if value == "" {
		return false
	}
	if _, err := time.Parse(time.DateOnly, value); err != nil {
		if log != nil {
			log.Warn(ErrResultsDateBound(name, value, err))
		}
		return false
	}
	return true
}
