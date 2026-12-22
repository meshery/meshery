package resolver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/handlers"
	"github.com/meshery/meshery/server/internal/graphql/model"
	mhelpers "github.com/meshery/meshery/server/machines/helpers"
	"github.com/meshery/meshery/server/models"
	mkerrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	"github.com/spf13/viper"
)

// Global singleton instance of k8s connection tracker to map Each K8sContext to a unique Broker URL
var connectionTrackerSingleton = model.NewK8sConnctionTracker()
var (
	MeshSyncSubscriptionError = model.Error{
		Description: "Failed to get MeshSync data",
		Code:        ErrResolverMeshsyncSubscriptionCode,
	}
	MeshSyncMesheryClientMissingError = model.Error{
		Code:        ErrResolverMeshsyncSubscriptionCode,
		Description: "Cannot find Meshery Client",
	}
)

// resyncCluster triggers cluster resynchronization or resets MeshSync/database state based on the requested actions.
// It verifies that actions, providers, and cluster context information are non-nil before executing destructive or resync operations.
func (r *Resolver) resyncCluster(ctx context.Context, provider models.Provider, actions *model.ReSyncActions, k8scontextID string) (model.Status, error) {
	if actions == nil {
		if r.Log != nil {
			r.Log.Error(ErrInvalidRequest)
		}
		return model.StatusUnknown, ErrInvalidRequest
	}

	if provider == nil {
		if r.Log != nil {
			r.Log.Error(ErrInvalidRequest)
		}
		return model.StatusUnknown, ErrInvalidRequest
	}

	// Authorize destructive actions before anything else: no archive write,
	// persister access, reset-lock acquisition, or cluster lookup may happen
	// for a caller who may not perform them. Authentication alone is not
	// enough - the hard reset drops every system table except events and
	// re-seeds, and the flush deletes a cluster's recorded MeshSync
	// resources - so both require an administrative role, exactly as the
	// REST database reset does. The authenticated user is in the context
	// (SessionInjectorMiddleware); a missing user fails closed. ReSync alone
	// only triggers discovery and stays ungated.
	if actions.ClearDb == "true" {
		var user *models.User
		if ctx != nil {
			user, _ = ctx.Value(models.UserCtxKey).(*models.User)
		}
		if actions.HardReset == "true" {
			if !handlers.CanResetSystemDatabase(user, provider) {
				return model.StatusUnknown, handlers.ErrResetForbidden()
			}
		} else if !handlers.CanFlushMeshSyncData(user, provider) {
			return model.StatusUnknown, handlers.ErrFlushMeshSyncForbidden()
		}
	}

	if actions.ClearDb == "true" {
		// Copies mesherydb.sql from models.UserDataFolder() into a unique archive,
		// then drops all DB tables (except events) and re-migrates system tables.
		if actions.HardReset == "true" {
			// Held for the whole workflow, including the archive copy and the
			// seeding goroutine below, and shared with the REST reset path so the
			// two cannot overlap. Acquired before the archive copy so a refused
			// concurrent reset cannot truncate the only pre-reset archive.
			// dbHandler's own lock is released when this function returns, which
			// leaves the goroutine unprotected: a second reset could acquire it
			// and drop tables mid-seed. seedingStarted makes sure every early
			// return below still releases.
			if !models.TryAcquireResetLock() {
				return "", handlers.ErrResetInProgress()
			}
			seedingStarted := false
			defer func() {
				if !seedingStarted {
					models.ReleaseResetLock()
				}
			}()

			mesherydbPath := models.UserDataFolder()
			archiveDir := path.Join(mesherydbPath, ".archive")
			if err := os.MkdirAll(archiveDir, 0700); err != nil {
				return "", err
			}
			if err := os.Chmod(archiveDir, 0700); err != nil {
				return "", err
			}

			src := path.Join(mesherydbPath, "mesherydb.sql")
			fin, err := os.Open(src)
			if err != nil {
				return "", err
			}

			fout, err := os.CreateTemp(archiveDir, "mesherydb-*.sql")
			if err != nil {
				if closeErr := fin.Close(); closeErr != nil {
					return "", errors.Join(err, closeErr)
				}
				return "", err
			}
			archiveComplete := false
			defer func() {
				if !archiveComplete {
					_ = os.Remove(fout.Name())
				}
			}()
			if err := fout.Chmod(0600); err != nil {
				if closeErr := errors.Join(fin.Close(), fout.Close()); closeErr != nil {
					return "", errors.Join(err, closeErr)
				}
				return "", err
			}

			_, err = io.Copy(fout, fin)
			if err != nil {
				if closeErr := errors.Join(fin.Close(), fout.Close()); closeErr != nil {
					return "", errors.Join(err, closeErr)
				}
				return "", err
			}
			if err := fin.Close(); err != nil {
				if closeErr := fout.Close(); closeErr != nil {
					return "", errors.Join(err, closeErr)
				}
				return "", err
			}
			if err := fout.Close(); err != nil {
				return "", err
			}
			archiveComplete = true

			dbHandler := provider.GetGenericPersister()
			if dbHandler == nil {
				return "", model.ErrEmptyHandler
			}

			dbHandler.Lock()
			defer dbHandler.Unlock()

			var providers map[string]models.Provider
			if r.Config != nil {
				providers = r.Config.Providers
			}
			localProvider := models.LocalProviderForReset(providers, provider)

			var krh *models.KeysRegistrationHelper
			var rm *registry.RegistryManager
			var indexErr error
			if err := localProvider.WithExtensionReset(func() error {
				if r.Log != nil {
					r.Log.Info("Dropping Meshery Database")
				}
				tables, err := dbHandler.Migrator().GetTables()
				if err != nil {
					if r.Log != nil {
						r.Log.Error(ErrGormDatabase(err))
					}
					return err
				}

				for _, table := range tables {
					if table == "events" {
						continue
					}
					if err := dbHandler.Migrator().DropTable(table); err != nil {
						if r.Log != nil {
							r.Log.Error(ErrGormDatabase(err))
						}
						return err
					}
				}

				if r.Log != nil {
					r.Log.Info("Migrating Meshery Database")
				}
				// The events table is intentionally left in place above; re-migrating
				// it here is idempotent. Share models.SystemDatabaseModels with boot
				// and the database reset handler so the hard reset can never
				// re-create only a stale subset of tables.
				err = models.AutoMigrateSystemTables(dbHandler)
				if err != nil {
					if mkerrors.GetCode(err) != models.ErrWorkspaceDesignMappingIndexCode {
						if r.Log != nil {
							r.Log.Error(err)
						}
						return err
					}
					// Required migrations succeeded; restore system state even if this optional index failed.
					indexErr = err
				}

				krh, err = models.NewKeysRegistrationHelper(dbHandler, r.Log)
				if err != nil {
					return err
				}

				rm, err = registry.NewRegistryManager(dbHandler)
				if err != nil {
					return err
				}

				if localProvider != nil {
					if err := localProvider.SeedDefaultOrganization(); err != nil {
						if r.Log != nil {
							r.Log.Error(err)
						}
						return err
					}
				}
				return nil
			}); err != nil {
				return "", err
			}

			seedingStarted = true
			go func() {
				defer models.ReleaseResetLock()
				models.RunSeedStage(r.Log, "user keys", func() {
					krh.SeedKeys(viper.GetString("KEYS_PATH"))
				})
				models.RunSeedStage(r.Log, "content", func() {
					if localProvider != nil {
						localProvider.SeedContent(r.Log)
					}
				})
				models.RunSeedStage(r.Log, "models", func() {
					models.SeedComponents(r.Log, r.Config, rm, dbHandler)
				})
			}()
			if indexErr != nil {
				return "", fmt.Errorf("%s: %w", models.ErrWorkspaceDesignMappingIndexCode, indexErr)
			}
			if r.Log != nil {
				r.Log.Info("Hard reset complete.")
			}
		} else { //Delete meshsync objects coming from a particular cluster
			k8sctxs, ok := ctx.Value(models.AllKubeClusterKey).([]*models.K8sContext)
			if !ok || len(k8sctxs) == 0 {
				if r.Log != nil {
					r.Log.Error(ErrEmptyCurrentK8sContext)
				}
				return "", ErrEmptyCurrentK8sContext
			}
			var sid, ctxName, ctxServer string
			for _, k8ctx := range k8sctxs {
				if k8ctx == nil {
					continue
				}
				if k8ctx.ID == k8scontextID && k8ctx.KubernetesServerID != nil {
					sid = k8ctx.KubernetesServerID.String()
					ctxName = k8ctx.Name
					ctxServer = k8ctx.Server
					break
				}
			}
			if sid == "" {
				if r.Log != nil {
					r.Log.Error(ErrEmptyCurrentK8sContext)
				}
				return "", ErrEmptyCurrentK8sContext
			}
			if provider == nil || provider.GetGenericPersister() == nil {
				return "", models.ErrEmptyMeshSyncHandler()
			}

			// Shared with models.FlushMeshSyncData so both cluster-delete paths remove
			// the parent resources and all of their child rows using model-derived
			// table names rather than duplicated, easily-stale raw SQL.
			if err := models.FlushMeshSyncResourcesForCluster(provider.GetGenericPersister(), sid); err != nil {
				flushErr := models.ErrFlushMeshSyncData(err, ctxName, ctxServer)
				if r.Log != nil {
					r.Log.Error(flushErr)
				}
				return "", flushErr
			}
		}
	}

	if actions.ReSync == "true" {
		if actions.HardReset == "true" {
			if r.Log != nil {
				r.Log.Info("Skipping resync after hard reset due to missing Kubernetes context")
			}
			return model.StatusProcessing, nil
		}
		handler, ok := ctx.Value(models.HandlerKey).(*handlers.Handler)
		if !ok {
			return "", ErrResyncCluster(
				fmt.Errorf("resyncCluster: resync: not able to take handler from context"),
			)
		}

		instanceTracker := handler.ConnectionToStateMachineInstanceTracker
		if instanceTracker == nil {
			return "", ErrResyncCluster(
				fmt.Errorf("resyncCluster: resync: instance tracker is nil in handler instance"),
			)
		}

		k8sCtxs, ok := ctx.Value(models.AllKubeClusterKey).([]*models.K8sContext)
		if !ok || len(k8sCtxs) == 0 {
			return "", ErrResyncCluster(
				fmt.Errorf("resyncCluster: resync: %w", ErrEmptyCurrentK8sContext),
			)
		}

		var k8sCtx *models.K8sContext
		for _, v := range k8sCtxs {
			if v != nil && v.ID == k8scontextID {
				k8sCtx = v
				break
			}
		}

		if k8sCtx == nil {
			return "", ErrResyncCluster(
				fmt.Errorf(
					"resyncCluster: resync: no k8s context found in golang context for k8scontextID %s",
					k8scontextID,
				),
			)
		}

		if k8sCtx.ConnectionID == "" {
			return "", ErrResyncCluster(
				fmt.Errorf(
					"resyncCluster: resync: k8sCtx.ConnectionID is empty for k8scontextID %s",
					k8scontextID,
				),
			)
		}
		connectionID := k8sCtx.ConnectionID

		machine, ok := instanceTracker.Get(uuid.FromStringOrNil(connectionID))
		if !ok || machine == nil {
			return "", ErrResyncCluster(
				fmt.Errorf(
					"resyncCluster: resync: instance tracker does not contain machine for k8scontextID %s and connectionID %s",
					k8scontextID,
					connectionID,
				),
			)
		}

		if err := mhelpers.ResyncResources(ctx, machine); err != nil {
			return "", ErrResyncCluster(
				errors.Join(
					fmt.Errorf(
						"resyncCluster: resync: error resyncing resources for k8scontextID %s and connectionID %s",
						k8scontextID,
						connectionID,
					),
					err,
				),
			)
		}
	}
	return model.StatusProcessing, nil
}
