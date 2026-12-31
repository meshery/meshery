package filter

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/require"
)

// The remedy of a filter subcommand error must link to that subcommand's
// page on docs.meshery.io, which is where the docs pages in
// docs/content/en/reference/mesheryctl/filter are published.
func TestFilterErrorsLinkToSubcommandDocs(t *testing.T) {
	emptyList, err := os.ReadFile(filepath.Join("fixtures", "filter.list.empty.api.response.golden"))
	require.NoError(t, err)

	tests := []struct {
		name    string
		args    []string
		docsURL string
	}{
		{
			name:    "import without a URI",
			args:    []string{"import"},
			docsURL: "https://docs.meshery.io/reference/mesheryctl/filter/import",
		},
		{
			name:    "delete of an unknown filter",
			args:    []string{"delete", "no-such-filter"},
			docsURL: "https://docs.meshery.io/reference/mesheryctl/filter/delete",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testContext := utils.InitTestEnvironment(t)
			_ = utils.SetupMeshkitLoggerTesting(t, false)
			defer utils.StopMockery(t)
			defer utils.ResetCommandFlags(FilterCmd, t)
			// FilterCmd is shared by every subtest. ResetCommandFlags resets
			// flag values but not the arguments, so clear those too.
			t.Cleanup(func() { FilterCmd.SetArgs(nil) })
			utils.TokenFlag = utils.GetToken(t)

			httpmock.RegisterResponder("GET", testContext.BaseURL+"/api/filter",
				httpmock.NewBytesResponder(200, emptyList))

			FilterCmd.SetArgs(tt.args)
			err := FilterCmd.Execute()
			require.Error(t, err)
			require.Contains(t, errors.GetRemedy(err), "See "+tt.docsURL+" for usage details")
		})
	}
}

// Errors without a subcommand page, such as an unknown filter subcommand, fall
// back to the filter reference page, which must also be an absolute URL. The
// error is built directly because a standalone FilterCmd has no parent, so
// cobra rejects an unknown subcommand before RunE can return it.
func TestFilterErrorFallbackLinksToFilterDocs(t *testing.T) {
	err := ErrInvalidFilterCommand("no-such-subcommand", "")
	require.Contains(t, errors.GetRemedy(err), "See https://docs.meshery.io/reference/mesheryctl/filter for usage details")
}
