package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/CesarHPMP/graph-viewer/internal/crawl"
	"github.com/CesarHPMP/graph-viewer/internal/watch"
)

// WatchList returns the watched addresses and alert settings.
func (a *App) WatchList() (*watch.Store, error) { return watch.Load(watch.DefaultPath()) }

// WatchAdd starts a case watching an address.
func (a *App) WatchAdd(caseID, addr, note string) (*watch.Store, error) {
	if err := a.writable(); err != nil {
		return nil, err
	}
	s, err := watch.Load(watch.DefaultPath())
	if err != nil {
		return nil, err
	}
	e, err := s.Add(addr, note, caseID)
	if err != nil {
		return nil, err
	}
	if err := s.Save(); err != nil {
		return nil, err
	}
	a.LogStep(caseID, "watch added", map[string]any{"address": e.Address, "chain": e.Chain, "note": e.Note})
	return s, nil
}

// WatchRemove stops a case watching an address.
func (a *App) WatchRemove(caseID, addr string) (*watch.Store, error) {
	if err := a.writable(); err != nil {
		return nil, err
	}
	s, err := watch.Load(watch.DefaultPath())
	if err != nil {
		return nil, err
	}
	if s.Remove(addr, caseID) {
		if err := s.Save(); err != nil {
			return nil, err
		}
		a.LogStep(caseID, "watch removed", map[string]any{"address": addr})
	}
	return s, nil
}

// WatchNotify saves where alerts go.
func (a *App) WatchNotify(n watch.Notify) error {
	if err := a.writable(); err != nil {
		return err
	}
	s, err := watch.Load(watch.DefaultPath())
	if err != nil {
		return err
	}
	s.Notify = n
	return s.Save()
}

// WatchTestAlert sends a test alert everywhere alerts are set to go.
func (a *App) WatchTestAlert() ([]string, error) {
	s, err := watch.Load(watch.DefaultPath())
	if err != nil {
		return nil, err
	}
	return watch.Send(context.Background(), s.Notify, "Graph Viewer test alert", "Alerts for watched addresses will look like this.", nil), nil
}

// WatchChecked is one check's result, with where its alerts went.
type WatchChecked struct {
	watch.Result
	Alerts []string `json:"alerts"`
}

var (
	watchBusy = make(chan struct{}, 1)
	errBusy   = errors.New("a check is already running")
)

// WatchCheck checks every watched address once and alerts on movements.
func (a *App) WatchCheck(ethKey, tronKey, apiBase string) (WatchChecked, error) {
	select {
	case watchBusy <- struct{}{}:
		defer func() { <-watchBusy }()
	default:
		return WatchChecked{}, errBusy
	}
	s, err := watch.Load(watch.DefaultPath())
	if err != nil {
		return WatchChecked{}, err
	}
	home, _ := os.UserHomeDir()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	opts := watch.Options{RunsDir: filepath.Join(home, ".graph-viewer", "runs"), EtherscanKey: ethKey, TronGridKey: tronKey, APIBase: apiBase}
	// One run per case, logged to that case only, so a case's package never
	// holds another case's addresses. Entries from before 0.47 have no case
	// and their run is logged nowhere.
	var cases, dirs []string
	for _, e := range s.Entries {
		if !slices.Contains(cases, e.Case) {
			cases = append(cases, e.Case)
		}
	}
	var out WatchChecked
	for _, c := range cases {
		opts.Only = func(e watch.Entry) bool { return e.Case == c }
		res, err := watch.Check(ctx, s, opts, crawl.Log{Out: io.Discard, Err: io.Discard})
		if err != nil {
			return out, err
		}
		dirs = append(dirs, res.RunDir)
		out.Checked, out.Baselines = out.Checked+res.Checked, out.Baselines+res.Baselines
		out.Changes, out.Errors = append(out.Changes, res.Changes...), append(out.Errors, res.Errors...)
		var alerts []string
		if len(res.Changes) > 0 {
			title, body := watch.Message(res.Changes)
			alerts = watch.Send(ctx, s.Notify, title, body, nil)
			out.Alerts = append(out.Alerts, alerts...)
		}
		if l, err := a.caseLog(c); err == nil {
			l.Add("watch checked", map[string]any{"run_folder": res.RunDir, "audit_final_hash": res.AuditHash, "checked": res.Checked, "moved": res.Changes, "alerts": alerts})
		}
	}
	out.RunDir = strings.Join(dirs, ", ")
	return out, nil
}
