package registry

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/api/sheets/v4"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitRegistryUtils "github.com/meshery/meshkit/registry"
)

func TestPublishCmd_PreRunEArgCount(t *testing.T) {
	err := publishCmd.PreRunE(publishCmd, []string{"only-one-arg"})
	assert.Error(t, err, "PreRunE should return error if fewer than 5 arguments are passed")
}

func TestPublishCmd_InvalidCredentials(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)

	err := publishCmd.RunE(publishCmd, []string{"website", "invalid-token", "some-id", "models", "imgs"})
	assert.Error(t, err, "RunE should return error when credentials are invalid")
}

func TestWebsiteSystem_WriteFailure(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)

	origOutputFormat := outputFormat
	origModelsOutputPath := modelsOutputPath
	defer func() {
		outputFormat = origOutputFormat
		modelsOutputPath = origModelsOutputPath
	}()

	outputFormat = "js"
	// An invalid path that cannot be written to
	modelsOutputPath = "/nonexistent/invalid/dir/that/cannot/exist"

	err := websiteSystem()
	assert.Error(t, err, "websiteSystem must return an error when data.js cannot be written")
}

func TestSpreadsheetRequestError_Non200Status(t *testing.T) {
	resp := &sheets.Spreadsheet{}
	resp.HTTPStatusCode = 403

	errMsg := spreadsheetRequestError(resp, nil)
	assert.Contains(t, errMsg, "did not succeed")
	assert.Contains(t, errMsg, "403")
}

func TestSpreadsheetRequestError_EmptyResponse(t *testing.T) {
	errMsg := spreadsheetRequestError(nil, nil)
	assert.Contains(t, errMsg, "did not succeed")
	assert.Contains(t, errMsg, "empty response")
}

func TestMesherySystem_Unsupported(t *testing.T) {
	err := mesherySystem()
	assert.Error(t, err, "mesherySystem should return an error as publishing to meshery is unsupported")
	assert.Contains(t, err.Error(), "not supported")
}

func TestErrPublish_MesherySystem(t *testing.T) {
	err := mesherySystem()
	pubErr := ErrPublish(err, "meshery")
	assert.Error(t, pubErr)
	assert.Contains(t, pubErr.Error(), "publishing directly to system 'meshery' is not supported")
}

// setupWebsitePublish points the publish command at a temporary directory laid
// out like the sibling checkouts it normally runs in, and restores the package
// state afterwards. It returns the root of that layout and the log output.
func setupWebsitePublish(t *testing.T, format string) (string, *bytes.Buffer) {
	t.Helper()
	origModels, origComponents, origRelationships := models, components, relationships
	origFormat, origModelsPath, origImgsPath := outputFormat, modelsOutputPath, imgsOutputPath
	origLog := utils.Log
	t.Cleanup(func() {
		models, components, relationships = origModels, origComponents, origRelationships
		outputFormat, modelsOutputPath, imgsOutputPath = origFormat, origModelsPath, origImgsPath
		utils.Log = origLog
	})
	logs := utils.SetupMeshkitLoggerTesting(t, false)

	// Output paths are resolved against the parent of the working directory.
	root := t.TempDir()
	workDir := filepath.Join(root, "meshery")
	require.NoError(t, os.MkdirAll(workDir, 0o755))
	t.Chdir(workDir)

	models = nil
	components = map[string]map[string][]meshkitRegistryUtils.ComponentCSV{}
	relationships = nil
	outputFormat = format
	switch format {
	case "js":
		modelsOutputPath = "../meshery.io/integrations"
		imgsOutputPath = "meshery.io/assets/images/integration"
		require.NoError(t, os.MkdirAll(filepath.Join(root, "meshery.io", "integrations"), 0o755))
	default:
		modelsOutputPath = "site/models"
		imgsOutputPath = "site/models"
	}
	return root, logs
}

func readFile(t *testing.T, path ...string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(path...))
	require.NoError(t, err)
	return string(content)
}

func readWebsiteData(t *testing.T, root string) string {
	t.Helper()
	return readFile(t, root, "meshery.io", "integrations", "data.js")
}

func parseWebsiteData(t *testing.T, content string) []map[string]string {
	t.Helper()
	content, ok := strings.CutPrefix(content, "const data = ")
	require.True(t, ok, "data.js must start with the data declaration")
	content, ok = strings.CutSuffix(content, "; export default data")
	require.True(t, ok, "data.js must end with the default export")

	var entries []map[string]string
	require.NoError(t, json.Unmarshal([]byte(content), &entries))
	return entries
}

func dirNames(t *testing.T, path ...string) []string {
	t.Helper()
	dirEntries, err := os.ReadDir(filepath.Join(path...))
	require.NoError(t, err)
	names := []string{}
	for _, entry := range dirEntries {
		names = append(names, entry.Name())
	}
	return names
}

func TestWebsiteSystem_JSDeduplicatesModels(t *testing.T) {
	certManager := meshkitRegistryUtils.ModelCSV{
		Registrant: "artifacthub", Model: "cert-manager", ModelDisplayName: "Cert Manager",
		DocsURL: "https://docs.meshery.io/first", SVGColor: "<svg>first</svg>",
	}
	with := func(change func(*meshkitRegistryUtils.ModelCSV)) meshkitRegistryUtils.ModelCSV {
		row := certManager
		change(&row)
		return row
	}

	tests := []struct {
		name      string
		duplicate meshkitRegistryUtils.ModelCSV
		wantLog   string
	}{
		{
			name:      "exact duplicate",
			duplicate: certManager,
			wantLog:   `skipping duplicate row "cert-manager" of model "cert-manager": no published field differs`,
		},
		{
			name:      "normalized name collision",
			duplicate: with(func(m *meshkitRegistryUtils.ModelCSV) { m.Model = "Cert Manager" }),
			wantLog:   `skipping duplicate row "Cert Manager" of model "cert-manager": no published field differs`,
		},
		{
			name: "different metadata",
			duplicate: with(func(m *meshkitRegistryUtils.ModelCSV) {
				m.DocsURL = "https://docs.meshery.io/second"
				m.SVGColor = "<svg>second</svg>"
				m.HowItWorks = "second"
			}),
			wantLog: `duplicate row "cert-manager" of model "cert-manager" differs in DocsURL, SVGColor, HowItWorks`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, logs := setupWebsitePublish(t, "js")
			other := meshkitRegistryUtils.ModelCSV{Model: "terraform"}
			models = []meshkitRegistryUtils.ModelCSV{certManager, other, tt.duplicate}

			require.NoError(t, websiteSystem())

			assert.Equal(t, []map[string]string{
				{
					"name":      "cert-manager",
					"color":     "assets/images/integration/cert-manager/icons/color/cert-manager-color.svg",
					"permalink": "https://docs.meshery.io/first",
				},
				{"name": "terraform", "permalink": ""},
			}, parseWebsiteData(t, readWebsiteData(t, root)))
			assert.Equal(t, []string{"cert-manager", "terraform"}, dirNames(t, root, "meshery.io", "collections", "_models"))
			assert.Contains(t, readFile(t, root, "meshery.io", "collections", "_models", "cert-manager", "cert-manager.md"), "https://docs.meshery.io/first")
			assert.Equal(t, "<svg>first</svg>", readFile(t, root, "meshery.io", "assets", "images", "integration", "cert-manager", "icons", "color", "cert-manager-color.svg"))
			assert.Contains(t, logs.String(), tt.wantLog)
		})
	}
}

func TestWebsiteSystem_MergesDuplicateComponentsAndRelationships(t *testing.T) {
	pages := map[string]string{
		"js":  "meshery.io/collections/_models/cert-manager/cert-manager.md",
		"md":  "site/models/cert-manager/index.md",
		"mdx": "site/models/cert-manager/index.mdx",
	}
	for format, page := range pages {
		t.Run(format, func(t *testing.T) {
			root, _ := setupWebsitePublish(t, format)
			models = []meshkitRegistryUtils.ModelCSV{
				{Registrant: "artifacthub", Model: "cert-manager", DocsURL: "https://docs.meshery.io/first"},
				{Registrant: "github", Model: "Cert Manager", DocsURL: "https://docs.meshery.io/second"},
			}
			components = map[string]map[string][]meshkitRegistryUtils.ComponentCSV{
				"artifacthub": {"cert-manager": {
					{Component: "Issuer", Description: "issuer from artifacthub"},
					{Component: "Certificate", Description: "certificate from artifacthub"},
				}},
				"github": {"Cert Manager": {
					{Component: "Issuer", Description: "issuer from github"},
					{Component: "Challenge", Description: "challenge from github"},
				}},
			}
			relationships = []meshkitRegistryUtils.RelationshipCSV{
				{RowIndex: 1, Model: "cert-manager", KIND: "edge", Type: "binding", Description: "shared relationship"},
				{RowIndex: 2, Model: "Cert Manager", KIND: "edge", Type: "binding", Description: "shared relationship"},
				{RowIndex: 3, Model: "Cert Manager", KIND: "edge", Type: "network", Description: "extra relationship"},
			}

			require.NoError(t, websiteSystem())

			content := readFile(t, root, filepath.FromSlash(page))
			assert.Contains(t, content, "https://docs.meshery.io/first")
			assert.NotContains(t, content, "https://docs.meshery.io/second")
			for _, description := range []string{"issuer from artifacthub", "certificate from artifacthub", "challenge from github"} {
				assert.Equal(t, 1, strings.Count(content, description), description)
			}
			assert.NotContains(t, content, "issuer from github")

			modelsDir := "site/models"
			if format == "js" {
				modelsDir = "meshery.io/collections/_models"
			}
			assert.Equal(t, []string{"cert-manager"}, dirNames(t, root, filepath.FromSlash(modelsDir)))

			// mdx pages do not list relationships.
			if format != "mdx" {
				assert.Equal(t, 1, strings.Count(content, "shared relationship"))
				assert.Equal(t, 1, strings.Count(content, "extra relationship"))
			}
		})
	}
}

func TestWebsiteSystem_KeepsIconsAndNamesOfMergedComponents(t *testing.T) {
	tests := []struct {
		format, page, icons string
		entry               string // name and color icon of a component
	}{
		{"js", "meshery.io/collections/_models/cert-manager/cert-manager.md", "meshery.io/assets/images/integration/cert-manager/components", `- name: (\S+)\n  colorIcon: \S+/(\S+)-color\.svg`},
		{"md", "site/models/cert-manager/index.md", "site/models/cert-manager/components", `- name: (\S+)\n  colorIcon: \S+/(\S+)-color\.svg`},
		{"mdx", "site/models/cert-manager/index.mdx", "site/models/cert-manager/icons/components", `"name": "(\S+)",\n"colorIcon": "\S+/(\S+)-color\.svg"`},
	}
	for _, tt := range tests {
		t.Run(tt.format, func(t *testing.T) {
			root, _ := setupWebsitePublish(t, tt.format)
			models = []meshkitRegistryUtils.ModelCSV{
				{Registrant: "artifacthub", Model: "cert-manager", SVGColor: "<svg>artifacthub</svg>"},
				{Registrant: "github", Model: "cert-manager", SVGColor: "<svg>github</svg>"},
			}
			components = map[string]map[string][]meshkitRegistryUtils.ComponentCSV{
				"artifacthub": {"cert-manager": {
					{Component: "Issuer", Version: "cert-manager.io/v1", SVGColor: "<svg>v1</svg>"},
					{Component: "Issuer", Version: "cert-manager.io/v2", SVGColor: "<svg>v2</svg>"},
					{Component: "Issuer"},
					{Component: "issuer-unversioned", SVGColor: "<svg>real</svg>"},
					{Component: "Order", Version: "v1"},
					{Component: "Order", Version: "v2"},
				}},
				"github": {"cert-manager": {{Component: "Challenge"}}},
			}

			require.NoError(t, websiteSystem())

			type component struct{ name, icon, svg string }
			var got []component
			for _, entry := range regexp.MustCompile(tt.entry).FindAllStringSubmatch(readFile(t, root, filepath.FromSlash(tt.page)), -1) {
				svg := readFile(t, root, filepath.FromSlash(tt.icons), entry[2], "icons", "color", entry[2]+"-color.svg")
				got = append(got, component{entry[1], entry[2], svg})
			}
			assert.Equal(t, []component{
				{"issuer", "issuer", "<svg>v1</svg>"},
				{"issuer", "issuer-cert-manager.io-v2", "<svg>v2</svg>"},
				{"issuer", "issuer-unversioned-2", "<svg>artifacthub</svg>"},
				{"issuer-unversioned", "issuer-unversioned", "<svg>real</svg>"},
				{"order", "order", "<svg>artifacthub</svg>"},
				{"order", "order", "<svg>artifacthub</svg>"},
				{"challenge", "challenge", "<svg>github</svg>"},
			}, got)
		})
	}
}

func TestWebsiteSystem_JSEscapesSpecialCharacters(t *testing.T) {
	root, _ := setupWebsitePublish(t, "js")
	const name = `my "quoted" \ model`
	const docsURL = `https://docs.meshery.io/?q="a"\b</script>&c`
	models = []meshkitRegistryUtils.ModelCSV{{Model: name, DocsURL: docsURL}}

	require.NoError(t, websiteSystem())

	assert.Equal(t, []map[string]string{{"name": name, "permalink": docsURL}}, parseWebsiteData(t, readWebsiteData(t, root)))
}

// The expected content is what publishing produced when data.js was assembled by
// string concatenation, which meshery.io depends on.
func TestWebsiteSystem_JSOutputIsUnchanged(t *testing.T) {
	tests := []struct {
		name   string
		models []meshkitRegistryUtils.ModelCSV
		want   string
	}{
		{
			name: "no models",
			want: `const data = []; export default data`,
		},
		{
			name: "optional icons",
			models: []meshkitRegistryUtils.ModelCSV{
				{Model: "Cert Manager", DocsURL: "https://docs.meshery.io/cert-manager?a=1&b=2", SVGColor: "<svg/>", SVGWhite: "<svg/>"},
				{Model: "terraform", DocsURL: "https://docs.meshery.io/terraform", SVGColor: "<svg/>"},
				{Model: "aws-cloudfront-controller", SVGWhite: "<svg/>"},
				{Model: "café", DocsURL: "https://docs.meshery.io/<cafe>"},
			},
			want: `const data = [` +
				`{"name":"Cert Manager","color":"assets/images/integration/cert-manager/icons/color/cert-manager-color.svg","white":"assets/images/integration/cert-manager/icons/white/cert-manager-white.svg","permalink":"https://docs.meshery.io/cert-manager?a=1&b=2"},` +
				`{"name":"terraform","color":"assets/images/integration/terraform/icons/color/terraform-color.svg","permalink":"https://docs.meshery.io/terraform"},` +
				`{"name":"aws-cloudfront-controller","white":"assets/images/integration/aws-cloudfront-controller/icons/white/aws-cloudfront-controller-white.svg","permalink":""},` +
				`{"name":"café","permalink":"https://docs.meshery.io/<cafe>"}` +
				`]; export default data`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, _ := setupWebsitePublish(t, "js")
			models = tt.models

			require.NoError(t, websiteSystem())

			assert.Equal(t, tt.want, readWebsiteData(t, root))
		})
	}
}
