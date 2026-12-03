package perf

import (
	"fmt"
	"strings"

	"github.com/meshery/meshkit/errors"
)

// Please reference the following before contributing an error code:
// https://docs.meshery.io/project/contributing/contributing-error
// https://github.com/meshery/meshkit/blob/master/errors/errors.go
const (
	ErrReadFilepathCode             = "mesheryctl-1040"
	ErrNoProfileNameCode            = "mesheryctl-1041"
	ErrNoTestURLCode                = "mesheryctl-1042"
	ErrNotValidURLCode              = "mesheryctl-1043"
	ErrFailMarshalCode              = "mesheryctl-1044"
	ErrFailUnmarshalCode            = "mesheryctl-1045"
	ErrNoProfileFoundCode           = "mesheryctl-1046"
	ErrInvalidOutputChoiceCode      = "mesheryctl-1047"
	ErrUnauthenticatedCode          = "mesheryctl-1048"
	ErrFailUnmarshalFileCode        = "mesheryctl-1049"
	ErrInvalidTestConfigFileCode    = "mesheryctl-1050"
	ErrArgumentOverflowCode         = "mesheryctl-1051"
	ErrInvalidJSONFileCode          = "mesheryctl-1052"
	ErrHealthCheckerCode            = "mesheryctl-1053"
	ErrPerformanceProfileResultCode = "mesheryctl-1054"
	ErrUserPromptCode               = "mesheryctl-1160"
	ErrConvertConcurrentRequestCode = "mesheryctl-1161"
	ErrConvertQPSCode               = "mesheryctl-1162"
	ErrPerfProfileServerCode        = "mesheryctl-1245"
	ErrProfileTraversalCode         = "mesheryctl-1265"
	ErrAmbiguousProfileCode         = "mesheryctl-1278"
)

func ErrReadFilepath(err error) error {
	return errors.New(ErrReadFilepathCode, errors.Alert,
		[]string{"Unable to read file"},
		[]string{err.Error()},
		[]string{"The provided file is not present or has an invalid path"},
		[]string{"Provide a valid file path", formatErrorWithReference()})
}

func ErrNoProfileName() error {
	return errors.New(ErrNoProfileNameCode, errors.Alert,
		[]string{"No profile name"},
		[]string{"No profile name provided"},
		[]string{"No profile name provided to perform test"},
		[]string{"Provide a profile-name", formatErrorWithReference()})
}

func ErrNoTestURL() error {
	return errors.New(ErrNoTestURLCode, errors.Alert,
		[]string{"No URL"},
		[]string{"Unable to get URL for performing test"},
		[]string{"No URL provided for performing tests"},
		[]string{"Provide a test URL", formatErrorWithReference()})
}

func ErrNotValidURL() error {
	return errors.New(ErrNotValidURLCode, errors.Alert,
		[]string{"Invalid URL"},
		[]string{"Invalid URL for performing test"},
		[]string{"Invalid test URL provided"},
		[]string{"Input a valid test URL", formatErrorWithReference()})
}

func ErrFailMarshal(err error) error {
	return errors.New(ErrFailMarshalCode, errors.Alert,
		[]string{"Unable to convert JSON object."},
		[]string{err.Error()},
		[]string{"Invalid JSON Format"},
		[]string{"Check the data structure you are providing for marshalling", formatErrorWithReference()})
}

func ErrFailUnmarshal(err error) error {
	return errors.New(ErrFailUnmarshalCode, errors.Alert,
		[]string{"Error unmarshalling response"},
		[]string{"Failed to unmarshal response body", err.Error()},
		[]string{"The JSON format from the response body is not valid."},
		[]string{"Ensure a valid JSON is provided for processing.", formatErrorWithReference()})
}

func ErrNoProfileFound() error {
	return errors.New(ErrNoProfileFoundCode, errors.Alert,
		[]string{"No profile found"},
		[]string{"No profile found with given name"},
		[]string{"Invalid profile name or no profile name provided"},
		[]string{"Ensure a valid profile name is inputted. See https://docs.meshery.io/reference/mesheryctl/perf/apply for more details"})
}

func ErrInvalidOutputChoice() error {
	return errors.New(ErrInvalidOutputChoiceCode, errors.Alert,
		[]string{"Invalid output format choice"},
		[]string{"Output format choice is invalid, use [json|yaml]"},
		[]string{"Invalid JSON or YAML content"},
		[]string{"Check the JSON or YAML structure.", formatErrorWithReference()})
}

func ErrFailUnmarshalFile(err error) error {
	return errors.New(ErrFailUnmarshalFileCode, errors.Alert,
		[]string{"Failed to unmarshal configuration file"},
		[]string{err.Error()},
		[]string{"Unable to convert JSON format from yml file"},
		[]string{"Ensure a valid data is provided in your yml file", formatErrorWithReference()})
}

func ErrInvalidTestConfigFile() error {
	return errors.New(ErrInvalidTestConfigFileCode,
		errors.Alert,
		[]string{"Invalid config file"},
		[]string{"Invalid test configuration file"},
		[]string{"The test configuration is outdated or incorrect"},
		[]string{"See https://docs.meshery.io/guides/performance-management#running-performance-benchmarks-through-mesheryctl for a valid configuration file"})
}

func formatErrorWithReference() string {
	baseURL := "https://docs.meshery.io/reference/mesheryctl/perf"
	switch cmdUsed {
	case "apply":
		return fmt.Sprintf("\nSee %s for usage details\n", baseURL+"/apply")
	case "profile":
		return fmt.Sprintf("\nSee %s for usage details\n", baseURL+"/profile")
	case "result":
		return fmt.Sprintf("\nSee %s for usage details\n", baseURL+"/result")
	}
	return fmt.Sprintf("\nSee %s for usage details\n", baseURL)
}

func ErrorArgumentOverflow() error {
	return errors.New(ErrArgumentOverflowCode,
		errors.Alert,
		[]string{"Invalid arguments"},
		[]string{"Invalid number of arguments"},
		[]string{"Too many arguments passed"},
		[]string{"Use `mesheryctl perf --help` to display usage guide.", formatErrorWithReference()})
}

func ErrInvalidJSONFile() error {
	return errors.New(ErrInvalidJSONFileCode, errors.Alert,
		[]string{"Invalid JSON"},
		[]string{"Unable to create perf profile"},
		[]string{"Invalid JSON passed as options in file"},
		[]string{"Provide a valid JSON object", formatErrorWithReference()})
}

func ErrHealthChecker(err error) error {
	return errors.New(ErrHealthCheckerCode,
		errors.Alert,
		[]string{"Healthchecks Failed"},
		[]string{err.Error()},
		[]string{"Failed to initialize healthchecker"},
		[]string{"Ensure Mesheryctl is running and has the right configurations. See https://docs.meshery.io/reference/mesheryctl/system/check for checking Meshery components"})
}

func ErrPerformanceProfileResult(err error) error {
	return errors.New(ErrPerformanceProfileResultCode, errors.Alert,
		[]string{"Error displaying performance"},
		[]string{"Unable to display performance Profile: " + err.Error()},
		[]string{"Failed to fetch results for a specific profile"},
		[]string{"Check your network connection and ensure Meshery is running .", formatErrorWithReference()})
}

func ErrUserPrompt(err error) error {
	return errors.New(ErrUserPromptCode, errors.Alert,
		[]string{"Prompt failed"},
		[]string{err.Error()},
		[]string{"User prompt was interrupted or failed to get input"},
		[]string{"Try running the command again and complete the selection", formatErrorWithReference()})
}

func ErrConvertConcurrentRequest() error {
	return errors.New(ErrConvertConcurrentRequestCode, errors.Alert,
		[]string{"Failed to convert concurrent-request"},
		[]string{"Invalid concurrent-request value provided"},
		[]string{"The concurrent-request flag value is not a valid integer"},
		[]string{"Provide a valid integer value for concurrent-request", formatErrorWithReference()})
}

func ErrConvertQPS() error {
	return errors.New(ErrConvertQPSCode, errors.Alert,
		[]string{"Failed to convert qps"},
		[]string{"Invalid qps value provided"},
		[]string{"The qps flag value is not a valid integer"},
		[]string{"Provide a valid integer value for qps", formatErrorWithReference()})
}

func ErrPerfProfileServer(err error) error {
	return errors.New(ErrPerfProfileServerCode, errors.Alert,
		[]string{"Server error while saving performance profile"},
		[]string{err.Error()},
		[]string{"Provider Database could be down or not reachable"},
		[]string{"Make sure provider is up and reachable", formatErrorWithReference()})
}

func ErrProfileTraversal() error {
	return errors.New(ErrProfileTraversalCode, errors.Alert,
		[]string{"Unable to complete performance profile lookup"},
		[]string{"The matching performance profile pages changed or were inconsistent during lookup"},
		[]string{"Profiles were added, deleted, or reordered during lookup, or the provider returned inconsistent pagination data"},
		[]string{"Rerun the command to refresh the matching profile list", formatErrorWithReference()})
}

func ErrAmbiguousProfile(profileName string, ids []string) error {
	return errors.New(ErrAmbiguousProfileCode, errors.Alert,
		[]string{"Multiple performance profiles found"},
		[]string{fmt.Sprintf("%d performance profiles are named %q (IDs: %s), and interactive selection is unavailable when --yes is set or no terminal is attached", len(ids), profileName, strings.Join(ids, ", "))},
		[]string{"Multiple saved performance profiles share the same name"},
		[]string{"Re-run with --profile-id <id> using one of the matching profile IDs", "Run interactively without --yes to select a profile", formatErrorWithReference()})
}
