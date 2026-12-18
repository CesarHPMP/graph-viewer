package main

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/CesarHPMP/graph-viewer/internal/audit"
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
	Error    string       `json:"error"`
}

// parseLaunchArgs reads --view-only and an optional file path.
func parseLaunchArgs(args []string) (viewOnly bool, file string, err error) {
	for _, a := range args {
		switch {
		case a == "--view-only" || a == "--read-only":
			viewOnly = true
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
// on the command line, if any.
func (a *App) StartupOptions() StartupOptions {
	o := StartupOptions{ViewOnly: a.viewOnly}
	if a.viewOnly {
		a.LogStep("view only", map[string]any{"on": true, "locked": true, "reason": "started with --view-only"})
	}
	if a.startFile == "" {
		return o
	}
	p, _ := filepath.Abs(a.startFile)
	data, err := os.ReadFile(p)
	if err != nil {
		o.Error = err.Error()
		a.LogStep("file not opened", map[string]any{"path": p, "error": err.Error()})
		return o
	}
	sum, n, _ := audit.HashFile(p)
	o.File = &StartupFile{Name: filepath.Base(p), Path: p, SHA256: sum, Bytes: n, Data: base64.StdEncoding.EncodeToString(data)}
	a.LogStep("file opened", map[string]any{"name": o.File.Name, "path": p, "sha256": sum, "bytes": n, "from": "command line"})
	return o
}
