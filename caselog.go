package main

import (
	"errors"
	"os"
	"path/filepath"
	goruntime "runtime"
	"time"

	"github.com/CesarHPMP/graph-viewer/internal/audit"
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

// VerifyLog re-checks an audit log (a crawl's run folder or a case log).
func (a *App) VerifyLog(path string) (audit.Report, error) {
	return audit.Verify(path)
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
