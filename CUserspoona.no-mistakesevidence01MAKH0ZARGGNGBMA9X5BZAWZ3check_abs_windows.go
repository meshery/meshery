package main

import (
	"fmt"
	"path/filepath"
)

func main() {
	p := `C:\work\wanted`
	fmt.Printf("IsAbs: %v\n", filepath.IsAbs(p))
}
