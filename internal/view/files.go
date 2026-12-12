package view

import (
	"os"
	"path/filepath"
)

func readFile(p string) ([]byte, error) { return os.ReadFile(p) }
func baseName(p string) string          { return filepath.Base(p) }
