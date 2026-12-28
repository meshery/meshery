package display

import (
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/stretchr/testify/require"
)

func TestSavePreservesExistingOutputAfterShortWrite(t *testing.T) {
	const childFormat = "MESHERY_TEST_SHORT_WRITE_FORMAT"
	if format := os.Getenv(childFormat); format != "" {
		utils.SetupMeshkitLoggerTesting(t, false)
		signal.Ignore(syscall.SIGXFSZ)
		require.NoError(t, syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: 32, Max: 32}))
		item := testStruct{Name: "replacement", Content: strings.Repeat("x", 4096)}
		formats := OutputFormatterFactory[testStruct]{}
		formatter, err := formats.New(format, item)
		require.NoError(t, err)
		factory := OutputFormatterSaverFactory[testStruct]{}
		saver, err := factory.New(format, formatter)
		require.NoError(t, err)
		err = saver.WithFilePath("result." + format).Save()
		require.Error(t, err)
		require.Contains(t, err.Error(), syscall.EFBIG.Error())
		return
	}
	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			dir := t.TempDir()
			name := "result." + format
			path := filepath.Join(dir, name)
			original := []byte("{\"name\":\"original\"}\n")
			require.NoError(t, os.WriteFile(path, original, 0600))
			cmd := exec.Command(os.Args[0], "-test.run=^TestSavePreservesExistingOutputAfterShortWrite$")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), childFormat+"="+format)
			out, err := cmd.CombinedOutput()
			require.NoError(t, err, "%s", out)
			got, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, original, got)
			entries, err := os.ReadDir(dir)
			require.NoError(t, err)
			require.Len(t, entries, 1)
		})
	}
}
