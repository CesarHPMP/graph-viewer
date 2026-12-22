// Package casepkg bundles a case into one .zip a colleague can open and
// verify: the graph, the case log, every run folder it refers to (with their
// kept API responses and timestamps), the report, and a package audit log
// listing the SHA-256 of every file, itself timestamped.
package casepkg

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/CesarHPMP/graph-viewer/internal/audit"
)

// Marker is the file that identifies a case package.
const Marker = "GRAPH-VIEWER-CASE.txt"

// Imported is a file the case was built from. Data is nil when the original
// was not added: the package then only names it.
type Imported struct {
	Name, SHA256 string
	Data         []byte
}

// path is where the file sits in the package: names can repeat, hashes can't.
func (f Imported) path() string { return "case/imported/" + f.SHA256[:12] + "_" + slug(f.Name) }

// Input is what goes into a package.
type Input struct {
	Name     string   // case name, used for the file name
	Graph    []byte   // workspace JSON
	Image    []byte   // optional PNG of the view
	Logs     []string // case logs and run folders to include
	Imported []Imported
	Examiner string
	Version  string
	Stamp    audit.StampOptions
}

// Result says what was written.
type Result struct {
	Path     string             `json:"path"`
	SHA256   string             `json:"sha256"`
	Files    int                `json:"files"`
	Bytes    int64              `json:"bytes"`
	LogHash  string             `json:"log_hash"`
	Stamped  *audit.StampResult `json:"stamped,omitempty"`
	StampErr string             `json:"stamp_error,omitempty"`
	Folders  []string           `json:"folders"`
	Skipped  []string           `json:"skipped,omitempty"`
}

var safe = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

func slug(s string) string {
	s = strings.Trim(safe.ReplaceAllString(s, "_"), "_.")
	if s == "" {
		return "case"
	}
	if len(s) > 60 {
		s = s[:60]
	}
	return s
}

// Build writes the package into outDir and returns its path.
func Build(ctx context.Context, outDir string, in Input) (Result, error) {
	var res Result
	if len(in.Graph) == 0 {
		return res, errors.New("no graph to package")
	}
	stamp := time.Now().Format("2006-01-02T15-04-05")
	base := slug(in.Name) + "_" + stamp
	stage, err := os.MkdirTemp("", "gv-case-")
	if err != nil {
		return res, err
	}
	defer os.RemoveAll(stage)
	root := filepath.Join(stage, base)
	if err := os.MkdirAll(filepath.Join(root, "case"), 0o755); err != nil {
		return res, err
	}
	write := func(rel string, b []byte) error { return os.WriteFile(filepath.Join(root, rel), b, 0o644) }
	if err := write("case/graph.json", in.Graph); err != nil {
		return res, err
	}
	if len(in.Image) > 0 {
		if err := write("case/view.png", in.Image); err != nil {
			return res, err
		}
	}
	for _, f := range in.Imported {
		if f.Data == nil {
			continue
		}
		if err := os.MkdirAll(filepath.Join(root, "case", "imported"), 0o755); err != nil {
			return res, err
		}
		if err := write(f.path(), f.Data); err != nil {
			return res, err
		}
	}
	seen := map[string]bool{}
	for _, d := range in.Logs {
		d = filepath.Clean(d)
		if strings.HasSuffix(d, audit.FileName) {
			d = filepath.Dir(d)
		}
		if seen[d] {
			continue
		}
		seen[d] = true
		if _, err := os.Stat(filepath.Join(d, audit.FileName)); err != nil && len(audit.Segments(d)) == 0 {
			res.Skipped = append(res.Skipped, d)
			continue
		}
		name := filepath.Base(d)
		if strings.HasPrefix(filepath.Base(filepath.Dir(d)), "case-logs") {
			name = "case-log-" + name
		}
		dst := filepath.Join(root, "logs", name)
		for i := 2; ; i++ {
			if _, err := os.Stat(dst); errors.Is(err, os.ErrNotExist) {
				break
			}
			dst = filepath.Join(root, "logs", fmt.Sprintf("%s-%d", name, i))
		}
		if err := copyDir(d, dst); err != nil {
			return res, err
		}
		res.Folders = append(res.Folders, "logs/"+filepath.Base(dst))
	}
	if err := write(Marker, []byte(readme(in, res.Folders))); err != nil {
		return res, err
	}
	// The package log: every file with its SHA-256, then the closing entry.
	l, err := audit.Create(root, nil, false)
	if err != nil {
		return res, err
	}
	l.Add("start", map[string]any{"tool": "graph-viewer", "version": in.Version, "session": "package", "case": in.Name, "examiner": in.Examiner})
	var files []string
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && p != l.Path() {
			files = append(files, p)
		}
		return nil
	})
	sort.Strings(files)
	for _, p := range files {
		rel, _ := filepath.Rel(root, p)
		sum, n, err := audit.HashFile(p)
		if err != nil {
			return res, err
		}
		res.Files++
		res.Bytes += n
		if _, err := l.Add("output", map[string]any{"role": "package file", "path": filepath.ToSlash(rel), "sha256": sum, "bytes": n}); err != nil {
			return res, err
		}
	}
	h, err := l.Close(map[string]any{"status": "packaged", "files": res.Files, "folders": res.Folders})
	if err != nil {
		return res, err
	}
	res.LogHash = h
	if in.Stamp.OTS || in.Stamp.TSA.URL != "" {
		sctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		sr, err := audit.Stamp(sctx, root, in.Stamp)
		cancel()
		if err != nil {
			res.StampErr = err.Error()
		} else {
			res.Stamped = &sr
		}
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return res, err
	}
	res.Path = filepath.Join(outDir, base+".zip")
	if err := zipDir(root, base, res.Path); err != nil {
		return res, err
	}
	res.SHA256, _, err = audit.HashFile(res.Path)
	return res, err
}

func readme(in Input, folders []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Graph Viewer case package\n\nCase: %s\nExaminer: %s\nMade: %s\nTool version: %s\n\n", in.Name, in.Examiner, time.Now().UTC().Format(time.RFC3339), in.Version)
	b.WriteString("Contents\n  case/graph.json   the graph (open it in Graph Viewer)\n")
	if len(in.Image) > 0 {
		b.WriteString("  case/view.png     the view when the package was made\n")
	}
	for _, f := range folders {
		fmt.Fprintf(&b, "  %s\n", f)
	}
	for _, f := range in.Imported {
		if f.Data != nil {
			fmt.Fprintf(&b, "  %s   imported file %q\n", f.path(), f.Name)
		} else {
			fmt.Fprintf(&b, "  NOT INCLUDED: imported file %q, SHA-256 %s\n", f.Name, f.SHA256)
		}
	}
	b.WriteString("  audit.jsonl       every file above with its SHA-256, hash-chained\n  timestamps/       timestamps of that log, if any\n\n")
	b.WriteString("To check it:  graph-viewer verify THIS-FILE.zip\nTo open it read-only:  graph-viewer --view-only THIS-FILE.zip\n")
	return b.String()
}

func copyDir(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		t := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(t, 0o755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		return copyFile(p, t)
	})
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func zipDir(root, prefix, out string) error {
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(f)
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		info, _ := d.Info()
		hdr, _ := zip.FileInfoHeader(info)
		hdr.Name = prefix + "/" + filepath.ToSlash(rel)
		hdr.Method = zip.Deflate
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		_, err = io.Copy(w, in)
		return err
	})
	if cerr := zw.Close(); err == nil {
		err = cerr
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// Opened is an unpacked, verified package.
type Opened struct {
	Path     string                  `json:"path"` // the .zip
	Prefix   string                  `json:"-"`
	Dir      string                  `json:"dir"`
	SHA256   string                  `json:"sha256"`
	Graph    string                  `json:"graph"`
	OK       bool                    `json:"ok"`
	Package  audit.Report            `json:"package"`
	Logs     map[string]audit.Report `json:"logs"`
	Problems []string                `json:"problems"`
	Reviews  []Review                `json:"reviews"`
}

// IsPackage reports whether a zip file is a case package.
func IsPackage(path string) bool {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return false
	}
	defer zr.Close()
	for _, f := range zr.File {
		if strings.HasSuffix(f.Name, "/"+Marker) && strings.Count(f.Name, "/") == 1 {
			return true
		}
	}
	return false
}

// Open unpacks a package into dir (a new folder under it) and verifies the
// package log, every log inside it and their timestamps.
func Open(ctx context.Context, path, into string, online bool) (Opened, error) {
	var o Opened
	sum, _, err := audit.HashFile(path)
	if err != nil {
		return o, err
	}
	o.SHA256 = sum
	zr, err := zip.OpenReader(path)
	if err != nil {
		return o, err
	}
	defer zr.Close()
	prefix := ""
	for _, f := range zr.File {
		if strings.HasSuffix(f.Name, "/"+Marker) && strings.Count(f.Name, "/") == 1 {
			prefix = strings.TrimSuffix(f.Name, Marker)
		}
	}
	if prefix == "" {
		return o, errors.New("not a Graph Viewer case package")
	}
	dir := filepath.Join(into, strings.TrimSuffix(prefix, "/")+"_"+sum[:8])
	os.RemoveAll(dir)
	for _, f := range zr.File {
		if !strings.HasPrefix(f.Name, prefix) || f.FileInfo().IsDir() {
			continue
		}
		rel := filepath.FromSlash(strings.TrimPrefix(f.Name, prefix))
		if rel == "" || strings.Contains(rel, "..") || filepath.IsAbs(rel) {
			continue // never write outside the folder
		}
		t := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(t), 0o755); err != nil {
			return o, err
		}
		rc, err := f.Open()
		if err != nil {
			return o, err
		}
		out, err := os.Create(t)
		if err == nil {
			_, err = io.Copy(out, io.LimitReader(rc, 2<<30))
			out.Close()
		}
		rc.Close()
		if err != nil {
			return o, err
		}
	}
	o.Dir, o.Path, o.Prefix = dir, path, strings.TrimSuffix(prefix, "/")
	o.Graph = filepath.Join(dir, "case", "graph.json")
	o.Package, err = audit.Check(ctx, dir, online)
	if err != nil {
		return o, fmt.Errorf("package log: %v", err)
	}
	for _, p := range o.Package.Problems {
		o.Problems = append(o.Problems, fmt.Sprintf("package, line %d: %s", p.Line, p.What))
	}
	o.Logs = map[string]audit.Report{}
	ents, _ := os.ReadDir(filepath.Join(dir, "logs"))
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		r, _, err := audit.CheckCase(ctx, filepath.Join(dir, "logs", e.Name()), online)
		if err != nil {
			o.Problems = append(o.Problems, e.Name()+": "+err.Error())
			continue
		}
		o.Logs[e.Name()] = r
		for _, p := range r.Problems {
			o.Problems = append(o.Problems, fmt.Sprintf("%s, line %d: %s", e.Name(), p.Line, p.What))
		}
	}
	// Every file must be listed in the package log, apart from the log,
	// its timestamps and reviews added later (each with its own log).
	listed := packageFiles(filepath.Join(dir, audit.FileName))
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		if rel == audit.FileName || strings.HasPrefix(rel, audit.TimestampDir+"/") || strings.HasPrefix(rel, ReviewDir+"/") || listed[rel] {
			return nil
		}
		o.Problems = append(o.Problems, "package: "+rel+" is not listed in the package log (added after the package was made)")
		return nil
	})
	o.Reviews = readReviews(ctx, dir, o.Package.Head, online, &o.Problems)
	o.OK = len(o.Problems) == 0
	return o, nil
}

func packageFiles(logPath string) map[string]bool {
	out := map[string]bool{}
	entries, _ := audit.ReadEntries(logPath)
	for _, e := range entries {
		if p, _ := e.Data["path"].(string); e.Kind == "output" && p != "" {
			out[p] = true
		}
	}
	return out
}
