package models

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1beta3"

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

// ConnectionSortColumns are the connections columns a caller may sort on: one
// for each sortable column of the Connections table.
var ConnectionSortColumns = []string{"created_at", "updated_at", "name", "kind", "type", "sub_type", "status", "id"}

// ConnectionPersister is the persister for persisting
// connections on the database
type ConnectionPersister struct {
	DB *database.Handler
}

// userFacingConnections narrows a `connections` query to the rows a user would
// recognise as a Connection.
//
// Registering a Model creates a registrant row in the same table (for example
// the `kubernetes` host that RegisterK8sMeshModelComponents registers components
// under). Such a row carries no name, sub type or status, so listed beside the
// real connection it reads as a second copy of the same cluster. Its `type` is
// set ("registry"), so it cannot be told apart by type. A connection a user can
// act on always has at least one of the three.
func userFacingConnections(db *gorm.DB) *gorm.DB {
	return db.Where("NOT (COALESCE(sub_type, '') = '' AND COALESCE(name, '') = '' AND COALESCE(status, '') = '')")
}

// GetConnections returns all of the connections
func (cp *ConnectionPersister) GetConnections(search, order string, page, pageSize int, filter string, status []string, kind []string, connType []string, name string) (*connections.ConnectionPage, error) {
	order = SanitizeOrderInput(order, ConnectionSortColumns)

	if order == "" {
		order = defaultOrderUpdatedAtDesc
	}

	// Soft-deleted rows are deletion records kept so rediscovery does not
	// recreate a connection the user deleted; they are not listed.
	query := cp.DB.Model(&connections.Connection{}).Where("deleted_at IS NULL").Scopes(userFacingConnections)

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
	if err := query.Table("connections").Count(&count).Error; err != nil {
		return nil, ErrDBRead(err)
	}
	if err := Paginate(uint(page), uint(pageSize))(query).Find(&connectionsFetched).Error; err != nil {
		return nil, ErrDBRead(err)
	}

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
			Where("environment_connection_mappings.deleted_at IS NULL").
			Find(&envMappings).Error; err != nil {
			return nil, fmt.Errorf("error fetching environments for connections: %v", err)
		}

		envsByConnID := make(map[core.Uuid][]*environments.EnvironmentData)
		for i := range envMappings {
			envMappings[i].SchemaVersion = environmentSchemaVersion
			connID := envMappings[i].ConnectionID
			envsByConnID[connID] = append(envsByConnID[connID], &envMappings[i].EnvironmentData)
		}

		for _, conn := range connectionsFetched {
			// Required by the API contract, but not stored.
			conn.SchemaVersion = v1beta3.ConnectionSchemaVersion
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
		Where("deleted_at IS NULL").
		Scopes(userFacingConnections).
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

// SaveConnection inserts a connection, or updates the stored one when its ID
// already exists.
//
// An existing connection of any kind but Kubernetes is updated, as Meshery
// Cloud's POST /integrations/connections does: a supplied credential replaces
// the linked one (a nil or zero one keeps it), a supplied name, type or subtype
// replaces the stored one, and the metadata is always replaced. A Kubernetes
// connection's ID is derived from its cluster, so the same cluster is saved
// again on every kubeconfig import and context refresh: it keeps its stored
// details (per-cluster settings such as the MeshSync deployment mode live in
// its metadata), takes a supplied credential, and has empty details filled in.
// A row stored without a kind takes the incoming kind and follows that kind's
// rules; when the incoming kind is omitted too, it only has empty details
// filled in.
// Saving never changes a stored status, which is the state machine's to
// change; a row stored without one has it filled in. An ID stored as another
// kind is refused with ErrConnectionKindConflict.
//
// The one exception is a deletion record (API soft delete, or
// Connections-table status "deleted"): SaveConnection is the explicit
// re-creation path (a re-imported kubeconfig, a connection added again), so
// it clears the deletion record and takes the supplied status (an omitted
// status clears the retained "deleted" status, as a fresh insert would).
// Resurrection establishes the connection anew, as the old hard delete did:
// supplied metadata replaces the retired row's (a re-imported Kubernetes
// context's MeshSync mode takes effect) and an omitted credential means no
// credential, never the deleted connection's retained link.
// Background saves must use SaveConnectionUnlessDeleted instead: they carry
// no user intent to recreate, so they never clear a deletion record.
func (cp *ConnectionPersister) SaveConnection(connection *connections.Connection) (*connections.Connection, error) {
	return cp.saveConnection(connection, true)
}

// SaveConnectionUnlessDeleted is SaveConnection for background writers
// (auto-registration's Connect): if the stored row was deleted after the
// caller decided to save, the save is refused with ErrResultNotFound and
// the deletion record, metadata and credential link are left untouched.
// The check runs inside the save transaction under the write lock, so a
// delete committing between the caller's read and this save cannot be
// silently undone.
func (cp *ConnectionPersister) SaveConnectionUnlessDeleted(connection *connections.Connection) (*connections.Connection, error) {
	return cp.saveConnection(connection, false)
}

func (cp *ConnectionPersister) saveConnection(connection *connections.Connection, resurrectDeleted bool) (*connections.Connection, error) {
	if connection.ID == uuid.Nil {
		id, err := uuid.NewV4()
		if err != nil {
			return nil, ErrGenerateUUID(err)
		}
		connection.ID = id
	}

	resurrecting := false
	err := cp.DB.Transaction(func(tx *gorm.DB) error {
		// The first statement is a write, so the transaction holds SQLite's
		// write lock from here on, even when it matches no row. Everything
		// after it reads current data: under WAL, a transaction that reads
		// first and then writes fails with SQLITE_BUSY_SNAPSHOT when another
		// writer commits in between.
		//
		if resurrectDeleted {
			// Explicit re-creation: clear either deletion record (API
			// soft delete sets deleted_at; Connections-table delete sets
			// only status "deleted"), taking the supplied status; an
			// omitted status becomes empty, exactly as a fresh insert
			// would store, never the retained "deleted".
			res := tx.Model(&connections.Connection{}).
				Where("id = ? AND (deleted_at IS NOT NULL OR status = ?)", connection.ID, connections.DELETED).
				UpdateColumns(map[string]any{
					"deleted_at": nil,
					"status":     connection.Status,
				})
			if res.Error != nil {
				return ErrDBPut(res.Error)
			}
			resurrecting = res.RowsAffected > 0
		} else {
			// Background save: take the write lock without changing the row,
			// then refuse if it is a deletion record. Holding the lock from
			// here on means no delete can commit between this check and
			// the writes below.
			if err := tx.Model(&connections.Connection{}).
				Where("id = ?", connection.ID).
				UpdateColumn("updated_at", gorm.Expr("updated_at")).Error; err != nil {
				return ErrDBPut(err)
			}
			var deletedCount int64
			// Both deletion records count: API delete sets deleted_at,
			// Connections-table delete sets only status "deleted".
			if err := tx.Model(&connections.Connection{}).
				Where("id = ? AND (deleted_at IS NOT NULL OR status = ?)", connection.ID, connections.DELETED).
				Count(&deletedCount).Error; err != nil {
				return ErrDBRead(err)
			}
			if deletedCount > 0 {
				return ErrResultNotFound(gorm.ErrRecordNotFound)
			}
		}
		updated, err := updateExistingConnection(tx, connection, resurrecting)
		if err != nil {
			return err
		}
		if updated {
			if err := fillInMissingStatus(tx, connection); err != nil {
				return err
			}
			return reloadConnection(tx, connection)
		}

		existingConnection := connections.Connection{}
		if err := tx.First(&existingConnection, "id = ?", connection.ID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				if err := tx.Create(connection).Error; err != nil {
					return ErrDBCreate(err)
				}
				return nil
			}
			// Only a missing row may lead to an insert: going ahead on any
			// other failure would overwrite the stored row with the payload.
			return ErrDBRead(err)
		}
		if kindsConflict(existingConnection.Kind, connection.Kind) {
			return ErrConnectionKindConflict(connection.ID, existingConnection.Kind, connection.Kind)
		}
		// updateExistingConnection updates every row whose details a save
		// replaces. Reaching here with one means that update missed it;
		// completing the row instead would report success without replacing
		// the stored details.
		if replacesDetails(existingConnection.Kind, connection.Kind) {
			return ErrDBPut(fmt.Errorf("connection %s of kind %q was not updated", connection.ID, existingConnection.Kind))
		}

		// A Kubernetes connection, or a row stored without a kind and saved
		// with an omitted kind or as Kubernetes.
		completed, columns := completeStoredConnection(existingConnection, *connection, resurrecting)
		if len(columns) > 0 {
			completed.UpdatedAt = time.Now()
			columns = append(columns, "UpdatedAt")
			if err := tx.Model(&completed).Select(columns).Updates(&completed).Error; err != nil {
				return ErrDBPut(err)
			}
		}
		if existingConnection.Status == "" && connection.Status != "" {
			if err := fillInMissingStatus(tx, connection); err != nil {
				return err
			}
			completed.Status = connection.Status
		}
		*connection = completed
		return nil
	})

	return connection, err
}

// updateExistingConnection overwrites the stored connection with connection's
// ID with connection's details in one statement, when that row is of
// connection's kind and is not Kubernetes (an omitted kind matches any such
// row). A row stored without a kind is also overwritten, and given
// connection's kind, when that kind is set and not Kubernetes. It reports
// whether a row was updated.
func updateExistingConnection(tx *gorm.DB, connection *connections.Connection, resurrecting bool) (bool, error) {
	var credentialID any // NULL keeps the linked credential
	if connection.CredentialID != nil && *connection.CredentialID != uuid.Nil {
		credentialID = *connection.CredentialID
	}
	credentialExpr := gorm.Expr("COALESCE(?, credential_id)", credentialID)
	if resurrecting {
		// Re-creating a deleted connection: an omitted credential means no
		// credential. Retaining the deleted row's link would silently
		// authorize the new endpoint to receive the retired secret.
		credentialExpr = gorm.Expr("?", credentialID)
	}
	res := tx.Model(&connections.Connection{}).
		Where("id = ? AND lower(COALESCE(kind, '')) <> ?", connection.ID, kubernetesKind).
		Where("(kind <> '' AND (? = '' OR lower(kind) = lower(?))) OR (COALESCE(kind, '') = '' AND ?)",
			connection.Kind, connection.Kind, replacesDetails("", connection.Kind)).
		UpdateColumns(map[string]any{
			"kind":          gorm.Expr("COALESCE(NULLIF(kind, ''), ?)", connection.Kind),
			"credential_id": credentialExpr,
			"name":          gorm.Expr("COALESCE(NULLIF(?, ''), name)", connection.Name),
			"type":          gorm.Expr("COALESCE(NULLIF(?, ''), type)", connection.ConnectionType),
			"sub_type":      gorm.Expr("COALESCE(NULLIF(?, ''), sub_type)", connection.SubType),
			"metadata":      connection.Metadata,
			"updated_at":    time.Now(),
		})
	if res.Error != nil {
		return false, ErrDBPut(res.Error)
	}
	return res.RowsAffected > 0, nil
}

const kubernetesKind = "kubernetes"

// replacesDetails reports whether saving a connection of incomingKind replaces
// the details of a row stored as storedKind, given that the kinds do not
// conflict. The stored kind decides, or the incoming one when the row has none;
// Kubernetes connections and rows left without any kind keep their details.
func replacesDetails(storedKind, incomingKind string) bool {
	kind := storedKind
	if kind == "" {
		kind = incomingKind
	}
	return kind != "" && !sameKind(kind, kubernetesKind)
}

// sameKind reports whether two kinds are equal ignoring ASCII case. It folds
// only ASCII letters, as SQLite's lower() does, so it classifies a kind
// exactly as the SQL in updateExistingConnection does. strings.EqualFold also
// folds non-ASCII letters (U+212A KELVIN SIGN matches "k"), which would let Go
// and SQL disagree on whether a row is Kubernetes.
func sameKind(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		x, y := a[i], b[i]
		if 'A' <= x && x <= 'Z' {
			x += 'a' - 'A'
		}
		if 'A' <= y && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}

// kindsConflict reports whether a connection stored as storedKind cannot be
// saved as incomingKind. A missing kind on either side is no conflict: an
// omitted kind keeps the stored one, and an empty stored kind is filled in.
func kindsConflict(storedKind, incomingKind string) bool {
	return storedKind != "" && incomingKind != "" && !sameKind(storedKind, incomingKind)
}

// completeStoredConnection returns stored with the empty kind, name, type,
// subtype and metadata filled in from incoming and a supplied credential
// linked, and the struct fields it changed. Set details are kept. It applies
// to the connections updateExistingConnection leaves alone: Kubernetes ones,
// and rows stored without a kind and saved with an omitted kind or as
// Kubernetes.
func completeStoredConnection(stored, incoming connections.Connection, resurrecting bool) (connections.Connection, []string) {
	var columns []string
	fill := func(field *string, value, column string) {
		if value != "" && (*field == "" || resurrecting) && *field != value {
			*field = value
			columns = append(columns, column)
		}
	}
	fill(&stored.Kind, incoming.Kind, "Kind")
	fill(&stored.Name, incoming.Name, "Name")
	fill(&stored.ConnectionType, incoming.ConnectionType, "ConnectionType")
	fill(&stored.SubType, incoming.SubType, "SubType")
	// A refresh keeps stored per-cluster settings; resurrection takes the
	// supplied metadata, so a re-imported context's MeshSync mode (or any
	// other policy) is the one that takes effect, not the retired row's.
	if incoming.Metadata != nil && (stored.Metadata == nil || resurrecting) {
		stored.Metadata = incoming.Metadata
		columns = append(columns, "Metadata")
	}
	if incoming.CredentialID != nil && *incoming.CredentialID != uuid.Nil &&
		(stored.CredentialID == nil || *stored.CredentialID != *incoming.CredentialID) {
		credentialID := *incoming.CredentialID
		stored.CredentialID = &credentialID
		columns = append(columns, "CredentialID")
	} else if resurrecting && stored.CredentialID != nil &&
		(incoming.CredentialID == nil || *incoming.CredentialID == uuid.Nil) {
		// Omitted credential on re-creation means no credential.
		stored.CredentialID = nil
		columns = append(columns, "CredentialID")
	}
	return stored, columns
}

// fillInMissingStatus sets connection's status on its stored row only when that
// row has none. The condition is part of the statement, so a status set by any
// other writer is never overwritten.
func fillInMissingStatus(tx *gorm.DB, connection *connections.Connection) error {
	if connection.Status == "" {
		return nil
	}
	err := tx.Model(&connections.Connection{}).
		Where("id = ? AND (status = '' OR status IS NULL)", connection.ID).
		UpdateColumn("status", connection.Status).Error
	if err != nil {
		return ErrDBPut(err)
	}
	return nil
}

// reloadConnection replaces connection with its stored row.
func reloadConnection(tx *gorm.DB, connection *connections.Connection) error {
	stored := connections.Connection{}
	if err := tx.First(&stored, "id = ?", connection.ID).Error; err != nil {
		return ErrDBRead(err)
	}
	*connection = stored
	return nil
}

// DeleteConnectionById deletes a connection by its ID.
// Any related Kubernetes context and environment connection mappings are also removed.
//
// The connection row itself is soft-deleted (status "deleted", deleted_at
// set) rather than removed. Auto-registered connections (Grafana,
// Prometheus) derive their ID from the discovered service, so removing the
// row left nothing to tell rediscovery the user had deleted it: the same
// service was registered and connected again, without the metadata the user
// had added. Keeping the deletion record lets auto-registration leave a
// deleted connection deleted, as it already does for a connection deleted
// from the Connections table, whose status is "deleted". Soft-deleted rows
// are excluded from connection listings, and deleting one again is
// not-found.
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
	if connection.DeletedAt.Valid {
		return nil, ErrResultNotFound(gorm.ErrRecordNotFound)
	}
	// A Kubernetes connection's context row lives in its own table, and
	// LoadAllK8sContext lists every row of it. Left behind, the context keeps
	// being probed by the Kubernetes middlewares after its connection is gone,
	// and every probe records a "Failed to retrieve the connection" event. The
	// connection and its context therefore go together or not at all.
	deletedAt := time.Now()
	err = cp.DB.Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&connections.Connection{}).
			Where("id = ? AND deleted_at IS NULL", connection.ID).
			UpdateColumns(map[string]any{
				"status":     connections.DELETED,
				"deleted_at": deletedAt,
				"updated_at": deletedAt,
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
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
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrResultNotFound(err)
		}
		return nil, ErrDBDelete(err, cp.fetchUserDetails().ID.String())
	}

	// The returned connection keeps the status it had before deletion, as
	// the hard delete returned it: callers use it to tell, for example, that
	// a Kubernetes connection deleted while NOTFOUND resolves its
	// unreachable condition. The stored row reads "deleted".
	connection.DeletedAt = core.NullTime{Time: deletedAt, Valid: true}
	connection.UpdatedAt = deletedAt
	return &connection, nil
}

func (cp *ConnectionPersister) fetchUserDetails() *User {
	return LocalProviderUser()
}

func (cp *ConnectionPersister) UpdateConnectionStatusByID(connectionID core.Uuid, connectionStatus connections.ConnectionStatus) (*connections.Connection, error) {
	// A deletion record (deleted_at set, or status "deleted" from the
	// Connections table) must not be moved back to a live status here;
	// explicit re-creation goes through SaveConnection. Writing "deleted"
	// itself stays allowed.
	query := cp.DB.Model(&connections.Connection{}).Where("id = ? AND deleted_at IS NULL", connectionID)
	if connectionStatus != connections.DELETED {
		query = query.Where("status <> ?", connections.DELETED)
	}
	res := query.UpdateColumn("status", connectionStatus)
	if res.Error != nil {
		return nil, fmt.Errorf("error updating connection status: %v", res.Error)
	}
	if res.RowsAffected == 0 {
		return nil, ErrResultNotFound(gorm.ErrRecordNotFound)
	}

	updatedConnection := connections.Connection{}
	err := cp.DB.Model(&updatedConnection).Where("id = ?", connectionID).First(&updatedConnection).Error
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
	res := cp.DB.Model(&connections.Connection{}).Where("id = ? AND deleted_at IS NULL AND status IN ?", connectionID, fromStatuses).UpdateColumn("status", newStatus)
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

// UpdateConnectionMetadataFieldIfConnected sets or removes one metadata key
// only while the connection is still connected and has not changed since the
// caller loaded it, preserving every other metadata field from the latest
// stored row so a save cannot overwrite a concurrently changed endpoint while
// keeping its new credential. The write is conditioned on status and the read
// updated_at, and a lost race is retried against the latest row; zero rows
// affected, a non-connected status, or a configuration changed since the
// caller's snapshot leaves metadata untouched.
func (cp *ConnectionPersister) UpdateConnectionMetadataFieldIfConnected(connectionID core.Uuid, expectedUpdatedAt time.Time, field string, value any) (bool, *connections.Connection, error) {
	if cp == nil || cp.DB == nil {
		return false, nil, ErrDBConnection
	}
	if strings.TrimSpace(field) == "" {
		return false, nil, ErrDBPut(errors.New("connection metadata field must not be blank"))
	}

	const maxAttempts = 3
	for attempt := 0; attempt < maxAttempts; attempt++ {
		current := connections.Connection{}
		if err := cp.DB.Model(&current).Where("id = ? AND deleted_at IS NULL", connectionID).First(&current).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return false, nil, ErrResultNotFound(err)
			}
			return false, nil, ErrDBRead(err)
		}
		if current.Status != connections.CONNECTED {
			return false, &current, nil
		}
		if !expectedUpdatedAt.IsZero() && !current.UpdatedAt.Equal(expectedUpdatedAt) {
			return false, &current, nil
		}

		nextMetadata := core.Map{}
		for key, existing := range current.Metadata {
			nextMetadata[key] = existing
		}
		if value == nil {
			delete(nextMetadata, field)
		} else {
			nextMetadata[field] = value
		}

		var updatedConnection connections.Connection
		applied := false
		err := cp.DB.Transaction(func(tx *gorm.DB) error {
			res := tx.Model(&connections.Connection{}).
				Where("id = ? AND deleted_at IS NULL AND status = ? AND updated_at = ?", connectionID, connections.CONNECTED, current.UpdatedAt).
				UpdateColumns(map[string]any{"metadata": nextMetadata, "updated_at": time.Now()})
			if res.Error != nil {
				return ErrDBPut(res.Error)
			}
			if res.RowsAffected == 0 {
				return nil
			}
			if err := tx.Model(&updatedConnection).Where("id = ? AND deleted_at IS NULL", connectionID).First(&updatedConnection).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return ErrResultNotFound(err)
				}
				return ErrDBRead(err)
			}
			applied = true
			return nil
		})
		if err != nil {
			return false, nil, err
		}
		if applied {
			return true, &updatedConnection, nil
		}
	}
	current := connections.Connection{}
	if err := cp.DB.Model(&current).Where("id = ? AND deleted_at IS NULL", connectionID).First(&current).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil, ErrResultNotFound(err)
		}
		return false, nil, ErrDBRead(err)
	}
	if current.Status != connections.CONNECTED {
		return false, &current, nil
	}
	if !expectedUpdatedAt.IsZero() && !current.UpdatedAt.Equal(expectedUpdatedAt) {
		return false, &current, nil
	}
	return false, &current, ErrDBPut(errors.New("connection metadata update conflicted with a concurrent connection update"))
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
	connection.SchemaVersion = v1beta3.ConnectionSchemaVersion
	return connection, nil
}

// GetConnection gets an active connection by ID. If kind is provided, it
// also filters by kind. A soft-deleted connection is not found here, exactly
// as after the old hard delete: operational callers (detail endpoint,
// telemetry credential resolution, state machine) must not be able to use a
// connection the user deleted.
func (cp *ConnectionPersister) GetConnection(id core.Uuid, kind string) (*connections.Connection, error) {
	return cp.getConnection(id, kind, false)
}

// GetConnectionIncludingDeleted is GetConnection for the internal callers
// that must see the deletion record itself: auto-registration checking
// whether rediscovery should leave a deleted connection deleted, and the
// update path rejecting writes to it.
func (cp *ConnectionPersister) GetConnectionIncludingDeleted(id core.Uuid, kind string) (*connections.Connection, error) {
	return cp.getConnection(id, kind, true)
}

func (cp *ConnectionPersister) getConnection(id core.Uuid, kind string, includeDeleted bool) (*connections.Connection, error) {
	connection := connections.Connection{}
	query := cp.DB.Where("id = ?", id)
	if !includeDeleted {
		query = query.Where("deleted_at IS NULL")
	}
	if kind != "" {
		query = query.Where("kind = ?", kind)
	}
	err := query.First(&connection).Error
	connection.SchemaVersion = v1beta3.ConnectionSchemaVersion
	return &connection, err
}
