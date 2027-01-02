package kubernetes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/schemas/models/core"
	"github.com/spf13/viper"
)

func TestRegisterAction_NilK8sCompRegHelperDoesNotPanic(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/livez" {
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}

	clusterID := core.Uuid(uuid.Must(uuid.NewV4()))
	m := &MachineCtx{
		K8sContext: buildCtx("conn-1", server.URL, "token-1", clusterID),
		log:        log,
	}

	sysID := core.Uuid(uuid.Must(uuid.NewV4()))
	ctx := context.WithValue(context.Background(), models.UserCtxKey, &models.User{ID: core.Uuid(uuid.Must(uuid.NewV4()))})
	ctx = context.WithValue(ctx, models.SystemIDKey, &sysID)

	nextEvt, evt, execErr := (&RegisterAction{}).Execute(ctx, m, nil)
	if execErr != nil {
		t.Fatalf("RegisterAction.Execute returned error: %v", execErr)
	}
	if evt != nil {
		t.Fatalf("expected nil event on success, got %+v", evt)
	}
	if nextEvt != machines.Connect {
		t.Fatalf("next event = %v, want %v", nextEvt, machines.Connect)
	}
}

func TestRegisterAction_ConcurrentRefreshDoesNotRace(t *testing.T) {
	prevSkipSet := viper.IsSet("SKIP_COMP_GEN")
	prevSkip := viper.GetBool("SKIP_COMP_GEN")
	viper.Set("SKIP_COMP_GEN", true)
	t.Cleanup(func() {
		if prevSkipSet {
			viper.Set("SKIP_COMP_GEN", prevSkip)
			return
		}
		viper.Set("SKIP_COMP_GEN", nil)
	})

	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}

	var pingOnce sync.Once
	inPing := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/livez" {
			pingOnce.Do(func() { close(inPing) })
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	oldClusterID := core.Uuid(uuid.Must(uuid.NewV4()))
	newClusterID := core.Uuid(uuid.Must(uuid.NewV4()))
	initialCtx := buildCtx("conn-1", server.URL, "token-old", oldClusterID)
	regHelper := models.NewComponentsRegistrationHelper(log)

	m := &MachineCtx{
		K8sContext:       initialCtx,
		K8sCompRegHelper: regHelper,
		log:              log,
	}

	sysID := core.Uuid(uuid.Must(uuid.NewV4()))
	ctx := context.WithValue(context.Background(), models.UserCtxKey, &models.User{ID: core.Uuid(uuid.Must(uuid.NewV4()))})
	ctx = context.WithValue(ctx, models.SystemIDKey, &sysID)

	stopRefresh := make(chan struct{})
	refreshed := make(chan struct{})
	var refreshOnce sync.Once
	var refreshWg sync.WaitGroup
	refreshWg.Add(1)
	go func() {
		defer refreshWg.Done()
		select {
		case <-inPing:
		case <-stopRefresh:
			return
		}
		for i := 0; ; i++ {
			select {
			case <-stopRefresh:
				return
			default:
			}
			tok := "token-a"
			cid := oldClusterID
			if i%2 == 0 {
				tok = "token-b"
				cid = newClusterID
			}
			if changed, err := m.RefreshK8sContext(buildCtx("conn-1", server.URL, tok, cid), events.NewEvent(), log); err == nil && changed {
				refreshOnce.Do(func() { close(refreshed) })
			}
		}
	}()

	var nextEvt machines.EventType
	var execErr error
	deadline := time.Now().Add(5 * time.Second)
	for i := 0; ; i++ {
		nextEvt, _, execErr = (&RegisterAction{}).Execute(ctx, m, nil)
		if execErr != nil || nextEvt != machines.Connect {
			break
		}
		select {
		case <-refreshed:
			if i >= 20 {
				goto done
			}
		default:
			if time.Now().After(deadline) {
				close(stopRefresh)
				refreshWg.Wait()
				t.Fatal("timed out waiting for RefreshK8sContext to overlap Execute")
			}
		}
	}
done:
	close(stopRefresh)
	refreshWg.Wait()

	if execErr != nil {
		t.Fatalf("RegisterAction.Execute returned error: %v", execErr)
	}
	if nextEvt != machines.Connect {
		t.Fatalf("next event = %v, want %v", nextEvt, machines.Connect)
	}
	if status, ok := regHelper.GetContextRegistrationStatus(initialCtx.ID); ok && status != models.NotRegistered {
		t.Fatalf("registration status = (%v, %v), want (%v, true) or removed (false)", status, ok, models.NotRegistered)
	}
}

func TestRegisterAction_UnreachableClusterReturnsNotFound(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()

	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}

	clusterID := core.Uuid(uuid.Must(uuid.NewV4()))
	m := &MachineCtx{
		K8sContext: buildCtx("conn-1", server.URL, "token-1", clusterID),
		log:        log,
	}

	sysID := core.Uuid(uuid.Must(uuid.NewV4()))
	ctx := context.WithValue(context.Background(), models.UserCtxKey, &models.User{ID: core.Uuid(uuid.Must(uuid.NewV4()))})
	ctx = context.WithValue(ctx, models.SystemIDKey, &sysID)

	nextEvt, evt, execErr := (&RegisterAction{}).Execute(ctx, m, nil)
	if execErr == nil {
		t.Fatal("expected error for unreachable cluster")
	}
	if nextEvt != machines.NotFound {
		t.Fatalf("next event = %v, want %v", nextEvt, machines.NotFound)
	}
	if evt == nil || evt.Severity != events.Error {
		t.Fatalf("expected error severity event, got %+v", evt)
	}
}
