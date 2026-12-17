// Package job runs one crawl the same way for the command line and the app:
// it parses the options and, when --audit is given, wraps the run in a
// forensic audit log.
package job

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/CesarHPMP/graph-viewer/internal/audit"
	"github.com/CesarHPMP/graph-viewer/internal/btc"
	"github.com/CesarHPMP/graph-viewer/internal/crawl"
	"github.com/CesarHPMP/graph-viewer/internal/eth"
)

// Version is the tool version written into audit logs.
var Version = "dev"

// Job is a parsed crawl, ready to run.
type Job struct {
	Chain     string
	Args      []string // as given, before secrets are hidden
	Out       string
	NodesOut  string
	AuditDir  string
	Evidence  bool
	inputs    [][2]string // role, path
	secret    string
	ethCfg    eth.Config
	btcCfg    btc.Config
	FinalHash string // after Run, the audit log's final hash
	prog      string
}

// Options returns the chain's option list.
func Options(chain string) []crawl.Opt {
	if chain == "btc" {
		return btc.Options
	}
	return eth.Options
}

// Prepare parses a crawl's options. prog names the command in messages.
func Prepare(prog, chain string, args []string) (*Job, error) {
	if chain != "eth" && chain != "btc" {
		return nil, fmt.Errorf("unknown chain %q", chain)
	}
	a, err := crawl.Parse(prog+" "+chain, args, Options(chain))
	if err != nil {
		return nil, err
	}
	j := &Job{prog: prog, Chain: chain, Args: append([]string(nil), args...), AuditDir: a.Str("--audit"), Evidence: !a.Flag("--no-evidence")}
	var label, rn, re string
	if chain == "eth" {
		j.ethCfg = eth.ConfigFrom(a)
		c := j.ethCfg
		j.Out, j.NodesOut, j.secret, label, rn, re = c.Out, c.NodesOut, c.APIKey, c.LabelCSV, c.ResumeFromNodes, c.ResumeFromEdges
	} else {
		j.btcCfg = btc.ConfigFrom(a)
		c := j.btcCfg
		j.Out, j.NodesOut, label, rn, re = c.Out, c.NodesOut, c.LabelCSV, c.ResumeFromNodes, c.ResumeFromEdges
	}
	for _, in := range [][2]string{{"labels", label}, {"resume nodes", rn}, {"resume edges", re}, {"resume unfinished", rn + ".unfinished"}} {
		if in[1] != "" && in[1] != ".unfinished" {
			j.inputs = append(j.inputs, in)
		}
	}
	return j, nil
}

// Run runs the crawl. With an audit folder it records the whole run there and
// prints where the log is and its final hash at the end.
func (j *Job) Run(ctx context.Context, log crawl.Log) error {
	if j.AuditDir == "" {
		return j.run(ctx, log)
	}
	al, err := audit.Create(j.AuditDir, []string{j.secret}, j.Evidence)
	if err != nil {
		return err
	}
	host, _ := os.Hostname()
	wd, _ := os.Getwd()
	start := map[string]any{
		"tool": "graph-viewer", "version": Version, "chain": j.Chain, "args": j.Args,
		"os": runtime.GOOS + "/" + runtime.GOARCH, "host": host, "working_dir": wd,
		"clock_note": "times are this computer's clock in UTC; each response also records the server's own Date header",
	}
	if _, err := al.Add("start", start); err != nil {
		return err
	}
	for _, in := range j.inputs {
		if in[0] == "resume unfinished" {
			if _, err := os.Stat(in[1]); err != nil {
				continue
			}
		}
		if err := al.File("input", in[0], abs(in[1])); err != nil {
			return err
		}
	}
	ow, ew := al.Writer("out", log.Out), al.Writer("err", log.Err)
	if j.Chain == "eth" {
		j.ethCfg.Transport = al.Transport(j.ethCfg.Transport)
	} else {
		j.btcCfg.Transport = al.Transport(j.btcCfg.Transport)
	}
	began := time.Now()
	runErr := j.run(ctx, crawl.Log{Out: ow, Err: ew})
	audit.FlushWriter(ow)
	audit.FlushWriter(ew)
	for _, o := range [][2]string{{"edges", j.Out}, {"nodes", j.NodesOut}, {"unfinished", j.NodesOut + ".unfinished"}} {
		if st, err := os.Stat(o[1]); err == nil && !st.ModTime().Before(began.Add(-time.Second)) {
			if err := al.File("output", o[0], abs(o[1])); err != nil && runErr == nil {
				runErr = err
			}
		}
	}
	end := map[string]any{"status": "finished", "seconds": time.Since(began).Seconds()}
	switch {
	case errors.Is(runErr, context.Canceled):
		end["status"] = "stopped"
	case runErr != nil:
		end["status"], end["error"] = "failed", runErr.Error()
	}
	h, err := al.Close(end)
	if err != nil && runErr == nil {
		runErr = err
	}
	j.FinalHash = h
	fmt.Fprintf(log.Err, "\n[audit] log: %s\n[audit] final hash: %s\n[audit] check it later with: %s verify %s\n", al.Path(), h, j.prog, j.AuditDir)
	return runErr
}

func (j *Job) run(ctx context.Context, log crawl.Log) error {
	if j.Chain == "eth" {
		return eth.Run(ctx, j.ethCfg, log)
	}
	return btc.Run(ctx, j.btcCfg, log)
}

func abs(p string) string {
	if a, err := filepath.Abs(p); err == nil {
		return a
	}
	return p
}
