package main

import (
	"context"
	"time"

	"github.com/CesarHPMP/graph-viewer/internal/audit"
	"github.com/CesarHPMP/graph-viewer/internal/vasp"
)

// BCBLists looks up CNPJ roots in the Banco Central's two lists of
// virtual-asset service providers, in an audited run folder that keeps both
// answers as evidence. Any failure makes every root inconclusive: it is
// logged as such and never as "not listed".
func (a *App) BCBLists(caseID string, cnpjs []string) map[string]any {
	res := map[string]any{"consulted_at": time.Now().UTC().Format(time.RFC3339)}
	found, err := a.bcbLists(cnpjs, res)
	if err != nil {
		res["inconclusive"], res["error"] = true, err.Error()
	} else {
		res["results"] = found
	}
	a.LogStep(caseID, "bcb lists", res)
	return res
}

func (a *App) bcbLists(cnpjs []string, res map[string]any) (map[string][]vasp.Entry, error) {
	dir, err := a.NewRunDir("bcb")
	if err != nil {
		return nil, err
	}
	res["run_folder"] = dir
	l, err := audit.Create(dir, nil, true)
	if err != nil {
		return nil, err
	}
	l.Add("start", map[string]any{"tool": "graph-viewer", "version": Version, "chain": "bcb", "args": cnpjs})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	lists, err := vasp.Fetch(ctx, l.Transport(nil))
	status := "finished"
	if err != nil {
		status = "failed: " + err.Error()
	}
	res["audit_final_hash"], _ = l.Close(map[string]any{"status": status, "counts": lists.Counts})
	if err != nil {
		return nil, err
	}
	res["counts"] = lists.Counts
	found, roots, unknown := map[string][]vasp.Entry{}, map[string]string{}, []string{}
	for _, c := range cnpjs {
		if r := vasp.Root(c); r != "" {
			found[r], roots[c] = append([]vasp.Entry{}, lists.ByRoot[r]...), r // empty: listed in neither
		} else {
			unknown = append(unknown, vasp.Masked(c))
		}
	}
	res["roots"], res["unrecognised"] = roots, unknown // each CNPJ as given -> its root
	return found, nil
}
