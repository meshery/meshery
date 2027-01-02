package models

import (
	"encoding/json"
	"math"
	"strings"
	"time"

	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/schemas/models/core"
	"gorm.io/gorm"
)

const (
	defaultOrderTestStartTimeDesc = "julianday(test_start_time) desc nulls last"
	mesheryResultsLookupBatchSize = 900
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
	query := mrp.DB.Table("meshery_results").Where("performance_profile = ?", profileID)
	return mrp.fetchResultsPage(query, page, pageSize, search, order, "", "", log)
}

// GetAllResults returns a page of results, newest test first by default. from
// and to are YYYY-MM-DD dates, both inclusive, compared against the date each
// test was recorded on in its own offset, which is the date the performance
// calendar displays it on. A bound that is empty or not a valid date is not
// applied; a non-empty one that does not parse is logged.
func (mrp *MesheryResultsPersister) GetAllResults(page, pageSize uint64, search, order, from, to string, log logger.Handler) ([]byte, error) {
	query := mrp.DB.Table("meshery_results")
	return mrp.fetchResultsPage(query, page, pageSize, search, order, from, to, log)
}

func (mrp *MesheryResultsPersister) fetchResultsPage(query *gorm.DB, page, pageSize uint64, search, order, from, to string, log logger.Handler) ([]byte, error) {
	switch SanitizeOrderInput(order, []string{"test_start_time", "name", "mesh"}) {
	case "test_start_time asc":
		order = "julianday(test_start_time) asc nulls last"
	case "test_start_time desc":
		order = defaultOrderTestStartTimeDesc
	case "name asc":
		order = "name COLLATE NOCASE asc"
	case "name desc":
		order = "name COLLATE NOCASE desc"
	case "mesh asc":
		order = "mesh COLLATE NOCASE asc"
	case "mesh desc":
		order = "mesh COLLATE NOCASE desc"
	default:
		order = defaultOrderTestStartTimeDesc
	}

	// test_start_time is stored as text in the offset it was recorded in: its
	// first ten characters are the recorded date.
	if resultsDateBoundValid("from", from, log) {
		query = query.Where("substr(test_start_time, 1, 10) >= ?", from)
	}
	if resultsDateBoundValid("to", to, log) {
		query = query.Where("substr(test_start_time, 1, 10) <= ?", to)
	}

	// The results DB is SQLite. julianday reads the stored offset and keeps
	// fractional seconds, so runs in the same second still sort by start time;
	// id desc breaks ties deterministically.
	orderedQuery := query.Order(order).Order("id desc")
	var res []*localMesheryResultDBRepresentation
	var count int64
	var err error
	if search = strings.TrimSpace(search); search != "" {
		res, count, err = mrp.fetchSearchedResults(orderedQuery, page, pageSize, search)
		if err != nil {
			return nil, err
		}
	} else {
		if err = query.Count(&count).Error; err != nil {
			return nil, err
		}
		err = Paginate(uint(page), uint(pageSize))(orderedQuery).Find(&res).Error
	}

	resultPage := &MesheryResultPage{
		Page:       page,
		PageSize:   pageSize,
		TotalCount: int(count),
		Results:    convertLocalRepresentationSliceToMesheryResultSlice(res, log),
	}

	return marshalMesheryResultsPage(resultPage), err
}

type resultSearchCandidate struct {
	ID   core.Uuid
	Name string
	Mesh string
}

// fetchSearchedResults applies Unicode-aware case-insensitive literal matching
// in Go because SQLite's built-in lower() and LIKE only fold ASCII letters.
// It scans only (id, name, mesh) in the already-ordered query and fetches full
// rows only for the requested page.
func (mrp *MesheryResultsPersister) fetchSearchedResults(orderedQuery *gorm.DB, page, pageSize uint64, search string) ([]*localMesheryResultDBRepresentation, int64, error) {
	var candidates []resultSearchCandidate
	if err := orderedQuery.Select("id", "name", "mesh").Find(&candidates).Error; err != nil {
		return nil, 0, err
	}

	needle := strings.ToLower(search)
	matchedIDs := make([]core.Uuid, 0)
	for _, c := range candidates {
		if strings.Contains(strings.ToLower(c.Name), needle) || strings.Contains(strings.ToLower(c.Mesh), needle) {
			matchedIDs = append(matchedIDs, c.ID)
		}
	}

	count := int64(len(matchedIDs))
	var pageIDs []core.Uuid
	if pageSize > 0 {
		total := uint64(len(matchedIDs))
		if page <= math.MaxUint64/pageSize {
			start := page * pageSize
			if start < total {
				end := total
				if pageSize < total-start {
					end = start + pageSize
				}
				pageIDs = matchedIDs[start:end]
			}
		}
	}
	if len(pageIDs) == 0 {
		return nil, count, nil
	}

	byID := make(map[core.Uuid]*localMesheryResultDBRepresentation, len(pageIDs))
	for start := 0; start < len(pageIDs); start += mesheryResultsLookupBatchSize {
		end := start + mesheryResultsLookupBatchSize
		if end > len(pageIDs) {
			end = len(pageIDs)
		}
		var batch []*localMesheryResultDBRepresentation
		if err := mrp.DB.Table("meshery_results").Where("id IN ?", pageIDs[start:end]).Find(&batch).Error; err != nil {
			return nil, count, err
		}
		for _, row := range batch {
			byID[row.ID] = row
		}
	}
	ordered := make([]*localMesheryResultDBRepresentation, 0, len(pageIDs))
	for _, id := range pageIDs {
		if row, ok := byID[id]; ok {
			ordered = append(ordered, row)
		}
	}
	return ordered, count, nil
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
