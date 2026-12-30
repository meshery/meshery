package design

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// localReadError returns the error os.ReadFile gives for path, so tests
// expect the platform's own wording rather than a hard-coded string.
func localReadError(t *testing.T, path string) error {
	t.Helper()
	_, err := os.ReadFile(path)
	require.Error(t, err)
	return err
}

func TestReadLocalDesignFile(t *testing.T) {
	dir := t.TempDir()

	t.Run("readable file returns its content", func(t *testing.T) {
		path := filepath.Join(dir, "design.yaml")
		require.NoError(t, os.WriteFile(path, []byte("name: d\n"), 0o600))
		content, err := readLocalDesignFile(path)
		require.NoError(t, err)
		assert.Equal(t, "name: d\n", string(content))
	})

	t.Run("missing file keeps the invalid path message", func(t *testing.T) {
		path := filepath.Join(dir, "missing.yaml")
		_, err := readLocalDesignFile(path)
		utils.AssertMeshkitErrorsEqual(t, err, utils.ErrFileRead(fmt.Errorf(errInvalidPathMsg, path)))
	})

	t.Run("directory reports the real cause", func(t *testing.T) {
		_, err := readLocalDesignFile(dir)
		utils.AssertMeshkitErrorsEqual(t, err, utils.ErrFileRead(localReadError(t, dir)))
		assert.NotContains(t, errors.GetLDescription(err), "is invalid")
	})

	t.Run("unreadable file reports the real cause", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("file mode permissions are not enforced here")
		}
		path := filepath.Join(dir, "locked.yaml")
		require.NoError(t, os.WriteFile(path, []byte("name: d\n"), 0o600))
		require.NoError(t, os.Chmod(path, 0o000))
		t.Cleanup(func() { _ = os.Chmod(path, 0o600) })

		_, err := readLocalDesignFile(path)
		utils.AssertMeshkitErrorsEqual(t, err, utils.ErrFileRead(localReadError(t, path)))
		assert.Contains(t, errors.GetLDescription(err), "permission denied")
	})
}
