package main

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/CesarHPMP/graph-viewer/internal/audit"
	"github.com/CesarHPMP/graph-viewer/internal/bridge"
	"github.com/CesarHPMP/graph-viewer/internal/job"
)

// BridgeFound is what a bridge lookup returns to the page.
type BridgeFound struct {
	Results  []bridge.Result `json:"results"`
	RunDir   string          `json:"run_dir"`
	LogHash  string          `json:"log_hash"`
	Messages string          `json:"messages"`
}

// BridgeLookup asks the bridge explorers about each transaction (with its
// chain when known), in an audited run folder.
func (a *App) BridgeLookup(qs []bridge.Query, ots bool, tsaURL string) (BridgeFound, error) {
	dir, err := a.NewRunDir("bridge")
	if err != nil {
		return BridgeFound{}, err
	}
	var msg strings.Builder
	ctx, cancel := context.WithTimeout(a.ctx, 10*time.Minute)
	defer cancel()
	rs, h, err := bridge.Run(ctx, qs, dir, audit.StampOptions{OTS: ots, TSA: job.TSAConfig(tsaURL)}, Version, &msg)
	if err != nil {
		os.Remove(dir)
		return BridgeFound{}, err
	}
	n := 0
	for _, r := range rs {
		n += len(r.Hops)
	}
	a.LogStep("bridge lookup", map[string]any{"run_folder": dir, "transactions": len(qs), "transfers": n, "audit_final_hash": h})
	return BridgeFound{Results: rs, RunDir: dir, LogHash: h, Messages: msg.String()}, nil
}
