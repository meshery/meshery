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
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/schemas/models/v1beta3"
	"github.com/meshery/schemas/models/v1beta3/environment"
	schemasWorkspace "github.com/meshery/schemas/models/v1beta3/workspace"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// EnvironmentPersister is the persister for persisting
// environments on the database
type EnvironmentPersister struct {
	DB *database.Handler
}

func (ep *EnvironmentPersister) fetchUserDetails() *User {
	return LocalProviderUser()
}

// environmentSchemaVersion is the default schemaVersion in the environment
// schema, which the schemas module has no constant for. The API contract
// requires the field and the environments table does not store it, so it is set
// on every environment that is returned.
const environmentSchemaVersion = "environments.meshery.io/v1beta3"

// GetEnvironments returns all of the environments
func (ep *EnvironmentPersister) GetEnvironments(orgID, search, order, page, pageSize, filter string) ([]byte, error) {
	if ep == nil || ep.DB == nil {
		return nil, ErrDBConnection
	}
	// Sanitize the order input
	order = SanitizeOrderInput(order, []string{"created_at", "updated_at", "name"})
	if order == "" {
		order = defaultOrderUpdatedAtDesc
	}

	query := ep.DB.Model(&environment.Environment{})

	// Filter by organization ID
	if orgID != "" {
		query = query.Where("organization_id = ?", orgID)
	}

	if search != "" {
		like := "%" + strings.ToLower(search) + "%"
		query = query.Where("lower(name) like ?", like)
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
	if err := query.Table("environments").Count(&count).Error; err != nil {
		return nil, ErrDBRead(err)
	}

	environmentsFetched := []environment.Environment{}

	// Fetch all environments if pageSize is "all"
	if pageSize == "all" {
		if err := query.Find(&environmentsFetched).Error; err != nil {
			return nil, ErrDBRead(err)
		}
	} else {
		// Fetch environments with pagination
		if err := Paginate(uint(pageUint), uint(pageSizeUint))(query).Find(&environmentsFetched).Error; err != nil {
			return nil, ErrDBRead(err)
		}
	}

	for i := range environmentsFetched {
		environmentsFetched[i].SchemaVersion = environmentSchemaVersion
	}

	// Prepare the response
	environmentsPage := &environment.EnvironmentPage{
		Page:         int(pageUint),
		PageSize:     len(environmentsFetched),
		TotalCount:   int(count),
		Environments: environmentsFetched,
	}

	// Marshal the response to JSON
	envJSON, err := json.Marshal(environmentsPage)
	if err != nil {
		return nil, err
	}

	return envJSON, nil
}

func (ep *EnvironmentPersister) SaveEnvironment(environment *environment.Environment) ([]byte, error) {
	if ep == nil || ep.DB == nil {
		return nil, ErrDBConnection
	}
	if environment == nil {
		return nil, ErrInvalidEnvironment(errors.New("environment cannot be nil"))
	}
	if environment.ID == uuid.Nil {
		id, err := uuid.NewV4()
		if err != nil {
			return nil, ErrGenerateUUID(err)
		}
		environment.ID = id
	}
	environment.SchemaVersion = environmentSchemaVersion

	if err := ep.DB.Create(environment).Error; err != nil {
		return nil, ErrDBCreate(err)
	}

	envJSON, err := json.Marshal(environment)
	if err != nil {
		return nil, err
	}

	return envJSON, nil
}

// DeleteEnvironment deletes an environment and cleans up its connection and workspace mappings.
func (ep *EnvironmentPersister) DeleteEnvironment(env *environment.Environment) ([]byte, error) {
	if ep == nil || ep.DB == nil {
		return nil, ErrDBConnection
	}
	if env == nil {
		return nil, ErrInvalidEnvironment(errors.New("environment cannot be nil"))
	}
	var existing environment.Environment
	err := ep.DB.Where("id = ?", env.ID).First(&existing).Error
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, ErrResultNotFound(err)
		}
		return nil, ErrDBRead(err)
	}
	err = ep.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Delete(env).Error; err != nil {
			return err
		}
		if tx.Migrator().HasTable(&environment.EnvironmentConnectionMapping{}) {
			if err := tx.Where("environment_id = ?", env.ID).Delete(&environment.EnvironmentConnectionMapping{}).Error; err != nil {
				return err
			}
		}
		if tx.Migrator().HasTable(&schemasWorkspace.WorkspacesEnvironmentsMapping{}) {
			if err := tx.Where("environment_id = ?", env.ID).Delete(&schemasWorkspace.WorkspacesEnvironmentsMapping{}).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, ErrDBDelete(err, ep.fetchUserDetails().ID.String())
	}

	// Marshal the environment to JSON
	envJSON, err := json.Marshal(env)
	if err != nil {
		return nil, err
	}

	return envJSON, nil
}

func (ep *EnvironmentPersister) UpdateEnvironmentByID(env *environment.Environment) (*environment.Environment, error) {
	if ep == nil || ep.DB == nil {
		return nil, ErrDBConnection
	}
	if env == nil {
		return nil, ErrInvalidEnvironment(errors.New("environment cannot be nil"))
	}
	err := ep.DB.Save(env).Error
	if err != nil {
		return nil, ErrDBPut(err)
	}

	updatedEnvironment := environment.Environment{}
	err = ep.DB.Model(&updatedEnvironment).Where("id = ?", env.ID).First(&updatedEnvironment).Error
	if err != nil {
		return nil, ErrDBRead(err)
	}
	env.SchemaVersion = environmentSchemaVersion
	return env, nil
}

// GetEnvironment returns an environment by ID
func (ep *EnvironmentPersister) GetEnvironment(id core.Uuid) (*environment.Environment, error) {
	if ep == nil || ep.DB == nil {
		return nil, ErrDBConnection
	}
	environment := environment.Environment{}
	query := ep.DB.Where("id = ?", id)
	err := query.First(&environment).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrResultNotFound(err)
		}
		return nil, ErrDBRead(err)
	}
	environment.SchemaVersion = environmentSchemaVersion
	return &environment, nil
}

// GetEnvironmentByID returns a single environment by ID
func (ep *EnvironmentPersister) GetEnvironmentByID(environmentID core.Uuid) ([]byte, error) {
	environment, err := ep.GetEnvironment(environmentID)
	if err != nil {
		return nil, err
	}
	// Marshal the environment to JSON
	envJSON, err := json.Marshal(environment)
	if err != nil {
		return nil, err
	}

	return envJSON, nil
}

// UpdateEnvironment updates an environment's fields from the given payload and persists the change
func (ep *EnvironmentPersister) UpdateEnvironment(environmentID core.Uuid, payload *environment.EnvironmentPayload) (*environment.Environment, error) {
	if ep == nil || ep.DB == nil {
		return nil, ErrDBConnection
	}
	if payload == nil {
		return nil, ErrInvalidEnvironment(errors.New("environment update payload cannot be nil"))
	}
	env, err := ep.GetEnvironment(environmentID)
	if err != nil {
		return nil, err
	}

	if payload.Name != "" {
		env.Name = payload.Name
	}
	if payload.Description != "" {
		env.Description = payload.Description
	}
	if organizationID := core.Uuid(payload.OrgID); organizationID != uuid.Nil {
		env.OrganizationID = organizationID
	}

	return ep.UpdateEnvironmentByID(env)
}

// DeleteEnvironmentByID deletes a single environment by ID
func (ep *EnvironmentPersister) DeleteEnvironmentByID(environmentID core.Uuid) ([]byte, error) {
	env, err := ep.GetEnvironment(environmentID)
	if err != nil {
		return nil, err
	}

	return ep.DeleteEnvironment(env)
}

// parseBoolFilter checks filterMap for the given keys in order and parses either a
// boolean or a string-encoded boolean value.
func parseBoolFilter(filterMap map[string]interface{}, keys ...string) (bool, bool) {
	for _, key := range keys {
		if val, ok := filterMap[key]; ok {
			switch v := val.(type) {
			case bool:
				return v, true
			case string:
				if b, err := strconv.ParseBool(v); err == nil {
					return b, true
				}
			}
		}
	}
	return false, false
}

// restoreEnvironmentConnectionMapping clears deleted_at on existing, isolating
// the UPDATE in a PostgreSQL savepoint because a unique violation aborts the
// surrounding transaction. Returns ok=false when the row was deleted
// concurrently so the caller can insert a fresh mapping.
func restoreEnvironmentConnectionMapping(
	tx *gorm.DB,
	existing *environment.EnvironmentConnectionMapping,
	activeWhere string,
	environmentID, connectionID core.Uuid,
) (environment.EnvironmentConnectionMapping, bool, error) {
	now := time.Now()
	useSavepoint := tx.Name() == database.POSTGRES
	if useSavepoint {
		if err := tx.SavePoint("restore_active_mapping").Error; err != nil {
			return environment.EnvironmentConnectionMapping{}, false, ErrDBCreate(err)
		}
	}

	res := tx.Model(existing).Updates(map[string]interface{}{
		"deleted_at": nil,
		"updated_at": now,
	})
	if res.Error != nil {
		if !isUniqueViolation(res.Error) {
			return environment.EnvironmentConnectionMapping{}, false, ErrDBCreate(res.Error)
		}
		if useSavepoint {
			if err := tx.RollbackTo("restore_active_mapping").Error; err != nil {
				return environment.EnvironmentConnectionMapping{}, false, ErrDBCreate(err)
			}
		}
		var active environment.EnvironmentConnectionMapping
		if err := tx.Where(activeWhere, environmentID, connectionID).First(&active).Error; err != nil {
			return environment.EnvironmentConnectionMapping{}, false, ErrDBRead(err)
		}
		return active, true, nil
	}
	if res.RowsAffected == 0 {
		return environment.EnvironmentConnectionMapping{}, false, nil
	}

	existing.DeletedAt = core.NullTime{}
	existing.UpdatedAt = core.Time(now)
	return *existing, true, nil
}

// AddConnectionToEnvironment adds a connection to an environment. Adding one the
// environment already has returns the existing mapping instead of a second row.
// If a soft-deleted mapping exists, it is restored so the connection becomes active again.
func (ep *EnvironmentPersister) AddConnectionToEnvironment(environmentID, connectionID core.Uuid) ([]byte, error) {
	if ep == nil || ep.DB == nil {
		return nil, ErrDBConnection
	}

	var result environment.EnvironmentConnectionMapping
	activeWhere := "environment_id = ? AND connection_id = ? AND deleted_at IS NULL"
	err := withSerializedWriteTransaction(ep.DB, func(tx *gorm.DB) error {
		var existing environment.EnvironmentConnectionMapping
		found := tx.Where("environment_id = ? AND connection_id = ?", environmentID, connectionID).
			Order("CASE WHEN deleted_at IS NULL THEN 0 ELSE 1 END, created_at ASC, id ASC").
			Limit(1).
			Find(&existing)
		if found.Error != nil {
			return ErrDBRead(found.Error)
		}
		if found.RowsAffected > 0 {
			if !existing.DeletedAt.Valid {
				result = existing
				return nil
			}
			restored, ok, err := restoreEnvironmentConnectionMapping(tx, &existing, activeWhere, environmentID, connectionID)
			if err != nil {
				return err
			}
			if ok {
				result = restored
				return nil
			}
			// If !ok, the row was deleted concurrently; fall through to create a new mapping.
		}

		id, err := uuid.NewV4()
		if err != nil {
			return ErrGenerateUUID(err)
		}
		now := time.Now()
		envConMapping := environment.EnvironmentConnectionMapping{
			ID:            id,
			ConnectionID:  &connectionID,
			EnvironmentID: &environmentID,
			CreatedAt:     now,
			UpdatedAt:     now,
		}

		res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&envConMapping)
		if res.Error != nil {
			return ErrDBCreate(res.Error)
		}
		if res.RowsAffected == 0 {
			if err := tx.Where(activeWhere, environmentID, connectionID).
				First(&result).Error; err != nil {
				return ErrDBRead(err)
			}
			return nil
		}

		result = envConMapping
		return nil
	})
	if err != nil {
		return nil, err
	}

	return json.Marshal(result)
}

// GetEnvironmentConnections returns connections for an environment
func (ep *EnvironmentPersister) GetEnvironmentConnections(environmentID core.Uuid, search, order, page, pageSize, filter string) ([]byte, error) {
	if ep == nil || ep.DB == nil {
		return nil, ErrDBConnection
	}
	// Sanitize the order input
	order = SanitizeOrderInput(order, []string{"created_at", "updated_at", "name"})
	if order == "" {
		order = defaultOrderUpdatedAtDesc
	}

	isAssigned := true
	deletedAt := false
	// Parse the filter JSON string
	if filter != "" {
		var filterMap map[string]interface{}
		err := json.Unmarshal([]byte(filter), &filterMap)
		if err != nil {
			return nil, err
		}

		if b, ok := parseBoolFilter(filterMap, "assigned"); ok {
			isAssigned = b
		}
		if b, ok := parseBoolFilter(filterMap, "deletedAt", "deleted_at"); ok {
			deletedAt = b
		}
	}

	var query *gorm.DB
	if isAssigned {
		// Query for connections that are assigned to the given environment
		query = ep.DB.Table("connections").
			Where("EXISTS (SELECT 1 FROM environment_connection_mappings AS ecm WHERE connections.id = ecm.connection_id AND ecm.environment_id = ? AND ecm.deleted_at IS NULL)", environmentID)
	} else {
		// Query for connections that are not assigned to the given environment
		query = ep.DB.Table("connections").
			Where("NOT EXISTS (SELECT 1 FROM environment_connection_mappings AS ecm WHERE connections.id = ecm.connection_id AND ecm.environment_id = ? AND ecm.deleted_at IS NULL)", environmentID)
	}

	if deletedAt {
		query = query.Where("connections.deleted_at IS NOT NULL")
	} else {
		query = query.Where("connections.deleted_at IS NULL")
	}

	// Apply search filter
	if search != "" {
		like := "%" + strings.ToLower(search) + "%"
		query = query.Where("lower(connections.name) LIKE ?", like)
	}

	// Apply additional filters
	dynamicKeys := []string{"owner", "organization_id"}
	query = utils.ApplyFilters(query, filter, dynamicKeys)
	query = query.Order(order)

	count := int64(0)
	if err := query.Count(&count).Error; err != nil {
		return nil, ErrDBRead(err)
	}

	if page == "" {
		page = "0"
	}
	if pageSize == "" {
		pageSize = "10"
	}

	var connectionsFetched []*connections.Connection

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
	// Fetch all connections if pageSize is "all"
	if pageSize == "all" {
		if err := query.Find(&connectionsFetched).Error; err != nil {
			return nil, ErrDBRead(err)
		}
	} else {
		// Convert page and pageSize from string to uint
		pageSizeUint, err := strconv.ParseUint(pageSize, 10, 32)
		if err != nil {
			return nil, ErrPageSize(err)
		}

		// Fetch connections with pagination
		if err := Paginate(uint(pageUint), uint(pageSizeUint))(query).Find(&connectionsFetched).Error; err != nil {
			return nil, ErrDBRead(err)
		}
	}
	for _, conn := range connectionsFetched {
		conn.SchemaVersion = v1beta3.ConnectionSchemaVersion
	}

	connectionsPage := &connections.ConnectionPage{
		Page:        int(pageUint),
		PageSize:    len(connectionsFetched),
		TotalCount:  int(count),
		Connections: connectionsFetched,
	}

	connsJSON, err := json.Marshal(connectionsPage)
	if err != nil {
		return nil, err
	}

	return connsJSON, nil
}

// DeleteConnectionFromEnvironment deletes a connection from an environment.
// Every mapping of the pair is deleted in a single transaction, including
// duplicates stored before assignments were checked.
func (ep *EnvironmentPersister) DeleteConnectionFromEnvironment(environmentID, connectionID core.Uuid) ([]byte, error) {
	if ep == nil || ep.DB == nil {
		return nil, ErrDBConnection
	}
	var envConMapping environment.EnvironmentConnectionMapping

	err := ep.DB.Transaction(func(tx *gorm.DB) error {
		// Find the specific connection mapping
		if err := tx.Where("environment_id = ? AND connection_id = ? AND deleted_at IS NULL", environmentID, connectionID).First(&envConMapping).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrResultNotFound(err)
			}
			return ErrDBRead(err)
		}

		// Delete every mapping of the pair, including duplicates stored before
		// assignments were checked.
		if err := tx.Where("environment_id = ? AND connection_id = ?", environmentID, connectionID).Delete(&environment.EnvironmentConnectionMapping{}).Error; err != nil {
			return ErrDBDelete(err, ep.fetchUserDetails().ID.String())
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	envJSON, err := json.Marshal(envConMapping)
	if err != nil {
		return nil, err
	}

	return envJSON, nil
}
