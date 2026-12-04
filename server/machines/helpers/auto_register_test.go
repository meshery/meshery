package helpers

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	serverhelpers "github.com/meshery/meshery/server/helpers/utils"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/models/meshmodel/entity"
	meshsyncmodel "github.com/meshery/meshsync/pkg/model"
	"github.com/meshery/schemas/models/core"
	modelv1beta1 "github.com/meshery/schemas/models/v1beta1/model"
	"github.com/meshery/schemas/models/v1beta3/component"
)

// nonComponentEntity is an entity.Entity that is not a *component.ComponentDefinition.
type nonComponentEntity struct{}

func (nonComponentEntity) Type() entity.EntityType        { return entity.EntityType("non-component") }
func (nonComponentEntity) GetEntityDetail() string        { return "non-component" }
func (nonComponentEntity) GenerateID() (core.Uuid, error) { return core.Uuid{}, nil }
func (nonComponentEntity) GetID() core.Uuid               { return core.Uuid{} }
func (nonComponentEntity) Create(_ *database.Handler, _ core.Uuid) (core.Uuid, error) {
	return core.Uuid{}, nil
}

func connectionDef(name string) *component.ComponentDefinition {
	return &component.ComponentDefinition{
		DisplayName: core.InputString(name),
		Model:       &modelv1beta1.ModelDefinition{},
	}
}

func TestToConnectionDefinitions(t *testing.T) {
	tests := []struct {
		Name     string
		Entities []entity.Entity
		WantLen  int
	}{
		{
			Name:     "given no entities when converting then no definitions are returned",
			Entities: nil,
			WantLen:  0,
		},
		{
			Name: "given only connection definitions when converting then no phantom entries are returned",
			Entities: []entity.Entity{
				connectionDef("grafana"),
				connectionDef("prometheus"),
			},
			WantLen: 2,
		},
		{
			Name: "given a non component entity when converting then it is skipped",
			Entities: []entity.Entity{
				connectionDef("grafana"),
				nonComponentEntity{},
			},
			WantLen: 1,
		},
		{
			Name: "given a definition without a model when converting then it is skipped",
			Entities: []entity.Entity{
				connectionDef("grafana"),
				&component.ComponentDefinition{},
			},
			WantLen: 1,
		},
		{
			Name: "given a nil definition when converting then it is skipped",
			Entities: []entity.Entity{
				connectionDef("grafana"),
				// A typed nil pointer in an entity.Entity passes the type assertion with
				// ok == true, so the asserted pointer itself has to be checked for nil.
				(*component.ComponentDefinition)(nil),
			},
			WantLen: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			got := toConnectionDefinitions(tt.Entities)

			if len(got) != tt.WantLen {
				t.Fatalf("got %d connection definitions, want %d", len(got), tt.WantLen)
			}

			// getConnectionPayload dereferences Model, so any definition returned here with a
			// nil Model is the server crash reported in #20729.
			for i, def := range got {
				if def.Model == nil {
					t.Errorf("connection definition at index %d has a nil Model, getConnectionPayload would panic on it", i)
				}
			}
		})
	}
}

// TestProcessRegistrationNilHelper verifies that processRegistration does not panic when called on a nil helper.
func TestProcessRegistrationNilHelper(t *testing.T) {
	var arh *AutoRegistrationHelper
	arh.processRegistration()
}

func TestProcessRegistrationBoundedWorkersEmptyDefsAndStop(t *testing.T) {
	regCh := make(chan models.MeshSyncRegistrationData, 20)
	arh := NewAutoRegistrationHelper(nil, nil, nil, nil)
	arh.regChan = regCh
	arh.workerCount = 3

	var inFlight int32
	var maxInFlight int32
	var fetchCalls int32
	release := make(chan struct{})
	allWorkersBusy := make(chan struct{})
	var busyOnce sync.Once
	var releaseOnce sync.Once
	var closeRegOnce sync.Once

	t.Cleanup(func() {
		releaseOnce.Do(func() { close(release) })
		closeRegOnce.Do(func() { close(regCh) })
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = arh.Stop(cleanupCtx)
	})

	arh.fetchDefs = func(connType string) []component.ComponentDefinition {
		atomic.AddInt32(&fetchCalls, 1)
		cur := atomic.AddInt32(&inFlight, 1)
		for {
			prev := atomic.LoadInt32(&maxInFlight)
			if cur <= prev || atomic.CompareAndSwapInt32(&maxInFlight, prev, cur) {
				break
			}
		}
		if cur == 3 {
			busyOnce.Do(func() { close(allWorkersBusy) })
		}
		<-release
		atomic.AddInt32(&inFlight, -1)
		return nil
	}

	// Calling Start twice must remain idempotent via startOnce.
	arh.Start()
	arh.Start()

	feasibleItem := models.MeshSyncRegistrationData{
		Obj: meshsyncmodel.KubernetesResource{
			Kind: "Service",
			KubernetesResourceMeta: &meshsyncmodel.KubernetesResourceObjectMeta{
				Name: "prometheus-server",
			},
			ComponentMetadata: map[string]interface{}{
				"capabilities": map[string]interface{}{
					"connection": true,
					"urls":       []interface{}{},
				},
			},
		},
	}

	for i := 0; i < 12; i++ {
		regCh <- feasibleItem
	}

	select {
	case <-allWorkersBusy:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for bounded workers to saturate")
	}

	releaseOnce.Do(func() { close(release) })
	closeRegOnce.Do(func() { close(regCh) })

	stopCtx, cancelStop := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancelStop()
	if err := arh.Stop(stopCtx); err != nil {
		t.Fatalf("expected clean Stop drain, got: %v", err)
	}

	if got := atomic.LoadInt32(&maxInFlight); got != 3 {
		t.Fatalf("expected max in-flight workers == 3, got %d", got)
	}
	if got := atomic.LoadInt32(&fetchCalls); got != 12 {
		t.Fatalf("expected 12 fetch calls when returning empty defs, got %d", got)
	}
}

func TestAutoRegistrationHelperStopCancelsRemainingQueuedItems(t *testing.T) {
	regCh := make(chan models.MeshSyncRegistrationData, 10)
	arh := NewAutoRegistrationHelper(nil, nil, nil, nil)
	arh.regChan = regCh
	arh.workerCount = 1

	release := make(chan struct{})
	started := make(chan struct{})
	var startOnce sync.Once
	var releaseOnce sync.Once
	var closeRegOnce sync.Once
	var fetchCalls int32

	t.Cleanup(func() {
		releaseOnce.Do(func() { close(release) })
		closeRegOnce.Do(func() { close(regCh) })
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = arh.Stop(cleanupCtx)
	})

	arh.fetchDefs = func(string) []component.ComponentDefinition {
		atomic.AddInt32(&fetchCalls, 1)
		startOnce.Do(func() { close(started) })
		<-release
		return nil
	}

	arh.Start()

	item := models.MeshSyncRegistrationData{
		Obj: meshsyncmodel.KubernetesResource{
			Kind: "Service",
			KubernetesResourceMeta: &meshsyncmodel.KubernetesResourceObjectMeta{
				Name: "prometheus-server",
			},
			ComponentMetadata: map[string]interface{}{
				"capabilities": map[string]interface{}{
					"connection": true,
					"urls":       []interface{}{},
				},
			},
		},
	}
	for i := 0; i < 5; i++ {
		regCh <- item
	}

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for worker to start first item")
	}

	shortCtx, cancelShort := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancelShort()
	if err := arh.Stop(shortCtx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded while worker blocked, got: %v", err)
	}

	releaseOnce.Do(func() { close(release) })
	closeRegOnce.Do(func() { close(regCh) })

	drainCtx, cancelDrain := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancelDrain()
	if err := arh.Stop(drainCtx); err != nil {
		t.Fatalf("expected Stop after release to succeed, got: %v", err)
	}
	if got := atomic.LoadInt32(&fetchCalls); got != 1 {
		t.Fatalf("expected remaining queued items to be skipped after Stop cancellation, got %d fetch calls", got)
	}
}

func TestAutoRegistrationHelperStopNilAndUnstarted(t *testing.T) {
	var nilARH *AutoRegistrationHelper
	if err := nilARH.Stop(context.Background()); err != nil {
		t.Fatalf("expected nil helper Stop to return nil, got %v", err)
	}

	unstarted := NewAutoRegistrationHelper(nil, nil, nil, nil)
	if err := unstarted.Stop(context.Background()); err != nil {
		t.Fatalf("expected unstarted helper Stop to return nil, got %v", err)
	}
}

func TestGetConnectionDefinitionsCachesNonEmptyResultsConcurrently(t *testing.T) {
	arh := NewAutoRegistrationHelper(nil, nil, nil, nil)
	var calls int32
	// Pre-seed one concurrent call, then hammer with parallel readers under -race.
	arh.fetchDefs = func(connType string) []component.ComponentDefinition {
		atomic.AddInt32(&calls, 1)
		return []component.ComponentDefinition{*connectionDef(connType)}
	}

	if defs := arh.getConnectionDefinitions("prometheus"); len(defs) != 1 {
		t.Fatalf("expected 1 definition, got %d", len(defs))
	}

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defs := arh.getConnectionDefinitions("prometheus")
			if len(defs) != 1 {
				t.Errorf("expected 1 definition, got %d", len(defs))
			}
		}()
	}
	wg.Wait()
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("expected fetchDefs to be called once due to cache, got %d", got)
	}
}

func TestGetTypeOfConnectionNilGuards(t *testing.T) {
	if got := getTypeOfConnection(nil); got != "" {
		t.Fatalf("expected empty string for nil obj, got %q", got)
	}
	if got := getTypeOfConnection(&meshsyncmodel.KubernetesResource{Kind: "Service"}); got != "" {
		t.Fatalf("expected empty string for nil KubernetesResourceMeta, got %q", got)
	}
}

func TestHandleRegistrationSafelyRecoversPanicWithNilLogger(t *testing.T) {
	arh := NewAutoRegistrationHelper(nil, nil, nil, nil)
	arh.fetchDefs = func(string) []component.ComponentDefinition {
		panic("boom")
	}

	item := models.MeshSyncRegistrationData{
		Obj: meshsyncmodel.KubernetesResource{
			Kind: "Service",
			KubernetesResourceMeta: &meshsyncmodel.KubernetesResourceObjectMeta{
				Name: "grafana",
			},
			ComponentMetadata: map[string]interface{}{
				"capabilities": map[string]interface{}{
					"connection": true,
				},
			},
		},
	}
	before := serverhelpers.RecoveredPanicCounts()["auto-registration"]
	// Must recover without panicking even when arh.log is nil.
	arh.handleRegistrationSafely(nil, item)
	if got := serverhelpers.RecoveredPanicCounts()["auto-registration"]; got != before+1 {
		t.Fatalf("expected auto-registration recovered panic count to increment from %d to %d, got %d", before, before+1, got)
	}
}
