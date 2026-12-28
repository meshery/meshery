package display

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ghodss/yaml"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/outputfile"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/pkg/errors"
	yamlv3 "go.yaml.in/yaml/v3"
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
	j.Out = out
	return j
}

func (j *JSONOutputFormatter[T]) WithEncoderSettings(settings JsonEncoderSettings) OutputFormatter[T] {
	j.EncoderSettings = settings
	return j
}

func (j *JSONOutputFormatter[T]) Display() error {
	if j.Out == nil {
		j.Out = os.Stdout
	}
	encoder := json.NewEncoder(j.Out)

	// Configure the JSON encoder settings.
	encoder.SetEscapeHTML(j.EncoderSettings.SetEscapeHTML)
	encoder.SetIndent(j.EncoderSettings.IndentPrefix, j.EncoderSettings.IndentValue)

	if err := encoder.Encode(j.Data); err != nil {
		return ErrEncodingData(err, "json")
	}

	return nil
}

func (j *JSONOutputFormatterSaver[T]) Save() error {
	if j.FilePath == "" {
		return ErrOutputFileNotSpecified()
	}

	var output []byte
	var err error

	fmt.Println()
	if output, err = json.MarshalIndent(j.OutputFormatter.Data, j.OutputFormatter.EncoderSettings.IndentPrefix,
		j.OutputFormatter.EncoderSettings.IndentValue); err != nil {
		return utils.ErrMarshalIndent(errors.Wrap(err, "failed to format output in JSON"))
	}

	err = writeFile(j.FilePath, output)
	if err != nil {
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

// writeFile returns the plain error; Save wraps it in ErrCreateFile.
func writeFile(filePath string, data []byte) error {
	// Devices and pipes are streams: replacing their directory entry would change their meaning.
	info, err := os.Stat(filePath)
	if err == nil && !info.Mode().IsRegular() {
		f, err := os.OpenFile(filePath, os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		current, err := f.Stat()
		if err == nil && !os.SameFile(info, current) {
			err = errors.New("output changed while opening it")
		}
		if err == nil {
			_, err = f.Write(data)
		}
		closeErr := f.Close()
		if err != nil {
			return err
		}
		return closeErr
	}
	err = outputfile.Save(filePath, 0644, func(f *os.File) error {
		_, err := f.Write(data)
		return err
	})
	if err != nil {
		return errors.Wrap(err, "failed to write data to file")
	}

	return nil
}

func (y *YAMLOutputFormatter[T]) WithOutput(out io.Writer) OutputFormatter[T] {
	y.Out = out
	return y
}

func (y *YAMLOutputFormatter[T]) Display() error {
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
//
// ghodss/yaml resolves JSON numbers through yaml.v2, which turns integers
// outside the signed and unsigned 64-bit ranges into float64 and prints them
// rounded (18446744073709551617 becomes 1.8446744073709552e+19). Documents
// containing such an integer are encoded from a YAML node tree instead, which
// keeps the number tokens exactly as JSON printed them.
func marshalYAML(data any) ([]byte, error) {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(data); err != nil {
		return nil, err
	}

	payload := escapeYAMLUnsafeRunes(buf.Bytes())

	largeInteger, err := containsIntegerBeyond64Bits(payload)
	if err != nil {
		return nil, err
	}
	if !largeInteger {
		return yaml.JSONToYAML(payload)
	}

	return jsonToExactYAML(payload)
}

// containsIntegerBeyond64Bits reports whether the JSON document has an
// integer token that fits neither int64 nor uint64.
func containsIntegerBeyond64Bits(payload []byte) (bool, error) {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()

	var document any
	if err := decoder.Decode(&document); err != nil {
		return false, err
	}

	return hasIntegerBeyond64Bits(document), nil
}

func hasIntegerBeyond64Bits(value any) bool {
	switch typed := value.(type) {
	case json.Number:
		token := typed.String()
		if strings.ContainsAny(token, ".eE") {
			return false
		}
		if _, err := strconv.ParseInt(token, 10, 64); err == nil {
			return false
		}
		_, err := strconv.ParseUint(token, 10, 64)
		return err != nil
	case []any:
		for _, item := range typed {
			if hasIntegerBeyond64Bits(item) {
				return true
			}
		}
	case map[string]any:
		for _, item := range typed {
			if hasIntegerBeyond64Bits(item) {
				return true
			}
		}
	}

	return false
}

// jsonToExactYAML renders JSON as YAML without resolving numbers into Go
// values, so integers beyond 64 bits keep their digits. JSON is valid YAML,
// so the payload is parsed straight into a node tree and emitted in block
// style. It is only used when the document has an integer beyond 64 bits.
func jsonToExactYAML(payload []byte) ([]byte, error) {
	var document yamlv3.Node
	if err := yamlv3.Unmarshal(payload, &document); err != nil {
		return nil, err
	}

	normalizeYAMLNode(&document)

	var out bytes.Buffer
	encoder := yamlv3.NewEncoder(&out)
	encoder.SetIndent(2)
	encoder.CompactSeqIndent()
	if err := encoder.Encode(&document); err != nil {
		return nil, err
	}
	if err := encoder.Close(); err != nil {
		return nil, err
	}

	return out.Bytes(), nil
}

// normalizeYAMLNode switches the flow-style JSON tree to block style and
// sorts mapping keys, matching the yaml.v2 output used for other documents.
func normalizeYAMLNode(node *yamlv3.Node) {
	node.Style = 0
	if node.Kind == yamlv3.MappingNode {
		type pair struct{ key, value *yamlv3.Node }
		pairs := make([]pair, 0, len(node.Content)/2)
		for i := 0; i+1 < len(node.Content); i += 2 {
			pairs = append(pairs, pair{node.Content[i], node.Content[i+1]})
		}
		sort.SliceStable(pairs, func(i, j int) bool { return pairs[i].key.Value < pairs[j].key.Value })
		node.Content = node.Content[:0]
		for _, item := range pairs {
			node.Content = append(node.Content, item.key, item.value)
		}
	}
	for _, child := range node.Content {
		normalizeYAMLNode(child)
	}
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
