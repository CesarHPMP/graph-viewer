package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"slices"
	"time"

	"github.com/CesarHPMP/graph-viewer/internal/audit"
	"github.com/CesarHPMP/graph-viewer/internal/job"
	"github.com/CesarHPMP/graph-viewer/internal/report"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// The case log records what the analyst does in the viewer: files opened
// (with their SHA-256), crawls loaded (with their audit log's final hash),
// entities and links added, edited or deleted, paths traced and files
// exported (with the SHA-256 of what was written). It is an audit log like a
// crawl's, kept per case (one tab is one case): each app session that works
// on a case adds a segment, ~/.graph-viewer/case-logs/<case>/<session start>/,
// chained to the one before it (see audit.Segments).

// CaseLogInfo describes a case's log: the open segment and the case folder.
type CaseLogInfo struct {
	Path    string `json:"path"`
	Case    string `json:"case"`
	Head    string `json:"head"`
	Entries int    `json:"entries"`
}

var caseIDs = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func caseDir(id string) string {
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".graph-viewer", "case-logs", id)
}

// caseLog returns the open segment of a case's log, starting it if needed.
func (a *App) caseLog(id string) (*audit.Log, error) {
	if !caseIDs.MatchString(id) {
		return nil, errors.New("no case is open")
	}
	a.cmu.Lock()
	defer a.cmu.Unlock()
	if l := a.clogs[id]; l != nil {
		return l, nil
	}
	if a.session == "" {
		a.session = time.Now().UTC().Format("2006-01-02T15-04-05.000000000Z")
	}
	link := audit.Link(caseDir(id)) // before this segment exists
	l, err := audit.Create(filepath.Join(caseDir(id), a.session), nil, false)
	if err != nil {
		return nil, err
	}
	host, _ := os.Hostname()
	start := map[string]any{
		"tool": "graph-viewer", "version": Version, "session": "viewer", "case": id, "os": goruntime.GOOS + "/" + goruntime.GOARCH, "host": host,
		"clock_note": "times are this computer's clock in UTC",
	}
	maps.Copy(start, link)
	if _, err := l.Add("start", start); err != nil {
		return nil, err
	}
	if a.clogs == nil {
		a.clogs = map[string]*audit.Log{}
	}
	a.clogs[id] = l
	return l, nil
}

// LogStep records one step in a case's log and returns its hash. Methods that
// log a step themselves take the case from the page, as it was when they were
// called: another tab may be open by the time a slow one ends. A step that is
// not written is shown to the examiner, whoever logs it.
func (a *App) LogStep(caseID, kind string, data map[string]any) (string, error) {
	if kind == "" || kind == "start" || kind == "end" {
		return "", errors.New("not a step name")
	}
	l, err := a.caseLog(caseID)
	hash := ""
	if err == nil {
		hash, err = l.Add(kind, data)
	}
	if err != nil && a.logFailed != nil {
		a.logFailed(fmt.Sprintf("%s (%v)", kind, err))
	}
	return hash, err
}

// CaseSteps returns a case's entries of the given kinds, from every segment.
func (a *App) CaseSteps(caseID string, kinds []string) ([]audit.Entry, error) {
	if !caseIDs.MatchString(caseID) {
		return nil, errors.New("no case is open")
	}
	var out []audit.Entry
	for _, s := range audit.Segments(caseDir(caseID)) {
		es, err := audit.ReadEntries(filepath.Join(s, audit.FileName))
		if err != nil {
			return nil, err
		}
		for _, e := range es {
			if slices.Contains(kinds, e.Kind) {
				out = append(out, e)
			}
		}
	}
	return out, nil
}

// AttachEvidence asks for a file, such as an exchange's reply, and keeps it in
// the case log as evidence attached to entity. It returns the attachment
// entry's data, or nil if no file was picked.
// Files over 500 MB are refused: they are read whole into memory.
func (a *App) AttachEvidence(caseID, entity string) (map[string]any, error) {
	if err := a.writable(); err != nil {
		return nil, err
	}
	path, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{Title: "Attach evidence to " + entity})
	if err != nil || path == "" {
		return nil, err
	}
	if st, err := os.Stat(path); err == nil && st.Size() > 500<<20 {
		return nil, errors.New("files over 500 MB can't be attached")
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	l, err := a.caseLog(caseID)
	if err != nil {
		return nil, err
	}
	d := map[string]any{"entity": entity} // not the full path: folder names can name people
	if _, err := l.Attach(filepath.Base(path), body, d); err != nil {
		return nil, err
	}
	return d, nil
}

// CaseLog describes a case's log, starting this session's segment if needed.
func (a *App) CaseLog(caseID string) (CaseLogInfo, error) {
	l, err := a.caseLog(caseID)
	if err != nil {
		return CaseLogInfo{}, err
	}
	return CaseLogInfo{Path: l.Path(), Case: caseDir(caseID), Head: l.Head(), Entries: l.Entries()}, nil
}

// VerifyLog re-checks an audit log (a crawl's run folder, or a case folder
// with all its segments) and its timestamp proofs. Online, pending OpenTimestamps proofs are completed
// and Bitcoin anchors are checked.
func (a *App) VerifyLog(path string, online bool) (audit.Report, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	r, _, err := audit.CheckCase(ctx, path, online)
	return r, err
}

// StampLog timestamps a log's latest entry with OpenTimestamps and/or an
// RFC 3161 authority (a URL, or "freetsa").
func (a *App) StampLog(path string, ots bool, tsaURL string) (audit.StampResult, error) {
	if err := a.writable(); err != nil {
		return audit.StampResult{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	return audit.Stamp(ctx, path, audit.StampOptions{OTS: ots, TSA: job.TSAConfig(tsaURL)})
}

// ReportInfo says where a chain-of-custody report was written.
type ReportInfo struct {
	Path     string `json:"path"`
	SHA256   string `json:"sha256"`
	OK       bool   `json:"ok"`
	Problems int    `json:"problems"`
}

// MakeReport writes the Portuguese chain-of-custody report for a log next
// to it, with its SHA-256 in a .sha256 file, and opens it.
func (a *App) MakeReport(path string, c report.Case, online bool) (ReportInfo, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	page, r, err := report.Build(ctx, path, c, online, Version)
	if err != nil {
		return ReportInfo{}, err
	}
	out := filepath.Join(r.Dir(), "relatorio-cadeia-de-custodia.html")
	if err := os.WriteFile(out, []byte(page), 0o644); err != nil {
		return ReportInfo{}, err
	}
	sum, _, _ := audit.HashFile(out)
	os.WriteFile(out+".sha256", []byte(sum+"  "+filepath.Base(out)+"\n"), 0o644)
	if a.ctx != nil && os.Getenv("GV_SELFTEST") != "1" {
		openPath(out)
	}
	return ReportInfo{Path: out, SHA256: sum, OK: r.OK(), Problems: len(r.Problems)}, nil
}

func (a *App) closeCaseLogs() {
	a.cmu.Lock()
	ls := a.clogs
	a.clogs = nil
	a.cmu.Unlock()
	for _, l := range ls {
		l.Close(map[string]any{"status": "app closed"})
	}
}
