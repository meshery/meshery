package models

import (
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gofrs/uuid"
	googleuuid "github.com/google/uuid"
	meshkitBroker "github.com/meshery/meshkit/broker"
	channelBroker "github.com/meshery/meshkit/broker/channel"
	"github.com/meshery/meshkit/database"
	meshkitErrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/logger"
	meshsyncmodel "github.com/meshery/meshsync/pkg/model"
	"github.com/meshery/schemas/models/core"
	capabilityv1beta1 "github.com/meshery/schemas/models/v1beta1/capability"
	modelv1beta1 "github.com/meshery/schemas/models/v1beta1/model"
	modelv1beta2 "github.com/meshery/schemas/models/v1beta2/model"
	"github.com/meshery/schemas/models/v1beta3/component"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type testMeshsyncBroker struct {
	mu            sync.Mutex
	subscriptions []chan *meshkitBroker.Message
	// subjects counts the active subscriptions per subject, so a test can
	// tell whether a handler is paused (unsubscribed) or receiving.
	subjects   map[string]int
	closed     bool
	published  int
	publishErr error
}

func (b *testMeshsyncBroker) Publish(_ string, _ *meshkitBroker.Message) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.published++
	return b.publishErr
}

func (b *testMeshsyncBroker) PublishWithChannel(_ string, _ chan *meshkitBroker.Message) error {
	return nil
}

func (b *testMeshsyncBroker) Subscribe(_ string, _ string, _ []byte) error {
	return nil
}

func (b *testMeshsyncBroker) SubscribeWithChannel(subject string, _ string, subscription chan *meshkitBroker.Message) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.subjects == nil {
		b.subjects = map[string]int{}
	}
	b.subjects[subject]++
	// A resumed handler re-subscribes the same channel: keep one entry per
	// channel, or CloseConnection would close it twice.
	for _, existing := range b.subscriptions {
		if existing == subscription {
			return nil
		}
	}
	b.subscriptions = append(b.subscriptions, subscription)
	return nil
}

func (b *testMeshsyncBroker) Unsubscribe(subject string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.subjects, subject)
	return nil
}

// subscribed reports whether subject currently has a subscription.
func (b *testMeshsyncBroker) subscribed(subject string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.subjects[subject] > 0
}

// subscriptionCount reports how many active subscriptions subject has. With a
// real connection each one delivers every message once, so more than one per
// subject means duplicate deliveries.
func (b *testMeshsyncBroker) subscriptionCount(subject string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.subjects[subject]
}

func (b *testMeshsyncBroker) Info() string {
	return "test-broker"
}

func (b *testMeshsyncBroker) IsConnected() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return !b.closed
}

func (b *testMeshsyncBroker) DeepCopyObject() meshkitBroker.Handler {
	return b
}

func (b *testMeshsyncBroker) DeepCopyInto(meshkitBroker.Handler) {}

func (b *testMeshsyncBroker) IsEmpty() bool {
	return false
}

func (b *testMeshsyncBroker) CloseConnection() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.closed = true
	for _, subscription := range b.subscriptions {
		close(subscription)
	}
}

func (b *testMeshsyncBroker) ConnectedEndpoints() []string {
	return nil
}

func (b *testMeshsyncBroker) isClosed() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.closed
}

func newTestMeshsyncHandler(t *testing.T, broker meshkitBroker.Handler, stopFunc func()) *MeshsyncDataHandler {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("Failed to create in-memory database: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("Failed to get database pool: %v", err)
	}
	// Stop leaves the caller-owned database open, so the fixture closes it.
	// Registered first, it runs after any handler teardown the test registers.
	t.Cleanup(func() { _ = sqlDB.Close() })

	err = db.AutoMigrate(&component.ComponentDefinition{})
	if err != nil {
		t.Fatalf("Failed to migrate schema: %v", err)
	}

	mockLogger, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("Failed to create logger: %v", err)
	}

	return NewMeshsyncDataHandler(
		broker,
		database.Handler{DB: db, Mutex: &sync.Mutex{}},
		mockLogger,
		nil,
		uuid.Nil,
		uuid.Nil,
		uuid.Nil,
		"",
		stopFunc,
	)
}

// TestGetComponentMetadataWithNilModel tests that getComponentMetadata
// does not panic when Model is nil (e.g., when record is not found)
func TestGetComponentMetadataWithNilModel(t *testing.T) {
	// Create an in-memory SQLite database for testing
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("Failed to create in-memory database: %v", err)
	}

	// Migrate the schema
	err = db.AutoMigrate(&component.ComponentDefinition{})
	if err != nil {
		t.Fatalf("Failed to migrate schema: %v", err)
	}

	// Create a mock logger
	mockLogger, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("Failed to create logger: %v", err)
	}

	// Create a database handler wrapper
	dbHandler := database.Handler{DB: db}

	// Create MeshsyncDataHandler
	handler := &MeshsyncDataHandler{
		dbHandler: dbHandler,
		log:       mockLogger,
	}

	// Test case 1: Record not found (should not panic)
	t.Run("RecordNotFound", func(t *testing.T) {
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("getComponentMetadata panicked with: %v", r)
			}
		}()

		// Call with non-existent apiVersion and kind
		data, model := handler.getComponentMetadata("non/existent/v1", "NonExistentKind")

		// Verify that it returns without panicking
		if data == nil {
			t.Error("Expected data to be non-nil")
		}

		// Model should be empty string when not found
		if model != "" {
			t.Errorf("Expected empty model string, got: %s", model)
		}

		// Fallback component metadata should preserve kind and apiVersion
		compMap, ok := data["component"].(map[string]interface{})
		if !ok {
			t.Fatalf("Expected component metadata map, got %T", data["component"])
		}
		if gotKind := compMap["kind"]; gotKind != "NonExistentKind" {
			t.Errorf("Expected fallback component kind %q, got %v", "NonExistentKind", gotKind)
		}
		if gotVersion := compMap["version"]; gotVersion != "non/existent/v1" {
			t.Errorf("Expected fallback component version %q, got %v", "non/existent/v1", gotVersion)
		}
	})

	// Test case 2: Valid record with Model set (should work correctly)
	t.Run("ValidRecordWithModel", func(t *testing.T) {
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("getComponentMetadata panicked with: %v", r)
			}
		}()

		// This test would require setting up proper test data with models
		// For now, we just verify it doesn't panic with non-existent records
		data, model := handler.getComponentMetadata("v1", "Pod")

		if data == nil {
			t.Error("Expected data to be non-nil")
		}

		// Since we don't have test data, model will be empty
		_ = model
	})
}

func TestGetComponentMetadataWithoutRegistryTablesFallsBackSilently(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("Failed to create in-memory database: %v", err)
	}

	testLogger := &fakeMeshsyncLogger{}
	handler := &MeshsyncDataHandler{
		dbHandler: database.Handler{DB: db},
		log:       testLogger,
	}

	data, model := handler.getComponentMetadata("v1", "Pod")

	if data == nil {
		t.Fatal("expected fallback metadata to be returned")
	}

	if model != "" {
		t.Fatalf("expected empty model name, got %q", model)
	}

	if logged := testLogger.getLogged(); len(logged) != 0 {
		t.Fatalf("expected no error logs when registry tables are absent, got %d", len(logged))
	}
}

func TestGetComponentMetadataReturnsAssociatedModelName(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("Failed to create in-memory database: %v", err)
	}

	if err := db.AutoMigrate(&modelv1beta1.ModelDefinition{}, &component.ComponentDefinition{}); err != nil {
		t.Fatalf("Failed to migrate schema: %v", err)
	}

	modelID := uuid.FromStringOrNil("11111111-1111-1111-1111-111111111111")
	componentID := uuid.FromStringOrNil("22222222-2222-2222-2222-222222222222")

	modelDef := modelv1beta1.ModelDefinition{
		ID:   modelID,
		Name: "kubernetes",
	}
	if err := db.Create(&modelDef).Error; err != nil {
		t.Fatalf("Failed to create model definition: %v", err)
	}

	componentDef := component.ComponentDefinition{
		ID:      componentID,
		ModelID: &modelID,
		Component: component.Component{
			Kind:    "Pod",
			Version: "v1",
		},
	}
	if err := db.Create(&componentDef).Error; err != nil {
		t.Fatalf("Failed to create component definition: %v", err)
	}

	mockLogger, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("Failed to create logger: %v", err)
	}

	handler := &MeshsyncDataHandler{
		dbHandler: database.Handler{DB: db},
		log:       mockLogger,
	}

	data, modelName := handler.getComponentMetadata("v1", "Pod")
	if modelName != "kubernetes" {
		t.Fatalf("expected associated model name to be returned, got %q", modelName)
	}

	modelData, ok := data["model"].(map[string]interface{})
	if !ok {
		t.Fatalf("expected returned metadata to include the resolved model, got %#v", data["model"])
	}

	if got := modelData["name"]; got != "kubernetes" {
		t.Fatalf("expected returned metadata to include model name %q, got %#v", "kubernetes", got)
	}
}

func TestGetComponentMetadataOmitsComponentSchema(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("Failed to create in-memory database: %v", err)
	}

	if err := db.AutoMigrate(&modelv1beta1.ModelDefinition{}, &component.ComponentDefinition{}); err != nil {
		t.Fatalf("Failed to migrate schema: %v", err)
	}

	modelID := uuid.FromStringOrNil("11111111-1111-1111-1111-111111111111")
	if err := db.Create(&modelv1beta1.ModelDefinition{ID: modelID, Name: "kubernetes"}).Error; err != nil {
		t.Fatalf("Failed to create model definition: %v", err)
	}

	componentDef := component.ComponentDefinition{
		ID:      uuid.FromStringOrNil("22222222-2222-2222-2222-222222222222"),
		ModelID: &modelID,
		Component: component.Component{
			Kind:    "Pod",
			Version: "v1",
			Schema:  `{"type":"object","properties":{"spec":{"type":"object"}}}`,
		},
		Styles:       &core.ComponentStyles{SvgColor: "<svg></svg>"},
		Capabilities: &[]capabilityv1beta1.Capability{{Kind: "action", DisplayName: "Connect"}},
	}
	if err := db.Create(&componentDef).Error; err != nil {
		t.Fatalf("Failed to create component definition: %v", err)
	}

	mockLogger, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("Failed to create logger: %v", err)
	}

	handler := &MeshsyncDataHandler{
		dbHandler: database.Handler{DB: db},
		log:       mockLogger,
	}

	data, modelName := handler.getComponentMetadata("v1", "Pod")
	if modelName != "kubernetes" {
		t.Fatalf("expected associated model name to be returned, got %q", modelName)
	}

	componentData, ok := data["component"].(map[string]interface{})
	if !ok {
		t.Fatalf("expected returned metadata to include the component, got %#v", data["component"])
	}

	if got := componentData["schema"]; got != "" {
		t.Fatalf("expected the component schema to be left out of MeshSync metadata, got %#v", got)
	}
	if componentData["kind"] != "Pod" || componentData["version"] != "v1" {
		t.Fatalf("expected component kind and version to be kept, got %#v", componentData)
	}

	// The UI reads styles and capabilities from the row, so the strip must leave them alone.
	styles, ok := data["styles"].(map[string]interface{})
	if !ok || styles["svgColor"] != "<svg></svg>" {
		t.Fatalf("expected component styles to be kept, got %#v", data["styles"])
	}
	capabilities, ok := data["capabilities"].([]interface{})
	if !ok || len(capabilities) != 1 {
		t.Fatalf("expected component capabilities to be kept, got %#v", data["capabilities"])
	}
	if capability, ok := capabilities[0].(map[string]interface{}); !ok || capability["displayName"] != "Connect" {
		t.Fatalf("expected capability display name to be kept, got %#v", capabilities[0])
	}
}

func TestGetComponentMetadataPicksLatestRegisteredDefinition(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("Failed to create in-memory database: %v", err)
	}

	if err := db.AutoMigrate(&modelv1beta1.ModelDefinition{}, &component.ComponentDefinition{}); err != nil {
		t.Fatalf("Failed to migrate schema: %v", err)
	}

	modelID := uuid.FromStringOrNil("11111111-1111-1111-1111-111111111111")
	if err := db.Create(&modelv1beta1.ModelDefinition{ID: modelID, Name: "kubernetes"}).Error; err != nil {
		t.Fatalf("Failed to create model definition: %v", err)
	}

	// The same kind and version registered by two model versions. The later
	// CreatedAt must win the lookup even though the older row has the lower ID,
	// so a missing created_at ordering (gorm's First falls back to primary-key
	// order) is caught.
	older := component.ComponentDefinition{
		ID:      uuid.FromStringOrNil("22222222-2222-2222-2222-222222222222"),
		ModelID: &modelID,
		Component: component.Component{
			Kind:    "Pod",
			Version: "v1",
		},
		Styles:    &core.ComponentStyles{SvgColor: "<svg>older</svg>"},
		CreatedAt: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	if err := db.Create(&older).Error; err != nil {
		t.Fatalf("Failed to create older component definition: %v", err)
	}
	newer := component.ComponentDefinition{
		ID:      uuid.FromStringOrNil("44444444-4444-4444-4444-444444444444"),
		ModelID: &modelID,
		Component: component.Component{
			Kind:    "Pod",
			Version: "v1",
		},
		Styles:    &core.ComponentStyles{SvgColor: "<svg>newer</svg>"},
		CreatedAt: time.Date(2025, 1, 2, 0, 0, 0, 0, time.UTC),
	}
	if err := db.Create(&newer).Error; err != nil {
		t.Fatalf("Failed to create newer component definition: %v", err)
	}

	mockLogger, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("Failed to create logger: %v", err)
	}

	handler := &MeshsyncDataHandler{
		dbHandler: database.Handler{DB: db},
		log:       mockLogger,
	}

	stylesOf := func(data map[string]interface{}) interface{} {
		styles, ok := data["styles"].(map[string]interface{})
		if !ok {
			t.Fatalf("expected returned metadata to include styles, got %#v", data["styles"])
		}
		return styles["svgColor"]
	}

	data, _ := handler.getComponentMetadata("v1", "Pod")
	if got := stylesOf(data); got != "<svg>newer</svg>" {
		t.Fatalf("expected the latest registered definition to win, got styles %#v", got)
	}

	// A second lookup must return the same row, not flip between versions.
	again, _ := handler.getComponentMetadata("v1", "Pod")
	if got := stylesOf(again); got != "<svg>newer</svg>" {
		t.Fatalf("expected repeat lookup to be deterministic, got styles %#v", got)
	}
}

func TestMeshsyncDataHandlerStopStopsListeners(t *testing.T) {
	stopCalled := make(chan struct{}, 1)
	broker := &testMeshsyncBroker{}
	handler := newTestMeshsyncHandler(t, broker, func() {
		stopCalled <- struct{}{}
	})

	if err := handler.Run(); err != nil {
		t.Fatalf("Run() returned error: %v", err)
	}

	handler.Stop()

	select {
	case <-stopCalled:
	case <-time.After(time.Second):
		t.Fatal("expected Stop to invoke stopFunc")
	}

	if !broker.isClosed() {
		t.Fatal("expected Stop to close the broker connection")
	}
}

func TestMeshsyncDataHandlerStopIsIdempotent(t *testing.T) {
	var stopCalls int
	broker := &testMeshsyncBroker{}
	handler := newTestMeshsyncHandler(t, broker, func() {
		stopCalls++
	})

	if err := handler.Run(); err != nil {
		t.Fatalf("Run() returned error: %v", err)
	}

	handler.Stop()
	handler.Stop()

	if stopCalls != 1 {
		t.Fatalf("expected stopFunc to be called once, got %d", stopCalls)
	}
}

// failingStoreRequestBroker fails the initial store request only after both
// listeners have subscribed, so Run's error path runs with everything started.
type failingStoreRequestBroker struct {
	testMeshsyncBroker
	subscribed chan struct{}
}

func newFailingStoreRequestBroker() *failingStoreRequestBroker {
	return &failingStoreRequestBroker{subscribed: make(chan struct{}, 2)}
}

func (b *failingStoreRequestBroker) SubscribeWithChannel(subject, queue string, subscription chan *meshkitBroker.Message) error {
	err := b.testMeshsyncBroker.SubscribeWithChannel(subject, queue, subscription)
	b.subscribed <- struct{}{}
	return err
}

func (b *failingStoreRequestBroker) Publish(_ string, _ *meshkitBroker.Message) error {
	<-b.subscribed
	<-b.subscribed
	return fmt.Errorf("nats: connection closed")
}

func waitForMeshsyncListeners(t *testing.T, handler *MeshsyncDataHandler) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		handler.listenerWg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("expected MeshSync listener goroutines to exit")
	}
}

func isStopChClosed(handler *MeshsyncDataHandler) bool {
	select {
	case <-handler.stopCh:
		return true
	default:
		return false
	}
}

func TestMeshsyncDataHandlerRunCleansUpWhenStoreRequestFails(t *testing.T) {
	var stopCalls int
	broker := newFailingStoreRequestBroker()
	handler := newTestMeshsyncHandler(t, broker, func() {
		stopCalls++
	})
	// Fallback only: the assertions below run first, so it cannot hide a
	// handler that Run failed to stop.
	t.Cleanup(handler.Stop)

	err := handler.Run()
	if mkErr, ok := err.(*meshkitErrors.Error); ok {
		assert.Equal(t, ErrRequestMeshsyncStoreCode, mkErr.Code)
	} else {
		t.Fatalf("expected Run to return the store request error, got %T: %v", err, err)
	}

	waitForMeshsyncListeners(t, handler)
	assert.True(t, isStopChClosed(handler), "expected stop channel to be closed")
	assert.True(t, broker.isClosed(), "expected broker connection to be closed")
	assert.Equal(t, 1, stopCalls, "expected stopFunc (embedded MeshSync run) to be called")

	broker.mu.Lock()
	subscriptions := append([]chan *meshkitBroker.Message(nil), broker.subscriptions...)
	broker.mu.Unlock()
	assert.Len(t, subscriptions, 2)
	for _, subscription := range subscriptions {
		select {
		case _, open := <-subscription:
			assert.False(t, open, "expected subscription to be closed")
		default:
			t.Fatal("expected subscription to be closed")
		}
	}

	// A later Stop, e.g. from a caller that kept the handler, stays a no-op.
	handler.Stop()
	assert.Equal(t, 1, stopCalls)
}

// fillingStoreRequestBroker runs fill and then fails the initial store request.
type fillingStoreRequestBroker struct {
	testMeshsyncBroker
	fill func()
}

func (b *fillingStoreRequestBroker) Publish(_ string, _ *meshkitBroker.Message) error {
	b.fill()
	return fmt.Errorf("nats: connection closed")
}

// TestMeshsyncDataHandlerRunWaitsForListenersWhenStoreRequestFails holds the
// events listener inside event processing when the store request fails, and
// checks that Run does not return until that listener has exited.
func TestMeshsyncDataHandlerRunWaitsForListenersWhenStoreRequestFails(t *testing.T) {
	stopping := make(chan struct{})
	broker := &fillingStoreRequestBroker{}
	handler := newTestMeshsyncHandler(t, broker, func() { close(stopping) })
	t.Cleanup(handler.Stop)

	// The events listener takes the handler's DB lock for every event, so
	// holding it is the barrier. The cleanup releases it before the fallback
	// Stop runs, so a failed assertion cannot deadlock the teardown.
	var barrier sync.Mutex
	var release sync.Once
	handler.dbHandler.Mutex = &barrier
	barrier.Lock()
	t.Cleanup(func() { release.Do(barrier.Unlock) })

	broker.fill = func() {
		// eventsChan holds one message, so the second send completes only
		// after the listener has taken the first and gone to the barrier.
		handler.eventsChan <- &meshkitBroker.Message{EventType: meshkitBroker.Delete}
		handler.eventsChan <- &meshkitBroker.Message{EventType: meshkitBroker.Delete}
	}

	runErr := make(chan error, 1)
	go func() { runErr <- handler.Run() }()

	select {
	case <-stopping:
	case <-time.After(time.Second):
		t.Fatal("expected the failed store request to stop the handler")
	}
	// Stop has begun and the listener is still held: Run must not return.
	select {
	case err := <-runErr:
		t.Fatalf("Run returned while a listener was still running: %v", err)
	case <-time.After(100 * time.Millisecond):
	}

	release.Do(barrier.Unlock)
	select {
	case err := <-runErr:
		if mkErr, ok := err.(*meshkitErrors.Error); ok {
			assert.Equal(t, ErrRequestMeshsyncStoreCode, mkErr.Code)
		} else {
			t.Fatalf("expected Run to return the store request error, got %T: %v", err, err)
		}
	case <-time.After(time.Second):
		t.Fatal("expected Run to return once the listener was released")
	}
	waitForMeshsyncListeners(t, handler)
}

// lateEventsSubscriptionBroker is MeshKit's in-process channel broker - the
// one embedded MeshSync uses - with the events subscription held back until
// the broker is closed, and the store request failing.
type lateEventsSubscriptionBroker struct {
	*channelBroker.ChannelBrokerHandler
	closed    chan struct{}
	closeOnce sync.Once
}

func (b *lateEventsSubscriptionBroker) SubscribeWithChannel(subject, queue string, ch chan *meshkitBroker.Message) error {
	if subject == meshsyncEventsSubject {
		// A Run that waits for this subscription never closes the broker
		// first, so it proceeds on the timeout.
		select {
		case <-b.closed:
		case <-time.After(100 * time.Millisecond):
		}
	}
	return b.ChannelBrokerHandler.SubscribeWithChannel(subject, queue, ch)
}

func (b *lateEventsSubscriptionBroker) Publish(_ string, _ *meshkitBroker.Message) error {
	return fmt.Errorf("nats: connection closed")
}

func (b *lateEventsSubscriptionBroker) CloseConnection() {
	b.ChannelBrokerHandler.CloseConnection()
	b.closeOnce.Do(func() { close(b.closed) })
}

// TestMeshsyncDataHandlerRunFailureLeavesNoSubscriptionBehind: when the store
// request fails, the broker is closed only after the events subscription is
// set up, so the channel broker is left with no subscription - and no
// delivery goroutine - that nothing will ever close.
func TestMeshsyncDataHandlerRunFailureLeavesNoSubscriptionBehind(t *testing.T) {
	broker := &lateEventsSubscriptionBroker{
		ChannelBrokerHandler: channelBroker.NewChannelBrokerHandler(),
		closed:               make(chan struct{}),
	}
	// Ends any delivery goroutine a regression leaves behind.
	t.Cleanup(broker.ChannelBrokerHandler.CloseConnection)
	handler := newTestMeshsyncHandler(t, broker, nil)
	t.Cleanup(handler.Stop)

	if err := handler.Run(); err == nil {
		t.Fatal("expected Run to fail")
	}
	assert.True(t, broker.IsEmpty(), "subscriptions left on the closed broker: %v", broker.ConnectedEndpoints())
}

func TestMeshsyncDataHandlerRepeatedRunFailuresDoNotAccumulate(t *testing.T) {
	for i := 0; i < 5; i++ {
		broker := newFailingStoreRequestBroker()
		handler := newTestMeshsyncHandler(t, broker, nil)
		t.Cleanup(handler.Stop)

		if err := handler.Run(); err == nil {
			t.Fatalf("attempt %d: expected Run to fail", i)
		}
		waitForMeshsyncListeners(t, handler)
		assert.True(t, broker.isClosed(), "attempt %d: expected broker connection to be closed", i)
	}
}

// assertMeshsyncListenersConsume delivers an error event on each MeshSync
// subject and waits for both listeners to log it.
func assertMeshsyncListenersConsume(t *testing.T, handler *MeshsyncDataHandler, log *fakeMeshsyncLogger) {
	t.Helper()
	handler.eventsChan <- &meshkitBroker.Message{EventType: meshkitBroker.ErrorEvent, Object: fmt.Errorf("events probe")}
	handler.storeChan <- &meshkitBroker.Message{EventType: meshkitBroker.ErrorEvent, Object: fmt.Errorf("store probe")}

	deadline := time.Now().Add(2 * time.Second)
	for {
		codes := map[string]bool{}
		for _, err := range log.getLogged() {
			if mkErr, ok := err.(*meshkitErrors.Error); ok {
				codes[mkErr.Code] = true
			}
		}
		if codes[ErrMeshsyncEventCode] && codes[ErrMeshsyncStoreUpdatesCode] {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected both listeners to consume a message, logged codes: %v", codes)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestMeshsyncDataHandlerRunFailureLeavesOtherHandlersRunning(t *testing.T) {
	var siblingStopCalls int
	siblingBroker := &testMeshsyncBroker{}
	sibling := newTestMeshsyncHandler(t, siblingBroker, func() {
		siblingStopCalls++
	})
	siblingLog := &fakeMeshsyncLogger{}
	sibling.log = siblingLog
	if err := sibling.Run(); err != nil {
		t.Fatalf("Run() returned error: %v", err)
	}
	defer sibling.Stop()

	failing := newTestMeshsyncHandler(t, newFailingStoreRequestBroker(), nil)
	t.Cleanup(failing.Stop)
	if err := failing.Run(); err == nil {
		t.Fatal("expected Run to fail")
	}
	waitForMeshsyncListeners(t, failing)

	assert.False(t, siblingBroker.isClosed(), "expected sibling broker to stay open")
	assert.False(t, isStopChClosed(sibling), "expected sibling listeners to keep running")
	assert.Equal(t, 0, siblingStopCalls)
	assertMeshsyncListenersConsume(t, sibling, siblingLog)
}

func TestMeshsyncDataHandlerRunSuccessKeepsListenersRunning(t *testing.T) {
	var stopCalls int
	broker := &testMeshsyncBroker{}
	handler := newTestMeshsyncHandler(t, broker, func() {
		stopCalls++
	})
	log := &fakeMeshsyncLogger{}
	handler.log = log

	if err := handler.Run(); err != nil {
		t.Fatalf("Run() returned error: %v", err)
	}
	defer handler.Stop()

	assert.False(t, broker.isClosed(), "expected broker connection to stay open")
	assert.False(t, isStopChClosed(handler), "expected listeners to keep running")
	assert.Equal(t, 0, stopCalls)
	assertMeshsyncListenersConsume(t, handler, log)
}

// TestMeshsyncDataHandlerPauseAndResumeSubscriptions: pausing unsubscribes both
// MeshSync subjects so a reconnecting connection delivers nothing, and
// resuming re-subscribes the same channels so delivery continues. Pausing or
// resuming twice is a no-op, and resuming a stopped handler does not
// re-subscribe it.
func TestMeshsyncDataHandlerPauseAndResumeSubscriptions(t *testing.T) {
	broker := &testMeshsyncBroker{}
	handler := newTestMeshsyncHandler(t, broker, func() {})

	if err := handler.Run(); err != nil {
		t.Fatalf("Run() returned error: %v", err)
	}

	subscribedBoth := func() bool {
		return broker.subscribed(meshsyncEventsSubject) && broker.subscribed(MeshsyncStoreUpdatesSubject)
	}
	unsubscribedBoth := func() bool {
		return !broker.subscribed(meshsyncEventsSubject) && !broker.subscribed(MeshsyncStoreUpdatesSubject)
	}
	// Run returns only after both listeners have subscribed.
	if !subscribedBoth() {
		t.Fatal("handler did not subscribe to both MeshSync subjects")
	}

	handler.PauseSubscriptions()
	if !unsubscribedBoth() {
		t.Fatal("pausing did not unsubscribe both MeshSync subjects")
	}
	handler.PauseSubscriptions()
	if !unsubscribedBoth() {
		t.Fatal("pausing twice changed the subscriptions")
	}

	handler.ResumeSubscriptions()
	if !subscribedBoth() {
		t.Fatal("resuming did not re-subscribe both MeshSync subjects")
	}
	// The same channels are re-subscribed, not new ones: a second subscription
	// per channel would deliver every message twice.
	broker.mu.Lock()
	n := len(broker.subscriptions)
	broker.mu.Unlock()
	if n != 2 {
		t.Fatalf("%d subscription channels, want 2 after a resume", n)
	}
	handler.ResumeSubscriptions()
	if !subscribedBoth() {
		t.Fatal("resuming twice changed the subscriptions")
	}

	handler.PauseSubscriptions()
	handler.Stop()
	handler.ResumeSubscriptions()
	if !unsubscribedBoth() {
		t.Fatal("resuming a stopped handler re-subscribed it")
	}
}

// lateEventsBroker holds the MeshSync events subscription until release is
// closed, like a listener goroutine that is scheduled late.
type lateEventsBroker struct {
	testMeshsyncBroker
	release chan struct{}
}

func (b *lateEventsBroker) SubscribeWithChannel(subject, queue string, subscription chan *meshkitBroker.Message) error {
	if subject == meshsyncEventsSubject {
		<-b.release
	}
	return b.testMeshsyncBroker.SubscribeWithChannel(subject, queue, subscription)
}

// TestMeshsyncDataHandlerRunWaitsForTheEventsSubscription: Run must not return
// before the events listener has subscribed. The supervisor may pause the
// handler right after Run returns; an events subscription that lands after
// that pause leaves the paused handler receiving, and the resume then
// subscribes the subject a second time, so every event arrives twice.
func TestMeshsyncDataHandlerRunWaitsForTheEventsSubscription(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		broker := &lateEventsBroker{release: make(chan struct{})}
		handler := &MeshsyncDataHandler{
			broker:     broker,
			log:        &fakeMeshsyncLogger{},
			stopCh:     make(chan struct{}),
			stopOnce:   &sync.Once{},
			listenerWg: &sync.WaitGroup{},
		}
		done := make(chan error, 1)
		go func() { done <- handler.Run() }()

		// Every goroutine is blocked now: Run is either waiting for the
		// events subscription or has returned without it.
		synctest.Wait()
		select {
		case err := <-done:
			close(broker.release)
			handler.Stop()
			t.Fatalf("Run returned (err: %v) before the MeshSync events subscription was in place", err)
		default:
		}

		close(broker.release)
		if err := <-done; err != nil {
			t.Fatalf("Run() returned error: %v", err)
		}
		if !broker.subscribed(meshsyncEventsSubject) || !broker.subscribed(MeshsyncStoreUpdatesSubject) {
			t.Fatal("Run returned without both MeshSync subscriptions")
		}

		handler.PauseSubscriptions()
		if broker.subscribed(meshsyncEventsSubject) || broker.subscribed(MeshsyncStoreUpdatesSubject) {
			t.Fatal("a paused handler still has a MeshSync subscription")
		}
		handler.ResumeSubscriptions()
		for _, subject := range []string{meshsyncEventsSubject, MeshsyncStoreUpdatesSubject} {
			if n := broker.subscriptionCount(subject); n != 1 {
				t.Fatalf("%d subscriptions on %s after a resume, want 1", n, subject)
			}
		}
		handler.Stop()
	})
}

// subscriptionFailureBroker fails every subscription on one subject, like a
// connection that NATS has already closed.
type subscriptionFailureBroker struct {
	testMeshsyncBroker
	failSubject string
}

func (b *subscriptionFailureBroker) SubscribeWithChannel(subject, queue string, subscription chan *meshkitBroker.Message) error {
	if subject == b.failSubject {
		return fmt.Errorf("nats: connection closed")
	}
	return b.testMeshsyncBroker.SubscribeWithChannel(subject, queue, subscription)
}

// TestMeshsyncDataHandlerRunReportsAFailedSubscription: a handler that listens
// to only one of its subjects misses data, so Run has to fail and stop it
// instead of leaving it attached.
func TestMeshsyncDataHandlerRunReportsAFailedSubscription(t *testing.T) {
	for _, failSubject := range []string{meshsyncEventsSubject, MeshsyncStoreUpdatesSubject} {
		t.Run(failSubject, func(t *testing.T) {
			broker := &subscriptionFailureBroker{failSubject: failSubject}
			handler := &MeshsyncDataHandler{
				broker:     broker,
				log:        &fakeMeshsyncLogger{},
				stopCh:     make(chan struct{}),
				stopOnce:   &sync.Once{},
				listenerWg: &sync.WaitGroup{},
			}
			err := handler.Run()
			if err == nil || meshkitErrors.GetCode(err) != ErrBrokerSubscriptionCode {
				t.Fatalf("Run() = %v, want the failed subscription", err)
			}
			if !broker.isClosed() {
				t.Fatal("the broker connection was left open")
			}
			broker.mu.Lock()
			defer broker.mu.Unlock()
			if broker.published != 0 {
				t.Fatal("asked MeshSync for data without both subscriptions")
			}
		})
	}
}

type fakeMeshsyncLogger struct {
	logger.Handler
	mu     sync.Mutex
	logged []error
}

func (f *fakeMeshsyncLogger) Error(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logged = append(f.logged, err)
}

func (f *fakeMeshsyncLogger) getLogged() []error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]error(nil), f.logged...)
}

func (f *fakeMeshsyncLogger) Info(description ...interface{})          {}
func (f *fakeMeshsyncLogger) Infof(format string, args ...interface{}) {}
func (f *fakeMeshsyncLogger) Debug(description ...interface{})         {}
func (f *fakeMeshsyncLogger) Warn(err error)                           {}

func TestMeshsyncEventErrorWrappedWithMeshKit(t *testing.T) {
	broker := &testMeshsyncBroker{}
	logger := &fakeMeshsyncLogger{}
	handler := &MeshsyncDataHandler{
		broker: broker,
		log:    logger,
		stopCh: make(chan struct{}),
	}
	handler.listenerWg = &sync.WaitGroup{}
	handler.listenerWg.Add(1)

	subscribed := make(chan error)
	go handler.subscribeToMeshsyncEvents(subscribed)
	if err := <-subscribed; err != nil {
		t.Fatalf("subscribe: %v", err)
	}

	broker.mu.Lock()
	if len(broker.subscriptions) == 0 {
		broker.mu.Unlock()
		t.Fatalf("expected subscriber to register")
	}
	subChan := broker.subscriptions[0]
	broker.mu.Unlock()

	// Inject error event
	subChan <- &meshkitBroker.Message{
		EventType: meshkitBroker.ErrorEvent,
		Object:    fmt.Errorf("simulated meshsync error"),
	}

	// Wait for processing
	time.Sleep(100 * time.Millisecond)
	handler.StopFunc = func() {}
	close(handler.stopCh)

	logged := logger.getLogged()
	if len(logged) == 0 {
		t.Fatalf("expected error to be logged by meshsync handler")
	}

	// Check if the error is wrapped with the correct MeshKit code
	if mkErr, ok := logged[0].(*meshkitErrors.Error); ok {
		assert.Equal(t, ErrMeshsyncEventCode, mkErr.Code)
	} else {
		t.Fatalf("expected logged error to be a *meshkitErrors.Error, got %T", logged[0])
	}
}

func TestMeshsyncStoreUpdatesErrorWrappedWithMeshKit(t *testing.T) {
	broker := &testMeshsyncBroker{}
	logger := &fakeMeshsyncLogger{}
	handler := &MeshsyncDataHandler{
		broker: broker,
		log:    logger,
		stopCh: make(chan struct{}),
	}
	handler.listenerWg = &sync.WaitGroup{}
	handler.listenerWg.Add(1)

	statusChan := make(chan error)
	go handler.subsribeToStoreUpdates(statusChan)

	// Wait for subscription to establish
	if err := <-statusChan; err != nil {
		t.Fatalf("subscribe: %v", err)
	}

	broker.mu.Lock()
	if len(broker.subscriptions) == 0 {
		broker.mu.Unlock()
		t.Fatalf("expected subscriber to register")
	}
	subChan := broker.subscriptions[0]
	broker.mu.Unlock()

	// Inject error event
	subChan <- &meshkitBroker.Message{
		EventType: meshkitBroker.ErrorEvent,
		Object:    fmt.Errorf("simulated store update error"),
	}

	// Wait for processing
	time.Sleep(100 * time.Millisecond)
	close(handler.stopCh)

	logged := logger.getLogged()
	if len(logged) == 0 {
		t.Fatalf("expected error to be logged by meshsync handler")
	}

	// Check if the error is wrapped with the correct MeshKit code
	if mkErr, ok := logged[0].(*meshkitErrors.Error); ok {
		assert.Equal(t, ErrMeshsyncStoreUpdatesCode, mkErr.Code)
	} else {
		t.Fatalf("expected logged error to be a *meshkitErrors.Error, got %T", logged[0])
	}
}

func TestMeshsyncStoreUpdatesNonErrorObjectWrapped(t *testing.T) {
	broker := &testMeshsyncBroker{}
	logger := &fakeMeshsyncLogger{}
	handler := &MeshsyncDataHandler{
		broker: broker,
		log:    logger,
		stopCh: make(chan struct{}),
	}
	handler.listenerWg = &sync.WaitGroup{}
	handler.listenerWg.Add(1)

	statusChan := make(chan error)
	go handler.subsribeToStoreUpdates(statusChan)

	// Wait for subscription to establish
	if err := <-statusChan; err != nil {
		t.Fatalf("subscribe: %v", err)
	}

	broker.mu.Lock()
	if len(broker.subscriptions) == 0 {
		broker.mu.Unlock()
		t.Fatalf("expected subscriber to register")
	}
	subChan := broker.subscriptions[0]
	broker.mu.Unlock()

	// Inject error event with a non-error object
	subChan <- &meshkitBroker.Message{
		EventType: meshkitBroker.ErrorEvent,
		Object:    "this is not an error type",
	}

	// Wait for processing
	time.Sleep(100 * time.Millisecond)
	close(handler.stopCh)

	logged := logger.getLogged()
	if len(logged) == 0 {
		t.Fatalf("expected error to be logged by meshsync handler")
	}

	// Check if the error is wrapped with the correct MeshKit code
	if mkErr, ok := logged[0].(*meshkitErrors.Error); ok {
		assert.Equal(t, ErrMeshsyncStoreUpdatesCode, mkErr.Code)
	} else {
		t.Fatalf("expected logged error to be a *meshkitErrors.Error, got %T", logged[0])
	}
}

func TestReplaceMeshsyncResourceMetadata(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.AutoMigrate(&meshsyncmodel.KubernetesResource{}, &meshsyncmodel.KubernetesResourceObjectMeta{}, &meshsyncmodel.KubernetesKeyValue{}, &meshsyncmodel.KubernetesResourceSpec{}, &meshsyncmodel.KubernetesResourceStatus{}); err != nil {
		t.Fatal(err)
	}
	handler := &MeshsyncDataHandler{dbHandler: database.Handler{DB: db}}
	obj := &meshsyncmodel.KubernetesResource{APIVersion: "v1", Kind: "Pod", ClusterID: "cluster", KubernetesResourceMeta: &meshsyncmodel.KubernetesResourceObjectMeta{Name: "pod", Namespace: "default", Labels: []*meshsyncmodel.KubernetesKeyValue{{Kind: "label", Key: "app", Value: "v1"}, {Kind: "label", Key: "tier", Value: "front"}}, Annotations: []*meshsyncmodel.KubernetesKeyValue{{Kind: "annotation", Key: "old", Value: "value"}}}}
	if err := db.Create(obj).Error; err != nil {
		t.Fatal(err)
	}
	obj.KubernetesResourceMeta.Labels = []*meshsyncmodel.KubernetesKeyValue{{Kind: "label", Key: "app", Value: "v2"}}
	obj.KubernetesResourceMeta.Annotations = nil
	if err := handler.replaceMeshsyncResource(obj); err != nil {
		t.Fatal(err)
	}
	var rows []meshsyncmodel.KubernetesKeyValue
	if err := db.Where("id = ?", obj.ID).Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Key != "app" || rows[0].Value != "v2" {
		t.Fatalf("unexpected metadata: %+v", rows)
	}
}

func TestReplaceMeshsyncResourceConfigMapContent(t *testing.T) {
	db := newMeshSyncTestDB(t)
	handler := &MeshsyncDataHandler{dbHandler: *db}
	obj := &meshsyncmodel.KubernetesResource{
		APIVersion: "v1", Kind: "ConfigMap", ClusterID: "cluster",
		KubernetesResourceMeta: &meshsyncmodel.KubernetesResourceObjectMeta{
			Name: "settings", Namespace: "default", ResourceVersion: "1",
		},
		Data: `{"mode":"red"}`, BinaryData: `{"logo":"AQ=="}`,
	}
	require.NoError(t, db.Create(obj).Error)

	for _, update := range []struct {
		version, data, binaryData string
	}{
		{"2", `{"mode":"blue"}`, `{"logo":"Ag=="}`},
		{"3", "", `{"logo":"Ag=="}`},
		{"4", `{"mode":"green"}`, ""},
		{"5", "", `{"logo":"Aw=="}`},
		{"6", "", ""},
	} {
		obj.Data, obj.BinaryData = update.data, update.binaryData
		obj.KubernetesResourceMeta.ResourceVersion = update.version
		require.NoError(t, handler.replaceMeshsyncResource(obj))

		var stored meshsyncmodel.KubernetesResource
		require.NoError(t, db.Preload("KubernetesResourceMeta").First(&stored, "id = ?", obj.ID).Error)
		assert.Equal(t, update.data, stored.Data, "data at version %s", update.version)
		assert.Equal(t, update.binaryData, stored.BinaryData, "binaryData at version %s", update.version)
		require.NotNil(t, stored.KubernetesResourceMeta)
		assert.Equal(t, update.version, stored.KubernetesResourceMeta.ResourceVersion)
	}
}

func TestReplaceMeshsyncResourceClearsRemovedValues(t *testing.T) {
	designID := googleuuid.New()
	newResource := func(kind, version string) *meshsyncmodel.KubernetesResource {
		return &meshsyncmodel.KubernetesResource{
			APIVersion: "v1", Kind: kind, ClusterID: "cluster",
			KubernetesResourceMeta: &meshsyncmodel.KubernetesResourceObjectMeta{
				Name: "app", Namespace: "default", UID: "uid", ResourceVersion: version,
			},
		}
	}
	send := func(t *testing.T, handler *MeshsyncDataHandler, event meshkitBroker.EventType, obj *meshsyncmodel.KubernetesResource) {
		t.Helper()
		require.NoError(t, handler.meshsyncEventsAccumulator(&meshkitBroker.Message{EventType: event, Object: obj}))
	}

	for _, tt := range []struct {
		name, kind string
		snapshot   bool
	}{
		{name: "Secret event", kind: "Secret"},
		{name: "Secret snapshot", kind: "Secret", snapshot: true},
		{name: "Service event", kind: "Service"},
		{name: "Service snapshot", kind: "Service", snapshot: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db := newMeshSyncTestDB(t)
			handler := newTestMeshsyncHandler(t, nil, nil)
			handler.dbHandler = *db

			obj := newResource(tt.kind, "1")
			obj.PatternResource = &designID
			if tt.kind == "Secret" {
				obj.Data = `{"password":"b2xk"}`
			}
			send(t, handler, meshkitBroker.Add, obj)

			var stored meshsyncmodel.KubernetesResource
			require.NoError(t, db.First(&stored).Error)
			require.Equal(t, obj.Data, stored.Data)
			require.NotNil(t, stored.PatternResource)

			if tt.snapshot {
				require.NoError(t, handler.persistStoreUpdate(newResource(tt.kind, "2")))
			} else {
				send(t, handler, meshkitBroker.Update, newResource(tt.kind, "2"))
			}

			stored = meshsyncmodel.KubernetesResource{}
			require.NoError(t, db.Preload("KubernetesResourceMeta").First(&stored).Error)
			require.NotNil(t, stored.KubernetesResourceMeta)
			assert.Equal(t, "2", stored.KubernetesResourceMeta.ResourceVersion)
			assert.Empty(t, stored.Data, "old data should be cleared")
			assert.Nil(t, stored.PatternResource, "old design link should be cleared")
		})
	}
}

func TestStaleLiveEventKeepsNewerSnapshot(t *testing.T) {
	designID := googleuuid.New()
	newSecret := func(uid, version string) *meshsyncmodel.KubernetesResource {
		return &meshsyncmodel.KubernetesResource{
			APIVersion: "v1", Kind: "Secret", ClusterID: "cluster",
			KubernetesResourceMeta: &meshsyncmodel.KubernetesResourceObjectMeta{
				Name: "app", Namespace: "default", UID: uid, ResourceVersion: version,
			},
		}
	}

	for _, tt := range []struct {
		name, uid, version, data string
		event                    meshkitBroker.EventType
		wantKept                 bool
	}{
		{name: "older update", event: meshkitBroker.Update, uid: "uid", version: "101", wantKept: true},
		{name: "older add", event: meshkitBroker.Add, uid: "uid", version: "101", wantKept: true},
		{name: "newer update", event: meshkitBroker.Update, uid: "uid", version: "103"},
		{name: "newer add", event: meshkitBroker.Add, uid: "uid", version: "103"},
		{name: "version that cannot be compared", event: meshkitBroker.Update, uid: "uid", version: "opaque"},
		{name: "older update with another UID", event: meshkitBroker.Update, uid: "new-uid", version: "101", data: `{"password":"b3RoZXI="}`},
		{name: "older add with another UID", event: meshkitBroker.Add, uid: "new-uid", version: "101", data: `{"password":"b3RoZXI="}`},
		{name: "older update without a UID", event: meshkitBroker.Update, version: "101"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db := newMeshSyncTestDB(t)
			handler := newTestMeshsyncHandler(t, nil, nil)
			handler.dbHandler = *db

			snapshot := newSecret("uid", "102")
			snapshot.Data = `{"password":"bmV3"}`
			snapshot.PatternResource = &designID
			require.NoError(t, handler.persistStoreUpdate(snapshot))

			event := newSecret(tt.uid, tt.version)
			event.Data = tt.data
			require.NoError(t, handler.meshsyncEventsAccumulator(&meshkitBroker.Message{EventType: tt.event, Object: event}))

			var stored meshsyncmodel.KubernetesResource
			require.NoError(t, db.Preload("KubernetesResourceMeta").First(&stored).Error)
			require.NotNil(t, stored.KubernetesResourceMeta)
			if tt.wantKept {
				assert.Equal(t, "102", stored.KubernetesResourceMeta.ResourceVersion)
				assert.Equal(t, `{"password":"bmV3"}`, stored.Data)
				require.NotNil(t, stored.PatternResource)
				assert.Equal(t, designID, *stored.PatternResource)
				return
			}
			assert.Equal(t, tt.version, stored.KubernetesResourceMeta.ResourceVersion)
			if tt.uid != "" {
				assert.Equal(t, tt.uid, stored.KubernetesResourceMeta.UID)
			}
			assert.Equal(t, tt.data, stored.Data)
			assert.Nil(t, stored.PatternResource)
		})
	}
}

func TestStaleAddIsNotRegistered(t *testing.T) {
	db := newMeshSyncTestDB(t)
	handler := newTestMeshsyncHandler(t, nil, nil)
	handler.dbHandler = *db

	original := GetMeshSyncRegistrationQueue()
	t.Cleanup(func() { registrationQueue = original })

	synctest.Test(t, func(t *testing.T) {
		queue := NewMeshSyncRegistrationQueue(3)
		registrationQueue = queue

		// Create the row, then send an older and a newer Add for it.
		for _, version := range []string{"102", "101", "103"} {
			require.NoError(t, handler.meshsyncEventsAccumulator(&meshkitBroker.Message{
				EventType: meshkitBroker.Add,
				Object: &meshsyncmodel.KubernetesResource{
					APIVersion: "v1", Kind: "Service", ClusterID: "cluster",
					KubernetesResourceMeta: &meshsyncmodel.KubernetesResourceObjectMeta{
						Name: "app", Namespace: "default", UID: "uid", ResourceVersion: version,
					},
				},
			}))
		}
		synctest.Wait()
		queue.Close()

		var registered []string
		for data := range queue.RegChan {
			registered = append(registered, data.Obj.KubernetesResourceMeta.ResourceVersion)
		}
		assert.ElementsMatch(t, []string{"102", "103"}, registered)
	})
}

func TestReplaceMeshsyncResourceRejectsMissingIdentity(t *testing.T) {
	handler := &MeshsyncDataHandler{}
	for _, obj := range []*meshsyncmodel.KubernetesResource{
		{},
		{ID: "existing-id"},
	} {
		if err := handler.replaceMeshsyncResource(obj); err == nil {
			t.Fatalf("expected missing identity to be rejected: %+v", obj)
		}
	}
}

func TestPersistStoreUpdateFreshness(t *testing.T) {
	for _, tt := range []struct {
		name, liveVersion, snapshotVersion               string
		missingRow, otherCluster, otherUID, wantSnapshot bool
	}{
		{name: "stale snapshot after live update", liveVersion: "101", snapshotVersion: "100"},
		{name: "newer snapshot repairs cached row", liveVersion: "99", snapshotVersion: "100", wantSnapshot: true},
		{name: "equal version preserves cached row", liveVersion: "100", snapshotVersion: "100"},
		{name: "opaque live version", liveVersion: "opaque", snapshotVersion: "100"},
		{name: "opaque snapshot version", liveVersion: "101", snapshotVersion: "opaque"},
		{name: "missing live version", snapshotVersion: "100"},
		{name: "missing snapshot version", liveVersion: "101"},
		{name: "newer version exceeds uint64", liveVersion: "18446744073709551615", snapshotVersion: "18446744073709551616", wantSnapshot: true},
		{name: "different UID with the same row ID", liveVersion: "99", snapshotVersion: "100", otherUID: true},
		{name: "same name and UID in another cluster", liveVersion: "101", snapshotVersion: "100", otherCluster: true, wantSnapshot: true},
		{name: "seed missing row with opaque version", snapshotVersion: "opaque", missingRow: true, wantSnapshot: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db := newMeshSyncTestDB(t)
			sqlDB, err := db.DB.DB()
			require.NoError(t, err)
			t.Cleanup(func() { _ = sqlDB.Close() })
			log, err := logger.New("test", logger.Options{})
			require.NoError(t, err)
			handler := &MeshsyncDataHandler{dbHandler: *db, log: log}

			resource := func(version, value, binaryData string) *meshsyncmodel.KubernetesResource {
				return &meshsyncmodel.KubernetesResource{
					APIVersion: "v1", Kind: "ConfigMap", ClusterID: "cluster-a",
					BinaryData: binaryData,
					KubernetesResourceMeta: &meshsyncmodel.KubernetesResourceObjectMeta{
						Name: "settings", Namespace: "default", UID: "uid-a", ResourceVersion: version,
						Labels: []*meshsyncmodel.KubernetesKeyValue{
							{Kind: meshsyncmodel.KindLabel, Key: "state", Value: value},
						},
						Annotations: []*meshsyncmodel.KubernetesKeyValue{
							{Kind: meshsyncmodel.KindAnnotation, Key: "state", Value: value},
						},
					},
					Spec:   &meshsyncmodel.KubernetesResourceSpec{Attribute: value},
					Status: &meshsyncmodel.KubernetesResourceStatus{Attribute: value},
				}
			}
			checkStored := func(id, uid, version, value, binaryData string) {
				t.Helper()
				var stored meshsyncmodel.KubernetesResource
				require.NoError(t, db.Preload("KubernetesResourceMeta").Preload("Spec").Preload("Status").
					First(&stored, "id = ?", id).Error)
				require.NotNil(t, stored.KubernetesResourceMeta)
				t.Logf("stored resourceVersion=%q binaryData=%q", stored.KubernetesResourceMeta.ResourceVersion, stored.BinaryData)
				assert.Equal(t, uid, stored.KubernetesResourceMeta.UID)
				assert.Equal(t, version, stored.KubernetesResourceMeta.ResourceVersion)
				assert.Equal(t, binaryData, stored.BinaryData)
				require.NotNil(t, stored.Spec)
				require.NotNil(t, stored.Status)
				assert.Equal(t, value, stored.Spec.Attribute)
				assert.Equal(t, value, stored.Status.Attribute)
				var metadata []meshsyncmodel.KubernetesKeyValue
				require.NoError(t, db.Where("id = ?", id).Find(&metadata).Error)
				got := make(map[string]string)
				for _, entry := range metadata {
					got[entry.Kind+"/"+entry.Key] = entry.Value
				}
				assert.Len(t, metadata, 2)
				assert.Equal(t, map[string]string{"label/state": value, "annotation/state": value}, got)
			}

			const blob = `{"blob":"AQI="}`
			snapshot := resource(tt.snapshotVersion, "snapshot", blob)
			if tt.otherCluster {
				snapshot.ClusterID = "cluster-b"
			}
			if tt.otherUID {
				snapshot.KubernetesResourceMeta.UID = "uid-b"
			}
			var cachedID string
			if !tt.missingRow {
				cached := resource(tt.liveVersion, "cached", blob)
				require.NoError(t, db.Create(cached).Error)
				cachedID = cached.ID
				live := resource(tt.liveVersion, "live", "")
				require.NoError(t, handler.meshsyncEventsAccumulator(&meshkitBroker.Message{
					EventType: meshkitBroker.Update,
					Object:    live,
				}))
				checkStored(cachedID, "uid-a", tt.liveVersion, "live", "")
			}

			require.NoError(t, handler.persistStoreUpdate(snapshot))
			if tt.wantSnapshot {
				checkStored(snapshot.ID, snapshot.KubernetesResourceMeta.UID, tt.snapshotVersion, "snapshot", blob)
			}
			if !tt.wantSnapshot || tt.otherCluster {
				checkStored(cachedID, "uid-a", tt.liveVersion, "live", "")
			}
		})
	}
}

func TestPersistStoreUpdateRecoversMissingRegistryMetadata(t *testing.T) {
	db := newMeshSyncTestDB(t)
	sqlDB, err := db.DB.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&modelv1beta2.ModelDefinition{}, &component.ComponentDefinition{}))
	log, err := logger.New("test", logger.Options{})
	require.NoError(t, err)
	newHandler := func() *MeshsyncDataHandler {
		return NewMeshsyncDataHandler(nil, *db, log, nil, uuid.Nil, uuid.Nil, uuid.Nil, "", nil)
	}
	resource := func(version, source string) *meshsyncmodel.KubernetesResource {
		return &meshsyncmodel.KubernetesResource{
			APIVersion: "v1", Kind: "ConfigMap", ClusterID: "cluster-a",
			Data: fmt.Sprintf(`{"source":%q}`, source), BinaryData: fmt.Sprintf(`{"blob":%q}`, source),
			ComponentMetadata: map[string]interface{}{"source": source},
			KubernetesResourceMeta: &meshsyncmodel.KubernetesResourceObjectMeta{
				Name: "settings", Namespace: "default", UID: "uid-a", ResourceVersion: version,
				Labels: []*meshsyncmodel.KubernetesKeyValue{
					{Kind: meshsyncmodel.KindLabel, Key: "source", Value: source},
				},
			},
			Spec:   &meshsyncmodel.KubernetesResourceSpec{Attribute: source},
			Status: &meshsyncmodel.KubernetesResourceStatus{Attribute: source},
		}
	}
	initial := resource("101", "cached")
	handler := newHandler()
	require.NoError(t, handler.persistStoreUpdate(initial))
	read := func() meshsyncmodel.KubernetesResource {
		t.Helper()
		var stored meshsyncmodel.KubernetesResource
		require.NoError(t, db.Preload("KubernetesResourceMeta.Labels").Preload("Spec").Preload("Status").
			First(&stored, "id = ?", initial.ID).Error)
		return stored
	}
	before := read()
	require.Empty(t, before.Model)
	require.Equal(t, "cached", before.ComponentMetadata["source"])
	require.NoError(t, handler.persistStoreUpdate(resource("101", "snapshot")))
	assert.Equal(t, before, read(), "a registry miss must leave the persisted row intact")

	modelID := uuid.FromStringOrNil("11111111-1111-1111-1111-111111111111")
	require.NoError(t, db.Create(&modelv1beta2.ModelDefinition{ID: modelID, Name: "kubernetes"}).Error)
	definition := component.ComponentDefinition{
		ID:          uuid.FromStringOrNil("22222222-2222-2222-2222-222222222222"),
		ModelID:     &modelID,
		DisplayName: "Registry ConfigMap",
		Description: "Registry description",
		Component:   component.Component{Kind: "ConfigMap", Version: "v1"},
	}
	require.NoError(t, db.Create(&definition).Error)

	// Model a reattachment with a fresh metadata cache and the same database.
	replacement := newHandler()
	for _, rejected := range []string{"100", "opaque", ""} {
		require.NoError(t, replacement.persistStoreUpdate(resource(rejected, "snapshot")))
		assert.Equal(t, before, read(), "snapshot version %q must leave the persisted row intact", rejected)
	}

	require.NoError(t, replacement.persistStoreUpdate(resource("101", "snapshot")))
	recovered := read()
	assert.Equal(t, "kubernetes", recovered.Model)
	assert.Equal(t, "Registry ConfigMap", recovered.ComponentMetadata["displayName"])
	assert.Equal(t, "cached", recovered.ComponentMetadata["source"])
	resourceState := recovered
	resourceState.Model = before.Model
	resourceState.ComponentMetadata = before.ComponentMetadata
	assert.Equal(t, before, resourceState, "only derived registry fields may be refreshed")

	// A persisted model name alone does not establish that enrichment is complete.
	for _, tt := range []struct {
		name            string
		metadata        map[string]interface{}
		wantDescription string
	}{
		{name: "missing metadata", wantDescription: "Registry description"},
		{
			name: "missing display name",
			metadata: map[string]interface{}{
				"displayName":  "",
				"description":  "Cached description",
				"capabilities": map[string]interface{}{"connection": true},
			},
			wantDescription: "Cached description",
		},
	} {
		require.NoError(t, db.Model(&meshsyncmodel.KubernetesResource{}).Where("id = ?", initial.ID).
			Select("component_metadata").
			UpdateColumns(&meshsyncmodel.KubernetesResource{ComponentMetadata: tt.metadata}).Error)
		partial := read()
		require.Equal(t, "kubernetes", partial.Model)
		assert.Equal(t, tt.metadata, partial.ComponentMetadata, tt.name)

		require.NoError(t, replacement.persistStoreUpdate(resource("101", "snapshot")))
		recovered = read()
		assert.Equal(t, "Registry ConfigMap", recovered.ComponentMetadata["displayName"], tt.name)
		assert.Equal(t, tt.wantDescription, recovered.ComponentMetadata["description"], tt.name)
		assert.Equal(t, tt.metadata["capabilities"], recovered.ComponentMetadata["capabilities"], tt.name)
		resourceState = recovered
		resourceState.ComponentMetadata = partial.ComponentMetadata
		assert.Equal(t, partial, resourceState, tt.name)
	}

	require.NoError(t, db.Delete(&definition).Error)
	require.NoError(t, newHandler().persistStoreUpdate(resource("101", "snapshot")))
	assert.Equal(t, recovered, read(), "an equal replay must preserve existing enrichment")
}

// The registry's own "capabilities" must not erase the connection details
// MeshSync discovered, whichever path saves the resource.
func TestConnectionCapabilitiesSurviveRegistryMerge(t *testing.T) {
	resource := func(version string, metadata map[string]interface{}) *meshsyncmodel.KubernetesResource {
		return &meshsyncmodel.KubernetesResource{
			APIVersion: "v1", Kind: "Service", ClusterID: "cluster",
			ComponentMetadata: metadata,
			KubernetesResourceMeta: &meshsyncmodel.KubernetesResourceObjectMeta{
				Name: "prometheus", Namespace: "monitoring", UID: "uid", ResourceVersion: version,
			},
		}
	}
	discovered := func() map[string]interface{} {
		return map[string]interface{}{
			"capabilities": map[string]interface{}{
				"connection": true,
				"urls":       []interface{}{"http://10.0.0.1:9090"},
			},
		}
	}
	event := func(eventType meshkitBroker.EventType) func(*MeshsyncDataHandler, *meshsyncmodel.KubernetesResource) error {
		return func(mh *MeshsyncDataHandler, obj *meshsyncmodel.KubernetesResource) error {
			return mh.meshsyncEventsAccumulator(&meshkitBroker.Message{EventType: eventType, Object: obj})
		}
	}
	snapshot := (*MeshsyncDataHandler).persistStoreUpdate

	for _, tt := range []struct {
		name     string
		existing bool
		equal    bool
		stored   map[string]interface{}
		metadata map[string]interface{}
		save     func(*MeshsyncDataHandler, *meshsyncmodel.KubernetesResource) error
		want     interface{}
	}{
		{name: "add", metadata: discovered(), save: event(meshkitBroker.Add), want: discovered()["capabilities"]},
		{name: "add for a stored resource", existing: true, metadata: discovered(), save: event(meshkitBroker.Add), want: discovered()["capabilities"]},
		{name: "update", existing: true, metadata: discovered(), save: event(meshkitBroker.Update), want: discovered()["capabilities"]},
		{name: "snapshot of a new resource", metadata: discovered(), save: snapshot, want: discovered()["capabilities"]},
		{name: "snapshot of a changed resource", existing: true, metadata: discovered(), save: snapshot, want: discovered()["capabilities"]},
		{name: "equal snapshot restores discovered capabilities", existing: true, equal: true, metadata: discovered(), save: snapshot, want: discovered()["capabilities"]},
		{name: "equal snapshot with nothing discovered", existing: true, equal: true, save: snapshot},
		{name: "equal snapshot keeps stored connection capabilities", existing: true, equal: true,
			stored:   map[string]interface{}{ConnectionCapabilitiesKey: map[string]interface{}{"connection": false}},
			metadata: discovered(), save: snapshot, want: map[string]interface{}{"connection": false}},
		{name: "nothing discovered", save: event(meshkitBroker.Add)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db := newMeshSyncTestDB(t)
			require.NoError(t, db.AutoMigrate(&modelv1beta2.ModelDefinition{}, &component.ComponentDefinition{}))
			modelID := uuid.FromStringOrNil("11111111-1111-1111-1111-111111111111")
			require.NoError(t, db.Create(&modelv1beta2.ModelDefinition{ID: modelID, Name: "kubernetes"}).Error)
			require.NoError(t, db.Create(&component.ComponentDefinition{
				ID:           uuid.FromStringOrNil("22222222-2222-2222-2222-222222222222"),
				ModelID:      &modelID,
				Component:    component.Component{Kind: "Service", Version: "v1"},
				Capabilities: &[]capabilityv1beta1.Capability{{Kind: "action", DisplayName: "Connect"}},
			}).Error)
			handler := newTestMeshsyncHandler(t, nil, nil)
			handler.dbHandler = *db

			if tt.existing {
				require.NoError(t, handler.persistStoreUpdate(resource("101", tt.stored)))
			}
			version := "102"
			if tt.equal {
				version = "101"
			}
			require.NoError(t, tt.save(handler, resource(version, tt.metadata)))

			var stored meshsyncmodel.KubernetesResource
			require.NoError(t, db.First(&stored).Error)
			assert.Equal(t, tt.want, stored.ComponentMetadata[ConnectionCapabilitiesKey])
			assert.Len(t, stored.ComponentMetadata["capabilities"], 1, "the registry's list must be kept")
		})
	}
}
