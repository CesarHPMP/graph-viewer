package main

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/CesarHPMP/graph-viewer/internal/audit"
	"github.com/CesarHPMP/graph-viewer/internal/casepkg"
	"github.com/CesarHPMP/graph-viewer/internal/offline"
)

// Launch options for review: "graph-viewer --view-only [FILE]" opens the app
// locked, so nothing in the graph can be changed and the lock can't be
// lifted in that session. FILE, if given, is opened at start; the app reads
// it and logs its SHA-256 before the page sees it.

// StartupFile is a file given on the command line.
type StartupFile struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Bytes  int64  `json:"bytes"`
	Data   string `json:"data"` // base64
}

// StartupOptions is what the page asks for when it starts.
type StartupOptions struct {
	ViewOnly bool         `json:"viewOnly"` // locked for the whole session
	File     *StartupFile `json:"file"`
	// Package is set when the file was a case package: it was unpacked
	// and verified, and File is its graph.
	Package *casepkg.Opened `json:"package,omitempty"`
	Error   string          `json:"error"`
}

// writable refuses changes in a locked view-only session. The page hides
// what would change the case; this guards every bound method that would.
func (a *App) writable() error {
	if a.viewOnly {
		return errors.New("view-only session: nothing can be changed")
	}
	return nil
}

// parseLaunchArgs reads --view-only and an optional file path.
func parseLaunchArgs(args []string) (viewOnly bool, file string, err error) {
	for _, a := range args {
		switch {
		case a == "--view-only" || a == "--read-only":
			viewOnly = true
		case a == "--offline":
			offline.Set(true)
		case strings.HasPrefix(a, "-"):
			return false, "", errors.New("unknown option " + a)
		case file == "":
			file = a
		default:
			return false, "", errors.New("give one file at most")
		}
	}
	return viewOnly, file, nil
}

// StartupOptions tells the page how it was launched, reading the file given
// on the command line, if any, into caseID, the page's first case.
func (a *App) StartupOptions(caseID string) StartupOptions {
	pkg := a.opened
	if pkg == nil && a.startFile != "" && strings.HasSuffix(strings.ToLower(a.startFile), ".zip") {
		if p, _ := filepath.Abs(a.startFile); casepkg.IsPackage(p) {
			// A case package is for review: always locked.
			a.viewOnly = true
			h, _ := os.UserHomeDir()
			op, err := casepkg.Open(a.ctx, p, filepath.Join(h, ".graph-viewer", "opened-cases"), false)
			if err != nil {
				a.LogStep(caseID, "file not opened", map[string]any{"path": p, "error": err.Error()})
				return StartupOptions{ViewOnly: true, Error: err.Error()}
			}
			a.LogStep(caseID, "case package opened", map[string]any{"path": p, "sha256": op.SHA256, "unpacked_to": op.Dir, "verified": op.OK, "problems": op.Problems, "package_log": op.Package.Head})
			pkg = &op
			a.opened = pkg
			a.startFile = op.Graph
		}
	}
	o := StartupOptions{ViewOnly: a.viewOnly, Package: pkg}
	if a.viewOnly {
		reason := "started with --view-only"
		if pkg != nil {
			reason = "opened a case package"
		}
		a.LogStep(caseID, "view only", map[string]any{"on": true, "locked": true, "reason": reason})
	}
	if a.startFile == "" {
		return o
	}
	p, _ := filepath.Abs(a.startFile)
	data, err := os.ReadFile(p)
	if err != nil {
		o.Error = err.Error()
		a.LogStep(caseID, "file not opened", map[string]any{"path": p, "error": err.Error()})
		return o
	}
	sum, n, _ := audit.HashFile(p)
	o.File = &StartupFile{Name: filepath.Base(p), Path: p, SHA256: sum, Bytes: n, Data: base64.StdEncoding.EncodeToString(data)}
	a.LogStep(caseID, "file opened", map[string]any{"name": o.File.Name, "path": p, "sha256": sum, "bytes": n, "from": "command line"})
	return o
}
