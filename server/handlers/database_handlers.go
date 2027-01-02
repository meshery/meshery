package handlers

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	"github.com/meshery/meshery/server/models"
	mkerrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	system "github.com/meshery/schemas/models/v1beta1/system"
	"github.com/spf13/viper"
)

func (h *Handler) GetSystemDatabase(w http.ResponseWriter, r *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	if h == nil || h.dbHandler == nil || h.dbHandler.DB == nil {
		err := ErrObtainDatabaseHandler()
		if h != nil && h.log != nil {
			h.log.Error(err)
		}
		writeMeshkitError(w, err, http.StatusInternalServerError)
		return
	}
	if r == nil || r.URL == nil {
		writeJSONError(w, "request cannot be nil", http.StatusBadRequest)
		return
	}
	var tables []system.SystemDatabaseTable
	var recordCount int
	var totalTables int64
	page, offset, limit, search, order, sort, _ := getPaginationParams(r)

	tableFinder := h.dbHandler.DB.Table("sqlite_schema").
		Where("type = ?", "table")

	if search != "" {
		tableFinder = tableFinder.Where("name LIKE ?", "%"+search+"%")
	}

	tableFinder.Count(&totalTables)

	if limit != 0 {
		tableFinder = tableFinder.Limit(limit)
	}
	if offset != 0 {
		tableFinder = tableFinder.Offset(offset)
	}
	if order != "" {
		order = strings.TrimSpace(order)
		if !strings.Contains(order, " ") {
			if strings.EqualFold(strings.TrimSpace(sort), "desc") {
				order = fmt.Sprintf("%s desc", order)
			} else {
				order = fmt.Sprintf("%s asc", order)
			}
		}
		order = models.SanitizeOrderInput(order, []string{"name"})
		if order != "" {
			tableFinder = tableFinder.Order(order)
		}
	}

	tableFinder.Find(&tables)

	for i := range tables {
		h.dbHandler.DB.Table(tables[i].Name).Count(&tables[i].Count)
		recordCount += int(tables[i].Count)
	}

	databaseSummary := &system.SystemDatabaseSummary{
		Page: page,
		// Report the tables actually returned, not the requested limit:
		// limit is 0 for pageSize=all and overstates a partial last page.
		PageSize:    len(tables),
		TotalTables: int(totalTables),
		RecordCount: recordCount,
		Tables:      tables,
	}

	w.Header().Set("Content-Type", "application/json")

	val, err := json.Marshal(databaseSummary)
	if err != nil {
		merr := models.ErrMarshal(err, "database summary")
		h.log.Error(merr)
		writeMeshkitError(w, merr, http.StatusInternalServerError)
		return
	}
	if _, err := fmt.Fprint(w, string(val)); err != nil && h.log != nil {
		h.log.Error(err)
	}
}

// CanResetSystemDatabase reports whether the caller may reset the system
// database. Resetting drops every system table except events and re-seeds,
// so authentication alone is not enough: on a remote provider the caller
// must hold an administrative role - Provider Admin (the seeded global
// "admin" role) or Org Admin ("organization admin") - globally or in at
// least one organization. That is the same role set the Reset Database
// permission key (server/permissions/keys.csv) is granted to; the UI gate
// on that key is client-side only and authorizes nothing server-side. Both
// reset entry points - DELETE /api/system/database/reset and the GraphQL
// resyncCluster hard reset - must consult this predicate.
//
// The local provider is exempt: it is single-user, so the caller owns the
// deployment and there is no other member whose data a reset could wipe.
//
// Anything else fails closed: a nil provider, a nil user, a user whose
// organization memberships were not measured (Organizations or
// OrganizationsWithRoles nil), and every non-admin role - including Team,
// Workspace and Academy Admin - are denied.
func CanResetSystemDatabase(user *models.User, provider models.Provider) bool {
	return canPerformAdminAction(user, provider, resetAdminRoles)
}

// CanFlushMeshSyncData reports whether the caller may flush a cluster's
// MeshSync data (the GraphQL resyncCluster clearDB action without a hard
// reset). Flushing deletes the discovered resources recorded for a cluster,
// so - as with a reset - authentication alone is not enough on a remote
// provider: the caller must hold Workspace Admin, Org Admin, or Provider
// Admin, globally or in at least one organization. That is the role set
// the Flush Meshsync data permission key (server/permissions/keys.csv) is
// granted to. The local provider is exempt and everything else fails
// closed, exactly as in CanResetSystemDatabase.
func CanFlushMeshSyncData(user *models.User, provider models.Provider) bool {
	return canPerformAdminAction(user, provider, flushAdminRoles)
}

// resetAdminRoles and flushAdminRoles are the normalized role names allowed
// to reset the system database and to flush MeshSync data respectively,
// mirroring the Reset Database and Flush Meshsync data rows of
// server/permissions/keys.csv.
var (
	resetAdminRoles = map[string]bool{
		"admin":              true,
		"provider admin":     true,
		"org admin":          true,
		"organization admin": true,
		"organisation admin": true,
	}
	flushAdminRoles = map[string]bool{
		"admin":              true,
		"provider admin":     true,
		"org admin":          true,
		"organization admin": true,
		"organisation admin": true,
		"workspace admin":    true,
	}
)

// canPerformAdminAction is the shared authorization core behind
// CanResetSystemDatabase and CanFlushMeshSyncData: the local provider is
// exempt, a remote caller must hold one of allowedRoles globally or in at
// least one organization, and anything unmeasured or malformed fails
// closed.
func canPerformAdminAction(user *models.User, provider models.Provider, allowedRoles map[string]bool) bool {
	if provider == nil {
		return false
	}
	local, valid := classifyProvider(provider)
	if !valid {
		return false
	}
	if local {
		return true
	}
	if user == nil {
		return false
	}
	if hasAdminRole(user.RoleNames, allowedRoles) {
		return true
	}
	if user.Organizations == nil || user.Organizations.OrganizationsWithRoles == nil {
		return false
	}
	for _, org := range *user.Organizations.OrganizationsWithRoles {
		if hasAdminRole(org.RoleNames, allowedRoles) {
			return true
		}
	}
	return false
}

// classifyProvider reports whether provider is the local provider and
// whether it is usable at all. A provider whose GetProviderType panics -
// for example a struct embedding a nil models.Provider interface, as test
// stubs do - is not valid, so authorization fails closed instead of
// crashing the request. Production providers are concrete local or remote
// implementations and never take the panic path. A typed-nil local
// provider is likewise invalid rather than exempt: there is no initialized
// single-user deployment behind it to own the action.
func classifyProvider(provider models.Provider) (local, valid bool) {
	if lp, ok := provider.(*models.DefaultLocalProvider); ok {
		return lp != nil, lp != nil
	}
	defer func() {
		if recover() != nil {
			local, valid = false, false
		}
	}()
	return provider.GetProviderType() == models.LocalProviderType, true
}

// hasAdminRole reports whether any of the given role names is in the
// allowed set. Role names are free-form values assigned by the provider,
// so compare them normalized: case, surrounding and repeated whitespace,
// and hyphen/underscore separators do not change which role a name denotes.
func hasAdminRole(roleNames []string, allowedRoles map[string]bool) bool {
	for _, roleName := range roleNames {
		if allowedRoles[normalizeRoleName(roleName)] {
			return true
		}
	}
	return false
}

func normalizeRoleName(roleName string) string {
	roleName = strings.NewReplacer("-", " ", "_", " ").Replace(roleName)
	return strings.Join(strings.Fields(strings.ToLower(roleName)), " ")
}

// ResetSystemDatabase resets the system database to its initial state.
func (h *Handler) ResetSystemDatabase(w http.ResponseWriter, r *http.Request, _ *models.Preference, user *models.User, provider models.Provider) {
	// Authorize before anything else: no archive write, table drop, or
	// reset-lock acquisition may happen for a caller who may not reset.
	if !CanResetSystemDatabase(user, provider) {
		writeMeshkitError(w, ErrResetForbidden(), http.StatusForbidden)
		return
	}

	mesherydbPath := models.UserDataFolder()
	archiveDir := path.Join(mesherydbPath, ".archive")
	if err := os.MkdirAll(archiveDir, 0700); err != nil {
		writeMeshkitError(w, ErrCreateDatabaseArchiveDir(err), http.StatusInternalServerError)
		return
	}
	if err := os.Chmod(archiveDir, 0700); err != nil {
		writeMeshkitError(w, ErrCreateDatabaseArchiveDir(err), http.StatusInternalServerError)
		return
	}
	src := path.Join(mesherydbPath, "mesherydb.sql")
	currentTime := time.Now().Format("20060102150407")
	newFileName := ".archive/mesherydb" + currentTime + ".sql"
	dst := path.Join(mesherydbPath, newFileName)

	fin, err := os.Open(src)
	if err != nil {
		writeMeshkitError(w, ErrOpenDatabaseFile(err), http.StatusInternalServerError)
		return
	}
	defer func() {
		if err := fin.Close(); err != nil {
			h.log.Error(err)
		}
	}()

	fout, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		writeMeshkitError(w, ErrCreateDatabaseArchiveFile(err), http.StatusInternalServerError)
		return
	}
	defer func() {
		if err := fout.Close(); err != nil {
			h.log.Error(err)
		}
	}()
	if err := fout.Chmod(0600); err != nil {
		writeMeshkitError(w, ErrCreateDatabaseArchiveFile(err), http.StatusInternalServerError)
		return
	}

	_, err = io.Copy(fout, fin)
	if err != nil {
		writeMeshkitError(w, ErrCopyDatabaseFile(err), http.StatusInternalServerError)
		return
	}

	dbHandler := provider.GetGenericPersister()
	if dbHandler == nil {
		writeMeshkitError(w, ErrObtainDatabaseHandler(), http.StatusInternalServerError)
		return
	} else {
		// Held for the whole workflow, including the seeding goroutine below.
		// dbHandler's own lock is released when this function returns, which
		// leaves the goroutine unprotected: a second reset could acquire it and
		// drop tables mid-seed. Released by whichever goroutine finishes the
		// work, not on handler return - hence the seedingStarted flag, which
		// makes sure every early return below still releases.
		if !models.TryAcquireResetLock() {
			writeMeshkitError(w, ErrResetInProgress(), http.StatusConflict)
			return
		}
		seedingStarted := false
		defer func() {
			if !seedingStarted {
				models.ReleaseResetLock()
			}
		}()

		dbHandler.Lock()
		defer dbHandler.Unlock()

		var providers map[string]models.Provider
		if h.config != nil {
			providers = h.config.Providers
		}
		localProvider := models.LocalProviderForReset(providers, provider)

		var krh *models.KeysRegistrationHelper
		err := localProvider.WithExtensionReset(func() error {
			tables, err := dbHandler.Migrator().GetTables()
			if err != nil {
				return ErrAccessDatabaseTables(err)
			}

			for _, table := range tables {
				// The GraphQL hard reset (resolver/meshsync.go) skips this table
				// deliberately; this path did not, so the same reset produced
				// different results depending on the entry point. Nothing re-seeds
				// events, so dropping it here is unrecoverable data loss.
				// Re-migrating it below is idempotent.
				if table == "events" {
					continue
				}
				if err := dbHandler.Migrator().DropTable(table); err != nil {
					return ErrDropDatabaseTable(err)
				}
			}

			// Re-migrate the full system-table set after dropping every table.
			// Sharing models.SystemDatabaseModels with boot and the GraphQL hard
			// reset is what keeps the reset from re-creating only a stale subset -
			// previously environments/environment_connection_mappings were never
			// recreated, so GetConnections (which LEFT JOINs
			// environment_connection_mappings) returned 500 until a restart.
			if err := models.AutoMigrateSystemTables(dbHandler); err != nil {
				code := mkerrors.GetCode(err)
				if code != models.ErrWorkspaceDesignMappingIndexCode && code != models.ErrWorkspaceEnvironmentMappingIndexCode {
					return ErrMigrateDatabaseTables(err)
				}
				// These optional lookup indexes must not prevent reset completion.
				h.log.Error(err)
			}

			rm, err := registry.NewRegistryManager(dbHandler)
			if err != nil {
				return ErrMigrateDatabaseTables(err)
			}
			h.registryManager = rm

			krh, err = models.NewKeysRegistrationHelper(dbHandler, h.log)
			if err != nil {
				return ErrMigrateDatabaseTables(err)
			}

			// Seeded synchronously, before the success response: organizations is
			// dropped and re-migrated above but was only ever seeded at boot, and
			// the UI skips its keys query without an org - resolving to no
			// permissions until a restart.
			if localProvider != nil {
				if err := localProvider.SeedDefaultOrganization(); err != nil {
					return err
				}
			}

			return nil
		})
		if err != nil {
			writeMeshkitError(w, err, http.StatusInternalServerError)
			return
		}

		seedingStarted = true
		go func() {
			defer models.ReleaseResetLock()
			models.RunSeedStage(h.log, "user keys", func() {
				krh.SeedKeys(viper.GetString("KEYS_PATH"))
			})
			models.RunSeedStage(h.log, "content", func() {
				if localProvider != nil {
					localProvider.SeedContent(h.log)
				}
			})
			models.RunSeedStage(h.log, "models", func() {
				models.SeedComponents(h.log, h.config, h.registryManager, dbHandler)
			})
		}()
		writeJSONMessage(w, system.SystemMessageResponse{Message: "Database reset successful"}, http.StatusOK)
	}
}
