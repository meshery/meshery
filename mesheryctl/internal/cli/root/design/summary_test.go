package design

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestDesignSummary(t *testing.T) {
	for _, tc := range []struct{ name, file, want string }{
		{"populated", "components: [{}, {}]\nrelationships: [{}]", "Components: 2, Relationships: 1"},
		{"empty", "components: null\nrelationships: []", "Components: 0, Relationships: 0\nNo components were found in the saved design. Check the source file and the source type used for import."},
		{"partial", "components: [{}]", "Components: 1, Relationships: not provided"},
		{"legacy", "services: {}", ""},
		{"omitted", "", ""},
		{"malformed", "components: [", ""},
		{"unexpected type", "components: invalid", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, designSummary(tc.file))
		})
	}
}

func TestImportAndViewDesignSummary(t *testing.T) {
	ctx := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	utils.SetupMeshkitLoggerTesting(t, false)
	oldFile, oldSource, oldName, oldToken, oldFlags := file, sourceType, name, utils.TokenFlag, designViewFlagsProvided
	t.Cleanup(func() {
		file, sourceType, name, utils.TokenFlag, designViewFlagsProvided = oldFile, oldSource, oldName, oldToken, oldFlags
	})
	file, sourceType, name, utils.TokenFlag = "fixtures/sampleDesign.golden", "", "sample", utils.GetToken(t)
	const id = "3817ec9a-1d83-4f6f-9154-0fd4408ba9f0"
	design := map[string]string{"id": id, "name": "sample", "patternFile": "components: null\nrelationships: []"}
	base := ctx.BaseURL + "/api/pattern"
	httpmock.RegisterResponder("POST", base+"/import", httpmock.NewJsonResponderOrPanic(http.StatusOK, []any{design}))
	page := map[string]any{"patterns": []any{design}, "totalCount": 1}
	httpmock.RegisterResponder("GET", base+"?populate=pattern_file&pagesize=10000", httpmock.NewJsonResponderOrPanic(http.StatusOK, page))
	httpmock.RegisterResponder("GET", base+"/"+id, httpmock.NewJsonResponderOrPanic(http.StatusOK, design))
	httpmock.RegisterResponder("GET", base+"?page=0&pagesize=10000&populate=pattern_file&search=sample", httpmock.NewJsonResponderOrPanic(http.StatusOK, page))

	for _, tc := range []struct {
		name   string
		cmd    *cobra.Command
		args   []string
		format string
	}{
		{"import", importCmd, nil, ""},
		{"view by ID", viewCmd, []string{id}, "json"},
		{"view by name", viewCmd, []string{"sample"}, "yaml"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			designViewFlagsProvided = designViewFlags{OutputFormat: tc.format}
			var out, diagnostic bytes.Buffer
			cmd := &cobra.Command{}
			cmd.SetOut(&out)
			cmd.SetErr(&diagnostic)
			require.NoError(t, tc.cmd.RunE(cmd, tc.args))
			require.Contains(t, diagnostic.String(), "Components: 0, Relationships: 0")
			require.Contains(t, diagnostic.String(), "source type")
			if tc.cmd == viewCmd {
				var got map[string]string
				if tc.format == "yaml" {
					require.NoError(t, yaml.Unmarshal(out.Bytes(), &got))
				} else {
					require.NoError(t, json.Unmarshal(out.Bytes(), &got))
				}
				require.Equal(t, design, got)
			}
		})
	}
}
