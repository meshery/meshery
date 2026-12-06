package models

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/meshery/schemas/models/core"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/helpers/utils"
	isql "github.com/meshery/meshery/server/internal/sql"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/models/catalog/v1alpha1"
	catalogv1beta1 "github.com/meshery/schemas/models/v1beta1/catalog"
	"github.com/meshery/schemas/models/v1beta3/environment"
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

	// Count total records
	count := int64(0)
	query.Table("workspaces").Count(&count)

	workspacesFetched := []workspace.Workspace{}
	pageUint, err := strconv.ParseUint(page, 10, 32)
	if err != nil {
		return nil, ErrPageNumber(err)
	}
	// Fetch all workspaces if pageSize is "all"
	if pageSize == "all" {
		query.Find(&workspacesFetched)
	} else {
		// Convert page and pageSize from string to uint
		pageSizeUint, err := strconv.ParseUint(pageSize, 10, 32)
		if err != nil {
			return nil, ErrPageSize(err)
		}

		// Fetch workspaces with pagination
		Paginate(uint(pageUint), uint(pageSizeUint))(query).Find(&workspacesFetched)
	}

	// Convert fetched workspaces to AvailableWorkspace type
	availableWorkspaces := make([]workspace.AvailableWorkspace, 0, len(workspacesFetched))
	for _, ws := range workspacesFetched {
		aw := workspace.AvailableWorkspace{
			CreatedAt:      ws.CreatedAt,
			DeletedAt:      ws.DeletedAt,
			Description:    ws.Description,
			ID:             ws.ID,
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

// AddEnvironmentToWorkspace adds an environment to a workspace. Adding one the
// workspace already has returns the existing mapping instead of a second row.
func (wp *WorkspacePersister) AddEnvironmentToWorkspace(workspaceID, environmentID core.Uuid) ([]byte, error) {
	if wp == nil || wp.DB == nil {
		return nil, ErrDBConnection
	}
	var existing workspace.WorkspacesEnvironmentsMapping
	found := wp.DB.Where("workspace_id = ? AND environment_id = ?", workspaceID, environmentID).Limit(1).Find(&existing)
	if found.Error != nil {
		return nil, ErrDBRead(found.Error)
	}
	if found.RowsAffected > 0 {
		return json.Marshal(existing)
	}

	wsEnvMapping := workspace.WorkspacesEnvironmentsMapping{
		EnvironmentID: environmentID,
		WorkspaceID:   workspaceID,
		CreatedAt:     time.Now(),
		UpdatedAt:     time.Now(),
	}

	id, err := uuid.NewV4()
	if err != nil {
		return nil, ErrGenerateUUID(err)
	}
	wsEnvMapping.ID = id

	// Add environment to workspace
	if err := wp.DB.Create(wsEnvMapping).Error; err != nil {
		return nil, ErrDBCreate(err)
	}

	wsJSON, err := json.Marshal(wsEnvMapping)
	if err != nil {
		return nil, err
	}

	return wsJSON, nil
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
		query = query.Joins("LEFT JOIN workspaces_environments_mappings AS wem ON e.id = wem.environment_id AND wem.workspace_id = ?", workspaceID).
			Where("wem.workspace_id IS NULL")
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

	count := int64(0)
	query.Count(&count)

	if page == "" {
		page = "0"
	}

	if pageSize == "" {
		pageSize = "10"
	}

	environmentsFetched := []environment.Environment{}
	pageUint, err := strconv.ParseUint(page, 10, 32)
	if err != nil {
		return nil, ErrPageNumber(err)
	}

	if pageSize == "all" {
		query.Find(&environmentsFetched)
	} else {
		pageSizeUint, err := strconv.ParseUint(pageSize, 10, 32)
		if err != nil {
			return nil, ErrPageSize(err)
		}

		Paginate(uint(pageUint), uint(pageSizeUint))(query).Find(&environmentsFetched)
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
	if err := wp.DB.Where("workspace_id = ? AND environment_id = ?", workspaceID, environmentID).First(&wsEnvMapping).Error; err != nil {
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
	var existing workspace.WorkspacesDesignsMapping
	found := wp.DB.Where("workspace_id = ? AND design_id = ?", workspaceID, designID).Limit(1).Find(&existing)
	if found.Error != nil {
		return nil, ErrDBRead(found.Error)
	}
	if found.RowsAffected > 0 {
		return json.Marshal(existing)
	}

	wsDesignMapping := workspace.WorkspacesDesignsMapping{
		DesignID:    designID,
		WorkspaceID: workspaceID,
		CreatedAt:   time.Now(),
		UpdatedAt:   time.Now(),
	}

	id, err := uuid.NewV4()
	if err != nil {
		return nil, ErrGenerateUUID(err)
	}
	wsDesignMapping.ID = id

	// Add design to workspace
	if err := wp.DB.Create(wsDesignMapping).Error; err != nil {
		return nil, ErrDBCreate(err)
	}

	wsJSON, err := json.Marshal(wsDesignMapping)
	if err != nil {
		return nil, err
	}

	return wsJSON, nil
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
	if err := wp.DB.Where("workspace_id = ? AND design_id = ?", workspaceID, designID).First(&wsDesignMapping).Error; err != nil {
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
		query = query.Joins("LEFT JOIN workspaces_designs_mappings AS wdm ON d.id = wdm.design_id AND wdm.workspace_id = ?", workspaceID).
			Where("wdm.workspace_id IS NULL")
	}

	if search != "" {
		like := "%" + strings.ToLower(search) + "%"
		query = query.Where("lower(d.name) LIKE ?", like)
	}

	dynamicKeys := []string{"owner", "organization_id"}
	query = utils.ApplyFilters(query, filter, dynamicKeys)
	query = query.Order(order)

	count := int64(0)
	query.Count(&count)

	// Handle pagination
	if page == "" {
		page = "0"
	}

	if pageSize == "" {
		pageSize = "10"
	}

	designsFetched := []*MesheryPattern{}
	pageUint, err := strconv.ParseUint(page, 10, 64)
	if err != nil {
		return nil, ErrPageNumber(err)
	}

	if pageSize == "all" {
		query.Find(&designsFetched)
	} else {
		pageSizeUint, err := strconv.ParseUint(pageSize, 10, 64)
		if err != nil {
			return nil, ErrPageSize(err)
		}

		Paginate(uint(pageUint), uint(pageSizeUint))(query).Find(&designsFetched)
	}

	for _, d := range designsFetched {
		stampLocalProviderOwner(d)
	}

	schemaDesigns := schemaMesheryPatterns(designsFetched)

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

// schemaMesheryPatterns maps local designs onto the schemas v1beta1 pattern
// contract that the workspace design page declares. It maps field by field
// rather than JSON round-tripping, because the two contracts disagree on key
// spellings (createdAt vs created_at, userId vs user_id, patternCaveats vs
// pattern_caveats) and on the type of patternFile - a stored YAML string
// locally, a structured document in v1beta1. A round-trip silently drops the
// former and fails every non-empty page on the latter (meshery/meshery#21948).
//
// patternFile is deliberately left unset. It is optional in the contract, no
// consumer of the listing reads it (the full design is fetched by id), and
// stored designs use the v1beta3 design schema, so decoding them into the
// v1beta1 document would silently drop fields.
func schemaMesheryPatterns(patterns []*MesheryPattern) []patternv1beta1.MesheryPattern {
	designs := make([]patternv1beta1.MesheryPattern, 0, len(patterns))
	for _, p := range patterns {
		if p == nil {
			continue
		}

		design := patternv1beta1.MesheryPattern{
			CatalogData: schemaCatalogData(p.CatalogData),
			Location:    schemaLocation(p.Location),
			Name:        p.Name,
			Visibility:  p.Visibility,
		}
		if p.ID != nil {
			design.ID = *p.ID
		}
		if p.UserID != nil {
			design.UserId = *p.UserID
		}
		if p.CreatedAt != nil {
			design.CreatedAt = *p.CreatedAt
		}
		if p.UpdatedAt != nil {
			design.UpdatedAt = *p.UpdatedAt
		}

		designs = append(designs, design)
	}

	return designs
}

func schemaCatalogData(catalogData v1alpha1.CatalogData) *catalogv1beta1.CatalogData {
	compatibility := make([]catalogv1beta1.CatalogDataCompatibility, 0, len(catalogData.Compatibility))
	for _, c := range catalogData.Compatibility {
		compatibility = append(compatibility, catalogv1beta1.CatalogDataCompatibility(c))
	}

	schemaCatalog := &catalogv1beta1.CatalogData{
		Compatibility:  compatibility,
		PatternCaveats: catalogData.PatternCaveats,
		PatternInfo:    catalogData.PatternInfo,
		Type:           catalogv1beta1.CatalogDataType(catalogData.Type),
	}
	if class := string(catalogData.ContentClass); class != "" {
		schemaCatalog.ContentClass = &class
	}
	if catalogData.PublishedVersion != "" {
		publishedVersion := catalogData.PublishedVersion
		schemaCatalog.PublishedVersion = &publishedVersion
	}
	if len(catalogData.SnapshotURL) > 0 {
		snapshotURL := append([]string(nil), catalogData.SnapshotURL...)
		schemaCatalog.ImageURL = &snapshotURL
	}

	return schemaCatalog
}

// schemaLocation narrows the stored location map to the contract's
// string-valued map.
func schemaLocation(location isql.Map) core.MapObject {
	if len(location) == 0 {
		return nil
	}

	schemaLoc := make(core.MapObject, len(location))
	for key, value := range location {
		if value == nil {
			continue
		}
		if str, ok := value.(string); ok {
			schemaLoc[key] = str
			continue
		}
		schemaLoc[key] = fmt.Sprint(value)
	}

	return schemaLoc
}

// AddViewToWorkspace adds a view to a workspace. Adding one the workspace
// already has returns the existing mapping instead of a second row.
func (wp *WorkspacePersister) AddViewToWorkspace(workspaceID, viewID core.Uuid) ([]byte, error) {
	if wp == nil || wp.DB == nil {
		return nil, ErrDBConnection
	}
	// A view the workspace already has keeps its mapping; a second row would
	// survive DeleteViewFromWorkspace.
	var existing workspace.WorkspacesViewsMapping
	found := wp.DB.Where("workspace_id = ? AND view_id = ?", workspaceID, viewID).Limit(1).Find(&existing)
	if found.Error != nil {
		return nil, ErrDBRead(found.Error)
	}
	if found.RowsAffected > 0 {
		return json.Marshal(existing)
	}

	wsViewMapping := workspace.WorkspacesViewsMapping{
		ViewID:      viewID,
		WorkspaceID: workspaceID,
		CreatedAt:   time.Now(),
		UpdatedAt:   time.Now(),
	}

	id, err := uuid.NewV4()
	if err != nil {
		return nil, ErrGenerateUUID(err)
	}
	wsViewMapping.ID = id

	if err := wp.DB.Create(wsViewMapping).Error; err != nil {
		return nil, ErrDBCreate(err)
	}

	wsJSON, err := json.Marshal(wsViewMapping)
	if err != nil {
		return nil, err
	}

	return wsJSON, nil
}

// DeleteViewFromWorkspace deletes a view from a workspace. Every mapping of
// the pair is deleted, including duplicates stored before assignments were
// checked.
func (wp *WorkspacePersister) DeleteViewFromWorkspace(workspaceID, viewID core.Uuid) ([]byte, error) {
	if wp == nil || wp.DB == nil {
		return nil, ErrDBConnection
	}
	var wsViewMapping workspace.WorkspacesViewsMapping

	if err := wp.DB.Where("workspace_id = ? AND view_id = ?", workspaceID, viewID).First(&wsViewMapping).Error; err != nil {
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
		query = query.Joins("LEFT JOIN workspaces_views_mappings AS wvm ON v.id = wvm.view_id AND wvm.workspace_id = ?", workspaceID).
			Where("wvm.workspace_id IS NULL")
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

	count := int64(0)
	query.Count(&count)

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

	if pageSize == "all" {
		query.Find(&viewsFetched)
	} else {
		pageSizeUint, err := strconv.ParseUint(pageSize, 10, 32)
		if err != nil {
			return nil, ErrPageSize(err)
		}
		Paginate(uint(pageUint), uint(pageSizeUint))(query).Find(&viewsFetched)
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
	// A team the workspace already has keeps its mapping; a second row would
	// survive DeleteTeamFromWorkspace.
	var existing workspace.WorkspacesTeamsMapping
	found := wp.DB.Where("workspace_id = ? AND team_id = ?", workspaceID, teamID).Limit(1).Find(&existing)
	if found.Error != nil {
		return nil, ErrDBRead(found.Error)
	}
	if found.RowsAffected > 0 {
		return json.Marshal(existing)
	}

	wsTeamMapping := workspace.WorkspacesTeamsMapping{
		TeamID:      teamID,
		WorkspaceID: workspaceID,
		CreatedAt:   time.Now(),
		UpdatedAt:   time.Now(),
	}

	id, err := uuid.NewV4()
	if err != nil {
		return nil, ErrGenerateUUID(err)
	}
	wsTeamMapping.ID = id

	if err := wp.DB.Create(wsTeamMapping).Error; err != nil {
		return nil, ErrDBCreate(err)
	}

	wsJSON, err := json.Marshal(wsTeamMapping)
	if err != nil {
		return nil, err
	}

	return wsJSON, nil
}

// DeleteTeamFromWorkspace deletes a team from a workspace. Every mapping of
// the pair is deleted, including duplicates stored before assignments were
// checked.
func (wp *WorkspacePersister) DeleteTeamFromWorkspace(workspaceID, teamID core.Uuid) ([]byte, error) {
	if wp == nil || wp.DB == nil {
		return nil, ErrDBConnection
	}
	var wsTeamMapping workspace.WorkspacesTeamsMapping

	if err := wp.DB.Where("workspace_id = ? AND team_id = ?", workspaceID, teamID).First(&wsTeamMapping).Error; err != nil {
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
		query = query.Joins("LEFT JOIN workspaces_teams_mappings AS wtm ON t.id = wtm.team_id AND wtm.workspace_id = ?", workspaceID).
			Where("wtm.workspace_id IS NULL")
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

	count := int64(0)
	query.Count(&count)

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

	if pageSize == "all" {
		query.Find(&teamsFetched)
	} else {
		pageSizeUint, err := strconv.ParseUint(pageSize, 10, 32)
		if err != nil {
			return nil, ErrPageSize(err)
		}
		Paginate(uint(pageUint), uint(pageSizeUint))(query).Find(&teamsFetched)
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
