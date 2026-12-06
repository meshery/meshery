package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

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

func RegisterK8sMeshModelComponents(provider *models.Provider, workCtx context.Context, config []byte, ctxID string, connectionID string, userID string, mesheryInstanceID core.Uuid, reg *registry.RegistryManager, ec *models.Broadcast, log logger.Handler, ctxName string) (err error) {
	connectionUUID := uuid.FromStringOrNil(connectionID)
	userUUID := uuid.FromStringOrNil(userID)

	man, err := getK8sMeshModelComponents(workCtx, config)
	if workCtx.Err() != nil {
		return workCtx.Err()
	}
	genErr := err
	eventMetadata := make(map[string]interface{}, 0)
	// config belongs to a context Meshery already registered: uploads lost
	// their exec and auth-provider contexts at discovery, and
	// GetK8sMeshModelComponents above has already built a client from it.
	ctx := models.K8sContextsFromKubeconfigWithContext(workCtx, *provider, userID, ec, config, &mesheryInstanceID, eventMetadata, log, models.KubeconfigDiscoveryOptions{Source: models.KubeconfigFromServer})
	if genErr != nil {
		if len(man) == 0 {
			return ErrCreatingKubernetesComponents(genErr, ctxID)
		}
		if log != nil && !models.RunConnectionTransitionEffect(workCtx, func() {
			log.Warn(ErrCreatingKubernetesComponents(genErr, ctxID))
		}) {
			return workCtx.Err()
		}
	}
	if man == nil {
		return ErrCreatingKubernetesComponents(errors.New("generated components are nil"), ctxID)
	}
	k8sContext := map[string]interface{}{}
	if len(ctx) > 0 {
		k8sContext, _ = mesheryutils.MarshalAndUnmarshal[models.K8sContext, map[string]interface{}](*ctx[0])
	}
	host := connection.Connection{Kind: "kubernetes", Type: "registry", Metadata: k8sContext}
	count := 0
	for _, c := range man {
		if workCtx.Err() != nil {
			return workCtx.Err()
		}
		writeSVGs := prepareK8sMetadata(&c, reg)
		if models.K8sMeshModelMetadata.Capabilities != nil {
			c.Capabilities = models.K8sMeshModelMetadata.Capabilities
		}
		registrant := registry.RegistrantHostToV1beta3(host)
		if !models.RunConnectionTransitionEffect(workCtx, func() {
			if writeSVGs {
				mesheryutils.WriteSVGsOnFileSystem(&c)
			}
			isRegistrantError, isModelError, err := reg.RegisterEntity(registrant, &c)
			helpers.HandleError(connection.Connection{Kind: "kubernetes"}, &c, err, isModelError, isRegistrantError)
		}) {
			return workCtx.Err()
		}
		count++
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
	if !models.RunConnectionTransitionEffect(workCtx, func() {
		if err = helpers.WriteLogsToFiles(); err != nil {
			return
		}
		if _, err = helpers.FailedEventCompute("Kubernetes", mesheryInstanceID, provider, userID, ec); err == nil {
			_ = models.PersistAndPublishSystemEvent(*provider, ec, userUUID, event)
		}
	}) {
		return workCtx.Err()
	}
	if err != nil {
		return err
	}
	if genErr != nil {
		return models.NewErrPartialRegistration(genErr)
	}
	return nil
}

func prepareK8sMetadata(comp *component.ComponentDefinition, reg *registry.RegistryManager) bool {
	ent, _, _, _ := reg.GetEntities(&regv1beta1.ComponentFilter{
		Name:       comp.Component.Kind,
		APIVersion: comp.Component.Version,
	})
	// If component was not available in the registry, then use the generic model level metadata
	if len(ent) == 0 {
		comp.Styles = &models.K8sMeshModelMetadata.Styles
		return true
	}
	existingComp, ok := ent[0].(*component.ComponentDefinition)
	if !ok {
		comp.Styles = &models.K8sMeshModelMetadata.Styles
		return false
	}
	comp.Metadata = existingComp.Metadata
	comp.Styles = existingComp.Styles
	comp.Model = existingComp.Model
	return false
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

// mergeAllAPIResults fetches the OpenAPI v3 document of every API group listed
// in the /openapi/v3 index. A group that cannot be fetched does not discard the
// others: the documents that were fetched are returned together with an error
// naming every group that failed.
func mergeAllAPIResults(ctx context.Context, content []byte, cli *kubernetes.Client) ([]apiResult, error) {
	var res OpenAPIV3Response
	if err := json.Unmarshal(content, &res); err != nil {
		return nil, fmt.Errorf("failed to decode Kubernetes OpenAPI v3 index: %w", err)
	}
	m := make([]apiResult, 0)
	var errs []error
	for k, path := range res.Paths {
		if !strings.HasPrefix(k, "api") {
			continue
		}
		apiPath := path.URL
		if apiPath == "" {
			apiPath = k
		}
		req := cli.KubeClient.RESTClient().Get().RequestURI(path.URL)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		res := req.Do(ctx)
		content, err := res.Raw()
		if err != nil {
			errs = append(errs, fmt.Errorf("failed to fetch OpenAPI document for API group %s: %w", apiPath, err))
			continue
		}
		m = append(m, apiResult{
			path:    apiPath,
			content: content,
		})
	}
	return m, errors.Join(errs...)
}

// extractCRDsFromManifests extracts CRD schemas from manifest responses, preserving
// the API path for any failures so errors identify the specific failing API group.
func extractCRDsFromManifests(contents []apiResult, arrAPIResources []string) ([]crdResponse, error) {
	var crds []crdResponse
	var errs []error
	for _, res := range contents {
		extractedCRDs, err := getCRDsFromManifest(string(res.content), arrAPIResources)
		if err != nil {
			if res.path != "" {
				errs = append(errs, fmt.Errorf("%s: %w", res.path, err))
			} else {
				errs = append(errs, err)
			}
			continue
		}
		crds = append(crds, extractedCRDs...)
	}
	if len(errs) > 0 {
		return crds, patterncore.ErrGetK8sComponents(errors.Join(errs...))
	}
	return crds, nil
}

// GetK8sMeshModelComponents fetches Kubernetes CRDs and OpenAPI definitions using the given kubeconfig and converts them into MeshModel component definitions.
// When only some API groups fail OpenAPI fetch or discovery, the components of the healthy groups
// are returned together with the joined error; it fails with no components only when nothing is usable.
func GetK8sMeshModelComponents(kubeconfig []byte) ([]component.ComponentDefinition, error) {
	return getK8sMeshModelComponents(context.Background(), kubeconfig)
}

func getK8sMeshModelComponents(ctx context.Context, kubeconfig []byte) ([]component.ComponentDefinition, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	cli, err := kubernetes.New(kubeconfig)
	if err != nil {
		return nil, patterncore.ErrGetK8sComponents(err)
	}
	req := cli.KubeClient.RESTClient().Get().RequestURI("/openapi/v3")
	k8sversion, err := cli.KubeClient.ServerVersion()
	if err != nil {
		return nil, patterncore.ErrGetK8sComponents(err)
	}
	var customResources = make(map[string]bool)
	crdresult, err := cli.KubeClient.RESTClient().Get().RequestURI("/apis/apiextensions.k8s.io/v1/customresourcedefinitions").Do(ctx).Raw()
	if err != nil {
		return nil, patterncore.ErrGetK8sComponents(err)
	}

	var xcrd crd
	err = json.Unmarshal(crdresult, &xcrd)
	if err != nil {
		return nil, patterncore.ErrGetK8sComponents(err)
	}
	for _, item := range xcrd.Items {
		customResources[item.Spec.Names.Kind] = true
	}
	res := req.Do(ctx)
	content, err := res.Raw()
	if err != nil {
		return nil, patterncore.ErrGetK8sComponents(err)
	}
	contents, fetchErr := mergeAllAPIResults(ctx, content, cli)
	if len(contents) == 0 {
		if fetchErr == nil {
			fetchErr = errors.New("the Kubernetes OpenAPI v3 index lists no API group documents")
		}
		return nil, patterncore.ErrGetK8sComponents(fetchErr)
	}
	apiResources, discoveryErr := getAPIRes(cli)
	if len(apiResources) == 0 {
		if discoveryErr == nil {
			discoveryErr = errors.New("the Kubernetes API discovery returned no resources")
		}
		return nil, patterncore.ErrGetK8sComponents(errors.Join(fetchErr, discoveryErr))
	}

	var arrAPIResources []string
	kindToNamespace := make(map[string]bool)
	for res, api := range apiResources {
		kindToNamespace[api.Kind] = api.Namespaced
		arrAPIResources = append(arrAPIResources, res)
	}
	crds, extractErr := extractCRDsFromManifests(contents, arrAPIResources)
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
		fetchErr = patterncore.ErrGetK8sComponents(fetchErr)
	}
	if discoveryErr != nil {
		discoveryErr = patterncore.ErrGetK8sComponents(discoveryErr)
	}
	err = errors.Join(fetchErr, discoveryErr, extractErr)
	if len(components) == 0 && err == nil {
		return nil, patterncore.ErrGetK8sComponents(errors.New("no Kubernetes components could be generated from the fetched OpenAPI documents"))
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
	var err error
	res := make([]crdResponse, 0)
	manifest, err = getResolvedManifest(manifest)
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
	for _, name := range arrAPIResources {
		resource := strings.ToLower(name)
		fields, err := definitions.Fields()
		if err != nil {
			if !definitions.Exists() {
				continue
			}
			return nil, fmt.Errorf("failed to get schema fields: %w", err)
		}
		for fields.Next() {
			fieldVal := fields.Value()
			kindCue := fieldVal.LookupPath(cue.ParsePath(`"x-kubernetes-group-version-kind"[0].kind`))
			if kindCue.Err() != nil {
				continue
			}
			kind, err := kindCue.String()
			kind = strings.ToLower(kind)
			if err != nil {
				fmt.Printf("%v", err)
				continue
			}
			if kind == resource {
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
				modified := make(map[string]interface{}) //Remove the given fields which is either not required by End user (like status) or is prefilled by system (like apiVersion, kind and metadata)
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
					apiVersion: apiVersion, //add apiVersion
				})
			}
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
