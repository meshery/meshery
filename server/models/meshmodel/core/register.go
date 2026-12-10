package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/meshery/schemas/models/core"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/cuecontext"
	cueJson "cuelang.org/go/encoding/json"
	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/helpers"

	"github.com/meshery/meshery/server/models"

	patterncore "github.com/meshery/meshery/server/models/pattern/core"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	regv1beta1 "github.com/meshery/meshkit/models/meshmodel/registry/v1beta1"

	mesheryutils "github.com/meshery/meshery/server/helpers/utils"
	"github.com/meshery/schemas/models/v1beta1/category"
	"github.com/meshery/schemas/models/v1beta1/connection"
	"github.com/meshery/schemas/models/v1beta1/model"
	"github.com/meshery/schemas/models/v1beta3/component"

	"github.com/meshery/schemas/models/v1beta3"

	_component "github.com/meshery/meshkit/utils/component"
	"github.com/meshery/meshkit/utils/kubernetes"
	"github.com/meshery/meshkit/utils/manifests"

	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	apiversion "k8s.io/apimachinery/pkg/version"
)

type crd struct {
	Items []crdhelper `json:"items"`
}
type crdhelper struct {
	Spec spec `json:"spec"`
}
type spec struct {
	Names names `json:"names"`
}
type names struct {
	Kind string `json:"kind"`
}

func RegisterK8sMeshModelComponents(provider *models.Provider, requestCtx context.Context, config []byte, ctxID string, connectionID string, userID string, mesheryInstanceID core.Uuid, reg *registry.RegistryManager, ec *models.Broadcast, log logger.Handler, ctxName string) (err error) {
	if requestCtx == nil {
		requestCtx = context.Background()
	}
	connectionUUID := uuid.FromStringOrNil(connectionID)
	userUUID := uuid.FromStringOrNil(userID)

	man, err := GetK8sMeshModelComponentsWithContext(requestCtx, config)
	genErr := err
	eventMetadata := make(map[string]interface{}, 0)
	// config belongs to a context Meshery already registered: uploads lost
	// their exec and auth-provider contexts at discovery, and
	// GetK8sMeshModelComponents above has already built a client from it.
	ctx := models.K8sContextsFromKubeconfigWithContext(requestCtx, *provider, userID, ec, config, &mesheryInstanceID, eventMetadata, log, models.KubeconfigDiscoveryOptions{Source: models.KubeconfigFromServer})
	if genErr != nil {
		if len(man) == 0 {
			return ErrCreatingKubernetesComponents(genErr, ctxID)
		}
		if log != nil {
			log.Warn(ErrCreatingKubernetesComponents(genErr, ctxID))
		}
	}
	if man == nil {
		return ErrCreatingKubernetesComponents(errors.New("generated components are nil"), ctxID)
	}
	k8sContext := map[string]interface{}{}
	if len(ctx) > 0 {
		k8sContext, _ = mesheryutils.MarshalAndUnmarshal[models.K8sContext, map[string]interface{}](*ctx[0])
	}
	count := 0
	for _, c := range man {
		var isRegistranError bool
		var isModelError bool
		writeK8sMetadata(&c, reg)
		if models.K8sMeshModelMetadata.Capabilities != nil {
			c.Capabilities = models.K8sMeshModelMetadata.Capabilities
		}
		isRegistranError, isModelError, err = reg.RegisterEntity(registry.RegistrantHostToV1beta3(connection.Connection{
			Kind:     "kubernetes",
			Type:     "registry",
			Metadata: k8sContext,
		}), &c)
		helpers.HandleError(connection.Connection{
			Kind: "kubernetes"}, &c, err, isModelError, isRegistranError)
		count++
	}
	err = helpers.WriteLogsToFiles()
	if err != nil {
		return err
	}

	eventMeta := map[string]interface{}{
		"doc": "https://docs.meshery.io/tasks/lifecycle-management",
	}
	eventSeverity := events.Informational
	eventDescription := fmt.Sprintf("%d Kubernetes components registered for %s", count, ctxName)
	if genErr != nil {
		eventSeverity = events.Warning
		eventDescription = fmt.Sprintf("%d Kubernetes components registered with warnings for %s", count, ctxName)
		eventMeta["partial"] = true
		eventMeta["warning"] = genErr.Error()
	}

	event := events.NewEvent().ActedUpon(connectionUUID).WithCategory("kubernetes_components").WithAction("registration").FromSystem(mesheryInstanceID).FromOwner(userUUID).WithSeverity(eventSeverity).WithDescription(eventDescription).WithMetadata(eventMeta).Build()
	_, err = helpers.FailedEventCompute("Kubernetes", mesheryInstanceID, provider, userID, ec)
	if err != nil {
		return err
	}
	//if want to log we can use the above function in future to log the error in terminal.

	_ = models.PersistAndPublishSystemEvent(*provider, ec, userUUID, event)
	if genErr != nil {
		return models.NewErrPartialRegistration(genErr)
	}
	return nil
}

func writeK8sMetadata(comp *component.ComponentDefinition, reg *registry.RegistryManager) {
	ent, _, _, _ := reg.GetEntities(&regv1beta1.ComponentFilter{
		Name:       comp.Component.Kind,
		APIVersion: comp.Component.Version,
	})
	// If component was not available in the registry, then use the generic model level metadata
	if len(ent) == 0 {
		comp.Styles = &models.K8sMeshModelMetadata.Styles
		mesheryutils.WriteSVGsOnFileSystem(comp)
	} else {
		existingComp, ok := ent[0].(*component.ComponentDefinition)
		if !ok {
			comp.Styles = &models.K8sMeshModelMetadata.Styles
			return
		}
		comp.Metadata = existingComp.Metadata
		comp.Styles = existingComp.Styles
		comp.Model = existingComp.Model
	}
}

type OpenAPIV3Response struct {
	Paths map[string]Entry `json:"paths"`
}

type Entry struct {
	URL string `json:"serverRelativeURL"`
}

type apiResult struct {
	path    string
	content []byte
}

// mergeAllAPIResults fetches OpenAPI v3 documents concurrently.
// Failed requests do not discard successful documents; all failures are joined.
func mergeAllAPIResults(content []byte, cli *kubernetes.Client) ([]apiResult, error) {
	return mergeAllAPIResultsWithContext(context.Background(), content, cli)
}

func mergeAllAPIResultsWithContext(ctx context.Context, content []byte, cli *kubernetes.Client) ([]apiResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	var index OpenAPIV3Response
	if err := json.Unmarshal(content, &index); err != nil {
		return nil, fmt.Errorf("failed to decode Kubernetes OpenAPI v3 index: %w", err)
	}

	type apiDocument struct {
		path string
		url  string
	}

	keys := make([]string, 0, len(index.Paths))
	for key := range index.Paths {
		if strings.HasPrefix(key, "api") {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)

	documents := make([]apiDocument, 0, len(keys))
	for _, key := range keys {
		requestURL := index.Paths[key].URL
		apiPath := requestURL
		if apiPath == "" {
			apiPath = key
		}

		documents = append(documents, apiDocument{
			path: apiPath,
			url:  requestURL,
		})
	}

	results := make([]apiResult, len(documents))
	succeeded := make([]bool, len(documents))
	errs := make([]error, len(documents))

	// This per-registration limit keeps request fan-out conservative for an
	// individual API server. It is not a process-wide concurrency limit.
	const maxConcurrentRequests = 8
	semaphore := make(chan struct{}, maxConcurrentRequests)

	var wg sync.WaitGroup

	for i := range documents {
		if err := ctx.Err(); err != nil {
			errs[i] = fmt.Errorf(
				"failed to fetch OpenAPI document for API group %s: %w",
				documents[i].path,
				err,
			)
			continue
		}

		select {
		case semaphore <- struct{}{}:
		case <-ctx.Done():
			errs[i] = fmt.Errorf(
				"failed to fetch OpenAPI document for API group %s: %w",
				documents[i].path,
				ctx.Err(),
			)
			continue
		}

		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			defer func() {
				<-semaphore
			}()

			document := documents[i]

			if err := ctx.Err(); err != nil {
				errs[i] = fmt.Errorf(
					"failed to fetch OpenAPI document for API group %s: %w",
					document.path,
					err,
				)
				return
			}

			response := cli.KubeClient.RESTClient().
				Get().
				RequestURI(document.url).
				Do(ctx)

			body, err := response.Raw()
			if err != nil {
				errs[i] = fmt.Errorf(
					"failed to fetch OpenAPI document for API group %s: %w",
					document.path,
					err,
				)
				return
			}

			results[i] = apiResult{
				path:    document.path,
				content: body,
			}
			succeeded[i] = true
		}(i)
	}

	wg.Wait()

	merged := make([]apiResult, 0, len(documents))
	for i := range documents {
		if succeeded[i] {
			merged = append(merged, results[i])
		}
	}

	return merged, errors.Join(errs...)
}

// extractCRDsFromManifests extracts CRD schemas from manifest responses, preserving
// the API path for any failures so errors identify the specific failing API group.
func extractCRDsFromManifests(contents []apiResult, arrAPIResources []string) ([]crdResponse, error) {
	return extractCRDsFromManifestsWithContext(
		context.Background(),
		contents,
		arrAPIResources,
	)
}

// extractCRDsFromManifestsWithContext extracts CRD schemas while respecting
// cancellation between manifest extraction jobs.
func extractCRDsFromManifestsWithContext(
	ctx context.Context,
	contents []apiResult,
	arrAPIResources []string,
) ([]crdResponse, error) {
	crds, err := extractCRDsFromManifestsWithContextAndExtractor(
		ctx,
		contents,
		arrAPIResources,
		getCRDsFromManifest,
	)
	if err != nil {
		return crds, wrapK8sComponentsError(err)
	}
	return crds, nil
}

// extractCRDsFromManifestsWith preserves the existing helper API for callers
// and tests that do not need context cancellation.
func extractCRDsFromManifestsWith(
	contents []apiResult,
	arrAPIResources []string,
	extract func(string, []string) ([]crdResponse, error),
) ([]crdResponse, error) {
	return extractCRDsFromManifestsWithContextAndExtractor(
		context.Background(),
		contents,
		arrAPIResources,
		extract,
	)
}

// extractCRDsFromManifestsWithContextAndExtractor processes manifests using a
// bounded worker pool. Results and errors are collected by input index to
// preserve deterministic ordering.
func extractCRDsFromManifestsWithContextAndExtractor(
	ctx context.Context,
	contents []apiResult,
	arrAPIResources []string,
	extract func(string, []string) ([]crdResponse, error),
) ([]crdResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	if len(contents) == 0 {
		return nil, nil
	}

	// This per-registration limit bounds concurrent CUE extraction work.
	// It is not a process-wide concurrency limit.
	const maxWorkers = 4

	type manifestResult struct {
		crds []crdResponse
		err  error
	}

	results := make([]manifestResult, len(contents))
	jobs := make(chan int)

	workerCount := min(maxWorkers, len(contents))

	var workers sync.WaitGroup
	workers.Add(workerCount)

	for worker := 0; worker < workerCount; worker++ {
		go func() {
			defer workers.Done()

			for index := range jobs {
				if err := ctx.Err(); err != nil {
					path := contents[index].path
					if path != "" {
						err = fmt.Errorf("%s: %w", path, err)
					}
					results[index] = manifestResult{err: err}
					continue
				}

				res := contents[index]
				extractedCRDs, err := extract(string(res.content), arrAPIResources)

				if err != nil && res.path != "" {
					err = fmt.Errorf("%s: %w", res.path, err)
				}

				results[index] = manifestResult{
					crds: extractedCRDs,
					err:  err,
				}
			}
		}()
	}

sendJobs:
	for index := range contents {
		if err := ctx.Err(); err != nil {
			for remaining := index; remaining < len(contents); remaining++ {
				cancelErr := err
				if contents[remaining].path != "" {
					cancelErr = fmt.Errorf("%s: %w", contents[remaining].path, err)
				}
				results[remaining] = manifestResult{err: cancelErr}
			}
			break
		}

		select {
		case jobs <- index:
		case <-ctx.Done():
			err := ctx.Err()
			for remaining := index; remaining < len(contents); remaining++ {
				cancelErr := err
				if contents[remaining].path != "" {
					cancelErr = fmt.Errorf("%s: %w", contents[remaining].path, err)
				}
				results[remaining] = manifestResult{err: cancelErr}
			}
			break sendJobs
		}
	}

	close(jobs)
	workers.Wait()

	var crds []crdResponse
	var errs []error

	for _, result := range results {
		crds = append(crds, result.crds...)
		if result.err != nil {
			errs = append(errs, result.err)
		}
	}

	return crds, errors.Join(errs...)
}

// wrapK8sComponentsError preserves context cancellation causes while
// retaining Meshery's descriptive Kubernetes registration error.
func wrapK8sComponentsError(err error) error {
	wrapped := patterncore.ErrGetK8sComponents(err)

	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return errors.Join(wrapped, err)
	}

	return wrapped
}

// GetK8sMeshModelComponents fetches Kubernetes CRDs and OpenAPI definitions
// using the given kubeconfig and converts them into MeshModel component definitions.
// When only some API groups fail OpenAPI fetch or discovery, the components of the
// healthy groups are returned alongside the joined error.
func GetK8sMeshModelComponents(kubeconfig []byte) ([]component.ComponentDefinition, error) {
	return GetK8sMeshModelComponentsWithContext(context.Background(), kubeconfig)
}

func GetK8sMeshModelComponentsWithContext(ctx context.Context, kubeconfig []byte) ([]component.ComponentDefinition, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cli, err := kubernetes.New(kubeconfig)
	if err != nil {
		return nil, wrapK8sComponentsError(err)
	}
	req := cli.KubeClient.RESTClient().Get().RequestURI("/openapi/v3")
	versionResult, err := cli.KubeClient.RESTClient().Get().RequestURI("/version").Do(ctx).Raw()
	if err != nil {
		return nil, wrapK8sComponentsError(err)
	}
	var k8sversion apiversion.Info
	if err := json.Unmarshal(versionResult, &k8sversion); err != nil {
		return nil, wrapK8sComponentsError(err)
	}
	var customResources = make(map[string]bool)
	crdresult, err := cli.KubeClient.RESTClient().Get().RequestURI("/apis/apiextensions.k8s.io/v1/customresourcedefinitions").Do(ctx).Raw()
	if err != nil {
		return nil, wrapK8sComponentsError(err)
	}

	var xcrd crd
	err = json.Unmarshal(crdresult, &xcrd)
	if err != nil {
		return nil, wrapK8sComponentsError(err)
	}
	for _, item := range xcrd.Items {
		customResources[item.Spec.Names.Kind] = true
	}
	res := req.Do(ctx)
	content, err := res.Raw()
	if err != nil {
		return nil, wrapK8sComponentsError(err)
	}
	contents, fetchErr := mergeAllAPIResultsWithContext(ctx, content, cli)
	if len(contents) == 0 {
		if fetchErr == nil {
			fetchErr = errors.New("the Kubernetes OpenAPI v3 index lists no API group documents")
		}
		return nil, wrapK8sComponentsError(fetchErr)
	}
	apiResources, discoveryErr := getAPIRes(cli)
	if len(apiResources) == 0 {
		if discoveryErr == nil {
			discoveryErr = errors.New("the Kubernetes API discovery returned no resources")
		}
		return nil, wrapK8sComponentsError(errors.Join(fetchErr, discoveryErr))
	}

	var arrAPIResources []string

	kindToNamespace := make(map[string]bool)

	for res, api := range apiResources {
		kindToNamespace[api.Kind] = api.Namespaced
		arrAPIResources = append(arrAPIResources, res)
	}

	crds, extractErr := extractCRDsFromManifestsWithContext(ctx, contents, arrAPIResources)

	components := make([]component.ComponentDefinition, 0)

	for _, crd := range crds {
		m := make(map[string]interface{})
		m[customResourceKey] = customResources[crd.kind]
		m[namespacedKey] = kindToNamespace[crd.kind]
		compMetadata := component.ComponentDefinition_Metadata{
			AdditionalProperties: m,
		}
		apiVersion := crd.apiVersion
		c := component.ComponentDefinition{
			SchemaVersion: v1beta3.ComponentSchemaVersion,
			Version:       "v1.0.0",

			Format: component.JSON,
			Component: component.Component{
				Kind:    crd.kind,
				Version: apiVersion,
				Schema:  crd.schema,
			},
			Metadata:    compMetadata,
			DisplayName: manifests.FormatToReadableString(crd.kind),
			Model: &model.ModelDefinition{
				SchemaVersion: v1beta3.ModelSchemaVersion,
				Version:       "v1.0.0",

				Model: model.Model{
					Version: k8sversion.String(),
				},
				Name:        "kubernetes",
				DisplayName: "Kubernetes",
				Category: category.CategoryDefinition{
					Name: "Orchestration & Management",
				},
			},
		}
		components = append(components, c)
	}
	if fetchErr != nil {
		fetchErr = wrapK8sComponentsError(fetchErr)
	}
	if discoveryErr != nil {
		discoveryErr = wrapK8sComponentsError(discoveryErr)
	}
	err = errors.Join(fetchErr, discoveryErr, extractErr)
	if len(components) == 0 && err == nil {
		return nil, wrapK8sComponentsError(errors.New("no Kubernetes components could be generated from the fetched OpenAPI documents"))
	}
	// Components from the API groups that were fetched and discovered are
	// returned alongside the error, so the caller can register them and report
	// the failures.
	return components, err
}

const customResourceKey = "isCustomResource"
const namespacedKey = "isNamespaced"

func getResolvedManifest(manifest string) (string, error) {
	cuectx := cuecontext.New()
	cueParsedManExpr, err := cueJson.Extract("", []byte(manifest))
	if err != nil {
		return "", err
	}
	parsedManifest := cuectx.BuildExpr(cueParsedManExpr)
	definitions := parsedManifest.LookupPath(cue.ParsePath("components.schemas"))
	resol := manifests.ResolveOpenApiRefs{}
	cache := make(map[string][]byte)
	resolved, err := resol.ResolveReferences([]byte(manifest), definitions, cache)
	if err != nil {
		return "", err
	}
	manifest = string(resolved)
	return manifest, nil
}

type crdResponse struct {
	name       string
	kind       string
	apiVersion string
	schema     string
}

func getCRDsFromManifest(manifest string, arrAPIResources []string) ([]crdResponse, error) {
	res := make([]crdResponse, 0)

	manifest, err := getResolvedManifest(manifest)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve manifest: %w", err)
	}

	cuectx := cuecontext.New()
	cueParsedManExpr, err := cueJson.Extract("", []byte(manifest))
	if err != nil {
		return nil, fmt.Errorf("failed to extract cue json from manifest: %w", err)
	}

	parsedManifest := cuectx.BuildExpr(cueParsedManExpr)
	definitions := parsedManifest.LookupPath(cue.ParsePath("components.schemas"))

	if !definitions.Exists() || len(arrAPIResources) == 0 {
		return res, nil
	}

	fields, err := definitions.Fields()
	if err != nil {
		return nil, fmt.Errorf("failed to get schema fields: %w", err)
	}

	// Index schemas by Kubernetes kind once, rather than scanning
	// every schema again for every discovered API resource.
	// A slice preserves multiple schemas with the same kind.
	schemasByKind := make(map[string][]cue.Value)

	for fields.Next() {
		fieldVal := fields.Value()
		kindCue := fieldVal.LookupPath(cue.ParsePath(`"x-kubernetes-group-version-kind"[0].kind`))
		if kindCue.Err() != nil {
			continue
		}

		kind, err := kindCue.String()
		if err != nil {
			fmt.Printf("%v", err)
			continue
		}

		kind = strings.ToLower(kind)
		schemasByKind[kind] = append(schemasByKind[kind], fieldVal)
	}

	for _, name := range arrAPIResources {
		resource := strings.ToLower(name)

		for _, fieldVal := range schemasByKind[resource] {
			crd, err := fieldVal.MarshalJSON()
			if err != nil {
				fmt.Printf("%v", err)
				continue
			}

			versionCue := fieldVal.LookupPath(cue.ParsePath(`"x-kubernetes-group-version-kind"[0].version`))
			groupCue := fieldVal.LookupPath(cue.ParsePath(`"x-kubernetes-group-version-kind"[0].group`))

			apiVersion, _ := versionCue.String()
			if g, _ := groupCue.String(); g != "" {
				apiVersion = g + "/" + apiVersion
			}

			modified := make(map[string]interface{})
			err = json.Unmarshal(crd, &modified)
			if err != nil {
				fmt.Printf("%v", err)
				continue
			}

			modifiedProps, err := _component.UpdateProperties(fieldVal, cue.ParsePath("properties.spec"), apiVersion)
			if err == nil {
				modified = modifiedProps
			}

			_component.DeleteFields(modified)

			crd, err = json.Marshal(modified)
			if err != nil {
				fmt.Printf("%v", err)
				continue
			}

			res = append(res, crdResponse{
				name:       resource,
				kind:       name,
				schema:     string(crd),
				apiVersion: apiVersion,
			})
		}
	}

	return res, nil
}

// getAPIRes gets all the available api resources from kube-api server. It is equivalent to the output of `kubectl api-resources`
// Returns a map of api resources with key as api-resource kind and value as api-resource object.
// When some API groups fail discovery, ServerPreferredResources still returns the lists of the
// groups that succeeded; those are kept and returned together with the discovery error.
func getAPIRes(cli *kubernetes.Client) (map[string]v1.APIResource, error) {
	var apiRes = make(map[string]v1.APIResource)
	lists, err := cli.KubeClient.ServerPreferredResources()
	for _, list := range lists {
		if list == nil {
			continue
		}
		for _, name := range list.APIResources {
			apiRes[name.Kind] = name
		}
	}
	return apiRes, err
}
