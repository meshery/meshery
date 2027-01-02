package handlers

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/meshery/schemas/models/core"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	patternutils "github.com/meshery/meshery/server/models/pattern/utils"
	"github.com/meshery/meshkit/models/patterns"
	"github.com/meshery/meshsync/pkg/model"
	// NOTE: meshsync_handler retains v1beta1/pattern + v1beta1/component
	// because it calls EvaluateDesign, which consumes
	// pattern.EvaluationRequest / pattern.EvaluationResponse. Those eval
	// types live only in v1beta1/pattern. When the handler needs to call
	// meshkit's patterns.DehydratePattern (which only accepts
	// v1beta3/design.PatternFile) it bridges via patternutils.
	"github.com/meshery/schemas/models/v1beta1/component"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/meshery/schemas/models/v1beta2/relationship"
	"gorm.io/gorm"
)

// MapToStruct converts a map[string]interface{} to a specified struct type.
// The targetStruct should be a pointer to the desired struct.
func MapToStruct(data map[string]interface{}, targetStruct interface{}) error {
	// Validate input
	if data == nil {
		return fmt.Errorf("data is nil")
	}
	if targetStruct == nil {
		return fmt.Errorf("targetStruct is nil")
	}

	// Marshal the map into JSON
	jsonData, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("failed to marshal map: %w", err)
	}

	// Unmarshal the JSON into the target struct
	if err := json.Unmarshal(jsonData, targetStruct); err != nil {
		return fmt.Errorf("failed to unmarshal JSON into struct: %w", err)
	}

	return nil
}

// JsonParse safely parses a JSON string into an interface{} with a fallback default value.
func JsonParse(input *string, allowEmpty bool, defaultValue interface{}) interface{} {
	if input == nil {
		return defaultValue
	}
	var result interface{}
	if err := json.Unmarshal([]byte(*input), &result); err != nil {
		if allowEmpty {
			return defaultValue
		}
		return nil
	}
	return result
}

// isBuiltInK8sAPIGroup reports whether apiVersion belongs to a built-in Kubernetes API group.
func isBuiltInK8sAPIGroup(apiVersion string) bool {
	if apiVersion == "" {
		return false
	}
	group := ""
	if idx := strings.IndexByte(apiVersion, '/'); idx >= 0 {
		group = apiVersion[:idx]
	}
	if group == "" {
		return apiVersion == "v1"
	}
	switch group {
	case "admissionregistration.k8s.io",
		"apiextensions.k8s.io",
		"apiregistration.k8s.io",
		"apps",
		"authentication.k8s.io",
		"authorization.k8s.io",
		"autoscaling",
		"batch",
		"certificates.k8s.io",
		"coordination.k8s.io",
		"discovery.k8s.io",
		"events.k8s.io",
		"extensions",
		"flowcontrol.apiserver.k8s.io",
		"networking.k8s.io",
		"node.k8s.io",
		"policy",
		"rbac.authorization.k8s.io",
		"resource.k8s.io",
		"scheduling.k8s.io",
		"storage.k8s.io",
		"storagemigration.k8s.io":
		return true
	default:
		return false
	}
}

func KubernetesResourceToComponentDef(resource model.KubernetesResource, stripSchema bool, stripInstanceDetails bool) (*component.ComponentDefinition, error) {

	var componentDef component.ComponentDefinition
	err := MapToStruct(resource.ComponentMetadata, &componentDef)

	if err != nil {
		return nil, fmt.Errorf("failed to map component metadata: %w", err)
	}

	componentDef.ID = uuid.FromStringOrNil(resource.KubernetesResourceMeta.UID)
	componentDef.DisplayName = resource.KubernetesResourceMeta.Name

	if componentDef.Component.Kind == "" {
		componentDef.Component.Kind = resource.Kind
	}
	if componentDef.Component.Version == "" {
		componentDef.Component.Version = resource.APIVersion
	}
	if componentDef.ModelReference.Name == "" {
		if resource.Model != "" {
			componentDef.ModelReference.Name = resource.Model
		} else if isBuiltInK8sAPIGroup(resource.APIVersion) {
			componentDef.ModelReference.Name = "kubernetes"
		}
	}

	var spec interface{}
	if resource.Spec != nil {
		spec = JsonParse(&resource.Spec.Attribute, true, map[string]interface{}{})
	}

	labels := map[string]string{}
	annotations := map[string]string{}

	if resource.KubernetesResourceMeta.Labels != nil {
		for _, label := range resource.KubernetesResourceMeta.Labels {
			labels[label.Key] = label.Value
		}
	}

	if resource.KubernetesResourceMeta.Annotations != nil {
		for _, annotation := range resource.KubernetesResourceMeta.Annotations {
			annotations[annotation.Key] = annotation.Value
		}
	}

	metadata := map[string]interface{}{
		"labels":      labels,
		"annotations": annotations,
		"name":        resource.KubernetesResourceMeta.Name,
	}

	// only set namespace if it is not empty otherwise evaluator creates empty namespace
	if resource.KubernetesResourceMeta.Namespace != "" {
		metadata["namespace"] = resource.KubernetesResourceMeta.Namespace
	}

	configuration := map[string]interface{}{
		"metadata": metadata,
		"spec":     spec,
		"data":     JsonParse(&resource.Data, true, map[string]interface{}{}),
	}
	if resource.APIVersion == "v1" && resource.Kind == "ConfigMap" && resource.BinaryData != "" {
		binaryData, _ := JsonParse(&resource.BinaryData, false, nil).(map[string]interface{})
		for _, value := range binaryData {
			if _, ok := value.(string); !ok {
				binaryData = nil
				break
			}
		}
		if len(binaryData) > 0 {
			configuration["binaryData"] = binaryData
		}
	}
	// Kubernetes defaults a Secret without a type to Opaque.
	if resource.APIVersion == "v1" && resource.Kind == "Secret" && resource.Type != "" {
		configuration["type"] = resource.Type
	}
	// MeshSync stores immutable as the bare JSON token true, false or null, never quoted
	// or padded with whitespace, in every release that stores it. Match true and false
	// exactly and leave out null and anything unexpected.
	if resource.APIVersion == "v1" && (resource.Kind == "Secret" || resource.Kind == "ConfigMap") &&
		(resource.Immutable == "true" || resource.Immutable == "false") {
		configuration["immutable"] = resource.Immutable == "true"
	}
	componentDef.Configuration = configuration

	if componentDef.Metadata.AdditionalProperties == nil {
		componentDef.Metadata.AdditionalProperties = make(map[string]interface{})
	}

	componentDef.Metadata.AdditionalProperties["resourceId"] = resource.ID

	if !stripInstanceDetails {
		componentDef.Metadata.AdditionalProperties["instanceDetails"] = resource
	}

	if stripSchema {
		componentDef.Component.Schema = ""
	}

	return &componentDef, nil
}

const (
	serviceAccountTokenSecretType = "kubernetes.io/service-account-token"
	serviceAccountNameAnnotation  = "kubernetes.io/service-account.name"
	serviceAccountUIDAnnotation   = "kubernetes.io/service-account.uid"
)

// makeServiceAccountTokenPortable removes what the source cluster generated from the
// configuration of a service account token Secret, so that the cluster it is deployed
// to issues its own token. The Kubernetes token controller deletes the Secret when the
// UID annotation does not match the ServiceAccount, keeps any token already in data,
// and cannot fill in an immutable Secret.
func makeServiceAccountTokenPortable(configuration map[string]interface{}) {
	delete(configuration, "immutable")

	metadata, _ := configuration["metadata"].(map[string]interface{})
	annotations, _ := metadata["annotations"].(map[string]string)
	if annotations[serviceAccountNameAnnotation] == "" {
		// Annotations are only loaded on request, and Kubernetes rejects this type
		// without the name. Leave the type out, so the Secret is created as Opaque.
		delete(configuration, "type")
		return
	}

	delete(annotations, serviceAccountUIDAnnotation)
	if data, ok := configuration["data"].(map[string]interface{}); ok {
		for _, key := range []string{"token", "ca.crt", "namespace"} {
			delete(data, key)
		}
	}
}

// ConvertToPatternFile converts a list of Kubernetes resources to a PatternFile.
func ConvertToPatternFile(resources []model.KubernetesResource, stripSchema bool) pattern.PatternFile {
	components := []*component.ComponentDefinition{}

	for _, resource := range resources {
		componentDef, err := KubernetesResourceToComponentDef(resource, stripSchema, true)
		if err != nil || componentDef == nil {
			continue // skip this resource if there's an error
		}
		if resource.APIVersion == "v1" && resource.Kind == "Secret" && resource.Type == serviceAccountTokenSecretType {
			makeServiceAccountTokenPortable(componentDef.Configuration)
		}

		components = append(components, componentDef)
	}

	var emptyUUID core.Uuid

	return pattern.PatternFile{
		Name:          "ClusterSnapshot",
		ID:            emptyUUID,
		SchemaVersion: "designs.meshery.io/v1beta1",
		Version:       "v1",
		Components:    components,
		Relationships: []*relationship.RelationshipDefinition{},
	}
}

// scopes down the query based on the namespaces
func filterByNamespaces(query *gorm.DB, namespaces []string) *gorm.DB {
	if len(namespaces) > 0 {
		return query.Where("kubernetes_resource_object_meta.namespace IN (?) or ( kubernetes_resources.kind = 'Namespace' AND kubernetes_resource_object_meta.name IN (?) )", namespaces, namespaces)

	}
	return query
}

func searchResources(query *gorm.DB, search string) *gorm.DB {
	if search != "" {
		return query.Where("kubernetes_resource_object_meta.name LIKE ?", "%"+search+"%")
	}
	return query
}

func filterByKinds(query *gorm.DB, kinds []string) *gorm.DB {
	if len(kinds) > 0 {
		return query.Where("kubernetes_resources.kind IN (?)", kinds)
	}
	return query
}

func filterByModels(query *gorm.DB, models []string) *gorm.DB {
	if len(models) > 0 {
		return query.Where("kubernetes_resources.model IN (?)", models)
	}
	return query
}

func filterByClusters(query *gorm.DB, clusterIDs []string) *gorm.DB {
	if len(clusterIDs) > 0 {
		return query.Where("kubernetes_resources.cluster_id IN (?)", clusterIDs)
	}
	return query
}

func filterByPatternIds(query *gorm.DB, patternIDs []string) *gorm.DB {
	if len(patternIDs) > 0 {
		return query.Where("kubernetes_resources.pattern_resource IN (?)", patternIDs)
	}
	return query
}

// filterByKey keeps the resources whose metadata carries every one of the
// given "key=value" pairs of the given kind (e.g. "label"). The query must
// already join kubernetes_resource_object_meta.
//
// Each pair is its own EXISTS condition rather than a join on
// kubernetes_key_values: the join returned a resource once per matching pair,
// matched any of the pairs instead of all of them, and brought a second `kind`
// column into scope, which made ORDER BY kind ambiguous. Key and value are
// compared as one "key=value" string so a key never pairs with another
// label's value.
func filterByKey(query *gorm.DB, kind string, keyValues []string) *gorm.DB {
	for _, keyValue := range keyValues {
		query = query.Where(
			"EXISTS (SELECT 1 FROM kubernetes_key_values WHERE kubernetes_key_values.id = kubernetes_resource_object_meta.id AND kubernetes_key_values.kind = ? AND (kubernetes_key_values.key || '=' || kubernetes_key_values.value) = ?)",
			kind, keyValue,
		)
	}
	return query
}

func selectDistinctKeyValues(db *gorm.DB, kind string) *gorm.DB {

	return db.
		Select("DISTINCT kubernetes_key_values.key, kubernetes_key_values.value").
		Joins("join kubernetes_resource_object_meta on kubernetes_resources.id = kubernetes_resource_object_meta.id").
		Joins("join kubernetes_key_values on kubernetes_resource_object_meta.id = kubernetes_key_values.id").
		Where("kubernetes_key_values.kind = ?", kind)
}

func (h *Handler) GetMeshSyncResources(rw http.ResponseWriter, r *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	if !h.requireProvider(rw, provider) {
		return
	}

	rw.Header().Set("Content-Type", "application/json")
	enc := json.NewEncoder(rw)
	page, offset, limit, search, order, _, _ := getPaginationParams(r)
	var resources []model.KubernetesResource
	var totalCount int64

	apiVersion := r.URL.Query().Get("apiVersion")
	spec, _ := strconv.ParseBool(r.URL.Query().Get("spec"))
	status, _ := strconv.ParseBool(r.URL.Query().Get("status"))
	isAnnotaion, _ := strconv.ParseBool(r.URL.Query().Get("annotations"))
	isLabels, _ := strconv.ParseBool(r.URL.Query().Get("labels"))
	asDesign, _ := strconv.ParseBool(r.URL.Query().Get("asDesign"))
	patternIds := r.URL.Query()["patternId"]

	namespaces := r.URL.Query()["namespace"] // namespace is an array of strings to scope the resources
	labels := r.URL.Query()["label"]         // label is an array of strings
	// kind is an array of strings
	kind := r.URL.Query()["kind"]
	modelNames := r.URL.Query()["model"]

	filter := struct {
		ClusterIds []string `json:"clusterIds"`
	}{}

	clusterIds := r.URL.Query().Get("clusterIds")
	if clusterIds != "" {
		err := json.Unmarshal([]byte(clusterIds), &filter.ClusterIds)
		if err != nil {
			// Client-side payload parse — 400.
			if h != nil && h.log != nil {
				h.log.Error(ErrRequestBody(err))
			}
			writeMeshkitError(rw, ErrRequestBody(err), http.StatusBadRequest)
			return
		}
	} else {
		filter.ClusterIds = []string{}
	}

	persister := provider.GetGenericPersister()
	if persister == nil {
		if h != nil && h.log != nil {
			h.log.Error(ErrNilProvider())
		}
		writeMeshkitError(rw, ErrNilProvider(), http.StatusInternalServerError)
		return
	}

	query := persister.Model(&model.KubernetesResource{}).
		Joins("JOIN kubernetes_resource_object_meta ON kubernetes_resource_object_meta.id = kubernetes_resources.id").
		Preload("KubernetesResourceMeta").
		Where("kubernetes_resources.cluster_id IN (?)", filter.ClusterIds)

	query = filterByNamespaces(query, namespaces)
	query = searchResources(query, search)
	query = filterByKinds(query, kind)
	query = filterByModels(query, modelNames)
	query = filterByPatternIds(query, patternIds)
	query = filterByKey(query, model.KindLabel, labels)

	if apiVersion != "" {
		query = query.Where("kubernetes_resources.api_version = ?", apiVersion)
	}

	if isLabels {
		query = query.Preload("KubernetesResourceMeta.Labels", "kind = ?", model.KindLabel)
	}
	if isAnnotaion {
		query = query.Preload("KubernetesResourceMeta.Annotations", "kind = ?", model.KindAnnotation)
	}

	if spec {
		query = query.Preload("Spec")
	}

	if status {
		query = query.Preload("Status")
	}

	query.Count(&totalCount)

	if limit != 0 {
		query = query.Limit(limit)
	}

	if offset != 0 {
		query = query.Offset(offset)
	}

	order = models.SanitizeOrderInput(order, []string{"creation_timestamp", "name", "kind", "model", "api_version", "namespace", "cluster_id", "pattern_resource", "type"})
	// The joined metadata table has a cluster_id too, so name the resource's.
	switch order {
	case "cluster_id asc":
		order = "kubernetes_resources.cluster_id asc"
	case "cluster_id desc":
		order = "kubernetes_resources.cluster_id desc"
	}
	if order != "" {
		query = query.Order(order)
	}

	err := query.Find(&resources).Error
	if err != nil {
		if h != nil && h.log != nil {
			h.log.Error(ErrFetchMeshSyncResources(err))
		}
		writeMeshkitError(rw, ErrFetchMeshSyncResources(err), http.StatusInternalServerError)
		return
	}

	var pgSize int
	if limit == 0 {
		pgSize = len(resources)
	} else {
		pgSize = limit
	}

	var design pattern.PatternFile

	if asDesign {
		rawDesign := ConvertToPatternFile(resources, true) // strip schema

		rawDesign.Preferences = &pattern.DesignPreferences{
			Layers: map[string]interface{}{
				"relationships": map[string]interface{}{
					"hierarchical-sibling-matchlabels": false,
				},
			},
		}

		resources = []model.KubernetesResource{} // clear resources to save memory
		evalResponse, error := h.EvaluateDesign(context.Background(), pattern.EvaluationRequest{
			Design: rawDesign,
		}, 1)

		if error != nil {
			design = rawDesign
			if h != nil && h.log != nil {
				h.log.Error(fmt.Errorf("error evaluating design: %v", error))
			}
		} else {
			design = evalResponse.Design // use the evaluated design
		}

	}

	// Extra Optimization ( need to confirm if its worth doing this) clean up components.configuration ( remove data and spec to reduce payload )
	// for _, comp := range design.Components {
	// 	comp.Configuration["data"] = map[string]interface{}{}
	// 	comp.Configuration["spec"] = map[string]interface{}{}
	// }

	// meshkit's patterns.DehydratePattern operates on v1beta3/design.PatternFile;
	// this handler still produces a v1beta1/pattern.PatternFile (the
	// evaluation engine carve-out). Bridge via a typed shallow copy just for
	// the dehydrate call, then fold the dehydrated fields back onto the
	// v1beta1 value so the response envelope keeps its existing wire shape.
	// Log bridge/round-trip errors instead of silently swallowing them —
	// a failure here means the response goes out un-dehydrated (potentially
	// carrying extra configuration payload) and that is worth observing.
	if bridged, bridgeErr := patternutils.PatternV1beta1ToV1beta3(&design); bridgeErr == nil && bridged != nil {
		patterns.DehydratePattern(bridged)
		if roundtripped, rtErr := patternutils.PatternV1beta3ToV1beta1(bridged); rtErr == nil && roundtripped != nil {
			design = *roundtripped
		} else if rtErr != nil {
			if h != nil && h.log != nil {
				h.log.Warn(fmt.Errorf("meshsync: v1beta3→v1beta1 dehydrate round-trip failed: %w; response will not be dehydrated", rtErr))
			}
		}
	} else if bridgeErr != nil {
		if h != nil && h.log != nil {
			h.log.Warn(fmt.Errorf("meshsync: v1beta1→v1beta3 dehydrate bridge failed: %w; response will not be dehydrated", bridgeErr))
		}
	}

	response := &models.MeshSyncResourcesAPIResponse{
		Page:       page,
		PageSize:   pgSize,
		TotalCount: totalCount,
		Resources:  resources,
		Design:     design,
	}

	rw.Header().Set("Content-Type", "application/json")

	if err := enc.Encode(response); err != nil {
		if isClientDisconnect(err) {
			if h != nil && h.log != nil {
				h.log.Debug(ErrEncodeResponse(err))
			}
		} else {
			if h != nil && h.log != nil {
				h.log.Error(ErrEncodeResponse(err))
			}
		}
	}
}

// isValidMeshSyncResourceID validates that a resource ID is either a valid UUID or
// a valid base64-encoded composite identifier (such as the composite keys generated by MeshSync SetID:
// clusterID.kind.apiVersion.namespace.name).
func isValidMeshSyncResourceID(id string) bool {
	id = strings.TrimSpace(id)
	if id == "" {
		return false
	}
	if _, err := uuid.FromString(id); err == nil {
		return true
	}

	var decoded string
	if data, err := base64.StdEncoding.DecodeString(id); err == nil && len(data) > 0 {
		decoded = string(data)
	} else if data, err := base64.URLEncoding.DecodeString(id); err == nil && len(data) > 0 {
		decoded = string(data)
	} else if data, err := base64.RawURLEncoding.DecodeString(id); err == nil && len(data) > 0 {
		decoded = string(data)
	}

	if decoded != "" {
		parts := strings.Split(decoded, ".")
		if len(parts) >= 5 {
			return true
		}
	}
	return false
}

// GetMeshSyncResourceByID retrieves a single Kubernetes resource from MeshSync by its ID.
// It returns HTTP 400 if the resource ID is invalid, or HTTP 404 if the resource does not exist.
func (h *Handler) GetMeshSyncResourceByID(rw http.ResponseWriter, r *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	if !h.requireProvider(rw, provider) {
		return
	}

	rw.Header().Set("Content-Type", "application/json")
	enc := json.NewEncoder(rw)

	resourceID := mux.Vars(r)["id"]
	if !isValidMeshSyncResourceID(resourceID) {
		err := fmt.Errorf("invalid resource id: %s", resourceID)
		if h != nil && h.log != nil {
			h.log.Error(models.ErrInvalidUUID(err))
		}
		writeMeshkitError(rw, models.ErrInvalidUUID(err), http.StatusBadRequest)
		return
	}

	persister := provider.GetGenericPersister()
	if persister == nil {
		if h != nil && h.log != nil {
			h.log.Error(ErrNilProvider())
		}
		writeMeshkitError(rw, ErrNilProvider(), http.StatusInternalServerError)
		return
	}

	var resource model.KubernetesResource

	query := persister.Model(&model.KubernetesResource{}).
		// Joins("JOIN kubernetes_resource_object_meta ON kubernetes_resource_object_meta.id = kubernetes_resources.id").
		Preload("KubernetesResourceMeta").
		Preload("Spec").
		Preload("Status").
		Preload("KubernetesResourceMeta.Labels", "kind = ?", model.KindLabel).
		Preload("KubernetesResourceMeta.Annotations", "kind = ?", model.KindAnnotation).
		Where("kubernetes_resources.id = ?", resourceID)

	err := query.First(&resource).Error

	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			notFoundErr := models.ErrResultNotFound(err)
			if h != nil && h.log != nil {
				h.log.Error(notFoundErr)
			}
			writeMeshkitError(rw, notFoundErr, http.StatusNotFound)
			return
		}
		if h != nil && h.log != nil {
			h.log.Error(ErrFetchMeshSyncResources(err))
		}
		writeMeshkitError(rw, ErrFetchMeshSyncResources(err), http.StatusInternalServerError)
		return
	}

	componentDef, err := KubernetesResourceToComponentDef(resource, true, false)

	if err != nil {
		if h != nil && h.log != nil {
			h.log.Error(ErrFetchMeshSyncResources(err))
		}
		writeMeshkitError(rw, ErrFetchMeshSyncResources(err), http.StatusInternalServerError)
		return
	}

	if err := enc.Encode(componentDef); err != nil {
		if isClientDisconnect(err) {
			if h != nil && h.log != nil {
				h.log.Debug(ErrEncodeResponse(err))
			}
		} else {
			if h != nil && h.log != nil {
				h.log.Error(ErrEncodeResponse(err))
			}
		}
	}
}

func (h *Handler) GetMeshSyncResourcesSummary(rw http.ResponseWriter, r *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	if !h.requireProvider(rw, provider) {
		return
	}

	rw.Header().Set("Content-Type", "application/json")
	enc := json.NewEncoder(rw)

	clusterIds := r.URL.Query()["clusterId"]
	namespaceScope := r.URL.Query()["namespace"]
	patternIds := r.URL.Query()["patternId"]
	if h != nil && h.log != nil {
		h.log.Info("Fetching meshsync resources summary", "clusterIds", clusterIds)
	}

	if len(clusterIds) == 0 {
		if h != nil && h.log != nil {
			h.log.Error(ErrQueryGet("clusterIds"))
		}
		writeMeshkitError(rw, ErrQueryGet("clusterIds"), http.StatusBadRequest)
		return
	}

	persister := provider.GetGenericPersister()
	if persister == nil {
		if h != nil && h.log != nil {
			h.log.Error(ErrNilProvider())
		}
		writeMeshkitError(rw, ErrNilProvider(), http.StatusInternalServerError)
		return
	}

	var kindCounts []models.MeshSyncResourceKindSummary
	var namespaces []string

	// TODO: simplify into one query if possible
	kindsQuery := persister.
		Model(&model.KubernetesResource{}).
		Joins("JOIN kubernetes_resource_object_meta ON kubernetes_resources.id = kubernetes_resource_object_meta.id").
		Select("kind, model, count(*) as count").
		Group("kind, model").
		Having("model IS NOT NULL")

	kindsQuery = filterByClusters(kindsQuery, clusterIds)
	kindsQuery = filterByNamespaces(kindsQuery, namespaceScope)
	kindsQuery = filterByPatternIds(kindsQuery, patternIds)

	err1 := kindsQuery.Scan(&kindCounts).Error

	if err1 != nil {
		if h != nil && h.log != nil {
			h.log.Error(ErrFetchMeshSyncResources(err1))
		}
	}

	// Cluster-scoped resources have no namespace, so skip the blank one. The
	// namespace filter is deliberately not applied: the list is what a caller
	// picks that filter from.
	namespacesQuery := persister.
		Model(&model.KubernetesResource{}).
		Joins("JOIN kubernetes_resource_object_meta ON kubernetes_resources.id = kubernetes_resource_object_meta.id").
		Select("distinct namespace").
		Where("kubernetes_resources.cluster_id IN (?)", clusterIds).
		Where("kubernetes_resource_object_meta.namespace <> ''")
	namespacesQuery = filterByPatternIds(namespacesQuery, patternIds)

	err2 := namespacesQuery.Scan(&namespaces).Error

	if err2 != nil {
		if h != nil && h.log != nil {
			h.log.Error(ErrFetchMeshSyncResources(err2))
		}
	}

	var labels []model.KubernetesKeyValue

	labelsQuery := selectDistinctKeyValues(persister.Model(&model.KubernetesResource{}), "label")
	labelsQuery = filterByClusters(labelsQuery, clusterIds)
	labelsQuery = filterByNamespaces(labelsQuery, namespaceScope)
	labelsQuery = filterByPatternIds(labelsQuery, patternIds)

	err := labelsQuery.Scan(&labels).Error

	if err != nil {
		if h != nil && h.log != nil {
			h.log.Error(ErrFetchMeshSyncResources(err))
		}
	}

	// only return error if both queries failed
	if err1 != nil && err2 != nil {
		combinedErr := fmt.Errorf("error fetching meshsync resources summary: %v, %v", err1, err2)
		writeMeshkitError(rw, ErrFetchMeshSyncResources(combinedErr), http.StatusInternalServerError)
		return
	}

	response := &models.MeshSyncResourcesSummaryAPIResponse{
		Kinds:      kindCounts,
		Namespaces: namespaces,
		Labels:     labels,
	}

	if err := enc.Encode(response); err != nil {
		if isClientDisconnect(err) {
			if h != nil && h.log != nil {
				h.log.Debug(ErrEncodeResponse(err))
			}
		} else {
			if h != nil && h.log != nil {
				h.log.Error(ErrEncodeResponse(err))
			}
		}
	}
}

// DeleteMeshSyncResource removes a single Kubernetes resource from MeshSync by its ID.
// It returns HTTP 400 if the resource ID is invalid, or HTTP 404 if no resource was found to delete.
func (h *Handler) DeleteMeshSyncResource(rw http.ResponseWriter, r *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	if !h.requireProvider(rw, provider) {
		return
	}

	resourceID := mux.Vars(r)["id"]
	if !isValidMeshSyncResourceID(resourceID) {
		err := fmt.Errorf("invalid resource id: %s", resourceID)
		if h != nil && h.log != nil {
			h.log.Error(models.ErrInvalidUUID(err))
		}
		writeMeshkitError(rw, models.ErrInvalidUUID(err), http.StatusBadRequest)
		return
	}

	persister := provider.GetGenericPersister()
	if persister == nil {
		if h != nil && h.log != nil {
			h.log.Error(ErrNilProvider())
		}
		writeMeshkitError(rw, ErrNilProvider(), http.StatusInternalServerError)
		return
	}

	// Delete the resource together with the rows that share its id (object
	// meta, spec, status, labels and annotations), so none are orphaned.
	deleted, err := models.DeleteMeshSyncResourceByID(persister, resourceID)
	if err != nil {
		deleteErr := ErrFailToDelete(err, "meshsync resource")
		if h != nil && h.log != nil {
			h.log.Error(deleteErr)
		}
		writeMeshkitError(rw, deleteErr, http.StatusInternalServerError)
		return
	}
	if !deleted {
		notFoundErr := models.ErrResultNotFound(gorm.ErrRecordNotFound)
		if h != nil && h.log != nil {
			h.log.Error(notFoundErr)
		}
		writeMeshkitError(rw, notFoundErr, http.StatusNotFound)
		return
	}

	rw.Header().Set("Content-Type", "application/json")
	rw.WriteHeader(http.StatusOK)
	if err := json.NewEncoder(rw).Encode(struct {
		Deleted bool `json:"deleted"`
	}{Deleted: true}); err != nil {
		if isClientDisconnect(err) {
			if h != nil && h.log != nil {
				h.log.Debug(ErrEncodeResponse(err))
			}
		} else {
			if h != nil && h.log != nil {
				h.log.Error(ErrEncodeResponse(err))
			}
		}
	}
}
