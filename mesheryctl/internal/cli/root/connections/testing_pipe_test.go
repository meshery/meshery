package connections

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/spf13/cobra"
)

func pipeCaptureTestDir(t *testing.T, output string, includeResponseFixture bool) string {
	t.Helper()

	commandDir := t.TempDir()
	fixturesDir := filepath.Join(commandDir, "fixtures")
	testdataDir := filepath.Join(commandDir, "testdata")
	if err := os.MkdirAll(fixturesDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(testdataDir, 0755); err != nil {
		t.Fatal(err)
	}
	if includeResponseFixture {
		if err := os.WriteFile(filepath.Join(fixturesDir, "response.golden"), []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(testdataDir, "output.golden"), []byte(output), 0600); err != nil {
		t.Fatal(err)
	}

	return commandDir
}

func TestInvokeMesheryctlTestListCommandDrainsLargeOutput(t *testing.T) {
	output := strings.Repeat("x", 1<<20)
	commandDir := pipeCaptureTestDir(t, output, true)
	cmd := &cobra.Command{
		Use: "probe",
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := io.WriteString(cmd.OutOrStdout(), output)
			return err
		},
	}
	updateGoldenFile := false

	utils.InvokeMesheryctlTestListCommand(t, &updateGoldenFile, cmd, []utils.MesheryListCommandTest{{
		Name:             "captures output larger than pipe capacity",
		Args:             []string{"list"},
		URL:              "/api/test",
		Fixture:          "response.golden",
		ExpectedResponse: "output.golden",
	}}, commandDir, "pipe capture")
}

func TestRunMesheryctlMultipleURLsListTestsDrainsLargeOutput(t *testing.T) {
	output := strings.Repeat("x", 1<<20)
	commandDir := pipeCaptureTestDir(t, output, false)
	cmd := &cobra.Command{
		Use: "probe",
		RunE: func(_ *cobra.Command, _ []string) error {
			_, err := io.WriteString(os.Stdout, output)
			return err
		},
	}
	updateGoldenFile := false

	utils.RunMesheryctlMultipleURLsListTests(t, &updateGoldenFile, cmd, []utils.MesheryMultiURLCommamdTest{{
		Name:             "captures output larger than pipe capacity",
		Args:             []string{"list"},
		ExpectedResponse: "output.golden",
	}}, commandDir, "pipe capture", func() {})
}
