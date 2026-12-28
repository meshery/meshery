package outputfile

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestCreateModelArchiveTempFileMode checks the temporary file has its mode from the moment it
// is created. Permissions are checked when a file is opened, so a file created wider and narrowed
// afterwards stays readable through a descriptor opened in between.
func TestCreateModelArchiveTempFileMode(t *testing.T) {
	reference := filepath.Join(t.TempDir(), "reference.tar")
	f, err := os.Create(reference)
	require.NoError(t, err)
	require.NoError(t, f.Close())
	referenceInfo, err := os.Stat(reference)
	require.NoError(t, err)

	tests := []struct {
		Name         string
		Mode         os.FileMode
		ExpectedMode os.FileMode
	}{
		{
			Name:         "given mode 0666 when creating the temporary file then it gets the os.Create mode",
			Mode:         0o666,
			ExpectedMode: referenceInfo.Mode().Perm(),
		},
		{
			Name:         "given mode 0600 when creating the temporary file then it is created at 0600",
			Mode:         0o600,
			ExpectedMode: 0o600,
		},
	}

	for _, tc := range tests {
		t.Run(tc.Name, func(t *testing.T) {
			if tc.Mode != 0o666 && runtime.GOOS == "windows" {
				t.Skip("Windows file modes only carry the read-only flag")
			}
			dir := t.TempDir()

			file, err := createModelArchiveTempFile(filepath.Join(dir, "demo.tar"), tc.Mode)

			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, file.Close()) })
			path := file.Name()
			info, err := os.Stat(path)
			require.NoError(t, err)
			require.Equal(t, tc.ExpectedMode, info.Mode().Perm())
			if noCGOArchiveDarwin {
				require.Equal(t, dir, filepath.Dir(path))
				require.True(t, strings.HasPrefix(filepath.Base(path), ".meshery-"))
			} else {
				require.Equal(t, dir, filepath.Dir(filepath.Dir(path)))
				require.True(t, strings.HasPrefix(filepath.Base(filepath.Dir(path)), ".meshery-"), "temporary file must be hidden: %s", path)
			}
		})
	}
}
