package main

import (
	"fmt"
	"os"
	"path/filepath"
)

func resolveRemoteProviderModelsDir(cwd, outputPath string) (string, error) {
	if filepath.IsAbs(outputPath) {
		return filepath.Clean(outputPath), nil
	}
	return filepath.Abs(filepath.Join(cwd, "..", outputPath))
}

func main() {
	cwd := "/work/run"
	outputPath := "/work/wanted"
	got, err := resolveRemoteProviderModelsDir(cwd, outputPath)
	if err != nil {
		fmt.Printf("error: %v\n", err)
		os.Exit(1)
	}
	if got != "/work/wanted" {
		fmt.Printf("expected /work/wanted, got %s\n", got)
		os.Exit(1)
	}
	fmt.Println("success")
}
