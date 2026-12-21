package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/CesarHPMP/graph-viewer/internal/crawl"
	"github.com/CesarHPMP/graph-viewer/internal/watch"
)

// WatchList returns the watched addresses and alert settings.
func (a *App) WatchList() (*watch.Store, error) { return watch.Load(watch.DefaultPath()) }

// WatchAdd starts watching an address.
func (a *App) WatchAdd(addr, note string) (*watch.Store, error) {
	if err := a.writable(); err != nil {
		return nil, err
	}
	s, err := watch.Load(watch.DefaultPath())
	if err != nil {
		return nil, err
	}
	e, err := s.Add(addr, note)
	if err != nil {
		return nil, err
	}
	if err := s.Save(); err != nil {
		return nil, err
	}
	a.LogStep("watch added", map[string]any{"address": e.Address, "chain": e.Chain, "note": e.Note})
	return s, nil
}

// WatchRemove stops watching an address.
func (a *App) WatchRemove(addr string) (*watch.Store, error) {
	if err := a.writable(); err != nil {
		return nil, err
	}
	s, err := watch.Load(watch.DefaultPath())
	if err != nil {
		return nil, err
	}
	if s.Remove(addr) {
		if err := s.Save(); err != nil {
			return nil, err
		}
		a.LogStep("watch removed", map[string]any{"address": addr})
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
	res, err := watch.Check(ctx, s, opts, crawl.Log{Out: io.Discard, Err: io.Discard})
	if err != nil {
		return WatchChecked{}, err
	}
	out := WatchChecked{Result: res}
	if len(res.Changes) > 0 {
		title, body := watch.Message(res.Changes)
		out.Alerts = watch.Send(ctx, s.Notify, title, body, nil)
	}
	a.LogStep("watch checked", map[string]any{"run_folder": res.RunDir, "audit_final_hash": res.AuditHash, "checked": res.Checked, "moved": res.Changes, "alerts": out.Alerts})
	return out, nil
}
