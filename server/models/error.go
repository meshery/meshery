// Package models - Error codes for Meshery models
package models

import (
	stderrors "errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/meshery/meshery/server/models/httputil"
	"github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/core"
)

// ErrUserIsSystemInstance is returned by Provider.GetUserByID when the
// requested userID matches this Meshery instance's own INSTANCE_ID. Callers
// can use errors.Is to detect the sentinel and return a policy-appropriate
// response (e.g. a 204 so the UI renders a "system" placeholder) instead of
// conflating it with a missing user.
var ErrUserIsSystemInstance = stderrors.New("requested ID is the Meshery instance's system UUID, not a user")

// Please reference the following before contributing an error code:
// https://docs.meshery.io/project/contributing/contributing-error
// https://github.com/meshery/meshkit/blob/master/errors/errors.go
const (
	ErrGrafanaClientCode                  = "meshery-server-1220"
	ErrPageSizeCode                       = "meshery-server-1221"
	ErrPageNumberCode                     = "meshery-server-1222"
	ErrResultIDCode                       = "meshery-server-1223"
	ErrPerfIDCode                         = "meshery-server-1224"
	ErrMarshalCode                        = "meshery-server-1225"
	ErrUnmarshalCode                      = "meshery-server-1226"
	ErrGenerateUUIDCode                   = "meshery-server-1227"
	ErrLocalProviderSupportCode           = "meshery-server-1228"
	ErrGrafanaOrgCode                     = "meshery-server-1229"
	ErrGrafanaBoardsCode                  = "meshery-server-1230"
	ErrGrafanaDashboardCode               = "meshery-server-1231"
	ErrGrafanaDataSourceCode              = "meshery-server-1232"
	ErrNilQueryCode                       = "meshery-server-1233"
	ErrGrafanaDataCode                    = "meshery-server-1234"
	ErrApplicationFileNameCode            = "meshery-server-1235"
	ErrFilterFileNameCode                 = "meshery-server-1236"
	ErrPatternFileNameCode                = "meshery-server-1237"
	ErrMakeDirCode                        = "meshery-server-1238"
	ErrFolderStatCode                     = "meshery-server-1239"
	ErrUserIDCode                         = "meshery-server-1240"
	ErrDBConnectionCode                   = "meshery-server-1241"
	ErrNilConfigDataCode                  = "meshery-server-1242"
	ErrDBOpenCode                         = "meshery-server-1243"
	ErrDBRLockCode                        = "meshery-server-1244"
	ErrDBLockCode                         = "meshery-server-1245"
	ErrDBReadCode                         = "meshery-server-1246"
	ErrDBDeleteCode                       = "meshery-server-1247"
	ErrCopyCode                           = "meshery-server-1248"
	ErrDBPutCode                          = "meshery-server-1249"
	ErrPrometheusGetNodesCode             = "meshery-server-1250"
	ErrPrometheusLabelSeriesCode          = "meshery-server-1251"
	ErrPrometheusQueryRangeCode           = "meshery-server-1252"
	ErrPrometheusStaticBoardCode          = "meshery-server-1253"
	ErrTokenRefreshCode                   = "meshery-server-1254"
	ErrGetTokenCode                       = "meshery-server-1255"
	ErrDataReadCode                       = "meshery-server-1256"
	ErrTokenDecodeCode                    = "meshery-server-1257"
	ErrNilJWKsCode                        = "meshery-server-1258"
	ErrNilKeysCode                        = "meshery-server-1259"
	ErrTokenExpiredCode                   = "meshery-server-1260"
	ErrTokenClaimsCode                    = "meshery-server-1261"
	ErrTokenClientCheckCode               = "meshery-server-1262"
	ErrTokenPraseCode                     = "meshery-server-1263"
	ErrJWKsKeysCode                       = "meshery-server-1264"
	ErrDecodeBase64Code                   = "meshery-server-1265"
	ErrMarshalPKIXCode                    = "meshery-server-1266"
	ErrEncodingPEMCode                    = "meshery-server-1267"
	ErrPraseUnverifiedCode                = "meshery-server-1268"
	ErrEncodingCode                       = "meshery-server-1269"
	ErrFetchCode                          = "meshery-server-1270"
	ErrPostCode                           = "meshery-server-1271"
	ErrDeleteCode                         = "meshery-server-1272"
	ErrInvalidCapabilityCode              = "meshery-server-1273"
	ErrResultDataCode                     = "meshery-server-1274"
	ErrUnableToPersistsResultCode         = "meshery-server-1275"
	ErrValidURLCode                       = "meshery-server-1276"
	ErrTestEndpointCode                   = "meshery-server-1277"
	ErrLoadgeneratorCode                  = "meshery-server-1278"
	ErrProtocolCode                       = "meshery-server-1279"
	ErrTestClientCode                     = "meshery-server-1280"
	ErrParsingTestCode                    = "meshery-server-1281"
	ErrFieldCode                          = "meshery-server-1282"
	ErrFetchDataCode                      = "meshery-server-1283"
	ErrIndexOutOfRangeCode                = "meshery-server-1284"
	ErrSessionCopyCode                    = "meshery-server-1285"
	ErrSavingSeededComponentsCode         = "meshery-server-1286"
	ErrGettingSeededComponentsCode        = "meshery-server-1287"
	ErrDownloadingSeededComponentsCode    = "meshery-server-1288"
	ErrContextIDCode                      = "meshery-server-1289"
	ErrMesheryInstanceIDCode              = "meshery-server-1290"
	ErrMesheryNotInClusterCode            = "meshery-server-1291"
	ErrBrokerNotFoundCode                 = "meshery-server-1292"
	ErrCreateOperatorDeploymentConfigCode = "meshery-server-1293"
	ErrRequestMeshsyncStoreCode           = "meshery-server-1294"
	ErrBrokerSubscriptionCode             = "meshery-server-1295"
	ErrContextAlreadyPersistedCode        = "meshery-server-1296"
	ErrGetPackageCode                     = "meshery-server-1297"
	ErrTokenRevokeCode                    = "meshery-server-1298"
	ErrTokenIntrospectCode                = "meshery-server-1299"
	ErrShareDesignCode                    = "meshery-server-1300"
	ErrUnreachableRemoteProviderCode      = "meshery-server-1301"
	ErrShareFilterCode                    = "meshery-server-1302"
	ErrPersistEventCode                   = "meshery-server-1303"
	ErrInvalidEventDataCode               = "meshery-server-1357"
	ErrUnreachableKubeAPICode             = "meshery-server-1304"
	ErrFlushMeshSyncDataCode              = "meshery-server-1305"
	ErrEmptyMeshSyncHandlerCode           = "meshery-server-1441"
	ErrUpdateConnectionStatusCode         = "meshery-server-1306"
	ErrResultNotFoundCode                 = "meshery-server-1307"
	ErrPersistCredentialCode              = "meshery-server-1308"
	ErrPersistConnectionCode              = "meshery-server-1309"
	ErrPrometheusScanCode                 = "meshery-server-1310"
	ErrInitLoggerCode                     = "meshery-server-1484"
	ErrGrafanaScanCode                    = "meshery-server-1311"
	ErrDBCreateCode                       = "meshery-server-1312"
	ErrDoRequestCode                      = "meshery-server-1321"
	ErrMarshalYAMLCode                    = "meshery-server-1322"
	ErrSessionNotReadIntactCode           = "meshery-server-1332"
	ErrSessionNotFoundCode                = "meshery-server-1333"
	ErrTokenRetryCode                     = "meshery-server-1334"
	ErrUrlParseCode                       = "meshery-server-1335"
	ErrCloseIoReaderCode                  = "meshery-server-1336"
	ErrDownloadPackageCode                = "meshery-server-1337"
	ErrOperationNotAvailableCode          = "meshery-server-1338"
	ErrTokenVerifyCode                    = "meshery-server-1339"
	ErrLogoutCode                         = "meshery-server-1340"
	ErrGetSessionCookieCode               = "meshery-server-1341"
	ErrCloneCode                          = "meshery-server-1342"
	ErrPublishCode                        = "meshery-server-1343"
	ErrUnPublishCode                      = "meshery-server-1344"
	ErrSaveConnectionCode                 = "meshery-server-1345"
	ErrGenerateK8sHandlerCode             = "meshery-server-1346"
	ErrRetrieveK8sClusterIDCode           = "meshery-server-1347"
	ErrCreateResourceEntryCode            = "meshery-server-1348"
	ErrInitializeDBHandlerCode            = "meshery-server-1349"
	ErrDeleteK8sResourceCode              = "meshery-server-1350"
	ErrCreateK8sResourceCode              = "meshery-server-1351"
	ErrGetResourceCode                    = "meshery-server-1352"
	ErrDeleteResourceCode                 = "meshery-server-1353"
	ErrRecreateResourceCode               = "meshery-server-1354"
	ErrUpdateResourceCode                 = "meshery-server-1355"
	ErrEmptySessionCode                   = "meshery-server-1356"
	ErrSeedingComponentsCode              = "meshery-server-1358"
	ErrSeedingConnectionsCode             = "meshery-server-1462"
	ErrSeedingConnectionKindCode          = "meshery-server-1463"
	ErrNoSystemEventSinkCode              = "meshery-server-1482"
	ErrSeedingStagePanicCode              = "meshery-server-1483"
	ErrKeysRegisterColumnMissingCode      = "meshery-server-1486"
	ErrMigrateEventCorrelationIndexCode   = "meshery-server-1487"
	ErrAttachEventErrorCode               = "meshery-server-1488"
	ErrImportFailureCode                  = "meshery-server-1359"
	ErrMarshallingDesignIntoYAMLCode      = "meshery-server-1135"
	ErrStatusCodeCode                     = "meshery-server-1368"
	ErrMeshsyncDataHandlerCode            = "meshery-server-1370"
	ErrReconcileServerIDCode              = "meshery-server-1445"
	ErrWorkspaceMissingInputCode          = "meshery-server-1375"
	ErrMeshsyncEventCode                  = "meshery-server-1379"
	ErrMeshsyncStoreUpdatesCode           = "meshery-server-1380"
	ErrRemoteProviderCapabilitiesCode     = "meshery-server-1420"
	ErrRemoteProviderAuthExhaustedCode    = "meshery-server-1421"
	ErrInvalidUUIDValueCode               = "meshery-server-1432"
	ErrSystemSettingsCode                 = "meshery-server-1439"
	ErrApplyControllersConfigCode         = "meshery-server-1440"
	ErrReconcileOperatorChartVersionCode  = "meshery-server-1466"
	ErrOperatorHandlerNotAttachedCode     = "meshery-server-1465"
	ErrAnonymousUserIDMissingCode         = "meshery-server-1467"
	ErrNoOperatorChartPublishedCode       = "meshery-server-1468"
	ErrOperatorChartNotPinnedCode         = "meshery-server-1469"
	ErrOperatorChartNotPublishedCode      = "meshery-server-1470"
	ErrOperatorChartSubstitutedCode       = "meshery-server-1471"
	ErrNoMesheryReleasesFoundCode         = "meshery-server-1472"
	ErrInvalidExtensionProxyPathCode      = "meshery-server-1490"
	ErrMigrateEventIndexesCode            = "meshery-server-1491"
	ErrHandlerPanicCode                   = "meshery-server-1495"
	ErrInvalidDesignVersionCode           = "meshery-server-1496"
	ErrKubeconfigUnreadableCode           = "meshery-server-1501"
	ErrUnsafeKubeCredentialCode           = "meshery-server-1500"
	ErrInvalidPerformanceProfileCode      = "meshery-server-1502"
	ErrInvalidWorkspaceCode               = "meshery-server-1504"
	ErrInvalidEnvironmentCode             = "meshery-server-1505"
	ErrUnregisteredEnforcedProviderCode   = "meshery-server-1521"
	ErrAmbiguousEnforcedProviderCode      = "meshery-server-1522"
	ErrMigrateConnectionTypeCode          = "meshery-server-1526"
	ErrMigrateMeshSyncIndexesCode         = "meshery-server-1527"
	ErrResultsProfileIndexCode            = "meshery-server-1529"
	ErrWorkspaceDesignMappingIndexCode    = "meshery-server-1531"
	ErrPublishedVisibilityCode            = "meshery-server-1534"
	ErrNilPatternCode                     = "meshery-server-1535"
	ErrConnectionKindConflictCode         = "meshery-server-1539"
	ErrDesignChangedCode                  = "meshery-server-1551"
	ErrResultsDateBoundCode               = "meshery-server-1553"
)

const ErrWorkspaceEnvironmentMappingIndexCode = "meshery-server-1543"

var (
	// ErrKubeconfigUnreadable is returned when discovery is given bytes that
	// are not a kubeconfig. A valid kubeconfig that simply lists no contexts
	// is not this error. It is a package-level value so callers match it with
	// errors.Is.
	ErrKubeconfigUnreadable    = errors.New(ErrKubeconfigUnreadableCode, errors.Alert, []string{"The kubeconfig could not be parsed"}, []string{"The uploaded file is empty, is not YAML, or does not look like a kubeconfig (it has no kind: Config, current-context, clusters, contexts, or users)."}, []string{"A different file was selected, or the kubeconfig was truncated or edited by hand."}, []string{"Upload the kubeconfig file itself (for example ~/.kube/config), and check it with kubectl config view --kubeconfig <file>."})
	ErrResultID                = errors.New(ErrResultIDCode, errors.Alert, []string{"Given resultID is not valid"}, []string{"Given resultID is nil"}, []string{}, []string{})
	ErrLocalProviderSupport    = errors.New(ErrLocalProviderSupportCode, errors.Alert, []string{"Method not supported by local provider"}, []string{}, []string{}, []string{})
	ErrNilQuery                = errors.New(ErrNilQueryCode, errors.Alert, []string{"Query data passed is nil"}, []string{}, []string{}, []string{})
	ErrApplicationFileName     = errors.New(ErrApplicationFileNameCode, errors.Alert, []string{"Invalid Applicationfile"}, []string{"Name field is either not present or is not valid"}, []string{}, []string{})
	ErrFilterFileName          = errors.New(ErrFilterFileNameCode, errors.Alert, []string{"Invalid Filterfile"}, []string{"Name field is either not present or is not valid"}, []string{}, []string{})
	ErrPatternFileName         = errors.New(ErrPatternFileNameCode, errors.Alert, []string{"Invalid Patternfile"}, []string{"Name field is either not present or is not valid"}, []string{}, []string{})
	ErrUserID                  = errors.New(ErrUserIDCode, errors.Alert, []string{"User ID is empty"}, []string{}, []string{}, []string{})
	ErrDBConnection            = errors.New(ErrDBConnectionCode, errors.Alert, []string{"Connection to database does not exist"}, []string{}, []string{}, []string{})
	ErrNilConfigData           = errors.New(ErrNilConfigDataCode, errors.Alert, []string{"Given config data is nil"}, []string{}, []string{}, []string{})
	ErrNilJWKs                 = errors.New(ErrNilJWKsCode, errors.Alert, []string{"Invalid JWks"}, []string{"Value of JWKs is nil"}, []string{}, []string{})
	ErrNilKeys                 = errors.New(ErrNilKeysCode, errors.Alert, []string{"Key not found"}, []string{"JWK not found for the given KeyID"}, []string{}, []string{})
	ErrTokenExpired            = errors.New(ErrTokenExpiredCode, errors.Alert, []string{"Token has expired"}, []string{"Token is invalid, it has expired"}, []string{}, []string{})
	ErrTokenClaims             = errors.New(ErrTokenClaimsCode, errors.Alert, []string{"Error occurred while parsing JWT claims"}, []string{"JWTs are encoded and signed, ensuring the integrity and authenticity of the claims they contain."}, []string{}, []string{})
	ErrValidURL                = errors.New(ErrValidURLCode, errors.Alert, []string{"Enter valid URLs"}, []string{}, []string{}, []string{})
	ErrTestEndpoint            = errors.New(ErrTestEndpointCode, errors.Alert, []string{"Minimum one test endpoint needs to be specified"}, []string{}, []string{}, []string{})
	ErrLoadgenerator           = errors.New(ErrLoadgeneratorCode, errors.Alert, []string{"specify valid load generator"}, []string{}, []string{}, []string{})
	ErrProtocol                = errors.New(ErrProtocolCode, errors.Alert, []string{"specify the Protocol for all clients"}, []string{}, []string{}, []string{})
	ErrTestClient              = errors.New(ErrTestClientCode, errors.Alert, []string{"minimum one test client needs to be specified"}, []string{}, []string{}, []string{})
	ErrParsingTest             = errors.New(ErrParsingTestCode, errors.Alert, []string{"error parsing test duration, please refer to: https://docs.meshery.io/guides/mesheryctl#performance-management"}, []string{}, []string{}, []string{})
	ErrField                   = errors.New(ErrFieldCode, errors.Alert, []string{"Error: name field is blank"}, []string{}, []string{}, []string{})
	ErrIndexOutOfRange         = errors.New(ErrIndexOutOfRangeCode, errors.Alert, []string{"Error: index out of range"}, []string{}, []string{}, []string{})
	ErrContextID               = errors.New(ErrContextIDCode, errors.Alert, []string{"Error: Context ID is empty"}, []string{}, []string{}, []string{})
	ErrMesheryInstanceID       = errors.New(ErrMesheryInstanceIDCode, errors.Alert, []string{"Error: Meshery Instance ID is empty or is invalid"}, []string{}, []string{}, []string{})
	ErrMesheryNotInCluster     = errors.New(ErrMesheryNotInClusterCode, errors.Alert, []string{"Error: Meshery is not running inside a cluster"}, []string{}, []string{}, []string{})
	ErrContextAlreadyPersisted = errors.New(ErrContextAlreadyPersistedCode, errors.Alert, []string{"kubernetes context already persisted with provider"}, []string{"kubernetes context already persisted with provider"}, []string{}, []string{})
	ErrTokenRetry              = errors.New(ErrTokenRetryCode, errors.Alert, []string{"Error occurred, retrying after refresh to fetch token"}, []string{}, []string{}, []string{})
	ErrOperationNotAvailable   = errors.New(ErrOperationNotAvailableCode, errors.Alert, []string{"Operation not available"}, []string{}, []string{}, []string{})
	ErrEmptySession            = errors.New(ErrEmptySessionCode, errors.Alert, []string{"No session found in the request"}, []string{"Unable to find \"token\" cookie in the request."}, []string{"User is not authenticated with the selected Provider.", "Browser might be restricting use of cookies."}, []string{"Choose a Provider and login to establish an active session (receive a new token and cookie). Optionally, try using a private/incognito browser window.", "Verify that your browser settings allow cookies."})
)

func ErrCloseIoReader(err error) error {
	return errors.New(ErrCloseIoReaderCode, errors.Alert,
		[]string{"Error closing response body reader."},
		[]string{err.Error()},
		[]string{"An error occurred while attempting to close response body reader."},
		[]string{"Ensure the response body reader is in a state that allows it to be closed."})
}
func ErrGetPackage(err error) error {
	return errors.New(ErrGetPackageCode, errors.Alert, []string{"Could not get the package"}, []string{"", err.Error()}, []string{""}, []string{"Make sure the configurations are correct"})
}
func ErrUrlParse(err error) error {
	return errors.New(ErrUrlParseCode, errors.Alert, []string{"Error parsing the URL"}, []string{"", err.Error()}, []string{""}, []string{"Make sure the URL is correct"})
}
func ErrBrokerSubscription(err error) error {
	return errors.New(ErrBrokerSubscriptionCode, errors.Alert, []string{"Could not subscribe to the broker subject"}, []string{"", err.Error()}, []string{""}, []string{"Make sure meshery broker is healthy"})
}
func ErrLogout(err error) error {
	return errors.New(ErrLogoutCode, errors.Alert, []string{"Unable to perform logout"}, []string{err.Error()}, []string{"Session might already been revoked", "Remote provider is not able to complete the request"}, []string{"Close the tabs and open Meshery UI again. Optionally, try using a private/incognito browser window."})
}
func ErrRequestMeshsyncStore(err error) error {
	return errors.New(ErrRequestMeshsyncStoreCode, errors.Alert, []string{"Meshsync store request could not be issued"}, []string{"", err.Error()}, []string{""}, []string{"Make sure meshery broker is healthy"})
}

func ErrCreateOperatorDeploymentConfig(err error) error {
	return errors.New(ErrCreateOperatorDeploymentConfigCode, errors.Alert, []string{"Operator deployment configuration could not be created."}, []string{"", err.Error()}, []string{""}, []string{""})
}
func ErrCreateResourceEntry(err error) error {
	return errors.New(ErrCreateResourceEntryCode, errors.Alert,
		[]string{"Failed to create resource entry"},
		[]string{err.Error()},
		[]string{"Possible causes include invalid input data, database issues, or network problems."},
		[]string{"Verify the input data is correct. Ensure the database is reachable and properly configured."})
}

func ErrBrokerNotFound(err error) error {
	return errors.New(ErrBrokerNotFoundCode, errors.Alert, []string{"Meshery broker not found"}, []string{"Unable to find meshery broker in the cluster", err.Error()}, []string{"Invalid Grafana Endpoint or API-Key"}, []string{"Update your Grafana URL and API-Key from the settings page in the UI"})
}

func ErrGrafanaClient(err error) error {
	return errors.New(ErrGrafanaClientCode, errors.Alert, []string{"Unable to initialize Grafana Client"}, []string{"Unable to initializes client for interacting with an instance of Grafana server", err.Error()}, []string{"Invalid Grafana Endpoint or API-Key"}, []string{"Update your Grafana URL and API-Key from the settings page in the UI"})
}

func ErrPageSize(err error) error {
	return errors.New(ErrPageSizeCode, errors.Alert, []string{"Unable to prase the Page Size"}, []string{err.Error()}, []string{}, []string{})
}

func ErrPageNumber(err error) error {
	return errors.New(ErrPageNumberCode, errors.Alert, []string{"Unable to parse the Page Number"}, []string{err.Error()}, []string{}, []string{})
}

func ErrPerfID(err error) error {
	return errors.New(ErrPerfIDCode, errors.Alert, []string{"Invalid performance profile ID"}, []string{err.Error()}, []string{}, []string{})
}
func ErrPublish(err error, obj string) error {
	return errors.New(ErrPublishCode, errors.Alert, []string{fmt.Sprintf("Error while publishing %s to catalog", obj)}, []string{err.Error()}, []string{}, []string{})
}
func ErrUnpPublish(err error, obj string) error {
	return errors.New(ErrUnPublishCode, errors.Alert, []string{fmt.Sprintf("Error while unpublishing %s from catalog", obj)}, []string{err.Error()}, []string{}, []string{})
}
func ErrMarshal(err error, obj string) error {
	return errors.New(ErrMarshalCode, errors.Alert, []string{"Unable to marshal the : ", obj}, []string{err.Error()}, []string{"Object is not a valid json object"}, []string{"Make sure if the object passed has json tags"})
}
func ErrGenerateK8sHandler(err error, contextName string) error {
	return errors.New(ErrGenerateK8sHandlerCode, errors.Alert,
		[]string{fmt.Sprintf("Error generating Kubernetes handler, skipping context %s", contextName)},
		[]string{err.Error()},
		[]string{"Possible causes include invalid Kubernetes context, missing configuration, or network issues."},
		[]string{"Verify the Kubernetes context configuration. Ensure the Kubernetes cluster is reachable and the configuration is correct."})
}
func ErrRetrieveK8sClusterID(err error, contextName string) error {
	return errors.New(ErrRetrieveK8sClusterIDCode, errors.Alert,
		[]string{fmt.Sprintf("Could not retrieve Kubernetes cluster ID, skipping context %s", contextName)},
		[]string{err.Error()},
		[]string{"Possible causes include invalid Kubernetes context, missing or incorrect configuration, or network issues."},
		[]string{"Verify the Kubernetes context configuration. Ensure the Kubernetes cluster is reachable and the configuration is correct."})
}

func ErrUnmarshal(err error, obj string) error {
	return errors.New(ErrUnmarshalCode, errors.Alert, []string{"Unable to unmarshal the : ", obj}, []string{err.Error()}, []string{"Object is not a valid json object"}, []string{"Make sure if the object passed is a valid json"})
}
func ErrGetSessionCookie(err error) error {
	return errors.New(ErrGetSessionCookieCode, errors.Alert, []string{"Error occurred while getting session cookie"}, []string{err.Error()}, []string{}, []string{})
}
func ErrEncoding(err error, obj string) error {
	return errors.New(ErrEncodingCode, errors.Alert, []string{"Error encoding the : ", obj}, []string{err.Error()}, []string{"Object is not a valid json object"}, []string{"Make sure if the object passed is a valid json"})
}

// ErrFetch and ErrPost are the two provider-layer constructors that know the
// HTTP status the remote provider actually responded with. Both tag the error
// with that status via httputil.WithProviderStatus so handlers can propagate
// the real failure (see httputil.StatusForProviderError) instead of hardcoding
// one. Without the tag a provider 403 surfaced to the browser as a 404.
func ErrFetch(err error, obj string, statusCode int) error {
	return httputil.WithProviderStatus(
		errors.New(ErrFetchCode, errors.Alert, []string{"Unable to fetch data from the Provider", obj}, []string{"Status Code: " + fmt.Sprint(statusCode) + " ", err.Error()}, []string{}, []string{}),
		statusCode,
	)
}

func ErrPost(err error, obj string, statusCode int) error {
	return httputil.WithProviderStatus(
		errors.New(ErrPostCode, errors.Alert, []string{"Unable to post data to the Provider", obj}, []string{"Status Code: " + fmt.Sprint(statusCode) + " ", err.Error()}, []string{}, []string{}),
		statusCode,
	)
}
func ErrStatusCode(statusCode int) error {
	return errors.New(
		ErrStatusCodeCode,
		errors.Alert,
		[]string{"Request was not successful"},
		[]string{fmt.Sprintf("Received unexpected status code: %d. ", statusCode)},
		[]string{
			"The server might be down or temporarily unavailable.",
			"There could be network connectivity issues between the client and the server.",
			"The API endpoint might be misconfigured, or the server is experiencing high load.",
		},
		[]string{
			"Check if the server is online and operational.",
			"Verify network connectivity and ensure there are no firewalls or DNS issues blocking the request.",
			"Confirm the API endpoint is correct and functional."},
	)
}

// ErrRemoteProviderCapabilities wraps a failure to load the capability
// manifest from the remote provider. This runs on session bootstrap and on
// post-login token exchange; when it fails the UI falls back to a minimal
// feature set, so surfacing a structured code lets the client distinguish it
// from handlers.ErrTransientProvider (which is a full provider outage).
func ErrRemoteProviderCapabilities(err error) error {
	return errors.New(
		ErrRemoteProviderCapabilitiesCode,
		errors.Alert,
		[]string{"Failed to load capabilities from remote provider"},
		[]string{fmt.Sprintf("Meshery Server could not retrieve the feature manifest from the remote provider: %v", err)},
		[]string{"Remote provider is unreachable, the manifest endpoint is down, or the response is malformed."},
		[]string{"Verify the remote provider is reachable, check its manifest endpoint, and retry."},
	)
}

// ErrRemoteProviderAuthExhausted wraps the terminal "redirect loop detected"
// state in the remote-provider auth flow. After MaxAuthRetries redirects
// without a valid session, the provider gives up rather than cookie-thrash;
// clients receiving this code should show a remediation prompt rather than
// silently retrying.
func ErrRemoteProviderAuthExhausted(err error) error {
	return errors.New(
		ErrRemoteProviderAuthExhaustedCode,
		errors.Alert,
		[]string{"Authentication failed after multiple attempts"},
		[]string{fmt.Sprintf("Remote provider auth retries exhausted: %v", err)},
		[]string{"Invalid or expired credentials, or the auth endpoint is rejecting requests."},
		[]string{"Log out and sign in again; if this persists, check that the remote provider's auth endpoint is healthy."},
	)
}

// ErrDelete reports a delete that the remote provider refused. Like ErrFetch
// and ErrPost it tags the error with the provider's own HTTP status, so a
// handler can answer with the status the provider actually returned instead of
// fabricating one. Without the tag a DELETE of an id the provider had never
// issued reached the client as a 500 "Failed to Save: .connection", which
// reads as "the provider database is down" for what is only a missing record.
func ErrDelete(err error, obj string, statusCode int) error {
	return httputil.WithProviderStatus(
		errors.New(ErrDeleteCode, errors.Alert, []string{"Unable to de-register Meshery Server from Remote Provider", obj}, []string{"Status Code: " + fmt.Sprint(statusCode) + " ", err.Error()}, []string{"Network connectivity to Remote Provider may not be available. Session might have expired; token could be invalid."}, []string{"Verify that the Remote Provider is available. Ensure that you have an active session / valid token."}),
		statusCode,
	)
}

func ErrDecodeBase64(err error, obj string) error {
	return errors.New(ErrDecodeBase64Code, errors.Alert, []string{"Error occurred while decoding base65 string", obj}, []string{err.Error()}, []string{}, []string{})
}

func ErrMarshalPKIX(err error) error {
	return errors.New(ErrMarshalPKIXCode, errors.Alert, []string{"Error occurred while marshaling PKIX"}, []string{err.Error()}, []string{}, []string{})
}

func ErrEncodingPEM(err error) error {
	return errors.New(ErrEncodingPEMCode, errors.Alert, []string{"Error occurred while encoding jwk to pem"}, []string{err.Error()}, []string{}, []string{})
}

func ErrPraseUnverified(err error) error {
	return errors.New(ErrPraseUnverifiedCode, errors.Alert, []string{"Error occurred while prasing tokens (unverified)"}, []string{err.Error()}, []string{}, []string{})
}
func ErrClone(err error, obj string) error {
	return errors.New(ErrCloneCode, errors.Alert, []string{fmt.Sprintf("Error occurred while cloning the %s", obj)}, []string{err.Error()}, []string{}, []string{})
}
func ErrDataRead(err error, r string) error {
	return errors.New(ErrDataReadCode, errors.Alert, []string{"Error occurred while reading from the Reader", r}, []string{err.Error()}, []string{}, []string{})
}

func ErrResultData() error {
	return errors.New(ErrResultDataCode, errors.Alert, []string{"given result data is nil"}, []string{}, []string{}, []string{})
}

func ErrUnableToPersistsResult(err error) error {
	return errors.New(ErrUnableToPersistsResultCode, errors.Alert, []string{"unable to persists the result data"}, []string{err.Error()}, []string{}, []string{})
}

func ErrGenerateUUID(err error) error {
	return errors.New(ErrGenerateUUIDCode, errors.Alert, []string{"Unable to generate a new UUID"}, []string{err.Error()}, []string{}, []string{})
}

func ErrInvalidUUID(err error) error {
	return errors.New(ErrInvalidUUIDValueCode, errors.Alert, []string{"Invalid UUID"}, []string{err.Error()}, []string{"The provided identifier is not a valid UUID"}, []string{"Provide a valid UUID"})
}

func ErrInvalidPerformanceProfile(err error) error {
	return httputil.WithProviderStatus(
		errors.New(
			ErrInvalidPerformanceProfileCode,
			errors.Alert,
			[]string{"Invalid performance profile"},
			[]string{err.Error()},
			[]string{"The performance profile object is nil or invalid"},
			[]string{"Ensure a valid, non-nil performance profile is provided"},
		),
		http.StatusBadRequest,
	)
}

// ErrInvalidWorkspace constructs a MeshKit error for nil or invalid workspace inputs.
func ErrInvalidWorkspace(err error) error {
	detail := "workspace cannot be nil"
	if err != nil {
		detail = err.Error()
	}
	return httputil.WithProviderStatus(
		errors.New(
			ErrInvalidWorkspaceCode,
			errors.Alert,
			[]string{"Invalid workspace"},
			[]string{detail},
			[]string{"The workspace object or payload is nil or invalid"},
			[]string{"Ensure a valid, non-nil workspace or payload is provided"},
		),
		http.StatusBadRequest,
	)
}

// ErrInvalidEnvironment constructs a MeshKit error for nil or invalid environment inputs.
func ErrInvalidEnvironment(err error) error {
	detail := "environment cannot be nil"
	if err != nil {
		detail = err.Error()
	}
	return httputil.WithProviderStatus(
		errors.New(
			ErrInvalidEnvironmentCode,
			errors.Alert,
			[]string{"Invalid environment"},
			[]string{detail},
			[]string{"The environment object or payload is nil or invalid"},
			[]string{"Ensure a valid, non-nil environment or payload is provided"},
		),
		http.StatusBadRequest,
	)
}

func ErrGrafanaOrg(err error) error {
	return errors.New(ErrGrafanaOrgCode, errors.Alert, []string{"Failed to get Org data from Grafana"}, []string{err.Error()}, []string{"Invalid URL", "Invalid API-Key"}, []string{})
}

func ErrGrafanaBoards(err error) error {
	return errors.New(ErrGrafanaBoardsCode, errors.Alert, []string{"Unable to get Grafana Boards"}, []string{err.Error()}, []string{"Grafana endpoint might not be reachable from Meshery", "Grafana endpoint is incorrect"}, []string{"Check if your Grafana endpoint is correct", "Connect to Grafana from the settings page in the UI"})
}

func ErrGrafanaDashboard(err error, UID string) error {
	return errors.New(ErrGrafanaDashboardCode, errors.Alert, []string{"Error getting grafana dashboard from UID", UID}, []string{err.Error()}, []string{}, []string{})
}

func ErrGrafanaDataSource(err error, ds string) error {
	return errors.New(ErrGrafanaDataSourceCode, errors.Alert, []string{"Error getting Grafana Board's Datasource", ds}, []string{err.Error()}, []string{}, []string{})
}
func ErrDownloadPackage(err error, packageName string) error {
	return errors.New(ErrDownloadPackageCode, errors.Alert, []string{fmt.Sprintf("Error downloading %s ", packageName)}, []string{err.Error()}, []string{}, []string{})

}
func ErrSessionNotReadIntact(userID string) error {
	return errors.New(ErrSessionNotReadIntactCode, errors.Alert,
		[]string{fmt.Sprintf("session for user with id: %s was NOT read intact.", userID)},
		[]string{},
		[]string{"The session data might be corrupted or not properly saved."},
		[]string{""})
}

func ErrSessionNotFound(userID string) error {
	return errors.New(ErrSessionNotFoundCode, errors.Alert,
		[]string{fmt.Sprintf("unable to find session for user with id: %s.", userID)},
		[]string{},
		[]string{"The session might not exist or could have been deleted."},
		[]string{"Check if the session data was correctly saved."})
}

func ErrGrafanaData(err error, apiEndpoint string) error {
	return errors.New(ErrGrafanaDataCode, errors.Alert, []string{"Error getting data from Grafana API", apiEndpoint}, []string{err.Error()}, []string{}, []string{})
}

func ErrMakeDir(err error, dir string) error {
	return errors.New(ErrMakeDirCode, errors.Alert, []string{"Unable to create directory/folder", dir}, []string{err.Error()}, []string{}, []string{})
}

func ErrFolderStat(err error, dir string) error {
	return errors.New(ErrFolderStatCode, errors.Alert, []string{"Unable to find (os.stat) the folder", dir}, []string{err.Error()}, []string{}, []string{})
}

func ErrDBOpen(err error) error {
	return errors.New(ErrDBOpenCode, errors.Alert, []string{"Unable to open the database"}, []string{err.Error()}, []string{}, []string{})
}

func ErrDBRLock(err error) error {
	return errors.New(ErrDBRLockCode, errors.Alert, []string{"Unable to obtain read lock from the database"}, []string{err.Error()}, []string{}, []string{})
}

func ErrDBLock(err error) error {
	return errors.New(ErrDBLockCode, errors.Alert, []string{"Unable to obtain write lock from the database"}, []string{err.Error()}, []string{}, []string{})
}

func ErrDBRead(err error) error {
	return errors.New(ErrDBReadCode, errors.Alert, []string{"Unable to read data from the database"}, []string{err.Error()}, []string{}, []string{})
}

func ErrDBPut(err error) error {
	return errors.New(ErrDBPutCode, errors.Alert, []string{"Unable to Persist config data."}, []string{err.Error()}, []string{}, []string{})
}

func ErrDBDelete(err error, user string) error {
	return errors.New(ErrDBDeleteCode, errors.Alert, []string{"Unable to delete config data for the user", user}, []string{err.Error()}, []string{}, []string{})
}

func ErrCopy(err error, obj string) error {
	return errors.New(ErrCopyCode, errors.Alert, []string{"Error occurred while copying", obj}, []string{err.Error()}, []string{}, []string{})
}

func ErrPrometheusGetNodes(err error) error {
	return errors.New(ErrPrometheusGetNodesCode, errors.Alert, []string{"Prometheus Client unable to get all nodes"}, []string{err.Error()}, []string{}, []string{})
}

func ErrPrometheusStaticBoard(err error) error {
	return errors.New(ErrPrometheusStaticBoardCode, errors.Alert, []string{"Unbale to get Static Boards"}, []string{err.Error()}, []string{}, []string{})
}

func ErrPrometheusLabelSeries(err error) error {
	return errors.New(ErrPrometheusLabelSeriesCode, errors.Alert, []string{"Unable to get the label set series"}, []string{err.Error()}, []string{}, []string{})
}

func ErrPrometheusQueryRange(err error, query string, startTime, endTime time.Time, step time.Duration) error {
	return errors.New(ErrPrometheusQueryRangeCode, errors.Alert, []string{"Unable to fetch data for the query", fmt.Sprintf("Query: %s, with start: %v, end: %v, step: %v", query, startTime, endTime, step)}, []string{err.Error()}, []string{}, []string{})
}

func ErrTokenRefresh(err error) error {
	return errors.New(ErrTokenRefreshCode, errors.Alert, []string{"Error occurred while Refreshing the token"}, []string{err.Error()}, []string{}, []string{})
}
func ErrTokenVerify(err error) error {
	return errors.New(ErrTokenVerifyCode, errors.Alert, []string{"Validation of refreshed token failed."}, []string{err.Error()}, []string{}, []string{})
}

func ErrTokenRevoke(err error) error {
	return errors.New(ErrTokenRevokeCode, errors.Alert, []string{"Error occurred while revoking the token"}, []string{err.Error()}, []string{"Unable to revoke token. Token appears to be a malformed base64 token."}, []string{"Try logging out (again) in order to fully close your session (and revoke the session token)."})
}

func ErrTokenIntrospect(err error) error {
	return errors.New(ErrTokenIntrospectCode, errors.Alert, []string{"token introspection failed"}, []string{err.Error()}, []string{"Invalid session token. Token has revoked."}, []string{"Login again to establish a new session with valid token."})
}

func ErrGetToken(err error) error {
	return errors.New(ErrGetTokenCode, errors.Alert, []string{"Error occurred while getting token from the Browser Cookie"}, []string{err.Error()}, []string{}, []string{})
}

func ErrTokenDecode(err error) error {
	return errors.New(ErrTokenDecodeCode, errors.Alert, []string{"Error occurred while Decoding Token Data"}, []string{err.Error()}, []string{}, []string{})
}

func ErrTokenClientCheck(err error) error {
	return errors.New(ErrTokenClientCheckCode, errors.Alert, []string{"Error occurred while performing token check HTTP request"}, []string{err.Error()}, []string{}, []string{})
}

func ErrTokenPrase(err error) error {
	return errors.New(ErrTokenPraseCode, errors.Alert, []string{"Error occurred while Prasing and validating the token"}, []string{err.Error()}, []string{}, []string{})
}

func ErrJWKsKeys(err error) error {
	return errors.New(ErrJWKsKeysCode, errors.Alert, []string{"Unable to fetch JWKs keys from the remote provider"}, []string{err.Error()}, []string{}, []string{})
}

func ErrInvalidCapability(capability string, provider string) error {
	return errors.New(ErrInvalidCapabilityCode, errors.Alert, []string{"Capability is not supported by your Provider", capability}, []string{"You don't have access to the capability", "Provider: " + provider, "Capability: " + capability}, []string{"Not logged in to the valid remote Provider"}, []string{"Connect to the valid remote Provider", "Ask the Provider Admin for access"})
}

func ErrFetchData(err error) error {
	return errors.New(ErrFetchDataCode, errors.Alert, []string{"unable to fetch result data"}, []string{err.Error()}, []string{}, []string{})
}

func ErrSessionCopy(err error) error {
	return errors.New(ErrSessionCopyCode, errors.Alert, []string{"Error: session copy error"}, []string{err.Error()}, []string{}, []string{})
}

func ErrGettingSeededComponents(err error, content string) error {
	return errors.New(ErrGettingSeededComponentsCode, errors.Alert, []string{"Error while getting ", content, " from sample content"}, []string{err.Error()}, []string{"Sample content does not exist.\nContent file format not supported.\nUser doesn't have permission to read sample content.\nContent file corrupt."}, []string{"Try restarting Meshery.\nTry fetching content again."})
}

func ErrSavingSeededComponents(err error, content string) error {
	return errors.New(ErrSavingSeededComponentsCode, errors.Alert, []string{"Error while saving sample ", content}, []string{err.Error()}, []string{"User doesn't have permission to save content.\nDatabase unreachable.\nDatabase locked or corrupt.\nContent unsupported."}, []string{"Retry fetching content\nRetry signing in\nLogin with correct user account\nRetry after deleting '~/.meshery/config'."})
}

func ErrDownloadingSeededComponents(err error, content string) error {
	return errors.New(ErrDownloadingSeededComponentsCode, errors.Alert, []string{"Could not download seed content for" + content}, []string{err.Error()}, []string{"The content is not present at the specified url endpoint", "HTTP requests failed"}, []string{"Make sure the content is available at the endpoints", "Make sure that Github is reachable and the http requests are not failing"})
}

func ErrShareDesign(err error) error {
	return errors.New(ErrShareDesignCode, errors.Alert, []string{"cannot make design public"}, []string{err.Error()}, []string{"email address provided might not be valid", "insufficient permission"}, []string{"Ensure that you are the owner of the design you are sharing", "Try again later", "Try using an alternate email address"})
}

func ErrShareFilter(err error) error {
	return errors.New(ErrShareFilterCode, errors.Alert, []string{"Cannot make filter public"}, []string{err.Error()}, []string{"Email address provided might not be valid", "Verify that you have sufficient permission to share the filter. You should be the owner of the filter"}, []string{"Verify the spelling of the email address. Try using an alternate email address.", "Ensure that you are the owner of the filter you are sharing or have sharing permission assigned.", ""})
}

// ErrUnreachableRemoteProvider keeps the status and Retry-After err carries,
// such as a failed token refresh's 429, so the handler can answer with them.
func ErrUnreachableRemoteProvider(err error) error {
	return httputil.PreserveProviderResponseMetadata(errors.New(ErrUnreachableRemoteProviderCode, errors.Alert, []string{"Could not reach remote provider"}, []string{"", err.Error()}, []string{"Remote provider server may be down or not accepting requests."}, []string{"Make sure remote provider server is healthy and accepting requests."}), err)
}

// ErrUnregisteredEnforcedProvider is the boot refusal for a PROVIDER that names
// no registered provider. Falling back to the provider chooser would offer the
// unauthenticated Local Provider, which PROVIDER exists to rule out.
func ErrUnregisteredEnforcedProvider(provider string) error {
	e := errors.New(ErrUnregisteredEnforcedProviderCode, errors.Fatal,
		[]string{"Configured PROVIDER names no registered provider"},
		[]string{"Meshery Server refuses to start rather than fall back to the provider chooser, which would include the unauthenticated Local Provider"},
		[]string{"The value names no listed remote provider, or names a provider whose capabilities did not load at startup"},
		[]string{"Remote providers are registered only from PROVIDER_BASE_URLS: list the provider's URL there and set PROVIDER to that URL, which resolves without contacting the provider, or unset PROVIDER to use the provider chooser. A name the provider publishes, such as Meshery, resolves only if its capabilities load at startup, from the provider's capabilities probe or from PROVIDER_CAPABILITIES_FILEPATH when that is set."})
	e.LongDescription = append(e.LongDescription, fmt.Sprintf("PROVIDER is %q", provider))
	return e
}

// ErrAmbiguousEnforcedProvider is the boot refusal for a PROVIDER naming a
// providerName that more than one listed remote publishes. The name identifies
// none of them, so pinning one would send every login to a host the operator
// did not choose.
func ErrAmbiguousEnforcedProvider(provider string, urls []string) error {
	e := errors.New(ErrAmbiguousEnforcedProviderCode, errors.Fatal,
		[]string{"Configured PROVIDER names more than one registered provider"},
		[]string{"Meshery Server refuses to start rather than pin one of the remote providers that publish the configured name"},
		[]string{"With PROVIDER_CAPABILITIES_FILEPATH set, every remote provider listed in PROVIDER_BASE_URLS loads that one file and publishes its providerName; without it, more than one listed remote provider publishes the same providerName"},
		[]string{"Set PROVIDER to the base URL of the one remote provider to pin, or list only that URL in PROVIDER_BASE_URLS"})
	e.LongDescription = append(e.LongDescription, fmt.Sprintf("PROVIDER %q is published by each of %s", provider, strings.Join(urls, ", ")))
	return e
}

func ErrPersistEvent(err error) error {
	return errors.New(ErrPersistEventCode, errors.Alert, []string{"Could not persist event"}, []string{err.Error()}, []string{"Database could be down or not reachable", "Meshery Database handler is not accessible to perform operations"}, []string{"Restart Meshery Server or Perform Hard Reset"})
}

func ErrInvalidEventData() error {
	return errors.New(ErrInvalidEventDataCode, errors.Alert, []string{"The event provided is not valid"}, []string{"ActedUpon, Action, Category and Severity are required fields of an event"}, []string{}, []string{"Ensure that ActedUpon, Action, Category and Severity are present in the event"})
}

// Probable cause ids of ErrUnreachableKubeAPI. They are stable once
// published: events name them in metadata.error.matchedCauses and the error
// code reference anchors them. Keep them equal to the ids in the NewV3 call
// below (TestErrUnreachableKubeAPICauses pins them).
const (
	KubeAPICauseUnreachable          = "api-server-unreachable"
	KubeAPICauseCredentialsRejected  = "credentials-rejected"
	KubeAPICauseCertificateUntrusted = "certificate-untrusted"
)

// remRetryKubeConnection answers every cause of ErrUnreachableKubeAPI once the
// cause itself is fixed, so it is declared once and repeated under each cause.
var remRetryKubeConnection = errors.Remediation{
	ID:          "retry-connection",
	Description: "Once the cause is fixed, reconnect the cluster's connection from Connections, or wait for Meshery Server to discover it again.",
}

// ErrUnreachableKubeAPI reports that Meshery Server could not talk to a
// cluster's API server. Its causes carry their own remediations (errors.NewV3),
// and the returned error records which cause err points at, so an event that
// reports it names that cause (see MatchedCauses).
func ErrUnreachableKubeAPI(err error, server string) error {
	// errorutil reads the descriptions as string literals, so the instance
	// text - the API server's address and the client error - is appended
	// after NewV3 returns.
	kubeAPIErr := errors.NewV3(ErrUnreachableKubeAPICode, errors.Alert,
		[]string{"Error communicating with the Kubernetes API server."},
		[]string{"Meshery Server did not get an answer from the cluster's API server."},
		[]errors.Cause{
			{
				ID:          "api-server-unreachable",
				Description: "The Kubernetes API server is not reachable.",
				Remediations: []errors.Remediation{
					{ID: "check-network", Description: "Verify network connectivity and Kubernetes API responsiveness between Meshery Server and your cluster."},
					remRetryKubeConnection,
				},
			},
			{
				ID:          "credentials-rejected",
				Description: "Credentials are invalid.",
				Remediations: []errors.Remediation{
					{ID: "renew-credential", Description: "Ensure client credential is not expired and is properly formed."},
					remRetryKubeConnection,
				},
			},
			{
				ID:          "certificate-untrusted",
				Description: "The cluster's serving certificate is not trusted by Meshery Server.",
				Remediations: []errors.Remediation{
					{ID: "skip-tls-verify", Description: "Remove the cluster credential and enable 'insecure-skip-tls-verify'."},
					remRetryKubeConnection,
				},
			},
		},
	)
	kubeAPIErr.LongDescription = append(kubeAPIErr.LongDescription, fmt.Sprintf("API server: %s", server))
	if err != nil {
		kubeAPIErr.LongDescription = append(kubeAPIErr.LongDescription, err.Error())
	}
	return withMatchedCause(kubeAPIErr, classifyKubeAPIError(err))
}

func ErrFlushMeshSyncData(err error, contextName, server string) error {
	return errors.New(ErrFlushMeshSyncDataCode, errors.Alert, []string{fmt.Sprintf("Unable to flush MeshSync data for context %s at %s", contextName, server)}, []string{err.Error()}, []string{"Meshery Database handler is not accessible to perform operations"}, []string{"Restart Meshery Server or Perform Hard Reset"})
}

func ErrEmptyMeshSyncHandler() error {
	return errors.New(ErrEmptyMeshSyncHandlerCode, errors.Alert, []string{"MeshSync data flush skipped: database handler is not usable"}, []string{"The MeshSync database handler is nil, or its underlying database connection is not initialized"}, []string{"Meshery Database handler is not accessible to perform operations", "Meshery Database is crashed or not reachable"}, []string{"Restart Meshery Server", "Verify that Meshery Server can reach the database"})
}

func ErrUpdateConnectionStatus(err error, statusCode int) error {
	return errors.New(ErrUpdateConnectionStatusCode, errors.Alert, []string{"Unable to update connection status"}, []string{err.Error()}, []string{"Connection was already deleted", "User might not have necessary privileges"}, []string{"Try refreshing, you might be seeing stale data on the dashboard", "Check if the user has necessary privileges"})
}

func ErrResultNotFound(err error) error {
	return httputil.WithProviderStatus(
		errors.New(ErrResultNotFoundCode, errors.Alert, []string{err.Error()}, []string{"The record in the database does not exist."}, []string{"The record might have been deleted."}, []string{""}),
		http.StatusNotFound,
	)
}

func ErrPersistCredential(err error) error {
	return errors.New(ErrPersistCredentialCode, errors.Alert, []string{"unable to persist credential details"}, []string{err.Error()}, []string{"The credential object is not valid"}, []string{"Ensure all the required fields are provided"})
}

func ErrPersistConnection(err error) error {
	return errors.New(ErrPersistConnectionCode, errors.Alert, []string{"unable to persist connection details"}, []string{err.Error()}, []string{"The connection object is not valid"}, []string{"Ensure all the required fields are provided"})
}
func ErrSaveConnection(err error) error {
	return errors.New(ErrSaveConnectionCode, errors.Alert, []string{"Unable to save Meshery connection"}, []string{err.Error()}, []string{}, []string{})
}
func ErrGrafanaScan(err error) error {
	return errors.New(ErrGrafanaScanCode, errors.Alert, []string{"Unable to connect to grafana"}, []string{err.Error()}, []string{"Grafana endpoint might not be reachable from Meshery", "Grafana endpoint is incorrect"}, []string{"Check if your Grafana Endpoint is correct", "Connect to Grafana from the settings page in the UI"})
}

func ErrPrometheusScan(err error) error {
	return errors.New(ErrPrometheusScanCode, errors.Alert, []string{"Unable to connect to prometheus"}, []string{err.Error()}, []string{"Prometheus endpoint might not be reachable from Meshery", "Prometheus endpoint is incorrect"}, []string{"Check if your Prometheus endpoint are correct", "Connect to Prometheus from the settings page in the UI"})
}

func ErrInitLogger(err error) error {
	return errors.New(ErrInitLoggerCode, errors.Alert, []string{"Unable to initialize logger"}, []string{err.Error()}, []string{"LOG_LEVEL is set to an unsupported value", "Logger configuration options are malformed"}, []string{"Set LOG_LEVEL to a supported value", "Check your logger configuration settings"})
}

func ErrDBCreate(err error) error {
	return errors.New(ErrDBCreateCode, errors.Alert, []string{"Unable to create record"}, []string{err.Error()}, []string{"Record already exist", "Database connection is not reachable"}, []string{"Delete the record or try updating the record instead of recreating", "Rest the database connection"})
}
func ErrInitializeDBHandler(err error) error {
	return errors.New(ErrInitializeDBHandlerCode, errors.Alert,
		[]string{"Unable to initialize database handler"},
		[]string{err.Error()},
		[]string{"Possible causes include incorrect database file path, invalid database engine configuration, or insufficient permissions."},
		[]string{"Verify the database file path and ensure it is correct. Check the database engine configuration and ensure the application has the necessary permissions to access the database file."})
}

func ErrDoRequest(err error, method, endpoint string) error {
	cause := ""
	if err != nil {
		cause = err.Error()
	}
	return errors.New(ErrDoRequestCode, errors.Alert, []string{fmt.Sprintf("unable to make %s request to %s", method, endpoint)}, []string{cause}, []string{"Requested resource is not reachable.", "Unable to instantiate TCP connection"}, []string{"Ensure correct URL is specified", "Ensure network connectivity to the resource from your network"})
}

func ErrMarshalYAML(err error, obj string) error {
	return errors.New(ErrMarshalYAMLCode, errors.Alert, []string{"Unable to marshal yaml", fmt.Sprintf("object: %s", obj)}, []string{err.Error()}, []string{"Object has invalid yaml format"}, []string{"Make sure to input a valid yaml object"})
}
func ErrDeleteK8sResource(err error, name, namespace string) error {
	return errors.New(ErrDeleteK8sResourceCode, errors.Alert,
		[]string{fmt.Sprintf("Failed to delete resource with name \"%s\" in namespace \"%s\"", name, namespace)},
		[]string{err.Error()},
		[]string{"Possible causes include invalid resource name or namespace, insufficient permissions, or network issues."},
		[]string{"Verify the resource name and namespace are correct. Ensure you have the necessary permissions to delete the resource. Check network connectivity to the Kubernetes cluster."})
}
func ErrCreateK8sResource(err error, name, namespace string) error {
	return errors.New(ErrCreateK8sResourceCode, errors.Alert,
		[]string{fmt.Sprintf("Failed to create resource with name \"%s\" in namespace \"%s\"", name, namespace)},
		[]string{err.Error()},
		[]string{"Possible causes include invalid resource name or namespace, insufficient permissions, or network issues."},
		[]string{"Verify the resource name and namespace are correct. Ensure you have the necessary permissions to create the resource. Check network connectivity to the Kubernetes cluster."})
}
func ErrGetResource(err error, name, namespace string) error {
	return errors.New(ErrGetResourceCode, errors.Alert,
		[]string{fmt.Sprintf("Failed to get pre-existing resource with name \"%s\" in namespace \"%s\"", name, namespace)},
		[]string{err.Error()},
		[]string{"Possible causes include invalid resource name or namespace, insufficient permissions, or resource not found."},
		[]string{"Verify the resource name and namespace are correct. Ensure you have the necessary permissions to access the resource."})
}
func ErrDeleteResource(err error, name, namespace string) error {
	return errors.New(ErrDeleteResourceCode, errors.Alert,
		[]string{fmt.Sprintf("Failed to delete resource with name \"%s\" in namespace \"%s\"", name, namespace)},
		[]string{err.Error()},
		[]string{"Possible causes include invalid resource name or namespace, insufficient permissions, or network issues."},
		[]string{"Verify the resource name and namespace are correct. Ensure you have the necessary permissions to delete the resource. Check network connectivity to the Kubernetes cluster."})
}
func ErrRecreateResource(err error, name, namespace string) error {
	return errors.New(ErrRecreateResourceCode, errors.Alert,
		[]string{fmt.Sprintf("Failed to recreate resource with name \"%s\" in namespace \"%s\"", name, namespace)},
		[]string{err.Error()},
		[]string{"Possible causes include invalid resource configuration, insufficient permissions, or network issues."},
		[]string{"Verify the resource configuration and ensure it is correct. Ensure you have the necessary permissions to recreate the resource. Check network connectivity to the Kubernetes cluster."})
}
func ErrUpdateResource(name, namespace string) error {
	return errors.New(ErrUpdateResourceCode, errors.Alert,
		[]string{fmt.Sprintf("Failed to update the resource with name \"%s\" in namespace \"%s\"", name, namespace)},
		[]string{},
		[]string{"Possible causes include invalid resource configuration, insufficient permissions, or network issues."},
		[]string{"Verify the resource configuration and ensure it is correct. Ensure you have the necessary permissions to update the resource. Check network connectivity to the Kubernetes cluster."})
}

func ErrSeedingComponents(err error) error {
	return errors.New(
		ErrSeedingComponentsCode,
		errors.Alert,
		[]string{"Failed to register the given models into meshery's registry"},
		[]string{err.Error()},
		[]string{"Given models may not be in accordance with Meshery's schema", "Internal(OS level) error while reading files"},
		[]string{"Make sure the models being seeded are valid in accordance with Meshery's schema", "If it is an internal error, please try again after some time"},
	)
}

func ErrSeedingConnections(err error) error {
	return errors.New(
		ErrSeedingConnectionsCode,
		errors.Alert,
		[]string{"Failed to seed Meshery's system-owned connections"},
		[]string{err.Error()},
		[]string{"The registry could not be read for registered connection definitions", "Meshery's database is unreachable or its connections table could not be queried"},
		[]string{"Confirm Meshery's database is reachable and that model registration completed; the connections are seeded again on the next restart"},
	)
}

func ErrSeedingConnectionKind(err error, kind string) error {
	return errors.New(
		ErrSeedingConnectionKindCode,
		errors.Alert,
		[]string{fmt.Sprintf("Failed to seed the system-owned \"%s\" connection", kind)},
		[]string{err.Error()},
		[]string{fmt.Sprintf("The %s connection could not be written to Meshery's database", kind), "The connection definition for this kind may disagree with the connections table schema"},
		[]string{fmt.Sprintf("Confirm the %s connection definition is valid; other connection kinds are unaffected and this one is seeded again on the next restart", kind)},
	)
}

func ErrNoSystemEventSink() error {
	return errors.New(
		ErrNoSystemEventSinkCode,
		errors.Alert,
		[]string{"No sink is configured for Meshery's system events"},
		[]string{"HandlerConfig.SystemEventPersister is nil, so events raised outside a user request - registry seeding summaries and registration failures - cannot be persisted"},
		[]string{"Meshery Server was built with a HandlerConfig that does not wire SystemEventPersister"},
		[]string{"Set HandlerConfig.SystemEventPersister when constructing the handler configuration; on a released build this indicates a defect, so please report it at https://github.com/meshery/meshery/issues/new/choose"},
	)
}

// ErrSeedingStagePanic reports a fault that RunSeedStage recovered from. The
// short description, probable cause and remediation are deliberately literal
// rather than composed with the stage name: errorutil can only lift static
// strings into docs/data/errorref, so an interpolated one publishes as an empty
// entry (see ErrImportFailure). The stage and stack trace carry in the details.
func ErrSeedingStagePanic(stage string, cause interface{}, stack []byte) error {
	return errors.New(
		ErrSeedingStagePanicCode,
		errors.Alert,
		[]string{"Meshery Server recovered from a fault while seeding its registry"},
		[]string{fmt.Sprintf("faulting stage: %s", stage), fmt.Sprintf("%v\n%s", cause, stack)},
		[]string{"An unexpected condition was hit while seeding, either at startup or while reseeding after a database reset"},
		[]string{"Meshery Server is still serving, but whatever the faulting stage contributes may be missing or incomplete. Report the stack trace above at https://github.com/meshery/meshery/issues/new/choose, then seed again - restart Meshery Server, or re-run the reset that triggered the seeding"},
	)
}

// ErrKeysRegisterColumnMissing reports that the keys file's header row no
// longer carries the column that selects which keys register with the Local
// Provider, so SeedKeys can select no row at all. The short description stays
// literal: errorutil can only lift static strings into docs/data/errorref, so
// the absent column name carries in the details.
func ErrKeysRegisterColumnMissing(column string) error {
	return errors.New(
		ErrKeysRegisterColumnMissingCode,
		errors.Alert,
		[]string{"Meshery Server could not determine which keys to register with the Local Provider"},
		[]string{fmt.Sprintf("register column %q is missing from the keys file header", column)},
		[]string{"The header row of the keys file was renamed or dropped, so no row could be selected for registration and nothing is seeded from this file; on a fresh or reset database the Key table stays empty, while previously seeded keys are left untouched"},
		[]string{"Restore the missing header in server/permissions/keys.csv (or the file KEYS_PATH points at) and restart Meshery Server so keys seed again"},
	)
}

func ErrImportFailure(hostname string, failedMsg string) error {
	return errors.New(
		ErrImportFailureCode,
		errors.Alert,
		[]string{fmt.Sprintf("Errors while registering entities for registrant: %s", hostname)},
		[]string{failedMsg},
		[]string{"Entity definition might not be in accordance with schema", "Entity version might not be supported by Meshery"},
		[]string{"See the registration logs (found at $HOME/.meshery/logs/registry/registry-logs.log) to find out which Entity failed to be imported with more specific error information."},
	)
}

func ErrMarshallingDesignIntoYAML(err error) error {
	return errors.New(ErrMarshallingDesignIntoYAMLCode, errors.Alert, []string{"Failed to marshal design into YAML"}, []string{err.Error()}, []string{"unable to marshal design into YAML", "design may be corrupted"}, []string{"check if the design is valid and not corrupted"})
}

func ErrMeshsyncDataHandler(err error) error {
	return errors.New(ErrMeshsyncDataHandlerCode, errors.Alert, []string{"Error in meshsync data handler"}, []string{err.Error()}, []string{"not deployed operator", "issue with connection to broker"}, []string{"check that operator is deployed", "check that server can establish connection to broker"})
}

// ErrReconcileServerID wraps a failure to back-fill an already-persisted
// kubernetes connection's kubernetesServerId with the server ID freshly resolved
// from the reachable cluster. It is best-effort and non-fatal: the reconcile
// retries on the next discovery cycle, so it is surfaced at None severity.
func ErrReconcileServerID(err error) error {
	return errors.New(ErrReconcileServerIDCode, errors.None, []string{"Failed to reconcile the persisted Kubernetes server ID for the connection"}, []string{err.Error()}, []string{"The connection's persisted kubernetesServerId could not be read from or written to the connection store while syncing it with the live cluster's server ID."}, []string{"Verify the connection still exists and Meshery can reach the provider's connection store. The reconcile is retried automatically on the next discovery cycle."})
}

// ErrWorkspaceMissingInput is used by both the list-workspaces handler
// (which requires only orgId from the query string) and the
// get-workspace-by-id handler (which reads workspaceId from the URL path
// and orgId from the query string). The message is kept generic so the
// same constructor fits both call sites; callers may log the specific
// missing field alongside this error for clarity.
func ErrWorkspaceMissingInput() error {
	return errors.New(
		ErrWorkspaceMissingInputCode,
		errors.Alert,
		[]string{"Invalid input for workspace operation"},
		[]string{"a required workspace input was not provided (orgId is required; workspaceId is required for single-workspace operations)"},
		[]string{"Required workspace input values were not provided for this operation."},
		[]string{"Ensure orgId is provided as a query parameter (and workspaceId is provided in the URL path for single-workspace operations)."},
	)
}

func ErrMeshsyncEvent(err error) error {
	return errors.New(ErrMeshsyncEventCode, errors.Alert, []string{"Error processing MeshSync event"}, []string{err.Error()}, []string{"MeshSync encountered an error while processing a broker event"}, []string{"Check MeshSync logs for details. Ensure the Kubernetes cluster is reachable and MeshSync is running correctly."})
}

func ErrMeshsyncStoreUpdates(err error) error {
	return errors.New(ErrMeshsyncStoreUpdatesCode, errors.Alert, []string{"Error processing MeshSync store update"}, []string{err.Error()}, []string{"MeshSync encountered an error while processing a store update event"}, []string{"Check MeshSync store logs. Verify that the database connection is active and the store is not corrupted."})
}

// ErrSystemSettings wraps failures reading or writing Meshery Server's
// server-wide system settings store.
func ErrSystemSettings(err error) error {
	return errors.New(ErrSystemSettingsCode, errors.Alert, []string{"Error accessing server-wide system settings"}, []string{err.Error()}, []string{"The system_settings store could not be read or written, or the stored value is not valid JSON."}, []string{"Verify Meshery Server's database is reachable and writable, then retry the operation."})
}

// ErrAnonymousUserIDMissing reports that the remote provider's anonymous user
// flow response carried no `userId`. The response is the schemas
// v1beta2 user.AnonymousFlowResponse construct; a missing id means the
// provider is on an incompatible contract, and proceeding would key the
// session's capabilities on the nil UUID instead of a real user.
func ErrAnonymousUserIDMissing() error {
	return errors.New(
		ErrAnonymousUserIDMissingCode,
		errors.Alert,
		[]string{"Anonymous user session could not be established"},
		[]string{"The remote provider's anonymous user flow response contained no userId."},
		[]string{"The remote provider does not implement the schemas v1beta2 AnonymousFlowResponse contract, or it returned an empty user id."},
		[]string{"Confirm the configured remote provider is reachable and up to date, then retry signing in."},
	)
}

// ErrApplyControllersConfig wraps failures propagating a resolved
// controllers configuration (Meshery Operator / MeshSync / Broker) to a
// managed cluster.
func ErrApplyControllersConfig(err error) error {
	return errors.New(ErrApplyControllersConfigCode, errors.Alert, []string{"Error applying controllers configuration to the cluster"}, []string{err.Error()}, []string{"The MeshSync or Broker custom resource could not be patched, or the MeshSync deployment overlay could not be applied.", "The Meshery Operator may not be deployed on the target cluster yet."}, []string{"Confirm the cluster is reachable and the Meshery Operator is deployed (operator deployment mode).", "Retry the change; configuration is re-applied whenever the connection reconnects."})
}

// ErrReconcileOperatorChartVersion wraps failures redeploying Meshery Operator
// at the Helm chart version a connection's resolved controllers configuration
// asks for (`operator.version`).
func ErrReconcileOperatorChartVersion(err error) error {
	return errors.New(ErrReconcileOperatorChartVersionCode, errors.Alert, []string{"Error deploying Meshery Operator at the configured chart version"}, []string{err.Error()}, []string{"The requested Meshery Operator Helm chart version does not exist in the chart repository, or the cluster rejected the Helm release."}, []string{"Confirm the chart version exists in the Meshery Operator Helm repository, or clear operator.version to track the Meshery Server release.", "Confirm the cluster is reachable and the Meshery namespace is writable."})
}

// ErrNoOperatorChartPublished reports that the Helm repository was read but
// advertises no version of the Meshery Operator chart that Meshery may choose
// on the user's behalf, so there is no version to deploy. Release candidates do
// not count: Meshery never selects a prerelease chart by itself, though an
// explicit operator.version naming one is honored.
func ErrNoOperatorChartPublished(chart, repo string) error {
	return errors.New(ErrNoOperatorChartPublishedCode, errors.Alert, []string{"No Meshery Operator Helm chart is published"}, []string{"The chart repository " + repo + " advertises no released (non-prerelease) version of the " + chart + " chart."}, []string{"The chart repository index was served from an unexpected location, its published charts were removed, or it currently carries only prerelease charts, which Meshery never selects on its own."}, []string{"Confirm " + repo + "/index.yaml lists a released version of the " + chart + " chart, then reconnect the Kubernetes connection.", "To deploy a prerelease chart deliberately, set operator.version on the Kubernetes connection to that exact version."})
}

// ErrOperatorChartNotPinned reports that an explicitly configured
// `operator.version` is not a specific chart release. Moving tags such as
// stable-latest name whatever was published most recently, so a cluster
// deployed from one cannot be reproduced or reasoned about; Meshery deploys
// only versions it can name.
func ErrOperatorChartNotPinned(requested, newest string) error {
	// Probable cause and remediation are static literals so errorutil can export
	// them into the published error reference; the version-specific detail lives
	// in the cause, which is runtime-only.
	return errors.New(ErrOperatorChartNotPinnedCode, errors.Alert, []string{"Meshery Operator chart version is not a released version"}, []string{"operator.version is set to " + requested + ", which is not a released chart version. The newest released chart version is " + newest + "."}, []string{"A moving tag (for example stable-latest or edge-latest) or a non-version string was configured as the operator chart version."}, []string{"Set operator.version to a released chart version, or clear it to track this Meshery Server release. This error's cause names the newest released version."})
}

// ErrOperatorChartNotPublished reports that an explicitly configured
// `operator.version` names a chart version the repository does not publish.
// This is never substituted silently: deploying a different version than the
// one asked for would hide the mistake.
func ErrOperatorChartNotPublished(requested, newest string) error {
	// Static probable cause and remediation, as above: the concrete versions are
	// carried by the cause so the exported reference is not blank.
	return errors.New(ErrOperatorChartNotPublishedCode, errors.Alert, []string{"Meshery Operator chart version is not published"}, []string{"operator.version is set to " + requested + ", which the Meshery chart repository does not publish. The newest published version is " + newest + "."}, []string{"The configured chart version was mistyped, or it was never published to the Meshery Helm chart repository."}, []string{"Set operator.version to a published chart version, or clear it to track this Meshery Server release. This error's cause names the newest published version."})
}

// ErrNoMesheryReleasesFound reports that the GitHub releases listing for
// Meshery was fetched successfully but was empty, so there is no latest version
// to compare against.
func ErrNoMesheryReleasesFound() error {
	return errors.New(ErrNoMesheryReleasesFoundCode, errors.Alert, []string{"No Meshery releases were found"}, []string{"The GitHub releases listing for meshery/meshery returned no tags."}, []string{"GitHub returned an empty or filtered release listing, possibly because the request was rate-limited."}, []string{"Retry later. This only affects the reported latest-version comparison; Meshery continues to run."})
}

// ErrInvalidExtensionProxyPath is returned when a requested extension proxy path
// does not match the expected '/api/extensions' prefix or contains malformed boundary characters.
func ErrInvalidExtensionProxyPath(path string) error {
	return errors.New(
		ErrInvalidExtensionProxyPathCode,
		errors.Alert,
		[]string{"Invalid extension proxy path"},
		[]string{fmt.Sprintf("The requested path '%s' is not a valid extension proxy path", path)},
		[]string{
			"The path does not start with '/api/extensions' or has an invalid delimiter",
			"The URL format might be malformed or manipulated",
		},
		[]string{
			"Ensure the request path starts with '/api/extensions' followed by a valid subpath (e.g. '/api/extensions/users')",
			"Check client routing and extension configuration",
		},
	)
}

// ErrOperatorChartSubstituted reports that the Meshery Operator chart
// version derived from this Meshery Server's release was replaced by one the
// chart repository publishes and that can actually run. It is a warning, not a
// failure: the operator was deployed. It exists so the substitution is visible
// in the events feed and the logs rather than being inferred from a version
// number that does not match the server's.
func ErrOperatorChartSubstituted(reason string) error {
	return errors.New(ErrOperatorChartSubstitutedCode, errors.Alert, []string{"Meshery Operator was deployed at a different chart version than this server's release"}, []string{reason}, []string{"The chart version matching this Meshery Server release is either not published yet or is too old to deploy successfully."}, []string{"No action is required. To choose the chart version yourself, set operator.version on the Kubernetes connection."})
}

// ErrOperatorHandlerNotAttached reports that no Meshery Operator controller
// handler is attached to a Kubernetes context, so operator-level actions
// (deploy, undeploy, chart-version reconcile) have nothing to act through.
func ErrOperatorHandlerNotAttached(contextID string) error {
	return errors.New(ErrOperatorHandlerNotAttachedCode, errors.Alert, []string{"No Meshery Operator controller handler is attached"}, []string{"Controller handlers are attached when a Kubernetes connection connects; for context " + contextID + " attaching them failed or has not happened yet."}, []string{"The connection's kubeconfig could not be generated, or the Kubernetes client could not be created."}, []string{"Reconnect the Kubernetes connection and retry; the configuration is re-applied on connect."})
}

func ErrMigrateEventCorrelationIndex(err error) error {
	return errors.New(
		ErrMigrateEventCorrelationIndexCode,
		errors.Alert,
		[]string{"Meshery Server could not create the index that keeps one open event per condition"},
		[]string{err.Error()},
		[]string{"The events table has more than one open event (no resolved_at) with the same owner and correlation_key, which an earlier Meshery Server could have recorded", "The database is read-only, locked by another process or not reachable"},
		[]string{"Resolve or delete the duplicate open events for that owner and correlation_key, then restart Meshery Server", "Make sure Meshery Server can write to its database, or perform a hard reset"},
	)
}

func ErrMigrateEventIndexes(err error) error {
	return errors.New(
		ErrMigrateEventIndexesCode,
		errors.Alert,
		[]string{"Meshery Server could not create the indexes the Notification Center queries use"},
		[]string{err.Error()},
		[]string{"The database is read-only, locked by another process or not reachable"},
		[]string{"Make sure Meshery Server can write to its database, then restart Meshery Server"},
	)
}

func ErrMigrateConnectionType(err error) error {
	return errors.New(
		ErrMigrateConnectionTypeCode,
		errors.Alert,
		[]string{"Meshery Server could not carry saved connection types into the type column"},
		[]string{err.Error()},
		[]string{"The database is read-only, locked by another process or not reachable"},
		[]string{"Make sure Meshery Server can write to its database, then restart Meshery Server"},
	)
}

func ErrMigrateMeshSyncIndexes(err error) error {
	return errors.New(
		ErrMigrateMeshSyncIndexesCode,
		errors.Alert,
		[]string{"Meshery Server could not create the composite indexes the MeshSync and GraphQL queries use"},
		[]string{err.Error()},
		[]string{"The database is read-only, locked by another process or not reachable"},
		[]string{"Make sure Meshery Server can write to its database, then restart Meshery Server"},
	)
}

func ErrResultsProfileIndex(err error) error {
	return errors.New(
		ErrResultsProfileIndexCode,
		errors.Alert,
		[]string{"Meshery Server could not index saved performance results by profile"},
		[]string{err.Error()},
		[]string{"The database is read-only, locked by another process or not reachable"},
		[]string{"Make sure Meshery Server can write to its database, then restart Meshery Server"},
	)
}

func ErrWorkspaceDesignMappingIndex(err error) error {
	return errors.New(
		ErrWorkspaceDesignMappingIndexCode,
		errors.Alert,
		[]string{"Meshery Server could not index workspace design mappings"},
		[]string{err.Error()},
		[]string{"The database is read-only, locked by another process or not reachable"},
		[]string{"Make sure Meshery Server can write to its database, then restart Meshery Server"},
	)
}

func ErrWorkspaceEnvironmentMappingIndex(err error) error {
	return errors.New(
		ErrWorkspaceEnvironmentMappingIndexCode,
		errors.Alert,
		[]string{"Meshery Server could not index workspace environment mappings"},
		[]string{err.Error()},
		[]string{"The database is read-only, locked by another process or not reachable"},
		[]string{"Make sure Meshery Server can write to its database, then restart Meshery Server"},
	)
}

func ErrAttachEventError(err error) error {
	return errors.New(
		ErrAttachEventErrorCode,
		errors.Alert,
		[]string{"An event's metadata.error was kept in its legacy form"},
		[]string{err.Error()},
		[]string{"The error the event reports carries no MeshKit error code", "The MeshKit error's causes or matched causes break the schemas EventError contract"},
		[]string{"Report the error the event reports as a MeshKit error with a code", "Fix the probable causes of the MeshKit error, or the matched cause ids its producer names, so they satisfy the EventError contract"},
	)
}

// ErrHandlerPanic is returned to the client when an HTTP handler panics and the
// recovery middleware contains it. The text is fixed on purpose: the panic value
// can carry anything the handler was holding, so it and the stack stay in the
// server log and never reach the response.
func ErrHandlerPanic() error {
	return errors.New(
		ErrHandlerPanicCode,
		errors.Alert,
		[]string{"Meshery Server hit an unexpected internal error while handling the request"},
		[]string{"The handler for this request panicked. The panic value and stack are recorded in the server log, not in this response"},
		[]string{"A defect in Meshery Server caused the handler for this request to panic"},
		[]string{"Retry the request", "If it keeps failing, report it at https://github.com/meshery/meshery/issues/new/choose together with the request that triggered it; the server log holds the full stack"},
	)
}

// ErrInvalidDesignVersion reports a design file whose version is not semantic
// versioning, so the save cannot assign or bump it.
func ErrInvalidDesignVersion(version string, err error) error {
	return errors.New(
		ErrInvalidDesignVersionCode,
		errors.Alert,
		[]string{"Invalid design version"},
		[]string{fmt.Sprintf("The design version %q is not a valid semantic version: %v", version, err)},
		[]string{"The design file's version is not semver, so a next version cannot be computed from it", "Older tooling wrote arbitrary version strings into design files", "The patch number is already the highest possible"},
		[]string{"Set the design file's version to a semver string such as 0.0.1 and save again", "If the patch number is the highest possible, set a higher minor or major version"},
	)
}

// ErrDesignChanged reports a save that expected the design as it was at an
// earlier time. The stored design is left untouched.
func ErrDesignChanged(id core.Uuid) error {
	return errors.New(
		ErrDesignChangedCode,
		errors.Alert,
		[]string{"The design has changed since you opened it, so your save was not applied"},
		[]string{fmt.Sprintf("The stored design %s was saved or deleted after the copy this save started from", id)},
		[]string{"The design was saved from another tab, by another client or by another person", "The design was deleted"},
		[]string{"Copy your edit, reload the design, then make the change again and save"},
	)
}

// ErrPublishedVisibility reports an attempt to save a design with the
// Published visibility through a user save path on the local provider.
// Published is reserved for catalog designs seeded by the server.
func ErrPublishedVisibility() error {
	return errors.New(
		ErrPublishedVisibilityCode,
		errors.Alert,
		[]string{"The published visibility is reserved for catalog designs"},
		[]string{"Local provider user saves can only use the private or public visibility"},
		[]string{"The request set visibility to published (or a case or whitespace variant) on a design saved through the local provider"},
		[]string{"Save the design as private or public instead of published"},
	)
}

// ErrNilPattern reports a pattern save that was called without a pattern.
func ErrNilPattern() error {
	return errors.New(
		ErrNilPatternCode,
		errors.Alert,
		[]string{"The pattern passed to the save is nil"},
		[]string{"A pattern save requires a pattern"},
		[]string{"The save was called with a nil pattern"},
		[]string{"Pass a pattern to the save"},
	)
}

// ErrConnectionKindConflict reports a save under the ID of a stored connection
// of another kind. An ID names one connection of one kind, and saving it as
// another kind would apply that kind's rules to the stored row, so the save is
// refused and the stored row is left untouched.
func ErrConnectionKindConflict(id core.Uuid, storedKind, incomingKind string) error {
	return errors.New(
		ErrConnectionKindConflictCode,
		errors.Alert,
		[]string{"A connection cannot be saved under the ID of a connection of another kind"},
		[]string{fmt.Sprintf("Connection %s is a %q connection and cannot be saved as a %q connection", id, storedKind, incomingKind)},
		[]string{"The connection ID is already used by a connection of another kind"},
		[]string{"Register the connection under a new ID, or delete the existing connection first"},
	)
}

// ErrUnsafeKubeCredential reports a Kubernetes credential that would make
// Meshery Server run a command or read a file on its own host to build a client
// (an exec plugin, an auth-provider, or a certificate, key or token file path).
// fields holds only field names, never their values, so the message cannot echo
// a path or a command.
func ErrUnsafeKubeCredential(fields []string) error {
	return errors.New(
		ErrUnsafeKubeCredentialCode,
		errors.Alert,
		[]string{"The Kubernetes credential is not allowed to run commands or read files on the Meshery Server host"},
		[]string{fmt.Sprintf("The credential sets: %s", strings.Join(fields, ", "))},
		[]string{"exec plugins, auth-providers and certificate, key or token file paths are executed or read on the machine running Meshery Server, so only the server's own kubeconfig may use them"},
		[]string{"Replace the credential with embedded data (client-certificate-data, client-key-data, certificate-authority-data, token) and save it again"},
	)
}

// ErrResultsDateBound reports a performance results from or to bound that is
// not a YYYY-MM-DD date. The bound is ignored, so the list is not narrowed.
func ErrResultsDateBound(name, value string, err error) error {
	return errors.New(
		ErrResultsDateBoundCode,
		errors.Alert,
		[]string{"Ignoring an invalid performance results date"},
		[]string{fmt.Sprintf("The %s value %q is not a YYYY-MM-DD date: %v", name, value, err)},
		[]string{"The caller sent a date in another format, such as a full timestamp or a locale date"},
		[]string{"Send from and to as dates in YYYY-MM-DD form, for example 2027-01-31"},
	)
}
