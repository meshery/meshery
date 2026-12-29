package utils

import (
	stdErrors "errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/meshery/meshkit/errors"
)

// Please reference the following before contributing an error code:
// https://docs.meshery.io/project/contributing/contributing-error
// https://github.com/meshery/meshkit/blob/master/errors/errors.go
var (
	ErrFailRequestCode                = "mesheryctl-1090"
	ErrInvalidTokenCode               = "mesheryctl-1091"
	ErrFailReqStatusCode              = "mesheryctl-1092"
	ErrAttachAuthTokenCode            = "mesheryctl-1093"
	ErrUnmarshalCode                  = "mesheryctl-1094"
	ErrFileReadCode                   = "mesheryctl-1095"
	ErrCreatingRequestCode            = "mesheryctl-1096"
	ErrMarshalCode                    = "mesheryctl-1097"
	ErrReadResponseBodyCode           = "mesheryctl-1098"
	ErrParsingUrlCode                 = "mesheryctl-1099"
	ErrNotFoundCode                   = "mesheryctl-1100"
	ErrUnauthenticatedCode            = "mesheryctl-1101"
	ErrInvalidFileCode                = "mesheryctl-1102"
	ErrInvalidNameOrIDCode            = "mesheryctl-1103"
	ErrInvalidAPIResponseCode         = "mesheryctl-1104"
	ErrReadConfigFileCode             = "mesheryctl-1105"
	ErrMarshalIndentCode              = "mesheryctl-1106"
	ErrLoadConfigCode                 = "mesheryctl-1107"
	ErrResponseStatusBodyCode         = "mesheryctl-1108"
	ErrResponseStatusCode             = "mesheryctl-1109"
	ErrJSONToYAMLCode                 = "mesheryctl-1110"
	ErrOutFormatFlagCode              = "mesheryctl-1111"
	ErrParseGithubFileCode            = "mesheryctl-1112"
	ErrReadTokenCode                  = "mesheryctl-1113"
	ErrRequestResponseCode            = "mesheryctl-1114"
	ErrBadRequestCode                 = "mesheryctl-1117"
	ErrInvalidArgumentCode            = "mesheryctl-1118"
	ErrGeneratingIconsCode            = "mesheryctl-1119"
	ErrClearLineCode                  = "mesheryctl-1120"
	ErrGeneratesModelCode             = "mesheryctl-1132"
	ErrUpdateComponentsCode           = "mesheryctl-1134"
	ErrMissingCommandsCode            = "mesheryctl-1137"
	ErrKubernetesConnectivityCode     = "mesheryctl-1138"
	ErrKubernetesQueryCode            = "mesheryctl-1139"
	ErrCreateManifestsFolderCode      = "mesheryctl-1141"
	ErrDownloadFileCode               = "mesheryctl-1142"
	ErrNoManifestFilesFoundCode       = "mesheryctl-1143"
	ErrWalkManifestsCode              = "mesheryctl-1144"
	ErrGetChannelVersionCode          = "mesheryctl-1145"
	ErrInvalidModelCode               = "mesheryctl-1150"
	ErrInvalidUUIDCode                = "mesheryctl-1152"
	ErrFetchEnvironmentsCode          = "mesheryctl-1153"
	ErrTableRenderCode                = "mesheryctl-1154"
	ErrFlagsInvalidCode               = "mesheryctl-1155"
	ErrMesheryServerNotRunningCode    = "mesheryctl-1156"
	ErrHandlePaginationCode           = "mesheryctl-1172"
	ErrCreateFileCode                 = "mesheryctl-1123"
	ErrRetrieveHomeDirCode            = "mesheryctl-1124"
	ErrReadFromBodyCode               = "mesheryctl-1125"
	ErrMarkFlagRequireCode            = "mesheryctl-1126"
	ErrGetKubernetesContextsCode      = "mesheryctl-1165"
	ErrSetKubernetesContextCode       = "mesheryctl-1166"
	ErrReadInputCode                  = "mesheryctl-1193"
	ErrUploadFileWithParamsCode       = "mesheryctl-1185"
	ErrCommandContextMissingCode      = "mesheryctl-1201"
	ErrPromptCancelledCode            = "mesheryctl-1202"
	ErrMesheryServerInternalErrorCode = "mesheryctl-1203"
	ErrFailedToConnectAdapterCode     = "mesheryctl-1212"
	ErrAdapterNotReachableCode        = "mesheryctl-1213"
	ErrListMesheryPodsCode            = "mesheryctl-1214"
	ErrNoMesheryPodsCode              = "mesheryctl-1215"
	ErrMissingMesheryPodCode          = "mesheryctl-1216"
	ErrK8sVersionInfoCode             = "mesheryctl-1217"
	ErrK8sInvalidVersionFormatCode    = "mesheryctl-1218"
	ErrDockerComposeFileMissingCode   = "mesheryctl-1223"
	ErrDockerComposeClientCode        = "mesheryctl-1224"
	ErrDockerComposeRemoveCode        = "mesheryctl-1225"
	ErrDockerComposeLogsCode          = "mesheryctl-1226"
	ErrMesheryCheckRunningStatusCode  = "mesheryctl-1227"
	ErrDockerComposeStopCode          = "mesheryctl-1228"
	ErrGitHubAPIResponseCode          = "mesheryctl-1255"
	ErrAmbiguousIDCode                = "mesheryctl-1256"
	ErrAmbiguousNameCode              = "mesheryctl-1284"
	ErrDuplicateNameCode              = "mesheryctl-1285"
	ErrIDLookupUnstableCode           = "mesheryctl-1286"
	ErrProviderNotFoundCode           = "mesheryctl-1259"
	ErrProviderAmbiguousCode          = "mesheryctl-1260"
	ErrIDLookupIncompleteCode         = "mesheryctl-1261"
	ErrIDLookupPageLimitCode          = "mesheryctl-1262"
	ErrRedirectChangesMethodCode      = "mesheryctl-1263"
	ErrRedirectDropsDryRunCode        = "mesheryctl-1305"
	ErrAcquireTokenFileLockCode       = "mesheryctl-1266"
	ErrReplaceTokenFileCode           = "mesheryctl-1267"
	ErrVerifyTokenFileACLCode         = "mesheryctl-1283"
	ErrGenerateModelDocsCode          = "mesheryctl-1304"
)

// RootError returns a formatted error message with a link to 'root' command usage page at
// in addition to the error message
func RootError(msg string) string {
	return formatError(msg, cmdRoot)
}

// PerfError returns a formatted error message with a link to 'perf' command usage page at
// in addition to the error message
func PerfError(msg string) string {
	return formatError(msg, cmdPerf)
}

// SystemError returns a formatted error message with a link to 'system' command usage page
// in addition to the error message
func SystemError(msg string) string {
	return formatError(msg, cmdSystem)
}

// SystemTokenError returns a formatted error message with a link to 'token' command usage page
// in addition to the error message
func SystemTokenError(msg string) string {
	return formatError(msg, cmdToken)
}

func SystemLifeCycleError(msg string, cmd string) string {
	switch cmd {
	case "stop":
		return formatError(msg, cmdSystemStop)
	case "update":
		return formatError(msg, cmdSystemUpdate)
	case "reset":
		return formatError(msg, cmdSystemReset)
	case "status":
		return formatError(msg, cmdSystemStatus)
	case "restart":
		return formatError(msg, cmdSystemRestart)
	case "uninstall":
		return formatError(msg, cmdSystemUninstall)
	default:
		return formatError(msg, cmdSystem)
	}
}

// SystemContextSubError returns a formatted error message with a link to `context` command usage page
// in addition to the error message
func SystemContextSubError(msg string, cmd string) string {
	switch cmd {
	case "delete":
		return formatError(msg, cmdContextDelete)
	case "create":
		return formatError(msg, cmdContextCreate)
	case "view":
		return formatError(msg, cmdContextView)
	default:
		return formatError(msg, cmdContext)
	}
}

// SystemChannelSubError returns a formatted error message with a link to `channel` command usage page
// in addition to the error message
func SystemChannelSubError(msg string, cmd string) string {
	switch cmd {
	case "switch":
		return formatError(msg, cmdChannelSwitch)
	case "view":
		return formatError(msg, cmdChannelView)
	case "set":
		return formatError(msg, cmdChannelSet)
	default:
		return formatError(msg, cmdChannel)
	}
}

// SystemProviderSubError returns a formatted error message with a link to `provider` command usage page
// in addition to the error message
func SystemProviderSubError(msg string, cmd string) string {
	switch cmd {
	case "switch":
		return formatError(msg, cmdProviderSwitch)
	case "view":
		return formatError(msg, cmdProviderView)
	case "set":
		return formatError(msg, cmdProviderSet)
	case "list":
		return formatError(msg, cmdProviderList)
	case "reset":
		return formatError(msg, cmdProviderReset)
	default:
		return formatError(msg, cmdProvider)
	}
}

// SystemModelSubError returns a formatted error message with a link to `model` command usage page
// in addition to the error message
func SystemModelSubError(msg string, cmd string) string {
	switch cmd {
	case "list":
		return formatError(msg, cmdModelList)
	case "view":
		return formatError(msg, cmdModelView)
	case "import":
		return formatError(msg, cmdModelImport)
	default:
		return formatError(msg, cmdModel)
	}
}

func ComponentSubError(msg string, cmd string) string {
	switch cmd {
	case "list":
		return formatError(msg, cmdComponentList)
	case "view":
		return formatError(msg, cmdComponentView)
	case "search":
		return formatError(msg, cmdComponentSearch)
	default:
		return formatError(msg, cmdComponent)
	}
}

func EnvironmentSubError(msg string, cmd string) string {
	switch cmd {
	case "create":
		return formatError(msg, cmdEnvironmentCreate)
	case "delete":
		return formatError(msg, cmdEnvironmentDelete)
	case "list":
		return formatError(msg, cmdEnvironmentList)
	case "view":
		return formatError(msg, cmdEnvironmentView)
	default:
		return formatError(msg, cmdEnvironment)
	}
}

func WorkspaceSubError(msg string, cmd string) string {
	switch cmd {
	case "list":
		return formatError(msg, cmdWorkspaceList)
	case "create":
		return formatError(msg, cmdWorkspaceCreate)
	default:
		return formatError(msg, cmdWorkspace)
	}
}

func RegistryError(msg string, cmd string) string {
	switch cmd {
	case "publish":
		return formatError(msg, cmdRegistryPublish)
	case "generate":
		return formatError(msg, cmdRegistryGenerate)
	case "update":
		return formatError(msg, cmdRegistryUpdate)
	case "purge":
		return formatError(msg, cmdRegistryPurge)
	default:
		return formatError(msg, cmdRegistry)
	}
}

func RelationshipsError(msg string, cmd string) string {
	switch cmd {
	case "view":
		return formatError(msg, cmdRelationshipView)
	case "generate":
		return formatError(msg, cmdRelationshipGenerateDocs)
	case "search":
		return formatError(msg, cmdRelationshipSearch)
	case "list":
		return formatError(msg, cmdRelationshipList)
	default:
		return formatError(msg, cmdRelationships)
	}
}

// MeshError returns a formatted error message with a link to 'mesh' command usage page in addition to the error message
func MeshError(msg string) string {
	return formatError(msg, cmdMesh)
}

// ExpError returns a formatted error message with a link to 'exp' command usage page in addition to the error message
func ExpError(msg string) string {
	return formatError(msg, cmdExp)
}

// FilterError returns a formatted error message with a link to 'filter' command usage page in addition to the error message
func FilterError(msg string) string {
	return formatError(msg, cmdFilter)
}

// FilterImportError returns a formatted error message with a link to 'filter import' command usage page in addition to the error message
func FilterImportError(msg string) string {
	return formatError(msg, cmdFilterImport)
}

// FilterDeleteError returns a formatted error message with a link to 'filter delete' command usage page in addition to the error message
func FilterDeleteError(msg string) string {
	return formatError(msg, cmdFilterDelete)
}

// FilterListError returns a formatted error message with a link to 'filter list' command usage page in addition to the error message
func FilterListError(msg string) string {
	return formatError(msg, cmdFilterList)
}

// FilterViewError returns a formatted error message with a link to 'filter view' command usage page in addition to the error message
func FilterViewError(msg string) string {
	return formatError(msg, cmdFilterView)
}

// DesignError returns a formatted error message with a link to 'design' command usage page in addition to the error message
func DesignError(msg string) string {
	return formatError(msg, cmdDesign)
}

// DesignViewError returns a formatted error message with a link to the 'design view' command usage page in addition to the error message
func DesignViewError(msg string) string {
	return formatError(msg, cmdDesignView)
}

var cmdUsageURLs = map[cmdType]string{
	cmdRoot:                     rootUsageURL,
	cmdPerf:                     perfUsageURL,
	cmdMesh:                     meshUsageURL,
	cmdSystem:                   systemUsageURL,
	cmdSystemStop:               systemStopURL,
	cmdSystemUpdate:             systemUpdateURL,
	cmdSystemReset:              systemResetURL,
	cmdSystemStatus:             systemStatusURL,
	cmdSystemRestart:            systemRestartURL,
	cmdSystemUninstall:          systemUninstallURL,
	cmdExp:                      expUsageURL,
	cmdFilter:                   filterUsageURL,
	cmdFilterImport:             filterImportURL,
	cmdFilterDelete:             filterDeleteURL,
	cmdFilterList:               filterListURL,
	cmdFilterView:               filterViewURL,
	cmdDesign:                   designUsageURL,
	cmdDesignView:               designViewURL,
	cmdDesignExport:             designExportURL,
	cmdContextDelete:            contextDeleteURL,
	cmdContextCreate:            contextCreateURL,
	cmdContextView:              contextViewURL,
	cmdContext:                  contextUsageURL,
	cmdChannelSwitch:            channelSwitchURL,
	cmdChannelView:              channelViewURL,
	cmdChannelSet:               channelSetURL,
	cmdChannel:                  channelUsageURL,
	cmdProviderView:             providerViewURL,
	cmdProviderList:             providerListURL,
	cmdProviderSet:              providerSetURL,
	cmdProviderSwitch:           providerSwitchURL,
	cmdProviderReset:            providerResetURL,
	cmdProvider:                 providerUsageURL,
	cmdToken:                    tokenUsageURL,
	cmdModel:                    modelUsageURL,
	cmdModelList:                modelListURL,
	cmdModelImport:              modelImportURl,
	cmdModelView:                modelViewURL,
	cmdRegistry:                 registryUsageURL,
	cmdRegistryPublish:          registryPublishURL,
	cmdRegistryGenerate:         registryGenerateURL,
	cmdRegistryUpdate:           registryUpdateURL,
	cmdRegistryPurge:            registryPurgeURL,
	cmdEnvironment:              environmentUsageURL,
	cmdEnvironmentCreate:        environmentCreateURL,
	cmdEnvironmentDelete:        environmentDeleteURL,
	cmdEnvironmentList:          environmentListURL,
	cmdEnvironmentView:          environmentViewURL,
	cmdWorkspace:                workspaceUsageURL,
	cmdWorkspaceCreate:          workspaceCreateURL,
	cmdWorkspaceList:            workspaceListURL,
	cmdRelationshipView:         relationshipViewURL,
	cmdRelationships:            relationshipUsageURL,
	cmdRelationshipGenerateDocs: cmdRelationshipGenerateDocsURL,
	cmdComponent:                componentUsageURL,
	cmdComponentList:            componentListURL,
	cmdComponentSearch:          componentSearchURL,
	cmdComponentView:            componentViewURL,
	cmdConnection:               connectionUsageURL,
	cmdConnectionDelete:         connectionDeleteURL,
	cmdConnectionList:           connectionListURL,
	cmdExpRelationship:          expRelationshipUsageURL,
	cmdExpRelationshipGenerate:  expRelationshipGenerateURL,
	cmdExpRelationshipView:      expRelationshipViewURL,
	cmdExpRelationshipList:      expRelationshipListURL,
}

// formatError returns a formatted error message with a link to the meshery command URL
func formatError(msg string, cmd cmdType) string {
	if docURL, ok := cmdUsageURLs[cmd]; ok {
		return formatUsageDetails(msg, docURL)
	}

	return fmt.Sprintf("%s\n", msg)
}

func formatUsageDetails(msg string, docURL string) string {
	return fmt.Sprintf("%s\nSee %s for usage details\n", msg, docURL)
}

func ErrFailRequest(err error) error {
	return errors.New(ErrFailRequestCode, errors.Alert,
		[]string{"Failed to make a request"},
		[]string{err.Error()},
		[]string{"Meshery server is not reachable."},
		[]string{"Please ensure that the Meshery server is running and accessible. You can try running 'mesheryctl system restart'."})
}

func ErrUnauthenticated() error {
	return errors.New(ErrUnauthenticatedCode, errors.Alert, []string{"Unauthenticated User"},
		[]string{"Access to this resource is unauthorized."},
		[]string{"You haven't logged in to Meshery."},
		[]string{"To proceed, log in using `mesheryctl system login`."})
}

func ErrInvalidToken() error {
	return errors.New(ErrInvalidTokenCode, errors.Alert,
		[]string{"Invalid authentication Token"},
		[]string{"The authentication token has expired or is invalid."},
		[]string{"The token in auth.json has expired or is invalid."},
		[]string{"Provide a valid user token by logging in with `mesheryctl system login`."})
}

func ErrUnmarshal(err error) error {
	return errors.New(ErrUnmarshalCode, errors.Alert,
		[]string{"Error unmarshalling response"},
		[]string{"Unable to process JSON response from server.\n" + err.Error()},
		[]string{"The JSON format from the response body is not valid."},
		[]string{"Ensure a valid JSON is provided for processing."})
}

func ErrFileRead(err error) error {
	return errors.New(ErrFileReadCode, errors.Alert,
		[]string{"File read error"},
		[]string{err.Error()},
		[]string{"The provided file is not present or has an invalid path."},
		[]string{"To proceed, provide a valid file path with a valid file."})
}

func ErrCreatingRequest(err error) error {
	return errors.New(ErrCreatingRequestCode, errors.Fatal,
		[]string{"Error occurred while making an HTTP request."},
		[]string{err.Error()},
		[]string{"Meshery is not running or there is a network issue."},
		[]string{"Check your network connection and verify the status of the Meshery server using `mesheryctl system status`."})
}

func ErrMarshal(err error) error {
	return errors.New(ErrMarshalCode, errors.Fatal,
		[]string{"Error while marshalling the content"},
		[]string{err.Error()},
		[]string{"The content provided for marshalling is invalid."},
		[]string{"Check the data structure you are providing for marshalling."})
}

func ErrReadResponseBody(err error) error {
	return errors.New(ErrReadResponseBodyCode, errors.Alert,
		[]string{"Failed to read response body from request"},
		[]string{err.Error()},
		[]string{"There might be connection failure with Meshery Server"},
		[]string{"Check the status via `mesheryctl system status`"})
}

func ErrParsingUrl(err error) error {
	return errors.New(ErrParsingUrlCode, errors.Fatal,
		[]string{"Error parsing the URL"},
		[]string{err.Error()},
		[]string{"The provided URL does not exist or the relative path is incorrect."},
		[]string{"Double-check the correctness of the URL you have inputted."})
}

func ErrNotFound(err error) error {
	return errors.New(ErrNotFoundCode, errors.Alert,
		[]string{"Item Not Found"},
		[]string{err.Error()},
		[]string{"The item you are searching for is not present."},
		[]string{"Check whether the item is present."})
}

func ErrInvalidFile(err error) error {
	return errors.New(ErrInvalidFileCode, errors.Fatal,
		[]string{"Invalid File"},
		[]string{err.Error()},
		[]string{"File does not meet the criteria."},
		[]string{"Check the file's validity."})
}

func ErrInvalidNameOrID(err error) error {
	return errors.New(ErrInvalidNameOrIDCode, errors.Fatal,
		[]string{"Invalid Name or ID Provided"},
		[]string{err.Error()},
		[]string{"The provided Name or ID is either not present or invalid."},
		[]string{"Provide a valid Name or ID using the `list` command with the appropriate subcommand."})
}

func ErrAmbiguousID(prefix string, matches []string) error {
	return errors.New(ErrAmbiguousIDCode, errors.Alert,
		[]string{"Ambiguous ID prefix"},
		[]string{fmt.Sprintf("%q matches %d IDs, including: %s", prefix, len(matches), strings.Join(matches[:min(10, len(matches))], ", "))},
		[]string{"The provided ID prefix is shared by more than one item."},
		[]string{"Provide more characters of the ID, or the full ID."})
}

// ErrAmbiguousName reports a name prefix shared by more than one resource.
// It mirrors ErrAmbiguousID for callers resolving names. names and ids must
// describe the same resources in the same order.
func ErrAmbiguousName(prefix string, names, ids []string) error {
	limit := min(10, len(ids))
	matches := make([]string, 0, limit)
	for i := 0; i < limit; i++ {
		name := ""
		if i < len(names) {
			name = names[i]
		}
		matches = append(matches, fmt.Sprintf("%s (%s)", strconv.Quote(name), strconv.Quote(ids[i])))
	}
	return errors.New(ErrAmbiguousNameCode, errors.Alert,
		[]string{"Ambiguous name prefix"},
		[]string{"More than one item matches the provided name prefix", fmt.Sprintf("%q matches %d items, including: %s", prefix, len(ids), strings.Join(matches, ", "))},
		[]string{"The provided name prefix is shared by more than one item."},
		[]string{"Provide more characters of the name, or the full ID."})
}

// ErrDuplicateName reports that several resources share the exact name the
// user provided. No longer name can identify one of them, so the full ID is
// the only way to choose.
func ErrDuplicateName(name string, ids []string) error {
	limit := min(10, len(ids))
	quoted := make([]string, 0, limit)
	for _, id := range ids[:limit] {
		quoted = append(quoted, strconv.Quote(id))
	}
	return errors.New(ErrDuplicateNameCode, errors.Alert,
		[]string{"Duplicate name"},
		[]string{"More than one item shares the provided name", fmt.Sprintf("%q is the name of %d items, including: %s", name, len(ids), strings.Join(quoted, ", "))},
		[]string{"Several items share this name, so the name alone cannot identify one."},
		[]string{"Provide the full ID of the item to use, instead of its name."})
}

// ErrIDLookupUnstable reports that the item list changed while mesheryctl was
// reading it, so the pages do not describe one consistent list and a name
// cannot be proven unique from them.
func ErrIDLookupUnstable(fetched int64) error {
	return errors.New(ErrIDLookupUnstableCode, errors.Alert,
		[]string{"Item list changed during lookup"},
		[]string{"The item list changed while mesheryctl was reading it", fmt.Sprintf("%d items fetched; the lookup may be incomplete", fetched)},
		[]string{"Another client modified the list between page requests."},
		[]string{"Retry the command once the list is no longer being modified, or provide the full ID instead of a name prefix."})
}

// ErrIDLookupIncomplete reports that a paginated ID lookup stopped before
// fetching every item the server reported, so the returned list may be incomplete.
func ErrIDLookupIncomplete(total, fetched int64) error {
	return errors.New(ErrIDLookupIncompleteCode, errors.Alert,
		[]string{"ID lookup incomplete"},
		[]string{fmt.Sprintf("fetched %d of %d IDs; the ID list may be incomplete", fetched, total)},
		[]string{"The server reported more items than mesheryctl could fetch within the page limit."},
		[]string{"Provide the full ID instead of a short prefix, or retry the command."})
}

// ErrIDLookupPageLimit reports that a paginated ID lookup hit the page limit
// without the server reporting a total count, so mesheryctl could not confirm
// the returned list is complete.
func ErrIDLookupPageLimit(fetched int64) error {
	return errors.New(ErrIDLookupPageLimitCode, errors.Alert,
		[]string{"ID lookup hit page limit"},
		[]string{fmt.Sprintf("fetched %d IDs across the page limit without a reported total; the ID list may be incomplete", fetched)},
		[]string{"The server did not report a total count and every page was full, so mesheryctl stopped at the page limit without confirming the list is complete."},
		[]string{"Provide the full ID instead of a short prefix, or retry the command."})
}

func ErrAttachAuthToken(err error) error {
	return errors.New(ErrAttachAuthTokenCode, errors.Alert,
		[]string{"Authentication token Not Found"},
		[]string{"Authentication token not found: " + err.Error() + "\nLog in with `mesheryctl system login`"},
		[]string{"The user is not logged in to generate a token."},
		[]string{"Log in with `mesheryctl system login` or supply a valid user token using the --token (or -t) flag."})
}

func ErrCreateManifestsFolder(err error) error {
	return errors.New(ErrCreateManifestsFolderCode, errors.Alert, []string{"Error creating manifest folder"}, []string{err.Error()}, []string{"system error in creating manifest folder"}, []string{"Make sure manifest folder (.meshery/manifests) is created properly"})
}

func ErrFailReqStatus(statusCode int, obj string) error {
	return errors.New(ErrFailReqStatusCode, errors.Alert,
		[]string{"Failed response server error"},
		[]string{"Response Status Code " + strconv.Itoa(statusCode) + ". Server emitted an error: " + obj},
		[]string{"Invalid API call"},
		[]string{"Check your network connection and the status of Meshery Server via `mesheryctl system status`."})
}

func ErrGenerateModel(err error, modelName string) error {
	return errors.New(ErrGeneratesModelCode, errors.Alert, []string{fmt.Sprintf("error generating model: %s", modelName)}, []string{fmt.Sprintf("Error generating model: %s\n %s", modelName, err.Error())}, []string{"Registrant used for the model is not supported", "Verify the model's source URL.", "Failed to create a local directory in the filesystem for this model."}, []string{"Ensure that each kind of registrant used is a supported kind.", "Ensure correct model source URL is provided and properly formatted.", "Ensure sufficient permissions to allow creation of model directory."})
}

func ErrDownloadFile(err error, obj string) error {
	return errors.New(ErrDownloadFileCode, errors.Alert, []string{"Error downloading file ", obj}, []string{err.Error()}, []string{"Failed to download docker-compose or manifest file due to system/config/network issues"}, []string{"Make sure docker-compose or manifest file is downloaded"})
}

func ErrWalkManifests(err error) error {
	return errors.New(
		ErrWalkManifestsCode,
		errors.Alert,
		[]string{"Error walking through manifests"},
		[]string{err.Error()},
		[]string{"Unable to traverse git repository or manifests due to filesystem or permission issues."},
		[]string{"Ensure the repository and manifests directory are accessible and have proper permissions."},
	)
}

func ErrNoManifestFilesFound(path string) error {
	return errors.New(
		ErrNoManifestFilesFoundCode,
		errors.Alert,
		[]string{"No manifest files found in the specified path"},
		[]string{fmt.Sprintf("No manifest files present in path: %s", path)},
		[]string{"The provided directory may be empty, incorrect, or manifests were not properly downloaded."},
		[]string{"Verify the specified path contains valid manifest files."},
	)
}

func ErrGetChannelVersion(err error) error {
	return errors.New(
		ErrGetChannelVersionCode,
		errors.Alert,
		[]string{"Unable to retrieve release channel and version information."},
		[]string{err.Error()},
		[]string{"Failed to determine version from context or GitHub releases, possibly due to network or configuration issues."},
		[]string{"Check your network connection and context configuration; ensure GitHub is accessible."},
	)
}

func ErrMarshalIndent(err error) error {
	return errors.New(ErrMarshalIndentCode, errors.Alert,
		[]string{"Error indenting JSON body"},
		[]string{err.Error()},
		[]string{"Unable to format the JSON body filters due to invalid content"},
		[]string{"Check the data structure provided for proper formatting."})
}

func ErrResponseStatusBody(statusCode int, body string) error {
	return errors.New(ErrResponseStatusBodyCode, errors.Alert,
		[]string{"Incorrect status code"},
		[]string{"Server returned with status code: " + fmt.Sprint(statusCode) + "\n" + "Response: " + body},
		[]string{"Error occurred while generating a response body"},
		[]string{"Check your network connection and the status of Meshery Server via `mesheryctl system status`."})
}

func ErrResponseStatus(statusCode int) error {
	return errors.New(ErrResponseStatusCode, errors.Alert,
		[]string{"Incorrect status code"},
		[]string{"Server returned with status code: " + fmt.Sprint(statusCode)},
		[]string{"Error occurred while generating a response"},
		[]string{"Check your network connection and the status of Meshery Server via `mesheryctl system status`."})
}

// ErrGitHubAPIResponse returns an error when the GitHub API returns a non-200 HTTP response.
func ErrGitHubAPIResponse(statusCode int, url string, body string) error {
	return errors.New(ErrGitHubAPIResponseCode, errors.Alert,
		[]string{"Unexpected response from GitHub API"},
		[]string{fmt.Sprintf("GitHub API at %s returned status %d: %s", url, statusCode, body)},
		[]string{"GitHub API may be rate-limiting requests or the requested resource may not exist"},
		[]string{"Wait a few minutes and try again, or check https://www.githubstatus.com for GitHub API status"})
}

func ErrJSONToYAML(err error) error {
	return errors.New(ErrJSONToYAMLCode, errors.Alert,
		[]string{"Failed to convert JSON to YAML"},
		[]string{"Error occurred while converting JSON to YAML: " + err.Error()},
		[]string{"The content provided for marshalling is invalid."},
		[]string{"Check the JSON structure you are providing for YAML conversion."})
}

func ErrOutFormatFlag() error {
	return errors.New(ErrOutFormatFlagCode, errors.Alert,
		[]string{"Invalid output format choice"},
		[]string{"Output format choice is invalid, use [json|yaml]"},
		[]string{"Invalid JSON or YAML content"},
		[]string{"Check the JSON or YAML structure."})
}

func ErrReadConfigFile(err error) error {
	return errors.New(ErrReadConfigFileCode, errors.Alert,
		[]string{"Unable to read meshconfig file"},
		[]string{"Unable to read the meshconfig file from the specified path: " + err.Error()},
		[]string{"The provided file is not present or has an invalid path"},
		[]string{"Provide a valid file path with a valid meshconfig file."})
}

func ErrInvalidAPIResponse(err error) error {
	return errors.New(ErrInvalidAPIResponseCode, errors.Fatal,
		[]string{"Invalid API response encountered"},
		[]string{"Invalid API response encountered: " + err.Error()},
		[]string{"Error occurred while generating a response body"},
		[]string{"Check your network connection and the status of Meshery Server via `mesheryctl system status`."})
}

func ErrLoadConfig(err error) error {
	return errors.New(ErrLoadConfigCode, errors.Alert,
		[]string{"Error processing config"},
		[]string{"Error processing config: " + err.Error()},
		[]string{"Unable to load meshconfig due to wrong configurations"},
		[]string{"Ensure your `config.yaml` file in your `.meshery` is valid, or run `mesheryctl system config`."})
}

func ErrParseGithubFile(err error, URL string) error {
	return errors.New(ErrParseGithubFileCode, errors.Alert,
		[]string{"Failed to parse github file"},
		[]string{"Failed to parse github file: " + err.Error()},
		[]string{"Unable to retrieve file from the given URL", fmt.Sprintf("URL: %s", URL)},
		[]string{"Ensure you have a github url in file path"})
}

func ErrReadToken(err error) error {
	return errors.New(ErrReadTokenCode, errors.Alert,
		[]string{"Could not read token"},
		[]string{err.Error()},
		[]string{"Token file is invalid"},
		[]string{"Provide a valid user token by logging in with `mesheryctl system login`."})
}

func ErrRequestResponse(err error) error {
	return errors.New(ErrRequestResponseCode, errors.Alert,
		[]string{"Failed to handle request"},
		[]string{"Unable to create a response from request: " + err.Error()},
		[]string{"Error occurred while generating a response"},
		[]string{"Check your network connection and the status of Meshery Server via `mesheryctl system status`."})
}

func ErrBadRequest(err error) error {
	return errors.New(ErrBadRequestCode, errors.Alert,
		[]string{"Failed to delete the connection"},
		[]string{err.Error()},
		[]string{"Error occurred while deleting the connection"},
		[]string{"Check your network connection and the status of Meshery Server via `mesheryctl system status`."})
}

func ErrInvalidArgument(err error) error {
	return errors.New(ErrInvalidArgumentCode, errors.Alert, []string{"Invalid Argument"}, []string{err.Error()}, []string{"Invalid Argument"}, []string{"Please check the arguments passed"})
}

func ErrGeneratingIcons(err error, path string) error {
	return errors.New(
		ErrGeneratingIconsCode,
		errors.Alert,
		[]string{"error generating icons at ", path},
		[]string{err.Error()},
		[]string{"Model SVG data is missing", "Model name formatting issue"},
		[]string{"Ensure model SVG data is provided in model definition", "Ensure model name formatting is correct"},
	)
}

func ErrClearLine(err error) error {
	return errors.New(ErrClearLineCode, errors.Alert,
		[]string{"Failed to clear terminal"},
		[]string{err.Error()},
		[]string{"Error occurred while attempting to clear the command-line interface"},
		[]string{"Check if the required clear commands ('clear' or 'cls') are available in the system's PATH"})
}

func ErrInvalidUUID(err error) error {
	return errors.New(ErrInvalidUUIDCode, errors.Alert,
		[]string{"Invalid ID format"},
		[]string{err.Error()},
		[]string{"ID is not a valid UUID format", "ID contains invalid characters"},
		[]string{"Ensure the ID is a valid UUID format", "Check the ID parameter for typos or formatting issues"})
}

func ErrFetchEnvironments(err error) error {
	return errors.New(ErrFetchEnvironmentsCode, errors.Alert,
		[]string{"Failed to fetch environments"},
		[]string{err.Error()},
		[]string{"Network connection issues", "Meshery server is not reachable", "Invalid API endpoint", "Authentication issues"},
		[]string{"Check your network connection", "Verify Meshery server status via `mesheryctl system status`", "Ensure you have proper authentication credentials"})
}

func ErrUpdateComponent(err error, modelName, compName string) error {
	return errors.New(ErrUpdateComponentsCode, errors.Alert, []string{fmt.Sprintf("error updating component %s of model %s ", compName, modelName)}, []string{err.Error()}, []string{"Component does not exist", "Component definition is corrupted"}, []string{"Ensure existence of component, check for typo in component name", "Regenerate corrupted component"})
}

func ErrInvalidModel() error {
	return errors.New(ErrInvalidModelCode, errors.Alert, []string{"No valid component or relationship found in the model provided"}, []string{"No valid component or relationship found in the Model provided. A Model can be only imported if it contains at least one valid Component or Relationship."}, []string{"Provided components or relationships might have incorrect format", "Folder structure might be incorrect"}, []string{"Know about Meshery Models and Importing instructions here: https://docs.meshery.io/guides/configuration-management/importing-models"})
}

func ErrMissingCommands(err error) error {
	return errors.New(ErrMissingCommandsCode, errors.Alert, []string{"Missing required commands"}, []string{err.Error()}, []string{"Required commands are not installed or not in PATH"}, []string{"Install the missing commands and ensure they are in PATH"})
}

func ErrKubernetesConnectivity(err error) error {
	return errors.New(ErrKubernetesConnectivityCode, errors.Alert, []string{"Failed to connect to Kubernetes API server"}, []string{err.Error()}, []string{"Kubernetes API server is not reachable"}, []string{"Ensure your Kubernetes cluster is running and accessible"})
}

func ErrKubernetesQuery(err error) error {
	return errors.New(ErrKubernetesQueryCode, errors.Alert, []string{"Failed to query Kubernetes API"}, []string{err.Error()}, []string{"Kubernetes API query failed"}, []string{"Ensure your Kubernetes cluster is running and accessible"})
}

func ErrTableRender(err error) error {
	return errors.New(ErrTableRenderCode, errors.Alert,
		[]string{"Failed to display output in table format"},
		[]string{err.Error()},
		[]string{"Table rendering issue"},
		[]string{"Ensure the data being rendered is valid and properly structured."})
}

func ErrFlagsInvalid(err error) error {
	return errors.New(ErrFlagsInvalidCode, errors.Alert,
		[]string{"Invalid flag(s) provided"},
		[]string{err.Error()},
		[]string{"The value for one or more flags provided is invalid."},
		[]string{"Provide valid flag value and try again."})
}

// MeshKit joins the parts of each list with "." and no space
// (errors.GetCause, errors.GetRemedy), so every part after the first starts
// with a space. Keep those spaces unless that join changes.
func ErrMesheryServerNotRunning(platform string) error {
	return errors.New(ErrMesheryServerNotRunningCode, errors.Alert,
		[]string{"Meshery Server is not running"},
		[]string{fmt.Sprintf("Meshery Server is not available on platform: %s", platform)},
		[]string{"Meshery Server is not running or is unreachable", " Docker or Kubernetes environment is not ready", " Network connectivity issues"},
		[]string{"Start Meshery Server with `mesheryctl system start`", " Verify system readiness with `mesheryctl system check --preflight`", " Check your network connection and firewall settings"})
}

func ErrHandlePagination(err error) error {
	return errors.New(ErrHandlePaginationCode, errors.Alert,
		[]string{"Unable to display paginated results"},
		[]string{err.Error()},
		[]string{"Interactive pagination requires keyboard input support"},
		[]string{
			"Ensure you are running in an interactive terminal",
			"If running in a non-interactive environment, use '--page' flag to skip pagination",
		})
}

func ErrCreateFile(filepath string, err error) error {
	e := errors.New(ErrCreateFileCode, errors.Alert,
		[]string{"Error creating file"},
		[]string{"Failed to create the file at path"},
		[]string{"Insufficient disk space", " Filepath could be invalid", " Lack of permissions to create file at the specified path"},
		[]string{"Verify that the file path is valid", " Ensure there is sufficient disk space available", " Check your permissions for the specified path"})
	// Path and cause go into the same part: MeshKit joins parts with "." and
	// no space, and errorutil reads only the literal above.
	e.LongDescription[0] += fmt.Sprintf(" %s: %v", filepath, err)
	return e
}

func ErrRetrieveHomeDir(err error) error {
	e := errors.New(ErrRetrieveHomeDirCode, errors.Alert,
		[]string{"Error retrieving user home/root directory"},
		[]string{"Failed to retrieve the home/root directory"},
		[]string{"Operating system environment issue or insufficient permissions."},
		[]string{"Ensure that the operating system environment is set up correctly and run the application with elevated privileges."})
	e.LongDescription[0] += fmt.Sprintf(": %v", err)
	return e
}

func ErrMarkFlagRequire(flagName string, err error) error {
	return errors.New(ErrMarkFlagRequireCode, errors.Alert,
		[]string{"Failed to mark the flag as required", fmt.Sprintf("Flag: %s", flagName)},
		[]string{err.Error()},
		[]string{"The flag may not exist or there was some error while specifying the flag."},
		[]string{fmt.Sprintf("Please ensure that the required flag '%s' is correctly specified and set before running the command.", flagName)})
}

func ErrReadFromBody(err error) error {
	return errors.New(ErrReadFromBodyCode, errors.Alert,
		[]string{"Unable to read data from the response body"},
		[]string{err.Error()},
		[]string{"The data for the pattern (design) file might be corrupted."},
		[]string{"Please ensure that your network connection is stable. If the issue continues, check the server response or data format for potential problems."})
}

func ErrGetKubernetesContexts(err error) error {
	return errors.New(
		ErrGetKubernetesContextsCode,
		errors.Fatal,
		[]string{"Unable to get kubernetes contexts"},
		[]string{err.Error()},
		[]string{"No kubernetes contexts found"},
		[]string{"Ensure you have at least one valid context in your meshconfig file."})
}

func ErrSetKubernetesContext(err error) error {
	return errors.New(
		ErrSetKubernetesContextCode,
		errors.Fatal,
		[]string{"Unable to set kubernetes context"},
		[]string{err.Error()},
		[]string{"The specified Kubernetes context does not exist. "},
		[]string{"Verify that the Kubernetes context provided is valid and try again."})
}

func ErrReadInput(err error) error {
	return errors.New(
		ErrReadInputCode,
		errors.Fatal,
		[]string{"Unable to read the input"},
		[]string{err.Error()},
		[]string{"The provided input was invalid or could not be read"},
		[]string{"Validate the input and try again."})
}

func ErrUploadFileWithParams(err error, fileName string) error {
	return errors.New(
		ErrUploadFileWithParamsCode,
		errors.Alert,
		[]string{fmt.Sprintf("Failed to upload file: %s", fileName)},
		[]string{err.Error()},
		[]string{"File upload failed due to network issues or server errors"},
		[]string{"Check your network connection and ensure the server is reachable."},
	)
}

func ErrCommandContextMissing(contextName string) error {
	return errors.New(
		ErrCommandContextMissingCode,
		errors.Alert,
		[]string{fmt.Sprintf("Missing context with value %s as not been set", contextName)},
		[]string{"A required context for command is missing or not specified"},
		[]string{"The command may require a specific context to be set in order to function properly"},
		[]string{"Ensure that the necessary contextis defined in the root command file and try again"},
	)
}

func ErrPromptCancelled() error {
	return errors.New(
		ErrPromptCancelledCode,
		errors.Alert,
		[]string{"Selection cancelled"},
		[]string{"Selection prompt has been cancelled"},
		[]string{"The selection prompt was interrupted"},
		[]string{"Run the command again and complete the selection"},
	)
}

func ErrMesheryServerInternalError(err error) error {
	return errors.New(
		ErrMesheryServerInternalErrorCode,
		errors.Alert,
		[]string{"Internal Server Error"},
		[]string{err.Error()},
		[]string{"An unexpected error occurred on the server side"},
		[]string{"Check the server logs using 'mesheryctl system logs' for more details and try again later"},
	)
}

func ErrFailedToConnectAdapter(name string, err error) error {
	return errors.New(
		ErrFailedToConnectAdapterCode,
		errors.Alert,
		[]string{fmt.Sprintf("!! Failed to connect to Meshery Adapter for %s adapter", name)},
		[]string{err.Error()},
		[]string{"The connection to the Meshery Adapter failed"},
		[]string{"Ensure that the Meshery Adapter is running and accessible, and try again"},
	)
}

func ErrAdapterNotReachable(name string) error {
	return errors.New(
		ErrAdapterNotReachableCode,
		errors.Alert,
		[]string{fmt.Sprintf("!! Meshery Adapter for %s is not reachable", name)},
		[]string{"The Meshery Adapter is not responding to requests"},
		[]string{"The adapter may be down or there may be network issues"},
		[]string{"Check the status of the adapter and your network connection, and try again"},
	)
}

func ErrListMesheryPods(err error) error {
	return errors.New(
		ErrListMesheryPodsCode,
		errors.Alert,
		[]string{"Failed to list Meshery pods"},
		[]string{err.Error()},
		[]string{"Unable to retrieve the list of Meshery pods from the Kubernetes cluster"},
		[]string{"Ensure your Kubernetes cluster is running and accessible, and that you have the necessary permissions to list pods"},
	)
}

func ErrNoMesheryPodsFound(namespace string) error {
	return errors.New(
		ErrNoMesheryPodsCode,
		errors.Alert,
		[]string{fmt.Sprintf("No Meshery pods found in namespace %s", namespace)},
		[]string{fmt.Sprintf("Unable to find any Meshery pods in %s namespace", namespace)},
		[]string{fmt.Sprintf("The namespace %s may be incorrect or there may be no Meshery pods running", namespace)},
		[]string{"Verify the namespace and ensure that Meshery pods are deployed and running"},
	)
}

func ErrMissingMesheryPod(podName string) error {
	return errors.New(
		ErrMissingMesheryPodCode,
		errors.Alert,
		[]string{fmt.Sprintf("pod with name %s not found", podName)},
		[]string{fmt.Sprintf("Unable to find pod with name %s", podName)},
		[]string{"The specified pod name may be incorrect or the pod may not be running"},
		[]string{"Verify the pod name and ensure that the Meshery pod is deployed and running"},
	)
}

func Errk8sVersionInfo(err error) error {
	return errors.New(
		ErrK8sVersionInfoCode,
		errors.Alert,
		[]string{"Failed to get Kubernetes version information"},
		[]string{err.Error()},
		[]string{"Unable to retrieve Kubernetes version information from the cluster"},
		[]string{"Ensure your Kubernetes cluster is running and accessible, and that you have the necessary permissions to query version information"},
	)
}

func ErrK8sInvalidVersionFormat(err error) error {
	return errors.New(
		ErrK8sInvalidVersionFormatCode,
		errors.Alert,
		[]string{"Invalid Kubernetes version format"},
		[]string{err.Error()},
		[]string{"The Kubernetes version information retrieved is in an unexpected format"},
		[]string{"Check the Kubernetes cluster for any issues and ensure it is running a supported version"},
	)
}

func ErrDockerComposeClient(err error) error {
	return errors.New(
		ErrDockerComposeClientCode,
		errors.Alert,
		[]string{"Failed to create Docker Compose client"},
		[]string{err.Error()},
		[]string{"Unable to initialize the Docker Compose client, which is required for managing Docker-based Meshery deployments"},
		[]string{"Ensure that Docker is installed and running on your system, and that you have the necessary permissions to access the Docker API"},
	)
}

func ErrDockerComposeFileMissing(err error) error {
	return errors.New(
		ErrDockerComposeFileMissingCode,
		errors.Fatal,
		[]string{"Docker Compose file not found"},
		[]string{err.Error()},
		[]string{"Docker Compose file is missing from the Meshery folder"},
		[]string{"Run `mesheryctl system start` again to download and generate docker-compose file based on your context"})
}

func ErrDockerComposeRemove(err error) error {
	return errors.New(
		ErrDockerComposeRemoveCode,
		errors.Fatal,
		[]string{"Failed to delete Meshery containers"},
		[]string{err.Error()},
		[]string{"An error occurred while trying to delete Meshery containers using Docker Compose"},
		[]string{"Please ensure Docker is installed and running, and that the docker-compose file is present in the Meshery folder. If the issue persists, check the Docker and Docker Compose configuration and logs for more details."})
}

func ErrDockerComposeLog(err error) error {
	return errors.New(
		ErrDockerComposeLogsCode,
		errors.Alert,
		[]string{"Failed to fetch logs from Meshery containers"},
		[]string{err.Error()},
		[]string{"An error occurred while trying to fetch logs from Meshery containers using Docker Compose"},
		[]string{"Please ensure Docker is installed and running, and that the docker-compose file is present in the Meshery folder. If the issue persists, check the Docker and Docker Compose configuration and logs for more details."})
}

// MeshKit joins the parts of each list with "." and no space
// (errors.GetCause, errors.GetRemedy), so every part after the first starts
// with a space. Keep those spaces unless that join changes.
func ErrMesheryCheckRunningStatus(err error) error {
	return errors.New(
		ErrMesheryCheckRunningStatusCode,
		errors.Alert,
		[]string{"Failed to check if Meshery is running"},
		[]string{err.Error()},
		[]string{"You are not on correct context", " Meshery is not reachable", " There might be some issue with your Docker or Kubernetes environment"},
		[]string{"Please ensure Meshery is installed", " Validate that you are in the correct context"})
}
func ErrDockerComposeStop(err error) error {
	return errors.New(
		ErrDockerComposeStopCode,
		errors.Fatal,
		[]string{"Failed to stop Meshery containers"},
		[]string{err.Error()},
		[]string{"An error occurred while trying to stop Meshery containers using Docker Compose"},
		[]string{"Please ensure Docker is installed and running, and that the docker-compose file is present in the Meshery folder."})
}

// ErrProviderNotFound is returned when the provider requested with
// `mesheryctl system login --provider` is not offered by the Meshery Server.
func ErrProviderNotFound(requested string, available []string) error {
	return errors.New(ErrProviderNotFoundCode, errors.Alert,
		[]string{"Requested provider is not available on this Meshery Server"},
		[]string{fmt.Sprintf("Provider %q is not offered by this Meshery Server. Available providers: %s", requested, strings.Join(available, ", "))},
		[]string{"The provider name is misspelled", "The Meshery Server is pinned to a different provider"},
		[]string{"Run `mesheryctl system provider list` to see the providers this server offers", "Omit --provider to choose one interactively"})
}

// ErrProviderAmbiguous is returned when the provider requested with
// `mesheryctl system login --provider` matches more than one provider's
// display name, so no single provider can be selected deterministically.
func ErrProviderAmbiguous(requested string, keys []string) error {
	return errors.New(ErrProviderAmbiguousCode, errors.Alert,
		[]string{"More than one provider matches that name"},
		[]string{fmt.Sprintf("Provider name %q matches %d providers. Specify a registration key: %s", requested, len(keys), strings.Join(keys, ", "))},
		[]string{"Two or more providers share the same display name"},
		[]string{"Run `mesheryctl system provider list` to see the registration keys", "Pass a registration key to --provider instead of the display name"})
}

// ErrRedirectChangesMethod is returned when the server, or a proxy in front of
// it, answers a request with a redirect that net/http would follow by
// re-sending the request as a GET without its body. Following it could run a
// different handler and report success for work that never happened, so the
// redirect is not followed.
func ErrRedirectChangesMethod(method, from string, statusCode int, to string) error {
	return errors.New(ErrRedirectChangesMethodCode, errors.Alert,
		[]string{"Redirect would change the request method"},
		[]string{fmt.Sprintf("The server answered %s %s with %d %s, redirecting to %s. Following it would re-send the request as a GET without its body, so it was not followed.", method, from, statusCode, http.StatusText(statusCode), to)},
		[]string{"The current context's endpoint is not the address Meshery Server answers on directly (for example an http:// endpoint behind a proxy that redirects to https), or the request path is not in the form the server routes (for example it contains a doubled slash)"},
		[]string{"Set the current context's endpoint to the Meshery server base URL (scheme, host, and port), not the redirected resource path; check it with `mesheryctl system context view`"})
}

// ErrRedirectDropsDryRun is returned when a redirect drops or alters
// dryRun=true on a dry-run request. Following it could perform a live mutation
// instead of a preview, so the redirect is not followed.
func ErrRedirectDropsDryRun(method, from string, statusCode int, to string) error {
	return errors.New(ErrRedirectDropsDryRunCode, errors.Alert,
		[]string{"Redirect would drop dryRun=true"},
		[]string{fmt.Sprintf("The server answered %s %s with %d %s, redirecting to %s, which dropped or altered dryRun=true. Following it could apply live changes instead of running a dry run, so it was not followed.", method, from, statusCode, http.StatusText(statusCode), to)},
		[]string{"The current context's endpoint or a proxy in front of Meshery Server rewrites query parameters during redirect"},
		[]string{"Set the current context's endpoint to the Meshery server base URL directly (check with `mesheryctl system context view`), or configure the proxy to preserve the dryRun=true query parameter"})
}

// ErrGenerateModelDocs is returned when generating the Markdown docs of a model fails
// on a filesystem step. It keeps the failed operation, the path and the underlying cause.
func ErrGenerateModelDocs(operation, path string, err error) error {
	errMsg := "unknown error"
	if err != nil {
		errMsg = err.Error()
	}
	meshErr := errors.New(ErrGenerateModelDocsCode, errors.Alert,
		[]string{"Failed to generate the model docs"},
		[]string{fmt.Sprintf("%s %q failed: %s", operation, path, errMsg)},
		[]string{"The output path may not exist or may not be writable", "The path may not be resolvable from the current working directory"},
		[]string{"Check the permissions of the output path", "Run the command from the directory the output paths are relative to"})
	return &meshkitWrappedError{meshErr: meshErr, cause: err}
}

// meshkitWrappedError pairs a structured MeshKit *errors.Error with the original
// underlying cause error, allowing errors.Is() and errors.As() traversal to inspect
// the underlying cause while preserving MeshKit structured error inspection and codes.
type meshkitWrappedError struct {
	meshErr error
	cause   error
}

func (e *meshkitWrappedError) Error() string {
	if e.meshErr != nil {
		return e.meshErr.Error()
	}
	if e.cause != nil {
		return e.cause.Error()
	}
	return ""
}

func (e *meshkitWrappedError) Unwrap() error {
	return e.cause
}

func (e *meshkitWrappedError) As(target interface{}) bool {
	if e.meshErr != nil && stdErrors.As(e.meshErr, target) {
		return true
	}
	if e.cause != nil && stdErrors.As(e.cause, target) {
		return true
	}
	return false
}

// ErrAcquireTokenFileLock is returned when the Windows per-destination cross-process
// mutex protecting the token file cannot be acquired within the timeout period.
// The underlying OS error is preserved so callers can inspect it with errors.Is / errors.As.
func ErrAcquireTokenFileLock(err error) error {
	errMsg := "unknown lock acquisition error"
	if err != nil {
		errMsg = err.Error()
	}
	meshErr := errors.New(ErrAcquireTokenFileLockCode, errors.Alert,
		[]string{"Failed to acquire token file lock"},
		[]string{errMsg},
		[]string{"Another process may be holding the token file lock longer than expected", "The named mutex may be inaccessible"},
		[]string{"Retry the operation", "Run `mesheryctl system login` to re-authenticate"})
	return &meshkitWrappedError{meshErr: meshErr, cause: err}
}

// ErrReplaceTokenFile is returned when the atomic handle-based rename that installs
// the written token file fails. The underlying OS error is preserved so callers
// can inspect it with errors.Is / errors.As.
func ErrReplaceTokenFile(err error) error {
	errMsg := "unknown replacement error"
	if err != nil {
		errMsg = err.Error()
	}
	meshErr := errors.New(ErrReplaceTokenFileCode, errors.Alert,
		[]string{"Failed to replace token file"},
		[]string{errMsg},
		[]string{"The destination path may be locked by another process", "The filesystem may not support atomic rename"},
		[]string{"Retry the operation", "Run `mesheryctl system login` to re-authenticate"})
	return &meshkitWrappedError{meshErr: meshErr, cause: err}
}

// ErrVerifyTokenFileACL is returned when the Windows token file DACL verification fails.
// It preserves the token file path, access masks, and underlying cause.
func ErrVerifyTokenFileACL(path string, actualMask, expectedMask uint32, err error) error {
	errMsg := "token file ACL verification failed"
	if err != nil {
		errMsg = err.Error()
	}
	details := fmt.Sprintf("Token file %q ACL verification failed: %s", path, errMsg)
	if actualMask != 0 || expectedMask != 0 {
		details = fmt.Sprintf("%s (actual access mask: %#x, expected access mask: %#x)", details, actualMask, expectedMask)
	}

	meshErr := errors.New(ErrVerifyTokenFileACLCode, errors.Alert,
		[]string{"Failed to verify token file ACL restrictions"},
		[]string{details},
		[]string{"The token file access control list may have been modified by another process", "The token file may inherit insecure permissions from its parent directory"},
		[]string{"Retry the operation", "Ensure the directory containing the token file is secure", "Run `mesheryctl system login` to re-authenticate"})
	return &meshkitWrappedError{meshErr: meshErr, cause: err}
}
