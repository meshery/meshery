package display

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/ghodss/yaml"
	"github.com/pkg/errors"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
)

type OutputFormatter[T any] interface {
	Display() error
	WithOutput(io.Writer) OutputFormatter[T]
}

type OutputFormatterSaver[T any] interface {
	Save() error
	WithFilePath(string) OutputFormatterSaver[T]
}

type OutputFormatterFactory[T any] struct{}

type OutputFormatterSaverFactory[T any] struct {
	OutputFormatter OutputFormatter[T]
}

func (o *OutputFormatterFactory[T]) New(format string, data T) (OutputFormatter[T], error) {
	switch strings.ToLower(format) {
	case "json":
		return NewJSONOutputFormatter(data), nil
	case "yaml":
		return NewYAMLOutputFormatter(data), nil
	default:
		return nil, ErrUnsupportedFormat(format)
	}
}

func (o *OutputFormatterSaverFactory[T]) New(format string, outputFormatter OutputFormatter[T]) (OutputFormatterSaver[T], error) {
	switch strings.ToLower(format) {
	case "json":
		jsonFormatter, ok := outputFormatter.(*JSONOutputFormatter[T])
		if !ok {
			return nil, ErrUnsupportedFormat(format)
		}
		return NewJSONOutputFormatterSaver(*jsonFormatter), nil
	case "yaml":
		yamlFormatter, ok := outputFormatter.(*YAMLOutputFormatter[T])
		if !ok {
			return nil, ErrUnsupportedFormat(format)
		}
		return NewYAMLOutputFormatterSaver(*yamlFormatter), nil
	default:
		return nil, ErrUnsupportedFormat(format)
	}
}

type JsonEncoderSettings struct {
	SetEscapeHTML bool
	IndentPrefix  string
	IndentValue   string
}

type JSONOutputFormatter[T any] struct {
	Data            T
	EncoderSettings JsonEncoderSettings
	Out             io.Writer
}

type JSONOutputFormatterSaver[T any] struct {
	OutputFormatter JSONOutputFormatter[T]
	FilePath        string
}

type YAMLOutputFormatter[T any] struct {
	Data T
	Out  io.Writer
}

type YAMLOutputFormatterSaver[T any] struct {
	OutputFormatter YAMLOutputFormatter[T]
	FilePath        string
}

func NewJSONOutputFormatter[T any](data T) OutputFormatter[T] {
	return &JSONOutputFormatter[T]{
		Data: data,
		EncoderSettings: JsonEncoderSettings{
			SetEscapeHTML: false,
			IndentPrefix:  "",
			IndentValue:   "  ",
		},
		Out: nil,
	}
}

func (j *JSONOutputFormatterSaver[T]) WithFilePath(filePath string) OutputFormatterSaver[T] {
	utils.Log.Debugf("Setting file path for JSON output formatter saver: %s", filePath)
	j.FilePath = filePath
	return j
}

func NewJSONOutputFormatterSaver[T any](outputFormatter JSONOutputFormatter[T]) OutputFormatterSaver[T] {
	return &JSONOutputFormatterSaver[T]{
		OutputFormatter: outputFormatter,
		FilePath:        "",
	}
}

func (j *JSONOutputFormatter[T]) WithOutput(out io.Writer) OutputFormatter[T] {
	utils.Log.Debug("Setting output writer for JSON output formatter")
	j.Out = out
	return j
}

func (j *JSONOutputFormatter[T]) WithEncoderSettings(settings JsonEncoderSettings) OutputFormatter[T] {
	j.EncoderSettings = settings
	return j
}

func (j *JSONOutputFormatter[T]) Display() error {
	utils.Log.Debug("\nDebug: Displaying data using JSON output formatter\n")
	if j.Out == nil {
		j.Out = os.Stdout
	}
	if err := j.encode(j.Out); err != nil {
		return ErrEncodingData(err, "json")
	}

	return nil
}

func (j *JSONOutputFormatter[T]) encode(out io.Writer) error {
	encoder := json.NewEncoder(out)
	encoder.SetEscapeHTML(j.EncoderSettings.SetEscapeHTML)
	encoder.SetIndent(j.EncoderSettings.IndentPrefix, j.EncoderSettings.IndentValue)
	return encoder.Encode(j.Data)
}

func (j *JSONOutputFormatterSaver[T]) Save() error {
	if j.FilePath == "" {
		return ErrOutputFileNotSpecified()
	}

	var output bytes.Buffer
	fmt.Println()
	if err := j.OutputFormatter.encode(&output); err != nil {
		return utils.ErrMarshalIndent(errors.Wrap(err, "failed to format output in JSON"))
	}

	// Preserve the file format without the encoder's trailing newline.
	if err := writeFile(j.FilePath, bytes.TrimSuffix(output.Bytes(), []byte("\n"))); err != nil {
		return utils.ErrCreateFile(j.FilePath, errors.Wrap(err, "failed to save output as JSON file"))
	}

	utils.Log.Info("Data saved to file: ", j.FilePath)
	return nil
}

func NewYAMLOutputFormatter[T any](data T) OutputFormatter[T] {
	return &YAMLOutputFormatter[T]{
		Data: data,
		Out:  nil,
	}
}

func NewYAMLOutputFormatterSaver[T any](outputFormatter YAMLOutputFormatter[T]) OutputFormatterSaver[T] {
	return &YAMLOutputFormatterSaver[T]{
		OutputFormatter: outputFormatter,
		FilePath:        "",
	}
}

func (y *YAMLOutputFormatterSaver[T]) WithFilePath(filePath string) OutputFormatterSaver[T] {
	y.FilePath = filePath
	return y
}

func (y *YAMLOutputFormatterSaver[T]) Save() error {
	if y.FilePath == "" {
		return ErrOutputFileNotSpecified()
	}

	var output []byte
	var err error

	fmt.Println()
	if output, err = marshalYAML(y.OutputFormatter.Data); err != nil {
		return utils.ErrMarshal(errors.Wrap(err, "failed to format output in yaml"))
	}

	err = writeFile(y.FilePath, output)
	if err != nil {
		return utils.ErrCreateFile(y.FilePath, errors.Wrap(err, "failed to save output as yaml file"))
	}

	utils.Log.Info("Data saved to file: ", y.FilePath)
	return nil
}

func writeFile(filePath string, data []byte) error {
	err := os.WriteFile(filePath, data, 0644)
	if err != nil {
		return utils.ErrCreateFile(filePath, errors.Wrap(err, "failed to write data to file"))
	}

	return nil
}

func (y *YAMLOutputFormatter[T]) WithOutput(out io.Writer) OutputFormatter[T] {
	y.Out = out
	return y
}

func (y *YAMLOutputFormatter[T]) Display() error {
	utils.Log.Debug("\nDebug: Displaying data using YAML output formatter\n")
	if y.Out == nil {
		y.Out = os.Stdout
	}

	output, err := marshalYAML(y.Data)
	if err != nil {
		return ErrEncodingData(err, "yaml")
	}

	if _, err := y.Out.Write(output); err != nil {
		return ErrEncodingData(err, "yaml")
	}

	return nil
}

// marshalYAML renders data as YAML from its JSON representation.
//
// Schema types such as component and model metadata keep unknown keys in an
// AdditionalProperties map tagged `json:"-" yaml:"-"` and write them back
// only from a custom MarshalJSON. Encoding such a value directly with a YAML
// encoder drops those keys, so YAML output would differ from JSON output.
// Going through JSON keeps both formats identical.
//
// Keys come out sorted, and fields follow their json tags and omission rules.
func marshalYAML(data any) ([]byte, error) {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(data); err != nil {
		return nil, err
	}

	return yaml.JSONToYAML(escapeYAMLUnsafeRunes(buf.Bytes()))
}

// escapeYAMLUnsafeRunes rewrites raw runes that a YAML reader would fold into
// a line break or reject (U+007F to U+009F, U+FFFE and U+FFFF) as \uXXXX
// escapes. These runes can only occur inside JSON strings, where the escape
// is valid in both JSON and YAML double-quoted scalars.
func escapeYAMLUnsafeRunes(in []byte) []byte {
	var out bytes.Buffer
	out.Grow(len(in))

	for i := 0; i < len(in); {
		r, size := utf8.DecodeRune(in[i:])
		if (r >= 0x7f && r <= 0x9f) || r == 0xfffe || r == 0xffff {
			fmt.Fprintf(&out, `\u%04x`, r)
		} else {
			out.Write(in[i : i+size])
		}
		i += size
	}

	return out.Bytes()
}

var validOutputFormat = []string{"json", "yaml"}

func ValidateOutputFormat(outputFormat string) error {
	if !slices.Contains(validOutputFormat, strings.ToLower(outputFormat)) {
		return ErrInvalidOutputFormat(outputFormat)
	}
	return nil
}
