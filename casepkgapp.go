package main

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/CesarHPMP/graph-viewer/internal/audit"
	"github.com/CesarHPMP/graph-viewer/internal/casepkg"
	"github.com/CesarHPMP/graph-viewer/internal/job"
)

// PackageRequest is what the page sends to build a case package.
type PackageRequest struct {
	Name     string `json:"name"`
	Graph    string `json:"graph"` // workspace JSON
	Image    string `json:"image"` // PNG, base64, optional
	Examiner string `json:"examiner"`
	OTS      bool   `json:"ots"`
	TSA      string `json:"tsa"`
	// Runs are more run folders to include, such as the last crawl's
	// from an earlier session.
	Runs []string `json:"runs"`
}

func packagesDir() string {
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".graph-viewer", "case-packages")
}

// runFolders lists the run folders a case log refers to (crawls, OSINT runs,
// watch checks): any string in an entry that names a folder with its own
// audit log.
func runFolders(logPath string) []string {
	f, err := os.Open(logPath)
	if err != nil {
		return nil
	}
	defer f.Close()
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
			if seen[d] || d == filepath.Dir(logPath) {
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
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		var e audit.Entry
		if json.Unmarshal(sc.Bytes(), &e) == nil {
			walk(map[string]any(e.Data))
		}
	}
	return out
}

// MakePackage writes a case package: the graph, this session's case log,
// every run folder it refers to, and a timestamped package log.
func (a *App) MakePackage(req PackageRequest) (casepkg.Result, error) {
	if err := a.writable(); err != nil {
		return casepkg.Result{}, err
	}
	l, err := a.caseLog()
	if err != nil {
		return casepkg.Result{}, err
	}
	in := casepkg.Input{Name: req.Name, Graph: []byte(req.Graph), Examiner: req.Examiner, Version: Version,
		Logs:  append(append([]string{l.Dir()}, runFolders(l.Path())...), req.Runs...),
		Stamp: audit.StampOptions{OTS: req.OTS, TSA: job.TSAConfig(req.TSA)}}
	if req.Image != "" {
		in.Image, _ = base64.StdEncoding.DecodeString(req.Image)
	}
	res, err := casepkg.Build(a.ctx, packagesDir(), in)
	if err != nil {
		return res, err
	}
	a.LogStep("case package", map[string]any{"path": res.Path, "sha256": res.SHA256, "files": res.Files, "package_log": res.LogHash, "folders": res.Folders})
	return res, nil
}

// SignOffPackage records the reviewer's sign-off on the case package this
// session was opened with, and writes the reviewed package.
func (a *App) SignOffPackage(s casepkg.SignOff, ots bool, tsaURL string) (casepkg.Signed, error) {
	if a.opened == nil {
		return casepkg.Signed{}, errors.New("this session was not opened with a case package")
	}
	s.Version = Version
	s.Stamp = audit.StampOptions{OTS: ots, TSA: job.TSAConfig(tsaURL)}
	r, err := casepkg.Sign(a.ctx, *a.opened, s, packagesDir())
	if err != nil {
		return r, err
	}
	a.LogStep("case package reviewed", map[string]any{
		"package": a.opened.Path, "package_sha256": a.opened.SHA256,
		"reviewer": s.Reviewer, "role": s.Role, "verdict": s.Verdict, "remarks": s.Remarks,
		"reviewed_package": r.Path, "reviewed_sha256": r.SHA256, "review_log": r.LogHash,
	})
	return r, nil
}
