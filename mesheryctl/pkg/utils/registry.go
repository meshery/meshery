package utils

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	meshkitRegistryUtils "github.com/meshery/meshkit/registry"
	"github.com/meshery/meshkit/utils"
)

type SystemType int

const (
	Meshery SystemType = iota
	Docs
	RemoteProvider
	shouldRegisterColIndex = -1
)

func (dt SystemType) String() string {
	switch dt {
	case Meshery:
		return "meshery"

	case Docs:
		return "docs"

	case RemoteProvider:
		return "remote-provider"
	}
	return ""
}

func GetIndexForRegisterCol(cols []string, shouldRegister string) int {
	if shouldRegisterColIndex != -1 {
		return shouldRegisterColIndex
	}

	for index, col := range cols {
		if col == shouldRegister {
			return index
		}
	}
	return shouldRegisterColIndex
}

func GenerateMDXStyleDocs(model meshkitRegistryUtils.ModelCSV, components []meshkitRegistryUtils.ComponentCSV, modelPath, imgPath string) error {
	// ../src/collections/integrations ../src/collections/integrations
	modelName := utils.FormatName(model.Model)
	// create dir for model
	modelRelDir := filepath.Join("../", modelPath, modelName)
	modelDir, err := filepath.Abs(modelRelDir)
	if err != nil {
		return ErrGenerateModelDocs("resolving model output path", modelRelDir, err)
	}
	err = os.MkdirAll(modelDir, 0o755)
	if err != nil {
		return ErrGenerateModelDocs("creating model directory", modelDir, err)
	}

	// create img for model
	imgRelBase := filepath.Join("../", imgPath)
	imgsOutputPath, err := filepath.Abs(imgRelBase)
	if err != nil {
		return ErrGenerateModelDocs("resolving icons output path", imgRelBase, err)
	}
	imgDir := filepath.Join(imgsOutputPath, modelName)
	err = os.MkdirAll(imgDir, 0o755)
	if err != nil {
		return ErrGenerateModelDocs("creating icons directory", imgDir, err)
	}

	// create dir for color model icons
	iconsDir := filepath.Join(imgDir, "icons", "color")
	err = os.MkdirAll(iconsDir, 0o755)
	if err != nil {
		return ErrGenerateModelDocs("creating color icons directory", iconsDir, err)
	}

	colorIconPath := filepath.Join(iconsDir, modelName+"-color.svg")
	err = utils.WriteToFile(colorIconPath, model.SVGColor)
	if err != nil {
		return ErrGenerateModelDocs("writing color icon", colorIconPath, err)
	}

	// create dir for white model icons alongside color icons under imgDir
	iconsDir = filepath.Join(imgDir, "icons", "white")
	err = os.MkdirAll(iconsDir, 0o755)
	if err != nil {
		return ErrGenerateModelDocs("creating white icons directory", iconsDir, err)
	}

	whiteIconPath := filepath.Join(iconsDir, modelName+"-white.svg")
	err = utils.WriteToFile(whiteIconPath, model.SVGWhite)
	if err != nil {
		return ErrGenerateModelDocs("writing white icon", whiteIconPath, err)
	}

	// generate components metadata and create svg files
	compIconsSubDir := filepath.Join("icons", "components")
	componentMetadata, err := meshkitRegistryUtils.CreateComponentsMetadataAndCreateSVGsForMDXStyle(model, components, modelDir, compIconsSubDir)
	if err != nil {
		return ErrGenerateModelDocs("creating component metadata and SVGs", modelDir, err)
	}

	// generate markdown file
	md := model.CreateMarkDownForMDXStyle(componentMetadata)
	mdxPath := filepath.Join(modelDir, "index.mdx")
	err = utils.WriteToFile(mdxPath, md)
	if err != nil {
		return ErrGenerateModelDocs("writing markdown file", mdxPath, err)
	}

	return nil
}

func ResolveMesheryIOPagesRoot(modelsOut string) (string, error) {
	cleaned := filepath.Clean(modelsOut)
	vol := filepath.VolumeName(cleaned)
	slashRest := filepath.ToSlash(strings.TrimPrefix(cleaned, vol))
	hasRoot := strings.HasPrefix(slashRest, "/")
	segments := strings.Split(strings.TrimPrefix(slashRest, "/"), "/")
	for i, seg := range segments {
		if seg == "meshery.io" {
			parts := make([]string, 0, i+4)
			if vol != "" || hasRoot {
				root := vol
				if hasRoot {
					root += string(filepath.Separator)
				}
				parts = append(parts, root)
			}
			parts = append(parts, segments[:i]...)
			parts = append(parts, "meshery.io", "collections", "_models")
			return filepath.Abs(filepath.Join(parts...))
		}
	}
	return "", fmt.Errorf("website output format %q requires models output path %q to contain a %q path segment", "js", modelsOut, "meshery.io")
}

func GenerateJSStyleDocs(model meshkitRegistryUtils.ModelCSV, docsJSON string, components []meshkitRegistryUtils.ComponentCSV, relationships []meshkitRegistryUtils.RelationshipCSV, modelPath, imgPath string) (result string, err error) {
	// ../../meshery.io/integrations ../meshery.io/assets/images/integration
	modelName := utils.FormatName(model.Model)
	pagesRoot, err := ResolveMesheryIOPagesRoot(modelPath)
	if err != nil {
		return "", err
	}
	componentsCount := len(components)
	relationshipsCount := len(relationships)
	// ./../meshery.io/integrations ../meshery.io/assets/images/integration
	iconDir := filepath.Join(filepath.Join(strings.Split(imgPath, "/")[1:]...), modelName) // "../images", "integrations"

	// generate data.js file
	jsonItem := model.CreateJSONItem(iconDir)
	docsJSON += jsonItem + ","

	// create color dir for icons
	imgsOutputPath, _ := filepath.Abs(filepath.Join("../", imgPath, modelName))
	colorIconsDir := filepath.Join(imgsOutputPath, "icons", "color")
	// create svg dir
	err = os.MkdirAll(colorIconsDir, 0777)
	if err != nil {
		return "", err
	}

	// write color svg
	err = utils.WriteToFile(filepath.Join(colorIconsDir, modelName+"-color.svg"), model.SVGColor)
	if err != nil {
		return "", err
	}

	// create white dir for icons
	whiteIconsDir := filepath.Join(imgsOutputPath, "icons", "white")
	// create svg dir
	err = os.MkdirAll(whiteIconsDir, 0777)
	if err != nil {
		return "", err
	}

	// write white svg
	err = utils.WriteToFile(filepath.Join(whiteIconsDir, modelName+"-white.svg"), model.SVGWhite)
	if err != nil {
		return "", err
	}

	mdDir := filepath.Join(pagesRoot, modelName)

	err = os.MkdirAll(mdDir, 0777)
	if err != nil {
		return "", err
	}

	_imgOutputPath := filepath.Join(imgsOutputPath, "components")
	_iconsSubDir := filepath.Join(filepath.Join(strings.Split(imgPath, "meshery.io/")[1:]...), modelName, "components")
	componentMetadata, err := meshkitRegistryUtils.CreateComponentsMetadataAndCreateSVGsForMDStyle(model, components, _imgOutputPath, _iconsSubDir)
	if err != nil {
		return "", err
	}
	relationshipMetadata, err := meshkitRegistryUtils.CreateRelationshipsMetadata(model, relationships)
	if err != nil {
		return "", err
	}

	// generate markdown file
	md := model.CreateMarkDownForMDStyle(componentMetadata, relationshipMetadata, componentsCount, relationshipsCount, "mesheryio")
	file, err := os.Create(filepath.Join(mdDir, modelName+".md"))
	if err != nil {
		return "", err
	}
	defer func() {
		if cerr := file.Close(); cerr != nil && err == nil {
			result, err = "", cerr
		}
	}()

	_, err = io.WriteString(file, md)
	if err != nil {
		return "", err
	}

	return docsJSON, nil
}

func GenerateMDStyleDocs(model meshkitRegistryUtils.ModelCSV, components []meshkitRegistryUtils.ComponentCSV, relationships []meshkitRegistryUtils.RelationshipCSV, modelPath, imgPath string) (err error) {

	modelName := utils.FormatName(model.Model)
	componentsCount := len(components)
	relationshipsCount := len(relationships)
	// dir for markdown
	modelsOutputPath, err := filepath.Abs(filepath.Join("../", modelPath))
	if err != nil {
		return ErrGenerateModelDocs("resolving model output path", filepath.Join("../", modelPath), err)
	}
	mdDir := filepath.Join(modelsOutputPath, modelName)
	err = os.MkdirAll(mdDir, 0o755)
	if err != nil {
		return ErrGenerateModelDocs("creating model directory", mdDir, err)
	}

	// dir for icons
	imgsOutputPath, err := filepath.Abs(filepath.Join("../", imgPath, modelName))
	if err != nil {
		return ErrGenerateModelDocs("resolving icons output path", filepath.Join("../", imgPath, modelName), err)
	}
	iconsDir := filepath.Join(imgsOutputPath)
	err = os.MkdirAll(iconsDir, 0777)
	if err != nil {
		return ErrGenerateModelDocs("creating icons directory", iconsDir, err)
	}

	// for color icons
	colorIconsDir := filepath.Join(iconsDir, "icons", "color")
	err = os.MkdirAll(colorIconsDir, 0777)
	if err != nil {
		return ErrGenerateModelDocs("creating color icons directory", colorIconsDir, err)
	}

	err = utils.WriteToFile(filepath.Join(colorIconsDir, modelName+"-color.svg"), model.SVGColor)
	if err != nil {
		return ErrGenerateModelDocs("writing color icon", filepath.Join(colorIconsDir, modelName+"-color.svg"), err)
	}

	// for white icons
	whiteIconsDir := filepath.Join(iconsDir, "icons", "white")
	err = os.MkdirAll(whiteIconsDir, 0777)
	if err != nil {
		return ErrGenerateModelDocs("creating white icons directory", whiteIconsDir, err)
	}

	err = utils.WriteToFile(filepath.Join(whiteIconsDir, modelName+"-white.svg"), model.SVGWhite)
	if err != nil {
		return ErrGenerateModelDocs("writing white icon", filepath.Join(whiteIconsDir, modelName+"-white.svg"), err)
	}

	// generate components metadata and create svg files
	_iconsSubDir := filepath.Join("extensions", "models", modelName, "components")
	_imgOutputPath := filepath.Join(imgsOutputPath, "components")
	componentMetadata, err := meshkitRegistryUtils.CreateComponentsMetadataAndCreateSVGsForMDStyle(model, components, _imgOutputPath, _iconsSubDir)
	if err != nil {
		return ErrGenerateModelDocs("creating component metadata and SVGs", _imgOutputPath, err)
	}
	relationshipMetadata, err := meshkitRegistryUtils.CreateRelationshipsMetadata(model, relationships)
	if err != nil {
		return ErrGenerateModelDocs("creating relationship metadata", mdDir, err)
	}

	// generate markdown file
	md := model.CreateMarkDownForMDStyle(componentMetadata, relationshipMetadata, componentsCount, relationshipsCount, "mesherydocs")
	file, err := os.Create(filepath.Join(mdDir, "index.md"))
	if err != nil {
		return ErrGenerateModelDocs("creating markdown file", filepath.Join(mdDir, "index.md"), err)
	}
	defer func() {
		if cerr := file.Close(); cerr != nil && err == nil {
			err = ErrGenerateModelDocs("closing markdown file", filepath.Join(mdDir, "index.md"), cerr)
		}
	}()

	_, err = io.WriteString(file, md)
	if err != nil {
		return ErrGenerateModelDocs("writing markdown file", filepath.Join(mdDir, "index.md"), err)
	}

	return nil
}

func GenerateIcons(model meshkitRegistryUtils.ModelCSV, components []meshkitRegistryUtils.ComponentCSV, imgPath string) error {
	modelName := utils.FormatName(model.Model)

	// Dir for icons
	imgsOutputPath, _ := filepath.Abs(filepath.Join("../", imgPath, modelName))
	iconsDir := filepath.Join(imgsOutputPath)
	err := os.MkdirAll(iconsDir, 0777)
	if err != nil {
		return err
	}

	// For color icons
	colorIconsDir := filepath.Join(iconsDir, "icons", "color")
	err = os.MkdirAll(colorIconsDir, 0777)
	if err != nil {
		return err
	}

	err = utils.WriteToFile(filepath.Join(colorIconsDir, modelName+"-color.svg"), model.SVGColor)
	if err != nil {
		return err
	}

	// For white icons
	whiteIconsDir := filepath.Join(iconsDir, "icons", "white")
	err = os.MkdirAll(whiteIconsDir, 0777)
	if err != nil {
		return err
	}

	err = utils.WriteToFile(filepath.Join(whiteIconsDir, modelName+"-white.svg"), model.SVGWhite)
	if err != nil {
		return err
	}

	// Generate components metadata and create SVG files
	_iconsSubDir := filepath.Join(filepath.Join(strings.Split(imgPath, "/")[1:]...), modelName, "components")
	_imgOutputPath := filepath.Join(imgsOutputPath, "components")
	_, err = meshkitRegistryUtils.CreateComponentsMetadataAndCreateSVGsForMDStyle(model, components, _imgOutputPath, _iconsSubDir)
	if err != nil {
		return err
	}

	return nil
}
