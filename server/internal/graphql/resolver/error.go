package resolver

import (
	"fmt"

	"github.com/meshery/meshkit/errors"

	"github.com/meshery/meshery/server/internal/graphql/model"
)

// Please reference the following before contributing an error code:
// https://docs.meshery.io/project/contributing/contributing-error
// https://github.com/meshery/meshkit/blob/master/errors/errors.go
const (
	ErrResolverInvalidRequestCode         = "meshery-server-1184"
	ErrResolverNilClientCode              = "meshery-server-1185"
	ErrResolverMeshsyncSubscriptionCode   = "meshery-server-1186"
	ErrResolverOperatorSubscriptionCode   = "meshery-server-1187"
	ErrMesheryClientCode                  = "meshery-server-1190"
	ErrResolverPublishBrokerCode          = "meshery-server-1191"
	ErrNoMeshSyncCode                     = "meshery-server-1192"
	ErrBrokerNotConnectedCode             = "meshery-server-1194"
	ErrGettingNamespaceCode               = "meshery-server-1195"
	ErrFetchingPatternsCode               = "meshery-server-1196"
	ErrInvalidOAMTypeCode                 = "meshery-server-1197"
	ErrKubectlDescribeCode                = "meshery-server-1198"
	ErrEmptyCurrentK8sContextCode         = "meshery-server-1199"
	ErrK8sContextCode                     = "meshery-server-1203"
	ErrGettingMeshModelSummaryCode        = "meshery-server-1207"
	ErrGettingRegistryManagerCode         = "meshery-server-1208"
	ErrGettingTelemetryComponentsCode     = "meshery-server-1209"
	ErrAdapterInsufficientInformationCode = "meshery-server-1210"
	ErrGormDatabaseCode                   = "meshery-server-1213"
	ErrResyncClusterCode                  = "meshery-server-1369"
	ErrOperatorControllersHelperCode      = "meshery-server-1474"
	ErrUnsupportedDescribeKindCode        = "meshery-server-1540"
	ErrUnsupportedTargetStatusCode        = "meshery-server-1545"
	ErrOperatorDeployPanicCode            = "meshery-server-1552"

	// Retired with the removal of every GraphQL subscription (subscribeConfiguration,
	// subscribeClusterResources, subscribeMeshModelSummary, subscribePerfProfiles,
	// subscribePerfResults) and of the addon, control plane and data plane listeners.
	// Error codes are stable identifiers — do not reuse 1188, 1189, 1193, 1200, 1201,
	// 1202, 1204, 1205, 1206, 1211 or 1212 for new errors.
)

var (
	ErrNilClient              = errors.New(ErrResolverNilClientCode, errors.Alert, []string{"Kubernetes client not initialized"}, []string{"Kubernetes config is not initialized with Meshery"}, []string{}, []string{"Upload your kubernetes config via the settings dashboard. If uploaded, wait for a minute for it to get initialized"})
	ErrInvalidRequest         = errors.New(ErrResolverInvalidRequestCode, errors.Alert, []string{"Invalid query, please check syntax"}, []string{"The Graphql query requested is invalid"}, []string{}, []string{"Check the query parameters and syntax of the query being run"})
	ErrNoMeshSync             = errors.New(ErrNoMeshSyncCode, errors.Alert, []string{"MeshSync disabled"}, []string{"MeshSync custom controller is not running in your kubernetes cluster"}, []string{"Meshery Operator is not running in your cluster or is crashing"}, []string{"Enable Meshery Operator from the settings page in the UI", "Check for logs in the meshery-operator pods from inside the application for more information"})
	ErrBrokerNotConnected     = errors.New(ErrBrokerNotConnectedCode, errors.Alert, []string{"Broker not connected"}, []string{"Meshery Broker is not connected to Meshery Server"}, []string{"Meshery Broker is crashed or not reachable"}, []string{"Restart Meshery Server", "Please check if Meshery server has access to the Broker"})
	ErrEmptyCurrentK8sContext = errors.New(ErrEmptyCurrentK8sContextCode, errors.Alert, []string{"Current kubernetes context is empty"}, []string{"Meshery is not able to get the current kubernetes context"}, []string{"Meshery is crashed or not reachable"}, []string{"Restart Meshery Server", "Please check if Meshery server is accessible to the Database"})
)

func ErrMeshsyncSubscription(err error) error {
	return errors.New(ErrResolverMeshsyncSubscriptionCode, errors.Alert, []string{"MeshSync Subscription failed", err.Error()}, []string{"GraphQL subscription for MeshSync stopped"}, []string{"Could be a network issue"}, []string{"Check if meshery server is reachable from the browser"})
}

func ErrOperatorSubscription(err error) error {
	return errors.New(ErrResolverOperatorSubscriptionCode, errors.Alert, []string{"Operator Subscription failed", err.Error()}, []string{"GraphQL subscription for Operator stopped"}, []string{"Could be a network issue"}, []string{"Check if meshery server is reachable from the browser"})
}

func ErrGormDatabase(err error) error {
	return errors.New(ErrGormDatabaseCode, errors.Alert, []string{"Database operation failed", err.Error()}, []string{"Database operation failed. Please ensure that the database isn't corrupted"}, []string{"Could be a db issue"}, []string{"Confirm that database connection is working as expected."})
}

func ErrPublishBroker(err error) error {
	return errors.New(ErrResolverPublishBrokerCode, errors.Alert, []string{"Unable to publish to broker", err.Error()}, []string{"Unable to create a broker publisher"}, []string{"Could be a network issue", "Meshery Broker could have crashed"}, []string{"Check if Meshery Broker is reachable from Meshery Server", "Check if Meshery Broker is up and running inside the configured cluster"})
}

func ErrGettingNamespace(err error) error {
	return errors.New(ErrGettingNamespaceCode, errors.Alert, []string{"Cannot get available namespaces"}, []string{err.Error()}, []string{"The table in the database might not exist"}, []string{})
}

func ErrFetchingPatterns(err error) error {
	return errors.New(ErrFetchingPatternsCode, errors.Alert, []string{"Cannot fetch designs"}, []string{err.Error()}, []string{"There might be something wrong with the Meshery or Meshery Cloud"}, []string{"Try again, if still exist, please post an issue on Meshery repository"})
}

func ErrInvalidOAMType() error {
	return errors.New(
		ErrInvalidOAMTypeCode,
		errors.Alert,
		[]string{"invalid oam type is requested"},
		[]string{"invalid oam type requested, supported types are workload, scope, trait "},
		[]string{}, []string{},
	)
}

func ErrUnsupportedDescribeKind(kind string) error {
	e := errors.New(
		ErrUnsupportedDescribeKindCode,
		errors.Alert,
		[]string{"Unsupported resource kind for Meshery's describe"},
		[]string{"Meshery's describe query only supports built-in Kubernetes kinds"},
		[]string{"The kind is a custom resource or another kind that Meshery has no describer for."},
		[]string{"Describe a built-in Kubernetes kind such as Pod, Deployment or Service. For a custom resource, run kubectl describe directly."},
	)
	e.ShortDescription = []string{fmt.Sprintf("Meshery's describe query does not support the resource kind %q", kind)}
	return e
}

func ErrUnsupportedTargetStatus(status model.Status) error {
	e := errors.New(
		ErrUnsupportedTargetStatusCode,
		errors.Alert,
		[]string{"Unsupported target status"},
		[]string{"A status change can only ask for ENABLED or DISABLED"},
		[]string{"The request asked for a status that is reported by Meshery, not one that can be set."},
		[]string{"Send targetStatus ENABLED to install or DISABLED to remove."},
	)
	e.ShortDescription = []string{fmt.Sprintf("Unsupported target status %q: only ENABLED or DISABLED can be requested", status)}
	return e
}

func ErrKubectlDescribe(err error) error {
	return errors.New(
		ErrKubectlDescribeCode,
		errors.Alert,
		[]string{"failed to find the resource", "invalid resource type", "resource doesn't exist"},
		[]string{err.Error(), "invalid kubernetes resource type or couldn't find the specified resource"},
		[]string{}, []string{},
	)
}

func ErrGettingMeshModelSummary(err error) error {
	return errors.New(
		ErrGettingMeshModelSummaryCode,
		errors.Alert,
		[]string{"Unable to retrieve MeshModel Summary"},
		[]string{err.Error()},
		[]string{"Table in the database might not exists"},
		[]string{""},
	)
}

func ErrGettingRegistryManager(err error) error {
	return errors.New(
		ErrGettingRegistryManagerCode,
		errors.Alert,
		[]string{"Unable to retrieve Registry Manager"},
		[]string{err.Error()},
		[]string{"Registry Manager might not exists"},
		[]string{""},
	)
}

func ErrK8sContextSubscription(err error) error {
	return errors.New(ErrK8sContextCode, errors.Alert, []string{"Failed to get k8s context from remote provider", err.Error()}, []string{"There might be something wrong with the Meshery or Meshery Cloud"}, []string{"Could be a network issue"}, []string{""})
}

func ErrGettingTelemetryComponents(err error) error {
	return errors.New(ErrGettingTelemetryComponentsCode, errors.Alert, []string{"unable to retrieve telemetry components"}, []string{err.Error()}, []string{"table in the database might be corrupted"}, []string{"try resetting database from settings"})
}

func ErrAdapterInsufficientInformation(err error) error {
	return errors.New(ErrAdapterInsufficientInformationCode, errors.Critical, []string{"Unable to process adapter request, incomplete request"}, []string{err.Error()}, []string{}, []string{})
}

func ErrResyncCluster(err error) error {
	return errors.New(ErrResyncClusterCode, errors.Alert, []string{"Unable to process resync cluster request"}, []string{err.Error()}, []string{}, []string{})
}

// ErrOperatorControllersHelper reports that the controllers helper that owns
// Meshery Operator lifecycle for a Kubernetes connection could not be reached,
// so an operator install or removal cannot be performed through it.
func ErrOperatorControllersHelper(cause string) error {
	return errors.New(ErrOperatorControllersHelperCode, errors.Alert, []string{"Unable to reach Meshery Operator lifecycle for this Kubernetes connection"}, []string{cause}, []string{"The connection is not connected yet, or its state machine has not finished initializing."}, []string{"Wait for the Kubernetes connection to reach the connected state, then retry.", "If it stays disconnected, check the connection's diagnostics for why its Kubernetes client could not be created."})
}

// ErrOperatorDeployPanic is the recovery payload broadcast when the
// operatorStatus resolver's deploy goroutine is contained by a panic guard.
// A raw panic value would leak an unstable implementation detail (often a
// library-internal type); this MeshKit error carries a stable code, a
// user-safe description that names the failing context, and a remediation
// pointer at the server logs where the guarded panic value and stack are
// recorded through utils.ReportRecoveredPanic.
func ErrOperatorDeployPanic(ctxID string) error {
	return errors.New(
		ErrOperatorDeployPanicCode,
		errors.Alert,
		[]string{fmt.Sprintf("Operator deployment failed unexpectedly for context %q", ctxID)},
		[]string{"The background operator deploy or broker subscribe path raised a panic that the resolver contained to protect the server process."},
		[]string{"Helm install or uninstall panicked (for example on a malformed chart archive or an unexpected Kubernetes API server response), or the Kubernetes dynamic client panicked inside the broker subscribe path."},
		[]string{"See the Meshery server logs for the recovered panic value and stack recorded through utils.ReportRecoveredPanic.", "Retry the operator deploy once the underlying cluster or chart issue has been addressed."},
	)
}
