package models

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/meshery/schemas/models/core"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/helpers/utils"
	"github.com/meshery/meshkit/database"
	meshkitpatterns "github.com/meshery/meshkit/models/patterns"
	corev1beta2 "github.com/meshery/schemas/models/v1beta2/core"
	"github.com/meshery/schemas/models/v1beta3/environment"
	"github.com/sirupsen/logrus"
	// NOTE: workspace_persister uses v1beta3/workspace for the canonical
	// camelCase wire form (Phase 5 identifier-naming flip). Designs nested
	// inside workspace pages still ride on v1beta1/pattern because both
	// v1beta1 and v1beta3 workspace schemas type their Designs field
	// against v1beta1/pattern.MesheryPattern; retyping that field is an
	// upstream schemas concern.
	patternv1beta1 "github.com/meshery/schemas/models/v1beta1/pattern"
	viewv1beta2 "github.com/meshery/schemas/models/v1beta2/view"
	workspace "github.com/meshery/schemas/models/v1beta3/workspace"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// WorkspacePersister is the persister for persisting
// workspaces on the database
type WorkspacePersister struct {
	DB *database.Handler
}

// uuidPtr returns a pointer to the given core.Uuid. Schemas generated
// from meshery/schemas v1.0.9+ use `*core.Uuid` for optional UUID
// fields, so callers building those struct literals need a pointer to
// a local copy. Extracting this out of the hot loop in GetWorkspaces
// keeps the struct literal readable.
func uuidPtr(u core.Uuid) *core.Uuid {
	return &u
}

func (wp *WorkspacePersister) fetchUserDetails() *User {
	return LocalProviderUser()
}

// GetWorkspaces returns all of the workspaces
func (wp *WorkspacePersister) GetWorkspaces(orgID, search, order, page, pageSize, filter string) ([]byte, error) {
	if wp == nil || wp.DB == nil {
		return nil, ErrDBConnection
	}
	// Sanitize the order input
	order = SanitizeOrderInput(order, []string{"created_at", "updated_at", "name"})
	if order == "" {
		order = defaultOrderUpdatedAtDesc
	}

	query := wp.DB.Model(&workspace.Workspace{})

	// Filter by organization ID
	if orgID != "" {
		query = query.Where("organization_id = ?", orgID)
	}

	if search != "" {
		like := "%" + strings.ToLower(search) + "%"
		query = query.Where("lower(name) like ?", like)
	}

	if page == "" {
		page = "0"
	}

	if pageSize == "" {
		pageSize = "10"
	}

	dynamicKeys := []string{"owner", "organization_id"}
	query = utils.ApplyFilters(query, filter, dynamicKeys)
	query = query.Order(order)

	pageUint, err := strconv.ParseUint(page, 10, 32)
	if err != nil {
		return nil, ErrPageNumber(err)
	}

	var pageSizeUint uint64
	if pageSize != "all" {
		pageSizeUint, err = strconv.ParseUint(pageSize, 10, 32)
		if err != nil {
			return nil, ErrPageSize(err)
		}
	}

	// Count total records
	count := int64(0)
	if err := query.Table("workspaces").Count(&count).Error; err != nil {
		return nil, ErrDBRead(err)
	}

	workspacesFetched := []workspace.Workspace{}
	// Fetch all workspaces if pageSize is "all"
	if pageSize == "all" {
		if err := query.Find(&workspacesFetched).Error; err != nil {
			return nil, ErrDBRead(err)
		}
	} else {
		// Fetch workspaces with pagination
		if err := Paginate(uint(pageUint), uint(pageSizeUint))(query).Find(&workspacesFetched).Error; err != nil {
			return nil, ErrDBRead(err)
		}
	}

	// Convert fetched workspaces to AvailableWorkspace type
	availableWorkspaces := make([]workspace.AvailableWorkspace, 0, len(workspacesFetched))
	for _, ws := range workspacesFetched {
		aw := workspace.AvailableWorkspace{
			CreatedAt:      ws.CreatedAt,
			DeletedAt:      ws.DeletedAt,
			Description:    ws.Description,
			ID:             ws.ID,
			Metadata:       ws.Metadata,
			Name:           ws.Name,
			OrganizationID: uuidPtr(ws.OrganizationID),
			OwnerID:        ws.Owner,
			UpdatedAt:      ws.UpdatedAt,
		}
		availableWorkspaces = append(availableWorkspaces, aw)
	}

	// Prepare the response
	workspacesPage := &workspace.WorkspacePage{
		Page:       int(pageUint),
		PageSize:   len(workspacesFetched),
		TotalCount: int(count),
		Workspaces: availableWorkspaces,
	}

	// Marshal the response to JSON
	wsJSON, err := json.Marshal(workspacesPage)
	if err != nil {
		return nil, err
	}

	return wsJSON, nil
}

func (wp *WorkspacePersister) SaveWorkspace(workspace *workspace.Workspace) ([]byte, error) {
	if wp == nil || wp.DB == nil {
		return nil, ErrDBConnection
	}
	if workspace == nil {
		return nil, ErrInvalidWorkspace(errors.New("workspace cannot be nil"))
	}
	if workspace.ID == uuid.Nil {
		id, err := uuid.NewV4()
		if err != nil {
			return nil, ErrGenerateUUID(err)
		}
		workspace.ID = id
	}

	if err := wp.DB.Create(workspace).Error; err != nil {
		return nil, ErrDBCreate(err)
	}

	wsJSON, err := json.Marshal(workspace)
	if err != nil {
		return nil, err
	}

	return wsJSON, nil
}

// DeleteWorkspace deletes a workspace and cascades the removal to its associated
// environment, design, view, and team mapping tables in a transaction.
func (wp *WorkspacePersister) DeleteWorkspace(ws *workspace.Workspace) ([]byte, error) {
	if wp == nil || wp.DB == nil {
		return nil, ErrDBConnection
	}
	if ws == nil {
		return nil, ErrInvalidWorkspace(errors.New("workspace cannot be nil"))
	}
	var existing workspace.Workspace
	err := wp.DB.Where("id = ?", ws.ID).First(&existing).Error
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, ErrResultNotFound(err)
		}
		return nil, ErrDBRead(err)
	}

	err = wp.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Delete(ws).Error; err != nil {
			return err
		}
		if tx.Migrator().HasTable(&workspace.WorkspacesEnvironmentsMapping{}) {
			if err := tx.Where("workspace_id = ?", ws.ID).Delete(&workspace.WorkspacesEnvironmentsMapping{}).Error; err != nil {
				return err
			}
		}
		if tx.Migrator().HasTable(&workspace.WorkspacesDesignsMapping{}) {
			if err := tx.Where("workspace_id = ?", ws.ID).Delete(&workspace.WorkspacesDesignsMapping{}).Error; err != nil {
				return err
			}
		}
		if tx.Migrator().HasTable(&workspace.WorkspacesViewsMapping{}) {
			if err := tx.Where("workspace_id = ?", ws.ID).Delete(&workspace.WorkspacesViewsMapping{}).Error; err != nil {
				return err
			}
		}
		if tx.Migrator().HasTable(&workspace.WorkspacesTeamsMapping{}) {
			if err := tx.Where("workspace_id = ?", ws.ID).Delete(&workspace.WorkspacesTeamsMapping{}).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, ErrDBDelete(err, wp.fetchUserDetails().ID.String())
	}

	// Marshal the workspace to JSON
	wsJSON, err := json.Marshal(ws)
	if err != nil {
		return nil, err
	}

	return wsJSON, nil
}

func (wp *WorkspacePersister) UpdateWorkspaceByID(selectedWorkspace *workspace.Workspace) (*workspace.Workspace, error) {
	if wp == nil || wp.DB == nil {
		return nil, ErrDBConnection
	}
	if selectedWorkspace == nil {
		return nil, ErrInvalidWorkspace(errors.New("workspace cannot be nil"))
	}
	err := wp.DB.Save(selectedWorkspace).Error
	if err != nil {
		return nil, ErrDBPut(err)
	}

	updatedWorkspace := workspace.Workspace{}
	err = wp.DB.Model(&updatedWorkspace).Where("id = ?", selectedWorkspace.ID).First(&updatedWorkspace).Error
	if err != nil {
		return nil, ErrDBRead(err)
	}

	*selectedWorkspace = updatedWorkspace
	return selectedWorkspace, nil
}

// GetWorkspace returns a workspace by ID. A missing workspace is returned as ErrResultNotFound.
func (wp *WorkspacePersister) GetWorkspace(id core.Uuid) (*workspace.Workspace, error) {
	if wp == nil || wp.DB == nil {
		return nil, ErrDBConnection
	}
	workspace := workspace.Workspace{}
	query := wp.DB.Where("id = ?", id)
	err := query.First(&workspace).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrResultNotFound(err)
	}
	return &workspace, err
}

// GetWorkspaceByID returns a single workspace by ID
func (wp *WorkspacePersister) GetWorkspaceByID(workspaceID core.Uuid) ([]byte, error) {
	workspace, err := wp.GetWorkspace(workspaceID)
	if err != nil {
		return nil, err
	}
	// Marshal the workspace to JSON
	wsJSON, err := json.Marshal(workspace)
	if err != nil {
		return nil, err
	}

	return wsJSON, nil
}

// UpdateWorkspace updates a workspace's fields from the given payload and persists the change
func (wp *WorkspacePersister) UpdateWorkspace(workspaceID core.Uuid, payload *workspace.WorkspaceUpdatePayload) (*workspace.Workspace, error) {
	if wp == nil || wp.DB == nil {
		return nil, ErrDBConnection
	}
	if payload == nil {
		return nil, ErrInvalidWorkspace(errors.New("workspace update payload cannot be nil"))
	}
	ws, err := wp.GetWorkspace(workspaceID)
	if err != nil {
		return nil, err
	}

	if payload.Name != "" {
		ws.Name = payload.Name
	}
	if payload.Description != "" {
		ws.Description = payload.Description
	}
	if payload.Metadata != nil {
		ws.Metadata = payload.Metadata
	}
	organizationID := core.Uuid(payload.OrganizationID)
	if organizationID != uuid.Nil {
		ws.OrganizationID = organizationID
	}

	return wp.UpdateWorkspaceByID(ws)
}

// DeleteWorkspaceByID deletes a single workspace by ID
func (wp *WorkspacePersister) DeleteWorkspaceByID(workspaceID core.Uuid) ([]byte, error) {
	ws, err := wp.GetWorkspace(workspaceID)
	if err != nil {
		return nil, err
	}

	return wp.DeleteWorkspace(ws)
}

// upsertWorkspaceMapping adds memberID to a workspace's memberCol mapping and
// returns the active mapping, whether it already existed or won the insert race.
func upsertWorkspaceMapping[T any](db *database.Handler, memberCol string, workspaceID, memberID core.Uuid, newMapping func(core.Uuid, time.Time) T) ([]byte, error) {
	var result T
	pairWhere := "workspace_id = ? AND " + memberCol + " = ?"
	activeWhere := pairWhere + " AND deleted_at IS NULL"
	err := withSerializedWriteTransaction(db, func(tx *gorm.DB) error {
		var existing T
		found := tx.Where(activeWhere, workspaceID, memberID).Limit(1).Find(&existing)
		if found.Error != nil {
			return ErrDBRead(found.Error)
		}
		if found.RowsAffected > 0 {
			result = existing
			return nil
		}

		id, err := uuid.NewV4()
		if err != nil {
			return ErrGenerateUUID(err)
		}
		mapping := newMapping(id, time.Now())
		res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&mapping)
		if res.Error != nil {
			return ErrDBCreate(res.Error)
		}
		if res.RowsAffected == 0 {
			if err := tx.Where(activeWhere, workspaceID, memberID).First(&result).Error; err != nil {
				return ErrDBRead(err)
			}
			return nil
		}

		result = mapping
		return nil
	})
	if err != nil {
		return nil, err
	}
	return json.Marshal(result)
}

// AddEnvironmentToWorkspace adds an environment to a workspace. Adding one the
// workspace already has returns the existing mapping instead of a second row.
func (wp *WorkspacePersister) AddEnvironmentToWorkspace(workspaceID, environmentID core.Uuid) ([]byte, error) {
	if wp == nil || wp.DB == nil {
		return nil, ErrDBConnection
	}
	return upsertWorkspaceMapping(wp.DB, "environment_id", workspaceID, environmentID, func(id core.Uuid, now time.Time) workspace.WorkspacesEnvironmentsMapping {
		return workspace.WorkspacesEnvironmentsMapping{
			ID:            id,
			EnvironmentID: environmentID,
			WorkspaceID:   workspaceID,
			CreatedAt:     now,
			UpdatedAt:     now,
		}
	})
}

type WorkspaceFilter struct {
	Assigned  bool `json:"assigned"`
	DeletedAt bool `json:"deletedAt"`
}

// GetWorkspaceEnvironments returns environments for a workspace
func (wp *WorkspacePersister) GetWorkspaceEnvironments(workspaceID core.Uuid, search, order, page, pageSize, filter string) ([]byte, error) {
	if wp == nil || wp.DB == nil {
		return nil, ErrDBConnection
	}
	// Sanitize the order input
	order = SanitizeOrderInput(order, []string{"created_at", "updated_at", "name"})
	if order == "" {
		order = defaultOrderUpdatedAtDesc
	}
	// Parse the filter parameter
	var workspaceFilter WorkspaceFilter
	workspaceFilter.Assigned = true // Default to true
	if filter != "" {
		err := json.Unmarshal([]byte(filter), &workspaceFilter)
		if err != nil {
			return nil, err
		}
	}

	query := wp.DB.Table("environments AS e").Select("*")

	// Handle filter for whether environments are assigned or not
	if workspaceFilter.Assigned {
		// Environments assigned to the workspace
		query = query.Where("EXISTS (SELECT 1 FROM workspaces_environments_mappings AS wem WHERE e.id = wem.environment_id AND wem.workspace_id = ? AND wem.deleted_at IS NULL)", workspaceID)
	} else {
		// Environments not assigned to the workspace
		query = query.Where("NOT EXISTS (SELECT 1 FROM workspaces_environments_mappings AS wem WHERE e.id = wem.environment_id AND wem.workspace_id = ? AND wem.deleted_at IS NULL)", workspaceID)
	}

	if workspaceFilter.DeletedAt {
		query = query.Where("e.deleted_at IS NOT NULL")
	} else {
		query = query.Where("e.deleted_at IS NULL")
	}

	if search != "" {
		like := "%" + strings.ToLower(search) + "%"
		query = query.Where("lower(e.name) LIKE ? OR lower(e.description) LIKE ?", like, like)
	}

	// Apply additional filters
	dynamicKeys := []string{"owner", "organization_id"}
	query = utils.ApplyFilters(query, filter, dynamicKeys)
	query = query.Order(order)

	if page == "" {
		page = "0"
	}

	if pageSize == "" {
		pageSize = "10"
	}

	pageUint, err := strconv.ParseUint(page, 10, 32)
	if err != nil {
		return nil, ErrPageNumber(err)
	}

	var pageSizeUint uint64
	if pageSize != "all" {
		pageSizeUint, err = strconv.ParseUint(pageSize, 10, 32)
		if err != nil {
			return nil, ErrPageSize(err)
		}
	}

	count := int64(0)
	if err := query.Count(&count).Error; err != nil {
		return nil, ErrDBRead(err)
	}

	environmentsFetched := []environment.Environment{}
	if pageSize == "all" {
		if err := query.Find(&environmentsFetched).Error; err != nil {
			return nil, ErrDBRead(err)
		}
	} else {
		if err := Paginate(uint(pageUint), uint(pageSizeUint))(query).Find(&environmentsFetched).Error; err != nil {
			return nil, ErrDBRead(err)
		}
	}

	for i := range environmentsFetched {
		environmentsFetched[i].SchemaVersion = environmentSchemaVersion
	}

	environmentsPage := &environment.EnvironmentPage{
		Page:         int(pageUint),
		PageSize:     len(environmentsFetched),
		TotalCount:   int(count),
		Environments: environmentsFetched,
	}

	envsJSON, err := json.Marshal(environmentsPage)
	if err != nil {
		return nil, err
	}

	return envsJSON, nil
}

// DeleteEnvironmentFromWorkspace deletes an environment from a workspace.
// Every mapping of the pair is deleted, including duplicates stored before
// assignments were checked.
func (wp *WorkspacePersister) DeleteEnvironmentFromWorkspace(workspaceID, environmentID core.Uuid) ([]byte, error) {
	if wp == nil || wp.DB == nil {
		return nil, ErrDBConnection
	}
	var wsEnvMapping workspace.WorkspacesEnvironmentsMapping

	// Find the specific environment mapping
	if err := wp.DB.Where("workspace_id = ? AND environment_id = ? AND deleted_at IS NULL", workspaceID, environmentID).First(&wsEnvMapping).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, ErrResultNotFound(err)
		}
		return nil, ErrDBRead(err)
	}

	// Delete every mapping of the pair: rows added twice before assignments
	// were checked would otherwise keep the environment assigned.
	if err := wp.DB.Where("workspace_id = ? AND environment_id = ?", workspaceID, environmentID).Delete(&workspace.WorkspacesEnvironmentsMapping{}).Error; err != nil {
		return nil, ErrDBDelete(err, wp.fetchUserDetails().ID.String())
	}

	wsJSON, err := json.Marshal(wsEnvMapping)
	if err != nil {
		return nil, err
	}

	return wsJSON, nil
}

// AddDesignToWorkspace adds a design to a workspace. Adding one the
// workspace already has returns the existing mapping instead of a second row.
func (wp *WorkspacePersister) AddDesignToWorkspace(workspaceID, designID core.Uuid) ([]byte, error) {
	if wp == nil || wp.DB == nil {
		return nil, ErrDBConnection
	}
	return upsertWorkspaceMapping(wp.DB, "design_id", workspaceID, designID, func(id core.Uuid, now time.Time) workspace.WorkspacesDesignsMapping {
		return workspace.WorkspacesDesignsMapping{
			ID:          id,
			DesignID:    designID,
			WorkspaceID: workspaceID,
			CreatedAt:   now,
			UpdatedAt:   now,
		}
	})
}

// DeleteDesignFromWorkspace deletes a design from a workspace. Every mapping of
// the pair is deleted, including duplicates stored before assignments were
// checked.
func (wp *WorkspacePersister) DeleteDesignFromWorkspace(workspaceID, designID core.Uuid) ([]byte, error) {
	if wp == nil || wp.DB == nil {
		return nil, ErrDBConnection
	}
	var wsDesignMapping workspace.WorkspacesDesignsMapping

	// Find the specific design mapping
	if err := wp.DB.Where("workspace_id = ? AND design_id = ? AND deleted_at IS NULL", workspaceID, designID).First(&wsDesignMapping).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, ErrResultNotFound(err)
		}
		return nil, ErrDBRead(err)
	}

	// Delete every mapping of the pair: rows added twice before assignments
	// were checked would otherwise keep the design assigned.
	if err := wp.DB.Where("workspace_id = ? AND design_id = ?", workspaceID, designID).Delete(&workspace.WorkspacesDesignsMapping{}).Error; err != nil {
		return nil, ErrDBDelete(err, wp.fetchUserDetails().ID.String())
	}

	wsJSON, err := json.Marshal(wsDesignMapping)
	if err != nil {
		return nil, err
	}

	return wsJSON, nil
}

func (wp *WorkspacePersister) GetWorkspaceDesigns(workspaceID core.Uuid, search, order, page, pageSize, filter string, visibility []string) ([]byte, error) {
	if wp == nil || wp.DB == nil {
		return nil, ErrDBConnection
	}
	// Sanitize the order input
	order = SanitizeOrderInput(order, []string{"created_at", "updated_at", "name"})
	if order == "" {
		order = defaultOrderUpdatedAtDesc
	}

	// Parse the filter parameter
	var workspaceFilter WorkspaceFilter
	workspaceFilter.Assigned = true // Default to true
	if filter != "" {
		err := json.Unmarshal([]byte(filter), &workspaceFilter)
		if err != nil {
			return nil, err
		}
	}

	// Build the query to find designs associated with the given workspace ID
	query := wp.DB.Table("meshery_patterns AS d").Select("*")

	// Build the query to find designs associated with the given workspace ID
	if workspaceFilter.Assigned {
		// Designs assigned to the workspace
		query = query.Where("EXISTS (SELECT 1 FROM workspaces_designs_mappings AS wdm WHERE d.id = wdm.design_id AND wdm.workspace_id = ? AND wdm.deleted_at IS NULL)", workspaceID)
	} else {
		// Designs not assigned to the workspace
		query = query.Where("NOT EXISTS (SELECT 1 FROM workspaces_designs_mappings AS wdm WHERE d.id = wdm.design_id AND wdm.workspace_id = ? AND wdm.deleted_at IS NULL)", workspaceID)
	}

	if search != "" {
		like := "%" + strings.ToLower(search) + "%"
		query = query.Where("lower(d.name) LIKE ?", like)
	}

	dynamicKeys := []string{"owner", "organization_id"}
	query = utils.ApplyFilters(query, filter, dynamicKeys)
	query = query.Order(order)

	// Handle pagination
	if page == "" {
		page = "0"
	}

	if pageSize == "" {
		pageSize = "10"
	}

	pageUint, err := strconv.ParseUint(page, 10, 64)
	if err != nil {
		return nil, ErrPageNumber(err)
	}

	var pageSizeUint uint64
	if pageSize != "all" {
		pageSizeUint, err = strconv.ParseUint(pageSize, 10, 64)
		if err != nil {
			return nil, ErrPageSize(err)
		}
	}

	count := int64(0)
	if err := query.Count(&count).Error; err != nil {
		return nil, ErrDBRead(err)
	}

	designsFetched := []*MesheryPattern{}
	if pageSize == "all" {
		if err := query.Find(&designsFetched).Error; err != nil {
			return nil, ErrDBRead(err)
		}
	} else {
		if err := Paginate(uint(pageUint), uint(pageSizeUint))(query).Find(&designsFetched).Error; err != nil {
			return nil, ErrDBRead(err)
		}
	}

	for _, d := range designsFetched {
		stampLocalProviderOwner(d)
	}

	schemaDesigns, err := schemaMesheryPatterns(designsFetched)
	if err != nil {
		return nil, err
	}

	designsPage := &workspace.MesheryDesignPage{
		Page:       int(pageUint),
		PageSize:   len(designsFetched),
		TotalCount: int(count),
		Designs:    schemaDesigns,
	}

	designsJSON, err := json.Marshal(designsPage)
	if err != nil {
		return nil, err
	}

	return designsJSON, nil
}

// resolvedAliasesV1beta2ToV1beta1 converts canonical v1beta2 ResolvedAlias
// entries to the core.ResolvedAlias snake_case wire shape expected by
// v1beta1/pattern.PatternFile.
func resolvedAliasesV1beta2ToV1beta1(src *map[string]corev1beta2.ResolvedAlias) *map[string]core.ResolvedAlias {
	if src == nil {
		return nil
	}
	dst := make(map[string]core.ResolvedAlias, len(*src))
	for key, alias := range *src {
		dst[key] = core.ResolvedAlias{
			AliasComponentId:      alias.AliasComponentId,
			ImmediateParentId:     alias.ImmediateParentId,
			ImmediateRefFieldPath: append([]string(nil), alias.ImmediateRefFieldPath...),
			RelationshipId:        alias.RelationshipId,
			ResolvedParentId:      alias.ResolvedParentId,
			ResolvedRefFieldPath:  append([]string(nil), alias.ResolvedRefFieldPath...),
		}
	}
	return &dst
}

// schemaMesheryPatternFile converts a stored design's raw YAML/JSON patternFile
// into the v1beta1 PatternFile wire shape. Malformed or unconvertible non-empty
// payloads are intentionally non-fatal: a warning is logged and nil is returned
// so one corrupted design does not fail the entire workspace design listing
// (empty inputs return nil quietly). If corrupted rows should instead fail the
// listing, propagate the error from here.
func schemaMesheryPatternFile(p *MesheryPattern) *patternv1beta1.PatternFile {
	if p == nil || p.PatternFile == "" {
		return nil
	}
	designID := "<nil>"
	if p.ID != nil {
		designID = p.ID.String()
	}
	pf, err := meshkitpatterns.GetPatternFormat(p.PatternFile)
	if err != nil {
		logrus.Warnf("workspace designs: failed to parse patternFile for design %s: %v", designID, err)
		return nil
	}
	if pf == nil {
		return nil
	}
	rawPF, err := json.Marshal(pf)
	if err != nil {
		logrus.Warnf("workspace designs: failed to marshal parsed patternFile for design %s: %v", designID, err)
		return nil
	}
	var v1beta1PF patternv1beta1.PatternFile
	if err := json.Unmarshal(rawPF, &v1beta1PF); err != nil {
		logrus.Warnf("workspace designs: failed to convert patternFile to v1beta1 for design %s: %v", designID, err)
		return nil
	}
	if pf.Metadata != nil && pf.Metadata.ResolvedAliases != nil {
		if v1beta1PF.Metadata == nil {
			v1beta1PF.Metadata = &patternv1beta1.PatternFile_Metadata{}
		}
		v1beta1PF.Metadata.ResolvedAliases = resolvedAliasesV1beta2ToV1beta1(pf.Metadata.ResolvedAliases)
	}
	return &v1beta1PF
}

func schemaMesheryPatterns(patterns []*MesheryPattern) ([]patternv1beta1.MesheryPattern, error) {
	// MesheryPattern persists patternFile as a raw YAML/JSON string, whereas
	// the v1beta1 workspace design page expects *patternv1beta1.PatternFile.
	// Shadow PatternFile with the parsed v1beta1 struct during the JSON bridge so
	// GetWorkspaceDesigns can serialize non-empty design pages without failing
	// json.Unmarshal on a string value.
	type patternWireEnvelope struct {
		*MesheryPattern
		PatternFile *patternv1beta1.PatternFile `json:"patternFile,omitempty"`
	}

	validPatterns := make([]*MesheryPattern, 0, len(patterns))
	envelopes := make([]patternWireEnvelope, 0, len(patterns))
	for _, p := range patterns {
		if p == nil {
			continue
		}
		validPatterns = append(validPatterns, p)
		envelopes = append(envelopes, patternWireEnvelope{
			MesheryPattern: p,
			PatternFile:    schemaMesheryPatternFile(p),
		})
	}
	if len(envelopes) == 0 {
		return []patternv1beta1.MesheryPattern{}, nil
	}

	encoded, err := json.Marshal(envelopes)
	if err != nil {
		return nil, err
	}

	decoded := []patternv1beta1.MesheryPattern{}
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		return nil, err
	}

	// The two contracts spell the owner differently - MesheryPattern emits
	// "userId" (schemas v1beta3 design.MesheryPattern) while the v1beta1
	// workspace design page declares "user_id" - so the round-trip above cannot
	// carry it. Copy it across the version boundary explicitly, otherwise every
	// workspace design listing reports the nil UUID as its owner.
	for i := range decoded {
		if i >= len(validPatterns) || validPatterns[i].UserID == nil {
			continue
		}
		decoded[i].UserId = *validPatterns[i].UserID
	}

	return decoded, nil
}

// AddViewToWorkspace adds a view to a workspace. Adding one the workspace
// already has returns the existing mapping instead of a second row.
func (wp *WorkspacePersister) AddViewToWorkspace(workspaceID, viewID core.Uuid) ([]byte, error) {
	if wp == nil || wp.DB == nil {
		return nil, ErrDBConnection
	}
	return upsertWorkspaceMapping(wp.DB, "view_id", workspaceID, viewID, func(id core.Uuid, now time.Time) workspace.WorkspacesViewsMapping {
		return workspace.WorkspacesViewsMapping{
			ID:          id,
			ViewID:      viewID,
			WorkspaceID: workspaceID,
			CreatedAt:   now,
			UpdatedAt:   now,
		}
	})
}

// DeleteViewFromWorkspace deletes a view from a workspace. Every mapping of
// the pair is deleted, including duplicates stored before assignments were
// checked.
func (wp *WorkspacePersister) DeleteViewFromWorkspace(workspaceID, viewID core.Uuid) ([]byte, error) {
	if wp == nil || wp.DB == nil {
		return nil, ErrDBConnection
	}
	var wsViewMapping workspace.WorkspacesViewsMapping

	if err := wp.DB.Where("workspace_id = ? AND view_id = ? AND deleted_at IS NULL", workspaceID, viewID).First(&wsViewMapping).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, ErrResultNotFound(err)
		}
		return nil, ErrDBRead(err)
	}

	// Delete every mapping of the pair, including duplicates stored before
	// assignments were checked.
	if err := wp.DB.Where("workspace_id = ? AND view_id = ?", workspaceID, viewID).Delete(&workspace.WorkspacesViewsMapping{}).Error; err != nil {
		return nil, ErrDBDelete(err, wp.fetchUserDetails().ID.String())
	}

	wsJSON, err := json.Marshal(wsViewMapping)
	if err != nil {
		return nil, err
	}

	return wsJSON, nil
}

// isResourceTableAbsent reports whether the database has a workspace mapping
// table but not the table of the resources it maps. AutoMigrateSystemTables
// creates no meshery_views or teams table, so on a local install there is
// nothing to list, which is not a failed read. The mapping table is checked as
// well because HasTable also reports false when its own query fails: a lost
// connection or an unmigrated database must still surface as an error.
func (wp *WorkspacePersister) isResourceTableAbsent(resourceTable, mappingTable string) bool {
	migrator := wp.DB.Migrator()
	return !migrator.HasTable(resourceTable) && migrator.HasTable(mappingTable)
}

func (wp *WorkspacePersister) GetWorkspaceViews(workspaceID core.Uuid, search, order, page, pageSize, filter string) ([]byte, error) {
	if wp == nil || wp.DB == nil {
		return nil, ErrDBConnection
	}
	order = SanitizeOrderInput(order, []string{"created_at", "updated_at", "name"})
	if order == "" {
		order = defaultOrderUpdatedAtDesc
	}

	var workspaceFilter WorkspaceFilter
	workspaceFilter.Assigned = true
	if filter != "" {
		err := json.Unmarshal([]byte(filter), &workspaceFilter)
		if err != nil {
			return nil, err
		}
	}

	query := wp.DB.Table("meshery_views AS v").Select("*")

	if workspaceFilter.Assigned {
		query = query.Where("EXISTS (SELECT 1 FROM workspaces_views_mappings AS wvm WHERE v.id = wvm.view_id AND wvm.workspace_id = ? AND wvm.deleted_at IS NULL)", workspaceID)
	} else {
		query = query.Where("NOT EXISTS (SELECT 1 FROM workspaces_views_mappings AS wvm WHERE v.id = wvm.view_id AND wvm.workspace_id = ? AND wvm.deleted_at IS NULL)", workspaceID)
	}

	if workspaceFilter.DeletedAt {
		query = query.Where("v.deleted_at IS NOT NULL")
	} else {
		query = query.Where("v.deleted_at IS NULL")
	}

	if search != "" {
		like := "%" + strings.ToLower(search) + "%"
		query = query.Where("lower(v.name) LIKE ?", like)
	}

	dynamicKeys := []string{"owner", "organization_id"}
	query = utils.ApplyFilters(query, filter, dynamicKeys)
	query = query.Order(order)

	if page == "" {
		page = "0"
	}
	if pageSize == "" {
		pageSize = "10"
	}

	viewsFetched := []viewv1beta2.MesheryViewWithLocation{}
	pageUint, err := strconv.ParseUint(page, 10, 32)
	if err != nil {
		return nil, ErrPageNumber(err)
	}

	var pageSizeUint uint64
	if pageSize != "all" {
		pageSizeUint, err = strconv.ParseUint(pageSize, 10, 32)
		if err != nil {
			return nil, ErrPageSize(err)
		}
	}

	count := int64(0)
	if !wp.isResourceTableAbsent("meshery_views", "workspaces_views_mappings") {
		if err := query.Count(&count).Error; err != nil {
			return nil, ErrDBRead(err)
		}

		pageQuery := query
		if pageSize != "all" {
			pageQuery = Paginate(uint(pageUint), uint(pageSizeUint))(query)
		}
		if err := pageQuery.Find(&viewsFetched).Error; err != nil {
			return nil, ErrDBRead(err)
		}
	}

	viewsPage := &viewv1beta2.MesheryViewPage{
		Page:       int(pageUint),
		PageSize:   len(viewsFetched),
		TotalCount: int(count),
		Views:      viewsFetched,
	}

	viewsJSON, err := json.Marshal(viewsPage)
	if err != nil {
		return nil, err
	}

	return viewsJSON, nil
}

// AddTeamToWorkspace adds a team to a workspace. Adding one the workspace
// already has returns the existing mapping instead of a second row.
func (wp *WorkspacePersister) AddTeamToWorkspace(workspaceID, teamID core.Uuid) ([]byte, error) {
	if wp == nil || wp.DB == nil {
		return nil, ErrDBConnection
	}
	return upsertWorkspaceMapping(wp.DB, "team_id", workspaceID, teamID, func(id core.Uuid, now time.Time) workspace.WorkspacesTeamsMapping {
		return workspace.WorkspacesTeamsMapping{
			ID:          id,
			TeamID:      teamID,
			WorkspaceID: workspaceID,
			CreatedAt:   now,
			UpdatedAt:   now,
		}
	})
}

// DeleteTeamFromWorkspace deletes a team from a workspace. Every mapping of
// the pair is deleted, including duplicates stored before assignments were
// checked.
func (wp *WorkspacePersister) DeleteTeamFromWorkspace(workspaceID, teamID core.Uuid) ([]byte, error) {
	if wp == nil || wp.DB == nil {
		return nil, ErrDBConnection
	}
	var wsTeamMapping workspace.WorkspacesTeamsMapping

	if err := wp.DB.Where("workspace_id = ? AND team_id = ? AND deleted_at IS NULL", workspaceID, teamID).First(&wsTeamMapping).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, ErrResultNotFound(err)
		}
		return nil, ErrDBRead(err)
	}

	// Delete every mapping of the pair, including duplicates stored before
	// assignments were checked.
	if err := wp.DB.Where("workspace_id = ? AND team_id = ?", workspaceID, teamID).Delete(&workspace.WorkspacesTeamsMapping{}).Error; err != nil {
		return nil, ErrDBDelete(err, wp.fetchUserDetails().ID.String())
	}

	wsJSON, err := json.Marshal(wsTeamMapping)
	if err != nil {
		return nil, err
	}

	return wsJSON, nil
}

func (wp *WorkspacePersister) GetWorkspaceTeams(workspaceID core.Uuid, search, order, page, pageSize, filter string) ([]byte, error) {
	if wp == nil || wp.DB == nil {
		return nil, ErrDBConnection
	}
	order = SanitizeOrderInput(order, []string{"created_at", "updated_at", "name"})
	if order == "" {
		order = defaultOrderUpdatedAtDesc
	}

	var workspaceFilter WorkspaceFilter
	workspaceFilter.Assigned = true
	if filter != "" {
		err := json.Unmarshal([]byte(filter), &workspaceFilter)
		if err != nil {
			return nil, err
		}
	}

	query := wp.DB.Table("teams AS t").Select("*")

	if workspaceFilter.Assigned {
		query = query.Where("EXISTS (SELECT 1 FROM workspaces_teams_mappings AS wtm WHERE t.id = wtm.team_id AND wtm.workspace_id = ? AND wtm.deleted_at IS NULL)", workspaceID)
	} else {
		query = query.Where("NOT EXISTS (SELECT 1 FROM workspaces_teams_mappings AS wtm WHERE t.id = wtm.team_id AND wtm.workspace_id = ? AND wtm.deleted_at IS NULL)", workspaceID)
	}

	if workspaceFilter.DeletedAt {
		query = query.Where("t.deleted_at IS NOT NULL")
	} else {
		query = query.Where("t.deleted_at IS NULL")
	}

	if search != "" {
		like := "%" + strings.ToLower(search) + "%"
		query = query.Where("lower(t.name) LIKE ?", like)
	}

	dynamicKeys := []string{"owner", "organization_id"}
	query = utils.ApplyFilters(query, filter, dynamicKeys)
	query = query.Order(order)

	if page == "" {
		page = "0"
	}
	if pageSize == "" {
		pageSize = "10"
	}

	type Team struct {
		ID        core.Uuid  `json:"id" db:"id"`
		Name      string     `json:"name" db:"name"`
		CreatedAt time.Time  `json:"createdAt" db:"created_at"`
		UpdatedAt time.Time  `json:"updatedAt" db:"updated_at"`
		DeletedAt *time.Time `json:"deletedAt,omitempty" db:"deleted_at"`
	}

	teamsFetched := []Team{}
	pageUint, err := strconv.ParseUint(page, 10, 32)
	if err != nil {
		return nil, ErrPageNumber(err)
	}

	var pageSizeUint uint64
	if pageSize != "all" {
		pageSizeUint, err = strconv.ParseUint(pageSize, 10, 32)
		if err != nil {
			return nil, ErrPageSize(err)
		}
	}

	count := int64(0)
	if !wp.isResourceTableAbsent("teams", "workspaces_teams_mappings") {
		if err := query.Count(&count).Error; err != nil {
			return nil, ErrDBRead(err)
		}

		pageQuery := query
		if pageSize != "all" {
			pageQuery = Paginate(uint(pageUint), uint(pageSizeUint))(query)
		}
		if err := pageQuery.Find(&teamsFetched).Error; err != nil {
			return nil, ErrDBRead(err)
		}
	}

	type TeamPage struct {
		Page       int    `json:"page"`
		PageSize   int    `json:"pageSize"`
		TotalCount int    `json:"totalCount"`
		Teams      []Team `json:"teams"`
	}

	teamsPage := &TeamPage{
		Page:       int(pageUint),
		PageSize:   len(teamsFetched),
		TotalCount: int(count),
		Teams:      teamsFetched,
	}

	teamsJSON, err := json.Marshal(teamsPage)
	if err != nil {
		return nil, err
	}

	return teamsJSON, nil
}
