package models

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	goerrors "errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/meshery/meshkit/logger"
	mesherykube "github.com/meshery/meshkit/utils/kubernetes"
	controllersconfig "github.com/meshery/schemas/models/v1alpha1/controllers_config"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
)

const (
	// controllersNamespace is where the Meshery Operator deploys the MeshSync
	// and Broker workloads and their custom resources.
	controllersNamespace = "meshery"
	// meshSyncCRName is the MeshSync custom resource the operator chart
	// installs and the MeshSync agent reads its watch-list from.
	meshSyncCRName = "meshery-meshsync"
	// brokerCRName is the Broker custom resource the operator chart installs.
	brokerCRName = "meshery-broker"
	// meshSyncDeploymentName is the Deployment the operator reconciles for
	// the MeshSync CR (same name as the CR).
	meshSyncDeploymentName = "meshery-meshsync"
	// meshSyncContainerName is the MeshSync container within that Deployment.
	meshSyncContainerName = "meshsync"
	// controllersConfigFieldManager is the server-side-apply field manager
	// Meshery Server uses for its Deployment overlay. The operator applies
	// the Deployment under its own field manager and never sets these env
	// names, args, or the restart annotation, so ownership stays disjoint.
	controllersConfigFieldManager = "meshery-server"
	// meshSyncRestartAnnotation triggers a rolling restart of MeshSync pods
	// when its value changes (same mechanism as kubectl rollout restart).
	meshSyncRestartAnnotation = "meshery.io/restarted-at"
	// meshSyncWatchListHashAnnotation records, on the MeshSync Deployment's
	// own metadata, a digest of the MeshSync CR watch-list the current pods
	// were rolled for. A mismatch with the CR means a restart is still owed,
	// even when the apply that changed the watch-list ended before rolling.
	meshSyncWatchListHashAnnotation = "meshery.io/meshsync-watch-list-hash"

	envRedactSecrets      = "MESHSYNC_REDACT_SECRETS"
	envBrokerContentDedup = "MESHSYNC_BROKER_CONTENT_DEDUP"
	envDebug              = "DEBUG"
)

var (
	meshSyncGVR = schema.GroupVersionResource{Group: "meshery.io", Version: "v1alpha1", Resource: "meshsyncs"}
	brokerGVR   = schema.GroupVersionResource{Group: "meshery.io", Version: "v1alpha1", Resource: "brokers"}
)

// ControllersConfigTargetStatus describes the outcome of applying configuration
// to a single cluster target within an apply pass.
type ControllersConfigTargetStatus string

const (
	ControllersConfigTargetPatched        ControllersConfigTargetStatus = "patched"
	ControllersConfigTargetSkipped        ControllersConfigTargetStatus = "skipped"
	ControllersConfigTargetFailed         ControllersConfigTargetStatus = "failed"
	ControllersConfigTargetAlreadyApplied ControllersConfigTargetStatus = "already_applied"
)

// Canonical target names reported in ControllersConfigApplyResult.
const (
	ControllersConfigTargetMeshSyncCR         = "MeshSync CR"
	ControllersConfigTargetBrokerCR           = "Broker CR"
	ControllersConfigTargetMeshSyncDeployment = "MeshSync Deployment"
)

// ControllersConfigTargetOutcome reports the outcome of a single target during
// one apply pass.
type ControllersConfigTargetOutcome struct {
	Target    string                        `json:"target"`
	Status    ControllersConfigTargetStatus `json:"status"`
	Message   string                        `json:"message,omitempty"`
	Retryable bool                          `json:"retryable,omitempty"`
}

// ControllersConfigApplyPass records per-target outcomes for a single apply pass.
type ControllersConfigApplyPass struct {
	Attempt int                              `json:"attempt"`
	Targets []ControllersConfigTargetOutcome `json:"targets"`
}

// ApplyControllersConfigOptions configures bounded retry behavior and seed state
// for ApplyControllersConfigToClusterWithOptions.
type ApplyControllersConfigOptions struct {
	MaxAttempts    int
	InitialBackoff time.Duration
	MaxBackoff     time.Duration
	SeedResult     *ControllersConfigApplyResult
}

// DefaultApplyControllersConfigOptions returns the bounded retry policy used
// for synchronous controllers config apply passes.
func DefaultApplyControllersConfigOptions() ApplyControllersConfigOptions {
	return ApplyControllersConfigOptions{
		MaxAttempts:    3,
		InitialBackoff: 200 * time.Millisecond,
		MaxBackoff:     2 * time.Second,
	}
}

// ControllersConfigApplyResult reports which propagation targets a
// configuration apply reached on a cluster, along with per-pass convergence
// details when partial failures occur.
type ControllersConfigApplyResult struct {
	MeshSyncCRPatched        bool                         `json:"meshSyncCRPatched"`
	BrokerCRPatched          bool                         `json:"brokerCRPatched"`
	DeploymentOverlayApplied bool                         `json:"deploymentOverlayApplied"`
	MeshSyncRestarted        bool                         `json:"meshSyncRestarted"`
	PendingMeshSyncRestart   bool                         `json:"pendingMeshSyncRestart,omitempty"`
	Retryable                bool                         `json:"retryable,omitempty"`
	TimedOut                 bool                         `json:"timedOut,omitempty"`
	Attempts                 int                          `json:"attempts,omitempty"`
	Skipped                  []string                     `json:"skipped,omitempty"`
	Failed                   []string                     `json:"failed,omitempty"`
	Passes                   []ControllersConfigApplyPass `json:"passes,omitempty"`
}

// ApplyControllersConfigToCluster propagates the merged (explicitly-set)
// controllers configuration to a cluster running in operator deployment
// mode. Every target is managed with server-side apply under the
// meshery-server field manager, so the applied configuration always
// describes the complete set of fields Meshery Server owns: setting a field
// takes ownership, and unsetting it at every layer withdraws it on the next
// apply, reverting to the operator's or chart's own value.
//
//   - MeshSync CR: spec.version, spec.size, spec.watch-list
//   - Broker CR: spec.version, spec.size, spec.service
//   - MeshSync Deployment: env (MESHSYNC_REDACT_SECRETS,
//     MESHSYNC_BROKER_CONTENT_DEDUP, DEBUG) and args (--outputNamespaces,
//     --outputResources)
//
// A nil merged document is applied as an empty one: that is the withdrawal
// case (no layer sets anything anymore), not a no-op. MeshSync reads its
// watch-list at startup only, so a watch-list change also triggers a rolling
// restart of the MeshSync Deployment. Absent CRs or Deployment (operator not
// deployed yet, or embedded-mode cluster) are skipped and reported, not
// treated as errors: configuration re-applies when the connection
// reconnects. Transient target failures are retried with bounded backoff
// without re-patching targets that already succeeded.
func ApplyControllersConfigToCluster(
	ctx context.Context,
	log logger.Handler,
	kubeClient *mesherykube.Client,
	merged *controllersconfig.MesheryControllersConfig,
) (*ControllersConfigApplyResult, error) {
	return ApplyControllersConfigToClusterWithOptions(ctx, log, kubeClient, merged, DefaultApplyControllersConfigOptions())
}

type controllersConfigRunState struct {
	patched                map[string]bool
	skipsByTarget          map[string]string
	pendingMeshSyncRestart bool
	meshSyncRestarted      bool
}

type controllersConfigTargetSpec struct {
	name string
	run  func(ctx context.Context, state *controllersConfigRunState) (skipReason string, err error)
}

// ApplyControllersConfigToClusterWithOptions runs bounded convergence passes
// across all controllers configuration targets according to opts. When
// opts.SeedResult is supplied from an earlier partial pass, targets that already
// succeeded are skipped as already_applied unless a pending MeshSync restart still
// needs to be carried into the MeshSync Deployment overlay.
func ApplyControllersConfigToClusterWithOptions(
	ctx context.Context,
	log logger.Handler,
	kubeClient *mesherykube.Client,
	merged *controllersconfig.MesheryControllersConfig,
	opts ApplyControllersConfigOptions,
) (*ControllersConfigApplyResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if opts.MaxAttempts <= 0 {
		opts.MaxAttempts = 1
	}

	result := &ControllersConfigApplyResult{}
	if kubeClient == nil || kubeClient.KubeClient == nil || kubeClient.DynamicKubeClient == nil {
		return result, ErrApplyControllersConfig(k8serrors.NewBadRequest("no kubernetes client available for the connection"))
	}
	if merged == nil {
		merged = &controllersconfig.MesheryControllersConfig{}
	}

	state := &controllersConfigRunState{
		patched:       map[string]bool{},
		skipsByTarget: map[string]string{},
	}
	if seed := opts.SeedResult; seed != nil {
		state.patched[ControllersConfigTargetMeshSyncCR] = seed.MeshSyncCRPatched
		state.patched[ControllersConfigTargetBrokerCR] = seed.BrokerCRPatched
		state.patched[ControllersConfigTargetMeshSyncDeployment] = seed.DeploymentOverlayApplied
		state.pendingMeshSyncRestart = seed.PendingMeshSyncRestart
		state.meshSyncRestarted = seed.MeshSyncRestarted
	}

	targets := []controllersConfigTargetSpec{
		{
			name: ControllersConfigTargetMeshSyncCR,
			run: func(ctx context.Context, s *controllersConfigRunState) (string, error) {
				skipReason, watchListChanged, err := applyMeshSyncCR(ctx, kubeClient, merged.Meshsync)
				if err == nil && skipReason == "" && watchListChanged {
					s.pendingMeshSyncRestart = true
				}
				return skipReason, err
			},
		},
		{
			name: ControllersConfigTargetBrokerCR,
			run: func(ctx context.Context, _ *controllersConfigRunState) (string, error) {
				return applyBrokerCR(ctx, kubeClient, merged.Broker)
			},
		},
		{
			name: ControllersConfigTargetMeshSyncDeployment,
			run: func(ctx context.Context, s *controllersConfigRunState) (string, error) {
				skipReason, restarted, err := applyMeshSyncDeploymentOverlay(ctx, kubeClient, merged.Meshsync, s.pendingMeshSyncRestart)
				if err == nil && skipReason == "" {
					s.pendingMeshSyncRestart = false
					if restarted {
						s.meshSyncRestarted = true
					}
				}
				return skipReason, err
			},
		},
	}

	for attempt := 1; attempt <= opts.MaxAttempts; attempt++ {
		pass := ControllersConfigApplyPass{
			Attempt: attempt,
			Targets: make([]ControllersConfigTargetOutcome, 0, len(targets)),
		}
		var passErrs []error
		var passFailed []string
		anyRetryable := false

		for _, target := range targets {
			if state.patched[target.name] {
				pass.Targets = append(pass.Targets, ControllersConfigTargetOutcome{
					Target: target.name,
					Status: ControllersConfigTargetAlreadyApplied,
				})
				continue
			}

			skipReason, err := target.run(ctx, state)
			switch {
			case err != nil:
				retryable := !isNonRetryableApplyError(err)
				if retryable {
					anyRetryable = true
				}
				passFailed = append(passFailed, target.name)
				passErrs = append(passErrs, fmt.Errorf("%s: %w", target.name, err))
				pass.Targets = append(pass.Targets, ControllersConfigTargetOutcome{
					Target:    target.name,
					Status:    ControllersConfigTargetFailed,
					Message:   err.Error(),
					Retryable: retryable,
				})
			case skipReason != "":
				state.skipsByTarget[target.name] = skipReason
				pass.Targets = append(pass.Targets, ControllersConfigTargetOutcome{
					Target:  target.name,
					Status:  ControllersConfigTargetSkipped,
					Message: skipReason,
				})
			default:
				delete(state.skipsByTarget, target.name)
				state.patched[target.name] = true
				pass.Targets = append(pass.Targets, ControllersConfigTargetOutcome{
					Target: target.name,
					Status: ControllersConfigTargetPatched,
				})
			}
		}

		result.MeshSyncCRPatched = state.patched[ControllersConfigTargetMeshSyncCR]
		result.BrokerCRPatched = state.patched[ControllersConfigTargetBrokerCR]
		result.DeploymentOverlayApplied = state.patched[ControllersConfigTargetMeshSyncDeployment]
		result.MeshSyncRestarted = state.meshSyncRestarted
		result.PendingMeshSyncRestart = state.pendingMeshSyncRestart
		result.Skipped = orderedControllersConfigSkips(targets, state.skipsByTarget)
		result.Failed = passFailed
		result.Attempts = attempt
		result.Passes = append(result.Passes, pass)

		if len(passErrs) == 0 {
			result.Retryable = false
			if log != nil {
				log.Debugf("controllers config applied: %+v", result)
			}
			return result, nil
		}

		result.Retryable = anyRetryable && ctx.Err() == nil
		result.TimedOut = goerrors.Is(ctx.Err(), context.DeadlineExceeded)
		if !anyRetryable || attempt == opts.MaxAttempts || ctx.Err() != nil {
			return result, ErrApplyControllersConfig(goerrors.Join(passErrs...))
		}

		delay := ControllersConfigBackoff(opts.InitialBackoff, opts.MaxBackoff, attempt-1)
		if delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				result.Retryable = false
				result.TimedOut = goerrors.Is(ctx.Err(), context.DeadlineExceeded)
				passErrs = append(passErrs, ctx.Err())
				return result, ErrApplyControllersConfig(goerrors.Join(passErrs...))
			case <-timer.C:
			}
		}
	}

	return result, nil
}

func orderedControllersConfigSkips(targets []controllersConfigTargetSpec, skips map[string]string) []string {
	if len(skips) == 0 {
		return nil
	}
	ordered := make([]string, 0, len(skips))
	for _, target := range targets {
		if msg, ok := skips[target.name]; ok && msg != "" {
			ordered = append(ordered, msg)
		}
	}
	return ordered
}

// ControllersConfigBackoff returns the exponential delay before retry
// retryIndex (0-based), starting at initial and capped at max (when > 0).
func ControllersConfigBackoff(initial, max time.Duration, retryIndex int) time.Duration {
	if initial <= 0 {
		return 0
	}
	delay := initial
	for i := 0; i < retryIndex; i++ {
		if max > 0 && (delay >= max || delay > max/2) {
			return max
		}
		delay *= 2
	}
	if max > 0 && delay > max {
		return max
	}
	return delay
}

func isNonRetryableApplyError(err error) bool {
	if err == nil {
		return false
	}
	if goerrors.Is(err, context.Canceled) || goerrors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var syntaxErr *json.SyntaxError
	var unsupportedType *json.UnsupportedTypeError
	var unsupportedValue *json.UnsupportedValueError
	var invalidUnmarshal *json.InvalidUnmarshalError
	var marshalerErr *json.MarshalerError
	if goerrors.As(err, &syntaxErr) ||
		goerrors.As(err, &unsupportedType) ||
		goerrors.As(err, &unsupportedValue) ||
		goerrors.As(err, &invalidUnmarshal) ||
		goerrors.As(err, &marshalerErr) {
		return true
	}
	return k8serrors.IsBadRequest(err) ||
		k8serrors.IsUnauthorized(err) ||
		k8serrors.IsForbidden(err) ||
		k8serrors.IsMethodNotSupported(err) ||
		k8serrors.IsNotAcceptable(err) ||
		k8serrors.IsRequestEntityTooLargeError(err) ||
		k8serrors.IsUnsupportedMediaType(err) ||
		k8serrors.IsInvalid(err)
}

// applyMeshSyncCR server-side-applies the explicitly-set MeshSync fields
// onto the MeshSync custom resource under the meshery-server field manager.
// The applied configuration always describes the complete owned set, so
// fields cleared at every layer are withdrawn and revert to the operator's
// or chart's own values. It returns whether the watch-list changed as a
// result of the apply (which requires a MeshSync restart to take effect,
// since MeshSync reads its CR at startup only).
func applyMeshSyncCR(
	ctx context.Context,
	kubeClient *mesherykube.Client,
	cfg *controllersconfig.MeshSyncConfig,
) (string, bool, error) {
	crClient := kubeClient.DynamicKubeClient.Resource(meshSyncGVR).Namespace(controllersNamespace)
	before, err := crClient.Get(ctx, meshSyncCRName, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) || isNoKindMatch(err) {
			return "MeshSync custom resource not present; watch-list, version, and replica settings apply when the Meshery Operator is deployed", false, nil
		}
		return "", false, err
	}

	spec := map[string]interface{}{}
	if cfg != nil {
		if cfg.Version != nil {
			spec["version"] = *cfg.Version
		}
		if cfg.Replicas != nil {
			spec["size"] = *cfg.Replicas
		}
		if cfg.WatchList != nil {
			// Claim both keys whenever a watch-list is managed: the unused
			// key is set to the empty string (which MeshSync ignores) so a
			// pre-existing chart-set counterpart cannot linger alongside the
			// managed key and trip MeshSync's whitelist-XOR-blacklist
			// validation. Withdrawing the watch-list releases both keys.
			data := map[string]interface{}{"whitelist": "", "blacklist": ""}
			if len(cfg.WatchList.Whitelist) > 0 {
				encoded, err := json.Marshal(watchListWhitelistWireEntries(cfg.WatchList.Whitelist))
				if err != nil {
					return "", false, err
				}
				data["whitelist"] = string(encoded)
			}
			if len(cfg.WatchList.Blacklist) > 0 {
				encoded, err := json.Marshal(cfg.WatchList.Blacklist)
				if err != nil {
					return "", false, err
				}
				data["blacklist"] = string(encoded)
			}
			spec["watch-list"] = map[string]interface{}{"data": data}
		}
	}

	applyConfig := map[string]interface{}{
		"apiVersion": meshSyncGVR.Group + "/" + meshSyncGVR.Version,
		"kind":       "MeshSync",
		"metadata": map[string]interface{}{
			"name":      meshSyncCRName,
			"namespace": controllersNamespace,
		},
		"spec": spec,
	}
	payload, err := json.Marshal(applyConfig)
	if err != nil {
		return "", false, err
	}
	force := true
	after, err := crClient.Patch(ctx, meshSyncCRName, types.ApplyPatchType, payload, metav1.PatchOptions{FieldManager: controllersConfigFieldManager, Force: &force})
	if err != nil {
		return "", false, err
	}
	return "", !watchListDataEqual(before.Object, after.Object), nil
}

// watchListWhitelistWireEntries converts schema whitelist entries into the
// wire shape MeshSync's config parser expects: {"Resource": ..., "Events":
// [...]} with Go-style field names (meshsync unmarshals into an untagged
// struct).
func watchListWhitelistWireEntries(entries []controllersconfig.MeshSyncWatchedResource) []map[string]interface{} {
	wire := make([]map[string]interface{}, 0, len(entries))
	for _, entry := range entries {
		events := make([]string, 0, len(entry.Events))
		for _, ev := range entry.Events {
			events = append(events, string(ev))
		}
		wire = append(wire, map[string]interface{}{
			"Resource": entry.Resource,
			"Events":   events,
		})
	}
	return wire
}

// watchListDataEqual reports whether two MeshSync CR objects carry the same
// effective spec.watch-list.data (whitelist/blacklist), comparing the JSON
// values regardless of formatting. Absent and empty entries are equivalent.
func watchListDataEqual(a, b map[string]interface{}) bool {
	dataOf := func(obj map[string]interface{}) map[string]interface{} {
		if spec, ok := obj["spec"].(map[string]interface{}); ok {
			if wl, ok := spec["watch-list"].(map[string]interface{}); ok {
				if data, ok := wl["data"].(map[string]interface{}); ok {
					return data
				}
			}
		}
		return map[string]interface{}{}
	}
	aData, bData := dataOf(a), dataOf(b)
	for _, key := range []string{"whitelist", "blacklist"} {
		aString, _ := aData[key].(string)
		bString, _ := bData[key].(string)
		if aString == "" && bString == "" {
			continue
		}
		if !jsonStringsEquivalent(aString, bString) {
			return false
		}
	}
	return true
}

// watchListDataHash returns a formatting-independent digest of a MeshSync
// CR object's spec.watch-list.data, or "" when no watch-list is set, so it
// changes exactly when watchListDataEqual would report a difference.
func watchListDataHash(obj map[string]interface{}) string {
	canonical := map[string]interface{}{}
	if spec, ok := obj["spec"].(map[string]interface{}); ok {
		if wl, ok := spec["watch-list"].(map[string]interface{}); ok {
			if data, ok := wl["data"].(map[string]interface{}); ok {
				for _, key := range []string{"whitelist", "blacklist"} {
					raw, _ := data[key].(string)
					if raw == "" {
						continue
					}
					var value interface{}
					if err := json.Unmarshal([]byte(raw), &value); err != nil {
						value = raw
					}
					canonical[key] = value
				}
			}
		}
	}
	if len(canonical) == 0 {
		return ""
	}
	encoded, err := json.Marshal(canonical)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}

// jsonStringsEquivalent reports whether two JSON documents encoded as strings
// carry the same value regardless of formatting.
func jsonStringsEquivalent(a, b string) bool {
	var av, bv interface{}
	if err := json.Unmarshal([]byte(a), &av); err != nil {
		return a == b
	}
	if err := json.Unmarshal([]byte(b), &bv); err != nil {
		return a == b
	}
	return reflect.DeepEqual(av, bv)
}

// applyBrokerCR server-side-applies the explicitly-set Broker fields onto
// the Broker custom resource under the meshery-server field manager, with
// the same complete-owned-set withdrawal semantics as applyMeshSyncCR.
// Broker service changes reconcile in place; version and size changes roll
// the NATS statefulset under operator control.
func applyBrokerCR(
	ctx context.Context,
	kubeClient *mesherykube.Client,
	cfg *controllersconfig.MesheryBrokerConfig,
) (string, error) {
	crClient := kubeClient.DynamicKubeClient.Resource(brokerGVR).Namespace(controllersNamespace)
	if _, err := crClient.Get(ctx, brokerCRName, metav1.GetOptions{}); err != nil {
		if k8serrors.IsNotFound(err) || isNoKindMatch(err) {
			return "Broker custom resource not present; broker settings apply when the Meshery Operator is deployed", nil
		}
		return "", err
	}

	spec := map[string]interface{}{}
	if cfg != nil {
		if cfg.Version != nil {
			spec["version"] = *cfg.Version
		}
		if cfg.Replicas != nil {
			spec["size"] = *cfg.Replicas
		}
		if svc := cfg.Service; svc != nil {
			service := map[string]interface{}{}
			if svc.Type != nil {
				service["type"] = string(*svc.Type)
			}
			if svc.Annotations != nil {
				service["annotations"] = svc.Annotations
			}
			if svc.LoadBalancerClass != nil {
				service["loadBalancerClass"] = *svc.LoadBalancerClass
			}
			if svc.LoadBalancerSourceRanges != nil {
				service["loadBalancerSourceRanges"] = svc.LoadBalancerSourceRanges
			}
			if svc.ExternalEndpointOverride != nil {
				service["externalEndpointOverride"] = *svc.ExternalEndpointOverride
			}
			if len(service) > 0 {
				spec["service"] = service
			}
		}
	}

	applyConfig := map[string]interface{}{
		"apiVersion": brokerGVR.Group + "/" + brokerGVR.Version,
		"kind":       "Broker",
		"metadata": map[string]interface{}{
			"name":      brokerCRName,
			"namespace": controllersNamespace,
		},
		"spec": spec,
	}
	payload, err := json.Marshal(applyConfig)
	if err != nil {
		return "", err
	}
	force := true
	if _, err := crClient.Patch(ctx, brokerCRName, types.ApplyPatchType, payload, metav1.PatchOptions{FieldManager: controllersConfigFieldManager, Force: &force}); err != nil {
		return "", err
	}
	return "", nil
}

// applyMeshSyncDeploymentOverlay server-side-applies Meshery Server's
// env/args overlay onto the MeshSync Deployment. The applied configuration
// always describes the complete set of fields this field manager owns, so
// clearing a knob at every layer withdraws its env entry or argument on the
// next apply. When restartMeshSync is true (watch-list changed), or the
// MeshSync CR watch-list no longer matches the digest recorded on the
// Deployment (a restart owed by an earlier apply that ended early), the pod
// template restart annotation is refreshed; otherwise any previously-applied
// annotation value is carried forward unchanged so the apply itself does not
// roll pods.
func applyMeshSyncDeploymentOverlay(
	ctx context.Context,
	kubeClient *mesherykube.Client,
	cfg *controllersconfig.MeshSyncConfig,
	restartMeshSync bool,
) (string, bool, error) {
	deployment, err := kubeClient.KubeClient.AppsV1().Deployments(controllersNamespace).Get(ctx, meshSyncDeploymentName, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return "MeshSync deployment not present; env and output-filter settings apply when the Meshery Operator has deployed MeshSync", false, nil
		}
		return "", false, err
	}

	currentWatchListHash := ""
	meshSyncCR, err := kubeClient.DynamicKubeClient.Resource(meshSyncGVR).Namespace(controllersNamespace).Get(ctx, meshSyncCRName, metav1.GetOptions{})
	switch {
	case err == nil:
		currentWatchListHash = watchListDataHash(meshSyncCR.Object)
	case k8serrors.IsNotFound(err) || isNoKindMatch(err):
	default:
		return "", false, err
	}
	if deployment.Annotations[meshSyncWatchListHashAnnotation] != currentWatchListHash {
		restartMeshSync = true
	}

	env := []map[string]interface{}{}
	args := []string{}
	if cfg != nil {
		if cfg.RedactSecrets != nil {
			env = append(env, map[string]interface{}{"name": envRedactSecrets, "value": strconv.FormatBool(*cfg.RedactSecrets)})
		}
		if cfg.BrokerContentDedup != nil {
			env = append(env, map[string]interface{}{"name": envBrokerContentDedup, "value": strconv.FormatBool(*cfg.BrokerContentDedup)})
		}
		if cfg.DebugLogging != nil {
			env = append(env, map[string]interface{}{"name": envDebug, "value": strconv.FormatBool(*cfg.DebugLogging)})
		}
		if len(cfg.OutputNamespaces) > 0 {
			args = append(args, "--outputNamespaces="+strings.Join(cfg.OutputNamespaces, ","))
		}
		if len(cfg.OutputResources) > 0 {
			args = append(args, "--outputResources="+strings.Join(cfg.OutputResources, ","))
		}
	}

	container := map[string]interface{}{"name": meshSyncContainerName}
	if len(env) > 0 {
		container["env"] = env
	}
	if len(args) > 0 {
		container["args"] = args
	}

	templateMeta := map[string]interface{}{}
	previousRestartValue := deployment.Spec.Template.Annotations[meshSyncRestartAnnotation]
	restarted := false
	switch {
	case restartMeshSync:
		templateMeta["annotations"] = map[string]interface{}{meshSyncRestartAnnotation: time.Now().UTC().Format(time.RFC3339)}
		restarted = true
	case previousRestartValue != "":
		// Carry the previously-applied annotation forward: dropping it from
		// this manager's applied set would remove it from the pod template,
		// which itself rolls the pods.
		templateMeta["annotations"] = map[string]interface{}{meshSyncRestartAnnotation: previousRestartValue}
	}

	template := map[string]interface{}{
		"spec": map[string]interface{}{
			"containers": []interface{}{container},
		},
	}
	if len(templateMeta) > 0 {
		template["metadata"] = templateMeta
	}

	deploymentMeta := map[string]interface{}{
		"name":      meshSyncDeploymentName,
		"namespace": controllersNamespace,
	}
	if currentWatchListHash != "" {
		deploymentMeta["annotations"] = map[string]interface{}{meshSyncWatchListHashAnnotation: currentWatchListHash}
	}

	applyConfig := map[string]interface{}{
		"apiVersion": "apps/v1",
		"kind":       "Deployment",
		"metadata":   deploymentMeta,
		"spec": map[string]interface{}{
			"template": template,
		},
	}

	payload, err := json.Marshal(applyConfig)
	if err != nil {
		return "", false, err
	}
	force := true
	if _, err := kubeClient.KubeClient.AppsV1().Deployments(controllersNamespace).Patch(ctx, meshSyncDeploymentName, types.ApplyPatchType, payload, metav1.PatchOptions{FieldManager: controllersConfigFieldManager, Force: &force}); err != nil {
		return "", false, err
	}
	return "", restarted, nil
}

// isNoKindMatch reports whether the error indicates the CRD itself is not
// installed on the cluster (embedded-mode clusters never install the
// meshery.io CRDs).
func isNoKindMatch(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(err.Error(), "no matches for kind") ||
		strings.Contains(err.Error(), "could not find the requested resource") ||
		strings.Contains(err.Error(), "the server could not find the requested resource")
}
