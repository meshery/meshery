package outputfile

import (
	"os"
	"path/filepath"
	"testing"

	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/require"
)

func TestArchiveSaveKeepsMeshkitError(t *testing.T) {
	meshkitErr := meshkiterrors.NewV2("meshkit-0000", meshkiterrors.Alert, nil, nil, nil, nil, nil)
	err := Save(filepath.Join(t.TempDir(), "archive"), 0o600, func(*os.File) error {
		return meshkitErr
	})
	require.Same(t, meshkitErr, err)
}
