package models

import (
	"container/list"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/meshery/meshkit/broker"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/encoding"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/utils"
	"github.com/meshery/schemas/models/core"
	modelv1beta2 "github.com/meshery/schemas/models/v1beta2/model"

	meshsyncmodel "github.com/meshery/meshsync/pkg/model"
	"github.com/meshery/schemas/models/v1beta3/component"
	"gorm.io/gorm"
	"k8s.io/apimachinery/pkg/util/resourceversion"
)

const (
	MeshsyncStoreUpdatesSubject = "meshery-server.meshsync.store"
	MeshsyncRequestSubject      = "meshery.meshsync.request"
	// meshsyncEventsSubject carries the MeshSync resource events the handler
	// persists. Both MeshSync subjects are subscribed with an empty queue
	// name, so pausing one handler while another connects must unsubscribe
	// them, or both handlers receive - and persist - the same message.
	meshsyncEventsSubject = "meshery.meshsync.core"

	componentMetadataCacheMaxEntries = 512
	componentMetadataCacheTTL        = 5 * time.Minute
	componentMetadataFallbackTTL     = 1 * time.Minute
)

type MeshsyncDataHandler struct {
	broker       broker.Handler
	dbHandler    database.Handler
	log          logger.Handler
	Provider     Provider
	UserID       core.Uuid
	ConnectionID core.Uuid
	InstanceID   core.Uuid
	Token        string
	StopFunc     func()
	stopCh       chan struct{}
	stopOnce     *sync.Once
	listenerWg   *sync.WaitGroup
	// eventsChan and storeChan carry the broker's MeshSync messages to the
	// listener goroutines. Kept on the handler so PauseSubscriptions and
	// ResumeSubscriptions can unsubscribe and re-subscribe the same channels.
	// Each is written once by its listener goroutine, and Run waits for both
	// listeners to subscribe before it returns, so a pause or resume - which
	// only runs after Run - always sees the stored channel.
	eventsChan chan *broker.Message
	storeChan  chan *broker.Message
	// paused reports whether the MeshSync subscriptions are paused: the
	// listener goroutines are still running, but the broker delivers nothing
	// to them until ResumeSubscriptions re-subscribes. PauseSubscriptions and
	// ResumeSubscriptions are called only from the broker supervisor's
	// rebuild path, one goroutine, so no lock guards it - and none can be
	// added: MeshsyncDataHandler is copied by value into
	// MeshSyncRegistrationData, and a lock value in it trips the vet
	// copylocks check on those copies.
	paused bool

	// Pointer so value copies of MeshsyncDataHandler (e.g. MeshSyncRegistrationData)
	// do not copy a mutex and trip vet copylocks.
	componentMetadataCache *componentMetadataCache
}

func NewMeshsyncDataHandler(broker broker.Handler, dbHandler database.Handler, log logger.Handler, provider Provider, userID, connID, instanceID core.Uuid, token string, stopFunc func()) *MeshsyncDataHandler {
	return &MeshsyncDataHandler{
		broker:                 broker,
		dbHandler:              dbHandler,
		log:                    log,
		Provider:               provider,
		UserID:                 userID,
		ConnectionID:           connID,
		InstanceID:             instanceID,
		Token:                  token,
		StopFunc:               stopFunc,
		stopCh:                 make(chan struct{}),
		stopOnce:               &sync.Once{},
		listenerWg:             &sync.WaitGroup{},
		componentMetadataCache: newComponentMetadataCache(componentMetadataCacheMaxEntries, componentMetadataCacheTTL, componentMetadataFallbackTTL),
	}
}

func (mh *MeshsyncDataHandler) GetBrokerHandler() broker.Handler {
	return mh.broker
}

// IsConnected reports whether Meshery currently holds a live broker connection
// for this connection — i.e. it is actually able to receive MeshSync data. This
// is the authoritative "connected" signal, as opposed to re-probing the broker's
// monitoring endpoint (which false-negatives when that endpoint isn't reachable
// from Meshery even though the data path is up).
func (mh *MeshsyncDataHandler) IsConnected() bool {
	return mh != nil && mh.broker != nil && mh.broker.IsConnected()
}

func (mh *MeshsyncDataHandler) Run() error {
	storeSubscriptionStatusChan := make(chan bool)
	eventsSubscribed := make(chan struct{})
	if mh.listenerWg == nil {
		mh.listenerWg = &sync.WaitGroup{}
	}
	// this subscription is independent of whether or not the stale data in the database have been cleaned up
	mh.listenerWg.Add(1)
	go mh.subscribeToMeshsyncEvents(eventsSubscribed)

	mh.listenerWg.Add(1)
	go mh.subsribeToStoreUpdates(storeSubscriptionStatusChan)
	// Do not return before the events listener has subscribed: the supervisor
	// may pause this handler right after it attaches, and an events
	// subscription that lands after that pause keeps the paused handler
	// receiving, and the resume then subscribes it a second time.
	<-eventsSubscribed
	// to make sure that we don't ask for data before we start listening
	if <-storeSubscriptionStatusChan {
		// err := mh.removeStaleObjects()
		// if err != nil {
		//  return err
		// }
		err := mh.requestMeshsyncStore()
		if err != nil {
			// Run releases the listeners and subscriptions it started, whatever the
			// caller does. addMeshsyncDataHandlersLocked also calls Stop on a failed
			// Run; Stop is sync.Once-guarded, so that second call is a no-op.
			mh.Stop()
			return err
		}
	}

	return nil
}

// subscribeToMeshsyncEvents closes subscribed once its subscribe attempt is
// over, whether or not it succeeded, so Run can wait for it.
func (mh *MeshsyncDataHandler) subscribeToMeshsyncEvents(subscribed chan<- struct{}) {
	defer mh.listenerWg.Done()

	eventsChan := make(chan *broker.Message, 1)
	err := mh.ListenToMeshSyncEvents(eventsChan)
	if err != nil {
		close(subscribed)
		mh.log.Error(ErrBrokerSubscription(err))
		return
	}
	// The channel lives on the handler so ResumeSubscriptions can
	// re-subscribe it after a pause. Store it only once subscribed: a failed
	// subscription has no listener, and resuming it would point the broker at
	// a channel nobody reads.
	mh.eventsChan = eventsChan
	close(subscribed)
	mh.log.Info("subscribed to meshery broker for meshsync events")

	for {
		select {
		case <-mh.stopSignal():
			return
		case event, ok := <-eventsChan:
			if !ok {
				return
			}
			if event.EventType == broker.ErrorEvent {
				if err, ok := event.Object.(error); ok {
					mh.log.Error(ErrMeshsyncEvent(err))
				} else {
					mh.log.Error(ErrMeshsyncEvent(fmt.Errorf("received meshsync error event with non-error object: %T", event.Object)))
				}
				continue
			}

			// handle the events
			err := mh.meshsyncEventsAccumulator(event)
			if err != nil {
				mh.log.Error(err)
				continue
			}
		}
	}
}

func (mh *MeshsyncDataHandler) ListenToMeshSyncEvents(out chan *broker.Message) error {
	err := mh.broker.SubscribeWithChannel(meshsyncEventsSubject, "", out)
	if err != nil {
		return err
	}
	return nil
}

func (mh *MeshsyncDataHandler) subsribeToStoreUpdates(statusChan chan bool) {
	defer mh.listenerWg.Done()

	storeChan := make(chan *broker.Message, 1)
	mh.log.Info("subscribing to store updates from meshsync on NATS subject: ", MeshsyncStoreUpdatesSubject)
	err := mh.broker.SubscribeWithChannel(MeshsyncStoreUpdatesSubject, "", storeChan)
	if err != nil {
		mh.log.Error(ErrBrokerSubscription(err))
		statusChan <- false
		return
	}
	// The channel lives on the handler so ResumeSubscriptions can
	// re-subscribe it after a pause. Store it only once subscribed, as for
	// the events channel.
	mh.storeChan = storeChan

	statusChan <- true

	for {
		select {
		case <-mh.stopSignal():
			return
		case storeUpdate, ok := <-storeChan:
			if !ok {
				return
			}
			if storeUpdate.EventType == broker.ErrorEvent {
				if err, ok := storeUpdate.Object.(error); ok {
					mh.log.Error(ErrMeshsyncStoreUpdates(err))
				} else {
					mh.log.Error(ErrMeshsyncStoreUpdates(fmt.Errorf("received store update error event with non-error object: %T", storeUpdate.Object)))
				}
				continue
			}

			objectsSlice, ok := storeUpdate.Object.([]interface{})
			if !ok {
				mh.log.Error(ErrMeshsyncStoreUpdates(fmt.Errorf("received store update event with unexpected object type: %T", storeUpdate.Object)))
				continue
			}

			for _, object := range objectsSlice {
				obj, err := mh.Unmarshal(object)
				if err != nil {
					continue
				}

				err = mh.persistStoreUpdate(&obj)
				if err != nil {
					mh.log.Error(err)
					continue
				}
			}
		}
	}
}

func (mh *MeshsyncDataHandler) stopSignal() <-chan struct{} {
	if mh == nil || mh.stopCh == nil {
		closedCh := make(chan struct{})
		close(closedCh)
		return closedCh
	}

	return mh.stopCh
}

func (mh *MeshsyncDataHandler) Unmarshal(object interface{}) (meshsyncmodel.KubernetesResource, error) {
	objectJSON, _ := utils.Marshal(object)
	obj := meshsyncmodel.KubernetesResource{}
	err := encoding.Unmarshal([]byte(objectJSON), &obj)
	if err != nil {
		mh.log.Error(ErrUnmarshal(err, objectJSON))
		return obj, ErrUnmarshal(err, objectJSON)
	}
	return obj, nil
}

// derives the state of the cluster from the events and persists it in the database
func (mh *MeshsyncDataHandler) meshsyncEventsAccumulator(event *broker.Message) error {
	defer lockDatabaseHandler(&mh.dbHandler)()

	obj, err := mh.Unmarshal(event.Object)
	if err != nil {
		return err
	}

	regQueue := GetMeshSyncRegistrationQueue()
	switch event.EventType {
	case broker.Add:
		compMetadata, model := mh.getComponentMetadata(obj.APIVersion, obj.Kind)
		obj.ComponentMetadata = utils.MergeMaps(obj.ComponentMetadata, compMetadata)
		obj.Model = model
		meshsyncmodel.SetID(&obj)
		stored, err := mh.meshsyncResourceExists(obj.ID)
		if err != nil {
			return ErrDBRead(err)
		}
		if !stored {
			// A DELETED event leaves the object's child rows behind (#23837). Clear
			// them so this object does not keep the deleted object's metadata, which
			// persistStoreUpdate compares a snapshot against.
			if err := mh.recreateMeshsyncResource(&obj); err != nil {
				return ErrDBPut(err)
			}
		} else if err := mh.replaceMeshsyncResource(&obj); err != nil {
			// If MeshSync is restarted, its initial sync sends ADDED for objects
			// already stored, so update them.
			return ErrDBPut(err)
		}
		// Send only once the row is stored: registration deletes the row of an
		// object it converts to a connection, without the database lock, so a
		// row stored after that delete would outlive the conversion.
		go regQueue.Send(MeshSyncRegistrationData{MeshsyncDataHandler: *mh, Obj: obj})
	case broker.Update:
		compMetadata, model := mh.getComponentMetadata(obj.APIVersion, obj.Kind)
		obj.ComponentMetadata = utils.MergeMaps(obj.ComponentMetadata, compMetadata)
		obj.Model = model
		if err := mh.replaceMeshsyncResource(&obj); err != nil {
			return ErrDBPut(err)
		}
		return nil
	case broker.Delete:
		result := mh.dbHandler.Delete(&obj)
		if result.Error != nil {
			return ErrDBDelete(result.Error, "")
		}
	}

	mh.log.Info("Updated database in response to ", event.EventType, " event of object: ", obj.KubernetesResourceMeta.Name, " in namespace: ", obj.KubernetesResourceMeta.Namespace, " of kind: ", obj.Kind)

	return nil
}

func (mh *MeshsyncDataHandler) persistStoreUpdate(object *meshsyncmodel.KubernetesResource) error {
	// Keep the lookup and write under the same lock as the live event consumer.
	defer lockDatabaseHandler(&mh.dbHandler)()

	incoming := object.KubernetesResourceMeta
	if incoming == nil {
		return ErrDBPut(fmt.Errorf("cannot persist MeshSync snapshot without resource metadata"))
	}
	meshsyncmodel.SetID(object)

	var cached meshsyncmodel.KubernetesResource
	result := mh.dbHandler.Select("kubernetes_resources.id", "kubernetes_resources.cluster_id", "kubernetes_resources.api_version", "kubernetes_resources.kind", "kubernetes_resources.model").
		Joins("KubernetesResourceMeta").
		Find(&cached, &meshsyncmodel.KubernetesResource{ID: object.ID})
	if result.Error != nil {
		return ErrDBRead(result.Error)
	}
	exists := result.RowsAffected != 0
	recreated := false
	if exists {
		stored := cached.KubernetesResourceMeta
		if stored == nil || incoming.UID == "" || stored.UID == "" ||
			object.ClusterID == "" || object.ClusterID != cached.ClusterID ||
			object.APIVersion != cached.APIVersion || object.Kind != cached.Kind ||
			incoming.Namespace != stored.Namespace || incoming.Name != stored.Name {
			mh.log.Debugf("Dropped MeshSync snapshot for %s %s/%s: identity mismatch", object.Kind, incoming.Namespace, incoming.Name)
			return nil
		}
		// The row ID omits the UID, so an object deleted and created again under
		// the same name maps to the stored row. Its replacement always has a higher
		// resource version than any copy of the deleted object, so a newer snapshot
		// replaces the row, and a replay of the deleted object is dropped.
		recreated = incoming.UID != stored.UID

		order, err := resourceversion.CompareResourceVersion(incoming.ResourceVersion, stored.ResourceVersion)
		// Store replies carry no request correlation or freshness marker.
		if err != nil {
			if recreated {
				mh.log.Debugf("Dropped MeshSync snapshot for %s %s/%s: different UID and resource versions not comparable: %v", object.Kind, incoming.Namespace, incoming.Name, err)
				return nil
			}
			mh.log.Debugf("Dropped MeshSync snapshot for %s %s/%s: incomparable resource version: %v", object.Kind, incoming.Namespace, incoming.Name, err)
			return nil
		}
		if recreated && order <= 0 {
			mh.log.Debugf("Dropped MeshSync snapshot for %s %s/%s: different UID and older or equal resource version", object.Kind, incoming.Namespace, incoming.Name)
			return nil
		}
		if order < 0 {
			mh.log.Debugf("Dropped MeshSync snapshot for %s %s/%s: stale resource version", object.Kind, incoming.Namespace, incoming.Name)
			return nil
		}
		if order == 0 {
			return mh.recoverMissingRegistryMetadata(&cached)
		}
	}

	compMetadata, model := mh.getComponentMetadata(object.APIVersion, object.Kind)
	object.ComponentMetadata = utils.MergeMaps(object.ComponentMetadata, compMetadata)
	object.Model = model

	action := "Added"
	if recreated {
		if err := mh.recreateMeshsyncResource(object); err != nil {
			return ErrDBPut(err)
		}
		action = "Replaced"
	} else if exists {
		if err := mh.replaceMeshsyncResource(object); err != nil {
			return ErrDBPut(err)
		}
		action = "Updated"
	} else if err := mh.recreateMeshsyncResource(object); err != nil {
		// No row is stored, but child rows a DELETED event left behind can be.
		return ErrDBPut(err)
	}

	go GetMeshSyncRegistrationQueue().Send(MeshSyncRegistrationData{MeshsyncDataHandler: *mh, Obj: *object})
	mh.log.Info(action, " object: ", incoming.Name, "/", incoming.Namespace, " of kind: ", object.Kind, " in the database")
	return nil
}

// recoverMissingRegistryMetadata runs under the database lock after the
// snapshot confirms the cached object's identity and version.
func (mh *MeshsyncDataHandler) recoverMissingRegistryMetadata(cached *meshsyncmodel.KubernetesResource) error {
	metadata, model := mh.getComponentMetadata(cached.APIVersion, cached.Kind)
	if model == "" || len(metadata) == 0 || (cached.Model != "" && cached.Model != model) {
		return nil
	}

	var persisted meshsyncmodel.KubernetesResource
	if err := mh.dbHandler.Select("component_metadata").Find(&persisted, "id = ?", cached.ID).Error; err != nil {
		return ErrDBRead(err)
	}
	// Discovery stores its own capabilities in this field.
	delete(metadata, "capabilities")
	if cached.Model != "" {
		// A known model can have missing component metadata. Fill gaps without
		// replacing metadata already persisted for that model.
		model = ""
		for key, value := range metadata {
			current := persisted.ComponentMetadata[key]
			if value == nil || value == "" || (current != nil && current != "") {
				delete(metadata, key)
			}
		}
		if len(metadata) == 0 {
			return nil
		}
	}
	enrichment := meshsyncmodel.KubernetesResource{
		Model:             model,
		ComponentMetadata: utils.MergeMaps(persisted.ComponentMetadata, metadata),
	}
	if err := mh.dbHandler.Model(&meshsyncmodel.KubernetesResource{}).Where("id = ?", cached.ID).
		UpdateColumns(&enrichment).Error; err != nil {
		return ErrDBPut(err)
	}
	return nil
}

// replaceMeshsyncResource replaces the metadata rows and resource atomically. GORM's
// association updates insert new key/value rows but do not remove old values.
func (mh *MeshsyncDataHandler) replaceMeshsyncResource(obj *meshsyncmodel.KubernetesResource) error {
	meshsyncmodel.SetID(obj)
	if obj.ID == "" || obj.KubernetesResourceMeta == nil {
		return fmt.Errorf("cannot update MeshSync resource without an identity and metadata")
	}
	return mh.dbHandler.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("id = ?", obj.ID).Delete(&meshsyncmodel.KubernetesKeyValue{}).Error; err != nil {
			return err
		}
		// A ConfigMap snapshot can clear either content field independently.
		// GORM skips empty strings in the struct update below.
		if obj.APIVersion == "v1" && obj.Kind == "ConfigMap" {
			cleared := map[string]any{}
			if obj.Data == "" {
				cleared["data"] = ""
			}
			if obj.BinaryData == "" {
				cleared["binary_data"] = ""
			}
			if len(cleared) > 0 {
				if err := tx.Model(&meshsyncmodel.KubernetesResource{}).Where("id = ?", obj.ID).Updates(cleared).Error; err != nil {
					return err
				}
			}
		}
		return tx.Session(&gorm.Session{FullSaveAssociations: true}).Updates(obj).Error
	})
}

// meshsyncResourceExists reports whether a resource row is stored under id.
func (mh *MeshsyncDataHandler) meshsyncResourceExists(id string) (bool, error) {
	var count int64
	err := mh.dbHandler.Model(&meshsyncmodel.KubernetesResource{}).Where("id = ?", id).Count(&count).Error
	return count > 0, err
}

// recreateMeshsyncResource stores obj in place of anything stored under its row
// ID, in one transaction. It deletes the row and every child row before creating
// obj, so nothing of an object deleted under the same name survives:
// replaceMeshsyncResource would keep any field obj leaves empty, and creating
// over child rows a DELETED event left behind keeps those rows (#23837).
func (mh *MeshsyncDataHandler) recreateMeshsyncResource(obj *meshsyncmodel.KubernetesResource) error {
	meshsyncmodel.SetID(obj)
	if obj.ID == "" || obj.KubernetesResourceMeta == nil {
		return fmt.Errorf("cannot replace MeshSync resource without an identity and metadata")
	}
	return mh.dbHandler.Transaction(func(tx *gorm.DB) error {
		for _, child := range meshSyncResourceChildModels() {
			if err := tx.Where("id = ?", obj.ID).Delete(child).Error; err != nil {
				return err
			}
		}
		if err := tx.Where("id = ?", obj.ID).Delete(&meshsyncmodel.KubernetesResource{}).Error; err != nil {
			return err
		}
		return tx.Create(obj).Error
	})
}

func RemoveStaleObjects(dbHandler database.Handler) error {
	defer lockDatabaseHandler(&dbHandler)()

	// Clear stale meshsync data
	err := dbHandler.Migrator().DropTable(
		&meshsyncmodel.KubernetesKeyValue{},
		&meshsyncmodel.KubernetesResource{},
		&meshsyncmodel.KubernetesResourceSpec{},
		&meshsyncmodel.KubernetesResourceStatus{},
		&meshsyncmodel.KubernetesResourceObjectMeta{},
	)
	if err != nil {
		return err
	}
	err = dbHandler.Migrator().CreateTable(
		&meshsyncmodel.KubernetesKeyValue{},
		&meshsyncmodel.KubernetesResource{},
		&meshsyncmodel.KubernetesResourceSpec{},
		&meshsyncmodel.KubernetesResourceStatus{},
		&meshsyncmodel.KubernetesResourceObjectMeta{},
	)
	if err != nil {
		return err
	}

	return nil
}

func (mh *MeshsyncDataHandler) requestMeshsyncStore() error {
	err := mh.broker.Publish(MeshsyncRequestSubject, &broker.Message{
		Request: &broker.RequestObject{
			Entity: "informer-store",
			// TODO: Name of the Reply subject should be taken from some sort of configuration
			Payload: struct{ Reply string }{Reply: MeshsyncStoreUpdatesSubject},
		}})
	if err != nil {
		return ErrRequestMeshsyncStore(err)
	}
	return nil
}

type componentMetadataKey struct {
	apiVersion string
	kind       string
}

type componentMetadataCacheEntry struct {
	key       componentMetadataKey
	data      map[string]interface{}
	model     string
	expiresAt time.Time
}

// componentMetadataCache is a bounded LRU+TTL cache for (apiVersion, kind)
// component metadata lookups, eliminating repeated N+1 registry queries.
type componentMetadataCache struct {
	mu          sync.Mutex
	maxEntries  int
	ttl         time.Duration
	fallbackTTL time.Duration
	now         func() time.Time
	items       map[componentMetadataKey]*list.Element
	order       *list.List
}

func newComponentMetadataCache(maxEntries int, ttl, fallbackTTL time.Duration) *componentMetadataCache {
	return &componentMetadataCache{
		maxEntries:  maxEntries,
		ttl:         ttl,
		fallbackTTL: fallbackTTL,
		now:         time.Now,
		items:       make(map[componentMetadataKey]*list.Element),
		order:       list.New(),
	}
}

func (c *componentMetadataCache) get(key componentMetadataKey) (map[string]interface{}, string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	elem, ok := c.items[key]
	if !ok {
		return nil, "", false
	}
	entry := elem.Value.(*componentMetadataCacheEntry)
	if c.now().After(entry.expiresAt) {
		c.order.Remove(elem)
		delete(c.items, key)
		return nil, "", false
	}
	c.order.MoveToFront(elem)
	return cloneMetadataMap(entry.data), entry.model, true
}

func cloneMetadataMap(src map[string]interface{}) map[string]interface{} {
	if src == nil {
		return nil
	}
	dst := make(map[string]interface{}, len(src))
	for k, v := range src {
		dst[k] = cloneMetadataValue(v)
	}
	return dst
}

func cloneMetadataValue(v interface{}) interface{} {
	switch typed := v.(type) {
	case map[string]interface{}:
		return cloneMetadataMap(typed)
	case []interface{}:
		if typed == nil {
			return nil
		}
		out := make([]interface{}, len(typed))
		for i, item := range typed {
			out[i] = cloneMetadataValue(item)
		}
		return out
	default:
		return v
	}
}

func (c *componentMetadataCache) set(key componentMetadataKey, data map[string]interface{}, model string, ttl time.Duration) {
	if c.maxEntries <= 0 || ttl <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	expiresAt := c.now().Add(ttl)
	cloned := cloneMetadataMap(data)
	if elem, ok := c.items[key]; ok {
		entry := elem.Value.(*componentMetadataCacheEntry)
		entry.data = cloned
		entry.model = model
		entry.expiresAt = expiresAt
		c.order.MoveToFront(elem)
		return
	}
	if c.order.Len() >= c.maxEntries {
		if oldest := c.order.Back(); oldest != nil {
			c.order.Remove(oldest)
			delete(c.items, oldest.Value.(*componentMetadataCacheEntry).key)
		}
	}
	entry := &componentMetadataCacheEntry{
		key:       key,
		data:      cloned,
		model:     model,
		expiresAt: expiresAt,
	}
	c.items[key] = c.order.PushFront(entry)
}

// getComponentMetadata returns metadata for the component identified by apiVersion and kind.
// The returned definition omits the component schema. Results are cached per handler in a
// bounded LRU+TTL cache (with a shorter fallback TTL on registry misses).
// If the component does not exist in the registry, default metadata for k8s component is returned.
func (mh *MeshsyncDataHandler) getComponentMetadata(apiVersion string, kind string) (data map[string]interface{}, model string) {
	key := componentMetadataKey{apiVersion: apiVersion, kind: kind}
	if mh.componentMetadataCache != nil {
		if cachedData, cachedModel, ok := mh.componentMetadataCache.get(key); ok {
			return cachedData, cachedModel
		}
	}

	componentDef := component.ComponentDefinition{} // Retrieve the component definition
	cacheable := true
	cacheTTL := componentMetadataCacheTTL
	if mh.componentMetadataCache != nil {
		cacheTTL = mh.componentMetadataCache.ttl
	}
	defer func() {
		// The schema is most of a definition's size and no reader of MeshSync
		// rows uses it, so it stays in the registry only (meshery#14401).
		componentDef.Component.Schema = ""
		data, _ = utils.MarshalAndUnmarshal[component.ComponentDefinition, map[string]interface{}](componentDef)
		if componentDef.Model != nil {
			model = componentDef.Model.Name
		}
		if mh.componentMetadataCache != nil && cacheable {
			mh.componentMetadataCache.set(key, data, model, cacheTTL)
		}
	}()

	// Query the database for the complete component definition.
	result := mh.dbHandler.Model(component.ComponentDefinition{}).
		Where("component->>'version' = ? AND component->>'kind' = ?", apiVersion, kind).
		First(&componentDef)

	if result.Error != nil {
		if result.Error == gorm.ErrRecordNotFound {
			mh.log.Debug("No component definition found for apiVersion: ", apiVersion, " kind: ", kind, ". Using default metadata.")
			if mh.componentMetadataCache != nil {
				cacheTTL = mh.componentMetadataCache.fallbackTTL
			} else {
				cacheTTL = componentMetadataFallbackTTL
			}
		} else if isMissingTableError(result.Error, component.ComponentDefinition{}.TableName()) {
			mh.log.Debug("Component registry table unavailable while looking up metadata for apiVersion: ", apiVersion, " kind: ", kind, ". Using default metadata.")
			if mh.componentMetadataCache != nil {
				cacheTTL = mh.componentMetadataCache.fallbackTTL
			} else {
				cacheTTL = componentMetadataFallbackTTL
			}
		} else {
			mh.log.Error(ErrDBRead(result.Error))
			cacheable = false
		}
		// Provide a default or fallback component definition
		componentDef = component.ComponentDefinition{
			Styles: &K8sMeshModelMetadata.Styles,
		}
		return
	}

	if componentDef.ModelID != nil {
		modelDef := modelv1beta2.ModelDefinition{}
		result = mh.dbHandler.Session(&gorm.Session{NewDB: true}).Model(&modelv1beta2.ModelDefinition{}).
			Where("id = ?", componentDef.ModelID).
			First(&modelDef)
		if result.Error == nil {
			componentDef.Model = &modelDef
		} else if result.Error == gorm.ErrRecordNotFound || isMissingTableError(result.Error, modelv1beta2.ModelDefinition{}.TableName()) {
			if mh.componentMetadataCache != nil {
				cacheTTL = mh.componentMetadataCache.fallbackTTL
			} else {
				cacheTTL = componentMetadataFallbackTTL
			}
		} else {
			mh.log.Error(ErrDBRead(result.Error))
			cacheable = false
		}
	}

	return
}

func isMissingTableError(err error, tableName string) bool {
	if err == nil {
		return false
	}

	msg := strings.ToLower(err.Error())

	return strings.Contains(msg, "no such table: "+tableName) ||
		strings.Contains(msg, `relation "`+tableName+`" does not exist`) ||
		strings.Contains(msg, "."+tableName+"' doesn't exist")
}

func (mh *MeshsyncDataHandler) Resync() error {
	if !mh.IsConnected() {
		mh.log.Warnf("Resync meshsync: broker is not connected")
		return fmt.Errorf("MeshSync broker is not connected")
	}
	err := mh.broker.Publish(MeshsyncRequestSubject, &broker.Message{
		Request: &broker.RequestObject{
			Entity: broker.ReSyncDiscoveryEntity,
		},
	})
	if err != nil {
		return ErrMeshsyncDataHandler(err)
	}
	return nil
}

func (mh *MeshsyncDataHandler) Stop() {
	if mh == nil {
		return
	}
	if mh.stopOnce == nil {
		mh.stopOnce = &sync.Once{}
	}
	if mh.listenerWg == nil {
		mh.listenerWg = &sync.WaitGroup{}
	}

	mh.stopOnce.Do(func() {
		if mh.stopCh != nil {
			close(mh.stopCh)
		}

		if mh.StopFunc != nil {
			mh.StopFunc()
		}

		if mh.broker != nil {
			mh.broker.CloseConnection()
		}

		mh.listenerWg.Wait()
	})
}

// PauseSubscriptions unsubscribes the handler's MeshSync subjects so a
// reconnecting broker connection stops delivering messages to it, without
// stopping the handler itself: the listener goroutines keep running, and the
// subscriptions are restored by ResumeSubscriptions. The broker supervisor
// pauses the old handler while a replacement connects, so the two handlers
// cannot receive - and persist - the same message. Idempotent, and safe to
// call on a handler whose subscriptions never started.
func (mh *MeshsyncDataHandler) PauseSubscriptions() {
	if mh == nil || mh.broker == nil {
		return
	}
	if mh.paused {
		return
	}
	mh.paused = true
	for _, subject := range []string{meshsyncEventsSubject, MeshsyncStoreUpdatesSubject} {
		if err := mh.broker.Unsubscribe(subject); err != nil {
			mh.log.Error(ErrBrokerSubscription(err))
		}
	}
}

// ResumeSubscriptions re-subscribes the MeshSync subjects paused by
// PauseSubscriptions, so the handler receives messages again. A no-op unless
// the handler is paused, and a no-op once the handler is stopped: a stopped
// handler's broker connection is closed, so re-subscribing would only fail.
func (mh *MeshsyncDataHandler) ResumeSubscriptions() {
	if mh == nil || mh.broker == nil {
		return
	}
	if !mh.paused {
		return
	}
	mh.paused = false
	select {
	case <-mh.stopSignal():
		return
	default:
	}
	if mh.eventsChan != nil {
		if err := mh.broker.SubscribeWithChannel(meshsyncEventsSubject, "", mh.eventsChan); err != nil {
			mh.log.Error(ErrBrokerSubscription(err))
		}
	}
	if mh.storeChan != nil {
		if err := mh.broker.SubscribeWithChannel(MeshsyncStoreUpdatesSubject, "", mh.storeChan); err != nil {
			mh.log.Error(ErrBrokerSubscription(err))
		}
	}
}
