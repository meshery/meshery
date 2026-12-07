package models

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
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
	"gorm.io/gorm/clause"
)

// ConnectionPersister is the persister for persisting
// connections on the database
type ConnectionPersister struct {
	DB             *database.Handler
	transitionWork sync.Map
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
		query = query.Where("connection_type IN (?)", connType)
	}

	// Accept the public type alias while querying the persisted connection_type column.
	// The existing filter syntax is "key value"; JSON objects are also accepted.
	var jsonFilter map[string]string
	if json.Unmarshal([]byte(filter), &jsonFilter) == nil && jsonFilter != nil {
		for _, key := range []string{"type", "connection_type", "sub_type"} {
			if value, ok := jsonFilter[key]; ok {
				column := key
				if key == "type" {
					column = "connection_type"
				}
				query = query.Where(column+" = ?", value)
			}
		}
	} else {
		if filter == "type" || strings.HasPrefix(filter, "type ") {
			filter = "connection_type" + strings.TrimPrefix(filter, "type")
		}
		query = utils.ApplyFilters(query, filter, []string{"connection_type", "sub_type"})
	}

	query = query.Order(order)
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

	defer LockConnectionTransition(connection.ID)()
	err := cp.DB.Transaction(func(tx *gorm.DB) error {
		var err error
		*connection, _, _, err = saveConnectionIfMissing(tx, connection)
		return err
	})
	if err == nil {
		cp.discardSupersededWork(connection.ID, connection)
	}
	return connection, err
}

func saveConnectionIfMissing(tx *gorm.DB, defaults *connections.Connection) (connections.Connection, bool, *connections.Connection, error) {
	stored, err := connectionForUpdate(tx, defaults.ID)
	created := false
	if errors.Is(err, gorm.ErrRecordNotFound) {
		result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(defaults)
		if result.Error != nil {
			return stored, false, nil, result.Error
		}
		created = result.RowsAffected != 0
		stored, err = connectionForUpdate(tx, defaults.ID)
	}
	before := stored
	if err != nil || !repairMissingConnectionFields(&stored, defaults) {
		return stored, created, nil, err
	}
	stored.UpdatedAt = nextConnectionUpdate(stored.UpdatedAt)
	err = tx.Model(&stored).Select("Kind", "Name", "ConnectionType", "SubType", "Status", "Metadata", "UpdatedAt").UpdateColumns(&stored).Error
	return stored, created, &before, err
}

// DeleteConnectionById deletes a connection by its ID.
// Any related Kubernetes context and environment connection mappings are also removed.
func (cp *ConnectionPersister) DeleteConnectionById(connectionID core.Uuid) (*connections.Connection, error) {
	defer LockConnectionTransition(connectionID)()
	var connection connections.Connection
	err := cp.DB.Transaction(func(tx *gorm.DB) error {
		var err error
		connection, err = connectionForUpdate(tx, connectionID)
		if err != nil {
			return err
		}
		kubernetes, err := isPersistedKubernetesConnection(tx, &connection)
		if err != nil {
			return err
		}
		return deleteConnection(tx, &connection, kubernetes)
	})
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrResultNotFound(err)
		}
		return nil, ErrDBDelete(err, cp.fetchUserDetails().ID.String())
	}

	connectionMetadataEdits.Delete(connectionID)
	cp.discardSupersededWork(connectionID, nil)
	return &connection, nil
}

func deleteConnection(tx *gorm.DB, connection *connections.Connection, kubernetes bool) error {
	if err := tx.Delete(connection).Error; err != nil {
		return err
	}
	if tx.Migrator().HasTable(&schemasEnv.EnvironmentConnectionMapping{}) {
		if err := tx.Where("connection_id = ?", connection.ID.String()).Delete(&schemasEnv.EnvironmentConnectionMapping{}).Error; err != nil {
			return err
		}
	}
	if !kubernetes {
		return nil
	}
	return kubernetesContextsForConnection(tx, connection.ID).Delete(&K8sContext{}).Error
}

func kubernetesContextsForConnection(tx *gorm.DB, id core.Uuid) *gorm.DB {
	normalized := strings.ReplaceAll(id.String(), "-", "")
	return tx.Where("(LOWER(connection_id) IN ? OR ((connection_id IS NULL OR connection_id = '') AND LOWER(id) IN ?))",
		[]string{id.String(), normalized}, []string{id.String(), normalized})
}

func connectionForUpdate(tx *gorm.DB, id core.Uuid) (connections.Connection, error) {
	var connection connections.Connection
	err := lockPersistedRow(tx).Take(&connection, "id = ?", id).Error
	return connection, err
}

func lockPersistedRow(query *gorm.DB) *gorm.DB {
	if query.Name() == "postgres" {
		return query.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	return query
}

func SameConnectionTransition(current, observed *connections.Connection) bool {
	return sameConnectionTransition(transitionIdentity(current), transitionIdentity(observed))
}

type connectionTransitionIdentity struct {
	id                   core.Uuid
	createdAt, updatedAt time.Time
	status               connections.ConnectionStatus
}

func transitionIdentity(connection *connections.Connection) connectionTransitionIdentity {
	return connectionTransitionIdentity{
		id: connection.ID, createdAt: connection.CreatedAt, updatedAt: connection.UpdatedAt, status: connection.Status,
	}
}

func sameConnectionTransition(current, observed connectionTransitionIdentity) bool {
	if current.id != observed.id || !current.createdAt.Equal(observed.createdAt) || current.status != observed.status {
		return false
	}
	if current.updatedAt.Equal(observed.updatedAt) {
		return true
	}
	value, ok := connectionMetadataEdits.Load(current.id)
	if !ok {
		return false
	}
	edit := value.(connectionMetadataEdit)
	return edit.createdAt.Equal(current.createdAt) && edit.status == current.status &&
		!observed.updatedAt.Before(edit.first) && !observed.updatedAt.After(current.updatedAt) &&
		!current.updatedAt.After(edit.last)
}

type connectionMetadataEdit struct {
	createdAt   time.Time
	status      connections.ConnectionStatus
	first, last time.Time
}

var connectionMetadataEdits sync.Map

type connectionTransitionLock struct {
	mu   sync.Mutex
	refs int
}

var connectionTransitionLocks = struct {
	sync.Mutex
	entries map[core.Uuid]*connectionTransitionLock
}{entries: make(map[core.Uuid]*connectionTransitionLock)}

func LockConnectionTransition(id core.Uuid) func() {
	connectionTransitionLocks.Lock()
	lock := connectionTransitionLocks.entries[id]
	if lock == nil {
		lock = &connectionTransitionLock{}
		connectionTransitionLocks.entries[id] = lock
	}
	lock.refs++
	connectionTransitionLocks.Unlock()

	lock.mu.Lock()
	return func() {
		lock.mu.Unlock()
		connectionTransitionLocks.Lock()
		lock.refs--
		if lock.refs == 0 {
			delete(connectionTransitionLocks.entries, id)
		}
		connectionTransitionLocks.Unlock()
	}
}

type connectionTransitionWorkKey struct{}

type connectionTransitionWork struct {
	identity connectionTransitionIdentity
	ctx      context.Context
	cancel   context.CancelFunc
	request  *kubernetesStatusRequest
	retired  bool
}

type kubernetesStatusRequest struct {
	owner     core.Uuid
	status    connections.ConnectionStatus
	recovery  bool
	claimed   bool
	completed bool
}

func (cp *ConnectionPersister) workForTransition(connection *connections.Connection) *connectionTransitionWork {
	cp.discardSupersededWork(connection.ID, connection)
	if value, ok := cp.transitionWork.Load(connection.ID); ok {
		return value.(*connectionTransitionWork)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ctx = context.WithValue(ctx, connectionTransitionWorkKey{}, connection.ID)
	work := &connectionTransitionWork{identity: transitionIdentity(connection), ctx: ctx, cancel: cancel}
	cp.transitionWork.Store(connection.ID, work)
	return work
}

func (cp *ConnectionPersister) ConnectionTransitionContext(connection *connections.Connection) context.Context {
	return cp.workForTransition(connection).ctx
}

func (cp *ConnectionPersister) ClaimKubernetesStatusDispatch(connection *connections.Connection) (core.Uuid, bool, func(bool)) {
	return cp.claimKubernetesStatusDispatch(connection, false)
}

func (cp *ConnectionPersister) ClaimKubernetesRecovery(connection *connections.Connection) (core.Uuid, func(bool)) {
	owner, _, finish := cp.claimKubernetesStatusDispatch(connection, true)
	return owner, finish
}

func (cp *ConnectionPersister) claimKubernetesStatusDispatch(connection *connections.Connection, recoveryOnly bool) (core.Uuid, bool, func(bool)) {
	unlock := LockConnectionTransition(connection.ID)
	defer unlock()
	work := cp.currentTransitionWork(connection)
	if work == nil || work.request == nil || work.request.claimed || work.request.completed || (recoveryOnly && !work.request.recovery) {
		return uuid.Nil, false, nil
	}
	request := work.request
	request.claimed = true
	return request.owner, request.recovery, func(completed bool) {
		defer LockConnectionTransition(connection.ID)()
		request.claimed = false
		request.completed = completed
	}
}

func (cp *ConnectionPersister) KubernetesRecoveryPending(connection *connections.Connection) bool {
	work := cp.currentTransitionWork(connection)
	return work != nil && work.request != nil && work.request.recovery && !work.request.completed
}

func (cp *ConnectionPersister) RunKubernetesRetirement(connection *connections.Connection, teardown func() error) (bool, error) {
	work := cp.workForTransition(connection)
	if work.retired {
		return false, nil
	}
	err := teardown()
	work.retired = err == nil
	return true, err
}

func (cp *ConnectionPersister) KubernetesRetirementCompleted(connection *connections.Connection) bool {
	defer LockConnectionTransition(connection.ID)()
	work := cp.currentTransitionWork(connection)
	return work != nil && work.retired
}

func (cp *ConnectionPersister) currentTransitionWork(connection *connections.Connection) *connectionTransitionWork {
	if value, ok := cp.transitionWork.Load(connection.ID); ok {
		work := value.(*connectionTransitionWork)
		identity := transitionIdentity(connection)
		if sameConnectionTransition(identity, work.identity) || sameConnectionTransition(work.identity, identity) {
			return work
		}
	}
	return nil
}

func lockConnectionTransitionWork(ctx context.Context) (unlock func(), current bool) {
	unlock = func() {}
	if id, ok := ctx.Value(connectionTransitionWorkKey{}).(core.Uuid); ok {
		unlock = LockConnectionTransition(id)
	}
	return unlock, ctx.Err() == nil
}

func RunConnectionTransitionEffect(ctx context.Context, effect func()) bool {
	unlock, current := lockConnectionTransitionWork(ctx)
	defer unlock()
	if current {
		effect()
	}
	return current
}

func (cp *ConnectionPersister) discardSupersededWork(id core.Uuid, current *connections.Connection) {
	if value, ok := cp.transitionWork.Load(id); ok {
		work := value.(*connectionTransitionWork)
		if current == nil || !sameConnectionTransition(transitionIdentity(current), work.identity) {
			work.cancel()
			cp.transitionWork.Delete(id)
		}
	}
}

func recordConnectionMetadataEdit(before, after *connections.Connection) {
	edit := connectionMetadataEdit{createdAt: before.CreatedAt, status: before.Status, first: before.UpdatedAt, last: after.UpdatedAt}
	if value, ok := connectionMetadataEdits.Load(before.ID); ok {
		previous := value.(connectionMetadataEdit)
		if previous.createdAt.Equal(edit.createdAt) && previous.status == edit.status && previous.last.Equal(edit.first) {
			edit.first = previous.first
		}
	}
	connectionMetadataEdits.Store(before.ID, edit)
}

func (l *DefaultLocalProvider) KubernetesConnectionForContext(id core.Uuid, context K8sContext, expected *connections.Connection, link bool) (*connections.Connection, error) {
	var connection connections.Connection
	checkBinding := func(tx *gorm.DB) error {
		var err error
		connection, err = connectionForUpdate(tx, id)
		if err != nil {
			return err
		}
		if (expected != nil && !SameConnectionTransition(&connection, expected)) ||
			(connection.Kind != "" && !strings.EqualFold(connection.Kind, "kubernetes")) {
			return gorm.ErrRecordNotFound
		}
		var persisted K8sContext
		if err := lockPersistedRow(tx).Take(&persisted, "id = ?", context.ID).Error; err != nil {
			return err
		}
		if !sameKubernetesContext(&persisted, &context) ||
			(context.ConnectionID != "" && uuid.FromStringOrNil(context.ConnectionID) != id) {
			return gorm.ErrRecordNotFound
		}
		if persisted.ConnectionID == "" && link && connection.Status != connections.DELETED {
			return tx.Model(&persisted).Update("connection_id", id.String()).Error
		}
		return kubernetesContextsForConnection(tx, id).Select("id").Take(&K8sContext{}, "id = ?", persisted.ID).Error
	}
	db := l.ConnectionPersister.DB.DB
	var err error
	if link {
		err = connectionConditionTransaction(db, checkBinding)
	} else {
		err = db.Transaction(checkBinding)
	}
	if err != nil {
		return nil, err
	}
	return &connection, nil
}

func sameKubernetesContext(current, observed *K8sContext) bool {
	return current.ID == observed.ID &&
		((current.CreatedAt == nil && observed.CreatedAt == nil) ||
			(current.CreatedAt != nil && observed.CreatedAt != nil && current.CreatedAt.Equal(*observed.CreatedAt)))
}

func nextConnectionUpdate(previous time.Time) time.Time {
	return nextConnectionTimestamp(time.Now(), previous)
}

func nextConnectionTimestamp(now, previous time.Time) time.Time {
	now = now.UTC().Truncate(time.Microsecond)
	if !now.After(previous) {
		return previous.UTC().Truncate(time.Microsecond).Add(time.Microsecond)
	}
	return now
}

func repairMissingConnectionFields(connection, defaults *connections.Connection) bool {
	healed := false
	if connection.Kind == "" && defaults.Kind != "" {
		connection.Kind = defaults.Kind
		healed = true
	}
	if connection.Name == "" && defaults.Name != "" {
		connection.Name = defaults.Name
		healed = true
	}
	if connection.ConnectionType == "" && defaults.ConnectionType != "" {
		connection.ConnectionType = defaults.ConnectionType
		healed = true
	}
	if connection.SubType == "" && defaults.SubType != "" {
		connection.SubType = defaults.SubType
		healed = true
	}
	if connection.Status == "" && defaults.Status != "" {
		connection.Status = defaults.Status
		healed = true
	}
	if connection.Metadata == nil && defaults.Metadata != nil {
		connection.Metadata = defaults.Metadata
		healed = true
	}
	return healed
}

func (l *DefaultLocalProvider) CommitDiscoveredK8sConnection(observed *connections.Connection, status connections.ConnectionStatus, k8sContext K8sContext) (bool, *connections.Connection, error) {
	payload := l.k8sConnectionPayload(k8sContext, nil)
	defaults := connectionFromPayload(&payload, nil)
	repair := func(tx *gorm.DB, connection *connections.Connection) error {
		if (connection.Kind != "" && !strings.EqualFold(connection.Kind, "kubernetes")) ||
			(connection.Status != "" && !connections.ShouldConnectionBeManaged(*connection)) {
			return gorm.ErrRecordNotFound
		}
		var persisted K8sContext
		if err := lockPersistedRow(kubernetesContextsForConnection(tx, connection.ID)).
			Take(&persisted, "id = ?", k8sContext.ID).Error; err != nil {
			return err
		}
		if !sameKubernetesContext(&persisted, &k8sContext) {
			return gorm.ErrRecordNotFound
		}
		serverID := k8sContext.KubernetesServerID
		if err := lockKubernetesClusterData(tx, serverID); err != nil {
			return err
		}
		healed := repairMissingConnectionFields(connection, &defaults)
		contextUpdates := map[string]any{}
		if serverID != nil && !serverID.IsNil() && connection.Metadata["kubernetesServerId"] != serverID.String() {
			connection.Metadata["kubernetesServerId"] = serverID.String()
			healed = true
		}
		if serverID != nil && !serverID.IsNil() && (persisted.KubernetesServerID == nil || *persisted.KubernetesServerID != *serverID) {
			contextUpdates["kubernetes_server_id"] = serverID
		}
		if k8sContext.Version != "" && connection.Metadata["version"] != k8sContext.Version {
			connection.Metadata["version"] = k8sContext.Version
			healed = true
		}
		if k8sContext.Version != "" && k8sContext.Version != persisted.Version {
			contextUpdates["version"] = k8sContext.Version
		}
		if len(contextUpdates) != 0 {
			if err := tx.Model(&persisted).Updates(contextUpdates).Error; err != nil {
				return err
			}
		}
		if !healed {
			return nil
		}
		return tx.Model(connection).Select("Kind", "Name", "ConnectionType", "SubType", "Metadata").UpdateColumns(connection).Error
	}
	return l.ConnectionPersister.updateConnectionStatus(observed.ID, observed, nil, status, true, repair)
}

func (cp *ConnectionPersister) fetchUserDetails() *User {
	return LocalProviderUser()
}

func (cp *ConnectionPersister) UpdateConnectionStatusByID(connectionID core.Uuid, connectionStatus connections.ConnectionStatus) (*connections.Connection, error) {
	defer LockConnectionTransition(connectionID)()
	_, updated, err := cp.updateConnectionStatus(connectionID, nil, nil, connectionStatus, false, nil)
	return updated, err
}

func (cp *ConnectionPersister) UpdateConnectionStatusIf(connectionID core.Uuid, fromStatuses []connections.ConnectionStatus, newStatus connections.ConnectionStatus) (bool, *connections.Connection, error) {
	if len(fromStatuses) == 0 {
		return false, nil, nil
	}
	defer LockConnectionTransition(connectionID)()
	return cp.updateConnectionStatus(connectionID, nil, fromStatuses, newStatus, false, nil)
}

// UpdateConnectionInstanceStatusIf only updates the row originally observed by
// a local state machine. The read-back shares the write transaction.
func (cp *ConnectionPersister) UpdateConnectionInstanceStatusIf(observed *connections.Connection, newStatus connections.ConnectionStatus, discovery bool) (bool, *connections.Connection, error) {
	return cp.updateConnectionStatus(observed.ID, observed, nil, newStatus, discovery, nil)
}

func (cp *ConnectionPersister) updateConnectionStatus(id core.Uuid, observed *connections.Connection, fromStatuses []connections.ConnectionStatus, newStatus connections.ConnectionStatus, discovery bool, repair func(*gorm.DB, *connections.Connection) error) (bool, *connections.Connection, error) {
	var updated connections.Connection
	var applied, advanced bool
	err := connectionConditionTransaction(cp.DB.DB, func(tx *gorm.DB) error {
		if tx.Name() == "sqlite" {
			// Start the write transaction before reading the current row. A
			// concurrent event insert could otherwise invalidate a read snapshot
			// before SQLite promotes it to a writer.
			if err := tx.Exec("UPDATE connections SET status = status WHERE 0").Error; err != nil {
				return err
			}
		}
		var err error
		updated, err = connectionForUpdate(tx, id)
		if errors.Is(err, gorm.ErrRecordNotFound) && (observed != nil || fromStatuses != nil) {
			return nil
		}
		if err != nil {
			return err
		}
		if (fromStatuses != nil && !slices.Contains(fromStatuses, updated.Status)) ||
			(observed != nil && !SameConnectionTransition(&updated, observed)) {
			return nil
		}
		priorStatus := updated.Status
		if repair != nil {
			if err := repair(tx, &updated); err != nil {
				return err
			}
		}
		applied = true
		if observed != nil && priorStatus == newStatus {
			updated.Status = priorStatus
			return nil
		}
		version := nextConnectionUpdate(updated.UpdatedAt)
		if err := tx.Model(&updated).UpdateColumns(map[string]any{"status": newStatus, "updated_at": version}).Error; err != nil {
			return err
		}
		advanced = true
		return tx.Take(&updated, "id = ?", id).Error
	})
	if err != nil || !applied {
		return false, nil, err
	}
	if advanced {
		var request *kubernetesStatusRequest
		if discovery {
			if work := cp.currentTransitionWork(observed); work != nil && work.request != nil && work.request.recovery && work.request.claimed {
				request = work.request
			}
		}
		connectionMetadataEdits.Delete(id)
		cp.discardSupersededWork(id, &updated)
		if request != nil {
			cp.workForTransition(&updated).request = request
		}
	}
	return true, &updated, nil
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
