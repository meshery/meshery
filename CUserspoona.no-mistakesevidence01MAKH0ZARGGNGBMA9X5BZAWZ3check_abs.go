package main

import (
	"fmt"
	"path/filepath"
)

func main() {
	p := "/work/wanted"
	fmt.Printf("IsAbs: %v\n", filepath.IsAbs(p))
	fmt.Printf("Clean: %s\n", filepath.Clean(p))
}
