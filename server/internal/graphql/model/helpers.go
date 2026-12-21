package model

import (
	"database/sql"
	"strings"
	"sync"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/broker"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/controllers"
)

var (
	controlPlaneNamespace = map[MeshType][]string{
		MeshTypeIstio:              {"istio-system"},
		MeshTypeLinkerd:            {"linkerd-system"},
		MeshTypeCiliumServiceMesh:  {"kube-system"},
		MeshTypeConsul:             {"consul-system"},
		MeshTypeTraefikMesh:        {"traefik-system"},
		MeshTypeKuma:               {"kuma-system"},
		MeshTypeNetworkServiceMesh: {"nsm-system"},
		//Any namespace added or appended above should also be appended on the AllMesh array
		MeshTypeAllMesh: {"istio-system", "linkerd-system", "consul-system", "traefik-system", "kuma-system", "nsm-system"},
	}

	addonPortSelector = map[string]string{
		"grafana":          "service",
		"prometheus":       "http",
		"jaeger-collector": "jaeger-collector-http",
		"kiali":            "http",
		"zipkin":           "http-query",
	}
)
var (
	//TODO: Add the image orgs of other control plane pods. This change is backwards compatible and wont break anything
	controlPlaneImageOrgs = map[MeshType][]string{
		MeshTypeCiliumServiceMesh: {"cilium"},
	}
)

// K8sConnectionTracker keeps track of BrokerURLs per kubernetes context
type K8sConnectionTracker struct {
	mx              sync.Mutex
	contextToBroker map[string]string //ContextID -> BrokerURL
}

func NewK8sConnctionTracker() *K8sConnectionTracker {
	return &K8sConnectionTracker{
		contextToBroker: make(map[string]string),
	}
}
func (k *K8sConnectionTracker) Set(id string, url string) {
	k.mx.Lock()
	defer k.mx.Unlock()
	k.contextToBroker[id] = url
}

// ResetEndpoints takes a set of endpoints and discards any tracked endpoint that is not present in the set.
func (k *K8sConnectionTracker) ResetEndpoints(available map[string]bool) {
	k.mx.Lock()
	defer k.mx.Unlock()
	c := make(map[string]string)
	for id, url := range k.contextToBroker {
		if available[url] {
			c[id] = url
		}
	}
	k.contextToBroker = c
}
func (k *K8sConnectionTracker) ListBrokerEndpoints() (a []string) {
	k.mx.Lock()
	defer k.mx.Unlock()
	for _, v := range k.contextToBroker {
		a = append(a, v)
	}
	return
}
func (k *K8sConnectionTracker) Get(id string) (url string) {
	k.mx.Lock()
	defer k.mx.Unlock()
	url = k.contextToBroker[id]
	return
}

// Log takes the meshkit Logger and logs a comma-separated list of currently tracked broker endpoints.
func (k *K8sConnectionTracker) Log(l logger.Handler) {
	var e = "Connected broker endpoints : "
	k.mx.Lock()
	defer k.mx.Unlock()
	for _, v := range k.contextToBroker {
		e += v + ", "
	}
	l.Info(strings.TrimSuffix(e, ", "))
}

func GetInternalController(controller models.MesheryController) MesheryController {
	switch controller {
	case models.MesheryBroker:
		return MesheryControllerBroker
	case models.MesheryOperator:
		return MesheryControllerOperator
	case models.Meshsync:
		return MesheryControllerMeshsync
	}
	return ""
}

func GetInternalControllerStatus(status controllers.MesheryControllerStatus) MesheryControllerStatus {
	switch status {
	case controllers.Deployed:
		return MesheryControllerStatusDeployed

	case controllers.NotDeployed:
		return MesheryControllerStatusNotdeployed

	case controllers.Deploying:
		return MesheryControllerStatusDeploying

	case controllers.Unknown:
		return MesheryControllerStatusUnkown

	case controllers.Undeployed:
		return MesheryControllerStatusUndeployed

	case controllers.Enabled:
		return MesheryControllerStatusEnabled

	case controllers.Running:
		return MesheryControllerStatusRunning

	case controllers.Connected:
		return MesheryControllerStatusConnected
	}
	return ""
}

func CheckIfBrokerEventExistsInArray(event broker.EventType, events []broker.EventType) bool {
	for _, e := range events {
		if e == event {
			return true
		}
	}
	return false
}

func GetMesheryBrokerEventTypesFromArray(events []MeshSyncEventType) []broker.EventType {
	var brokerEvents []broker.EventType
	for _, event := range events {
		brokerEvents = append(brokerEvents, GetMesheryBrokerEventTypes(event))
	}
	return brokerEvents
}

func GetMesheryBrokerEventTypes(event MeshSyncEventType) broker.EventType {
	switch event {
	case MeshSyncEventTypeAdded:
		return broker.Add
	case MeshSyncEventTypeDeleted:
		return broker.Delete
	case MeshSyncEventTypeModified:
		return broker.Update
	}
	return ""
}

// SelectivelyFetchNamespaces fetches an array of distinct non-empty namespaces from DB based on ClusterIDs (or KubernetesServerIDs) passed as param
func SelectivelyFetchNamespaces(cids []string, provider models.GenericPersisterGetter) (namespaces []string, err error) {
	namespaces = make([]string, 0)
	cids = dedupeNonEmptyStrings(cids)
	if len(cids) == 0 || provider == nil {
		return namespaces, nil
	}
	db := provider.GetGenericPersister()
	if db == nil || db.DB == nil {
		return namespaces, nil
	}

	var rows *sql.Rows
	rows, err = db.Raw(
		"SELECT DISTINCT rom.name as name FROM kubernetes_resources kr INNER JOIN kubernetes_resource_object_meta rom ON kr.id = rom.id WHERE kr.kind = 'Namespace' AND kr.cluster_id IN ? AND rom.name IS NOT NULL AND rom.name != ''",
		cids,
	).Rows()
	if err != nil {
		return nil, err
	}

	defer func() {
		if closeErr := rows.Close(); err == nil && closeErr != nil {
			err = closeErr
		}
	}()

	for rows.Next() {
		var name sql.NullString
		if err = rows.Scan(&name); err != nil {
			return nil, err
		}
		// Defense in depth: the query already filters NULL and empty names.
		if !name.Valid || name.String == "" {
			continue
		}

		namespaces = append(namespaces, name.String)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return namespaces, nil
}

// DedupClusterIDs trims surrounding whitespace and returns unique non-empty cluster IDs preserving input order.
func DedupClusterIDs(clusterIDs []string) []string {
	seen := make(map[string]struct{}, len(clusterIDs))
	uniq := make([]string, 0, len(clusterIDs))
	for _, c := range clusterIDs {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		if _, ok := seen[c]; !ok {
			seen[c] = struct{}{}
			uniq = append(uniq, c)
		}
	}
	return uniq
}

// dedupeNonEmptyStrings preserves order while trimming whitespace and removing empty strings and duplicates.
func dedupeNonEmptyStrings(values []string) []string {
	return DedupClusterIDs(values)
}

// dedupeMeshTypes preserves order while removing duplicate MeshType selectors.
func dedupeMeshTypes(selectors []MeshType) []MeshType {
	if len(selectors) == 0 {
		return nil
	}
	seen := make(map[MeshType]struct{}, len(selectors))
	uniq := make([]MeshType, 0, len(selectors))
	for _, s := range selectors {
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			uniq = append(uniq, s)
		}
	}
	return uniq
}

// collectMeshNamespaces returns the deduplicated control-plane namespaces for selectors
// along with a lookup map from namespace back to matching selectors.
func collectMeshNamespaces(selectors []MeshType) ([]string, map[string][]MeshType) {
	nsSeen := make(map[string]struct{})
	allNamespaces := make([]string, 0)
	nsToMeshTypes := make(map[string][]MeshType)
	for _, selector := range selectors {
		for _, ns := range controlPlaneNamespace[selector] {
			nsToMeshTypes[ns] = append(nsToMeshTypes[ns], selector)
			if _, ok := nsSeen[ns]; !ok {
				nsSeen[ns] = struct{}{}
				allNamespaces = append(allNamespaces, ns)
			}
		}
	}
	return allNamespaces, nsToMeshTypes
}
