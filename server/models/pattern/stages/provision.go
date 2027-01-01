package stages

import (
	"context"
	stderrors "errors"
	"fmt"
	"sync"

	"github.com/meshery/meshery/server/models/pattern/patterns"
	"github.com/meshery/meshery/server/models/pattern/planner"
	patternutils "github.com/meshery/meshery/server/models/pattern/utils"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/orchestration"

	meshmodel "github.com/meshery/meshkit/models/meshmodel/registry"
	"github.com/meshery/schemas/models/v1beta1/connection"
	"github.com/meshery/schemas/models/v1beta2/component"
	pattern "github.com/meshery/schemas/models/v1beta3/design"
)

type CompConfigPair struct {
	Context   context.Context
	ContextID string
	Component component.ComponentDefinition
	Hosts     []connection.Connection
}

// ProvisionOptions configures optional behavior for the Provision stage.
// The zero value preserves the default all-or-nothing multi-cluster behavior.
type ProvisionOptions struct {
	// PerContextDependencies evaluates dependency readiness independently for
	// each ID in ContextIDs instead of collapsing all context outcomes to one
	// boolean.
	PerContextDependencies bool
	// ContextIDs names the Kubernetes contexts to provision independently when
	// PerContextDependencies is true.
	ContextIDs []string
	// ConcurrencyLimit bounds concurrent component dispatches across all
	// contexts when PerContextDependencies is true. Non-positive values use
	// planner.DefaultConcurrencyLimit.
	ConcurrencyLimit int
}

const ProvisionSuffixKey = ".isProvisioned"

// enrichComponent stamps a component with the design it came from. It is a
// variable so that a test can make it fail: the outcome of every component has
// to reach the summary whichever way it turns out, and that is not something
// the deployment paths can be asked to demonstrate on their own.
var enrichComponent = orchestration.EnrichComponentWithMesheryMetadata

func Provision(prov ServiceInfoProvider, act ServiceActionProvider, log logger.Handler) ChainStageFunction {
	return ProvisionWithOptions(prov, act, log, ProvisionOptions{})
}

func ProvisionWithOptions(prov ServiceInfoProvider, act ServiceActionProvider, log logger.Handler, opts ProvisionOptions) ChainStageFunction {
	return func(data *Data, err error, next ChainStageNextFunction) {
		if err != nil {
			act.Terminate(err)
			return
		}

		plan, err := executionPlan(data, prov.IsDelete())
		if err != nil {
			act.Terminate(err)
			return
		}

		errs := []error{}

		// The plan is keyed by component id; carry the display names so that a
		// component withheld by a failed dependency can name that dependency.
		displayNames := map[string]string{}
		for _, component := range data.Pattern.Components {
			displayNames[component.ID.String()] = component.DisplayName
		}

		// Execute the plan
		ctx := data.Ctx
		if ctx == nil {
			ctx = context.Background()
		}

		if opts.PerContextDependencies && len(opts.ContextIDs) > 0 {
			perCtxErrs, termErr := executePerContext(ctx, plan, data, prov, act, log, displayNames, opts)
			if termErr != nil {
				act.Terminate(termErr)
				return
			}
			if next != nil {
				next(data, mergeErrors(perCtxErrs))
			}
			return
		}

		err = plan.Execute(ctx, func(ctx context.Context, name string, component component.ComponentDefinition) (ok bool) {
			defer func() {
				if r := recover(); r != nil {
					log.Errorf("panic during component provisioning for %s (%s): %v", component.DisplayName, name, r)
					panicErr := patterns.ErrProvisionPanic(component.DisplayName, r)
					data.Lock.Lock()
					data.Other[fmt.Sprintf("%s%s", name, ProvisionSuffixKey)] = dispatchFailureMessage(component, panicErr, data.Pattern.Name, prov.IsDelete())
					data.Lock.Unlock()
					ok = false
				}
			}()

			if err := ctx.Err(); err != nil {
				data.Lock.Lock()
				data.Other[fmt.Sprintf("%s%s", name, ProvisionSuffixKey)] = dispatchFailureMessage(component, err, data.Pattern.Name, prov.IsDelete())
				errs = append(errs, err)
				data.Lock.Unlock()
				return false
			}

			ccp := CompConfigPair{
				Context: ctx,
			}

			// meshkit's orchestration.EnrichComponentWithMesheryMetadata operates
			// on *v1beta3/component.ComponentDefinition; bridge to that type,
			// then copy mutations back onto the v1beta2 value held by the
			// pattern so the plan sees the enriched Configuration/Metadata.
			v1beta3Comp := patternutils.ComponentV1beta2ToV1beta3(&component)
			err := enrichComponent(v1beta3Comp, data.Pattern.ID.String(), string(data.Pattern.Version))
			patternutils.ApplyV1beta3MetadataChanges(v1beta3Comp, &component)

			if err != nil {
				log.Error(err)
				data.Lock.Lock()
				data.Other[fmt.Sprintf("%s%s", name, ProvisionSuffixKey)] = dispatchFailureMessage(component, err, data.Pattern.Name, prov.IsDelete())
				errs = append(errs, err)
				data.Lock.Unlock()
				return false
			}

			// Generate hosts list
			ccp.Hosts = GenerateHosts(
				data.DeclartionToDefinitionMapping[component.ID],
				act.GetRegistry(),
			)

			ccp.Component = component

			msg, err := act.Provision(ccp)

			// The outcome is recorded before anything is decided from it, so
			// that a component never disappears from the summary - not even
			// when it could not be dispatched at all, and not when a
			// fulfillment path comes back with nothing to say about it.
			//
			// The second case is what keeps the decision below sound: an empty
			// outcome is indistinguishable from a successful one, so it would
			// let the components that depend on this one deploy on a success
			// nothing ever reported.
			if len(msg) == 0 {
				if err != nil {
					msg = dispatchFailureMessage(component, err, data.Pattern.Name, prov.IsDelete())
				} else {
					msg = noOutcomeMessage(component, data.Pattern.Name, prov.IsDelete())
				}
			}

			data.Lock.Lock()
			// Store the outcome reported for this service
			data.Other[fmt.Sprintf("%s%s", name, ProvisionSuffixKey)] = msg
			data.Lock.Unlock()

			if err != nil {
				data.Lock.Lock()
				errs = append(errs, err)
				data.Lock.Unlock()
				return false
			}

			return provisionSucceeded(msg)
		}, func(name string, component component.ComponentDefinition, failedDependency string) {
			data.Lock.Lock()
			data.Other[fmt.Sprintf("%s%s", name, ProvisionSuffixKey)] = withheldMessage(component, displayNames[failedDependency], data.Pattern.Name, prov.IsDelete())
			data.Lock.Unlock()
		}, log)
		if err != nil {
			if stderrors.Is(err, context.Canceled) || stderrors.Is(err, context.DeadlineExceeded) {
				data.Lock.Lock()
				for _, comp := range data.Pattern.Components {
					key := fmt.Sprintf("%s%s", comp.ID.String(), ProvisionSuffixKey)
					if _, exists := data.Other[key]; !exists {
						data.Other[key] = dispatchFailureMessage(*comp, err, data.Pattern.Name, prov.IsDelete())
					}
				}
				data.Lock.Unlock()
			}
			act.Terminate(err)
			return
		}

		if next != nil {
			next(data, mergeErrors(errs))
		}
	}
}

// provisionSucceeded reports whether the component itself was applied
// successfully everywhere it was acted on.
//
// Neither fulfillment path returns an error when the component itself fails to
// apply: the failure is carried on the per-component message. The messages are
// therefore what decides whether the components that depend on this one may
// proceed.
//
// Outcomes reported for a component's prerequisites are not part of that
// decision. Installing them is fail-forward and the component is applied
// regardless, so counting them here would withhold the dependents of a
// component that did deploy.
func provisionSucceeded(msgs []patterns.DeploymentMessagePerContext) bool {
	for _, msg := range msgs {
		for _, summary := range msg.Summary {
			if summary.IsPrerequisite {
				continue
			}

			if !summary.Success {
				return false
			}
		}
	}

	return true
}

// action names what the Provision stage is doing, so that a message reads
// correctly whichever direction the design is being applied in.
func action(isDelete bool) string {
	if isDelete {
		return "undeploy"
	}

	return "deploy"
}

// preparedComponent caches the one-time enrichment and host resolution for a
// component when fanning execution out across multiple contexts, avoiding
// concurrent map mutations during enrichment and redundant registry lookups.
type preparedComponent struct {
	once  sync.Once
	comp  component.ComponentDefinition
	hosts []connection.Connection
	err   error
}

// executePerContext runs the validated dependency plan independently for each
// target context ID while sharing a single concurrency semaphore across all
// contexts. Each component's outcomes from every context are appended to
// data.Other[compID+ProvisionSuffixKey].
func executePerContext(
	ctx context.Context,
	plan *planner.Plan,
	data *Data,
	prov ServiceInfoProvider,
	act ServiceActionProvider,
	log logger.Handler,
	displayNames map[string]string,
	opts ProvisionOptions,
) ([]error, error) {
	limit := opts.ConcurrencyLimit
	if limit <= 0 {
		limit = planner.DefaultConcurrencyLimit
	}
	sem := make(chan struct{}, limit)

	contextIDs := make([]string, 0, len(opts.ContextIDs))
	seen := make(map[string]struct{}, len(opts.ContextIDs))
	for _, id := range opts.ContextIDs {
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		contextIDs = append(contextIDs, id)
	}

	prepared := make(map[string]*preparedComponent, len(data.Pattern.Components))
	for _, comp := range data.Pattern.Components {
		prepared[comp.ID.String()] = &preparedComponent{}
	}

	recorded := make(map[string]map[string]bool, len(data.Pattern.Components))
	recordOutcome := func(key, contextID string, msgs []patterns.DeploymentMessagePerContext) {
		data.Lock.Lock()
		defer data.Lock.Unlock()
		if recorded[key] == nil {
			recorded[key] = map[string]bool{}
		}
		recorded[key][contextID] = true

		existing, _ := data.Other[key].([]patterns.DeploymentMessagePerContext)
		data.Other[key] = append(existing, msgs...)
	}

	var errsMu sync.Mutex
	var errs []error
	addErr := func(e error) {
		if e == nil {
			return
		}
		errsMu.Lock()
		errs = append(errs, e)
		errsMu.Unlock()
	}

	var termErrMu sync.Mutex
	var termErr error
	setTermErr := func(e error) {
		if e == nil {
			return
		}
		termErrMu.Lock()
		if termErr == nil {
			termErr = e
		}
		termErrMu.Unlock()
	}

	var wg sync.WaitGroup
	for _, contextID := range contextIDs {
		wg.Add(1)
		go func(contextID string) {
			defer wg.Done()

			err := plan.ExecuteWithSemaphore(ctx, sem, func(ctx context.Context, name string, comp component.ComponentDefinition) (ok bool) {
				key := fmt.Sprintf("%s%s", name, ProvisionSuffixKey)
				defer func() {
					if r := recover(); r != nil {
						log.Errorf("panic during component provisioning for %s (%s) on context %s: %v", comp.DisplayName, name, contextID, r)
						panicErr := patterns.ErrProvisionPanic(comp.DisplayName, r)
						recordOutcome(key, contextID, dispatchFailureMessageForContext(comp, panicErr, data.Pattern.Name, prov.IsDelete(), contextID))
						ok = false
					}
				}()

				if err := ctx.Err(); err != nil {
					recordOutcome(key, contextID, dispatchFailureMessageForContext(comp, err, data.Pattern.Name, prov.IsDelete(), contextID))
					addErr(err)
					return false
				}

				prep := prepared[name]
				if prep == nil {
					prep = &preparedComponent{}
				}
				prep.once.Do(func() {
					c := comp
					v1beta3Comp := patternutils.ComponentV1beta2ToV1beta3(&c)
					e := enrichComponent(v1beta3Comp, data.Pattern.ID.String(), string(data.Pattern.Version))
					patternutils.ApplyV1beta3MetadataChanges(v1beta3Comp, &c)
					if e != nil {
						log.Error(e)
						prep.err = e
						return
					}
					prep.comp = c
					prep.hosts = GenerateHosts(data.DeclartionToDefinitionMapping[c.ID], act.GetRegistry())
				})

				if prep.err != nil {
					recordOutcome(key, contextID, dispatchFailureMessageForContext(comp, prep.err, data.Pattern.Name, prov.IsDelete(), contextID))
					addErr(prep.err)
					return false
				}

				ccp := CompConfigPair{
					Context:   ctx,
					ContextID: contextID,
					Component: prep.comp,
					Hosts:     prep.hosts,
				}

				msg, err := act.Provision(ccp)
				if len(msg) == 0 {
					if err != nil {
						msg = dispatchFailureMessageForContext(comp, err, data.Pattern.Name, prov.IsDelete(), contextID)
					} else {
						msg = noOutcomeMessageForContext(comp, data.Pattern.Name, prov.IsDelete(), contextID)
					}
				} else {
					for i := range msg {
						if msg[i].SystemName == "" {
							msg[i].SystemName = contextID
						}
					}
				}

				recordOutcome(key, contextID, msg)

				if err != nil {
					addErr(err)
					return false
				}

				return provisionSucceeded(msg)
			}, func(name string, comp component.ComponentDefinition, failedDependency string) {
				key := fmt.Sprintf("%s%s", name, ProvisionSuffixKey)
				recordOutcome(key, contextID, withheldMessageForContext(comp, displayNames[failedDependency], data.Pattern.Name, prov.IsDelete(), contextID))
			}, log)
			if err != nil {
				setTermErr(err)
			}
		}(contextID)
	}
	wg.Wait()

	if termErr != nil && (stderrors.Is(termErr, context.Canceled) || stderrors.Is(termErr, context.DeadlineExceeded)) {
		data.Lock.Lock()
		for _, comp := range data.Pattern.Components {
			key := fmt.Sprintf("%s%s", comp.ID.String(), ProvisionSuffixKey)
			for _, contextID := range contextIDs {
				if recorded[key][contextID] {
					continue
				}
				if recorded[key] == nil {
					recorded[key] = map[string]bool{}
				}
				recorded[key][contextID] = true
				existing, _ := data.Other[key].([]patterns.DeploymentMessagePerContext)
				data.Other[key] = append(existing, dispatchFailureMessageForContext(*comp, termErr, data.Pattern.Name, prov.IsDelete(), contextID)...)
			}
		}
		data.Lock.Unlock()
	}

	return errs, termErr
}

// withheldMessage reports a component that was never dispatched because a
// component it declared a dependency on did not succeed.
func withheldMessage(comp component.ComponentDefinition, failedDependency, designName string, isDelete bool) []patterns.DeploymentMessagePerContext {
	return withheldMessageForContext(comp, failedDependency, designName, isDelete, "")
}

func withheldMessageForContext(comp component.ComponentDefinition, failedDependency, designName string, isDelete bool, contextID string) []patterns.DeploymentMessagePerContext {
	dependency := failedDependency
	if dependency == "" {
		dependency = "a component it depends on"
	}

	message := fmt.Sprintf("Withheld %s: %s did not %s successfully", comp.DisplayName, dependency, action(isDelete))
	if contextID != "" {
		message = fmt.Sprintf("%s on context %s", message, contextID)
	}

	return []patterns.DeploymentMessagePerContext{
		{
			SystemName: contextID,
			Summary: []patterns.DeploymentMessagePerComp{
				{
					Kind:       comp.Component.Kind,
					Model:      modelName(comp),
					CompName:   comp.DisplayName,
					DesignName: designName,
					Success:    false,
					Message:    message,
					Error:      ErrDependencyNotSatisfied(comp.DisplayName, dependency, isDelete),
				},
			},
		},
	}
}

// dispatchFailureMessage reports a component that could not be handed to either
// fulfillment path at all, so that it is still named in the summary rather than
// silently missing from it.
func dispatchFailureMessage(comp component.ComponentDefinition, err error, designName string, isDelete bool) []patterns.DeploymentMessagePerContext {
	return dispatchFailureMessageForContext(comp, err, designName, isDelete, "")
}

func dispatchFailureMessageForContext(comp component.ComponentDefinition, err error, designName string, isDelete bool, contextID string) []patterns.DeploymentMessagePerContext {
	return []patterns.DeploymentMessagePerContext{
		{
			SystemName: contextID,
			Summary: []patterns.DeploymentMessagePerComp{
				{
					Kind:       comp.Component.Kind,
					Model:      modelName(comp),
					CompName:   comp.DisplayName,
					DesignName: designName,
					Success:    false,
					Message:    fmt.Sprintf("Could not %s %s", action(isDelete), comp.DisplayName),
					Error:      err,
				},
			},
		},
	}
}

// noOutcomeMessage reports a component that a fulfillment path returned nothing
// at all about - neither an outcome nor a reason there is none.
//
// No fulfillment path does that today, and the guard is here because the
// alternative is silent rather than loud: whatever reads the summary cannot
// tell an empty outcome from a successful one, so a path that ever stopped
// reporting would deploy this component's dependents on a success no one
// claimed.
func noOutcomeMessage(comp component.ComponentDefinition, designName string, isDelete bool) []patterns.DeploymentMessagePerContext {
	return noOutcomeMessageForContext(comp, designName, isDelete, "")
}

func noOutcomeMessageForContext(comp component.ComponentDefinition, designName string, isDelete bool, contextID string) []patterns.DeploymentMessagePerContext {
	return []patterns.DeploymentMessagePerContext{
		{
			SystemName: contextID,
			Summary: []patterns.DeploymentMessagePerComp{
				{
					Kind:       comp.Component.Kind,
					Model:      modelName(comp),
					CompName:   comp.DisplayName,
					DesignName: designName,
					Success:    false,
					Message:    fmt.Sprintf("Could not confirm that %s was %sed: nothing was reported for it", comp.DisplayName, action(isDelete)),
				},
			},
		},
	}
}

func modelName(comp component.ComponentDefinition) string {
	if comp.Model == nil {
		return ""
	}

	return comp.Model.Name
}

// Dry run and provision both check dependencies before contacting the cluster.
func executionPlan(data *Data, isDelete bool) (*planner.Plan, error) {
	annotations := processAnnotations(data.Pattern)
	// An undeploy leaves ignored components in place, so a dependency on
	// one has nothing to wait for.
	if isDelete {
		annotations = append(annotations, ignoredComponents(data.declared)...)
	}

	plan, err := planner.CreatePlan(*data.Pattern, annotations, isDelete)
	if err != nil {
		return nil, err
	}

	feasible, err := plan.IsFeasible()
	if err != nil {
		return nil, err
	}
	if !feasible {
		return nil, planner.ErrCyclicDependency(data.Pattern.Name, isDelete, plan.FindCycleLabels())
	}
	return plan, nil
}

// processAnnotations sets the non-semantic components of a design aside so that
// they are never deployed, and returns them.
func processAnnotations(pattern *pattern.PatternFile) []*component.ComponentDefinition {
	components := []*component.ComponentDefinition{}
	annotations := []*component.ComponentDefinition{}

	for _, component := range pattern.Components {
		if component.Metadata.IsAnnotation {
			annotations = append(annotations, component)
			continue
		}

		components = append(components, component)
	}

	pattern.Components = components

	return annotations
}

func ignoredComponents(declared []*component.ComponentDefinition) []*component.ComponentDefinition {
	ignored := []*component.ComponentDefinition{}
	for _, c := range declared {
		if c != nil && c.Status != nil && *c.Status == component.Ignored {
			ignored = append(ignored, c)
		}
	}

	return ignored
}

// GenerateHosts resolves the hosts a component definition would be
// provisioned through. It is exported so a caller can tell, before
// provisioning starts, whether a component would be dispatched locally or
// through an adapter (a host carrying a port), using the same resolution
// the Provision stage itself dispatches with.
func GenerateHosts(cd component.ComponentDefinition, reg *meshmodel.RegistryManager) []connection.Connection {
	// registry.GetRegistrant expects an entity.Entity; v1beta3/component is
	// the canonical-casing version that implements that interface. Bridge
	// just for the registry lookup — the enclosing pattern continues to
	// hold the component in its native v1beta2 representation.
	v1beta3Cd := patternutils.ComponentV1beta2ToV1beta3(&cd)
	_connection := reg.GetRegistrant(v1beta3Cd)
	return []connection.Connection{meshmodel.RegistrantHostToV1beta1(_connection)}
}

// mergeErrors combines the errors collected over a stage into one.
//
// It joins rather than reformats, so that a structured MeshKit error keeps its
// code and stays recognizable to errors.GetCode as it leaves the chain, rather
// than being flattened into an opaque message. Whether that code survives any
// further is up to whoever handles the terminated chain: the deploy handler
// re-wraps what it is given, so the code it reports is its own.
func mergeErrors(errs []error) error {
	return stderrors.Join(errs...)
}
