package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	goruntime "runtime"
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
// crawl's, one per app session, in ~/.graph-viewer/case-logs/<start time>/.

// CaseLogInfo describes the session's case log.
type CaseLogInfo struct {
	Path    string `json:"path"`
	Head    string `json:"head"`
	Entries int    `json:"entries"`
}

func (a *App) caseLog() (*audit.Log, error) {
	a.cmu.Lock()
	defer a.cmu.Unlock()
	if a.clog != nil {
		return a.clog, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(home, ".graph-viewer", "case-logs", time.Now().UTC().Format("2006-01-02T15-04-05Z"))
	l, err := audit.Create(dir, nil, false)
	if err != nil {
		return nil, err
	}
	host, _ := os.Hostname()
	if _, err := l.Add("start", map[string]any{
		"tool": "graph-viewer", "version": Version, "session": "viewer", "os": goruntime.GOOS + "/" + goruntime.GOARCH, "host": host,
		"clock_note": "times are this computer's clock in UTC",
	}); err != nil {
		return nil, err
	}
	a.clog = l
	return l, nil
}

// LogStep records one analyst step in the case log and returns its hash.
func (a *App) LogStep(kind string, data map[string]any) (string, error) {
	if kind == "" || kind == "start" || kind == "end" {
		return "", errors.New("not a step name")
	}
	l, err := a.caseLog()
	if err != nil {
		return "", err
	}
	h, err := l.Add(kind, data)
	if err == nil {
		a.cmu.Lock()
		a.csteps++
		a.cmu.Unlock()
	}
	return h, err
}

// AttachEvidence asks for a file, such as an exchange's reply, and keeps it in
// the case log as evidence attached to entity. It returns the attachment
// entry's data, or nil if no file was picked.
// Files over 500 MB are refused: they are read whole into memory.
func (a *App) AttachEvidence(entity string) (map[string]any, error) {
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
	l, err := a.caseLog()
	if err != nil {
		return nil, err
	}
	d := map[string]any{"entity": entity} // not the full path: folder names can name people
	if _, err := l.Attach(filepath.Base(path), body, d); err != nil {
		return nil, err
	}
	a.cmu.Lock()
	a.csteps++
	a.cmu.Unlock()
	return d, nil
}

// CaseLog describes the session's case log, starting it if needed.
func (a *App) CaseLog() (CaseLogInfo, error) {
	l, err := a.caseLog()
	if err != nil {
		return CaseLogInfo{}, err
	}
	a.cmu.Lock()
	n := a.csteps + 1
	a.cmu.Unlock()
	return CaseLogInfo{Path: l.Path(), Head: l.Head(), Entries: n}, nil
}

// VerifyLog re-checks an audit log (a crawl's run folder or a case log) and
// its timestamp proofs. Online, pending OpenTimestamps proofs are completed
// and Bitcoin anchors are checked.
func (a *App) VerifyLog(path string, online bool) (audit.Report, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	return audit.Check(ctx, path, online)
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
	out := filepath.Join(filepath.Dir(r.Path), "relatorio-cadeia-de-custodia.html")
	if err := os.WriteFile(out, []byte(page), 0o644); err != nil {
		return ReportInfo{}, err
	}
	sum, _, _ := audit.HashFile(out)
	os.WriteFile(out+".sha256", []byte(sum+"  "+filepath.Base(out)+"\n"), 0o644)
	if a.ctx != nil {
		openPath(out)
	}
	return ReportInfo{Path: out, SHA256: sum, OK: r.OK(), Problems: len(r.Problems)}, nil
}

func (a *App) closeCaseLog() {
	a.cmu.Lock()
	l := a.clog
	a.clog = nil
	a.cmu.Unlock()
	if l != nil {
		l.Close(map[string]any{"status": "app closed"})
	}
}
