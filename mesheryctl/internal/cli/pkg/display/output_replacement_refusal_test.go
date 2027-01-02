//go:build (darwin && !cgo) || freebsd || openbsd || netbsd || dragonfly || aix || solaris

package display

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/stretchr/testify/require"
)

func TestSavePreservesOutputWhenACLInspectionIsUnavailable(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)
	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "output."+format)
			original := []byte("original")
			require.NoError(t, os.WriteFile(path, original, 0600))
			formats := OutputFormatterFactory[testStruct]{}
			formatter, err := formats.New(format, data)
			require.NoError(t, err)
			factory := OutputFormatterSaverFactory[testStruct]{}
			saver, err := factory.New(format, formatter)
			require.NoError(t, err)
			require.ErrorContains(t, saver.WithFilePath(path).Save(), "ACL")
			got, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, original, got)
		})
	}
}
