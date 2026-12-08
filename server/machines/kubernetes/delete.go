package kubernetes

import (
	"context"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/schemas/models/core"
	"github.com/sirupsen/logrus"
	"github.com/spf13/viper"
)

type DeleteAction struct{}

func (da *DeleteAction) ExecuteOnEntry(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}

// Execute releases the connection's claim on the cluster's Meshery Operator (leaving it
// installed), removes controller handlers, and flushes MeshSync cluster data.
func (da *DeleteAction) Execute(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	logLevel := viper.GetInt("LOG_LEVEL")
	if viper.GetBool("DEBUG") {
		logLevel = int(logrus.DebugLevel)
	}
	// Initialize Logger instance
	log, err := logger.New("meshery", logger.Options{
		Format:   logger.SyslogLogFormat,
		LogLevel: logLevel,
	})
	if err != nil {
		return machines.NoOp, nil, models.ErrInitLogger(err)
	}
	userUUID, systemID := machines.ResolveUserAndSystemID(ctx)
	provider, _ := ctx.Value(models.ProviderCtxKey).(models.Provider)

	eventBuilder := events.NewEvent().ActedUpon(userUUID).WithCategory("connection").WithAction("update").FromSystem(systemID).FromOwner(userUUID).WithDescription("Failed to interact with the connection.")

	machinectx, err := GetMachineCtx(machineCtx, eventBuilder)
	if err != nil {
		eventBuilder.WithMetadata(map[string]interface{}{"error": err})
		return machines.NoOp, eventBuilder.Build(), err
	}

	machinectx.SetDisconnected(true)

	k8sCtx := machinectx.K8sContextSnapshot()

	// If no active user was found in context (e.g. background deletion), resolve the owner
	// from the persisted context so event attribution and MeshSync cleanup remain accurate.
	if userUUID == core.Uuid(uuid.Nil) {
		if k8sCtx.Owner != nil && *k8sCtx.Owner != core.Uuid(uuid.Nil) {
			userUUID = *k8sCtx.Owner
		} else if k8sCtx.CreatedBy != nil && *k8sCtx.CreatedBy != core.Uuid(uuid.Nil) {
			userUUID = *k8sCtx.CreatedBy
		}
	}

	contextID := k8sCtx.ID
	if machinectx.K8sCompRegHelper != nil {
		machinectx.K8sCompRegHelper.RemoveContext(contextID)
	}

	detachBaseCtx := context.WithoutCancel(ctx)
	machinectx.AddDeleteCleanup()
	go func() {
		defer machinectx.DoneDeleteCleanup()
		am := machinectx.GetActionMutex()
		am.Lock()
		defer am.Unlock()
		if done, ok := data.(chan struct{}); ok && done != nil {
			defer close(done)
		}

		if !machinectx.IsDisconnected() {
			if machinectx.log != nil {
				machinectx.log.Info("Delete side-effects aborted due to superseding reconnect")
			}
			return
		}

		detachCtx, cancelDetach := context.WithTimeout(detachBaseCtx, 30*time.Second)
		defer cancelDetach()
		machinectx.detachFromCluster(detachCtx, k8sCtx)

		flushCtx, cancelFlush := context.WithTimeout(detachBaseCtx, 30*time.Second)
		defer cancelFlush()
		models.FlushMeshSyncData(flushCtx, k8sCtx, provider, machinectx.EventBroadcaster, userUUID.String(), &systemID, log)
	}()
	return machines.NoOp, nil, nil
}

func (da *DeleteAction) ExecuteOnExit(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}
