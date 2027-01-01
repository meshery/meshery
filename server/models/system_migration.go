package models

import (
	"fmt"
	"time"

	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/models/events"
	meshsyncmodel "github.com/meshery/meshsync/pkg/model"
	"github.com/meshery/schemas/models/v1beta1/workspace"
	schemasOrganization "github.com/meshery/schemas/models/v1beta2/organization"
	"github.com/meshery/schemas/models/v1beta3/environment"
	"gorm.io/gorm"
)

// SystemDatabaseModels is the single, authoritative list of every system table
// Meshery boots with. It is the source of truth used by every path that
// migrates the system database: server boot (cmd/main.go), the database reset
// handler (handlers/database_handlers.go), and the GraphQL hard reset
// (internal/graphql/resolver/meshsync.go).
//
// Both reset paths drop every table and then re-migrate. Historically each site
// hand-maintained its own subset of this list, and the two reset subsets drifted
// out of date: tables added to boot over time (connections, environments,
// environment_connection_mappings, workspaces, events, ...) were never
// recreated after a reset. That is why GET /api/integrations/connections
// returned HTTP 500 (meshery-server-1032) after a reset - ConnectionPersister
// .GetConnections LEFT JOINs environment_connection_mappings, which no longer
// existed. Routing all three sites through this one list makes that class of bug
// impossible: no path can drop every table and re-migrate a subset.
//
// The pointer/value receiver forms mirror exactly what boot has always used;
// keep any new system table in sync here rather than at a call site.
func SystemDatabaseModels() []interface{} {
	return []interface{}{
		&meshsyncmodel.KubernetesKeyValue{},
		&meshsyncmodel.KubernetesResource{},
		&meshsyncmodel.KubernetesResourceSpec{},
		&meshsyncmodel.KubernetesResourceStatus{},
		&meshsyncmodel.KubernetesResourceObjectMeta{},
		&PerformanceProfile{},
		&MesheryResult{},
		&MesheryPattern{},
		&MesheryFilter{},
		&PatternResource{},
		&MesheryApplication{},
		&UserPreference{},
		&UserCapabilities{},
		&PerformanceTestConfig{},
		&SmiResultWithID{},
		K8sContext{},
		schemasOrganization.Organization{},
		Key{},
		&Credential{},
		connections.Connection{},
		environment.Environment{},
		environment.EnvironmentConnectionMapping{},
		workspace.Workspace{},
		workspace.WorkspacesEnvironmentsMapping{},
		workspace.WorkspacesDesignsMapping{},
		workspace.WorkspacesTeamsMapping{},
		workspace.WorkspacesViewsMapping{},
		events.Event{},
		EventIdempotencyBinding{},
		&SystemSetting{},
	}
}

// AutoMigrateSystemTables migrates every system table in SystemDatabaseModels
// onto db. Every path that (re)builds the system database must call this rather
// than migrating an inline list, so no path can ever again drop all tables and
// re-migrate only a subset.
func AutoMigrateSystemTables(db *database.Handler) error {
	if err := db.AutoMigrate(SystemDatabaseModels()...); err != nil {
		return err
	}
	if err := migrateConnectionTypeColumn(db); err != nil {
		return err
	}
	if err := migrateMesheryResultsProfileIndex(db); err != nil {
		return err
	}
	if err := migrateEventCorrelationIndex(db); err != nil {
		return err
	}
	if err := migrateEventQueryIndexes(db); err != nil {
		return err
	}
	if err := migrateMeshSyncIndexes(db); err != nil {
		return err
	}
	designErr := migrateWorkspaceDesignMappingIndex(db)
	environmentErr := migrateWorkspaceEnvironmentMappingIndex(db)
	if err := migrateMappingActiveUniqueIndexes(db); err != nil {
		return err
	}
	if designErr != nil {
		return designErr
	}
	return environmentErr
}

// migrateWorkspaceEnvironmentMappingIndex backs the correlated EXISTS and NOT
// EXISTS subqueries in GetWorkspaceEnvironments. Keep deleted_at out:
// assignment lookups filter on the pair columns, and the delete-all cleanup
// path uses the same pair predicate without an active-row filter
// (see #26341, #26141).
func migrateWorkspaceEnvironmentMappingIndex(db *database.Handler) error {
	if err := db.Exec("CREATE INDEX IF NOT EXISTS idx_workspaces_environments_mappings_workspace_environment ON workspaces_environments_mappings (workspace_id, environment_id)").Error; err != nil {
		return ErrWorkspaceEnvironmentMappingIndex(err)
	}
	return nil
}

// migrateWorkspaceDesignMappingIndex backs workspace-scoped design listing and
// mapping mutations. Keep deleted_at out: deletion paths without an active-row
// predicate also use this smaller index (see #26141).
func migrateWorkspaceDesignMappingIndex(db *database.Handler) error {
	if err := db.Exec("CREATE INDEX IF NOT EXISTS idx_workspaces_designs_mappings_workspace_design ON workspaces_designs_mappings (workspace_id, design_id)").Error; err != nil {
		return ErrWorkspaceDesignMappingIndex(err)
	}
	return nil
}

// migrateMesheryResultsProfileIndex backs profile-scoped result reads and the
// correlated result aggregates in GetPerformanceProfiles on boot and reset.
func migrateMesheryResultsProfileIndex(db *database.Handler) error {
	if err := db.Exec("CREATE INDEX IF NOT EXISTS idx_meshery_results_performance_profile ON meshery_results (performance_profile)").Error; err != nil {
		return ErrResultsProfileIndex(err)
	}
	return nil
}

// openEventCorrelationIndex is the partial unique index that keeps at most one
// open event (no resolved_at) per owner and correlation_key, which the
// createEvent correlation contract requires. EventsPersister.PersistEvent
// relies on it to make opening a condition atomic. Its predicate covers exactly
// the rows correlatesEvent correlates: rows without a correlation_key, and rows
// that identify no user (no owner or the zero owner), are recorded
// uncorrelated, so they are outside the index and never conflict.
const openEventCorrelationIndex = `CREATE UNIQUE INDEX IF NOT EXISTS idx_events_open_correlation
	ON events (owner, correlation_key)
	WHERE correlation_key IS NOT NULL AND correlation_key <> ''
		AND owner IS NOT NULL AND owner <> '00000000-0000-0000-0000-000000000000'
		AND resolved_at IS NULL`

// migrateEventCorrelationIndex creates openEventCorrelationIndex. GORM's tags
// cannot express a partial index, so it is created here, after AutoMigrate has
// added the correlation columns. The statement is idempotent and runs on every
// boot and reset.
func migrateEventCorrelationIndex(db *database.Handler) error {
	if err := db.Exec(openEventCorrelationIndex).Error; err != nil {
		return ErrMigrateEventCorrelationIndex(err)
	}
	return nil
}

// eventQueryIndexes back the Notification Center queries. GetEvents filters by
// owner and sorts by created_at; getCountBySeverity filters by owner and status
// and groups by severity. events.Event is a meshkit type, so the indexes are
// created here rather than through gorm tags. Each statement is idempotent and
// runs on every boot and reset.
var eventQueryIndexes = []string{
	"CREATE INDEX IF NOT EXISTS idx_events_owner_created_at ON events (owner, created_at)",
	"CREATE INDEX IF NOT EXISTS idx_events_owner_status_severity ON events (owner, status, severity)",
	"CREATE INDEX IF NOT EXISTS idx_events_open_correlation_key ON events (correlation_key) WHERE resolved_at IS NULL AND owner IS NOT NULL AND correlation_key IS NOT NULL",
}

// migrateEventQueryIndexes creates every index in eventQueryIndexes.
func migrateEventQueryIndexes(db *database.Handler) error {
	for _, stmt := range eventQueryIndexes {
		if err := db.Exec(stmt).Error; err != nil {
			return ErrMigrateEventIndexes(err)
		}
	}
	return nil
}

// migrateConnectionTypeColumn carries connection types saved before schemas
// v1.3.152 into the `type` column. The v1beta3 Connection used to map
// ConnectionType onto `connection_type`; it now maps onto `type`, the column
// meshkit's registry already wrote, so rows the server saved itself would
// otherwise read back with no type. The old column is left in place so a
// downgrade still finds its data. The update only touches rows whose `type`
// is empty, which makes it safe on every boot and reset.
func migrateConnectionTypeColumn(db *database.Handler) error {
	m := db.Migrator()
	if !m.HasTable("connections") || !m.HasColumn("connections", "connection_type") || !m.HasColumn("connections", "type") {
		return nil
	}
	err := db.Exec(`UPDATE connections SET type = connection_type
		WHERE (type IS NULL OR type = '') AND connection_type IS NOT NULL AND connection_type <> ''`).Error
	if err != nil {
		return ErrMigrateConnectionType(err)
	}
	return nil
}

// meshSyncIndexes back the GraphQL ControlPlane/Addons/DataPlane and MeshSync
// handler queries. meshsyncmodel types omit composite indexes, so they are created
// idempotently here after AutoMigrate on every boot and database reset.
var meshSyncIndexes = []struct {
	name string
	ddl  string
}{
	{
		name: "idx_kubernetes_resources_cluster_id_kind",
		ddl:  "CREATE INDEX IF NOT EXISTS idx_kubernetes_resources_cluster_id_kind ON kubernetes_resources (cluster_id, kind)",
	},
	{
		name: "idx_kubernetes_resource_object_meta_namespace_name",
		ddl:  "CREATE INDEX IF NOT EXISTS idx_kubernetes_resource_object_meta_namespace_name ON kubernetes_resource_object_meta (namespace, name)",
	},
	{
		name: "idx_kubernetes_key_values_id_kind",
		ddl:  "CREATE INDEX IF NOT EXISTS idx_kubernetes_key_values_id_kind ON kubernetes_key_values (id, kind)",
	},
}

// migrateMeshSyncIndexes creates every index in meshSyncIndexes.
func migrateMeshSyncIndexes(db *database.Handler) error {
	for _, idx := range meshSyncIndexes {
		if err := db.Exec(idx.ddl).Error; err != nil {
			return ErrMigrateMeshSyncIndexes(fmt.Errorf("creating index %s: %w", idx.name, err))
		}
	}
	return nil
}

// mappingActiveUniqueIndexes enforces at most one active row (deleted_at IS NULL)
// per pair across all 5 environment and workspace mapping tables.
// The existing non-unique lookup indexes for workspace environments and designs
// remain unchanged.
var mappingActiveUniqueIndexes = []struct {
	table string
	colA  string
	colB  string
	index string
}{
	{
		table: "environment_connection_mappings",
		colA:  "environment_id",
		colB:  "connection_id",
		index: "idx_env_conn_mappings_active_unique",
	},
	{
		table: "workspaces_environments_mappings",
		colA:  "workspace_id",
		colB:  "environment_id",
		index: "idx_ws_env_mappings_active_unique",
	},
	{
		table: "workspaces_designs_mappings",
		colA:  "workspace_id",
		colB:  "design_id",
		index: "idx_ws_design_mappings_active_unique",
	},
	{
		table: "workspaces_views_mappings",
		colA:  "workspace_id",
		colB:  "view_id",
		index: "idx_ws_view_mappings_active_unique",
	},
	{
		table: "workspaces_teams_mappings",
		colA:  "workspace_id",
		colB:  "team_id",
		index: "idx_ws_team_mappings_active_unique",
	},
}

// mappingActiveUniqueMigrationLockID is a fixed advisory lock key used to
// serialize concurrent PostgreSQL boots running migrateMappingActiveUniqueIndexes.
const mappingActiveUniqueMigrationLockID int64 = 78246190345218

// migrateMappingActiveUniqueIndexes soft-deletes any duplicate active rows
// (keeping the earliest created_at, tie-broken by id) and then creates each
// partial unique index idempotently on every boot and database reset.
func migrateMappingActiveUniqueIndexes(db *database.Handler) error {
	now := time.Now().UTC()
	for _, spec := range mappingActiveUniqueIndexes {
		dedupSQL := fmt.Sprintf(`UPDATE %s
SET deleted_at = ?
WHERE deleted_at IS NULL
	AND EXISTS (
		SELECT 1 FROM %s AS earlier
		WHERE earlier.%s = %s.%s
			AND earlier.%s = %s.%s
			AND earlier.deleted_at IS NULL
			AND (
				earlier.created_at < %s.created_at
				OR (earlier.created_at IS NULL AND %s.created_at IS NOT NULL)
				OR (
					(earlier.created_at = %s.created_at OR (earlier.created_at IS NULL AND %s.created_at IS NULL))
					AND earlier.id < %s.id
				)
			)
	)`,
			spec.table, spec.table,
			spec.colA, spec.table, spec.colA,
			spec.colB, spec.table, spec.colB,
			spec.table, spec.table,
			spec.table, spec.table, spec.table,
		)
		indexSQL := fmt.Sprintf(
			"CREATE UNIQUE INDEX IF NOT EXISTS %s ON %s (%s, %s) WHERE deleted_at IS NULL",
			spec.index, spec.table, spec.colA, spec.colB,
		)
		err := db.Transaction(func(tx *gorm.DB) error {
			if tx.Name() == database.POSTGRES {
				// Serialize concurrent boots so dedup and CREATE UNIQUE INDEX IF NOT EXISTS
				// do not race on PostgreSQL's pg_class catalog entry.
				if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", mappingActiveUniqueMigrationLockID).Error; err != nil {
					return err
				}
			}
			if err := tx.Exec(dedupSQL, now).Error; err != nil {
				return err
			}
			return tx.Exec(indexSQL).Error
		})
		if err != nil {
			return ErrDBCreate(fmt.Errorf("migrating active unique index %s on %s: %w", spec.index, spec.table, err))
		}
	}
	return nil
}
