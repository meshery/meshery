package model

import (
	"fmt"

	goerrors "errors"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshkit/errors"
)

const (
	ErrExportModelCode                  = "mesheryctl-1127"
	ErrTemplateFileNotPresentCode       = "mesheryctl-1131"
	ErrModelUnsupportedOutputFormatCode = "mesheryctl-1146"
	ErrModelInitCode                    = "mesheryctl-1148"
	ErrModelUnsupportedVersionCode      = "mesheryctl-1149"
	ErrModelBuildCode                   = "mesheryctl-1151"
	ErrDeleteModelCode                  = "mesheryctl-1200"
	ErrModelNotFoundCode                = "mesheryctl-1254"
	ErrModelBuildImageCode              = "mesheryctl-1287"
	ErrModelArchiveSaveCode             = "mesheryctl-1288"
	ErrModelSourceReadCode              = "mesheryctl-1289"

	// Error Constants
	errBuildUsage                    = "Usage:\nmesheryctl model build [model-name]\nor\nmesheryctl model build [model-name]/[model-version]\n\nRun 'mesheryctl model build --help' to see detailed help message"
	errBuildFolderNotFound           = "\nfolder %s does not exist"
	errBuildFolderNotDirectory       = "\nfolder %s is not a directory"
	errBuildMultiVersionNotSupported = "\nCommand does not support multiple versions build under one image\nVersions found: %s\nSpecify the version to build as [model-name]/[model-version]"
	errBuildNoVersionFound           = "\nno version directory containing a model definition (model.json or model.yaml) found in %s"
	errBuildModelPathAsVersion       = "\n%s is a path to a model directory, not [model-name]/[model-version]\nTo build model %s, pass its parent directory with --path:\nmesheryctl model build %s --path %s"

	errInitOneArg       = "model init requires one argument: 'Model name' using kebab-cased (eg. model-name, aws-model-name)"
	errInitFolderExists = "folder %s exists, please specify different model name or version"

	errSearchUsage     = "Usage: mesheryctl model search [query-text]\nRun 'mesheryctl model search --help' to see detailed help message"
	errSearchModelName = "Please provide a model name. " + errSearchUsage

	errInvalidArg = "only one argument must be provided and needs to be enclosed by double quotes if it contains spaces (eg. \"model name\", modelName)"

	errDeleteInvalidArg = "[ model-id | model-name ] is required\n\nUsage: mesheryctl model delete [model-id | model-name]\nRun 'mesheryctl model delete --help' to see detailed help message"

	errGenerateUsageMsg = "Usage: mesheryctl model generate [ file | filePath | URL ] path\nRun 'mesheryctl model generate --help' to see detailed help message"
	errImportUsageMsg   = "Usage: mesheryctl model import [ file | filePath | URL ]\nRun 'mesheryctl model import --help' to see detailed help message"

	errGenerateMissingArgsMsg = "either --file flag, a URL or a path as argument must be specified\n\n%s"
)

func ErrExportModel(err error, name string) error {
	return errors.New(ErrExportModelCode, errors.Fatal, []string{"Error exporting model"}, []string{fmt.Sprintf("Given model with name: %s could not be exported: %s", name, err)}, []string{"Model may not be present in the registry"}, []string{"Ensure that there are no typos in the model name"})
}

func ErrTemplateFileNotPresent() error {
	return errors.New(ErrTemplateFileNotPresentCode, errors.Fatal, []string{"error no template file provided"}, []string{"no template file is provided while using url for importing a model "}, []string{"template file not present"}, []string{"ensure that the template file is present in the given path"})
}

func ErrModelUnsupportedOutputFormat(message string) error {
	return errors.New(ErrModelUnsupportedOutputFormatCode, errors.Fatal, []string{"Error viewing model"}, []string{message}, []string{"Output format not supported"}, []string{"Ensure giving a valid format"})
}

func ErrModelUnsupportedVersion(message string) error {
	return errors.New(ErrModelUnsupportedVersionCode, errors.Fatal, []string{"Error in model version format"}, []string{message}, []string{"Version format not supported"}, []string{"Ensure giving a semver version format"})
}

func ErrModelInitFromString(message string) error {
	return errors.New(ErrModelInitCode, errors.Fatal, []string{"Error model init"}, []string{message}, []string{"Error during run of model init command"}, []string{"Ensure passing all params according to the command description"})
}

func ErrModelInit(err error) error {
	return ErrModelInitFromString(err.Error())
}

func ErrModelBuildFromStrings(message ...string) error {
	errs := make([]error, 0, len(message))
	for _, m := range message {
		errs = append(errs, goerrors.New(m))
	}
	return ErrModelBuild(goerrors.Join(errs...))
}

func ErrModelBuild(err error) error {
	return errors.New(ErrModelBuildCode, errors.Fatal, []string{"Error model build"}, []string{err.Error()}, []string{"Error during run of model build command"}, []string{"Ensure passing all params according to the command description"})
}

// ErrModelSourceRead reports that model build could not read the model folder, or could not
// stage its files for packaging. err is kept in the long description, so details such as
// "permission denied" are shown.
func ErrModelSourceRead(err error) error {
	return errors.New(ErrModelSourceReadCode, errors.Fatal,
		[]string{"Unable to read the model files"},
		[]string{fmt.Sprintf("Unable to read or stage the model files for model build: %s", err)},
		[]string{"The model folder or a file in it cannot be read, the model folder holds a file that is not a regular file, directory or symlink (such as a socket or named pipe), or the temporary directory is not writable"},
		[]string{"Check that the model folder and everything in it is readable and holds only regular files, directories and symlinks, and that the temporary directory (TMPDIR) is writable and has free disk space"})
}

// ErrModelBuildImage reports that model build could not package the model files into an OCI
// image for a reason that is not already a MeshKit error. err is kept in the long description.
func ErrModelBuildImage(err error) error {
	return errors.New(ErrModelBuildImageCode, errors.Fatal,
		[]string{"Unable to build the model image"},
		[]string{fmt.Sprintf("Unable to package the model files into an OCI image: %s", err)},
		[]string{"The model files could not be packaged into an image layer"},
		[]string{"Check that the model files are readable and that the temporary directory (TMPDIR) is writable and has free disk space"})
}

// ErrModelArchiveSave reports that model build could not write the OCI archive at archivePath.
// The long description keeps the cause of err, such as "permission denied" or "file too large",
// and the step that failed, but names archivePath rather than the hidden temporary file.
func ErrModelArchiveSave(err error, archivePath string) error {
	return errors.New(ErrModelArchiveSaveCode, errors.Fatal,
		[]string{"Unable to save the model archive"},
		[]string{fmt.Sprintf("Unable to save the model archive %s: %s", archivePath, describeArchiveSaveError(err))},
		[]string{"The output directory or an existing archive is not writable, there is not enough free disk space, or the file size limit was reached"},
		[]string{"Check that the output directory and any existing archive are writable and that there is free disk space"})
}

func ErrDeleteModel(err error, nameOrID string) error {
	if errors.GetCode(err) == utils.ErrInactiveTokenCode {
		return err
	}
	return errors.New(ErrDeleteModelCode, errors.Alert,
		[]string{"Failed to delete model"},
		[]string{fmt.Sprintf("Failed to delete model with name or ID '%s': %s", nameOrID, err.Error())},
		[]string{"The specified model name or ID may not exist"},
		[]string{"Verify the model name or ID using 'mesheryctl model list' and try again"})
}

func ErrModelNotFound(modelName string) error {
	return errors.New(ErrModelNotFoundCode, errors.Alert,
		[]string{"Selected model not found"},
		[]string{fmt.Sprintf("The model %q provided via --model was not found in the CSV input", modelName)},
		[]string{"The model name does not match any entry in the CSV's \"model\" column, or contains a typo"},
		[]string{"Check the model name against the \"model\" column in your Models CSV, or omit --model to generate all eligible models"})
}
