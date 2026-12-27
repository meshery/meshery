package helpers

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"net/http"
	neturl "net/url"
	"slices"
	"strings"
	"sync"

	"github.com/meshery/schemas/models/core"

	"github.com/gofrs/uuid"
	helpers "github.com/meshery/meshery/server/helpers/utils"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/meshkit/models/meshmodel/entity"
	regv1beta1 "github.com/meshery/meshkit/models/meshmodel/registry/v1beta1"
	"github.com/meshery/meshkit/utils"
	"github.com/meshery/schemas/models/v1beta3/component"

	meshsyncmodel "github.com/meshery/meshsync/pkg/model"
	"github.com/spf13/viper"
)

const defaultAutoRegWorkers = 4

var (
	once                      sync.Once
	autoRegistrationSingleton *AutoRegistrationHelper
)

type AutoRegistrationHelper struct {
	dbHandler         *database.Handler
	log               logger.Handler
	smInstanceTracker *machines.ConnectionToStateMachineInstanceTracker
	eventBroadcast    *models.Broadcast

	regChan     <-chan models.MeshSyncRegistrationData
	workerCount int

	connDefMu    sync.RWMutex
	connDefCache map[string][]component.ComponentDefinition
	fetchDefs    func(connType string) []component.ComponentDefinition

	startOnce   sync.Once
	lifecycleMu sync.Mutex
	doneCh      chan struct{}
	stopCtx     context.Context
	stopCancel  context.CancelFunc
}

func (arh *AutoRegistrationHelper) initLifecycleLocked() (chan struct{}, context.Context, context.CancelFunc) {
	if arh.doneCh == nil {
		arh.doneCh = make(chan struct{})
	}
	if arh.stopCtx == nil {
		arh.stopCtx, arh.stopCancel = context.WithCancel(context.Background())
	}
	return arh.doneCh, arh.stopCtx, arh.stopCancel
}

func (arh *AutoRegistrationHelper) stopContext() context.Context {
	arh.lifecycleMu.Lock()
	stopCtx := arh.stopCtx
	arh.lifecycleMu.Unlock()
	if stopCtx == nil {
		return context.Background()
	}
	return stopCtx
}

func (arh *AutoRegistrationHelper) isStopping() bool {
	arh.lifecycleMu.Lock()
	stopCtx := arh.stopCtx
	arh.lifecycleMu.Unlock()
	return stopCtx != nil && stopCtx.Err() != nil
}

// NewAutoRegistrationHelper constructs an isolated AutoRegistrationHelper instance.
func NewAutoRegistrationHelper(dbHandler *database.Handler, log logger.Handler, smInstanceTracker *machines.ConnectionToStateMachineInstanceTracker, eventBroadcast *models.Broadcast) *AutoRegistrationHelper {
	return &AutoRegistrationHelper{
		smInstanceTracker: smInstanceTracker,
		log:               log,
		dbHandler:         dbHandler,
		eventBroadcast:    eventBroadcast,
		connDefCache:      make(map[string][]component.ComponentDefinition),
	}
}

func InitRegistrationHelperSingleton(dbHandler *database.Handler, log logger.Handler, smInstanceTracker *machines.ConnectionToStateMachineInstanceTracker, eventBroadcast *models.Broadcast) {
	once.Do(func() {
		autoRegistrationSingleton = NewAutoRegistrationHelper(dbHandler, log, smInstanceTracker, eventBroadcast)
		autoRegistrationSingleton.Start()
	})
}

// Start launches the bounded worker pool if it is not already running.
func (arh *AutoRegistrationHelper) Start() {
	if arh == nil {
		return
	}
	arh.startOnce.Do(func() {
		arh.lifecycleMu.Lock()
		arh.initLifecycleLocked()
		arh.lifecycleMu.Unlock()
		go arh.processRegistration()
	})
}

// Stop waits for processRegistration and all bounded workers to drain after the
// registration queue is closed, or cancels in-flight work and returns ctx.Err()
// if ctx expires first.
// Calling Stop on a nil or unstarted helper is a no-op and returns nil.
func (arh *AutoRegistrationHelper) Stop(ctx context.Context) error {
	if arh == nil {
		return nil
	}
	arh.lifecycleMu.Lock()
	doneCh := arh.doneCh
	arh.lifecycleMu.Unlock()
	if doneCh == nil {
		return nil
	}
	select {
	case <-doneCh:
		return nil
	default:
	}
	select {
	case <-doneCh:
		return nil
	case <-ctx.Done():
		select {
		case <-doneCh:
			return nil
		default:
		}
		arh.lifecycleMu.Lock()
		if arh.stopCancel != nil {
			arh.stopCancel()
		}
		arh.lifecycleMu.Unlock()
		return ctx.Err()
	}
}

func GetAutoRegistrationSingleton() *AutoRegistrationHelper {
	return autoRegistrationSingleton
}

// processRegistration listens for incoming registration data from MeshSyncRegistrationQueue
// using a bounded worker pool and initiates automatic connection registration for
// connection-feasible Kubernetes resources.
func (arh *AutoRegistrationHelper) processRegistration() {
	if arh == nil {
		return
	}

	arh.lifecycleMu.Lock()
	doneCh, stopCtx, stopCancel := arh.initLifecycleLocked()
	arh.lifecycleMu.Unlock()
	defer func() {
		stopCancel()
		close(doneCh)
	}()

	if stopCtx.Err() != nil {
		return
	}

	var sysID *core.Uuid
	if id, ok := viper.Get("INSTANCE_ID").(*core.Uuid); ok && id != nil {
		sysID = id
	} else if idStr := viper.GetString("INSTANCE_ID"); idStr != "" {
		if parsed, err := uuid.FromString(idStr); err == nil {
			u := core.Uuid(parsed)
			sysID = &u
		}
	}
	if sysID == nil {
		defaultID := core.Uuid(uuid.Nil)
		sysID = &defaultID
		if arh.log != nil {
			arh.log.Warnf("INSTANCE_ID is missing or not a valid UUID; auto-registration will use the nil system ID")
		}
	}

	regChan := arh.regChan
	if regChan == nil {
		regChan = models.GetMeshSyncRegistrationQueue().RegChan
	}
	if regChan == nil {
		return
	}

	workers := arh.workerCount
	if workers <= 0 {
		workers = defaultAutoRegWorkers
	}

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				if stopCtx.Err() != nil {
					return
				}
				select {
				case <-stopCtx.Done():
					return
				case data, ok := <-regChan:
					if !ok || stopCtx.Err() != nil {
						return
					}
					arh.handleRegistrationSafely(sysID, data)
				}
			}
		}()
	}
	wg.Wait()
}

func (arh *AutoRegistrationHelper) handleRegistrationSafely(sysID *core.Uuid, data models.MeshSyncRegistrationData) {
	helpers.Guard("auto-registration", arh.log, func() {
		arh.handleRegistration(sysID, data)
	})
}

func (arh *AutoRegistrationHelper) handleRegistration(sysID *core.Uuid, data models.MeshSyncRegistrationData) {
	userID := data.MeshsyncDataHandler.UserID
	compMetadata := data.Obj.ComponentMetadata
	compCapabilites, ok := compMetadata["capabilities"].(map[string]interface{})
	if !ok {
		return
	}

	// MeshSync annotates the object for which connection can be created.
	isConnectionFeasible, ok := compCapabilites["connection"].(bool)
	if !ok || !isConnectionFeasible {
		return
	}

	if arh.isStopping() {
		return
	}
	connType := getTypeOfConnection(&data.Obj)
	if connType == "" {
		return
	}

	connectionDefs := arh.getConnectionDefinitions(connType)
	connectionName := helpers.FormatToTitleCase(connType)
	baseCtx := arh.stopContext()
	for _, connectionDef := range connectionDefs {
		if arh.isStopping() {
			return
		}
		urls, err := utils.Cast[[]interface{}](compCapabilites["urls"])
		if err != nil {
			return
		}

		ctx := machines.WithAutoRegistration(context.WithValue(baseCtx, models.UserCtxKey, &models.User{ID: userID}))
		ctx = context.WithValue(ctx, models.SystemIDKey, sysID)
		ctx = context.WithValue(ctx, models.TokenCtxKey, data.MeshsyncDataHandler.Token)

		for _, url := range urls {
			if arh.isStopping() {
				return
			}
			connMetadata := map[string]interface{}{
				"name": data.Obj.KubernetesResourceMeta.Name,
				"url":  url,
			}

			connectionPayload, id := getConnectionPayload(connType, data.Obj.KubernetesResourceMeta.Name, data.Obj.ID, url, userID, &connectionDef, connMetadata)
			stored, err := storedConnection(data.MeshsyncDataHandler.Provider, data.MeshsyncDataHandler.Token, id)
			if err != nil {
				if arh.log != nil {
					arh.log.Error(ErrAutoRegister(err, connType))
				}
				continue
			}
			var secret map[string]interface{}
			if stored != nil {
				// Discovery must not undo what the user set, and has no
				// reason to read the credential of a connection it skips.
				if discoveryLeavesAlone(stored) {
					continue
				}
				secret, err = machines.LinkedSecret(data.MeshsyncDataHandler.Provider, data.MeshsyncDataHandler.Token, stored)
				if err != nil {
					if arh.log != nil {
						arh.log.Error(ErrAutoRegister(err, connType))
					}
					continue
				}
				keepStoredMetadata(stored, &connectionPayload)
				url = connectionPayload.MetaData["url"]
			}

			// The cluster is managed outside Meshery, so a service Meshery
			// cannot reach is not an error to report: nothing is stored,
			// changed or published for it. Discovery tries it again.
			if err := checkReachable(ctx, connType, connectionPayload.MetaData, secret); err != nil {
				if arh.log != nil {
					arh.log.Infof("not registering discovered %s connection at %s: its health check failed", connType, urlOrigin(url))
				}
				continue
			}
			if arh.isStopping() {
				return
			}
			// Connecting must not repeat the check: a failure there would
			// leave the connection registered and report an error.
			connectionPayload.SkipCredentialVerification = true

			machineInst, err := InitializeMachineWithContext(connectionPayload, ctx, id, data.MeshsyncDataHandler.UserID, arh.smInstanceTracker, arh.log, data.MeshsyncDataHandler.Provider, machines.DISCOVERED, connType, nil)
			if err != nil {
				if arh.log != nil {
					arh.log.Error(ErrAutoRegister(err, connType))
				}
				continue
			}

			_, err = machineInst.SendEvent(ctx, machines.Register, connectionPayload)
			if errors.Is(err, machines.ErrAutoRegistrationSkipped) {
				// Deleted (or otherwise unmanaged) before the write-back:
				// do not proceed to Connect or any success effect.
				continue
			}
			if err != nil && !IsConnectionUpdateErr(err) {
				continue
			}
			if arh.isStopping() {
				return
			}
			event, err := machineInst.SendEvent(ctx, machines.Connect, connectionPayload)
			if errors.Is(err, machines.ErrAutoRegistrationSkipped) {
				// Skipped, not registered: keep the MeshSync resource and
				// do not publish an "Auto Registered" success event.
				continue
			}
			if err != nil {
				if arh.isStopping() {
					return
				}
				if event != nil {
					event.Description = fmt.Sprintf("Failed to auto register \"%s\" connection at %s", connectionName, urlOrigin(url))
					// Do not publish the event if auto registration fails.
					if data.MeshsyncDataHandler.Provider != nil {
						_, _ = data.MeshsyncDataHandler.Provider.PersistSystemEvent(*event)
					}
				}
				continue
			}

			// Delete the meshsync resource which has been upgraded to Connection.
			if arh.dbHandler != nil {
				_ = arh.dbHandler.Model(&meshsyncmodel.KubernetesResource{}).Delete(&meshsyncmodel.KubernetesResource{ID: data.Obj.ID})
			}

			event = events.NewEvent().WithCategory("connection").WithAction("register").FromOwner(data.MeshsyncDataHandler.UserID).ActedUpon(data.MeshsyncDataHandler.ConnectionID).WithDescription(fmt.Sprintf("Auto Registered connection of type \"%s\" at %s", connectionName, urlOrigin(url))).Build()

			var persister models.SystemEventPersister
			if data.MeshsyncDataHandler.Provider != nil {
				persister = data.MeshsyncDataHandler.Provider
			}
			_ = models.PersistAndPublishSystemEvent(persister, arh.eventBroadcast, data.MeshsyncDataHandler.UserID, event)
			if arh.isStopping() {
				return
			}
		}
	}
}

// storedConnection returns the stored connection with the given id, deleted
// ones included, or nil when no such connection is stored. Any other read failure is returned:
// registering without knowing what is stored could overwrite the user's
// changes.
func storedConnection(provider models.Provider, token string, id core.Uuid) (*connections.Connection, error) {
	if provider == nil {
		return nil, nil
	}
	// Discovery must see a deleted connection to leave it deleted, while
	// GetConnectionByID treats one as not found.
	var stored *connections.Connection
	var status int
	var err error
	if p, ok := provider.(interface {
		GetConnectionByIDIncludingDeleted(string, core.Uuid) (*connections.Connection, int, error)
	}); ok {
		stored, status, err = p.GetConnectionByIDIncludingDeleted(token, id)
	} else {
		stored, status, err = provider.GetConnectionByID(token, id)
	}
	if err != nil {
		if status == http.StatusNotFound {
			return nil, nil
		}
		return nil, err
	}
	return stored, nil
}

// urlOrigin returns the scheme and host of rawURL for a message. A URL the
// user edited can carry credentials in its user info, path or query, and none
// of those may reach a log or an event; neither may a health check error,
// which can quote the URL.
func urlOrigin(rawURL interface{}) string {
	s, _ := rawURL.(string)
	u, err := neturl.Parse(s)
	if err != nil || u.Host == "" {
		return "a URL that could not be read"
	}
	return u.Scheme + "://" + u.Host
}

// discoveryLeavesAlone reports whether discovery must leave stored as the
// user set it: deleted, ignored, disconnected or in maintenance. A connection
// with an empty status, which re-creating one without a status stores, is
// registered like a new one.
func discoveryLeavesAlone(stored *connections.Connection) bool {
	if stored.DeletedAt.Valid || stored.Status == connections.DELETED {
		return true
	}
	return stored.Status != "" && !connections.ShouldConnectionBeManaged(*stored)
}

// keepStoredMetadata puts stored's metadata over payload's, so that saving a
// discovered connection again keeps every stored key, such as pinned Grafana
// dashboards, and adds only keys the stored connection lacks. The discovered
// name and URL make up the connection's ID, so a stored value differs from
// them only when the user changed it, and the user's value is kept. The
// reachability check then runs against the URL that will be saved.
func keepStoredMetadata(stored *connections.Connection, payload *connections.ConnectionPayload) {
	metadata := make(map[string]interface{}, len(stored.Metadata)+len(payload.MetaData))
	maps.Copy(metadata, payload.MetaData)
	maps.Copy(metadata, stored.Metadata)
	payload.MetaData = metadata
}

func getConnectionPayload(connType, objName, objID string, identifier interface{}, userID core.Uuid, connectionDef *component.ComponentDefinition, connMetadata map[string]interface{}) (connections.ConnectionPayload, core.Uuid) {

	id, _ := generateUUID(map[string]interface{}{
		"name":       objName,
		"user_id":    userID,
		"identifier": identifier,
	})

	subCategory := connectionDef.Model.SubCategory
	return connections.ConnectionPayload{
		Kind:                       connType,
		Name:                       objName,
		Type:                       fmt.Sprintf("%v", connectionDef.Model.Category.Name),
		SubType:                    fmt.Sprintf("%v", subCategory),
		SkipCredentialVerification: false,
		MetaData:                   connMetadata,
		ID:                         id,
	}, id
}

func (arh *AutoRegistrationHelper) getConnectionDefinitions(connType string) []component.ComponentDefinition {
	arh.connDefMu.RLock()
	if cached, ok := arh.connDefCache[connType]; ok {
		arh.connDefMu.RUnlock()
		return slices.Clone(cached)
	}
	arh.connDefMu.RUnlock()

	var defs []component.ComponentDefinition
	if arh.fetchDefs != nil {
		defs = arh.fetchDefs(connType)
	} else {
		defs = arh.queryConnectionDefinitions(connType)
	}

	if len(defs) > 0 {
		arh.connDefMu.Lock()
		if arh.connDefCache == nil {
			arh.connDefCache = make(map[string][]component.ComponentDefinition)
		}
		arh.connDefCache[connType] = slices.Clone(defs)
		arh.connDefMu.Unlock()
	}
	return defs
}

func (arh *AutoRegistrationHelper) queryConnectionDefinitions(connType string) []component.ComponentDefinition {
	if arh.dbHandler == nil {
		return nil
	}
	connectionCompFilter := &regv1beta1.ComponentFilter{
		Name:       fmt.Sprintf("%sConnection", connType),
		APIVersion: "connection.meshery.io/v1alpha1",
		Greedy:     true,
	}

	connectionEntities, _, _, _ := connectionCompFilter.Get(arh.dbHandler)
	return toConnectionDefinitions(connectionEntities)
}

// toConnectionDefinitions returns the entities that are usable as connection definitions.
// Entities that are not ComponentDefinitions, and definitions without a Model, are skipped:
// getConnectionPayload dereferences Model, so a definition without one cannot yield a connection.
// The asserted pointer is checked for nil because a typed nil pointer in an entity.Entity passes
// the type assertion with ok == true.
func toConnectionDefinitions(connectionEntities []entity.Entity) []component.ComponentDefinition {
	connectionDefs := make([]component.ComponentDefinition, 0, len(connectionEntities))
	for _, connectionEntity := range connectionEntities {
		def, ok := connectionEntity.(*component.ComponentDefinition)
		if !ok || def == nil || def.Model == nil {
			continue
		}
		connectionDefs = append(connectionDefs, *def)
	}
	return connectionDefs
}

// Improve this fingerprinting
func getTypeOfConnection(obj *meshsyncmodel.KubernetesResource) string {
	if obj == nil || obj.KubernetesResourceMeta == nil {
		return ""
	}
	if strings.Contains(strings.ToLower(obj.KubernetesResourceMeta.Name), "grafana") && obj.Kind == "Service" {
		return "grafana"
	} else if strings.Contains(strings.ToLower(obj.KubernetesResourceMeta.Name), "prometheus") && obj.Kind == "Service" {
		return "prometheus"
	}
	return ""
}

func generateUUID(data map[string]interface{}) (core.Uuid, error) {
	marshalledData, _ := utils.Marshal(data)
	hash := md5.Sum([]byte(marshalledData))
	return uuid.FromString(hex.EncodeToString(hash[:]))
}
