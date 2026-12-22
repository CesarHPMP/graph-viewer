package main

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/CesarHPMP/graph-viewer/internal/audit"
	"github.com/CesarHPMP/graph-viewer/internal/casepkg"
	"github.com/CesarHPMP/graph-viewer/internal/job"
)

// PackageRequest is what the page sends to build a case package.
type PackageRequest struct {
	Name     string   `json:"name"`
	Graph    string   `json:"graph"` // workspace JSON
	Image    string   `json:"image"` // PNG, base64, optional
	Examiner string   `json:"examiner"`
	OTS      bool     `json:"ots"`
	TSA      string   `json:"tsa"`
	Case     string   `json:"case"`  // the case (tab) whose log goes in
	Files    []string `json:"files"` // imported files picked again, base64
}

func packagesDir() string {
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".graph-viewer", "case-packages")
}

// runFolders lists the run folders a case's log refers to (crawls, OSINT
// runs, watch checks): any string in an entry that names a folder, outside
// the case's own, with its own audit log.
func runFolders(caseDir string) []string {
	seen := map[string]bool{}
	var out []string
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case string:
			if !filepath.IsAbs(x) {
				return
			}
			d := x
			if strings.HasSuffix(d, audit.FileName) || filepath.Ext(d) != "" {
				d = filepath.Dir(d)
			}
			if seen[d] || d == caseDir || strings.HasPrefix(d, caseDir+string(filepath.Separator)) {
				return
			}
			seen[d] = true
			if _, err := os.Stat(filepath.Join(d, audit.FileName)); err == nil {
				out = append(out, d)
			}
		case map[string]any:
			for _, y := range x {
				walk(y)
			}
		case []any:
			for _, y := range x {
				walk(y)
			}
		}
	}
	for _, s := range audit.Segments(caseDir) {
		es, _ := audit.ReadEntries(filepath.Join(s, audit.FileName))
		for _, e := range es {
			walk(map[string]any(e.Data))
		}
	}
	return out
}

// imported lists the files the case opened, with the content of those picked
// again. A picked file the case log does not hold is refused.
func imported(caseDir string, picked []string) ([]casepkg.Imported, error) {
	at := map[string]int{}
	var out []casepkg.Imported
	for _, s := range audit.Segments(caseDir) {
		es, _ := audit.ReadEntries(filepath.Join(s, audit.FileName)) // a damaged log is still packaged
		for _, e := range es {
			name, _ := e.Data["name"].(string)
			sum, _ := e.Data["sha256"].(string)
			if _, seen := at[sum]; e.Kind == "file opened" && !seen && len(sum) == 64 {
				at[sum] = len(out)
				out = append(out, casepkg.Imported{Name: name, SHA256: sum})
			}
		}
	}
	for _, b64 := range picked {
		data, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			return nil, err
		}
		sum := fmt.Sprintf("%x", sha256.Sum256(data))
		i, ok := at[sum]
		if !ok {
			return nil, fmt.Errorf("a picked file (SHA-256 %s) is not one this case opened", sum)
		}
		out[i].Data = data
	}
	return out, nil
}

// MakePackage writes a case package: the graph, the case's log with all its
// segments, every run folder it refers to, the imported files picked again,
// and a timestamped package log.
func (a *App) MakePackage(req PackageRequest) (casepkg.Result, error) {
	if err := a.writable(); err != nil {
		return casepkg.Result{}, err
	}
	if _, err := a.caseLog(req.Case); err != nil {
		return casepkg.Result{}, err
	}
	dir := caseDir(req.Case)
	files, err := imported(dir, req.Files)
	if err != nil {
		return casepkg.Result{}, err
	}
	in := casepkg.Input{Name: req.Name, Graph: []byte(req.Graph), Examiner: req.Examiner, Version: Version,
		Imported: files,
		Logs:     append([]string{dir}, runFolders(dir)...),
		Stamp:    audit.StampOptions{OTS: req.OTS, TSA: job.TSAConfig(req.TSA)}}
	if req.Image != "" {
		in.Image, _ = base64.StdEncoding.DecodeString(req.Image)
	}
	res, err := casepkg.Build(a.ctx, packagesDir(), in)
	if err != nil {
		return res, err
	}
	a.LogStep(req.Case, "case package", map[string]any{"path": res.Path, "sha256": res.SHA256, "files": res.Files, "package_log": res.LogHash, "folders": res.Folders,
		"imported_files": len(files), "imported_files_included": len(req.Files)})
	return res, nil
}

// SignOffPackage records the reviewer's sign-off on the case package this
// session was opened with, and writes the reviewed package.
func (a *App) SignOffPackage(caseID string, s casepkg.SignOff, ots bool, tsaURL string) (casepkg.Signed, error) {
	if a.opened == nil {
		return casepkg.Signed{}, errors.New("this session was not opened with a case package")
	}
	s.Version = Version
	s.Stamp = audit.StampOptions{OTS: ots, TSA: job.TSAConfig(tsaURL)}
	r, err := casepkg.Sign(a.ctx, *a.opened, s, packagesDir())
	if err != nil {
		return r, err
	}
	a.LogStep(caseID, "case package reviewed", map[string]any{
		"package": a.opened.Path, "package_sha256": a.opened.SHA256,
		"reviewer": s.Reviewer, "role": s.Role, "verdict": s.Verdict, "remarks": s.Remarks,
		"reviewed_package": r.Path, "reviewed_sha256": r.SHA256, "review_log": r.LogHash,
	})
	return r, nil
}
