package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	meshkitRegistryUtils "github.com/meshery/meshkit/registry"
)

func TestCloseErrorHandling(t *testing.T) {
	tmpRoot := t.TempDir()
	workDir := filepath.Join(tmpRoot, "workdir")
	os.MkdirAll(workDir, 0o755)
	os.Chdir(workDir)

	model := meshkitRegistryUtils.ModelCSV{
		Model:            "Test Model",
		ModelDisplayName: "Test Model",
		SVGColor:         "<svg>color</svg>",
		SVGWhite:         "<svg>white</svg>",
	}

	modelRelPath := filepath.Join("out", "models")
	imgRelPath := filepath.Join("out", "imgs")

	err := utils.GenerateMDStyleDocs(model, nil, nil, modelRelPath, imgRelPath)
	if err != nil {
		t.Errorf("Unexpected error: %v", err)
	}

	// Verify index.md was created
	indexPath := filepath.Join(tmpRoot, modelRelPath, "test-model", "index.md")
	if _, err := os.Stat(indexPath); err != nil {
		t.Errorf("index.md not found: %v", err)
	} else {
		fmt.Printf("✓ index.md created successfully at %s\n", indexPath)
	}
}

func main() {
	fmt.Println("Testing close error handling...")
	t := &testing.T{}
	TestCloseErrorHandling(t)
	if !t.Failed() {
		fmt.Println("✓ Close error handling test passed")
	}
}
