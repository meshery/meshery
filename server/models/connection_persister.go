package models

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/meshery/schemas/models/core"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/helpers/utils"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshery/server/models/environments"
	"github.com/meshery/meshkit/database"
	mkerrors "github.com/meshery/meshkit/errors"
	schemasConnection "github.com/meshery/schemas/models/v1beta3/connection"
	schemasEnv "github.com/meshery/schemas/models/v1beta3/environment"
	"gorm.io/gorm"
)

// ConnectionPersister is the persister for persisting
// connections on the database
type ConnectionPersister struct {
	DB *database.Handler
}

// mapConnectionOrderAlias maps public/wire column aliases to their persisted database column names
// prior to order clause sanitization.
func mapConnectionOrderAlias(order string) string {
	parts := strings.SplitN(strings.TrimSpace(order), " ", 2)
	if len(parts) != 2 {
		return order
	}

	col := toSnakeCase(parts[0])
	switch col {
	case "type":
		return fmt.Sprintf("connection_type %s", parts[1])
	case "connection_id":
		return fmt.Sprintf("id %s", parts[1])
	default:
		return order
	}
}

// connectionOrderColumns is the allow-list of sortable column expressions
// shared across connection persisters to prevent ordering paths from drifting.
var connectionOrderColumns = []string{"created_at", "updated_at", "name", "kind", "connection_type", "sub_type", "status", "id"}

// GetConnections returns all of the connections
func (cp *ConnectionPersister) GetConnections(search, order string, page, pageSize int, filter string, status []string, kind []string, connType []string, name string) (*connections.ConnectionPage, error) {
	order = mapConnectionOrderAlias(order)
	order = SanitizeOrderInput(order, connectionOrderColumns)

	if order == "" {
		order = defaultOrderUpdatedAtDesc
	}

	query := cp.DB.Model(&connections.Connection{})

	if search != "" {
		like := "%" + strings.ToLower(search) + "%"
		query = query.Where("lower(name) like ?", like)
	}

	if name != "" {
		like := "%" + strings.ToLower(name) + "%"
		query = query.Where("lower(name) like ?", like)
	}

	if len(status) != 0 {
		query = query.Where("status IN (?)", status)
	}

	if len(kind) != 0 {
		query = query.Where("kind IN (?)", kind)
	}

	if len(connType) != 0 {
		query = query.Where("type IN (?)", connType)
	}

	// Accept the connection_type alias while querying the persisted `type` column
	// (schemas v1.3.152 maps ConnectionType onto `type`).
	// The existing filter syntax is "key value"; JSON objects are also accepted.
	var jsonFilter map[string]string
	if json.Unmarshal([]byte(filter), &jsonFilter) == nil && jsonFilter != nil {
		for _, key := range []string{"type", "connection_type", "sub_type"} {
			if value, ok := jsonFilter[key]; ok {
				column := key
				if key == "connection_type" {
					column = "type"
				}
				query = query.Where(column+" = ?", value)
			}
		}
	} else {
		if filter == "connection_type" || strings.HasPrefix(filter, "connection_type ") {
			filter = "type" + strings.TrimPrefix(filter, "connection_type")
		}
		query = utils.ApplyFilters(query, filter, []string{"type", "sub_type"})
	}

	// id breaks ties in the requested column so offset pages never overlap or skip rows.
	query = query.Order(order).Order("id asc")
	count := int64(0)

	connectionsFetched := []*connections.Connection{}
	query.Table("connections").Count(&count)
	Paginate(uint(page), uint(pageSize))(query).Find(&connectionsFetched)

	// Batch-load environments for all connections on the page in a single
	// query rather than issuing one query per connection (N+1 problem).
	if len(connectionsFetched) > 0 {
		connectionIDs := make([]core.Uuid, len(connectionsFetched))
		for i, conn := range connectionsFetched {
			connectionIDs[i] = conn.ID
		}

		// envWithConnID augments EnvironmentData with the join-table's
		// connection_id so we can group results after scanning.
		type envWithConnID struct {
			environments.EnvironmentData
			ConnectionID core.Uuid `gorm:"column:connection_id"`
		}

		var envMappings []envWithConnID
		if err := cp.DB.Table("environment_connection_mappings").
			Joins("LEFT JOIN environments ON environments.id = environment_connection_mappings.environment_id").
			Select("environments.*, environment_connection_mappings.connection_id").
			Where("environment_connection_mappings.connection_id IN ?", connectionIDs).
			Find(&envMappings).Error; err != nil {
			return nil, fmt.Errorf("error fetching environments for connections: %v", err)
		}

		envsByConnID := make(map[core.Uuid][]*environments.EnvironmentData)
		for i := range envMappings {
			connID := envMappings[i].ConnectionID
			envsByConnID[connID] = append(envsByConnID[connID], &envMappings[i].EnvironmentData)
		}

		for _, conn := range connectionsFetched {
			conn.Environments = envsByConnID[conn.ID]
			if conn.Environments == nil {
				conn.Environments = []*environments.EnvironmentData{}
			}
		}
	}
	statusSummary, err := cp.getConnectionsStatusSummary()
	if err != nil {
		if code := mkerrors.GetCode(err); code != "" && code != "None" {
			return nil, err
		}
		return nil, ErrDBRead(err)
	}

	connectionsPage := &connections.ConnectionPage{
		Page:          page,
		PageSize:      pageSize,
		TotalCount:    int(count),
		Connections:   connectionsFetched,
		StatusSummary: statusSummary,
	}

	return connectionsPage, nil
}

// getConnectionsStatusSummary returns a map of connection status to count.
// The v1beta3 connection schema narrowed ConnectionPage.StatusSummary from
// map[ConnectionStatus]int to map[ConnectionStatusValue]int (the two types
// carry the same canonical values but ConnectionStatusValue is the one the
// paginated list envelope now speaks), so build the summary against the
// page-side type directly.
func (cp *ConnectionPersister) getConnectionsStatusSummary() (*map[schemasConnection.ConnectionStatusValue]int, error) {
	var statusCounts []struct {
		Status string `gorm:"column:status"`
		Count  int    `gorm:"column:count"`
	}

	err := cp.DB.Model(&connections.Connection{}).
		Select("status, COUNT(*) as count").
		Group("status").
		Scan(&statusCounts).Error

	if err != nil {
		return nil, fmt.Errorf("error fetching connection status summary: %v", err)
	}

	summary := make(map[schemasConnection.ConnectionStatusValue]int)
	for _, sc := range statusCounts {
		summary[schemasConnection.ConnectionStatusValue(sc.Status)] = sc.Count
	}

	return &summary, nil
}

func (cp *ConnectionPersister) SaveConnection(connection *connections.Connection) (*connections.Connection, error) {
	if connection.ID == uuid.Nil {
		id, err := uuid.NewV4()
		if err != nil {
			return nil, ErrGenerateUUID(err)
		}
		connection.ID = id
	}

	err := cp.DB.Transaction(func(tx *gorm.DB) error {
		existingConnection := connections.Connection{}

		// A kubernetes context's connection ID is deterministic, so re-importing
		// the same cluster collides here. Preserve the existing connection (its
		// current status and metadata) and return *that* record, rather than
		// leaving the caller's transient payload — which previously surfaced a
		// stale/empty status on re-import.
		if err := tx.First(&existingConnection, "id = ?", connection.ID).Error; err == nil {
			// Safety net: if the persisted row is missing identity fields (e.g. a
			// kind wiped by an earlier partial update), heal them from the incoming
			// payload so a re-import can repair an otherwise permanently malformed
			// row. Live status/metadata are still preserved.
			healed := false
			if existingConnection.Kind == "" && connection.Kind != "" {
				existingConnection.Kind = connection.Kind
				healed = true
			}
			if existingConnection.Name == "" && connection.Name != "" {
				existingConnection.Name = connection.Name
				healed = true
			}
			if existingConnection.ConnectionType == "" && connection.ConnectionType != "" {
				existingConnection.ConnectionType = connection.ConnectionType
				healed = true
			}
			if existingConnection.SubType == "" && connection.SubType != "" {
				existingConnection.SubType = connection.SubType
				healed = true
			}
			if existingConnection.Status == "" && connection.Status != "" {
				existingConnection.Status = connection.Status
				healed = true
			}
			if existingConnection.Metadata == nil && connection.Metadata != nil {
				existingConnection.Metadata = connection.Metadata
				healed = true
			}
			if healed {
				if err := tx.Save(&existingConnection).Error; err != nil {
					return err
				}
			}
			*connection = existingConnection
			return nil
		}

		return tx.Save(connection).Error
	})

	return connection, err
}

// DeleteConnectionById deletes a connection by its ID.
// Any related Kubernetes context and environment connection mappings are also removed.
func (cp *ConnectionPersister) DeleteConnectionById(connectionID core.Uuid) (*connections.Connection, error) {
	connection := connections.Connection{}
	err := cp.DB.Where("id = ?", connectionID).First(&connection).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrResultNotFound(err)
		}
		// Any other read failure left `connection` zero-valued and fell through
		// to Delete, which then issued an unscoped DELETE against a struct with
		// no primary key. Report the read failure instead of acting on a row we
		// never loaded.
		return nil, ErrDBRead(err)
	}
	// A Kubernetes connection's context row lives in its own table, and
	// LoadAllK8sContext lists every row of it. Left behind, the context keeps
	// being probed by the Kubernetes middlewares after its connection is gone,
	// and every probe records a "Failed to retrieve the connection" event. The
	// connection and its context therefore go together or not at all.
	err = cp.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Delete(connection).Error; err != nil {
			return err
		}
		if tx.Migrator().HasTable(&schemasEnv.EnvironmentConnectionMapping{}) {
			if err := tx.Where("connection_id = ?", connection.ID.String()).Delete(&schemasEnv.EnvironmentConnectionMapping{}).Error; err != nil {
				return err
			}
		}
		if connection.Kind != "kubernetes" {
			return nil
		}
		return tx.Where("connection_id = ?", connection.ID.String()).Delete(&K8sContext{}).Error
	})
	if err != nil {
		return nil, ErrDBDelete(err, cp.fetchUserDetails().ID.String())
	}

	return &connection, nil
}

func (cp *ConnectionPersister) fetchUserDetails() *User {
	return LocalProviderUser()
}

func (cp *ConnectionPersister) UpdateConnectionStatusByID(connectionID core.Uuid, connectionStatus connections.ConnectionStatus) (*connections.Connection, error) {
	err := cp.DB.Model(&connections.Connection{}).Where("id = ?", connectionID).UpdateColumn("status", connectionStatus).Error
	if err != nil {
		return nil, fmt.Errorf("error updating connection status: %v", err)
	}

	updatedConnection := connections.Connection{}
	err = cp.DB.Model(&updatedConnection).Where("id = ?", connectionID).First(&updatedConnection).Error
	if err != nil {
		return nil, fmt.Errorf("error retrieving updated connection: %v", err)
	}

	return &updatedConnection, nil
}

// UpdateConnectionStatusIf updates a connection's status to newStatus only
// when its stored status is one of fromStatuses, and reports whether the
// write applied. The condition and the write are a single UPDATE ... WHERE
// status IN (...) statement, so no concurrent status change can slip
// between the check and the write: a background Discovery uses it to
// refuse to move a connection the user has since disconnected, deleted or
// ignored back to connected (issue #23248). Zero rows affected means the
// stored status had already left the expected set, and nothing was
// written.
func (cp *ConnectionPersister) UpdateConnectionStatusIf(connectionID core.Uuid, fromStatuses []connections.ConnectionStatus, newStatus connections.ConnectionStatus) (bool, *connections.Connection, error) {
	res := cp.DB.Model(&connections.Connection{}).Where("id = ? AND status IN ?", connectionID, fromStatuses).UpdateColumn("status", newStatus)
	if res.Error != nil {
		return false, nil, ErrDBPut(res.Error)
	}
	if res.RowsAffected == 0 {
		return false, nil, nil
	}

	updatedConnection := connections.Connection{}
	err := cp.DB.Model(&updatedConnection).Where("id = ?", connectionID).First(&updatedConnection).Error
	if err != nil {
		return false, nil, ErrDBRead(err)
	}

	return true, &updatedConnection, nil
}

// UpdateConnectionByID persists updates to an existing connection while
// preserving its original created_at timestamp (and stored owner when omitted),
// returning ErrResultNotFound if no matching row exists.
func (cp *ConnectionPersister) UpdateConnectionByID(connection *connections.Connection) (*connections.Connection, error) {
	if cp == nil || cp.DB == nil {
		return nil, ErrDBConnection
	}
	if connection == nil {
		return nil, ErrDBPut(errors.New("connection cannot be nil"))
	}
	if connection.ID == uuid.Nil {
		return nil, ErrResultNotFound(gorm.ErrRecordNotFound)
	}

	updatedConnection := connections.Connection{}
	err := cp.DB.Transaction(func(tx *gorm.DB) error {
		// Issue the UPDATE first so SQLite WAL takes a write lock immediately
		// without upgrading an earlier read snapshot, reject soft-deleted rows,
		// and omit owner when nil so direct callers cannot clear stored ownership.
		omitCols := []string{"created_at", "deleted_at"}
		if connection.Owner == nil {
			omitCols = append(omitCols, "owner")
		}
		if err := tx.Model(connection).Where("id = ? AND deleted_at IS NULL", connection.ID).Select("*").Omit(omitCols...).Updates(connection).Error; err != nil {
			return ErrDBPut(err)
		}

		if err := tx.Model(&updatedConnection).Where("id = ? AND deleted_at IS NULL", connection.ID).First(&updatedConnection).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrResultNotFound(err)
			}
			return ErrDBRead(err)
		}
		return nil
	})
	if err != nil {
		if code := mkerrors.GetCode(err); code != "" && code != "None" {
			return nil, err
		}
		return nil, ErrDBRead(err)
	}

	*connection = updatedConnection
	return connection, nil
}

// GetConnection gets a connection by ID. If kind is provided, it also filters by kind.
func (cp *ConnectionPersister) GetConnection(id core.Uuid, kind string) (*connections.Connection, error) {
	connection := connections.Connection{}
	query := cp.DB.Where("id = ?", id)
	if kind != "" {
		query = query.Where("kind = ?", kind)
	}
	err := query.First(&connection).Error
	return &connection, err
}
