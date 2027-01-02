package utils

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/meshery/meshkit/encoding"
	"github.com/meshery/meshkit/utils"
	"github.com/meshery/schemas/models/v1beta1/model"
	"github.com/meshery/schemas/models/v1beta3/component"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"
	"gorm.io/gorm"
)

const (
	HelmChartURL          = "https://meshery.io/charts/"
	HelmChartName         = "meshery"
	HelmChartOperatorName = "meshery-operator"
	MesheryFolder         = ".meshery"
	ManifestsFolder       = "manifests"
	RegistryLocation      = ".meshery/models"
	DefVersion            = "1.0.0"
)

// SplitAndTrim splits s on any rune that appears in delims, trims whitespace
// from each resulting field, and discards empty entries. Use this when reading
// delimited values from an environment variable via viper.GetString:
// viper.GetStringSlice does not split a single delimited env-var value into
// multiple slice entries when AutomaticEnv is enabled, so the whole string
// flows through as one element. Pass the full set of expected separator
// characters — e.g. ", \t\n\r" — to accept either comma-separated or
// whitespace-separated configurations, which both forms appear across the
// Meshery manifests in install/.
func SplitAndTrim(s, delims string) []string {
	if s == "" {
		return nil
	}
	fields := strings.FieldsFunc(s, func(r rune) bool {
		return strings.ContainsRune(delims, r)
	})
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

// RecursiveCastMapStringInterfaceToMapStringInterface will convert a
// map[string]interface{} recursively => map[string]interface{}
func RecursiveCastMapStringInterfaceToMapStringInterface(in map[string]interface{}) map[string]interface{} {
	res := ConvertMapInterfaceMapString(in)
	out, ok := res.(map[string]interface{})
	if !ok {
		fmt.Println("failed to cast")
	}

	return out
}

// ConvertMapInterfaceMapString converts map[interface{}]interface{} => map[string]interface{}
//
// It will also convert []interface{} => []string
func ConvertMapInterfaceMapString(v interface{}) interface{} {
	switch x := v.(type) {
	case map[interface{}]interface{}:
		m := map[string]interface{}{}
		for k, v2 := range x {
			switch k2 := k.(type) {
			case string:
				m[k2] = ConvertMapInterfaceMapString(v2)
			default:
				m[fmt.Sprint(k)] = ConvertMapInterfaceMapString(v2)
			}
		}
		v = m

	case []interface{}:
		for i, v2 := range x {
			x[i] = ConvertMapInterfaceMapString(v2)
		}

	case map[string]interface{}:
		for k, v2 := range x {
			x[k] = ConvertMapInterfaceMapString(v2)
		}
	}

	return v
}

// FlattenMap flattens the given map and writes the flattened map in the dest
func FlattenMap(prefix string, src map[string]interface{}, dest map[string]interface{}) {
	if len(prefix) > 0 {
		prefix += "."
	}

	for k, v := range src {
		switch cnode := v.(type) {
		case map[string]interface{}:
			if strings.ContainsAny(k, ".") {
				FlattenMap(prefix+"["+k+"]", cnode, dest)
			} else {
				FlattenMap(prefix+k, cnode, dest)
			}
		case []interface{}:
			for i, v := range cnode {
				switch ccNode := v.(type) {
				case map[string]interface{}:
					FlattenMap(prefix+k+"."+strconv.Itoa(i), ccNode, dest)
				default:
					dest[prefix+k+"."+strconv.Itoa(i)] = v
				}
			}
		default:
			dest[prefix+k] = v
		}
	}
}

// ToMapStringInterface takes in data of type interface and returns
// a map[string]interface{} from that data
//
// If the conversion fails then returns an empty map
func ToMapStringInterface(mp interface{}) map[string]interface{} {
	byt, err := json.Marshal(mp)
	if err != nil {
		return map[string]interface{}{}
	}

	res := map[string]interface{}{}
	if err := json.Unmarshal(byt, &res); err != nil {
		return map[string]interface{}{}
	}

	return res
}

const UI = "../../ui/public/static/img/meshmodels" //Relative to cmd/main.go

var (
	uiSVGPathsMu sync.Mutex
	UISVGPaths   []string
)

func IsSafePathSegment(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsAny(s, "/\\") && filepath.Base(s) == s
}

func isPathWithinBase(base, target string) bool {
	cleanBase := filepath.Clean(base)
	cleanTarget := filepath.Clean(target)
	rel, err := filepath.Rel(cleanBase, cleanTarget)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func writeSVGHelper(svgColor, svgWhite, svgComplete string, dirname, filename string) (svgColorPath, svgWhitePath, svgCompletePath string) {
	if !IsSafePathSegment(dirname) || !IsSafePathSegment(filename) {
		return "", "", ""
	}
	targetDir := filepath.Join(UI, dirname)
	if !isPathWithinBase(UI, targetDir) {
		return "", "", ""
	}

	filename = strings.ToLower(filename)
	successCreatingDirectory := false
	defer func() {
		if successCreatingDirectory {
			uiSVGPathsMu.Lock()
			UISVGPaths = append(UISVGPaths, targetDir)
			uiSVGPathsMu.Unlock()
		}
	}()
	if svgColor != "" {
		path := filepath.Join(UI, dirname, "color")
		err := os.MkdirAll(path, 0777)
		if err != nil {
			fmt.Println(err)
			return
		}
		successCreatingDirectory = true

		err = os.WriteFile(filepath.Join(path, filename+"-color.svg"), []byte(svgColor), 0644)
		if err != nil {
			fmt.Println(err)
			return
		}
		svgColorPath = getRelativePathForAPI(filepath.Join(dirname, "color", filename+"-color.svg")) //Replace the actual SVG with path to SVG

	}

	if svgWhite != "" {
		path := filepath.Join(UI, dirname, "white")
		err := os.MkdirAll(path, 0777)
		if err != nil {
			fmt.Println(err)
			return
		}
		successCreatingDirectory = true

		err = os.WriteFile(filepath.Join(path, filename+"-white.svg"), []byte(svgWhite), 0644)
		if err != nil {
			fmt.Println(err)
			return
		}
		svgWhitePath = getRelativePathForAPI(filepath.Join(dirname, "white", filename+"-white.svg")) //Replace the actual SVG with path to SVG

	}
	if svgComplete != "" {
		path := filepath.Join(UI, dirname, "complete")
		err := os.MkdirAll(path, 0777)
		if err != nil {
			fmt.Println(err)
			return
		}
		successCreatingDirectory = true

		err = os.WriteFile(filepath.Join(path, filename+"-complete.svg"), []byte(svgComplete), 0644)
		if err != nil {
			fmt.Println(err)
			return
		}
		svgCompletePath = getRelativePathForAPI(filepath.Join(dirname, "complete", filename+"-complete.svg")) //Replace the actual SVG with path to SVG

	}
	return
}
func WriteSVGsOnFileSystem(comp *component.ComponentDefinition) {
	if comp == nil || comp.Model == nil {
		return
	}

	if comp.Styles != nil {
		writeSVGHelper(
			comp.Styles.SvgColor,
			comp.Styles.SvgWhite,
			comp.Styles.SvgComplete,
			comp.Model.Name,
			comp.Component.Kind) //Write SVG on components
	}

	if comp.Model.Metadata != nil {
		svgComplete := ""
		if comp.Model.Metadata.SvgComplete != nil {
			svgComplete = *comp.Model.Metadata.SvgComplete
		}
		writeSVGHelper(
			comp.Model.Metadata.SvgColor,
			comp.Model.Metadata.SvgWhite,
			svgComplete,
			comp.Model.Name,
			comp.Model.Name) //Write SVG on models
	}
}

func DeleteSVGsFromFileSystem() {
	uiSVGPathsMu.Lock()
	paths := make([]string, len(UISVGPaths))
	copy(paths, UISVGPaths)
	uiSVGPathsMu.Unlock()

	for _, path := range paths {
		if path == "" || !isPathWithinBase(UI, path) {
			continue
		}
		if err := os.RemoveAll(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			fmt.Println(err)
		}
	}
}
func getRelativePathForAPI(path string) string {
	ui := strings.TrimPrefix(UI, "../../")
	return filepath.Join(ui, path)
}

func SliceContains(elements []string, name string) bool {
	for _, ele := range elements {
		if strings.Contains(strings.ToLower(name), ele) {
			return true
		}
	}
	return false
}

// Filesystem markers used by GetPlatform. They are variables so tests can
// point them at fixtures instead of depending on the host.
var (
	kubernetesServiceAccountPath = "/var/run/secrets/kubernetes.io/serviceaccount"
	dockerMarkerPath             = "/.dockerenv"
)

func GetPlatform() string {
	// A Pod satisfies the container check as well: it may carry /.dockerenv
	// when the node runs a Docker runtime or the Pod mounts a Docker socket.
	// The Kubernetes markers therefore win, so adapter deploy and undeploy
	// keep using the Kubernetes lifecycle.
	if _, err := os.Stat(kubernetesServiceAccountPath); err == nil &&
		os.Getenv("KUBERNETES_SERVICE_HOST") != "" &&
		os.Getenv("KUBERNETES_SERVICE_PORT") != "" {

		// kubernetes means running Meshery Server inside a Kubernetes cluster
		return "kubernetes"
	}

	if isRunningInContainer() {
		// docker means running Meshery Server inside a Docker container
		return "docker"
	}

	// local means running Meshery Server locally
	return "local"
}

// isRunningInContainer returns true if the process is running inside a container
// this code is taken from https://github.com/moby/libnetwork/blob/master/drivers/bridge/setup_bridgenetfiltering.go
func isRunningInContainer() bool {
	_, err := os.Stat(dockerMarkerPath)
	return !os.IsNotExist(err)
}

// SanitizeFileName strips any directory components and inserts a "-*"
// temp-file wildcard before the final file extension (or appends "-*" when no
// extension is present) for use as an os.CreateTemp pattern.
func SanitizeFileName(fileName string) string {
	fileName = filepath.Base(fileName)
	if fileName == "." || fileName == ".." || fileName == string(filepath.Separator) {
		fileName = ""
	}

	extensionIndex := strings.LastIndex(fileName, ".")
	if extensionIndex < 0 {
		return fileName + "-*"
	}

	return fileName[:extensionIndex] + "-*." + fileName[extensionIndex+1:]
}

func GetComponentFieldPathFromK8sFieldPath(path string) (newpath string) {
	if strings.HasPrefix(path, "metadata.") {
		path = strings.TrimPrefix(path, "metadata.")
		paths := strings.Split(path, ".")
		if len(paths) != 0 {
			if paths[0] == "name" || paths[0] == "namespace" || paths[0] == "labels" || paths[0] == "annotations" {
				return paths[0]
			}
		}
		return
	}
	return fmt.Sprintf("%s.%s", "settings", path)
}

// FormatK8sMessage prunes the diff part present in the k8s response message.
// Diff corresponds to the previous change and applied change, and doesn't contain any info which can be helpful to the user.
// If we want we can show this in a CodeEditor component.
func FormatK8sMessage(message string) string {
	exp, err := regexp.Compile(`(/?[a-zA-Z]).*\n([-,+])+`)
	if err != nil {
		return message
	}
	index := exp.FindStringIndex(message)
	if index == nil {
		return message
	}
	// If index is not nil, there will always be an array of length 2.
	// 0th index since we want the start index of matched string.
	return message[:index[0]]
}

func MarshalAndUnmarshal[k any, v any](val k) (unmarshalledvalue v, err error) {
	data, err := utils.Marshal(val)
	if err != nil {
		return
	}

	err = encoding.Unmarshal([]byte(data), &unmarshalledvalue)
	if err != nil {
		return
	}
	return
}

type JSONMap map[string]interface{}

// Value converts the JSON map to a database value.
func (j JSONMap) Value() (driver.Value, error) {
	return json.Marshal(j)
}

// Scan converts the database value to a JSON map.
func (j *JSONMap) Scan(value interface{}) error {
	bytes, ok := value.([]byte)
	if !ok {
		return errors.New("type assertion to []byte failed")
	}
	return json.Unmarshal(bytes, j)
}

// ApplyFilters applies dynamic filters to the GORM query
func ApplyFilters(query *gorm.DB, filter string, dynamicKeys []string) *gorm.DB {
	if filter != "" {
		filterArr := strings.Split(filter, " ")
		filterKey := filterArr[0]
		filterVal := strings.Join(filterArr[1:], " ")

		switch filterKey {
		case "deleted_at":
			// Handle deleted_at filter
			if filterVal == "Deleted" {
				query = query.Where("deleted_at IS NOT NULL")
			} else {
				query = query.Where("deleted_at IS NULL")
			}
		default:
			// Handle dynamic keys
			for _, key := range dynamicKeys {
				if filterKey == key {
					query = query.Where(fmt.Sprintf("%s = ?", filterKey), filterVal)
					break
				}
			}
		}
	}

	return query
}

func FormatToTitleCase(s string) string {
	c := cases.Title(language.English)
	return c.String(s)
}
func ExtractFile(filePath string, destDir string) error {

	if utils.IsTarGz(filePath) {
		return utils.ExtractTarGz(destDir, filePath)
	} else if utils.IsZip(filePath) {
		return utils.ExtractZip(destDir, filePath)
	}
	return utils.ErrExtractType
}
func ConvertToJSONCompatible(data interface{}) interface{} {
	switch v := data.(type) {
	case map[interface{}]interface{}:
		m := make(map[string]interface{})
		for key, value := range v {
			// String keys win collisions with non-string keys that stringify to the
			// same name, regardless of map iteration order.
			if s, ok := key.(string); ok {
				m[s] = ConvertToJSONCompatible(value)
			} else {
				k := fmt.Sprint(key)
				if _, exists := m[k]; !exists {
					m[k] = ConvertToJSONCompatible(value)
				}
			}
		}
		return m
	case map[string]interface{}:
		m := make(map[string]interface{}, len(v))
		for key, value := range v {
			m[key] = ConvertToJSONCompatible(value)
		}
		return m
	case []interface{}:
		for i, item := range v {
			v[i] = ConvertToJSONCompatible(item)
		}
	}
	return data
}
func ReplaceSVGData(model *model.ModelDefinition) error {
	// Function to read SVG data from file
	readSVGData := func(path string) (string, error) {
		path = "../../" + path
		svgData, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		return string(svgData), nil
	}

	// Replace SVG paths with actual data in metadata
	metadata := model.Metadata
	if metadata.SvgColor != "" {
		svgData, err := readSVGData(metadata.SvgColor)
		if err == nil {
			metadata.SvgColor = svgData
		} else {
			return err
		}
	}
	if metadata.SvgWhite != "" {
		svgData, err := readSVGData(metadata.SvgWhite)
		if err == nil {
			metadata.SvgWhite = svgData
		} else {
			return err
		}
	}
	components, ok := model.Components.([]component.ComponentDefinition)
	if !ok {
		return fmt.Errorf("invalid type for Components field")
	}
	// Replace SVG paths with actual data in components
	for i := range components {
		compStyle := components[i].Styles
		if compStyle != nil {
			svgColor, err := readSVGData(compStyle.SvgColor)
			if err == nil {
				compStyle.SvgColor = svgColor
			} else {
				return err
			}
			svgWhite, err := readSVGData(compStyle.SvgWhite)
			if err == nil {
				compStyle.SvgWhite = svgWhite
			} else {
				return err
			}
		}
		components[i].Styles = compStyle
	}
	model.Components = components
	return nil
}
func CreateVersionedDirectoryForModelAndComp(version, modelName string) (string, string, error) {
	if !IsSafePathSegment(modelName) {
		return "", "", ErrInvalidModelPath(fmt.Sprintf("invalid model name %q: must be a single path component", modelName))
	}
	if !IsSafePathSegment(version) {
		return "", "", ErrInvalidModelPath(fmt.Sprintf("invalid model version %q: must be a single path component", version))
	}
	modelLocation := filepath.Join(os.Getenv("HOME"), RegistryLocation)
	modelDirPath := filepath.Join(modelLocation, modelName, version, DefVersion)
	if !isPathWithinBase(modelLocation, modelDirPath) {
		return "", "", ErrInvalidModelPath("invalid model path: escapes registry directory")
	}
	err := utils.CreateDirectory(modelDirPath)
	if err != nil {
		return "", "", err
	}

	compDirPath := filepath.Join(modelDirPath, "components")
	err = utils.CreateDirectory(compDirPath)
	return modelDirPath, compDirPath, err
}
func CopyDirectory(src string, dst string) error {
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}

	for _, entry := range entries {
		srcPath := filepath.Join(src, entry.Name())
		dstPath := filepath.Join(dst, entry.Name())

		info, err := entry.Info()
		if err != nil {
			return err
		}

		if info.IsDir() {
			if err := os.MkdirAll(dstPath, info.Mode()); err != nil {
				return err
			}
			if err := CopyDirectory(srcPath, dstPath); err != nil {
				return err
			}
		} else {
			if err := copyFile(srcPath, dstPath); err != nil {
				return err
			}
		}
	}
	return nil
}

func copyFile(src, dst string) (err error) {
	srcFile, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := srcFile.Close(); err == nil && closeErr != nil {
			err = closeErr
		}
	}()

	dstFile, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := dstFile.Close(); err == nil && closeErr != nil {
			err = closeErr
		}
	}()

	if _, err := io.Copy(dstFile, srcFile); err != nil {
		return err
	}

	// Ensure the destination file has the same permissions as the source
	srcInfo, err := os.Stat(src)
	if err != nil {
		return err
	}
	return os.Chmod(dst, srcInfo.Mode())
}

func WriteEscaped(w http.ResponseWriter, data []byte, contentType string) (int, error) {
	if contentType == "" {
		contentType = "text/plain; charset=utf-8"
	}
	w.Header().Set("Content-Type", contentType)
	escaped := template.HTMLEscapeString(string(data))
	return w.Write([]byte(escaped))
}
