package models

import (
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	broker "github.com/meshery/meshkit/broker"
	meshsyncmodel "github.com/meshery/meshsync/pkg/model"
)

func TestMeshsyncConcurrentPauseAndRegistration(t *testing.T) {
	const iterations = 20

	testBroker := &testMeshsyncBroker{}
	mh := newTestMeshsyncHandler(t, testBroker, nil)
	mh.dbHandler.Mutex = &sync.Mutex{}

	db := mh.dbHandler.DB
	if err := db.AutoMigrate(
		&meshsyncmodel.KubernetesResource{},
		&meshsyncmodel.KubernetesResourceObjectMeta{},
		&meshsyncmodel.KubernetesKeyValue{},
		&meshsyncmodel.KubernetesResourceSpec{},
		&meshsyncmodel.KubernetesResourceStatus{},
	); err != nil {
		t.Fatalf("migration failed: %v", err)
	}
	queue := GetMeshSyncRegistrationQueue()

	makeResource := func(kind, name string) meshsyncmodel.KubernetesResource {
		return meshsyncmodel.KubernetesResource{
			APIVersion: "v1",
			Kind:       kind,
			ClusterID:  "race-test-cluster",
			KubernetesResourceMeta: &meshsyncmodel.KubernetesResourceObjectMeta{
				Name:      name,
				Namespace: "default",
			},
		}
	}

	registrationsDone := make(chan struct{})
	pauseDone := make(chan struct{})
	consumerDone := make(chan error, 1)
	consumerExited := make(chan struct{})

	var stopOnce sync.Once
	stopPause := func() {
		stopOnce.Do(func() {
			close(registrationsDone)
		})
	}
	defer stopPause()

	consumerStop := make(chan struct{})
	defer close(consumerStop)

	go func() {
		defer close(pauseDone)
		for {
			select {
			case <-registrationsDone:
				return
			default:
				mh.PauseSubscriptions()
				mh.ResumeSubscriptions()
				runtime.Gosched()
			}
		}
	}()
	go func() {
		defer close(consumerExited)
		counts := map[string]int{}
		// The consumer drains registrations concurrently with the producer.
		// This keeps the bounded queue from filling during the test; Send is
		// non-blocking and drops registrations when the queue is full.
		timer := time.NewTimer(10 * time.Second)
		defer timer.Stop()

		for counts["Pod"] < iterations || counts["Service"] < iterations {
			select {
			case item := <-queue.RegChan:
				if item.Obj.KubernetesResourceMeta == nil {
					continue
				}

				name := item.Obj.KubernetesResourceMeta.Name

				switch {
				case item.Obj.Kind == "Pod" && strings.HasPrefix(name, "event-"):
					counts["Pod"]++

				case item.Obj.Kind == "Service" && strings.HasPrefix(name, "store-"):
					counts["Service"]++
				}

			case <-timer.C:
				consumerDone <- fmt.Errorf(
					"timeout: Pod=%d Service=%d",
					counts["Pod"], counts["Service"],
				)
				return

			case <-consumerStop:
				return
			}
		}

		consumerDone <- nil
	}()
	// Remove registrations left by this test so they do not affect
	// subsequent tests that use the process-wide registration queue.
	t.Cleanup(func() {
		<-consumerExited

		queue.mu.Lock()
		defer queue.mu.Unlock()

		var unrelated []MeshSyncRegistrationData

		for len(queue.RegChan) > 0 {
			item := <-queue.RegChan

			if item.Obj.KubernetesResourceMeta == nil {
				unrelated = append(unrelated, item)
				continue
			}

			name := item.Obj.KubernetesResourceMeta.Name

			isTestRegistration :=
				(item.Obj.Kind == "Pod" && strings.HasPrefix(name, "event-")) ||
					(item.Obj.Kind == "Service" && strings.HasPrefix(name, "store-"))

			if !isTestRegistration {
				unrelated = append(unrelated, item)
			}
		}

		for _, item := range unrelated {
			queue.RegChan <- item
		}
	})

	for i := 0; i < iterations; i++ {
		eventResource := makeResource("Pod", fmt.Sprintf("event-%d", i))
		event := &broker.Message{
			EventType: broker.Add,
			Object:    eventResource,
		}

		if err := mh.meshsyncEventsAccumulator(event); err != nil {
			t.Fatalf("event iteration %d: %v", i, err)
		}

		storeResource := makeResource("Service", fmt.Sprintf("store-%d", i))
		if err := mh.persistStoreUpdate(&storeResource); err != nil {
			t.Fatalf("store iteration %d: %v", i, err)
		}

		runtime.Gosched()
	}

	stopPause()
	<-pauseDone

	if err := <-consumerDone; err != nil {
		t.Fatal(err)
	}
}
