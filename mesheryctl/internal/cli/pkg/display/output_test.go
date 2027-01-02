package display

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	ghodssyaml "github.com/ghodss/yaml"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

type testStruct struct {
	Name    string `json:"name" yaml:"name"`
	Content string `json:"content" yaml:"content"`
}

var data = testStruct{
	Name:    "Valid",
	Content: "This is fine.",
}

func Test_Given_OutputFormatter_When_Display_Then_Content_Is_Displayed_Without_Error(t *testing.T) {

	testCases := []struct {
		name          string
		input         testStruct
		formatter     OutputFormatter[testStruct]
		buf           *bytes.Buffer
		expectError   bool
		expectedError error
	}{
		{
			name:        "Given json data when encoded then content is displayed without error",
			input:       data,
			formatter:   NewJSONOutputFormatter(data),
			buf:         &bytes.Buffer{},
			expectError: false,
		},
		{
			name:        "Given yaml data when encoded then content is displayed without error",
			input:       data,
			formatter:   NewYAMLOutputFormatter(data),
			buf:         &bytes.Buffer{},
			expectError: false,
		},
		// Add more cases for specific unsupported characters or encoding issues
	}

	utils.SetupMeshkitLoggerTesting(t, false)
	for _, tc := range testCases {

		t.Run(tc.name, func(t *testing.T) {
			formatter := tc.formatter.WithOutput(tc.buf)
			err := formatter.Display()
			assert.Nil(t, err)
			output := tc.buf.String()
			assert.Contains(t, output, data.Name, "Output should contain name")
			assert.Contains(t, output, data.Content, "Output should contain content")
			tc.buf.Reset()
		})
	}

}

func Test_Given_JSONOutputFormatterSaver_With_Filepath_When_Save_Then_File_Is_Created(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)
	tmpFilePath := filepath.Join(t.TempDir(), "output.json")

	jsonFormatter := JSONOutputFormatter[testStruct]{
		Data: data,
		EncoderSettings: JsonEncoderSettings{
			SetEscapeHTML: false,
			IndentPrefix:  "",
			IndentValue:   "  ",
		},
	}

	saver := NewJSONOutputFormatterSaver(jsonFormatter).WithFilePath(tmpFilePath)
	err := saver.Save()
	assert.NoError(t, err)

	content, err := os.ReadFile(tmpFilePath)
	assert.NoError(t, err)

	var got testStruct
	err = json.Unmarshal(content, &got)
	assert.NoError(t, err)
	assert.Equal(t, data.Name, got.Name)
	assert.Equal(t, data.Content, got.Content)
}

func Test_Given_JSONOutputFormatterSaver_With_NoFilepath_When_Save_Then_Error_Is_Returned(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)
	jsonFormatter := JSONOutputFormatter[testStruct]{
		Data: data,
		EncoderSettings: JsonEncoderSettings{
			SetEscapeHTML: false,
			IndentPrefix:  "",
			IndentValue:   "  ",
		},
	}

	saver := NewJSONOutputFormatterSaver(jsonFormatter) // no file path set
	err := saver.Save()
	assert.Error(t, err)
}

func Test_Given_YAMLOutputFormatterSaver_With_Filepath_When_Save_Then_File_Is_Created(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)
	tmpFilePath := filepath.Join(t.TempDir(), "output.yaml")

	yamlFormatter := YAMLOutputFormatter[testStruct]{
		Data: data,
	}

	saver := NewYAMLOutputFormatterSaver(yamlFormatter).WithFilePath(tmpFilePath)
	err := saver.Save()
	assert.NoError(t, err)

	content, err := os.ReadFile(tmpFilePath)
	assert.NoError(t, err)

	var got testStruct
	err = yaml.Unmarshal(content, &got)
	assert.NoError(t, err)
	assert.Equal(t, data.Name, got.Name)
	assert.Equal(t, data.Content, got.Content)
}

func Test_Given_YAMLOutputFormatterSaver_With_NoFilepath_When_Save_Then_Error_Is_Returned(t *testing.T) {
	yamlFormatter := YAMLOutputFormatter[testStruct]{
		Data: data,
	}

	saver := NewYAMLOutputFormatterSaver(yamlFormatter) // no file path set
	err := saver.Save()
	assert.Error(t, err)
}

func TestYAMLOutputFormatterSaver_Save_WriteError(t *testing.T) {
	// Use a directory path to force a write error (os.WriteFile will error on writing to directory)
	tmpDir, err := os.MkdirTemp("", "meshery_output_dir_*")
	assert.NoError(t, err)
	defer func() {
		assert.NoError(t, os.RemoveAll(tmpDir))
	}()

	yamlFormatter := YAMLOutputFormatter[testStruct]{
		Data: data,
	}

	saver := NewYAMLOutputFormatterSaver(yamlFormatter).WithFilePath(tmpDir)
	err = saver.Save()
	assert.Error(t, err)
}

func Test_Given_UnwritablePath_When_Save_Then_File_Error_Is_Reported_Once(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)
	parent := filepath.Join(t.TempDir(), "missing")
	path := filepath.Join(parent, "out")
	_, missing := os.Lstat(parent)
	require.True(t, os.IsNotExist(missing))
	var pathErr *os.PathError
	require.ErrorAs(t, missing, &pathErr)

	savers := map[string]OutputFormatterSaver[testStruct]{
		"json": NewJSONOutputFormatterSaver(JSONOutputFormatter[testStruct]{Data: data}),
		"yaml": NewYAMLOutputFormatterSaver(YAMLOutputFormatter[testStruct]{Data: data}),
	}

	wrapMessages := map[string]string{
		"json": "failed to save output as JSON file",
		"yaml": "failed to save output as yaml file",
	}

	for format, saver := range savers {
		t.Run(format, func(t *testing.T) {
			err := saver.WithFilePath(path).Save()

			assert.Equal(t, utils.ErrCreateFileCode, meshkiterrors.GetCode(err))
			assert.ErrorContains(t, err, path)
			assert.ErrorContains(t, err, pathErr.Err.Error())
			assert.ErrorContains(t, err, wrapMessages[format])
			assert.Equal(t, 1, strings.Count(err.Error(), "Failed to create the file at path"), err.Error())
		})
	}
}

// ValidateOutputFormat ignores case, so both factories must accept every
// spelling it lets through.
func Test_Given_MixedCaseFormat_When_Factories_New_Then_Formatter_And_Saver_Are_Created(t *testing.T) {
	for _, format := range []string{"json", "JSON", "Json", "yaml", "YAML", "Yaml"} {
		t.Run(format, func(t *testing.T) {
			assert.NoError(t, ValidateOutputFormat(format))

			factory := OutputFormatterFactory[testStruct]{}
			formatter, err := factory.New(format, data)
			assert.NoError(t, err)

			saverFactory := OutputFormatterSaverFactory[testStruct]{}
			_, err = saverFactory.New(format, formatter)
			assert.NoError(t, err)
		})
	}
}

func Test_Given_UnsupportedFormat_When_Factories_New_Then_Error_Is_Returned(t *testing.T) {
	factory := OutputFormatterFactory[testStruct]{}
	_, err := factory.New("XML", data)
	assert.Error(t, err)

	saverFactory := OutputFormatterSaverFactory[testStruct]{}
	_, err = saverFactory.New("XML", NewJSONOutputFormatter(data))
	assert.Error(t, err)
}

// testMetadata mirrors the schema metadata types (for example
// ComponentDefinition_Metadata): unknown keys live in AdditionalProperties,
// which is hidden from YAML encoders and written only by MarshalJSON.
type testMetadata struct {
	Genealogy            string                 `json:"genealogy" yaml:"genealogy"`
	AdditionalProperties map[string]interface{} `json:"-" yaml:"-"`
}

func (m testMetadata) MarshalJSON() ([]byte, error) {
	object := map[string]interface{}{"genealogy": m.Genealogy}
	for key, value := range m.AdditionalProperties {
		object[key] = value
	}
	return json.Marshal(object)
}

type testEntityWithMetadata struct {
	Name     string       `json:"name" yaml:"name"`
	Metadata testMetadata `json:"metadata" yaml:"metadata"`
}

var entityWithAdditionalProperties = testEntityWithMetadata{
	Name: "Valid",
	Metadata: testMetadata{
		Genealogy: "parent",
		AdditionalProperties: map[string]interface{}{
			"source_uri":     "models/example/v1.0.0/components/Example.json",
			"styleOverrides": map[string]interface{}{"fill": "#ffffff", "visible": true},
		},
	},
}

func Test_Given_AdditionalProperties_When_YAML_Display_Then_Output_Matches_JSON(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)

	var jsonBuf, yamlBuf bytes.Buffer
	assert.NoError(t, NewJSONOutputFormatter(entityWithAdditionalProperties).WithOutput(&jsonBuf).Display())
	assert.NoError(t, NewYAMLOutputFormatter(entityWithAdditionalProperties).WithOutput(&yamlBuf).Display())

	assert.Contains(t, yamlBuf.String(), "source_uri")
	assert.Contains(t, yamlBuf.String(), "styleOverrides")

	yamlAsJSON, err := ghodssyaml.YAMLToJSON(yamlBuf.Bytes())
	assert.NoError(t, err)
	assert.JSONEq(t, jsonBuf.String(), string(yamlAsJSON))
}

func Test_Given_AdditionalProperties_When_YAML_Save_Then_File_Matches_JSON(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)
	filePath := t.TempDir() + "/entity.yaml"

	var jsonBuf bytes.Buffer
	assert.NoError(t, NewJSONOutputFormatter(entityWithAdditionalProperties).WithOutput(&jsonBuf).Display())

	saver := NewYAMLOutputFormatterSaver(YAMLOutputFormatter[testEntityWithMetadata]{
		Data: entityWithAdditionalProperties,
	}).WithFilePath(filePath)
	assert.NoError(t, saver.Save())

	content, err := os.ReadFile(filePath)
	assert.NoError(t, err)
	assert.Contains(t, string(content), "source_uri")
	assert.Contains(t, string(content), "styleOverrides")

	yamlAsJSON, err := ghodssyaml.YAMLToJSON(content)
	assert.NoError(t, err)
	assert.JSONEq(t, jsonBuf.String(), string(yamlAsJSON))
}

// Raw runes that a YAML reader folds into line breaks or rejects must survive
// the JSON to YAML conversion unchanged.
func Test_Given_YAML_Unsafe_Runes_When_YAML_Display_Then_Values_Round_Trip(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)

	input := testStruct{
		Name:    "nel\u0085del\u007fc1\u0090nonchar\uffff<&>",
		Content: "line one\nline two",
	}

	var buf bytes.Buffer
	assert.NoError(t, NewYAMLOutputFormatter(input).WithOutput(&buf).Display())

	var got testStruct
	assert.NoError(t, yaml.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, input, got)
}

// Integers outside the signed and unsigned 64-bit ranges must keep their
// digits in YAML output instead of being rounded through float64.
func Test_Given_YAML_With_Integers_Beyond_64_Bits_When_Display_Then_Digits_Are_Preserved(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)

	input := map[string]any{
		"build":        json.Number("9007199254740993"),
		"beyondInt64":  json.Number("-9223372036854775809"),
		"beyondUint64": json.Number("18446744073709551617"),
		"page":         json.Number("0"),
		"metadata": map[string]any{
			"name": "nel\u0085del\u007fc1\u0090nonchar\uffff<&>",
		},
	}

	var buf bytes.Buffer
	assert.NoError(t, NewYAMLOutputFormatter(input).WithOutput(&buf).Display())

	output := buf.String()
	assert.Contains(t, output, "build: 9007199254740993\n")
	assert.Contains(t, output, "beyondInt64: -9223372036854775809\n")
	assert.Contains(t, output, "beyondUint64: 18446744073709551617\n")
	assert.Contains(t, output, "page: 0\n")
	assert.Less(t, strings.Index(output, "beyondInt64:"), strings.Index(output, "beyondUint64:"))
	assert.Less(t, strings.Index(output, "beyondUint64:"), strings.Index(output, "build:"))
	assert.NotContains(t, output, "e+19")
	assert.NotContains(t, output, "e+18")

	var got map[string]any
	assert.NoError(t, yaml.Unmarshal(buf.Bytes(), &got))
	metadata, ok := got["metadata"].(map[string]any)
	assert.True(t, ok)
	assert.Equal(t, "nel\u0085del\u007fc1\u0090nonchar\uffff<&>", metadata["name"])
}

func Test_JSONOutputFormatter_VerboseLoggerDoesNotCorruptOutput(t *testing.T) {
	buf := utils.SetupMeshkitLoggerTesting(t, true)
	err := NewJSONOutputFormatter(data).WithOutput(buf).Display()
	assert.NoError(t, err)

	var got testStruct
	assert.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, data, got)
}

func TestSaveJSONHonorsEncoderSettings(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)
	for _, tt := range []struct {
		name   string
		escape bool
		prefix string
		want   string
	}{
		{"literal", false, "", `"<a&b>"`},
		{"prefixed", false, "  ", `"<a&b>"`},
		{"escaped", true, "", `"\u003ca\u0026b\u003e"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "out.json")
			var displayed bytes.Buffer
			formatter := JSONOutputFormatter[map[string]string]{
				Data:            map[string]string{"value": "<a&b>"},
				EncoderSettings: JsonEncoderSettings{SetEscapeHTML: tt.escape, IndentPrefix: tt.prefix, IndentValue: "\t"},
				Out:             &displayed,
			}
			assert.NoError(t, formatter.Display())
			assert.NoError(t, NewJSONOutputFormatterSaver(formatter).WithFilePath(path).Save())
			content, err := os.ReadFile(path)
			assert.NoError(t, err)
			want := "{\n" + tt.prefix + "\t\"value\": " + tt.want + "\n" + tt.prefix + "}"
			assert.Equal(t, want, string(content))
			assert.Equal(t, want+"\n", displayed.String())
		})
	}
}
