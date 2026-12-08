package models

import (
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gofrs/uuid"
	meshkitBroker "github.com/meshery/meshkit/broker"
	"github.com/meshery/meshkit/database"
	meshkitErrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/logger"
	meshsyncmodel "github.com/meshery/meshsync/pkg/model"
	"github.com/meshery/schemas/models/core"
	capabilityv1beta1 "github.com/meshery/schemas/models/v1beta1/capability"
	modelv1beta1 "github.com/meshery/schemas/models/v1beta1/model"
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

// subscriptionFailureBroker fails the subscription on one subject once, like a
// transient broker error. It closes attempted when that happens, so a test can
// act on the handler without racing the listener goroutine.
type subscriptionFailureBroker struct {
	testMeshsyncBroker
	failSubject string
	attempted   chan struct{}
	failed      bool
}

func (b *subscriptionFailureBroker) SubscribeWithChannel(subject, queue string, subscription chan *meshkitBroker.Message) error {
	if subject == b.failSubject {
		b.mu.Lock()
		fail := !b.failed
		b.failed = true
		b.mu.Unlock()
		if fail {
			close(b.attempted)
			return fmt.Errorf("nats: connection closed")
		}
	}
	return b.testMeshsyncBroker.SubscribeWithChannel(subject, queue, subscription)
}

// TestMeshsyncDataHandlerResumeSkipsAFailedSubscription: when a subscription
// fails, its listener exits, so a resume must not subscribe its channel:
// nothing reads it, and the broker would block on it once it fills.
func TestMeshsyncDataHandlerResumeSkipsAFailedSubscription(t *testing.T) {
	subjects := []string{meshsyncEventsSubject, MeshsyncStoreUpdatesSubject}
	for _, failSubject := range subjects {
		t.Run(failSubject, func(t *testing.T) {
			broker := &subscriptionFailureBroker{failSubject: failSubject, attempted: make(chan struct{})}
			handler := &MeshsyncDataHandler{
				broker:     broker,
				log:        &fakeMeshsyncLogger{},
				stopCh:     make(chan struct{}),
				stopOnce:   &sync.Once{},
				listenerWg: &sync.WaitGroup{},
			}
			if err := handler.Run(); err != nil {
				t.Fatalf("Run() returned error: %v", err)
			}
			defer handler.Stop()
			// Wait for the failed attempt, so the listener is not still starting
			// when the subscriptions are paused and resumed.
			<-broker.attempted

			handler.PauseSubscriptions()
			handler.ResumeSubscriptions()
			for _, subject := range subjects {
				want := 1
				if subject == failSubject {
					want = 0
				}
				if n := broker.subscriptionCount(subject); n != want {
					t.Fatalf("%d subscriptions on %s after a resume, want %d", n, subject, want)
				}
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

	subscribed := make(chan struct{})
	go handler.subscribeToMeshsyncEvents(subscribed)
	<-subscribed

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

	statusChan := make(chan bool)
	go handler.subsribeToStoreUpdates(statusChan)

	// Wait for subscription to establish
	<-statusChan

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

	statusChan := make(chan bool)
	go handler.subsribeToStoreUpdates(statusChan)

	// Wait for subscription to establish
	<-statusChan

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

func TestPersistStoreUpdatePreservesMeshSyncCapabilities(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to create in-memory database: %v", err)
	}

	if err := db.AutoMigrate(
		&modelv1beta1.ModelDefinition{},
		&component.ComponentDefinition{},
		&meshsyncmodel.KubernetesResource{},
		&meshsyncmodel.KubernetesResourceObjectMeta{},
		&meshsyncmodel.KubernetesKeyValue{},
		&meshsyncmodel.KubernetesResourceSpec{},
		&meshsyncmodel.KubernetesResourceStatus{},
	); err != nil {
		t.Fatalf("failed to migrate schema: %v", err)
	}

	modelID := uuid.FromStringOrNil("11111111-1111-1111-1111-111111111111")
	if err := db.Create(&modelv1beta1.ModelDefinition{ID: modelID, Name: "kubernetes"}).Error; err != nil {
		t.Fatalf("failed to create model definition: %v", err)
	}

	componentDef := component.ComponentDefinition{
		ID:      uuid.FromStringOrNil("22222222-2222-2222-2222-222222222222"),
		ModelID: &modelID,
		Component: component.Component{
			Kind:    "Service",
			Version: "v1",
		},
		Styles:       &core.ComponentStyles{SvgColor: "<svg></svg>"},
		Capabilities: &[]capabilityv1beta1.Capability{{Kind: "action", DisplayName: "Connect"}},
	}
	if err := db.Create(&componentDef).Error; err != nil {
		t.Fatalf("failed to create component definition: %v", err)
	}

	handler := &MeshsyncDataHandler{
		dbHandler: database.Handler{DB: db, Mutex: &sync.Mutex{}},
		log:       &fakeMeshsyncLogger{},
	}

	obj := &meshsyncmodel.KubernetesResource{
		APIVersion: "v1",
		Kind:       "Service",
		ClusterID:  "cluster-1",
		KubernetesResourceMeta: &meshsyncmodel.KubernetesResourceObjectMeta{
			Name:      "prometheus-service",
			Namespace: "monitoring",
		},
		ComponentMetadata: map[string]interface{}{
			"capabilities": map[string]interface{}{
				"connection": true,
				"urls":       []interface{}{"http://10.0.0.1:9090"},
			},
		},
	}

	if err := handler.persistStoreUpdate(obj); err != nil {
		t.Fatalf("persistStoreUpdate failed: %v", err)
	}

	assertPreserved := func(resourceID string, expectedURL string) {
		t.Helper()
		var stored meshsyncmodel.KubernetesResource
		if err := db.First(&stored, "id = ?", resourceID).Error; err != nil {
			t.Fatalf("failed to read stored resource: %v", err)
		}

		caps, ok := stored.ComponentMetadata["capabilities"].(map[string]interface{})
		if !ok {
			t.Fatalf("expected MeshSync capabilities map to be preserved, got %#v", stored.ComponentMetadata["capabilities"])
		}
		if conn, ok := caps["connection"].(bool); !ok || !conn {
			t.Fatalf("expected capabilities.connection=true to be preserved, got %#v", caps["connection"])
		}
		urls, ok := caps["urls"].([]interface{})
		if !ok || len(urls) != 1 || urls[0] != expectedURL {
			t.Fatalf("expected capabilities.urls to be preserved, got %#v", caps["urls"])
		}
		styles, ok := stored.ComponentMetadata["styles"].(map[string]interface{})
		if !ok || styles["svgColor"] != "<svg></svg>" {
			t.Fatalf("expected component styles from registry metadata, got %#v", stored.ComponentMetadata["styles"])
		}
	}

	assertPreserved(obj.ID, "http://10.0.0.1:9090")

	if err := handler.meshsyncEventsAccumulator(&meshkitBroker.Message{
		EventType: meshkitBroker.Update,
		Object: map[string]interface{}{
			"apiVersion": "v1",
			"kind":       "Service",
			"cluster_id": "cluster-1",
			"metadata": map[string]interface{}{
				"name":      "prometheus-service",
				"namespace": "monitoring",
			},
			"component_metadata": map[string]interface{}{
				"capabilities": map[string]interface{}{
					"connection": true,
					"urls":       []interface{}{"http://10.0.0.2:9090"},
				},
			},
		},
	}); err != nil {
		t.Fatalf("meshsyncEventsAccumulator Update failed: %v", err)
	}

	assertPreserved(obj.ID, "http://10.0.0.2:9090")

	if err := handler.meshsyncEventsAccumulator(&meshkitBroker.Message{
		EventType: meshkitBroker.Update,
		Object: map[string]interface{}{
			"apiVersion": "v1",
			"kind":       "Service",
			"cluster_id": "cluster-1",
			"metadata": map[string]interface{}{
				"name":      "prometheus-service",
				"namespace": "monitoring",
			},
			"component_metadata": map[string]interface{}{
				"capabilities": map[string]interface{}{
					"connection": false,
					"urls":       []interface{}{},
				},
			},
		},
	}); err != nil {
		t.Fatalf("meshsyncEventsAccumulator Update with placeholder capabilities failed: %v", err)
	}

	var stored meshsyncmodel.KubernetesResource
	if err := db.First(&stored, "id = ?", obj.ID).Error; err != nil {
		t.Fatalf("failed to read stored resource after placeholder update: %v", err)
	}
	caps, ok := stored.ComponentMetadata["capabilities"].([]interface{})
	if !ok || len(caps) != 1 {
		t.Fatalf("expected registry capabilities to replace placeholder discovery capabilities, got %#v", stored.ComponentMetadata["capabilities"])
	}
}

func TestMergeComponentMetadataCapabilities(t *testing.T) {
	registryCapabilities := []interface{}{
		map[string]interface{}{"kind": "action", "displayName": "Connect"},
	}
	meshSyncCapabilities := map[string]interface{}{
		"connection": true,
		"urls":       []interface{}{"http://10.0.0.1:9090"},
	}
	tests := []struct {
		name                 string
		existingMetadata     map[string]interface{}
		existingCapabilities interface{}
		includeCapabilities  bool
		wantCapabilities     interface{}
	}{
		{
			name:             "nil discovery metadata uses registry capabilities",
			existingMetadata: nil,
			wantCapabilities: registryCapabilities,
		},
		{
			name:             "missing discovery capabilities use registry capabilities",
			existingMetadata: map[string]interface{}{"styles": map[string]interface{}{"color": "discovery"}},
			wantCapabilities: registryCapabilities,
		},
		{
			name:                 "nil discovery capabilities use registry capabilities",
			existingCapabilities: nil,
			includeCapabilities:  true,
			wantCapabilities:     registryCapabilities,
		},
		{
			name:                 "empty discovery map uses registry capabilities",
			existingCapabilities: map[string]interface{}{},
			includeCapabilities:  true,
			wantCapabilities:     registryCapabilities,
		},
		{
			name:                 "empty discovery array uses registry capabilities",
			existingCapabilities: []interface{}{},
			includeCapabilities:  true,
			wantCapabilities:     registryCapabilities,
		},
		{
			name: "placeholder discovery fields use registry capabilities",
			existingCapabilities: map[string]interface{}{
				"urls": []interface{}{},
				"name": " ",
			},
			includeCapabilities: true,
			wantCapabilities:    registryCapabilities,
		},
		{
			name: "false connection placeholder uses registry capabilities",
			existingCapabilities: map[string]interface{}{
				"connection": false,
			},
			includeCapabilities: true,
			wantCapabilities:    registryCapabilities,
		},
		{
			name: "zero connection placeholder uses registry capabilities",
			existingCapabilities: map[string]interface{}{
				"connection": float64(0),
			},
			includeCapabilities: true,
			wantCapabilities:    registryCapabilities,
		},
		{
			name:                 "scalar positive integer uses registry capabilities",
			existingCapabilities: 1,
			includeCapabilities:  true,
			wantCapabilities:     registryCapabilities,
		},
		{
			name: "nested map without direct connection or urls uses registry capabilities",
			existingCapabilities: map[string]interface{}{
				"nested": map[string]interface{}{"connection": true},
			},
			includeCapabilities: true,
			wantCapabilities:    registryCapabilities,
		},
		{
			name:                 "populated discovery map is preserved",
			existingCapabilities: meshSyncCapabilities,
			includeCapabilities:  true,
			wantCapabilities:     meshSyncCapabilities,
		},
		{
			name: "valid discovery URL is preserved",
			existingCapabilities: map[string]interface{}{
				"urls": []interface{}{"http://10.0.0.1:9090"},
			},
			includeCapabilities: true,
			wantCapabilities: map[string]interface{}{
				"urls": []interface{}{"http://10.0.0.1:9090"},
			},
		},
		{
			name: "unrelated discovery metadata is preserved",
			existingMetadata: map[string]interface{}{
				"discoveryName": "prometheus",
				"capabilities":  map[string]interface{}{},
			},
			includeCapabilities: true,
			wantCapabilities:    registryCapabilities,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			existingMetadata := tt.existingMetadata
			if tt.includeCapabilities && existingMetadata == nil {
				existingMetadata = map[string]interface{}{"capabilities": tt.existingCapabilities}
			}

			merged := mergeComponentMetadata(existingMetadata, map[string]interface{}{
				"capabilities": registryCapabilities,
				"styles":       map[string]interface{}{"svgColor": "registry"},
			})

			assert.Equal(t, tt.wantCapabilities, merged["capabilities"])
			assert.Equal(t, map[string]interface{}{"svgColor": "registry"}, merged["styles"])
			if tt.name == "populated discovery map is preserved" || tt.name == "valid discovery URL is preserved" {
				assert.Equal(t, registryCapabilities, merged["registry_capabilities"])
			} else {
				assert.NotContains(t, merged, "registry_capabilities")
			}
			if tt.name == "unrelated discovery metadata is preserved" {
				assert.Equal(t, "prometheus", merged["discoveryName"])
			}
		})
	}
}
