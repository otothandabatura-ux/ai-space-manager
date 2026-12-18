//go:build !windows

package main

import (
	"os"
	"path/filepath"
)

// defaultScanRoots is only used for development builds outside Windows.
func defaultScanRoots() []string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil
	}
	return []string{filepath.Clean(home)}
}
