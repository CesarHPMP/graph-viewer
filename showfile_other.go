//go:build !windows

package main

import "path/filepath"

// selectInFolder opens the folder holding p.
func selectInFolder(p string) error { return openPath(filepath.Dir(p)) }
