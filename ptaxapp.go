package main

import (
	"context"
	"errors"
	"time"

	"github.com/CesarHPMP/graph-viewer/internal/audit"
	"github.com/CesarHPMP/graph-viewer/internal/ptax"
)

// PTAXFound is what a PTAX lookup returns to the page.
type PTAXFound struct {
	Rates   []ptax.Rate `json:"rates"`
	RunDir  string      `json:"run_dir"`
	LogHash string      `json:"log_hash"`
}

// PTAX looks up the BCB dollar rate for each day (YYYY-MM-DD, Brasília time)
// in an audited run folder, so the answer is kept as evidence.
func (a *App) PTAX(caseID string, days []string) (PTAXFound, error) {
	dir, err := a.NewRunDir("ptax")
	if err != nil {
		return PTAXFound{}, err
	}
	l, err := audit.Create(dir, nil, true)
	if err != nil {
		return PTAXFound{}, err
	}
	l.Add("start", map[string]any{"tool": "graph-viewer", "version": Version, "chain": "ptax", "args": days})
	ctx, cancel := context.WithTimeout(a.ctx, 2*time.Minute)
	defer cancel()
	rs, err := ptax.Rates(ctx, l.Transport(nil), days)
	status := "finished"
	if err != nil {
		status = "failed: " + err.Error()
	}
	h, cerr := l.Close(map[string]any{"status": status, "rates": len(rs)})
	if err = errors.Join(err, cerr); err != nil {
		return PTAXFound{}, err // the failed run's log stays, as a record of the attempt
	}
	a.LogStep(caseID, "ptax lookup", map[string]any{"run_folder": dir, "days": len(days), "rates": len(rs), "audit_final_hash": h})
	return PTAXFound{Rates: rs, RunDir: dir, LogHash: h}, nil
}
