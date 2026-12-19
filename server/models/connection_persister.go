package models

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/meshery/schemas/models/core"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/helpers/utils"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshery/server/models/environments"
	"github.com/meshery/meshkit/database"
	schemasConnection "github.com/meshery/schemas/models/v1beta3/connection"
	schemasEnv "github.com/meshery/schemas/models/v1beta3/environment"
	"gorm.io/gorm"
)

// ConnectionPersister is the persister for persisting
// connections on the database
type ConnectionPersister struct {
	DB *database.Handler
}

// GetConnections returns all of the connections
func (cp *ConnectionPersister) GetConnections(search, order string, page, pageSize int, filter string, status []string, kind []string, connType []string, name string) (*connections.ConnectionPage, error) {
	order = SanitizeOrderInput(order, []string{"created_at", "updated_at", "name"})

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
		return nil, err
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
		// the same cluster collides here. Keep the existing connection's status
		// (and, for Kubernetes, its metadata) and return *that* record, rather
		// than the caller's transient payload - which previously surfaced a
		// stale/empty status on re-import.
		if err := tx.First(&existingConnection, "id = ?", connection.ID).Error; err == nil {
			// Only the columns changed below are written: the row read above
			// may already be stale, and writing it back whole would overwrite
			// a status another request set in the meantime.
			// An id names one connection of one kind. Re-registering it as
			// another kind would apply that kind's rules (replace or keep
			// metadata, relink the credential) to a row whose kind stays as
			// stored, leaving its kind at odds with its details. A missing
			// kind on either side is not a conflict: an omitted kind keeps the
			// stored one and an empty stored kind is repaired below.
			if existingConnection.Kind != "" && connection.Kind != "" && !strings.EqualFold(existingConnection.Kind, connection.Kind) {
				return fmt.Errorf("connection %s is stored as kind %q and cannot be re-registered as kind %q", connection.ID, existingConnection.Kind, connection.Kind)
			}

			var columns []string
			set := func(column string) { columns = append(columns, column) }

			// Safety net: if the persisted row is missing identity fields (e.g. a
			// kind wiped by an earlier partial update), heal them from the incoming
			// payload so a re-import can repair an otherwise permanently malformed
			// row.
			if existingConnection.Kind == "" && connection.Kind != "" {
				existingConnection.Kind = connection.Kind
				set("Kind")
			}
			if existingConnection.Name == "" && connection.Name != "" {
				existingConnection.Name = connection.Name
				set("Name")
			}
			if existingConnection.ConnectionType == "" && connection.ConnectionType != "" {
				existingConnection.ConnectionType = connection.ConnectionType
				set("ConnectionType")
			}
			if existingConnection.SubType == "" && connection.SubType != "" {
				existingConnection.SubType = connection.SubType
				set("SubType")
			}
			if existingConnection.Metadata == nil && connection.Metadata != nil {
				existingConnection.Metadata = connection.Metadata
				set("Metadata")
			}
			// Saving an id that already exists re-registers the connection,
			// as Meshery Cloud's register does: a supplied credential
			// replaces the linked one and an omitted one keeps it; for every
			// kind but Kubernetes, the supplied name, type, subtype and
			// metadata replace the stored ones. Kubernetes keeps its stored
			// metadata (per-connection settings such as the MeshSync
			// deployment mode) across a re-import.
			if connection.CredentialID != nil && *connection.CredentialID != uuid.Nil &&
				(existingConnection.CredentialID == nil || *existingConnection.CredentialID != *connection.CredentialID) {
				existingConnection.CredentialID = connection.CredentialID
				set("CredentialID")
			}
			if !strings.EqualFold(existingConnection.Kind, "kubernetes") {
				if connection.Name != "" && connection.Name != existingConnection.Name {
					existingConnection.Name = connection.Name
					set("Name")
				}
				if connection.ConnectionType != "" && connection.ConnectionType != existingConnection.ConnectionType {
					existingConnection.ConnectionType = connection.ConnectionType
					set("ConnectionType")
				}
				if connection.SubType != "" && connection.SubType != existingConnection.SubType {
					existingConnection.SubType = connection.SubType
					set("SubType")
				}
				if connection.Metadata != nil && !reflect.DeepEqual(connection.Metadata, existingConnection.Metadata) {
					existingConnection.Metadata = connection.Metadata
					set("Metadata")
				}
			}
			if len(columns) > 0 {
				existingConnection.UpdatedAt = time.Now()
				set("UpdatedAt")
				if err := tx.Model(&existingConnection).Select(columns).Updates(&existingConnection).Error; err != nil {
					return err
				}
			}
			// Status is the connection state machine's to change. The one
			// exception repairs a row read with no status at all. It is
			// skipped otherwise: a write on every re-import would take
			// SQLite's write lock even when it changes nothing, and fail if
			// another writer committed since the read. The SQL condition still
			// guards a status set after the read.
			if existingConnection.Status == "" && connection.Status != "" {
				if err := tx.Model(&connections.Connection{}).
					Where("id = ? AND (status = '' OR status IS NULL)", connection.ID).
					Update("status", connection.Status).Error; err != nil {
					return err
				}
			}
			if err := tx.First(&existingConnection, "id = ?", connection.ID).Error; err != nil {
				return err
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
// preserving its original created_at timestamp, and returns the stored row.
func (cp *ConnectionPersister) UpdateConnectionByID(connection *connections.Connection) (*connections.Connection, error) {
	res := cp.DB.Model(connection).Select("*").Omit("created_at").Updates(connection)
	if res.Error != nil {
		return nil, ErrDBPut(res.Error)
	}
	if res.RowsAffected == 0 {
		if err := cp.DB.Save(connection).Error; err != nil {
			return nil, ErrDBPut(err)
		}
	}

	updatedConnection := connections.Connection{}
	err := cp.DB.Model(&updatedConnection).Where("id = ?", connection.ID).First(&updatedConnection).Error
	if err != nil {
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
