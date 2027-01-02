package system

import (
	"fmt"
	"testing"

	"github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/assert"
)

func TestErrHealthCheckFailedSeparatesCause(t *testing.T) {
	err := ErrHealthCheckFailed(fmt.Errorf("valid context is not available in meshconfig"))

	assert.Equal(t, "Failed to initialize healthchecker: valid context is not available in meshconfig", errors.GetLDescription(err))
}

// MeshKit joins the strings of each field with ".", so a sentence split
// around a value renders as "The platform .foo. is not supported".
func TestErrorSentencesAreNotSplit(t *testing.T) {
	platformErr := ErrUnsupportedPlatform("foo", "/tmp/config.yaml")
	assert.Equal(t, "The platform is not supported for the deployment of Meshery. Platform: foo", errors.GetCause(platformErr))
	assert.Contains(t, errors.GetRemedy(platformErr), "Use `docker` or `kubernetes` as the platform. If you passed `--platform`, correct its value. Otherwise, set `platform` in your meshconfig")
	assert.Contains(t, errors.GetRemedy(platformErr), "`mesheryctl system context view`. Meshconfig: /tmp/config.yaml")

	manifestErr := ErrApplyManifest(fmt.Errorf("boom"), false, true)
	assert.Equal(t, "Error applying manifest. Update: true, delete: false", errors.GetSDescription(manifestErr))

	operatorErr := ErrApplyOperatorManifest(fmt.Errorf("boom"), true, false)
	assert.Equal(t, "Error applying operator manifests. Update: false, delete: true", errors.GetSDescription(operatorErr))

	dirErr := ErrCreateDir(fmt.Errorf("boom"), "/tmp/meshery")
	assert.Equal(t, "Error creating directory. Path: /tmp/meshery", errors.GetSDescription(dirErr))

	composeErr := ErrUnmarshalDockerCompose(fmt.Errorf("boom"), "/tmp/meshery.yaml")
	assert.Equal(t, "Error processing JSON response from Meshery Server. File: /tmp/meshery.yaml", errors.GetSDescription(composeErr))

	clientErr := ErrCreatingDockerClient(fmt.Errorf("boom"))
	assert.Equal(t, "Error occurred while creating Docker client from config file. Cause: boom", errors.GetLDescription(clientErr))
}

func TestErrMesheryContainerStoppedNamesTheExitCode(t *testing.T) {
	err := ErrMesheryContainerStopped(137)

	assert.Equal(t, ErrMesheryContainerStoppedCode, errors.GetCode(err))
	assert.Equal(t, "The Meshery container stopped while starting. Exit code: 137", errors.GetLDescription(err))
}

// The port-forward errors put the cause after their description, and their
// causes and remediations do not run together.
func TestPortForwardErrorsKeepPartsApart(t *testing.T) {
	cause := fmt.Errorf("pods \"meshery\" not found")

	initErr := ErrInitPortForward(cause)
	assert.Equal(t, `Failed to create new Port Forward instance: pods "meshery" not found`, errors.GetLDescription(initErr))

	runErr := ErrRunPortForward(cause)
	assert.Equal(t, `Error running port-forward for Meshery: pods "meshery" not found`, errors.GetLDescription(runErr))
	assert.Equal(t, "Meshery pod is not in running phase. mesheryctl can't connect to kubernetes with client-go", errors.GetCause(runErr))
	assert.Equal(t, "Make sure Meshery pod exists and is in running state. Check if mesheryctl is connected to kubernetes with `mesheryctl system check`", errors.GetRemedy(runErr))

	portErr := ErrFailedGetEphemeralPort(cause)
	assert.Equal(t, `Failed to start port-forwarding: pods "meshery" not found`, errors.GetLDescription(portErr))
	assert.Equal(t, "Ensure your Meshery Server is running. Ensure mesheryctl is connected to kubernetes cluster with `mesheryctl system check`", errors.GetRemedy(portErr))
}

func TestErrCreateDirHasCauseAndRemedy(t *testing.T) {
	err := ErrCreateDir(fmt.Errorf("boom"), "/tmp/meshery")

	assert.NotEmpty(t, errors.GetCause(err))
	assert.NotEmpty(t, errors.GetRemedy(err))
}
