package registry

import (
	stderrors "errors"
	"testing"

	meshkiterrors "github.com/meshery/meshkit/errors"
	meshkitutils "github.com/meshery/meshkit/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
)

// notJSONCredential is valid base64 for "not-json", so the credential decodes
// but is not a service account key.
const notJSONCredential = "bm90LWpzb24="

// assertCredentialErrorPassedThrough checks that a rejected spreadsheet
// credential is reported with a coded error that keeps the reason NewSheetSRV
// gave for rejecting it, along with how to encode the credential.
func assertCredentialErrorPassedThrough(t *testing.T, err error) {
	t.Helper()

	require.Error(t, err)
	assert.Equal(t, ErrSheetCredentialCode, meshkiterrors.GetCode(err))
	assert.Contains(t, meshkiterrors.GetLDescription(err), "invalid character", "the reason the credential was rejected is missing")
	assert.Contains(t, meshkiterrors.GetRemedy(err), "base64")
}

func TestErrSheetCredentialKeepsTheCause(t *testing.T) {
	_, sheetErr := meshkitutils.NewSheetSRV(notJSONCredential)
	require.Error(t, sheetErr)
	assertCredentialErrorPassedThrough(t, ErrSheetCredential(sheetErr))

	plain := ErrSheetCredential(stderrors.New("boom"))
	assert.Equal(t, "boom", meshkiterrors.GetLDescription(plain))
}

func TestPublishCmdReportsWhyTheCredentialWasRejected(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)

	err := publishCmd.RunE(publishCmd, []string{"website", notJSONCredential, "some-id", "models", "imgs"})
	assertCredentialErrorPassedThrough(t, err)
}
