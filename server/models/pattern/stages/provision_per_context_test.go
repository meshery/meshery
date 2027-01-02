package stages

import (
	"context"
	stderrors "errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	patterncore "github.com/meshery/meshery/server/models/pattern/core"
	"github.com/meshery/meshery/server/models/pattern/patterns"
	"github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	"github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1beta2/component"
	pattern "github.com/meshery/schemas/models/v1beta3/design"
)

type dispatchKey struct {
	component string
	contextID string
}

type perContextStubActionProvider struct {
	registry *registry.RegistryManager

	onProvision func(ccp CompConfigPair) ([]patterns.DeploymentMessagePerContext, error)

	mx         sync.Mutex
	dispatches []dispatchKey
	terminated error
}

func (s *perContextStubActionProvider) Terminate(err error) {
	s.mx.Lock()
	defer s.mx.Unlock()
	s.terminated = err
}

func (s *perContextStubActionProvider) Log(_ string) {}

func (s *perContextStubActionProvider) GetRegistry() *registry.RegistryManager { return s.registry }

func (s *perContextStubActionProvider) DryRun(_ []*component.ComponentDefinition) (map[string]map[string]patterncore.DryRunResponseWrapper, error) {
	return nil, nil
}

func (s *perContextStubActionProvider) Mutate(_ *pattern.PatternFile) {}

func (s *perContextStubActionProvider) Provision(ccp CompConfigPair) ([]patterns.DeploymentMessagePerContext, error) {
	s.mx.Lock()
	s.dispatches = append(s.dispatches, dispatchKey{
		component: ccp.Component.DisplayName,
		contextID: ccp.ContextID,
	})
	s.mx.Unlock()

	if s.onProvision != nil {
		return s.onProvision(ccp)
	}

	return []patterns.DeploymentMessagePerContext{
		{
			SystemName: ccp.ContextID,
			Summary: []patterns.DeploymentMessagePerComp{
				{
					CompName: ccp.Component.DisplayName,
					Success:  true,
					Message:  fmt.Sprintf("ok %s on %s", ccp.Component.DisplayName, ccp.ContextID),
				},
			},
		},
	}, nil
}

func (s *perContextStubActionProvider) count(comp, contextID string) int {
	s.mx.Lock()
	defer s.mx.Unlock()
	n := 0
	for _, d := range s.dispatches {
		if d.component == comp && d.contextID == contextID {
			n++
		}
	}
	return n
}

func (s *perContextStubActionProvider) orderForContext(contextID string) []string {
	s.mx.Lock()
	defer s.mx.Unlock()
	var out []string
	for _, d := range s.dispatches {
		if d.contextID == contextID {
			out = append(out, d.component)
		}
	}
	return out
}

func newPerContextStub(t *testing.T) *perContextStubActionProvider {
	t.Helper()
	base := newStubActionProvider(t)
	return &perContextStubActionProvider{registry: base.registry}
}

func runProvisionPerContext(
	t *testing.T,
	ctx context.Context,
	isDelete bool,
	act *perContextStubActionProvider,
	opts ProvisionOptions,
	components ...*component.ComponentDefinition,
) map[string][]patterns.DeploymentMessagePerContext {
	t.Helper()

	log, err := logger.New("provision-per-context-test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to build logger: %v", err)
	}

	design := pattern.PatternFile{
		ID:         uuid.Must(uuid.NewV4()),
		Name:       "provision-per-context-test",
		Version:    "1.0.0",
		Components: components,
	}

	names := map[string]string{}
	mapping := map[core.Uuid]component.ComponentDefinition{}
	for _, comp := range components {
		names[comp.ID.String()] = comp.DisplayName
		mapping[comp.ID] = *comp
	}

	data := &Data{
		Ctx:                           ctx,
		Pattern:                       &design,
		Other:                         map[string]interface{}{},
		DeclartionToDefinitionMapping: mapping,
	}

	ProvisionWithOptions(&stubInfoProvider{isDelete: isDelete}, act, log, opts)(data, nil, nil)

	reported := map[string][]patterns.DeploymentMessagePerContext{}
	data.Lock.Lock()
	defer data.Lock.Unlock()
	for key, value := range data.Other {
		id := key[:len(key)-len(ProvisionSuffixKey)]
		msgs, ok := value.([]patterns.DeploymentMessagePerContext)
		if !ok {
			t.Fatalf("data.Other[%q] holds %T, want []patterns.DeploymentMessagePerContext", key, value)
		}
		reported[names[id]] = msgs
	}
	return reported
}

func messageForContext(msgs []patterns.DeploymentMessagePerContext, contextID string) (patterns.DeploymentMessagePerContext, bool) {
	for _, m := range msgs {
		if m.SystemName == contextID {
			return m, true
		}
	}
	return patterns.DeploymentMessagePerContext{}, false
}

func TestProvisionPerContextDeploysHealthyClusterWhenDependencyFailsElsewhere(t *testing.T) {
	act := newPerContextStub(t)
	act.onProvision = func(ccp CompConfigPair) ([]patterns.DeploymentMessagePerContext, error) {
		ok := ccp.Component.DisplayName != "config" || ccp.ContextID != "cluster-b"
		return []patterns.DeploymentMessagePerContext{
			{
				SystemName: ccp.ContextID,
				Summary: []patterns.DeploymentMessagePerComp{
					{
						CompName: ccp.Component.DisplayName,
						Success:  ok,
						Message:  fmt.Sprintf("%s on %s: %v", ccp.Component.DisplayName, ccp.ContextID, ok),
					},
				},
			},
		}, nil
	}

	reported := runProvisionPerContext(t, context.Background(), false, act, ProvisionOptions{
		PerContextDependencies: true,
		ContextIDs:             []string{"cluster-a", "cluster-b"},
	},
		newDesignComponent("config"),
		newDesignComponent("web", "config"),
		newDesignComponent("unrelated"),
	)

	if got := act.count("web", "cluster-a"); got != 1 {
		t.Errorf("web dispatched on cluster-a %d times, want 1", got)
	}
	if got := act.count("web", "cluster-b"); got != 0 {
		t.Errorf("web dispatched on cluster-b %d times, want 0", got)
	}
	if got := act.count("unrelated", "cluster-a"); got != 1 {
		t.Errorf("unrelated dispatched on cluster-a %d times, want 1", got)
	}
	if got := act.count("unrelated", "cluster-b"); got != 1 {
		t.Errorf("unrelated dispatched on cluster-b %d times, want 1", got)
	}

	webB, ok := messageForContext(reported["web"], "cluster-b")
	if !ok {
		t.Fatalf("missing withheld outcome for web on cluster-b: %+v", reported["web"])
	}
	if len(webB.Summary) != 1 || webB.Summary[0].Success {
		t.Fatalf("expected failed withheld summary for web on cluster-b, got %+v", webB.Summary)
	}
	if got := errors.GetCode(webB.Summary[0].Error); got != ErrDependencyNotSatisfiedCode {
		t.Errorf("withheld error code = %s, want %s", got, ErrDependencyNotSatisfiedCode)
	}
	if !strings.Contains(webB.Summary[0].Message, "config") || !strings.Contains(webB.Summary[0].Message, "cluster-b") {
		t.Errorf("withheld message %q should name both dependency 'config' and context 'cluster-b'", webB.Summary[0].Message)
	}
}

func TestProvisionPerContextBlocksDownstreamDependentsOnlyOnAffectedContext(t *testing.T) {
	act := newPerContextStub(t)
	act.onProvision = func(ccp CompConfigPair) ([]patterns.DeploymentMessagePerContext, error) {
		ok := ccp.Component.DisplayName != "a" || ccp.ContextID != "cluster-b"
		return []patterns.DeploymentMessagePerContext{
			{
				SystemName: ccp.ContextID,
				Summary: []patterns.DeploymentMessagePerComp{
					{CompName: ccp.Component.DisplayName, Success: ok},
				},
			},
		}, nil
	}

	runProvisionPerContext(t, context.Background(), false, act, ProvisionOptions{
		PerContextDependencies: true,
		ContextIDs:             []string{"cluster-a", "cluster-b"},
	},
		newDesignComponent("a"),
		newDesignComponent("b", "a"),
		newDesignComponent("c", "b"),
	)

	for _, name := range []string{"a", "b", "c"} {
		if got := act.count(name, "cluster-a"); got != 1 {
			t.Errorf("%s on cluster-a dispatched %d times, want 1", name, got)
		}
	}
	for _, name := range []string{"b", "c"} {
		if got := act.count(name, "cluster-b"); got != 0 {
			t.Errorf("%s on cluster-b dispatched %d times, want 0", name, got)
		}
	}
}

func TestProvisionPerContextBlocksOnMissingOutcomeAndReadinessTimeout(t *testing.T) {
	t.Run("missing outcome blocks only affected context", func(t *testing.T) {
		act := newPerContextStub(t)
		act.onProvision = func(ccp CompConfigPair) ([]patterns.DeploymentMessagePerContext, error) {
			if ccp.Component.DisplayName == "config" && ccp.ContextID == "cluster-b" {
				return nil, nil
			}
			return []patterns.DeploymentMessagePerContext{
				{
					SystemName: ccp.ContextID,
					Summary:    []patterns.DeploymentMessagePerComp{{CompName: ccp.Component.DisplayName, Success: true}},
				},
			}, nil
		}

		reported := runProvisionPerContext(t, context.Background(), false, act, ProvisionOptions{
			PerContextDependencies: true,
			ContextIDs:             []string{"cluster-a", "cluster-b"},
		},
			newDesignComponent("config"),
			newDesignComponent("web", "config"),
		)

		if act.count("web", "cluster-a") != 1 || act.count("web", "cluster-b") != 0 {
			t.Fatalf("unexpected web dispatches: a=%d b=%d", act.count("web", "cluster-a"), act.count("web", "cluster-b"))
		}
		cfgB, ok := messageForContext(reported["config"], "cluster-b")
		if !ok || cfgB.Summary[0].Success {
			t.Fatalf("expected failed missing-outcome record for config on cluster-b, got %+v", cfgB)
		}
	})

	t.Run("readiness timeout blocks only affected context", func(t *testing.T) {
		act := newPerContextStub(t)
		act.onProvision = func(ccp CompConfigPair) ([]patterns.DeploymentMessagePerContext, error) {
			if ccp.Component.DisplayName == "config" && ccp.ContextID == "cluster-b" {
				return []patterns.DeploymentMessagePerContext{
					{
						SystemName: ccp.ContextID,
						Summary: []patterns.DeploymentMessagePerComp{
							{
								CompName: ccp.Component.DisplayName,
								Success:  false,
								Error:    context.DeadlineExceeded,
							},
						},
					},
				}, nil
			}
			return []patterns.DeploymentMessagePerContext{
				{
					SystemName: ccp.ContextID,
					Summary:    []patterns.DeploymentMessagePerComp{{CompName: ccp.Component.DisplayName, Success: true}},
				},
			}, nil
		}

		runProvisionPerContext(t, context.Background(), false, act, ProvisionOptions{
			PerContextDependencies: true,
			ContextIDs:             []string{"cluster-a", "cluster-b"},
		},
			newDesignComponent("config"),
			newDesignComponent("web", "config"),
		)

		if act.count("web", "cluster-a") != 1 || act.count("web", "cluster-b") != 0 {
			t.Fatalf("unexpected web dispatches: a=%d b=%d", act.count("web", "cluster-a"), act.count("web", "cluster-b"))
		}
	})
}

func TestProvisionPerContextIgnoresPrerequisiteFailure(t *testing.T) {
	act := newPerContextStub(t)
	act.onProvision = func(ccp CompConfigPair) ([]patterns.DeploymentMessagePerContext, error) {
		summary := []patterns.DeploymentMessagePerComp{}
		if ccp.Component.DisplayName == "config" && ccp.ContextID == "cluster-b" {
			summary = append(summary, patterns.DeploymentMessagePerComp{
				CompName:       "config",
				Success:        false,
				IsPrerequisite: true,
				Error:          stderrors.New("prereq failed"),
			})
		}
		summary = append(summary, patterns.DeploymentMessagePerComp{
			CompName: ccp.Component.DisplayName,
			Success:  true,
		})
		return []patterns.DeploymentMessagePerContext{{SystemName: ccp.ContextID, Summary: summary}}, nil
	}

	runProvisionPerContext(t, context.Background(), false, act, ProvisionOptions{
		PerContextDependencies: true,
		ContextIDs:             []string{"cluster-a", "cluster-b"},
	},
		newDesignComponent("config"),
		newDesignComponent("web", "config"),
	)

	if act.count("web", "cluster-a") != 1 || act.count("web", "cluster-b") != 1 {
		t.Fatalf("expected web deployed on both contexts despite prerequisite failure, got a=%d b=%d", act.count("web", "cluster-a"), act.count("web", "cluster-b"))
	}
}

func TestProvisionPerContextUndeployPreservesDependencyOnFailedContext(t *testing.T) {
	act := newPerContextStub(t)
	act.onProvision = func(ccp CompConfigPair) ([]patterns.DeploymentMessagePerContext, error) {
		ok := ccp.Component.DisplayName != "web" || ccp.ContextID != "cluster-b"
		return []patterns.DeploymentMessagePerContext{
			{
				SystemName: ccp.ContextID,
				Summary:    []patterns.DeploymentMessagePerComp{{CompName: ccp.Component.DisplayName, Success: ok}},
			},
		}, nil
	}

	reported := runProvisionPerContext(t, context.Background(), true, act, ProvisionOptions{
		PerContextDependencies: true,
		ContextIDs:             []string{"cluster-a", "cluster-b"},
	},
		newDesignComponent("config"),
		newDesignComponent("web", "config"),
	)

	orderA := act.orderForContext("cluster-a")
	if len(orderA) != 2 || orderA[0] != "web" || orderA[1] != "config" {
		t.Errorf("cluster-a undeploy order = %v, want [web config]", orderA)
	}
	if act.count("config", "cluster-b") != 0 {
		t.Errorf("config should not be deleted on cluster-b when web failed to delete there")
	}

	cfgB, ok := messageForContext(reported["config"], "cluster-b")
	if !ok || cfgB.Summary[0].Success {
		t.Fatalf("expected withheld outcome for config on cluster-b, got %+v", cfgB)
	}
	if !strings.Contains(cfgB.Summary[0].Message, "web") || !strings.Contains(cfgB.Summary[0].Message, "cluster-b") {
		t.Errorf("withheld message %q should name 'web' and 'cluster-b'", cfgB.Summary[0].Message)
	}
}

func TestProvisionPerContextCancellationRecordsUnstartedOutcomes(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	act := newPerContextStub(t)
	act.onProvision = func(ccp CompConfigPair) ([]patterns.DeploymentMessagePerContext, error) {
		if ccp.Component.DisplayName == "config" {
			cancel()
			return nil, ctx.Err()
		}
		return []patterns.DeploymentMessagePerContext{
			{
				SystemName: ccp.ContextID,
				Summary:    []patterns.DeploymentMessagePerComp{{CompName: ccp.Component.DisplayName, Success: true}},
			},
		}, nil
	}

	reported := runProvisionPerContext(t, ctx, false, act, ProvisionOptions{
		PerContextDependencies: true,
		ContextIDs:             []string{"cluster-a", "cluster-b"},
	},
		newDesignComponent("config"),
		newDesignComponent("web", "config"),
	)

	if !stderrors.Is(act.terminated, context.Canceled) {
		t.Errorf("terminated = %v, want context.Canceled", act.terminated)
	}
	for _, comp := range []string{"config", "web"} {
		for _, ctxID := range []string{"cluster-a", "cluster-b"} {
			if _, ok := messageForContext(reported[comp], ctxID); !ok {
				t.Errorf("missing outcome for (%s, %s) after cancellation", comp, ctxID)
			}
		}
	}
	if act.count("web", "cluster-a") != 0 || act.count("web", "cluster-b") != 0 {
		t.Errorf("web should not dispatch after cancellation")
	}
}

func TestProvisionPerContextHonorsSharedConcurrencyLimit(t *testing.T) {
	const limit = 2
	var inFlight atomic.Int32
	var maxInFlight atomic.Int32

	act := newPerContextStub(t)
	act.onProvision = func(ccp CompConfigPair) ([]patterns.DeploymentMessagePerContext, error) {
		cur := inFlight.Add(1)
		for {
			prev := maxInFlight.Load()
			if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
		time.Sleep(15 * time.Millisecond)
		inFlight.Add(-1)
		return []patterns.DeploymentMessagePerContext{
			{
				SystemName: ccp.ContextID,
				Summary:    []patterns.DeploymentMessagePerComp{{CompName: ccp.Component.DisplayName, Success: true}},
			},
		}, nil
	}

	runProvisionPerContext(t, context.Background(), false, act, ProvisionOptions{
		PerContextDependencies: true,
		ContextIDs:             []string{"cluster-a", "cluster-b"},
		ConcurrencyLimit:       limit,
	},
		newDesignComponent("c1"),
		newDesignComponent("c2"),
		newDesignComponent("c3"),
		newDesignComponent("c4"),
	)

	for _, comp := range []string{"c1", "c2", "c3", "c4"} {
		for _, ctxID := range []string{"cluster-a", "cluster-b"} {
			if got := act.count(comp, ctxID); got != 1 {
				t.Errorf("%s on %s dispatched %d times, want 1", comp, ctxID, got)
			}
		}
	}

	if got := maxInFlight.Load(); got > limit {
		t.Errorf("max concurrent dispatches across all contexts = %d, want <= %d", got, limit)
	}
}
