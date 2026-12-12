// Package handlers :  collection of handlers (aka "HTTP middleware")
package handlers

import (
	"context"
	"sync"
	"time"

	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	gopolicies "github.com/meshery/meshery/server/policies"
	"github.com/meshery/meshkit/broker"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/meshmodel/core/policies"
	meshmodel "github.com/meshery/meshkit/models/meshmodel/registry"
	"github.com/meshery/meshkit/utils/events"
	mesherykube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/meshery/schemas/models/core"
	controllersconfig "github.com/meshery/schemas/models/v1alpha1/controllers_config"
	"github.com/spf13/viper"
)

// Handler type is the bucket for configs and http handlers
type Handler struct {
	config          *models.HandlerConfig
	MeshsyncChannel chan struct{}
	log             logger.Handler
	// to be removed
	brokerConn                              broker.Handler
	K8sCompRegHelper                        *models.ComponentsRegistrationHelper
	MesheryCtrlsHelper                      *models.MesheryControllersHelper
	Provider                                string // When set, all endpoints consider tokens / identities / capabilities valid from the single, designated provider.
	SystemID                                *core.Uuid
	dbHandler                               *database.Handler
	registryManager                         *meshmodel.RegistryManager
	registryManagerMu                       sync.RWMutex
	EventsBuffer                            *events.EventStreamer
	Rego                                    *policies.Rego
	GoEngine                                *gopolicies.GoEngine
	ConnectionToStateMachineInstanceTracker *machines.ConnectionToStateMachineInstanceTracker
	MeshsyncDefaultDeploymentMode           connections.MeshsyncDeploymentMode
	applyControllersConfigToCluster         func(context.Context, logger.Handler, *mesherykube.Client, *controllersconfig.MesheryControllersConfig) (*models.ControllersConfigApplyResult, error)
	// notFoundProbeThrottle gates background Discovery probes of NOTFOUND
	// Kubernetes connections; see notFoundProbeThrottle in middlewares.go.
	notFoundProbeThrottle  *notFoundProbeThrottle
	evalTracker            *evaluationTracker
	adapterOperations      *adapterOperationOwners
	adapterPreferenceLocks adapterPreferenceLockSet
	// policyEvalTimeoutWarnOnce limits the invalid POLICY_EVAL_TIMEOUT
	// warning to one per Handler; see policyEvalTimeout.
	policyEvalTimeoutWarnOnce sync.Once
}

// NewHandlerInstance returns a Handler instance
func NewHandlerInstance(
	handlerConfig *models.HandlerConfig,
	meshSyncCh chan struct{},
	logger logger.Handler,
	brokerConn broker.Handler,
	compRegHelper *models.ComponentsRegistrationHelper,
	mctrlHelper *models.MesheryControllersHelper,
	dbHandler *database.Handler,
	eb *events.EventStreamer,
	regManager *meshmodel.RegistryManager,
	provider string,
	rego *policies.Rego,
	connToInstanceTracker *machines.ConnectionToStateMachineInstanceTracker,
	meshsyncDefaultDeploymentMode connections.MeshsyncDeploymentMode,
) models.HandlerInterface {

	h := &Handler{
		config:                                  handlerConfig,
		MeshsyncChannel:                         meshSyncCh,
		log:                                     logger,
		brokerConn:                              brokerConn,
		K8sCompRegHelper:                        compRegHelper,
		MesheryCtrlsHelper:                      mctrlHelper,
		dbHandler:                               dbHandler,
		EventsBuffer:                            eb,
		registryManager:                         regManager,
		Provider:                                provider,
		Rego:                                    rego,
		GoEngine:                                gopolicies.NewGoEngine(logger),
		adapterOperations:                       newAdapterOperationOwners(),
		SystemID:                                viper.Get("INSTANCE_ID").(*core.Uuid),
		ConnectionToStateMachineInstanceTracker: connToInstanceTracker,
		MeshsyncDefaultDeploymentMode:           meshsyncDefaultDeploymentMode,
		notFoundProbeThrottle:                   newNotFoundProbeThrottle(time.Now, notFoundProbeInterval),
		evalTracker:                             newEvaluationTracker(),
	}

	return h
}

// GetRegistryManager returns the handler's current RegistryManager safely for concurrent readers.
func (h *Handler) GetRegistryManager() *meshmodel.RegistryManager {
	h.registryManagerMu.RLock()
	defer h.registryManagerMu.RUnlock()
	return h.registryManager
}

// SetRegistryManager updates the handler's RegistryManager safely while concurrent readers are active.
func (h *Handler) SetRegistryManager(rm *meshmodel.RegistryManager) {
	h.registryManagerMu.Lock()
	defer h.registryManagerMu.Unlock()
	h.registryManager = rm
}
