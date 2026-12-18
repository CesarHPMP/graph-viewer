// Package job runs one crawl the same way for the command line and the app:
// it parses the options and, when --audit is given, wraps the run in a
// forensic audit log.
package job

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/CesarHPMP/graph-viewer/internal/apicache"
	"github.com/CesarHPMP/graph-viewer/internal/audit"
	"github.com/CesarHPMP/graph-viewer/internal/btc"
	"github.com/CesarHPMP/graph-viewer/internal/crawl"
	"github.com/CesarHPMP/graph-viewer/internal/eth"
	"github.com/CesarHPMP/graph-viewer/internal/osint"
	"github.com/CesarHPMP/graph-viewer/internal/tron"
	"github.com/CesarHPMP/graph-viewer/internal/tsa"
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
	secrets   []string
	ethCfg    eth.Config
	btcCfg    btc.Config
	tronCfg   tron.Config
	osintCfg  osint.Config
	FinalHash string // after Run, the audit log's final hash
	Stamp     audit.StampOptions
	Stamped   *audit.StampResult // after Run, the timestamps obtained
	prog      string
}

// Options returns the chain's option list.
func Options(chain string) []crawl.Opt {
	switch chain {
	case "btc":
		return btc.Options
	case "tron":
		return tron.Options
	case "osint":
		return osint.Options
	}
	return eth.Options
}

// Prepare parses a crawl's options. prog names the command in messages.
func Prepare(prog, chain string, args []string) (*Job, error) {
	if chain != "eth" && chain != "btc" && chain != "tron" && chain != "osint" {
		return nil, fmt.Errorf("unknown chain %q", chain)
	}
	// --reuse AGE is handled here, for every chain: answers saved by earlier
	// runs are served if they are no older than AGE.
	var reuse time.Duration
	parsed := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		if args[i] == "--reuse" || strings.HasPrefix(args[i], "--reuse=") {
			v := strings.TrimPrefix(args[i], "--reuse=")
			if args[i] == "--reuse" {
				if i+1 >= len(args) {
					return nil, errors.New("--reuse needs an age such as 24h or 7d, or any")
				}
				i++
				v = args[i]
			}
			d, err := apicache.ParseAge(v)
			if err != nil {
				return nil, err
			}
			reuse = d
			continue
		}
		parsed = append(parsed, args[i])
	}
	a, err := crawl.Parse(prog+" "+chain, parsed, Options(chain))
	if err != nil {
		return nil, err
	}
	j := &Job{prog: prog, Chain: chain, Args: append([]string(nil), args...), AuditDir: a.Str("--audit"), Evidence: !a.Flag("--no-evidence")}
	j.Stamp = audit.StampOptions{OTS: a.Flag("--ots"), TSA: TSAConfig(a.Str("--tsa"))}
	if j.AuditDir == "" && (j.Stamp.OTS || j.Stamp.TSA.URL != "") {
		return nil, errors.New("--ots and --tsa timestamp the audit log, so they need --audit FOLDER")
	}
	var label, rn, re string
	if chain == "eth" {
		j.ethCfg = eth.ConfigFrom(a)
		c := j.ethCfg
		j.Out, j.NodesOut, label, rn, re = c.Out, c.NodesOut, c.LabelCSV, c.ResumeFromNodes, c.ResumeFromEdges
		j.secrets = []string{c.APIKey}
	} else if chain == "osint" {
		j.osintCfg = osint.ConfigFrom(a)
		c := j.osintCfg
		j.Out, j.NodesOut, j.secrets = c.Out, c.JSONOut, c.Secrets()
		for _, n := range c.Nodes {
			j.inputs = append(j.inputs, [2]string{"nodes", n})
		}
		if c.OFACFile != "" {
			j.inputs = append(j.inputs, [2]string{"ofac list", c.OFACFile})
		}
	} else if chain == "tron" {
		j.tronCfg = tron.ConfigFrom(a)
		c := j.tronCfg
		j.Out, j.NodesOut, label = c.Out, c.NodesOut, c.LabelCSV
		j.secrets = []string{c.APIKey}
	} else {
		j.btcCfg = btc.ConfigFrom(a)
		c := j.btcCfg
		j.Out, j.NodesOut, label, rn, re = c.Out, c.NodesOut, c.LabelCSV, c.ResumeFromNodes, c.ResumeFromEdges
	}
	if reuse != 0 {
		dir := apicache.DefaultDir()
		w := func(rt http.RoundTripper) http.RoundTripper { return apicache.Wrap(rt, dir, reuse, j.secrets) }
		j.ethCfg.Transport = w(j.ethCfg.Transport)
		j.tronCfg.Transport = w(j.tronCfg.Transport)
		j.osintCfg.Transport = w(j.osintCfg.Transport)
		j.btcCfg.Transport = w(j.btcCfg.Transport)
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
	al, err := audit.Create(j.AuditDir, j.secrets, j.Evidence)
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
	} else if j.Chain == "tron" {
		j.tronCfg.Transport = al.Transport(j.tronCfg.Transport)
	} else if j.Chain == "osint" {
		j.osintCfg.Transport = al.Transport(j.osintCfg.Transport)
	} else {
		j.btcCfg.Transport = al.Transport(j.btcCfg.Transport)
	}
	began := time.Now()
	runErr := j.run(ctx, crawl.Log{Out: ow, Err: ew})
	audit.FlushWriter(ow)
	audit.FlushWriter(ew)
	outs := [][2]string{{"edges", j.Out}, {"nodes", j.NodesOut}, {"unfinished", j.NodesOut + ".unfinished"}, {"clusters", btc.ClustersPath(j.NodesOut)}}
	if j.Chain == "osint" {
		outs = [][2]string{{"osint csv", j.Out}, {"osint json", j.NodesOut}}
	}
	for _, o := range outs {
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
	fmt.Fprintf(log.Err, "\n[audit] log: %s\n[audit] final hash: %s\n", al.Path(), h)
	if err == nil && (j.Stamp.OTS || j.Stamp.TSA.URL != "") {
		// Timestamping must not hang on a slow service after the work is done.
		sctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		res, serr := audit.Stamp(sctx, al.Path(), j.Stamp)
		cancel()
		j.Stamped = &res
		PrintStamp(log.Err, res, serr)
	}
	fmt.Fprintf(log.Err, "[audit] check it later with: %s verify %s\n", j.prog, j.AuditDir)
	return runErr
}

func (j *Job) run(ctx context.Context, log crawl.Log) error {
	switch j.Chain {
	case "eth":
		return eth.Run(ctx, j.ethCfg, log)
	case "tron":
		return tron.Run(ctx, j.tronCfg, log)
	case "osint":
		return osint.Run(ctx, j.osintCfg, log)
	}
	return btc.Run(ctx, j.btcCfg, log)
}

func abs(p string) string {
	if a, err := filepath.Abs(p); err == nil {
		return a
	}
	return p
}

// TSAConfig turns a --tsa value into a config: a URL, or "freetsa".
// Credentials come from the environment so they never land in a log.
func TSAConfig(v string) tsa.Config {
	v = strings.TrimSpace(v)
	if strings.EqualFold(v, "freetsa") {
		v = tsa.FreeTSA
	}
	return tsa.Config{URL: v, Username: os.Getenv("GV_TSA_USER"), Password: os.Getenv("GV_TSA_PASSWORD")}
}

// PrintStamp reports timestamps in the same style as the rest of the run.
func PrintStamp(w io.Writer, r audit.StampResult, err error) {
	if r.OTSFile != "" {
		fmt.Fprintf(w, "[audit] OpenTimestamps: sent to %d calendar(s), proof %s (complete in a few hours: run verify --online)\n", r.Calendars, r.OTSFile)
	}
	if r.OTSError != "" {
		fmt.Fprintf(w, "[audit] OpenTimestamps failed: %s\n", r.OTSError)
	}
	if r.TSRFile != "" {
		fmt.Fprintf(w, "[audit] RFC 3161 timestamp: %s by %s, saved %s\n", r.TSRTime.Format(time.RFC3339), r.TSA, r.TSRFile)
	}
	if r.TSAError != "" {
		fmt.Fprintf(w, "[audit] RFC 3161 timestamp failed: %s\n", r.TSAError)
	}
	if err != nil && r.OTSFile == "" && r.TSRFile == "" {
		fmt.Fprintf(w, "[audit] no timestamp obtained: %v\n", err)
	}
}
