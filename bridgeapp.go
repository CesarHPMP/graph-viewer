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
	Results  []gradedResult `json:"results"`
	RunDir   string         `json:"run_dir"`
	LogHash  string         `json:"log_hash"`
	Messages string         `json:"messages"`
}

// BridgeLookup asks the bridge explorers about each transaction (with its
// chain when known), in an audited run folder.
func (a *App) BridgeLookup(caseID string, qs []bridge.Query, ots bool, tsaURL string) (BridgeFound, error) {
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
	a.LogStep(caseID, "bridge lookup", map[string]any{"run_folder": dir, "transactions": len(qs), "transfers": n, "audit_final_hash": h})
	out := make([]gradedResult, len(rs))
	for i, r := range rs {
		out[i] = gradedResult{r, make([]gradedHop, len(r.Hops))}
		for j, hop := range r.Hops {
			out[i].Hops[j] = gradedHop{hop, bridge.Grade(hop)}
		}
	}
	return BridgeFound{Results: out, RunDir: dir, LogHash: h, Messages: msg.String()}, nil
}

// A result as the page shows it: each link with its evidence grade, derived
// here rather than stored, so it follows the rule in bridge.Grade.
type gradedResult struct {
	bridge.Result
	Hops []gradedHop `json:"hops"`
}

type gradedHop struct {
	bridge.Hop
	Evidence string `json:"evidence"`
}
