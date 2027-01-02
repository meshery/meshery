package display

import (
	"fmt"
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
		var originalLimit syscall.Rlimit
		require.NoError(t, syscall.Getrlimit(syscall.RLIMIT_FSIZE, &originalLimit))
		limit := originalLimit
		limit.Cur = 32
		require.NoError(t, syscall.Setrlimit(syscall.RLIMIT_FSIZE, &limit))
		// The coverage-enabled test binary writes its metadata after this test returns.
		t.Cleanup(func() { require.NoError(t, syscall.Setrlimit(syscall.RLIMIT_FSIZE, &originalLimit)) })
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

func TestSaveWritesThroughDescriptorAlias(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)
	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "redirected")
			f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
			require.NoError(t, err)
			t.Cleanup(func() {
				require.NoError(t, f.Close())
			})
			_, err = f.WriteString("old output")
			require.NoError(t, err)
			require.NoError(t, os.Symlink("/proc/self/fd", filepath.Join(dir, "descriptors")))
			alias := filepath.Join(dir, "save."+format)
			require.NoError(t, os.Symlink(fmt.Sprintf("descriptors/%d", f.Fd()), alias))

			item := testStruct{Name: "replacement"}
			formats := OutputFormatterFactory[testStruct]{}
			formatter, err := formats.New(format, item)
			require.NoError(t, err)
			factory := OutputFormatterSaverFactory[testStruct]{}
			saver, err := factory.New(format, formatter)
			require.NoError(t, err)
			require.NoError(t, saver.WithFilePath(alias).Save())

			_, err = f.WriteString("later descriptor write")
			require.NoError(t, err)
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Contains(t, string(data), "replacement")
			require.True(t, strings.HasSuffix(string(data), "later descriptor write"))
			require.NotContains(t, string(data), "old output")
		})
	}
}
