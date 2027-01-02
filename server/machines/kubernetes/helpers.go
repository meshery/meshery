package kubernetes

import (
	"context"
	"fmt"
	"reflect"
	"sync"

	"github.com/meshery/schemas/models/core"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/helpers"
	"github.com/meshery/meshery/server/helpers/utils"
	"github.com/meshery/meshery/server/internal/sql"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/meshkit/utils/kubernetes"
	"github.com/spf13/viper"
)

// adapterTracker is initialized lazily on first access so that the ADAPTER_URLS
// env-var read happens AFTER main() has called viper.AutomaticEnv(). A package-
// level eager init would run at import time, before viper sees env vars, and
// silently produce an empty tracker for env-only configurations.
var (
	adapterTrackerOnce sync.Once
	adapterTrackerInst *helpers.AdaptersTracker
)

func getAdapterTracker() *helpers.AdaptersTracker {
	adapterTrackerOnce.Do(func() {
		adapterURLs := utils.SplitAndTrim(viper.GetString("ADAPTER_URLS"), ", \t\n\r")
		adapterTrackerInst = helpers.NewAdaptersTracker(adapterURLs)
	})
	return adapterTrackerInst
}

func GenerateClientSetAction(k8sContext *models.K8sContext, eventBuilder *events.EventBuilder, log logger.Handler) (*kubernetes.Client, error) {
	eventBuilder.ActedUpon(uuid.FromStringOrNil(k8sContext.ConnectionID))

	eventMetadata := map[string]interface{}{}

	handler, err := models.GenerateK8sClientSet(k8sContext, eventBuilder, eventMetadata, log)
	if handler == nil {
		return nil, err
	}

	return handler, nil
}

func GetMachineCtx(machinectx interface{}, eb *events.EventBuilder) (*MachineCtx, error) {
	machineCtx, ok := machinectx.(*MachineCtx)
	if !ok {
		err := machines.ErrAssertMachineCtx(fmt.Errorf("asserting of context %v failed", machinectx))
		if eb != nil {
			eb.WithSeverity(events.Error).WithMetadata(map[string]interface{}{
				"error": err,
			})
		}
		return nil, err
	}
	return machineCtx, nil
}

func AssignClientSetToContext(machinectx *MachineCtx, eventBuilder *events.EventBuilder) error {
	if machinectx.clientset != nil {
		return nil
	}

	k8sContext := machinectx.K8sContext
	eventBuilder.ActedUpon(uuid.FromStringOrNil(k8sContext.ConnectionID))

	handler, err := GenerateClientSetAction(&k8sContext, eventBuilder, machinectx.log)
	if err != nil {
		// perofmr event publishinh and err handling
		return err
	}
	machinectx.clientset = handler
	return nil
}

// clusterMoved reports whether a context refresh constitutes a cluster move.
// A move occurs when the Server URL changes or when the server ID changes to
// a different non-nil, non-uuid.Nil value. prev and next are the old and new
// contexts; known is the last non-nil server ID we applied (which may differ
// from prev.KubernetesServerID if prev was loaded without an ID).
func clusterMoved(prev, next models.K8sContext, known *core.Uuid) bool {
	if prev.Server != next.Server {
		return true
	}
	old := prev.KubernetesServerID
	if old == nil || *old == uuid.Nil {
		old = known
	}
	if old == nil || next.KubernetesServerID == nil {
		return false
	}
	if *old == uuid.Nil || *next.KubernetesServerID == uuid.Nil {
		return false
	}
	return *old != *next.KubernetesServerID
}

// RefreshK8sContext replaces the stored context when the newly loaded one
// carries different connection material (server or credentials) and rebuilds
// the clientset from it, so a credential update is picked up by the next
// Discovery instead of probing with the clientset built when the machine was
// created. It reports whether anything changed. When the clientset cannot be
// rebuilt the old context is kept and the error is returned, so a bad update
// never leaves the machine without a clientset.
//
// Building the clientset is local work (it assembles a kubeconfig and a
// client; the cluster is only contacted by the Discovery that follows), so
// this is safe to call while holding the machine lock. log is the caller's
// logger: the stored machine context's own log may be nil on machines built
// outside the normal init path, and a failed build logs through it.
func (m *MachineCtx) RefreshK8sContext(newCtx models.K8sContext, eventBuilder *events.EventBuilder, log logger.Handler) (bool, error) {
	cur := m.K8sContextSnapshot()
	if k8sContextCredentialsEqual(cur, newCtx) {
		if cur.KubernetesServerID != nil || newCtx.KubernetesServerID == nil {
			return false, nil
		}
		if m.beforeFastPathLock != nil {
			m.beforeFastPathLock()
		}
		m.probeCommitLock.Lock()
		m.setupLock.Lock()
		if !k8sContextCredentialsEqual(m.K8sContext, newCtx) {
			// credentials changed between snapshot and lock: fall through to full refresh
			m.setupLock.Unlock()
			m.probeCommitLock.Unlock()
			// Fall through to GenerateClientSetAction below
		} else if m.K8sContext.KubernetesServerID != nil {
			// already filled in
			m.setupLock.Unlock()
			m.probeCommitLock.Unlock()
			return false, nil
		} else {
			// Fast path: sync server ID only
			prev := m.K8sContext
			m.K8sContext.KubernetesServerID = newCtx.KubernetesServerID
			m.OperatorTracker.ReleaseOperatorClaimOnRefresh(prev, m.K8sContext)
			stopConnID := m.applyClusterMoveLocked(prev, m.K8sContext)
			if stopConnID != "" && m.MesheryCtrlsHelper != nil {
				// Clear previous cluster's controller handlers while holding setupLock
				// so neither status probes nor operator actions can target the old
				// cluster after K8sContext moves. RemoveCtxControllerHandler acquires
				// ctrlMu followed by the leaf ownershipMu (no I/O).
				m.MesheryCtrlsHelper.RemoveCtxControllerHandler(context.Background(), stopConnID)
			}
			m.setupLock.Unlock()
			if stopConnID != "" {
				m.stopMeshSyncHandler(stopConnID)
			}
			m.probeCommitLock.Unlock()
			return true, nil
		}
	}
	handler, err := GenerateClientSetAction(&newCtx, eventBuilder, log)
	if err != nil {
		return false, err
	}
	// The replacement runs under probeCommitLock -> setupLock so an in-flight
	// ProbeReachability cannot commit a stale status write after credentials
	// rotate, and ConnectAction's setup goroutine never observes a half-replaced
	// context.
	m.probeCommitLock.Lock()
	defer m.probeCommitLock.Unlock()

	m.setupLock.Lock()
	prev := m.K8sContext
	m.OperatorTracker.ReleaseOperatorClaimOnRefresh(prev, newCtx)
	stopConnID := m.applyClusterMoveLocked(prev, newCtx)
	if stopConnID != "" && m.MesheryCtrlsHelper != nil {
		m.MesheryCtrlsHelper.RemoveCtxControllerHandler(context.Background(), stopConnID)
	} else if !m.disconnected && prev.ID != "" && newCtx.ID != "" && prev.ID != newCtx.ID && m.MesheryCtrlsHelper != nil {
		// Preserve cleanup ownership while disconnected so a queued disconnect
		// holding prev.ID can still remove both handler sets and stop MeshSync.
		// If a reconnect supersedes the queued disconnect instead, its attach
		// replaces the controller handlers and retires the old MeshSync handler.
		m.MesheryCtrlsHelper.RebindContextID(prev.ID, newCtx.ID)
	}
	m.K8sContext = newCtx
	m.clientset = handler
	m.setupLock.Unlock()
	if stopConnID != "" {
		m.stopMeshSyncHandler(stopConnID)
	}
	return true, nil
}

// applyClusterMoveLocked seeds lastKnownServerID from prev if unset, checks
// if the context moved to a different cluster, and records any non-nil,
// non-uuid.Nil server ID from next. Returns the connection ID of the handler
// to stop if a cluster move occurred, or empty string if no stop is needed.
// Callers must hold setupLock and must call stopMeshSyncHandler with the
// returned ID after releasing the lock. When stopConnID is non-empty and
// MesheryCtrlsHelper is non-nil, callers also clear stale controller handlers
// via RemoveCtxControllerHandler while holding setupLock (memory-only, no I/O).
func (m *MachineCtx) applyClusterMoveLocked(prev, next models.K8sContext) string {
	if m.lastKnownServerID == nil && prev.KubernetesServerID != nil && *prev.KubernetesServerID != uuid.Nil {
		m.lastKnownServerID = prev.KubernetesServerID
	}
	var stopConnID string
	if clusterMoved(prev, next, m.lastKnownServerID) {
		stopConnID = prev.ID
		if m.K8sCompRegHelper != nil {
			m.K8sCompRegHelper.RemoveContext(prev.ID)
		}
		if m.probeSetupStatus != connections.NOTFOUND {
			m.probeSetupStatus = connections.DISCOVERED
		}
	}
	if next.KubernetesServerID != nil && *next.KubernetesServerID != uuid.Nil {
		m.lastKnownServerID = next.KubernetesServerID
	}
	return stopConnID
}

// stopMeshSyncHandler stops the MeshSync data handler, using the test hook if set.
func (m *MachineCtx) stopMeshSyncHandler(connectionID string) {
	if m.stopMeshSyncFn != nil {
		m.stopMeshSyncFn(context.Background(), connectionID)
	} else if m.MesheryCtrlsHelper != nil {
		m.MesheryCtrlsHelper.RemoveMeshSyncDataHandler(context.Background(), connectionID)
	}
}

// k8sContextCredentialsEqual reports whether two contexts carry the same
// connection material: the API server and the auth/cluster maps. Other fields
// (name, ids, server id, version) do not affect how the clientset talks to
// the cluster, so a Discovery enrichment that sets them must not trigger a
// rebuild.
func k8sContextCredentialsEqual(a, b models.K8sContext) bool {
	return a.Server == b.Server &&
		sqlMapEqual(a.Auth, b.Auth) &&
		sqlMapEqual(a.Cluster, b.Cluster)
}

// sqlMapEqual compares two sql.Map values, treating a nil map and an empty
// map as equal: a context loaded from JSON has nil maps where one built in
// code has empty ones, and that difference must not trigger a rebuild.
func sqlMapEqual(a, b sql.Map) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		other, ok := b[k]
		if !ok || !reflect.DeepEqual(v, other) {
			return false
		}
	}
	return true
}

func AssignControllerHandlers(machinectx *MachineCtx, systemID *core.Uuid, provider models.Provider) {
	machinectx.MesheryCtrlsHelper = models.NewMesheryControllersHelper(
		machinectx.log,
		models.NewOperatorDeploymentConfig(getAdapterTracker()),
		models.GetDBInstance(),
		machinectx.EventBroadcaster,
		provider,
		systemID,
	)
}
