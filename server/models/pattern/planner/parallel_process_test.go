package planner

import (
	"context"
	"fmt"
	"math/rand"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/v1beta2/component"
	pattern "github.com/meshery/schemas/models/v1beta3/design"
)

// TestParallelProcess_HighConcurrencyFanIn verifies that a dependent node
// with a large number of upstream prerequisites receives all completion signals
// concurrently without channel buffer stalls or lock contention.
func TestParallelProcess_HighConcurrencyFanIn(t *testing.T) {
	const numPrereqs = 20
	prereqNames := make([]string, numPrereqs)
	components := make([]*component.ComponentDefinition, 0, numPrereqs+1)

	for i := 0; i < numPrereqs; i++ {
		name := fmt.Sprintf("prereq-%d", i)
		prereqNames[i] = name
		components = append(components, newComponent(name))
	}

	target := newComponent("target", prereqNames...)
	components = append(components, target)

	design := newDesign("fan-in", components...)
	plan, err := CreatePlan(design, nil, false)
	if err != nil {
		t.Fatalf("CreatePlan() returned an unexpected error: %v", err)
	}

	feasible, err := plan.IsFeasible()
	if err != nil || !feasible {
		t.Fatalf("Plan.IsFeasible() = (%v, %v), want (true, nil)", feasible, err)
	}

	var prereqCompletedCount int64
	var targetExecuted int64
	var targetSawAllPrereqs bool

	done := make(chan error, 1)
	go func() {
		done <- plan.Execute(
			context.Background(),
			func(_ context.Context, id string, comp component.ComponentDefinition) bool {
				if comp.DisplayName == "target" {
					completed := atomic.LoadInt64(&prereqCompletedCount)
					if completed == int64(numPrereqs) {
						targetSawAllPrereqs = true
					}
					atomic.AddInt64(&targetExecuted, 1)
					return true
				}

				// Simulate variable async work duration
				time.Sleep(time.Duration(1+rand.Intn(5)) * time.Millisecond)
				atomic.AddInt64(&prereqCompletedCount, 1)
				return true
			},
			func(string, component.ComponentDefinition, string) {},
			testLogger(t),
		)
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Plan.Execute() returned an unexpected error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Plan.Execute() timed out; channel buffer stall or deadlock during fan-in")
	}

	if atomic.LoadInt64(&targetExecuted) != 1 {
		t.Errorf("target executed %d times, want 1", targetExecuted)
	}
	if !targetSawAllPrereqs {
		t.Errorf("target executed before all %d prerequisites completed", numPrereqs)
	}
}

// TestParallelProcess_DiamondTopology verifies that parallel branch execution
// correctly converges at the sink node.
func TestParallelProcess_DiamondTopology(t *testing.T) {
	root := newComponent("root")
	branchA := newComponent("branchA", "root")
	branchB := newComponent("branchB", "root")
	sink := newComponent("sink", "branchA", "branchB")

	design := newDesign("diamond", root, branchA, branchB, sink)
	plan, err := CreatePlan(design, nil, false)
	if err != nil {
		t.Fatalf("CreatePlan() returned an unexpected error: %v", err)
	}

	var mx sync.Mutex
	dispatched := []string{}

	done := make(chan error, 1)
	go func() {
		done <- plan.Execute(
			context.Background(),
			func(_ context.Context, id string, comp component.ComponentDefinition) bool {
				mx.Lock()
				dispatched = append(dispatched, comp.DisplayName)
				mx.Unlock()
				time.Sleep(2 * time.Millisecond)
				return true
			},
			func(string, component.ComponentDefinition, string) {},
			testLogger(t),
		)
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Plan.Execute() returned an unexpected error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Plan.Execute() timed out on diamond topology")
	}

	if len(dispatched) != 4 {
		t.Fatalf("dispatched %v, want 4 components", dispatched)
	}

	rootIdx := indexOf(dispatched, "root")
	aIdx := indexOf(dispatched, "branchA")
	bIdx := indexOf(dispatched, "branchB")
	sinkIdx := indexOf(dispatched, "sink")

	if rootIdx > aIdx || rootIdx > bIdx {
		t.Errorf("root must execute before branches, got order: %v", dispatched)
	}
	if aIdx > sinkIdx || bIdx > sinkIdx {
		t.Errorf("both branches must execute before sink, got order: %v", dispatched)
	}
}

// TestParallelProcess_MultiDependentFanOutNonBlocking tests that an upstream node
// with multiple downstream dependents sends signals concurrently without blocking.
func TestParallelProcess_MultiDependentFanOutNonBlocking(t *testing.T) {
	producer := newComponent("producer")
	const numConsumers = 10
	components := []*component.ComponentDefinition{producer}

	for i := 0; i < numConsumers; i++ {
		consumer := newComponent(fmt.Sprintf("consumer-%d", i), "producer")
		components = append(components, consumer)
	}

	design := newDesign("fan-out", components...)
	plan, err := CreatePlan(design, nil, false)
	if err != nil {
		t.Fatalf("CreatePlan() returned an unexpected error: %v", err)
	}

	var consumersExecuted int64
	done := make(chan error, 1)
	go func() {
		done <- plan.Execute(
			context.Background(),
			func(_ context.Context, id string, comp component.ComponentDefinition) bool {
				if comp.DisplayName != "producer" {
					atomic.AddInt64(&consumersExecuted, 1)
				}
				return true
			},
			func(string, component.ComponentDefinition, string) {},
			testLogger(t),
		)
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Plan.Execute() returned an unexpected error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Plan.Execute() timed out during fan-out dispatch")
	}

	if consumersExecuted != numConsumers {
		t.Errorf("executed %d consumers, want %d", consumersExecuted, numConsumers)
	}
}

// TestPlanExecute_RejectsCyclicDependency verifies that Plan.Execute self-guards
// against cyclic plans and returns ErrCyclicDependency immediately without hanging.
func TestPlanExecute_RejectsCyclicDependency(t *testing.T) {
	g := NewGraph()
	aID := uuid.Must(uuid.NewV4()).String()
	bID := uuid.Must(uuid.NewV4()).String()

	g.AddNode(aID, component.ComponentDefinition{DisplayName: "frontend"})
	g.AddNode(bID, component.ComponentDefinition{DisplayName: "backend"})
	g.AddEdge(aID, bID)
	g.AddEdge(bID, aID) // Cycle

	plan := &Plan{
		Data: pattern.PatternFile{
			Name: "cyclic-plan",
		},
		Graph: g,
	}

	done := make(chan error, 1)
	go func() {
		done <- plan.Execute(
			context.Background(),
			func(_ context.Context, _ string, _ component.ComponentDefinition) bool { return true },
			func(string, component.ComponentDefinition, string) {},
			testLogger(t),
		)
	}()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Plan.Execute() expected error for cyclic graph, got nil")
		}
		if got := errors.GetCode(err); got != ErrCyclicDependencyCode {
			t.Errorf("Plan.Execute() error code = %s, want %s", got, ErrCyclicDependencyCode)
		}
		// The message must name the components in readable form, not raw UUIDs,
		// so the user can tell which dependency to remove.
		msg := errors.GetLDescription(err)
		for _, name := range []string{"frontend", "backend"} {
			if !strings.Contains(msg, name) {
				t.Errorf("Plan.Execute() error = %q, want it to name component %q", msg, name)
			}
		}
		for _, id := range []string{aID, bID} {
			if strings.Contains(msg, id) {
				t.Errorf("Plan.Execute() error = %q, should not expose raw node ID %q", msg, id)
			}
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Plan.Execute() hung indefinitely on cyclic dependency; missing cycle defense")
	}
}

// TestParallelProcess_MixedOutcomesWithManyPrereqs verifies that when multiple
// upstream prerequisites fail and succeed concurrently, the dependent is withheld
// and all channels drain properly without blocking senders.
func TestParallelProcess_MixedOutcomesWithManyPrereqs(t *testing.T) {
	const numPrereqs = 8
	prereqNames := make([]string, numPrereqs)
	components := make([]*component.ComponentDefinition, 0, numPrereqs+1)

	for i := 0; i < numPrereqs; i++ {
		name := fmt.Sprintf("p-%d", i)
		prereqNames[i] = name
		components = append(components, newComponent(name))
	}

	target := newComponent("target", prereqNames...)
	components = append(components, target)

	design := newDesign("mixed-fan-in", components...)
	plan, err := CreatePlan(design, nil, false)
	if err != nil {
		t.Fatalf("CreatePlan() returned unexpected error: %v", err)
	}

	var targetVisited bool
	var targetWithheld bool
	var failedDepReported string
	var mx sync.Mutex

	// Make odd prerequisites fail, even prerequisites succeed
	done := make(chan error, 1)
	go func() {
		done <- plan.Execute(
			context.Background(),
			func(_ context.Context, id string, comp component.ComponentDefinition) bool {
				mx.Lock()
				defer mx.Unlock()

				if comp.DisplayName == "target" {
					targetVisited = true
					return true
				}

				var idx int
				_, _ = fmt.Sscanf(comp.DisplayName, "p-%d", &idx)
				return idx%2 == 0
			},
			func(id string, comp component.ComponentDefinition, failedDep string) {
				mx.Lock()
				defer mx.Unlock()
				if comp.DisplayName == "target" {
					targetWithheld = true
					failedDepReported = failedDep
				}
			},
			testLogger(t),
		)
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Plan.Execute() returned unexpected error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Plan.Execute() timed out during mixed outcome fan-in")
	}

	mx.Lock()
	defer mx.Unlock()

	if targetVisited {
		t.Error("target was visited, want it withheld because prerequisites failed")
	}
	if !targetWithheld {
		t.Error("target was not reported as withheld")
	}
	if failedDepReported == "" {
		t.Error("target did not record which dependency failed")
	}
}

// TestParallelProcess_PanicInPrerequisiteDoesNotDeadlockDependents verifies that when
// a prerequisite node panics during visitor execution, downstream dependents are
// not permanently starved on channel reads, and the plan execution does not deadlock.
func TestParallelProcess_PanicInPrerequisiteDoesNotDeadlockDependents(t *testing.T) {
	prereq := newComponent("prereq")
	dependent := newComponent("dependent", "prereq")

	design := newDesign("panic-recovery", prereq, dependent)
	plan, err := CreatePlan(design, nil, false)
	if err != nil {
		t.Fatalf("CreatePlan() returned unexpected error: %v", err)
	}

	var (
		mu                sync.Mutex
		dependentVisited  bool
		dependentWithheld bool
		reportedDep       string
	)

	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() {
			_ = recover()
		}()
		_ = plan.Execute(
			context.Background(),
			func(_ context.Context, id string, comp component.ComponentDefinition) bool {
				if comp.DisplayName == "prereq" {
					panic("simulated fatal panic in component visitor")
				}
				mu.Lock()
				if comp.DisplayName == "dependent" {
					dependentVisited = true
				}
				mu.Unlock()
				return true
			},
			func(id string, comp component.ComponentDefinition, failedDep string) {
				mu.Lock()
				if comp.DisplayName == "dependent" {
					dependentWithheld = true
					reportedDep = failedDep
				}
				mu.Unlock()
			},
			testLogger(t),
		)
	}()

	select {
	case <-done:
		// Plan execution completed without deadlocking
	case <-time.After(2 * time.Second):
		t.Fatal("Plan.Execute() deadlocked; prerequisite panic bypassed signal propagation, permanently wedging dependent channel reads")
	}

	mu.Lock()
	defer mu.Unlock()

	if dependentVisited {
		t.Error("dependent node was visited despite prerequisite panic")
	}
	if !dependentWithheld {
		t.Error("dependent node was not marked as withheld following prerequisite panic")
	}
	if reportedDep != prereq.ID.String() {
		t.Errorf("dependent reported failed dependency %q, want %q", reportedDep, prereq.ID.String())
	}
}

// TestParallelProcess_PanicInMiddleOfDeepChainPropagatesWithholding verifies that when
// a middle node in a multi-hop dependency chain panics (A -> B -> C -> D, B panics),
// subsequent nodes C and D are sequentially withheld without deadlock or starvation.
func TestParallelProcess_PanicInMiddleOfDeepChainPropagatesWithholding(t *testing.T) {
	nodeA := newComponent("nodeA")
	nodeB := newComponent("nodeB", "nodeA")
	nodeC := newComponent("nodeC", "nodeB")
	nodeD := newComponent("nodeD", "nodeC")

	design := newDesign("deep-chain-panic", nodeA, nodeB, nodeC, nodeD)
	plan, err := CreatePlan(design, nil, false)
	if err != nil {
		t.Fatalf("CreatePlan() returned unexpected error: %v", err)
	}

	var (
		mu         sync.Mutex
		aVisited   bool
		cVisited   bool
		dVisited   bool
		cWithheld  bool
		dWithheld  bool
		cFailedDep string
		dFailedDep string
	)

	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() {
			_ = recover()
		}()
		_ = plan.Execute(
			context.Background(),
			func(_ context.Context, id string, comp component.ComponentDefinition) bool {
				mu.Lock()
				defer mu.Unlock()
				switch comp.DisplayName {
				case "nodeA":
					aVisited = true
					return true
				case "nodeB":
					panic("simulated fatal panic in nodeB")
				case "nodeC":
					cVisited = true
					return true
				case "nodeD":
					dVisited = true
					return true
				}
				return true
			},
			func(id string, comp component.ComponentDefinition, failedDep string) {
				mu.Lock()
				defer mu.Unlock()
				switch comp.DisplayName {
				case "nodeC":
					cWithheld = true
					cFailedDep = failedDep
				case "nodeD":
					dWithheld = true
					dFailedDep = failedDep
				}
			},
			testLogger(t),
		)
	}()

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Plan.Execute() deadlocked; panic in middle of deep chain hung downstream nodes")
	}

	mu.Lock()
	defer mu.Unlock()

	if !aVisited {
		t.Error("nodeA was not visited, want it visited before nodeB")
	}
	if cVisited {
		t.Error("nodeC was visited, want it withheld because nodeB panicked")
	}
	if dVisited {
		t.Error("nodeD was visited, want it withheld because nodeC was withheld")
	}
	if !cWithheld || cFailedDep != nodeB.ID.String() {
		t.Errorf("nodeC withheld=%v, failedDep=%q, want true and %q", cWithheld, cFailedDep, nodeB.ID.String())
	}
	if !dWithheld || dFailedDep != nodeC.ID.String() {
		t.Errorf("nodeD withheld=%v, failedDep=%q, want true and %q", dWithheld, dFailedDep, nodeC.ID.String())
	}
}

// TestParallelProcess_DiamondTopologyPanicOneBranchWithholdsSink verifies that in a diamond
// DAG (Root -> BranchA, BranchB -> Sink), when BranchA panics while BranchB succeeds,
// the Sink receives both signals, correctly determines it cannot proceed, and is withheld.
func TestParallelProcess_DiamondTopologyPanicOneBranchWithholdsSink(t *testing.T) {
	root := newComponent("root")
	branchA := newComponent("branchA", "root")
	branchB := newComponent("branchB", "root")
	sink := newComponent("sink", "branchA", "branchB")

	design := newDesign("diamond-panic", root, branchA, branchB, sink)
	plan, err := CreatePlan(design, nil, false)
	if err != nil {
		t.Fatalf("CreatePlan() returned unexpected error: %v", err)
	}

	var (
		mu            sync.Mutex
		sinkVisited   bool
		sinkWithheld  bool
		sinkFailedDep string
	)

	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() {
			_ = recover()
		}()
		_ = plan.Execute(
			context.Background(),
			func(_ context.Context, id string, comp component.ComponentDefinition) bool {
				switch comp.DisplayName {
				case "branchA":
					panic("simulated fatal panic in branchA")
				case "branchB":
					return true
				case "sink":
					mu.Lock()
					sinkVisited = true
					mu.Unlock()
					return true
				}
				return true
			},
			func(id string, comp component.ComponentDefinition, failedDep string) {
				if comp.DisplayName == "sink" {
					mu.Lock()
					sinkWithheld = true
					sinkFailedDep = failedDep
					mu.Unlock()
				}
			},
			testLogger(t),
		)
	}()

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Plan.Execute() deadlocked; panic in diamond branch hung sink node")
	}

	mu.Lock()
	defer mu.Unlock()

	if sinkVisited {
		t.Error("sink node was visited, want it withheld because branchA panicked")
	}
	if !sinkWithheld {
		t.Error("sink node was not reported as withheld")
	}
	if sinkFailedDep != branchA.ID.String() {
		t.Errorf("sink reported failed dependency %q, want %q", sinkFailedDep, branchA.ID.String())
	}
}

// TestParallelProcess_FanInHalfPanickingPrereqsDoesNotDeadlock verifies high-concurrency fan-in
// when 10 upstream prerequisites succeed while 10 prerequisites panic concurrently. The target
// node must receive all 20 signals without channel buffer deadlock or dropped signals.
func TestParallelProcess_FanInHalfPanickingPrereqsDoesNotDeadlock(t *testing.T) {
	const totalPrereqs = 20
	prereqNames := make([]string, totalPrereqs)
	components := make([]*component.ComponentDefinition, 0, totalPrereqs+1)

	for i := 0; i < totalPrereqs; i++ {
		name := fmt.Sprintf("fan-prereq-%d", i)
		prereqNames[i] = name
		components = append(components, newComponent(name))
	}

	target := newComponent("fan-target", prereqNames...)
	components = append(components, target)

	design := newDesign("fan-in-panics", components...)
	plan, err := CreatePlan(design, nil, false)
	if err != nil {
		t.Fatalf("CreatePlan() returned unexpected error: %v", err)
	}

	var (
		mu             sync.Mutex
		targetVisited  bool
		targetWithheld bool
	)

	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() {
			_ = recover()
		}()
		_ = plan.Execute(
			context.Background(),
			func(_ context.Context, id string, comp component.ComponentDefinition) bool {
				if comp.DisplayName == "fan-target" {
					mu.Lock()
					targetVisited = true
					mu.Unlock()
					return true
				}

				// Even indices succeed, odd indices panic
				var idx int
				_, _ = fmt.Sscanf(comp.DisplayName, "fan-prereq-%d", &idx)
				if idx%2 == 1 {
					panic(fmt.Sprintf("panic in %s", comp.DisplayName))
				}
				return true
			},
			func(id string, comp component.ComponentDefinition, failedDep string) {
				if comp.DisplayName == "fan-target" {
					mu.Lock()
					targetWithheld = true
					mu.Unlock()
				}
			},
			testLogger(t),
		)
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Plan.Execute() deadlocked; high-concurrency mixed panic fan-in hung target node")
	}

	mu.Lock()
	defer mu.Unlock()

	if targetVisited {
		t.Error("target was visited, want it withheld because half prerequisites panicked")
	}
	if !targetWithheld {
		t.Error("target was not reported as withheld")
	}
}

// TestParallelProcess_ExactSingleSignalPerDependent verifies that when a node
// panics or completes, each dependent in deps receives exactly one signal
// without duplicate transmissions or starvation.
func TestParallelProcess_ExactSingleSignalPerDependent(t *testing.T) {
	const numDeps = 5
	deps := make([]*ParallelProcessGraphNode, numDeps)
	for i := 0; i < numDeps; i++ {
		deps[i] = &ParallelProcessGraphNode{
			Name:        fmt.Sprintf("dep-%d", i),
			DepCount:    1,
			DepUpdateCh: make(chan struct{}, 1),
			DepCancleCh: make(chan string, 1),
		}
	}

	node := &ParallelProcessGraphNode{
		Name:     "source",
		Data:     &Node{Data: component.ComponentDefinition{}},
		DepCount: 0,
	}

	var wg sync.WaitGroup
	wg.Add(1)

	// Panicking node
	node.Process(context.Background(), deps, &wg, func(_ context.Context, name string, comp component.ComponentDefinition) bool {
		panic("deliberate source panic")
	}, nil, testLogger(t))

	wg.Wait()

	// Verify each dependent received exactly one abort signal
	for i, dep := range deps {
		select {
		case from := <-dep.DepCancleCh:
			if from != "source" {
				t.Errorf("dep-%d received cancel from %q, want 'source'", i, from)
			}
		default:
			t.Errorf("dep-%d received no cancel signal", i)
		}

		// Ensure no extra/duplicate signals are present
		select {
		case extra := <-dep.DepCancleCh:
			t.Errorf("dep-%d received unexpected duplicate cancel from %q", i, extra)
		case <-dep.DepUpdateCh:
			t.Errorf("dep-%d received unexpected update signal", i)
		default:
			// Buffer is empty as expected
		}
	}
}

// TestParallelProcess_PartialDispatchPanicSignalsRemainingDependentsExactlyOnce
// verifies that if a panic occurs halfway through signaling dependents,
// the deferred recovery ensures remaining unsignaled dependents still receive
// their signal without re-transmitting to already signaled dependents.
func TestParallelProcess_PartialDispatchPanicSignalsRemainingDependentsExactlyOnce(t *testing.T) {
	dep0 := &ParallelProcessGraphNode{
		Name:        "dep-0",
		DepCount:    1,
		DepCancleCh: make(chan string, 1),
	}

	// dep1 has a closed cancel channel, which will panic on send
	dep1 := &ParallelProcessGraphNode{
		Name:        "dep-1",
		DepCount:    1,
		DepCancleCh: make(chan string, 1),
	}
	close(dep1.DepCancleCh)

	dep2 := &ParallelProcessGraphNode{
		Name:        "dep-2",
		DepCount:    1,
		DepCancleCh: make(chan string, 1),
	}

	deps := []*ParallelProcessGraphNode{dep0, dep1, dep2}

	node := &ParallelProcessGraphNode{
		Name:     "source",
		Data:     &Node{Data: component.ComponentDefinition{}},
		DepCount: 0,
	}

	var wg sync.WaitGroup
	wg.Add(1)

	// Panicking node triggers dispatch which panics at dep1
	node.Process(context.Background(), deps, &wg, func(_ context.Context, name string, comp component.ComponentDefinition) bool {
		panic("initial visitor panic")
	}, nil, testLogger(t))

	wg.Wait()

	// Verify dep0 received exactly one signal
	select {
	case from := <-dep0.DepCancleCh:
		if from != "source" {
			t.Errorf("dep0 received from %q, want 'source'", from)
		}
	default:
		t.Error("dep0 received no cancel signal")
	}
	select {
	case extra := <-dep0.DepCancleCh:
		t.Errorf("dep0 received duplicate cancel: %q", extra)
	default:
	}

	// Verify dep2 received its signal despite dep1 panicking during dispatch
	select {
	case from := <-dep2.DepCancleCh:
		if from != "source" {
			t.Errorf("dep2 received from %q, want 'source'", from)
		}
	default:
		t.Error("dep2 received no cancel signal after partial dispatch recovery")
	}
	select {
	case extra := <-dep2.DepCancleCh:
		t.Errorf("dep2 received duplicate cancel: %q", extra)
	default:
	}
}

// TestParallelProcess_BoundedConcurrency verifies that ParallelProcessGraph.Traverse
// enforces ConcurrencyLimit and does not exceed the allowed concurrent visitor execution.
func TestParallelProcess_BoundedConcurrency(t *testing.T) {
	const totalNodes = 20
	const maxConcurrentLimit = 4

	g := NewGraph()
	for i := 0; i < totalNodes; i++ {
		name := fmt.Sprintf("node-%d", i)
		g.AddNode(name, component.ComponentDefinition{})
	}

	pg, err := NewParallelProcessGraph(g)
	if err != nil {
		t.Fatalf("NewParallelProcessGraph() failed: %v", err)
	}

	pg.ConcurrencyLimit = maxConcurrentLimit
	pg.MaxJitter = 5 * time.Millisecond

	var currentActive int64
	var peakActive int64
	var totalExecuted int64

	_ = pg.Traverse(context.Background(), func(_ context.Context, name string, comp component.ComponentDefinition) bool {
		cur := atomic.AddInt64(&currentActive, 1)

		// Record peak concurrency observed
		for {
			oldPeak := atomic.LoadInt64(&peakActive)
			if cur <= oldPeak || atomic.CompareAndSwapInt64(&peakActive, oldPeak, cur) {
				break
			}
		}

		// Simulate some work
		time.Sleep(10 * time.Millisecond)

		atomic.AddInt64(&currentActive, -1)
		atomic.AddInt64(&totalExecuted, 1)
		return true
	}, nil, testLogger(t))

	if totalExecuted != int64(totalNodes) {
		t.Errorf("totalExecuted = %d, want %d", totalExecuted, totalNodes)
	}

	if peakActive > int64(maxConcurrentLimit) {
		t.Errorf("peakActive concurrency = %d exceeded limit of %d", peakActive, maxConcurrentLimit)
	}
}

// TestParallelProcess_BoundedConcurrency_DefaultLimitFallback verifies that when
// ConcurrencyLimit is <= 0, Traverse falls back to DefaultConcurrencyLimit (10).
func TestParallelProcess_BoundedConcurrency_DefaultLimitFallback(t *testing.T) {
	const totalNodes = 25

	g := NewGraph()
	for i := 0; i < totalNodes; i++ {
		name := fmt.Sprintf("node-%d", i)
		g.AddNode(name, component.ComponentDefinition{})
	}

	pg, err := NewParallelProcessGraph(g)
	if err != nil {
		t.Fatalf("NewParallelProcessGraph() failed: %v", err)
	}

	// Explicitly set to 0 to exercise the fallback to DefaultConcurrencyLimit
	pg.ConcurrencyLimit = 0

	var currentActive int64
	var peakActive int64
	var totalExecuted int64

	_ = pg.Traverse(context.Background(), func(_ context.Context, name string, comp component.ComponentDefinition) bool {
		cur := atomic.AddInt64(&currentActive, 1)

		for {
			oldPeak := atomic.LoadInt64(&peakActive)
			if cur <= oldPeak || atomic.CompareAndSwapInt64(&peakActive, oldPeak, cur) {
				break
			}
		}

		time.Sleep(10 * time.Millisecond)

		atomic.AddInt64(&currentActive, -1)
		atomic.AddInt64(&totalExecuted, 1)
		return true
	}, nil, testLogger(t))

	if totalExecuted != int64(totalNodes) {
		t.Errorf("totalExecuted = %d, want %d", totalExecuted, totalNodes)
	}

	if peakActive > int64(DefaultConcurrencyLimit) {
		t.Errorf("peakActive concurrency = %d exceeded DefaultConcurrencyLimit of %d", peakActive, DefaultConcurrencyLimit)
	}
}

// TestPlanExecute_ContextCancellation_AbortsHangingDeployment verifies that when a context
// is cancelled during execution (e.g. user aborts or connection drops), Plan.Execute
// aborts promptly and returns context.Canceled without leaking goroutines or hanging indefinitely.
func TestPlanExecute_ContextCancellation_AbortsHangingDeployment(t *testing.T) {
	root := newComponent("root")
	dependent := newComponent("dependent", "root")

	design := newDesign("context-cancel-test", root, dependent)
	plan, err := CreatePlan(design, nil, false)
	if err != nil {
		t.Fatalf("CreatePlan() returned unexpected error: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())

	var (
		mu               sync.Mutex
		rootStarted      = make(chan struct{})
		dependentVisited bool
	)

	done := make(chan error, 1)
	go func() {
		done <- plan.Execute(
			ctx,
			func(reqCtx context.Context, id string, comp component.ComponentDefinition) bool {
				if comp.DisplayName == "root" {
					close(rootStarted)
					// Simulate hanging downstream API call
					<-reqCtx.Done()
					return false
				}
				mu.Lock()
				if comp.DisplayName == "dependent" {
					dependentVisited = true
				}
				mu.Unlock()
				return true
			},
			func(string, component.ComponentDefinition, string) {},
			testLogger(t),
		)
	}()

	// Wait for root to start, then trigger cancellation
	select {
	case <-rootStarted:
		cancel()
	case <-time.After(2 * time.Second):
		t.Fatal("root node never started")
	}

	select {
	case err := <-done:
		if err != context.Canceled {
			t.Errorf("Plan.Execute() error = %v, want %v", err, context.Canceled)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Plan.Execute() hung indefinitely on context cancellation; goroutine leak")
	}

	mu.Lock()
	defer mu.Unlock()
	if dependentVisited {
		t.Error("dependent was visited, want it aborted due to context cancellation")
	}
}

// TestPlanExecute_PreCancelledContext verifies that Plan.Execute returns immediately
// if given an already-cancelled context without executing any plan nodes.
func TestPlanExecute_PreCancelledContext(t *testing.T) {
	root := newComponent("root")
	design := newDesign("pre-cancelled-test", root)
	plan, err := CreatePlan(design, nil, false)
	if err != nil {
		t.Fatalf("CreatePlan() returned unexpected error: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Cancel immediately

	var visited bool
	err = plan.Execute(
		ctx,
		func(_ context.Context, id string, comp component.ComponentDefinition) bool {
			visited = true
			return true
		},
		func(string, component.ComponentDefinition, string) {},
		testLogger(t),
	)

	if err != context.Canceled {
		t.Errorf("Plan.Execute() error = %v, want %v", err, context.Canceled)
	}
	if visited {
		t.Error("visitor was executed despite pre-cancelled context")
	}
}

// TestPlanExecute_ContextCancellation_SemaphoreContention verifies that nodes queued
// on the concurrency semaphore unblock cleanly on context cancellation.
func TestPlanExecute_ContextCancellation_SemaphoreContention(t *testing.T) {
	const totalNodes = 10
	components := make([]*component.ComponentDefinition, 0, totalNodes)
	for i := 0; i < totalNodes; i++ {
		components = append(components, newComponent(fmt.Sprintf("node-%d", i)))
	}

	design := newDesign("sem-cancel-test", components...)
	plan, err := CreatePlan(design, nil, false)
	if err != nil {
		t.Fatalf("CreatePlan() returned unexpected error: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())

	pg, err := NewParallelProcessGraph(plan.Graph)
	if err != nil {
		t.Fatalf("NewParallelProcessGraph() failed: %v", err)
	}
	pg.ConcurrencyLimit = 1

	started := make(chan struct{})
	var once sync.Once

	done := make(chan error, 1)
	go func() {
		done <- pg.Traverse(
			ctx,
			func(reqCtx context.Context, id string, comp component.ComponentDefinition) bool {
				once.Do(func() {
					close(started)
				})
				// Block until cancelled
				<-reqCtx.Done()
				return false
			},
			func(string, component.ComponentDefinition, string) {},
			testLogger(t),
		)
	}()

	select {
	case <-started:
		cancel()
	case <-time.After(2 * time.Second):
		t.Fatal("first node never acquired semaphore")
	}

	select {
	case err := <-done:
		if err != context.Canceled {
			t.Errorf("Traverse() error = %v, want %v", err, context.Canceled)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Traverse() hung waiting for semaphore acquisition after context cancellation")
	}
}
