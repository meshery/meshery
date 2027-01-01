package models

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Masterminds/semver/v3"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/meshery/schemas/models/core"
	design "github.com/meshery/schemas/models/v1beta3/design"
	schemasWorkspace "github.com/meshery/schemas/models/v1beta3/workspace"

	"github.com/gofrs/uuid"
	"gopkg.in/yaml.v2"

	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/encoding"
	"github.com/meshery/meshkit/models/catalog/v1alpha1"
	"github.com/meshery/meshkit/models/patterns"
)

// MesheryPatternPersister stores and retrieves local designs.
type MesheryPatternPersister struct {
	DB *database.Handler
}

// stampLocalProviderOwner sets the built-in provider's single user as the
// design owner. MesheryPattern.UserID/User are gorm:"-" (never a DB column),
// and the local provider is single-user, so every design it persists is owned
// by the local "meshery" user. Emitting userId plus the embedded user profile
// matches the schemas v1beta3 design.MesheryPattern wire contract, so the UI
// resolves the owner without a second lookup - this is the root-cause fix for
// the design Info modal's "Owner: undefined undefined".
//
// Published designs are left untouched: on the built-in provider those are the
// seeded community catalog, which the local user neither authored nor owns.
// The guard lives here rather than at the call sites so no read path can opt
// out of it - GetMesheryPatterns accepts a visibility filter and can therefore
// return published designs too.
func stampLocalProviderOwner(p *MesheryPattern) {
	if p == nil || !LocalProviderOwnsContent(p.Visibility) {
		return
	}
	id := LocalProviderUserID
	p.UserID = &id
	p.User = LocalProviderContentUser()
}

// MesheryPatternPage represents a page of designs.
type MesheryPatternPage struct {
	Page       uint64            `json:"page"`
	PageSize   uint64            `json:"pageSize"`
	TotalCount int               `json:"totalCount"`
	Patterns   []*MesheryPattern `json:"patterns"`
}

// designsUpdatedAfter applies the same cutoff to the count and the paginated read.
func designsUpdatedAfter(query *gorm.DB, after string) *gorm.DB {
	if after == "" {
		return query
	}
	after = strings.Replace(strings.TrimSpace(after), " ", "T", 1)
	var cutoff time.Time
	var err error
	for _, layout := range []string{
		time.RFC3339Nano,
		"2006-01-02T15:04:05",
		"2006-01-02T15:04Z07:00",
		"2006-01-02T15:04",
		time.DateOnly,
	} {
		cutoff, err = time.Parse(layout, after)
		if err == nil {
			break
		}
	}
	if err != nil {
		return query.Where("1 = 0")
	}
	if query.Name() != "sqlite" {
		return query.Where("updated_at > ?", cutoff)
	}
	// Apply the stored offset numerically: Go can persist offsets outside the
	// range SQLite accepts in a date literal. Normalize only the whole minute.
	// Seconds within a minute retain all nine Go fractional digits in a REAL.
	cutoff = cutoff.UTC()
	return query.Where(`(
   unixepoch(substr(updated_at, 1, 16)) -
     (CASE substr(updated_at, -6, 1) WHEN '+' THEN 1 WHEN '-' THEN -1 ELSE 0 END) *
     (CAST(substr(updated_at, -5, 2) AS INTEGER) * 3600 + CAST(substr(updated_at, -2) AS INTEGER) * 60),
   CASE WHEN substr(updated_at, 17, 1) = ':' THEN CAST(substr(updated_at, 18) AS REAL) ELSE 0 END
 ) > (?, CAST(? AS REAL))`, cutoff.Truncate(time.Minute).Unix(), cutoff.Format("05.000000000"))
}

// GetMesheryPatterns returns a page of local designs matching the supplied filters.
func (mpp *MesheryPatternPersister) GetMesheryPatterns(search, order string, page, pageSize uint64, updatedAfter string, visibility []string) ([]byte, error) {
	order = SanitizeOrderInput(order, []string{"created_at", "updated_at", "name", "visibility"})

	if order == "" {
		order = defaultOrderUpdatedAtDesc
	}

	count := int64(0)
	patterns := []*MesheryPattern{}

	query := mpp.DB.Table("meshery_patterns")

	if len(visibility) > 0 {
		query = query.Where("visibility in (?)", visibility)
	}

	query = designsUpdatedAfter(query, updatedAfter).Order(order)

	if search != "" {
		like := "%" + strings.ToLower(search) + "%"
		query = query.Where("(lower(meshery_patterns.name) like ?)", like)
	}

	query.Count(&count)
	Paginate(uint(page), uint(pageSize))(query).Find(&patterns)

	for _, p := range patterns {
		stampLocalProviderOwner(p)
	}

	mesheryPatternPage := &MesheryPatternPage{
		Page:       page,
		PageSize:   pageSize,
		TotalCount: int(count),
		Patterns:   patterns,
	}

	return marshalMesheryPatternPage(mesheryPatternPage), nil
}

// GetMesheryCatalogPatterns returns the published patterns, narrowed by content
// class, technology and type. A pattern has to match every filter that is set,
// and any value of a filter is enough to match it.
func (mpp *MesheryPatternPersister) GetMesheryCatalogPatterns(page, pageSize, search, order string, class, technology, patternType []string) ([]byte, error) {
	var err error
	order = SanitizeOrderInput(order, []string{"created_at", "updated_at", "name"})

	if order == "" {
		order = defaultOrderUpdatedAtDesc
	}

	var pg int
	if page != "" {
		pg, err = strconv.Atoi(page)

		if err != nil || pg < 0 {
			pg = 0
		}
	} else {
		pg = 0
	}

	// 0 page size is for all records
	var pgSize int
	if pageSize != "" {
		pgSize, err = strconv.Atoi(pageSize)

		if err != nil || pgSize < 0 {
			pgSize = 0
		}
	} else {
		pgSize = 0
	}

	patterns := []MesheryPattern{}

	query := mpp.DB.Where("visibility = ?", Published).Order(order)

	if search != "" {
		like := "%" + strings.ToLower(search) + "%"
		query = query.Where("(lower(meshery_patterns.name) like ?)", like)
	}

	var count int64
	if class, technology, patternType = nonEmpty(class), nonEmpty(technology), nonEmpty(patternType); len(class)+len(technology)+len(patternType) != 0 {
		// Catalog data is stored as serialized JSON, so it is matched here
		// instead of in a query that every database would need its own form of.
		if err = query.Find(&patterns).Error; err != nil {
			return nil, err
		}
		patterns = slices.DeleteFunc(patterns, func(p MesheryPattern) bool {
			return !matchesCatalogFilters(p.CatalogData, class, technology, patternType)
		})
		count = int64(len(patterns))
		if pgSize != 0 {
			// A page past the end is empty. Dividing first keeps a huge page
			// or page size from overflowing.
			start := len(patterns)
			if pg <= len(patterns)/pgSize {
				start = pg * pgSize
			}
			patterns = patterns[start:]
			patterns = patterns[:min(pgSize, len(patterns))]
		}
	} else {
		err = query.Model(&MesheryPattern{}).Count(&count).Error

		if err != nil {
			return nil, err
		}

		if pgSize != 0 {
			Paginate(uint(pg), uint(pgSize))(query).Find(&patterns)
		} else {
			query.Find(&patterns)
		}
	}

	response := PatternsAPIResponse{
		Page:       uint(pg),
		PageSize:   uint(pgSize),
		TotalCount: uint(count),
		Patterns:   patterns,
	}

	marshalledResponse, _ := json.Marshal(response)
	return marshalledResponse, nil
}

// nonEmpty drops the empty values, which a query param without a value yields.
func nonEmpty(values []string) []string {
	return slices.DeleteFunc(slices.Clone(values), func(v string) bool { return v == "" })
}

// matchesCatalogFilters reports whether a design's catalog data matches every
// filter that has values, ignoring case. A design without a content class
// counts as community content.
func matchesCatalogFilters(data v1alpha1.CatalogData, class, technology, patternType []string) bool {
	matches := func(filter []string, value string) bool {
		return slices.ContainsFunc(filter, func(f string) bool { return strings.EqualFold(f, value) })
	}
	if len(class) != 0 && !matches(class, data.ContentClass.String()) {
		return false
	}
	if len(patternType) != 0 && !matches(patternType, string(data.Type)) {
		return false
	}
	return len(technology) == 0 || slices.ContainsFunc(data.Compatibility, func(c v1alpha1.CatalogDataCompatibility) bool {
		return matches(technology, string(c))
	})
}

// CloneMesheryPattern saves a private copy of a design under a new ID. The copy
// is a new design: it keeps the source's content and import source, but gets
// its own creation time, zero usage counters and no catalog data, and its
// design file carries the copy's id and name at the first version.
func (mpp *MesheryPatternPersister) CloneMesheryPattern(patternID string, clonePatternRequest *MesheryClonePatternRequestBody) ([]byte, error) {
	var mesheryPattern MesheryPattern
	patternUUID, err := uuid.FromString(patternID)
	if err != nil {
		return nil, ErrInvalidUUID(err)
	}
	err = mpp.DB.First(&mesheryPattern, patternUUID).Error
	if err != nil || *mesheryPattern.ID == uuid.Nil {
		return nil, fmt.Errorf("unable to get design: %w", err)
	}

	id, err := uuid.NewV4()
	if err != nil {
		return nil, err
	}

	pf, err := patterns.GetPatternFormat(mesheryPattern.PatternFile)
	if err != nil {
		return nil, err
	}
	patterns.AssignVersion(pf)
	// Splice the copy's id, name and first version into the source file
	// instead of re-marshalling the parsed design, which drops unmodelled
	// data (design metadata, component styles, metadata.dependsOn).
	patternFile, err := savedPatternFile(mesheryPattern.PatternFile, pf.Version, &id, &clonePatternRequest.Name)
	if err != nil {
		return nil, err
	}

	// Build the row from scratch so nothing that belongs to the source row,
	// such as created_at or the usage counters, carries over. Timestamps are
	// left nil for gorm to set on insert. It is inserted directly because
	// SaveMesheryPattern would bump the version of a file already at 0.0.1.
	clone := MesheryPattern{
		ID:            &id,
		Name:          clonePatternRequest.Name,
		PatternFile:   patternFile,
		Location:      mesheryPattern.Location,
		Visibility:    Private,
		Type:          mesheryPattern.Type,
		SourceContent: mesheryPattern.SourceContent,
	}
	if err := mpp.DB.Create(&clone).Error; err != nil {
		return nil, ErrDBCreate(err)
	}

	stampLocalProviderOwner(&clone)
	return marshalMesheryPatterns([]MesheryPattern{clone}), nil
}

// DeleteMesheryPattern deletes a pattern by ID and removes any associated
// workspace design mappings in a database transaction. A design that does not
// exist is reported as ErrResultNotFound.
func (mpp *MesheryPatternPersister) DeleteMesheryPattern(id core.Uuid) ([]byte, error) {
	pattern := MesheryPattern{}
	// Deleting the mappings first makes the transaction open with a write.
	// SQLite fails a transaction that reads before writing with "database is
	// locked" when another writer overlaps, so HasTable stays outside it too.
	hasMappings := mpp.DB.Migrator().HasTable(&schemasWorkspace.WorkspacesDesignsMapping{})
	err := mpp.DB.Transaction(func(tx *gorm.DB) error {
		if hasMappings {
			if err := tx.Where("design_id = ?", id).Delete(&schemasWorkspace.WorkspacesDesignsMapping{}).Error; err != nil {
				return err
			}
		}
		res := tx.Where("id = ?", id).Limit(1).Find(&pattern)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return tx.Delete(&pattern).Error
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrResultNotFound(fmt.Errorf("design %s not found", id.String()))
	}
	if err != nil {
		return nil, ErrDBDelete(err, "")
	}

	return marshalMesheryPattern(&pattern), nil
}

// DeleteMesheryPatterns batch deletes the specified patterns and cleans up their
// associated workspace design mappings within a database transaction.
func (mpp *MesheryPatternPersister) DeleteMesheryPatterns(patterns MesheryPatternDeleteRequestBody) ([]byte, error) {
	var deletedMaptterns []MesheryPattern
	err := mpp.DB.Transaction(func(tx *gorm.DB) error {
		for _, pObj := range patterns.Patterns {
			id := uuid.FromStringOrNil(pObj.ID)
			pattern := MesheryPattern{ID: &id}
			if err := tx.Delete(&pattern).Error; err != nil {
				return err
			}
			if tx.Migrator().HasTable(&schemasWorkspace.WorkspacesDesignsMapping{}) {
				if err := tx.Where("design_id = ?", id).Delete(&schemasWorkspace.WorkspacesDesignsMapping{}).Error; err != nil {
					return err
				}
			}
			deletedMaptterns = append(deletedMaptterns, pattern)
		}
		return nil
	})
	if err != nil {
		return nil, ErrDBDelete(err, "")
	}

	return marshalMesheryPatterns(deletedMaptterns), nil
}

// SaveMesheryPattern inserts a new design, or updates an existing one with only
// the non-zero fields of pattern. A design saved without an ID keeps the version
// its file carries (0.0.1 when it carries none); a save with an ID (an update,
// or a clone/seed that minted its own ID) bumps the patch of the file's version,
// or of the stored one when that is higher. A save with ExpectedUpdatedAt fails
// with ErrDesignChanged, writing nothing, when the stored design has another
// update time or is gone.
func (mpp *MesheryPatternPersister) SaveMesheryPattern(pattern *MesheryPattern) ([]byte, error) {
	return mpp.saveMesheryPattern(pattern, false)
}

// SaveConvertedMesheryPattern updates the design file of an existing design
// from a conversion snapshot. It never inserts: a design deleted since the
// conversion read leaves no matching row, so the save fails instead of
// re-creating it.
func (mpp *MesheryPatternPersister) SaveConvertedMesheryPattern(pattern *MesheryPattern) ([]byte, error) {
	return mpp.saveMesheryPattern(pattern, true)
}

// saveMesheryPattern reads the stored version and writes the design in one
// transaction, so two saves at the same time cannot get the same version. The
// submitted file is parsed first, to not hold the write lock meanwhile. A save
// without an ID has no stored version to compare with and only inserts.
func (mpp *MesheryPatternPersister) saveMesheryPattern(pattern *MesheryPattern, converted bool) ([]byte, error) {
	if pattern == nil {
		return nil, ErrNilPattern()
	}
	pf, err := patterns.GetPatternFormat(pattern.PatternFile)
	if err != nil {
		return nil, err
	}
	if pattern.ID == nil {
		return mpp.saveParsedPattern(pattern, pf, converted)
	}

	var body []byte
	var saveErr error
	err = mpp.DB.Transaction(func(tx *gorm.DB) error {
		// Open with a write so SQLite takes its write lock before the first
		// read, as in ReplaceSeededPatterns.
		if err := tx.Exec("UPDATE meshery_patterns SET id = id WHERE 1 = 0").Error; err != nil {
			return err
		}
		txPersister := &MesheryPatternPersister{DB: &database.Handler{DB: tx}}
		body, saveErr = txPersister.saveParsedPattern(pattern, pf, converted)
		return saveErr
	})
	if err != nil && saveErr == nil {
		// The transaction itself failed (begin, write lock or commit), so
		// nothing was saved. A failed read is reported through saveErr.
		return nil, ErrDBPut(err)
	}
	return body, saveErr
}

// saveParsedPattern saves pattern, whose parsed file is pf.
func (mpp *MesheryPatternPersister) saveParsedPattern(pattern *MesheryPattern, pf *design.PatternFile, converted bool) ([]byte, error) {
	isNew := pattern.ID == nil
	if converted {
		if isNew {
			err := ErrDBPut(fmt.Errorf("converted design save requires an existing design"))
			return marshalSaveError(err), err
		}
	} else if isNew {
		id, err := uuid.NewV4()
		if err != nil {
			return nil, ErrGenerateUUID(err)
		}

		pattern.ID = &id
	}

	// An ID may also be supplied for a new row (for example by a client or
	// catalog seeding); only an existing row is an update.
	exists := converted
	var storedUpdatedAt *time.Time
	if !isNew {
		var stored []MesheryPattern
		if err := mpp.DB.Select("id", "pattern_file", "updated_at").Where("id = ?", *pattern.ID).Limit(1).Find(&stored).Error; err != nil {
			return nil, ErrDBRead(err)
		}
		if len(stored) > 0 {
			exists = true
			storedUpdatedAt = stored[0].UpdatedAt
			// A save without a design file does not write it, so there is no
			// version to move up.
			if !pattern.PatternFileOmitted {
				raiseToStoredVersion(pf, stored[0].PatternFile)
			}
		}
	}
	if expected := pattern.ExpectedUpdatedAt; expected != nil &&
		(storedUpdatedAt == nil || !storedUpdatedAt.Equal(*expected)) {
		err := ErrDesignChanged(*pattern.ID)
		return marshalSaveError(err), err
	}

	// A save stores the file with the version it assigned, so a design created
	// or imported without one reports 0.0.1 instead of no version at all.
	if err := setSavedVersion(pf, isNew); err != nil {
		return marshalSaveError(err), err
	}
	var newID *core.Uuid
	if !exists && pattern.Visibility != Published {
		newID = pattern.ID
	}
	submittedFile := pattern.PatternFile
	stored, err := savedPatternFile(submittedFile, pf.Version, newID, nil)
	if err != nil {
		return nil, err
	}
	pattern.PatternFile = stored

	// Stamp before marshalling so the save/clone response carries the same
	// owner contract as the GET paths. UserID/User are gorm:"-", so this is
	// response shaping only - nothing extra is persisted.
	stampLocalProviderOwner(pattern)

	updated := exists
	if converted {
		err = mpp.updateConvertedSavedColumns(pattern)
	} else if exists {
		err = mpp.updateSavedColumns(pattern)
	} else {
		suppliedVisibility := pattern.Visibility
		if pattern.Visibility == "" {
			pattern.Visibility = Private
		}
		res := mpp.DB.Clauses(clause.OnConflict{DoNothing: true}).Create(pattern)
		if res.Error != nil {
			return marshalMesheryPatterns([]MesheryPattern{*pattern}), ErrDBCreate(res.Error)
		}
		if res.RowsAffected == 0 {
			// A concurrent save inserted this ID first: update it like any
			// existing row, without the insert-only visibility default.
			pattern.Visibility = suppliedVisibility
			updated = true
			err = mpp.updateSavedColumns(pattern)
		}
	}

	// The saved struct holds only what the request carried; respond with the
	// stored row so the response shows the columns the update preserved.
	if updated && err == nil {
		var stored MesheryPattern
		if err = mpp.DB.First(&stored, "id = ?", *pattern.ID).Error; err != nil {
			err = ErrDBRead(err)
		} else {
			stampLocalProviderOwner(&stored)
			pattern = &stored
		}
	}

	return marshalMesheryPatterns([]MesheryPattern{*pattern}), err
}

// raiseToStoredVersion moves pf to the stored design's version when that is
// higher or pf has none, so the bump that follows never repeats a version. A
// save can carry an older version because an open editor or a second tab still
// holds the copy it loaded. A stored design whose version cannot be read is
// skipped, so that a save with a valid version can still replace it, and an
// invalid submitted version is left for setSavedVersion to reject.
func raiseToStoredVersion(pf *design.PatternFile, storedFile string) {
	storedDesign, err := patterns.GetPatternFormat(storedFile)
	if err != nil {
		return
	}
	stored, err := semver.NewVersion(storedDesign.Version)
	if err != nil {
		return
	}
	if pf.Version != "" {
		submitted, err := semver.NewVersion(pf.Version)
		if err != nil || !stored.GreaterThan(submitted) {
			return
		}
	}
	pf.Version = storedDesign.Version
}

// setSavedVersion sets the version a save stores: isNew is true only for a save
// without an ID, which keeps the version its file carries (0.0.1 when none);
// any save with an ID gets a patch bump of the file's version. A patch number
// that is already the highest possible is rejected, as it would wrap to 0.
func setSavedVersion(pf *design.PatternFile, isNew bool) error {
	supplied := pf.Version
	if isNew && supplied != "" {
		parsed, err := semver.NewVersion(supplied)
		if err != nil {
			return ErrInvalidDesignVersion(supplied, err)
		}
		pf.Version = parsed.String()
		return nil
	}
	next, err := patterns.GetNextVersion(pf)
	if err != nil {
		return ErrInvalidDesignVersion(supplied, err)
	}
	if parsed, err := semver.NewVersion(supplied); err == nil && parsed.Patch() == math.MaxUint64 {
		return ErrInvalidDesignVersion(supplied, fmt.Errorf("the patch number cannot go any higher"))
	}
	pf.Version = next
	return nil
}

// savedPatternFile stamps the version and, for a new local user design, its ID
// (and, for a clone, its name)
// into the submitted file instead of re-marshalling the parsed design:
// yaml.Marshal drops keys the schema leaves
// unmodelled (PatternFile_Metadata.AdditionalProperties is yaml:"-"), so the
// save would lose submitted metadata it does not know.
//
// JSON input is spliced as map[string]json.RawMessage, keeping every nested
// value byte-identical: decoding into map[string]interface{} turns numbers
// into float64, so a buildId above 2^53 was stored as 9.007199254740992e+15.
// The stored file stays JSON; readers parse with meshkit encoding.Unmarshal,
// which accepts JSON and YAML.
func savedPatternFile(patternFile, version string, newID *core.Uuid, newName *string) (string, error) {
	if json.Valid([]byte(patternFile)) {
		var doc map[string]json.RawMessage
		if err := json.Unmarshal([]byte(patternFile), &doc); err != nil {
			return "", err
		}
		if doc == nil {
			doc = map[string]json.RawMessage{}
		}
		bytv, err := json.Marshal(version)
		if err != nil {
			return "", err
		}
		doc["version"] = bytv
		if newID != nil {
			id, err := json.Marshal(newID)
			if err != nil {
				return "", err
			}
			doc["id"] = id
		}
		if newName != nil {
			name, err := json.Marshal(*newName)
			if err != nil {
				return "", err
			}
			doc["name"] = name
		}
		byt, err := json.Marshal(doc)
		if err != nil {
			return "", err
		}
		return string(byt), nil
	}
	var doc map[string]interface{}
	if err := encoding.Unmarshal([]byte(patternFile), &doc); err != nil {
		return "", err
	}
	if doc == nil {
		doc = map[string]interface{}{}
	}
	doc["version"] = version
	if newID != nil {
		doc["id"] = newID.String()
	}
	if newName != nil {
		doc["name"] = *newName
	}
	byt, err := yaml.Marshal(doc)
	if err != nil {
		return "", err
	}
	return string(byt), nil
}

// updateSavedColumns updates an existing design with the columns the save
// carries. A save carries only some of them - POST /api/pattern builds the
// record from DesignPostPayload, which has no source content, type or creation
// time - so Updates skips zero-valued fields and those columns keep their
// stored values. created_at and the usage counters are never written by a save,
// and pattern_file is not written when the request carried no design file.
func (mpp *MesheryPatternPersister) updateSavedColumns(pattern *MesheryPattern) error {
	omit := []string{"created_at", "view_count", "share_count", "download_count", "clone_count", "deployment_count"}
	if pattern.PatternFileOmitted {
		omit = append(omit, "pattern_file")
	}
	res := mpp.DB.Model(pattern).Omit(omit...).Updates(pattern)
	// updated_at always changes, so no affected row means the design was
	// deleted after the existence check.
	if res.Error == nil && res.RowsAffected == 0 {
		res.Error = fmt.Errorf("design %s was deleted while saving", pattern.ID)
	}
	if res.Error != nil {
		return ErrDBPut(res.Error)
	}
	return nil
}

// updateConvertedSavedColumns rewrites only the design file of an existing row.
// It matches on the primary key alone, so a design deleted since the conversion
// read is never re-inserted; a concurrent edit is overwritten like any other
// save.
func (mpp *MesheryPatternPersister) updateConvertedSavedColumns(pattern *MesheryPattern) error {
	res := mpp.DB.Model(&MesheryPattern{}).
		Where("id = ?", *pattern.ID).
		UpdateColumns(map[string]interface{}{
			"pattern_file": pattern.PatternFile,
			"updated_at":   time.Now(),
		})
	if res.Error == nil && res.RowsAffected == 0 {
		res.Error = fmt.Errorf("design %s was deleted while converting", *pattern.ID)
	}
	if res.Error != nil {
		return ErrDBPut(res.Error)
	}
	return nil
}

// SaveMesheryPatterns batch inserts the given patterns
func (mpp *MesheryPatternPersister) SaveMesheryPatterns(mesheryPatterns []MesheryPattern) ([]byte, error) {
	finalPatterns := []MesheryPattern{}
	for _, pattern := range mesheryPatterns {

		pf, err := patterns.GetPatternFormat(pattern.PatternFile)
		if err != nil {
			return nil, err
		}

		if pattern.Visibility == "" {
			pattern.Visibility = Private
		}
		isNew := pattern.ID == nil
		if isNew {
			id, err := uuid.NewV4()
			if err != nil {
				return nil, ErrGenerateUUID(err)
			}
			pattern.ID = &id
		}

		if err := setSavedVersion(pf, isNew); err != nil {
			return marshalSaveError(err), err
		}
		var newID *core.Uuid
		if pattern.Visibility != Published {
			newID = pattern.ID
		}
		stored, err := savedPatternFile(pattern.PatternFile, pf.Version, newID, nil)
		if err != nil {
			return nil, err
		}
		pattern.PatternFile = stored

		stampLocalProviderOwner(&pattern)

		finalPatterns = append(finalPatterns, pattern)
	}

	return marshalMesheryPatterns(finalPatterns), mpp.DB.Create(finalPatterns).Error
}

// publishedDesignID returns the stable catalog design ID embedded in a
// pattern's PatternFile, if present.
func publishedDesignID(pattern *MesheryPattern) (uuid.UUID, bool) {
	if pattern == nil || strings.TrimSpace(pattern.PatternFile) == "" {
		return uuid.Nil, false
	}
	pf, err := patterns.GetPatternFormat(pattern.PatternFile)
	if err != nil || pf == nil || pf.ID == uuid.Nil {
		return uuid.Nil, false
	}
	return pf.ID, true
}

// ReplaceSeededPatterns makes the published designs in the database mirror the
// supplied set, which SeedContent derives from the on-disk catalog directory.
//
// A supplied design reuses an existing published design's row ID when their
// catalog design IDs parsed from PatternFile match, so workspace mappings
// keyed by design_id keep resolving to the reseeded design after a catalog
// reload. Exact catalog design IDs and legacy content without a design ID
// claim their matching rows first; only then may an unmatched ID-bearing design
// fall back to a same-name legacy row without a design ID. Content without a
// design ID matches only legacy rows by name so it cannot claim an ID-bearing
// row's ID and workspace mappings. If duplicate published rows share a name,
// each supplied design reuses at most one of their IDs; remaining IDs are
// dropped and mappings to them are remapped only when they belong to the same
// catalog design (or to legacy content without a design ID), and removed
// otherwise.
// Replacement still drops designs whose catalog file has since been removed
// upstream, which an upsert would leave orphaned; delete and inserts share one
// transaction so a failure part-way through rolls back, rather than committing
// the delete and leaving the catalog empty.
//
// Scoped by visibility so private user-authored designs never match. That
// treats published rows as seeded catalog entries, an assumption tracked in
// meshery/meshery#25954.
func (mpp *MesheryPatternPersister) ReplaceSeededPatterns(seeded []*MesheryPattern) error {
	hasMappings := mpp.DB.Migrator().HasTable(&schemasWorkspace.WorkspacesDesignsMapping{})
	return mpp.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("UPDATE meshery_patterns SET id = id WHERE 1 = 0").Error; err != nil {
			return err
		}
		var existing []MesheryPattern
		if err := tx.Where("visibility = ?", Published).Find(&existing).Error; err != nil {
			return err
		}
		existingByDesignID := make(map[uuid.UUID][]uuid.UUID, len(existing))
		existingNoIDByName := make(map[string][]uuid.UUID, len(existing))
		reservedIDs := make(map[uuid.UUID]struct{}, len(existing))
		for _, pattern := range existing {
			if pattern.ID == nil || *pattern.ID == uuid.Nil {
				continue
			}
			reservedIDs[*pattern.ID] = struct{}{}
			if designID, ok := publishedDesignID(&pattern); ok {
				existingByDesignID[designID] = append(existingByDesignID[designID], *pattern.ID)
			} else {
				existingNoIDByName[pattern.Name] = append(existingNoIDByName[pattern.Name], *pattern.ID)
			}
		}

		if err := tx.Where("visibility = ?", Published).
			Delete(&MesheryPattern{}).Error; err != nil {
			return err
		}

		txPersister := &MesheryPatternPersister{
			DB: &database.Handler{DB: tx, Mutex: &sync.Mutex{}},
		}
		usedIDs := make(map[uuid.UUID]struct{}, len(seeded))
		retainedByDesignID := make(map[uuid.UUID]uuid.UUID, len(seeded))
		retainedByName := make(map[string]uuid.UUID, len(seeded))
		retainedLegacyByName := make(map[string]uuid.UUID, len(seeded))
		reusedIDs := make(map[uuid.UUID]struct{}, len(existing))
		takeExistingID := func(ids []uuid.UUID) (uuid.UUID, []uuid.UUID, bool) {
			for len(ids) > 0 {
				id := ids[0]
				ids = ids[1:]
				if _, reused := reusedIDs[id]; reused {
					continue
				}
				return id, ids, true
			}
			return uuid.Nil, ids, false
		}
		assignedIDs := make([]uuid.UUID, len(seeded))
		hasAssignedID := make([]bool, len(seeded))
		// Match exact catalog design IDs and legacy seeds before applying the
		// ID-bearing fallback, so a legacy seed keeps its same-name row even
		// when an ID-bearing seed appears earlier in the catalog.
		for i, pattern := range seeded {
			if pattern == nil {
				continue
			}
			designID, hasDesignID := publishedDesignID(pattern)
			if hasDesignID {
				id, remaining, ok := takeExistingID(existingByDesignID[designID])
				existingByDesignID[designID] = remaining
				if ok {
					assignedIDs[i] = id
					hasAssignedID[i] = true
				}
				continue
			}
			id, remaining, ok := takeExistingID(existingNoIDByName[pattern.Name])
			existingNoIDByName[pattern.Name] = remaining
			if ok {
				assignedIDs[i] = id
				hasAssignedID[i] = true
			}
		}
		for i, pattern := range seeded {
			if pattern == nil || hasAssignedID[i] {
				continue
			}
			if _, hasDesignID := publishedDesignID(pattern); !hasDesignID {
				continue
			}
			id, remaining, ok := takeExistingID(existingNoIDByName[pattern.Name])
			existingNoIDByName[pattern.Name] = remaining
			if ok {
				assignedIDs[i] = id
				hasAssignedID[i] = true
			}
		}
		for i, pattern := range seeded {
			if pattern == nil {
				continue
			}
			designID, hasDesignID := publishedDesignID(pattern)
			if hasAssignedID[i] {
				id := assignedIDs[i]
				pattern.ID = &id
				reusedIDs[id] = struct{}{}
				if hasDesignID {
					retainedByDesignID[designID] = id
				} else if _, retained := retainedLegacyByName[pattern.Name]; !retained {
					retainedLegacyByName[pattern.Name] = id
				}
				if _, retained := retainedByName[pattern.Name]; !retained {
					retainedByName[pattern.Name] = id
				}
			} else if pattern.ID == nil || *pattern.ID == uuid.Nil {
				pattern.ID = nil
			} else if _, reserved := reservedIDs[*pattern.ID]; reserved {
				pattern.ID = nil
			} else if _, used := usedIDs[*pattern.ID]; used {
				pattern.ID = nil
			}
			if _, err := txPersister.SaveMesheryPattern(pattern); err != nil {
				return err
			}
			if pattern.ID != nil {
				usedIDs[*pattern.ID] = struct{}{}
			}
		}

		for _, pattern := range existing {
			if pattern.ID == nil || *pattern.ID == uuid.Nil {
				continue
			}
			id := *pattern.ID
			if _, reused := reusedIDs[id]; reused {
				continue
			}
			var retained uuid.UUID
			var ok bool
			if designID, hasDesignID := publishedDesignID(&pattern); hasDesignID {
				// Only transfer mappings to a retained row for the same catalog
				// design, never to a different design that happens to share a name.
				retained, ok = retainedByDesignID[designID]
			} else {
				retained, ok = retainedLegacyByName[pattern.Name]
				if !ok {
					retained, ok = retainedByName[pattern.Name]
				}
			}
			if ok {
				if err := remapWorkspaceDesignMappings(tx, id, retained, hasMappings); err != nil {
					return err
				}
			} else if err := deleteWorkspaceDesignMappings(tx, id, hasMappings); err != nil {
				return err
			}
		}
		return nil
	})
}

func deleteWorkspaceDesignMappings(tx *gorm.DB, designID uuid.UUID, hasMappings bool) error {
	if !hasMappings {
		return nil
	}
	return tx.Where("design_id = ?", designID).Delete(&schemasWorkspace.WorkspacesDesignsMapping{}).Error
}

func remapWorkspaceDesignMappings(tx *gorm.DB, fromID, toID uuid.UUID, hasMappings bool) error {
	if !hasMappings || fromID == toID {
		return nil
	}
	var mappings []schemasWorkspace.WorkspacesDesignsMapping
	if err := tx.Where("design_id = ? AND deleted_at IS NULL", fromID).Find(&mappings).Error; err != nil {
		return err
	}
	handled := make(map[uuid.UUID]bool, len(mappings))
	for _, mapping := range mappings {
		workspaceID := uuid.UUID(mapping.WorkspaceID)
		if handled[workspaceID] {
			if err := tx.Where("workspace_id = ? AND design_id = ?", workspaceID, fromID).
				Delete(&schemasWorkspace.WorkspacesDesignsMapping{}).Error; err != nil {
				return err
			}
			continue
		}
		handled[workspaceID] = true
		var existing int64
		if err := tx.Model(&schemasWorkspace.WorkspacesDesignsMapping{}).
			Where("workspace_id = ? AND design_id = ? AND deleted_at IS NULL", workspaceID, toID).
			Count(&existing).Error; err != nil {
			return err
		}
		if existing > 0 {
			if err := tx.Where("workspace_id = ? AND design_id = ?", workspaceID, fromID).
				Delete(&schemasWorkspace.WorkspacesDesignsMapping{}).Error; err != nil {
				return err
			}
			continue
		}
		if err := tx.Model(&schemasWorkspace.WorkspacesDesignsMapping{}).
			Where("id = ?", mapping.ID).
			Updates(map[string]interface{}{"design_id": toID, "updated_at": time.Now()}).Error; err != nil {
			return err
		}
	}
	return nil
}

// GetMesheryPattern returns the stored design. A design that does not exist
// is reported as ErrResultNotFound, which carries a 404 for the handler; no
// body is returned alongside an error.
func (mpp *MesheryPatternPersister) GetMesheryPattern(id core.Uuid) ([]byte, error) {
	var mesheryPattern MesheryPattern

	if err := mpp.DB.First(&mesheryPattern, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrResultNotFound(err)
		}
		return nil, err
	}
	stampLocalProviderOwner(&mesheryPattern)
	return marshalMesheryPattern(&mesheryPattern), nil
}

func (mpp *MesheryPatternPersister) GetMesheryPatternSource(id core.Uuid) ([]byte, error) {
	var mesheryPattern MesheryPattern
	err := mpp.DB.First(&mesheryPattern, id).Error
	return mesheryPattern.SourceContent, err
}

func marshalMesheryPatternPage(mpp *MesheryPatternPage) []byte {
	res, _ := json.Marshal(mpp)

	return res
}

func marshalMesheryPattern(mp *MesheryPattern) []byte {
	res, _ := json.Marshal(mp)

	return res
}

func marshalMesheryPatterns(mps []MesheryPattern) []byte {
	res, _ := json.Marshal(mps)

	return res
}

// marshalSaveError is what a failed save returns as its body: the design
// handlers render a body that parses as a MeshKit error verbatim, the same
// contract a remote provider's error body follows.
func marshalSaveError(err error) []byte {
	res, _ := json.Marshal(err)

	return res
}
