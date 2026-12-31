package registry

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/meshery/meshkit/errors"
)

var (
	ErrGenerateModelCode         = "mesheryctl-1055"
	ErrGenerateComponentCode     = "mesheryctl-1056"
	ErrUpdateModelCode           = "mesheryctl-1057"
	ErrUpdateComponentCode       = "mesheryctl-1058"
	ErrUpdateRegistryCode        = "mesheryctl-1059"
	ErrParsingSheetCode          = "mesheryctl-1128"
	ErrGenerationTimeoutCode     = "mesheryctl-1129"
	ErrParsingRelationshipCode   = "mesheryctl-1130"
	ErrModelGenerationFailedCode = "mesheryctl-1159"
	ErrPublishCode               = "mesheryctl-1233"
	ErrPurgeInvalidRetainCode    = "mesheryctl-1249"
	ErrPurgeReadModelsDirCode    = "mesheryctl-1250"
	ErrPurgeRemoveCode           = "mesheryctl-1251"
	ErrPurgeUnsafePathCode       = "mesheryctl-1252"
	ErrRegistryInitCode          = "mesheryctl-1277"
	ErrGeneratePrerequisitesCode = "mesheryctl-1278"
	ErrSheetCredentialCode       = "mesheryctl-1290"
	ErrReadModelVersionsCode     = "mesheryctl-1308"
	ErrReadModelFilesCode        = "mesheryctl-1309"
	ErrWriteRelationshipsCode    = "mesheryctl-1310"
	ErrInheritRelationshipsCode  = "mesheryctl-1311"
)

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func ErrGeneratePrerequisites(err error, cause string) error {
	meshErr := errors.New(ErrGeneratePrerequisitesCode, errors.Alert,
		[]string{"Prerequisite check failed for registry generate"},
		[]string{errString(err)},
		[]string{"Prerequisites to run registry generate were not met"},
		[]string{
			"Ensure the command is executed from the root of a cloned fork of https://github.com/meshery/meshery",
			"Check your git remote configuration with 'git remote -v'",
			"Navigate to the root directory of your Meshery fork before running this command",
		})
	if cause != "" {
		meshErr.ProbableCause = []string{cause}
	}
	return meshErr
}

func ErrUpdateRegistry(err error, path string) error {
	return errors.New(ErrUpdateRegistryCode, errors.Alert, []string{"error updating registry at ", path}, []string{errString(err)}, []string{"Provided spreadsheet ID is incorrect", "Provided credential is incorrect"}, []string{"Ensure correct spreadsheet ID is provided", "Ensure correct credential is used"})
}

func ErrGenerateModel(err error, modelName string) error {
	return errors.New(ErrGenerateModelCode, errors.Alert, []string{fmt.Sprintf("error generating model: %s", modelName)}, []string{fmt.Sprintf("Error generating model: %s\n %s", modelName, errString(err))}, []string{"Registrant used for the model is not supported", "Verify the model's source URL.", "Failed to create a local directory in the filesystem for this model."}, []string{"Ensure that each kind of registrant used is a supported kind.", "Ensure correct model source URL is provided and properly formatted.", "Ensure sufficient permissions to allow creation of model directory."})
}

func ErrGenerateComponent(err error, modelName, compName string) error {
	return errors.New(ErrGenerateComponentCode, errors.Alert, []string{"Error generating component", fmt.Sprintf("component %s of model %s", compName, modelName)}, []string{errString(err)}, []string{}, []string{})
}

func ErrUpdateModel(err error, modelName string) error {
	return errors.New(ErrUpdateModelCode, errors.Alert, []string{"error updating model ", modelName}, []string{errString(err)}, []string{"Model does not exist"}, []string{"Ensure existence of model, check for typo in model name"})
}

func ErrUpdateComponent(err error, modelName, compName string) error {
	return errors.New(ErrUpdateComponentCode, errors.Alert, []string{fmt.Sprintf("error updating component %s of model %s ", compName, modelName)}, []string{errString(err)}, []string{"Component does not exist", "Component definition is corrupted"}, []string{"Ensure existence of component, check for typo in component name", "Regenerate corrupted component"})
}

func ErrParsingSheet(err error, obj string) error {
	return errors.New(ErrParsingSheetCode, errors.Alert, []string{fmt.Sprintf("error parsing %s sheet", obj)}, []string{fmt.Sprintf("while parsing the %s sheet encountered an error: %s", obj, errString(err))}, []string{"The provided sheet id might be incorrect", fmt.Sprintf("Sheet: %s", obj)}, []string{"ensure the sheet id is correct"})
}

func ErrGenerationTimeout(duration time.Duration) error {
	return errors.New(ErrGenerationTimeoutCode, errors.Alert, []string{fmt.Sprintf("model generation timed out after %v", duration)}, []string{fmt.Sprintf("The model generation process exceeded the maximum allowed time of %v", duration)}, []string{"The model source may be unresponsive", "Network connectivity issues", "Large number of components to generate"}, []string{"Try generating a specific model using --model flag", "Check network connectivity", "Review the generation logs for problematic models"})
}

func ErrParsingRelationship(err error, modelName string) error {
	return errors.New(ErrParsingRelationshipCode, errors.Alert, []string{fmt.Sprintf("error parsing relationships for model: %s", modelName)}, []string{errString(err)}, []string{"Invalid relationship definition format", "Missing required relationship fields", "Malformed selector in relationship"}, []string{"Verify the relationship CSV format", "Check that all required fields are present", "Validate the selector JSON syntax"})
}

func ErrPublish(err error, system string) error {
	return errors.New(ErrPublishCode, errors.Alert, []string{fmt.Sprintf("error publishing to %s", system)}, []string{errString(err)}, []string{"Invalid system specified", "Publishing process encountered an error"}, []string{"Ensure a valid system is provided (remote-provider, website)", "Check the publishing configuration and try again"})
}

func ErrModelGenerationFailed(modelName string, err error) error {
	return errors.New(ErrModelGenerationFailedCode, errors.Alert, []string{fmt.Sprintf("failed to generate model: %s", modelName)}, []string{errString(err)}, []string{"Invalid model source URL", "Unsupported registrant type", "Network issues fetching model data"}, []string{"Verify the model's source URL is accessible", "Check the registrant type is supported", "Review network connectivity"})
}

func ErrPurgeInvalidRetain(retain int) error {
	return errors.New(ErrPurgeInvalidRetainCode, errors.Alert, []string{fmt.Sprintf("invalid --retain value: %d", retain)}, []string{"--retain must be a positive integer, but a value less than 1 was provided"}, []string{"A value less than 1 was passed to the --retain flag"}, []string{"Pass --retain with a value of 1 or greater"})
}

func ErrPurgeReadModelsDir(err error, path string) error {
	return errors.New(ErrPurgeReadModelsDirCode, errors.Alert, []string{fmt.Sprintf("error reading models directory: %s", path)}, []string{errString(err)}, []string{"The ./models directory is not readable", "Insufficient filesystem permissions"}, []string{"Ensure ./models exists and is readable", "Run mesheryctl registry purge from the root of a meshery/meshery fork"})
}

func ErrPurgeUnsafePath(path, modelsDir string) error {
	return errors.New(ErrPurgeUnsafePathCode, errors.Alert, []string{fmt.Sprintf("refusing to remove path outside of the models directory: %s", path)}, []string{fmt.Sprintf("%s does not resolve within %s, so it was left untouched", path, modelsDir)}, []string{"A model version directory name escapes the models directory", "The models directory layout was modified while the purge was running"}, []string{"Inspect the models directory for unexpected entries", "Re-run mesheryctl registry purge from the root of a meshery/meshery fork"})
}

func ErrPurgeRemove(err error, path string) error {
	return errors.New(ErrPurgeRemoveCode, errors.Alert, []string{fmt.Sprintf("error removing model version directory: %s", path)}, []string{errString(err)}, []string{"Insufficient filesystem permissions", "The directory is in use by another process"}, []string{"Ensure sufficient permissions to delete the directory", "Retry the purge after closing any process using the directory"})
}

// ErrRegistryInit is returned when `mesheryctl registry init` cannot scaffold a model source.
func ErrRegistryInit(err error) error {
	return errors.New(ErrRegistryInitCode, errors.Alert,
		[]string{"Unable to scaffold the model source"},
		[]string{err.Error()},
		[]string{"An invalid model name, flag value or source URL was provided", "A model-source.yaml already exists for this model", "The target directory cannot be written"},
		[]string{"Check the model name and flag values against `mesheryctl registry init --help`", "Pass --force to overwrite an existing model-source.yaml", "Ensure the target directory is writable"})
}

// ErrSheetCredential is returned when the Google Sheets credential given to
// `registry generate` or `registry publish` cannot be used. It keeps the reason
// the credential was rejected, which MeshKit's NewSheetSRV reports.
func ErrSheetCredential(err error) error {
	cause := errString(err)
	if _, ok := errors.Is(err); ok {
		cause = errors.GetLDescription(err)
	}
	return errors.New(ErrSheetCredentialCode, errors.Alert,
		[]string{"Invalid Google Sheets credential"},
		[]string{cause},
		[]string{"The credential is not a base64-encoded Google service account key", "The decoded service account key is not valid JSON or is missing fields"},
		[]string{"Pass the service account key JSON base64-encoded, for example \"$(base64 < service-account.json)\"", "Download a fresh key for the service account from the Google Cloud console"})
}

// ErrReadModelVersions is returned when the model or version directories under
// path cannot be listed, so new model versions cannot be found.
func ErrReadModelVersions(err error, path string) error {
	return errors.New(ErrReadModelVersionsCode, errors.Alert,
		[]string{"Unable to list model versions"},
		[]string{fmt.Sprintf("Unable to list the model versions in %q: %s", path, errString(err))},
		[]string{"The directory is not readable", "The models directory was modified while the command was running"},
		[]string{"Ensure the directory and everything in it is readable", "Remove the version directories created by the failed run, if any, then rerun the command"}).WithCause(err)
}

// ErrReadModelFiles is returned when a component or relationship definition, or
// the directory holding it, cannot be read or decoded. newVersionPath is the
// model version left incomplete, or empty if there is none.
func ErrReadModelFiles(err error, path, newVersionPath string) error {
	return errors.New(ErrReadModelFilesCode, errors.Alert,
		[]string{"Unable to read a model definition"},
		[]string{fmt.Sprintf("Unable to read %q: %s%s", path, errString(err), retryCarryForward(newVersionPath))},
		[]string{"The file or directory is not readable", "The file is not a valid component or relationship definition"},
		[]string{"Ensure the file or directory is readable", "Correct the definition, or remove it if it is not needed"}).WithCause(err)
}

// ErrWriteRelationships is returned when the relationships inherited by the
// model version in newVersionPath cannot be written to path.
func ErrWriteRelationships(err error, path, newVersionPath string) error {
	return errors.New(ErrWriteRelationshipsCode, errors.Alert,
		[]string{"Unable to write inherited relationships"},
		[]string{fmt.Sprintf("Unable to write %q: %s%s", path, errString(err), retryCarryForward(newVersionPath))},
		[]string{"Insufficient filesystem permissions", "There is not enough free disk space", "A file or directory with the same name already exists"},
		[]string{"Ensure the models directory is writable and has free disk space", "Remove any file or directory that is in the way"}).WithCause(err)
}

// ErrInheritRelationships is returned when the model version in newVersionPath
// did not inherit from failedVersions, whose own relationships are incomplete.
func ErrInheritRelationships(modelName string, failedVersions []string, newVersionPath string) error {
	return errors.New(ErrInheritRelationshipsCode, errors.Alert,
		[]string{"Relationships were not inherited from a failed model version"},
		[]string{fmt.Sprintf("%s %s did not inherit from %s, which failed%s", modelName, filepath.Base(newVersionPath), strings.Join(failedVersions, ", "), retryCarryForward(newVersionPath))},
		[]string{"The relationships of an older version generated in the same run could not be completed"},
		[]string{"Resolve the errors reported for the older version first"})
}

// retryCarryForward tells how to carry relationships to the model version in
// newVersionPath again. Only versions created by a run inherit relationships,
// so an incomplete one has to be removed first.
func retryCarryForward(newVersionPath string) string {
	if newVersionPath == "" {
		return ""
	}
	return fmt.Sprintf(". Once resolved, remove %q and rerun to retry", newVersionPath)
}
