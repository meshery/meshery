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
	modelDir, _ := filepath.Abs(filepath.Join("../", modelPath, modelName))
	err := os.MkdirAll(modelDir, 0o755)
	if err != nil {
		return fmt.Errorf("creating model directory: %w", err)
	}

	// create img for model
	imgsOutputPath, _ := filepath.Abs(filepath.Join("../", imgPath))
	imgDir := filepath.Join(imgsOutputPath, modelName)
	err = os.MkdirAll(imgDir, 0o755)
	if err != nil {
		return fmt.Errorf("creating image directory: %w", err)
	}

	// create dir for color model icons
	iconsDir := filepath.Join(imgDir, "icons", "color")
	err = os.MkdirAll(iconsDir, 0o755)
	if err != nil {
		return fmt.Errorf("creating color icons directory: %w", err)
	}

	err = utils.WriteToFile(filepath.Join(iconsDir, modelName+"-color.svg"), model.SVGColor)
	if err != nil {
		return fmt.Errorf("writing color icon: %w", err)
	}

	// create dir for white model icons
	iconsDir = filepath.Join(modelDir, "icons", "white")
	err = os.MkdirAll(iconsDir, 0o755)
	if err != nil {
		return fmt.Errorf("creating white icons directory: %w", err)
	}

	err = utils.WriteToFile(filepath.Join(iconsDir, modelName+"-white.svg"), model.SVGWhite)
	if err != nil {
		return fmt.Errorf("writing white icon: %w", err)
	}

	// generate components metadata and create svg files
	compIconsSubDir := filepath.Join("icons", "components")
	componentMetadata, err := meshkitRegistryUtils.CreateComponentsMetadataAndCreateSVGsForMDXStyle(model, components, modelDir, compIconsSubDir)
	if err != nil {
		return fmt.Errorf("creating component metadata and SVGs: %w", err)
	}

	// generate markdown file
	md := model.CreateMarkDownForMDXStyle(componentMetadata)
	err = utils.WriteToFile(filepath.Join(modelDir, "index.mdx"), md)
	if err != nil {
		return fmt.Errorf("writing markdown file: %w", err)
	}

	return nil
}

func GenerateJSStyleDocs(model meshkitRegistryUtils.ModelCSV, docsJSON string, components []meshkitRegistryUtils.ComponentCSV, relationships []meshkitRegistryUtils.RelationshipCSV, modelPath, imgPath string) (string, error) {
	// ../../meshery.io/integrations ../meshery.io/assets/images/integration
	modelName := utils.FormatName(model.Model)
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
	err := os.MkdirAll(colorIconsDir, 0o755)
	if err != nil {
		return "", fmt.Errorf("creating color icons directory: %w", err)
	}

	// write color svg
	err = utils.WriteToFile(filepath.Join(colorIconsDir, modelName+"-color.svg"), model.SVGColor)
	if err != nil {
		return "", fmt.Errorf("writing color icon: %w", err)
	}

	// create white dir for icons
	whiteIconsDir := filepath.Join(imgsOutputPath, "icons", "white")
	// create svg dir
	err = os.MkdirAll(whiteIconsDir, 0o755)
	if err != nil {
		return "", fmt.Errorf("creating white icons directory: %w", err)
	}

	// write white svg
	err = utils.WriteToFile(filepath.Join(whiteIconsDir, modelName+"-white.svg"), model.SVGWhite)
	if err != nil {
		return "", fmt.Errorf("writing white icon: %w", err)
	}

	parts := strings.Split(modelPath, "meshery.io")
	modelCollections := filepath.Join(parts[0], "meshery.io", "collections", "_models", modelName)

	err = os.MkdirAll(modelCollections, 0o755)
	if err != nil {
		return "", fmt.Errorf("creating model collections directory: %w", err)
	}
	mdDir, _ := filepath.Abs(filepath.Join(modelCollections))

	_imgOutputPath := filepath.Join(imgsOutputPath, "components")
	_iconsSubDir := filepath.Join(filepath.Join(strings.Split(imgPath, "meshery.io/")[1:]...), modelName, "components")
	componentMetadata, err := meshkitRegistryUtils.CreateComponentsMetadataAndCreateSVGsForMDStyle(model, components, _imgOutputPath, _iconsSubDir)
	if err != nil {
		return "", fmt.Errorf("creating component metadata and SVGs: %w", err)
	}
	relationshipMetadata, err := meshkitRegistryUtils.CreateRelationshipsMetadata(model, relationships)
	if err != nil {
		return "", fmt.Errorf("creating relationship metadata: %w", err)
	}

	// generate markdown file
	md := model.CreateMarkDownForMDStyle(componentMetadata, relationshipMetadata, componentsCount, relationshipsCount, "mesheryio")
	file, err := os.Create(filepath.Join(mdDir, modelName+".md"))
	if err != nil {
		return "", fmt.Errorf("creating markdown file: %w", err)
	}
	defer func() { _ = file.Close() }()

	_, err = io.WriteString(file, md)
	if err != nil {
		return "", fmt.Errorf("writing markdown file: %w", err)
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
	mdDir := filepath.Join(modelsOutputPath, modelName) // path, "extensions", "models"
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
	err = os.MkdirAll(iconsDir, 0o755)
	if err != nil {
		return ErrGenerateModelDocs("creating icons directory", iconsDir, err)
	}

	// for color icons
	colorIconsDir := filepath.Join(iconsDir, "icons", "color")
	err = os.MkdirAll(colorIconsDir, 0o755)
	if err != nil {
		return ErrGenerateModelDocs("creating color icons directory", colorIconsDir, err)
	}

	err = utils.WriteToFile(filepath.Join(colorIconsDir, modelName+"-color.svg"), model.SVGColor)
	if err != nil {
		return ErrGenerateModelDocs("writing color icon", filepath.Join(colorIconsDir, modelName+"-color.svg"), err)
	}

	// for white icons
	whiteIconsDir := filepath.Join(iconsDir, "icons", "white")
	err = os.MkdirAll(whiteIconsDir, 0o755)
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
	err := os.MkdirAll(iconsDir, 0o755)
	if err != nil {
		return fmt.Errorf("creating icons directory: %w", err)
	}

	// For color icons
	colorIconsDir := filepath.Join(iconsDir, "icons", "color")
	err = os.MkdirAll(colorIconsDir, 0o755)
	if err != nil {
		return fmt.Errorf("creating color icons directory: %w", err)
	}

	err = utils.WriteToFile(filepath.Join(colorIconsDir, modelName+"-color.svg"), model.SVGColor)
	if err != nil {
		return fmt.Errorf("writing color icon: %w", err)
	}

	// For white icons
	whiteIconsDir := filepath.Join(iconsDir, "icons", "white")
	err = os.MkdirAll(whiteIconsDir, 0o755)
	if err != nil {
		return fmt.Errorf("creating white icons directory: %w", err)
	}

	err = utils.WriteToFile(filepath.Join(whiteIconsDir, modelName+"-white.svg"), model.SVGWhite)
	if err != nil {
		return fmt.Errorf("writing white icon: %w", err)
	}

	// Generate components metadata and create SVG files
	_iconsSubDir := filepath.Join(filepath.Join(strings.Split(imgPath, "/")[1:]...), modelName, "components")
	_imgOutputPath := filepath.Join(imgsOutputPath, "components")
	_, err = meshkitRegistryUtils.CreateComponentsMetadataAndCreateSVGsForMDStyle(model, components, _imgOutputPath, _iconsSubDir)
	if err != nil {
		return fmt.Errorf("creating component metadata and SVGs: %w", err)
	}

	return nil
}
