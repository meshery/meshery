package handlers

import (
	"context"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/meshery/schemas/models/core"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/meshes"
	"github.com/meshery/meshery/server/models"
	patterncore "github.com/meshery/meshery/server/models/pattern/core"
	"github.com/meshery/meshery/server/models/pattern/patterns"
	"github.com/spf13/viper"

	"github.com/meshery/meshery/server/models/pattern/patterns/k8s"
	"github.com/meshery/meshery/server/models/pattern/planner"
	patternutils "github.com/meshery/meshery/server/models/pattern/utils"

	"github.com/meshery/meshery/server/models/pattern/stages"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/logger"
	events "github.com/meshery/meshkit/models/events"
	meshmodel "github.com/meshery/meshkit/models/meshmodel/registry"
	"github.com/meshery/meshkit/utils"
	meshkube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/meshery/schemas/models/v1beta2/component"
	pattern "github.com/meshery/schemas/models/v1beta3/design"
	"github.com/pkg/errors"
	kubeerror "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/restmapper"

	patternHelpers "github.com/meshery/meshkit/models/patterns"
	"gorm.io/gorm"
)

const maxDesignEnginePayloadSize = 4 << 20 // 4 MiB

// PatternFileHandler handles deploy and undeploy requests for pattern files.
// Request bodies are limited to maxDesignEnginePayloadSize (4 MiB): oversized
// bodies return HTTP 413, and other read errors return HTTP 400 (both with
// ErrRequestBodyCode).
func (h *Handler) PatternFileHandler(
	rw http.ResponseWriter,
	r *http.Request,
	prefObj *models.Preference,
	user *models.User,
	provider models.Provider,
) {
	userID := user.ID
	token, ok := r.Context().Value(models.TokenCtxKey).(string)
	if !ok {
		tokenErr := ErrRetrieveUserToken(fmt.Errorf("failed to retrieve user token"))
		h.log.Error(tokenErr)
		writeMeshkitError(rw, tokenErr, http.StatusInternalServerError)
		return
	}
	var payload models.MesheryPatternFileDeployPayload
	var patternFileByte []byte

	// Read the PatternFile, bounded so an oversized body cannot
	// exhaust server memory.
	body, err := io.ReadAll(http.MaxBytesReader(rw, r.Body, maxDesignEnginePayloadSize))
	if err != nil {
		h.log.Error(ErrRequestBody(err))
		var maxBytesErr *http.MaxBytesError
		if stderrors.As(err, &maxBytesErr) {
			writeMeshkitError(rw, ErrRequestBody(err), http.StatusRequestEntityTooLarge)
			return
		}
		writeMeshkitError(rw, ErrRequestBody(err), http.StatusBadRequest)
		return
	}

	if err := json.Unmarshal(body, &payload); err != nil {
		h.log.Error(ErrRequestBody(err))
		writeMeshkitError(rw, ErrDecoding(err, "design engine request"), http.StatusBadRequest)
		return
	}

	patternFileByte = []byte(payload.PatternFile)

	queryParams, err := extractBoolQueryParams(r, "dryRun", "skipCRD", "verify", "upgrade", "wait", "perContextDependencies")
	if err != nil {
		h.log.Error(err)
		writeMeshkitError(rw, err, http.StatusBadRequest)
		return
	}
	isDryRun := queryParams["dryRun"]
	skipCRDAndOperator := queryParams["skipCRD"]
	validate := queryParams["verify"]
	upgradeExistingRelease := queryParams["upgrade"]
	// wait is opt-in and off by default: without it deploy/undeploy succeed
	// when the API server accepts each component, as before.
	waitForReady := queryParams["wait"]
	// perContextDependencies is opt-in and off by default: without it a
	// dependency failure on one cluster withholds dependents on every cluster.
	perContextDependencies := queryParams["perContextDependencies"]
	waitTimeout, err := extractWaitTimeout(r, waitForReady)
	if err != nil {
		h.log.Error(err)
		writeMeshkitError(rw, err, http.StatusBadRequest)
		return
	}

	isDelete := r.Method == http.MethodDelete
	action := "deploy"
	if isDelete {
		action = "undeploy"
	}
	patternID := payload.PatternID

	isDesignInAlpha2Format, err := patternutils.IsDesignInAlpha2Format(payload.PatternFile)
	if err != nil {
		err = ErrPatternFile(err)
		event := events.NewEvent().ActedUpon(payload.PatternID).FromSystem(*h.SystemID).FromOwner(userID).WithCategory("pattern").WithAction("view").WithDescription("Failed to parse design").WithMetadata(patternErrorEventMetadata(r, payload.PatternID, "", "", err)).Build()
		h.persistAndPublish(provider, token, userID, event)
		h.log.Error(err)
		writeMeshkitError(rw, err, http.StatusBadRequest)
		return
	}

	if isDesignInAlpha2Format {
		eventBuilder := events.NewEvent().ActedUpon(patternID).FromSystem(*h.SystemID).FromOwner(userID).WithCategory("pattern").WithAction("convert")

		_, patternFileStr, err := h.convertV1alpha2ToV1beta3(&models.MesheryPattern{
			ID:          &patternID,
			PatternFile: payload.PatternFile,
		}, eventBuilder)

		event := eventBuilder.Build()
		h.persistAndPublish(provider, token, userID, event)

		if err != nil {
			h.log.Error(err)
			status := http.StatusInternalServerError
			switch meshkiterrors.GetCode(err) {
			case ErrParsePatternCode, ErrConvertPatternCode:
				status = http.StatusBadRequest
			}
			writeMeshkitError(rw, err, status)
			return
		}
		patternFileByte = []byte(patternFileStr)
	}

	patternFile, err := patterncore.NewPatternFile(patternFileByte)
	if err != nil {
		h.log.Error(ErrPatternFile(err))
		writeMeshkitError(rw, ErrPatternFile(err), http.StatusBadRequest)
		return
	}

	// hydrate pattern before processing to fill in any missing details
	if errs := patternHelpers.HydratePattern(&patternFile, h.registryManager); errs != nil {
		h.log.Warnf("failed to hydrate pattern: %v", errs)
	}

	if patternID == uuid.Nil {
		patternID = patternFile.ID
	}

	patternFile.ID = patternID
	// Generate the pattern file object
	description := fmt.Sprintf("%sed design '%s'", action, patternFile.Name)

	if isDryRun {
		action = "dry-run"
		description = fmt.Sprintf("Dry Run completed for design '%s'", patternFile.Name)
	}

	if action == "deploy" {
		description = fmt.Sprintf("Deployment completed for design '%s'", patternFile.Name)
	}

	opts := &patterncore.ProcessPatternOptions{
		Context:                r.Context(),
		Provider:               provider,
		Pattern:                patternFile,
		PrefObj:                prefObj,
		UserID:                 user.ID.String(),
		IsDelete:               isDelete,
		Validate:               validate,
		DryRun:                 isDryRun,
		SkipCRDAndOperator:     skipCRDAndOperator,
		UpgradeExistingRelease: upgradeExistingRelease,
		WaitForReady:           waitForReady,
		WaitTimeout:            waitTimeout,
		PerContextDependencies: perContextDependencies,
		SkipPrintLogs:          viper.GetBool("DEBUG"),
		Registry:               h.registryManager,
		EventBroadcaster:       h.config.EventBroadcaster,
		Log:                    h.log,
	}
	response, err := _processPattern(opts)

	eventBuilder := events.NewEvent().ActedUpon(patternID).FromOwner(userID).FromSystem(*h.SystemID).WithCategory("pattern").WithAction(action)

	if err != nil {
		err := ErrPatternDeploy(err, patternFile.Name)
		// No outcome counts here: the response that comes with an error can
		// omit targets (a cluster whose client could not be created is skipped
		// without an outcome), so counts could report a component as succeeded
		// that never reached every target.
		metadata := patternErrorEventMetadata(r, patternID, patternFile.Name, string(patternFile.Version), err)

		event := eventBuilder.WithSeverity(events.Error).WithDescription(fmt.Sprintf("Failed to %s design '%s'.", action, patternFile.Name)).WithMetadata(metadata).Build()
		h.persistAndPublish(provider, token, userID, event)

		h.log.Error(err)
		writeMeshkitError(rw, err, http.StatusInternalServerError)
		return
	}

	// The raw response embeds every component, so the event carries only its
	// status and per-component errors.
	summary := summarizePatternProcessResponse(response)
	metadata := buildPatternProcessEventMetadata(summary, models.ServerURLFromRequest(r), patternID, patternFile.Name, string(patternFile.Version))
	description = fmt.Sprintf("%s.", description)
	if isDelete {
		description += ignoredUndeployNotice(patternFile.Components, metadata)
	}

	// action is deploy, undeploy or dry-run; a dry-run event stays Informational.
	severity := events.Informational
	if action == "deploy" || action == "undeploy" {
		addOutcomeCounts(metadata, summary)
		severity, description = deploymentOutcomeEvent(action, summary, patternFile.Name, description)
	}
	event := eventBuilder.WithSeverity(severity).WithDescription(description).WithMetadata(metadata).Build()

	h.persistAndPublish(provider, token, userID, event)

	ec := json.NewEncoder(rw)
	_ = ec.Encode(response)
}

// patternErrorEventMetadata builds the metadata of a failed pattern event:
// the design's identity and the MeshKit error, never the design or the
// request payload.
func patternErrorEventMetadata(r *http.Request, designID core.Uuid, name, version string, err error) map[string]interface{} {
	metadata := models.DesignEventIdentity(models.ServerURLFromRequest(r), designID, name, version)
	metadata["error"] = err
	return metadata
}

func _processPattern(opts *patterncore.ProcessPatternOptions) (map[string]interface{}, error) {
	resp := make(map[string]interface{})

	// Get the token from the context
	token, ok := opts.Context.Value(models.TokenCtxKey).(string)
	if !ok {
		return nil, ErrRetrieveUserToken(fmt.Errorf("token not found in the context"))
	}

	// Get the kubehandler from the context
	k8scontexts, ok := opts.Context.Value(models.KubeClustersKey).([]models.K8sContext)
	if !ok || len(k8scontexts) == 0 {
		return nil, ErrInvalidKubeHandler(fmt.Errorf("meshery server failed to interact with the Kubernetes cluster due to the cluster not being available"), opts.Pattern.Name)
	}

	var ctxToconfig = make(map[string]string)
	contextIDs := make([]string, 0, len(k8scontexts))
	for _, ctx := range k8scontexts {
		cfg, err := ctx.GenerateKubeConfig()
		if err != nil {
			return nil, ErrInvalidKubeConfig(fmt.Errorf("failed to find Kubernetes config"), "_processPattern couldn't find a valid Kubernetes config")
		}
		ctxToconfig[ctx.ID] = string(cfg)
		contextIDs = append(contextIDs, ctx.ID)
	}

	internal := func(mk8scontext []models.K8sContext) (map[string]interface{}, error) {
		sip := &serviceInfoProvider{
			token:      token,
			provider:   opts.Provider,
			opIsDelete: opts.IsDelete,
		}
		sap := &serviceActionProvider{
			token:                  token,
			log:                    opts.Log,
			provider:               opts.Provider,
			prefObj:                opts.PrefObj,
			userID:                 opts.UserID,
			registry:               opts.Registry,
			skipPrintLogs:          opts.SkipPrintLogs,
			skipCrdAndOperator:     opts.SkipCRDAndOperator,
			upgradeExistingRelease: opts.UpgradeExistingRelease,
			waitForReady:           opts.WaitForReady,
			waitTimeout:            opts.WaitTimeout,
			perContextDependencies: opts.PerContextDependencies,
			ctxTokubeconfig:        ctxToconfig,
			accumulatedMsgs:        []string{},
			err:                    nil,
			eventsChannel:          opts.EventBroadcaster,
			opIsDelete:             opts.IsDelete,
			patternName:            strings.ToLower(opts.Pattern.Name),
		}

		chain := stages.CreateChain()
		chain.
			// Add(stages.Import(sip, sap)).
			Add(stages.Format()).
			// Add(stages.ServiceIdentifierAndMutator(sip, sap)).
			Add(stages.FillerFor(sip, opts.SkipPrintLogs)).
			// Calling this stage `The Validation stage` is a bit deceiving considering
			// that the validation stage also formats the `data` (chain function parameter) that the
			// subsequent stages depend on.
			// We are skipping the `Validation` based on "verify" query paramerter
			Add(stages.Validator(sip, sap, opts.Validate)) // not required as client side RJSF validation is enough, but for mesheryctl client it's required
		if opts.DryRun {
			chain.Add(stages.DryRun(sip, sap))
			if !opts.IsDelete {
				chain.Add(stages.ResourceCapacity(sip, sap))
			}
		}
		if !opts.DryRun {
			if opts.WaitForReady {
				// Reject adapter-provisioned components before anything
				// is provisioned, not when the plan reaches them after
				// earlier components have already been applied.
				chain.Add(sap.rejectAdapterComponentsForWaitStage())
			}
			if opts.PerContextDependencies {
				// Reject adapter-provisioned components before anything
				// is provisioned because adapter outcomes cannot reliably
				// be attributed to each selected context.
				chain.Add(sap.rejectAdapterComponentsForPerContextDependenciesStage())
			}
			chain.
				Add(stages.ProvisionWithOptions(sip, sap, sap.log, stages.ProvisionOptions{
					PerContextDependencies: opts.PerContextDependencies,
					ContextIDs:             contextIDs,
				}))
			// Removed Persist stage
			// Add(stages.Persist(sip, sap, sap.log))
		}
		chain.
			Add(func(data *stages.Data, err error, next stages.ChainStageNextFunction) {
				data.Lock.Lock()
				for k, v := range data.Other {
					var key string
					if strings.HasSuffix(k, stages.ProvisionSuffixKey) {
						key, _ = strings.CutSuffix(k, stages.ProvisionSuffixKey)
					}
					if k == stages.DryRunResponseKey || k == stages.ResourceCapacityResponseKey {
						key = k
					}
					resp[key] = v
				}
				data.Lock.Unlock()
				sap.err = err
			}).
			Process(&stages.Data{
				Ctx:                           opts.Context,
				Pattern:                       &opts.Pattern,
				Other:                         map[string]interface{}{},
				DeclartionToDefinitionMapping: make(map[core.Uuid]component.ComponentDefinition),
			})
		return resp, sap.err
	}
	return internal(k8scontexts)
}

type serviceInfoProvider struct {
	provider   models.Provider
	token      string
	opIsDelete bool
}

func (sip *serviceInfoProvider) GetMesheryPatternResource(name, namespace, typ, oamType string) (*core.Uuid, error) {
	const page = "0"
	const pageSize = "1"
	res, err := sip.provider.GetMesheryPatternResources(sip.token, page, pageSize, "", "", name, namespace, typ, oamType)
	if err != nil {
		return nil, err
	}

	if res != nil && len(res.Resources) > 0 && res.Resources[0] != nil && res.Resources[0].ID != nil {
		return res.Resources[0].ID, nil
	}

	return nil, fmt.Errorf("resource not found")
}

func (sip *serviceInfoProvider) IsDelete() bool {
	return sip.opIsDelete
}

type serviceActionProvider struct {
	token    string
	log      logger.Handler
	provider models.Provider
	prefObj  *models.Preference
	// kubeClient      *meshkube.Client
	ctxTokubeconfig map[string]string
	opIsDelete      bool
	userID          string
	// kubeconfig  []byte
	// kubecontext     *models.K8sContext
	skipCrdAndOperator     bool
	upgradeExistingRelease bool
	waitForReady           bool
	waitTimeout            time.Duration
	perContextDependencies bool
	skipPrintLogs          bool
	accumulatedMsgs        []string
	err                    error
	eventsChannel          *models.Broadcast
	registry               *meshmodel.RegistryManager
	patternName            string
}

func (sap *serviceActionProvider) GetRegistry() *meshmodel.RegistryManager {
	return sap.registry
}

func (sap *serviceActionProvider) Log(msg string) {
	if sap.log != nil {
		sap.log.Info(msg)
	}
}
func (sap *serviceActionProvider) Terminate(err error) {
	if !sap.skipPrintLogs {
		sap.log.Error(err)
	}
	sap.err = err
}
func (sap *serviceActionProvider) Mutate(p *pattern.PatternFile) {
	//TODO: externalize these mutation rules with policies.
	//1. Enforce the deployment of CRDs before other resources
	//
	// A dependency names another component of the same design by its name, so
	// each non-CRD component is made to depend on the CRD's name. A component
	// never depends on itself.
	for _, crd := range p.Components {
		if crd.Component.Kind != "CustomResourceDefinition" {
			continue
		}

		for _, comp := range p.Components {
			if comp.Component.Kind == "CustomResourceDefinition" {
				continue
			}

			dependsOn, err := planner.DeclaredDependencies(p.Name, comp)
			if err != nil {
				sap.log.Error(err)
				sap.Terminate(err)
				return
			}

			if slices.Contains(dependsOn, crd.DisplayName) {
				continue
			}

			if comp.Metadata.AdditionalProperties == nil {
				comp.Metadata.AdditionalProperties = map[string]interface{}{}
			}

			comp.Metadata.AdditionalProperties["dependsOn"] = append(dependsOn, crd.DisplayName)
		}
	}
}

// DryRun executes server-side dry-run validation of the specified components across all target Kubernetes contexts.
// It pre-scans declared namespaces and kinds in the design to handle dependencies and initializes discovery RESTMappers per cluster.
// Returns ComponentName -> ContextID -> Response.
func (sap *serviceActionProvider) DryRun(comps []*component.ComponentDefinition) (resp map[string]map[string]patterncore.DryRunResponseWrapper, err error) {
	// 1. Scan all components in the design/pattern and collect declared namespaces and kinds
	declaredNamespaces := collectDeclaredNamespaces(comps)
	declaredKinds := collectDeclaredKinds(comps)

	// 2. Initialize meshkube.Client and DiscoveryRESTMapper ONCE per target cluster before looping over components
	type clusterContext struct {
		client *meshkube.Client
		opts   k8s.DryRunOptions
	}
	clusters := make(map[string]clusterContext, len(sap.ctxTokubeconfig))
	for ctxID, kc := range sap.ctxTokubeconfig {
		cl, err := meshkube.New([]byte(kc))
		if err != nil {
			return resp, err
		}
		var mapper meta.RESTMapper
		if cl.KubeClient != nil {
			gr, err := restmapper.GetAPIGroupResources(cl.KubeClient.Discovery())
			if len(gr) > 0 {
				mapper = restmapper.NewDiscoveryRESTMapper(gr)
			}
			if err != nil && sap.log != nil {
				sap.log.Warn(fmt.Errorf("discovery RESTMapper failed on context %s, falling back to default mapping: %w", ctxID, err))
			}
		}
		clusters[ctxID] = clusterContext{client: cl, opts: k8s.DryRunOptions{
			RESTMapper:          mapper,
			DeclaredNamespaces:  declaredNamespaces,
			DeclaredKinds:       declaredKinds,
			CreatableNamespaces: make(map[string]bool),
		}}
	}

	// 3. Loop over components and dry-run them across initialized clusters
	for _, cmp := range comps {
		for ctxID, cluster := range clusters {
			dResp, err := dryRunComponent(cluster.client, cmp, sap.opIsDelete, cluster.opts)
			if err != nil {
				return resp, err
			}
			if resp == nil {
				resp = make(map[string]map[string]patterncore.DryRunResponseWrapper)
			}
			if resp[cmp.DisplayName] == nil {
				resp[cmp.DisplayName] = make(map[string]patterncore.DryRunResponseWrapper)
			}
			resp[cmp.DisplayName][ctxID] = dResp
		}
	}
	return
}

// ResourceCapacity computes the resource capacity and scheduling preview across all target Kubernetes contexts.
// It inspects workloads in the design, queries MeshSync cluster records, and estimates CPU & Memory fit.
func (sap *serviceActionProvider) ResourceCapacity(comps []*component.ComponentDefinition) (map[string]*patterncore.ResourceCapacityPreview, error) {
	resp := make(map[string]*patterncore.ResourceCapacityPreview)

	if len(sap.ctxTokubeconfig) == 0 {
		return resp, nil
	}

	var db *gorm.DB
	if sap.provider != nil && sap.provider.GetGenericPersister() != nil {
		db = sap.provider.GetGenericPersister().DB
	}

	for ctxID := range sap.ctxTokubeconfig {
		clusterName := ctxID
		clusterIDs := []string{ctxID}

		if sap.provider != nil {
			if k8sCtx, err := sap.provider.GetK8sContext(sap.token, ctxID); err == nil {
				if k8sCtx.Name != "" {
					clusterName = k8sCtx.Name
				}
				if k8sCtx.KubernetesServerID != nil && k8sCtx.KubernetesServerID.String() != "" {
					clusterIDs = append(clusterIDs, k8sCtx.KubernetesServerID.String())
				}
				if k8sCtx.ConnectionID != "" && k8sCtx.ConnectionID != ctxID {
					clusterIDs = append(clusterIDs, k8sCtx.ConnectionID)
				}
			}
		}

		clusterCap := patterncore.GetClusterNodeCapacityFromPersister(db, clusterIDs)
		preview := patterncore.CalculateResourceCapacity(ctxID, clusterName, comps, clusterCap)
		resp[ctxID] = preview
	}

	return resp, nil
}

// collectDeclaredNamespaces returns the names of the Namespace components declared in the design.
func collectDeclaredNamespaces(comps []*component.ComponentDefinition) map[string]bool {
	declaredNamespaces := make(map[string]bool)
	for _, cmp := range comps {
		if cmp == nil || !strings.EqualFold(cmp.Component.Kind, "Namespace") {
			continue
		}
		if nsName := getNamespaceNameFromComponent(cmp); nsName != "" {
			declaredNamespaces[nsName] = true
		}
	}
	return declaredNamespaces
}

// collectDeclaredKinds returns the kinds, in each version served, that the custom resource definitions of the design
// add to the cluster on deploy.
func collectDeclaredKinds(comps []*component.ComponentDefinition) map[schema.GroupVersionKind]bool {
	declaredKinds := make(map[schema.GroupVersionKind]bool)
	for _, cmp := range comps {
		if cmp == nil || cmp.Component.Kind != "CustomResourceDefinition" {
			continue
		}
		group, _, _ := unstructured.NestedString(cmp.Configuration, "spec", "group")
		kind, _, _ := unstructured.NestedString(cmp.Configuration, "spec", "names", "kind")
		spec, _ := cmp.Configuration["spec"].(map[string]interface{})
		versions, _ := spec["versions"].([]interface{})
		for _, v := range versions {
			version, _ := v.(map[string]interface{})
			name, _ := version["name"].(string)
			if served, _ := version["served"].(bool); served && group != "" && kind != "" && name != "" {
				declaredKinds[schema.GroupVersionKind{Group: group, Version: name, Kind: kind}] = true
			}
		}
	}
	return declaredKinds
}

// getNamespaceNameFromComponent returns the name a Namespace component is created with on deploy.
// meshkit's converter.CreateK8sResourceStructure sets metadata.name to the component's DisplayName and
// ignores metadata.name in the configuration, so DisplayName is the only name dry-run may register.
func getNamespaceNameFromComponent(cmp *component.ComponentDefinition) string {
	if cmp == nil {
		return ""
	}
	return cmp.DisplayName
}

// dryRunComponent executes dry-run validation for a single component against a Kubernetes cluster client,
// applying the discovery REST mapping and the namespaces and kinds declared in the design from opts.
func dryRunComponent(cl *meshkube.Client, cmd *component.ComponentDefinition, isDelete bool, opts k8s.DryRunOptions) (patterncore.DryRunResponseWrapper, error) {
	st, ok, err := k8s.DryRunHelper(cl, *cmd, isDelete, opts)
	cmpCopy := *cmd
	dResp := patterncore.DryRunResponseWrapper{Success: ok, Component: &cmpCopy}
	if ok {
		if !isDelete {
			dResp.Component.Configuration = filterConfiguration(st)
		}
	} else if err != nil && (len(st) == 0 || st["status"] != "Failure") {
		dResp.Error = &patterncore.DryRunResponse{Status: err.Error()}
	} else {
		dResp.Error = parseDryRunFailure(st, cmd.DisplayName)
	}
	return dResp, nil
}

func filterConfiguration(configuration map[string]interface{}) map[string]interface{} {
	filteredConfiguration := make(map[string]interface{})
	for k, v := range configuration {
		if k != "apiVersion" && k != "kind" && k != "metadata" {
			filteredConfiguration[k] = v
		}
	}
	return filteredConfiguration
}

func parseDryRunFailure(settings map[string]interface{}, name string) *patterncore.DryRunResponse {
	byt, err := json.Marshal(settings)
	if err != nil {
		return nil
	}
	var kubeStatus metav1.Status
	err = json.Unmarshal(byt, &kubeStatus)
	if err != nil {
		return nil
	}
	dResp := patterncore.DryRunResponse{}
	if kubeStatus.Status != "" {
		dResp.Status = kubeStatus.Status
	}

	_, longDescription, _, _ := utils.ParseKubeStatusErr(&kubeerror.StatusError{
		ErrStatus: kubeStatus,
	})

	dResp.Causes = make([]patterncore.DryRunFailureCause, 0)
	if kubeStatus.Details != nil && len(kubeStatus.Details.Causes) > 0 {
		for i, c := range kubeStatus.Details.Causes {
			var msg string
			if i+1 < len(longDescription) && longDescription[i+1] != "" {
				msg = longDescription[i+1]
			} else if c.Message != "" {
				msg = c.Message
			} else {
				msg = kubeStatus.Message
			}
			field := "unknown"
			typ := "Failure"

			if c.Field != "" {
				field = name + "." + getComponentFieldPathFromK8sFieldPath(c.Field)
			}
			if c.Type != "" {
				typ = string(c.Type)
			}

			failureCase := patterncore.DryRunFailureCause{Message: msg, FieldPath: field, Type: typ}
			dResp.Causes = append(dResp.Causes, failureCase)
		}
	} else {
		// Without per-cause details, the status reason (e.g. Forbidden) is what
		// tells the user why Kubernetes rejected the component.
		typ := "Failure"
		if kubeStatus.Reason != "" {
			typ = string(kubeStatus.Reason)
		}
		for _, msg := range longDescription {
			failureCase := patterncore.DryRunFailureCause{
				Message:   msg,
				FieldPath: "unknown",
				Type:      typ,
			}
			dResp.Causes = append(dResp.Causes, failureCase)
		}
	}

	return &dResp
}

func getComponentFieldPathFromK8sFieldPath(path string) (newpath string) {
	if strings.HasPrefix(path, "metadata.") {
		path = strings.TrimPrefix(path, "metadata.")
		paths := strings.Split(path, ".")
		if len(paths) != 0 {
			if paths[0] == "name" || paths[0] == "namespace" || paths[0] == "labels" || paths[0] == "annotations" {
				return paths[0]
			}
		}
		return
	}
	return fmt.Sprintf("%s.%s", "settings", path)
}

// rejectAdapterComponentsForWaitStage is the chain stage between validation
// and provisioning that rejects a wait-for-ready design containing
// adapter-provisioned components. It runs after the Validator stage, which
// resolves every component's definition, and before the Provision stage, so
// no component of the design has been applied yet when it fails.
func (sap *serviceActionProvider) rejectAdapterComponentsForWaitStage() stages.ChainStageFunction {
	return func(data *stages.Data, err error, next stages.ChainStageNextFunction) {
		if err != nil {
			sap.Terminate(err)
			return
		}
		if err := sap.rejectAdapterComponentsForWait(data); err != nil {
			sap.Terminate(err)
			return
		}
		if next != nil {
			next(data, nil)
		}
	}
}

// rejectAdapterComponentsForWait names every component of the design that
// would be provisioned through an adapter, which cannot report readiness.
// A component is adapter-provisioned exactly when the host the Provision
// stage would dispatch it to carries a port, mirroring how Provision itself
// tells the two fulfillment paths apart.
func (sap *serviceActionProvider) rejectAdapterComponentsForWait(data *stages.Data) error {
	return sap.rejectAdapterComponentsForFeature(data, "wait-for-ready")
}

// rejectAdapterComponentsForPerContextDependenciesStage rejects a design
// containing adapter-provisioned components before provisioning starts when
// per-context dependency evaluation is enabled.
func (sap *serviceActionProvider) rejectAdapterComponentsForPerContextDependenciesStage() stages.ChainStageFunction {
	return func(data *stages.Data, err error, next stages.ChainStageNextFunction) {
		if err != nil {
			sap.Terminate(err)
			return
		}
		if err := sap.rejectAdapterComponentsForPerContextDependencies(data); err != nil {
			sap.Terminate(err)
			return
		}
		if next != nil {
			next(data, nil)
		}
	}
}

func (sap *serviceActionProvider) rejectAdapterComponentsForPerContextDependencies(data *stages.Data) error {
	return sap.rejectAdapterComponentsForFeature(data, "per-context dependency evaluation")
}

func (sap *serviceActionProvider) rejectAdapterComponentsForFeature(data *stages.Data, feature string) error {
	if sap.registry == nil {
		return fmt.Errorf("%s cannot be checked for adapter-provisioned components without the registry", feature)
	}
	var adapterComponents []string
	for _, comp := range data.Pattern.Components {
		if comp == nil {
			continue
		}
		definition, ok := data.DeclartionToDefinitionMapping[comp.ID]
		if !ok {
			definition = *comp
		}
		for _, host := range stages.GenerateHosts(definition, sap.registry) {
			if _, isAdapter := host.Metadata["port"]; isAdapter {
				adapterComponents = append(adapterComponents, comp.DisplayName)
				break
			}
		}
	}
	if len(adapterComponents) > 0 {
		return fmt.Errorf("%s is not supported for adapter-provisioned components: %s", feature, strings.Join(adapterComponents, ", "))
	}
	return nil
}

func (sap *serviceActionProvider) Provision(ccp stages.CompConfigPair) ([]patterns.DeploymentMessagePerContext, error) { // Marshal the component
	// jsonComp, err := json.Marshal(ccp.Component)
	// if err != nil {
	// 	return nil, fmt.Errorf("failed to serialize the data: %s", err)
	// }

	// Marshal the configuration
	// configuration attribute removed.
	// jsonConfig, err := json.Marshal(ccp.Configuration)
	// if err != nil {
	// 	return nil, fmt.Errorf("failed to serialize the data: %s", err)
	// }

	if sap.waitForReady {
		// Adapters apply through gRPC and cannot report readiness, so
		// waiting there would silently not wait. Fail explicitly instead,
		// checking every host before provisioning on any of them: a local
		// host listed first must not apply the component (and return)
		// before an adapter host is seen. The design-wide check in
		// rejectAdapterComponentsForWaitStage normally catches this
		// before provisioning starts; this keeps direct callers honest.
		for _, host := range ccp.Hosts {
			if _, isAdapter := host.Metadata["port"]; isAdapter {
				return nil, fmt.Errorf("wait-for-ready is not supported for adapter-provisioned component %s", ccp.Component.DisplayName)
			}
		}
	}

	if sap.perContextDependencies {
		for _, host := range ccp.Hosts {
			if _, isAdapter := host.Metadata["port"]; isAdapter {
				return nil, fmt.Errorf("per-context dependency evaluation is not supported for adapter-provisioned component %s", ccp.Component.DisplayName)
			}
		}
	}

	msgs := []patterns.DeploymentMessagePerContext{}
	for _, host := range ccp.Hosts {
		// Hack until adapters fix the concurrent client
		// creation issue: https://github.com/meshery/meshery-adapter-library/issues/32
		time.Sleep(50 * time.Microsecond)
		sap.log.Debug("Execute operations on: ", host.Kind)

		_hostPort, ok := host.Metadata["port"]
		// Local call
		if !ok {
			var kconfigs []string
			if ccp.ContextID != "" {
				kc, exists := sap.ctxTokubeconfig[ccp.ContextID]
				if !exists {
					return nil, fmt.Errorf("kubeconfig not found for context %s", ccp.ContextID)
				}
				kconfigs = []string{kc}
			} else {
				for _, v := range sap.ctxTokubeconfig {
					kconfigs = append(kconfigs, v)
				}
			}
			ctx := ccp.Context
			if ctx == nil {
				ctx = context.TODO()
			}
			resp, err := patterns.ProcessWithOptions(
				ctx,
				kconfigs,
				[]component.ComponentDefinition{ccp.Component},
				sap.opIsDelete,
				sap.patternName,
				sap.eventsChannel,
				sap.userID,
				sap.provider,
				host,
				sap.skipCrdAndOperator,
				sap.upgradeExistingRelease,
				k8s.DeployOptions{WaitForReady: sap.waitForReady, WaitTimeout: sap.waitTimeout},
			)
			if ccp.ContextID != "" {
				for i := range resp {
					if resp[i].SystemName == "" {
						resp[i].SystemName = ccp.ContextID
					}
				}
			}
			return resp, err
		}

		hostName, err := utils.Cast[string](host.Metadata["host_name"])
		if err != nil {
			return nil, fmt.Errorf("error execute operation on %v: %v", host, err)
		}

		hostPort, err := utils.Cast[int](_hostPort)
		if err != nil {
			return nil, fmt.Errorf("error execute operation on %v: %v", host, err)
		}

		ctx := ccp.Context
		if ctx == nil {
			ctx = context.TODO()
		}
		msg, err := sap.provisionOnAdapter(ctx, hostName, hostPort, ccp.Component)
		if err != nil {
			return nil, err
		}
		msgs = append(msgs, msg)
	}

	return msgs, nil
}

// provisionOnAdapter provisions comp through one gRPC adapter, closing its client
// on return so hosts do not hold connections open until Provision ends.
func (sap *serviceActionProvider) provisionOnAdapter(ctx context.Context, hostName string, hostPort int, comp component.ComponentDefinition) (patterns.DeploymentMessagePerContext, error) {
	if ctx == nil {
		ctx = context.TODO()
	}
	addr := hostName
	if hostPort != 0 {
		addr += ":" + strconv.Itoa(hostPort)
	}
	// Create mesh client
	mClient, err := meshes.CreateClient(
		ctx,
		addr,
	)
	if err != nil {
		return patterns.DeploymentMessagePerContext{}, fmt.Errorf("error creating a mesh client: %v", err)
	}
	defer func() {
		_ = mClient.Close()
	}()

	// Else it is an  adapter call
	//TODO: Accommodate gRPC calls to use context mapping with kubeconfig
	var kconfigs []string
	for _, v := range sap.ctxTokubeconfig {
		kconfigs = append(kconfigs, v)
	}
	compStr, err := utils.Marshal(comp)
	if err != nil {
		err = errors.Wrapf(err, "error marshalling component \"%s\" of type : %s", comp.DisplayName, comp.Component.Kind)
		return patterns.DeploymentMessagePerContext{}, err
	}
	resp, err := mClient.MClient.Provision(ctx, &meshes.ProvisionRequest{
		Username:     sap.userID,
		DeleteOp:     sap.opIsDelete,
		KubeConfigs:  kconfigs,
		Declarations: []string{compStr},
	})
	success := err == nil
	return patterns.DeploymentMessagePerContext{
		SystemName: hostName,
		Location:   fmt.Sprintf("%s:%s", hostName, strconv.Itoa(hostPort)),
		Summary: []patterns.DeploymentMessagePerComp{
			{
				Kind:       comp.Component.Kind,
				Model:      comp.Model.Name,
				CompName:   comp.DisplayName,
				DesignName: sap.patternName,
				Success:    success,
				Message:    resp.GetMessage(),
				Error:      err,
			},
		},
	}, nil
}

// func (sap *serviceActionProvider) Persist(name string, svc patterncore.Service, isUpdate bool) error {
// 	if !sap.opIsDelete {
// 		if isUpdate {
// 			// Do nothing
// 			return nil
// 		}

// 		_, err := sap.provider.SaveMesheryPatternResource(
// 			sap.token,
// 			&models.PatternResource{
// 				ID:        svc.ID,
// 				Name:      name,
// 				Namespace: svc.Namespace,
// 				Type:      svc.Type,
// 				OAMType:   "workload",
// 			},
// 		)

// 		return err
// 	}

// 	return sap.provider.DeleteMesheryPatternResource(
// 		sap.token,
// 		svc.ID.String(),
// 	)
// }

// maxWaitTimeout caps a caller-supplied waitTimeout. The wait holds the
// deploy request open, so an unbounded value (waitTimeout=24h) would pin
// it far past any rollout worth waiting for.
const maxWaitTimeout = 30 * time.Minute

// extractWaitTimeout reads the optional waitTimeout query parameter (a Go
// duration such as "90s" or "2m") bounding a wait-for-ready deploy. Absent
// means the deploy default. It is only meaningful together with wait=true,
// so without wait the parameter is ignored entirely rather than validated:
// a stray or stale waitTimeout must not fail a deploy that is not waiting.
func extractWaitTimeout(r *http.Request, waitForReady bool) (time.Duration, error) {
	if !waitForReady {
		return 0, nil
	}
	// Parse the pair directly: URL.Query() silently drops a pair whose
	// percent-encoding is malformed (waitTimeout=%zz), which would fall
	// back to the default timeout instead of rejecting the invalid value.
	raw := ""
	for _, pair := range strings.Split(r.URL.RawQuery, "&") {
		rawName, rawValue, _ := strings.Cut(pair, "=")
		name, err := url.QueryUnescape(rawName)
		if err != nil || name != "waitTimeout" {
			continue
		}
		value, err := url.QueryUnescape(rawValue)
		if err != nil {
			return 0, ErrInvalidWaitTimeout(rawValue)
		}
		raw = value
		break
	}
	if raw == "" {
		return 0, nil
	}
	timeout, err := time.ParseDuration(raw)
	if err != nil || timeout <= 0 || timeout > maxWaitTimeout {
		return 0, ErrInvalidWaitTimeout(raw)
	}
	return timeout, nil
}
