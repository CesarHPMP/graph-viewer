// Package cli runs the crawlers from the command line: "eth ..." or "btc ...",
// with the same options as the original Python scripts.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/CesarHPMP/graph-viewer/internal/audit"
	"github.com/CesarHPMP/graph-viewer/internal/btc"
	"github.com/CesarHPMP/graph-viewer/internal/crawl"
	"github.com/CesarHPMP/graph-viewer/internal/job"
	"github.com/CesarHPMP/graph-viewer/internal/osint"
	"github.com/CesarHPMP/graph-viewer/internal/report"
	"github.com/CesarHPMP/graph-viewer/internal/tags"
)

const ethDesc = "Crawl an ETH fund-flow tree via the Etherscan API, with per-node time windows anchored to receipt time and hub/contract terminal detection"
const tronDesc = "Crawl a Tron fund-flow tree (TRX and TRC-20 tokens, USDT by default) via the TronGrid API, with per-node time windows and hub detection"
const btcDesc = "Crawl a BTC fund-flow tree via Blockstream.info API (no key required), with per-node time windows, full UTXO edge modelling, change address flagging, and hub detection."

// IsCrawlCommand reports whether args start with a crawler subcommand
// ("eth", "btc") or "verify".
func IsCrawlCommand(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "eth", "btc", "tron", "osint", "verify", "stamp", "report", "tags":
		return true
	}
	return false
}

// Main runs "eth ...", "btc ..." or "verify ..." and returns the exit code.
func Main(prog string, args []string, stdout, stderr io.Writer) int {
	if !IsCrawlCommand(args) {
		fmt.Fprintf(stderr, "usage: %s eth|btc|tron|osint [options]   (add --help for the options)\n       %s verify FOLDER   (check an audit log)\n       %s stamp FOLDER    (timestamp an audit log)\n       %s tags update|list|lookup|import   (attribution tag library)\n", prog, prog, prog, prog)
		return 2
	}
	switch args[0] {
	case "verify":
		return Verify(prog, args[1:], stdout, stderr)
	case "stamp":
		return Stamp(prog, args[1:], stdout, stderr)
	case "report":
		return Report(prog, args[1:], stdout, stderr)
	case "tags":
		return Tags(prog, args[1:], stdout, stderr)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	log := crawl.Log{Out: stdout, Err: stderr}
	name := prog + " " + args[0]
	desc := ethDesc
	switch args[0] {
	case "btc":
		desc = btcDesc
	case "tron":
		desc = tronDesc
	case "osint":
		desc = osint.Desc
	}
	j, err := job.Prepare(prog, args[0], args[1:])
	if errors.Is(err, crawl.ErrHelp) {
		fmt.Fprint(stdout, crawl.Usage(name, desc, job.Options(args[0])))
		return 0
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	err = j.Run(ctx, log)
	switch {
	case err == nil:
		return 0
	case errors.Is(err, context.Canceled):
		return 130
	default:
		if !errors.Is(err, btc.ErrFetchFailed) {
			fmt.Fprintf(stderr, "%s: error: %v\n", name, err)
		}
		return 1
	}
}

// Verify checks audit logs: "verify [--json] [--online] FOLDER...". Exit
// code 0 means every log checked out.
func Verify(prog string, args []string, stdout, stderr io.Writer) int {
	asJSON, online := false, false
	var dirs []string
	for _, a := range args {
		switch a {
		case "--json":
			asJSON = true
		case "--online":
			online = true
		case "-h", "--help":
			dirs = nil
			args = nil
		default:
			dirs = append(dirs, a)
		}
	}
	if len(dirs) == 0 {
		fmt.Fprintf(stderr, "usage: %s verify [--json] [--online] FOLDER...\n\nRe-checks an audit log written with --audit: the hash chain of every entry,\nevery kept API response, every input and output file, and the timestamp\nproofs in its timestamps folder. With --online, pending OpenTimestamps\nproofs are completed and Bitcoin anchors are checked against the block.\n", prog)
		return 2
	}
	code := 0
	for _, dir := range dirs {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		r, err := audit.Check(ctx, dir, online)
		cancel()
		if err != nil {
			fmt.Fprintf(stderr, "%s: %v\n", dir, err)
			code = 1
			continue
		}
		if !r.OK() {
			code = 1
		}
		if asJSON {
			b, _ := json.MarshalIndent(r, "", "  ")
			fmt.Fprintln(stdout, string(b))
			continue
		}
		fmt.Fprintf(stdout, "%s\n", r.Path)
		fmt.Fprintf(stdout, "  entries: %d   API responses: %d (%d kept and re-hashed)   files re-hashed: %d\n", r.Entries, r.Responses, r.Evidence, r.Files)
		fmt.Fprintf(stdout, "  final hash: %s\n", r.Head)
		for _, t := range r.Timestamps {
			seq := "an unknown entry"
			if t.Seq > 0 {
				seq = fmt.Sprintf("entry %d", t.Seq)
			}
			fmt.Fprintf(stdout, "  timestamp (%s) of %s: %s\n", t.Kind, seq, t.Status)
			for _, d := range t.Details {
				fmt.Fprintf(stdout, "    %s\n", d)
			}
		}
		if len(r.Timestamps) == 0 {
			fmt.Fprintf(stdout, "  no timestamps (add one with: %s stamp %s)\n", prog, dir)
		}
		for _, n := range r.Notes {
			fmt.Fprintf(stdout, "  note: %s\n", n)
		}
		for _, p := range r.Problems {
			fmt.Fprintf(stdout, "  PROBLEM (line %d): %s\n", p.Line, p.What)
		}
		if r.OK() {
			fmt.Fprintln(stdout, "  OK: the log is intact and every file matches its recorded hash")
		} else {
			fmt.Fprintf(stdout, "  FAILED: %d problem(s)\n", len(r.Problems))
		}
	}
	return code
}

// Stamp timestamps the latest entry of audit logs: "stamp [--ots] [--tsa
// URL] FOLDER...". With neither option it uses OpenTimestamps.
func Stamp(prog string, args []string, stdout, stderr io.Writer) int {
	var o audit.StampOptions
	var dirs []string
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--ots":
			o.OTS = true
		case a == "--tsa" && i+1 < len(args):
			i++
			o.TSA = job.TSAConfig(args[i])
		case strings.HasPrefix(a, "--tsa="):
			o.TSA = job.TSAConfig(strings.TrimPrefix(a, "--tsa="))
		case a == "-h" || a == "--help" || strings.HasPrefix(a, "-"):
			dirs = nil
			i = len(args)
		default:
			dirs = append(dirs, a)
		}
	}
	if len(dirs) == 0 {
		fmt.Fprintf(stderr, "usage: %s stamp [--ots] [--tsa URL|freetsa] FOLDER...\n\nTimestamps the latest entry of an audit log (which covers every entry before\nit). --ots anchors it in Bitcoin with OpenTimestamps; --tsa gets an RFC 3161\ntimestamp from an authority, such as an ICP-Brasil ACT (credentials from\nGV_TSA_USER and GV_TSA_PASSWORD). With neither, OpenTimestamps is used.\nProofs go in the log's timestamps folder; check them with verify.\n", prog)
		return 2
	}
	if !o.OTS && o.TSA.URL == "" {
		o.OTS = true
	}
	code := 0
	for _, dir := range dirs {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		r, err := audit.Stamp(ctx, dir, o)
		cancel()
		fmt.Fprintf(stdout, "%s: entry %d, hash %s\n", dir, r.Seq, r.Hash)
		job.PrintStamp(stdout, r, err)
		if err != nil || r.OTSError != "" || r.TSAError != "" {
			code = 1
		}
	}
	return code
}

// Report writes a chain-of-custody report in Portuguese for an audit log:
// "report [--online] [--case N] [--examiner NAME] [--org ORG] [--notes TEXT]
// [--out FILE] FOLDER". The report's own SHA-256 is printed and saved next to
// it.
func Report(prog string, args []string, stdout, stderr io.Writer) int {
	var c report.Case
	online, out, dir := false, "", ""
	usage := func() int {
		fmt.Fprintf(stderr, "usage: %s report [--online] [--case N] [--examiner NAME] [--org ORG] [--notes TEXT] [--out FILE] FOLDER\n\nWrites a chain-of-custody report in Portuguese (relatório de cadeia de custódia,\nCPP art. 158-B) for an audit log, as an HTML page to print or save as PDF.\nWithout --out it goes to FOLDER/relatorio-cadeia-de-custodia.html.\nWith --online, pending OpenTimestamps proofs are completed first.\n", prog)
		return 2
	}
	val := func(i *int) (string, bool) {
		a := args[*i]
		if k := strings.IndexByte(a, '='); k > 0 {
			return a[k+1:], true
		}
		if *i+1 >= len(args) {
			return "", false
		}
		*i++
		return args[*i], true
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		name := a
		if k := strings.IndexByte(a, '='); k > 0 {
			name = a[:k]
		}
		var ok = true
		switch name {
		case "--online":
			online = true
		case "--case":
			c.Number, ok = val(&i)
		case "--examiner":
			c.Examiner, ok = val(&i)
		case "--org":
			c.Org, ok = val(&i)
		case "--notes":
			c.Notes, ok = val(&i)
		case "--out":
			out, ok = val(&i)
		default:
			if strings.HasPrefix(a, "-") || dir != "" {
				return usage()
			}
			dir = a
		}
		if !ok {
			return usage()
		}
	}
	if dir == "" {
		return usage()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	page, r, err := report.Build(ctx, dir, c, online, job.Version)
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", dir, err)
		return 1
	}
	if out == "" {
		out = filepath.Join(filepath.Dir(r.Path), "relatorio-cadeia-de-custodia.html")
	}
	if err := os.WriteFile(out, []byte(page), 0o644); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	sum, _, _ := audit.HashFile(out)
	os.WriteFile(out+".sha256", []byte(sum+"  "+filepath.Base(out)+"\n"), 0o644)
	fmt.Fprintf(stdout, "report: %s\nSHA-256: %s\n", out, sum)
	if !r.OK() {
		fmt.Fprintf(stdout, "the log has %d problem(s); the report lists them\n", len(r.Problems))
		return 1
	}
	return 0
}

// Tags manages the local attribution tag library.
func Tags(prog string, args []string, stdout, stderr io.Writer) int {
	dir := tags.DefaultDir()
	var rest []string
	for i := 0; i < len(args); i++ {
		if args[i] == "--dir" && i+1 < len(args) {
			dir = args[i+1]
			i++
			continue
		}
		rest = append(rest, args[i])
	}
	usage := func() int {
		fmt.Fprintf(stderr, `usage: %[1]s tags update            download GraphSense's public TagPacks (MIT) into the library
       %[1]s tags list              list the packs in the library
       %[1]s tags lookup ADDRESS... show who each address belongs to, by which pack and source
       %[1]s tags import FILE...    add TagPack YAML files (yours or a colleague's)
Options: --dir FOLDER (default %[2]s)

Lookups are local: no address is sent anywhere. Packs use GraphSense's
TagPack format, so files written by the app can be shared or contributed.
`, prog, dir)
		return 2
	}
	if len(rest) == 0 {
		return usage()
	}
	switch rest[0] {
	case "update":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		if _, err := tags.Update(ctx, dir, nil, func(f string, a ...any) { fmt.Fprintf(stdout, f+"\n", a...) }); err != nil {
			fmt.Fprintf(stderr, "tags update: %v\n", err)
			return 1
		}
		return 0
	case "list":
		l, err := tags.Load(dir)
		if err != nil {
			fmt.Fprintf(stderr, "%v\n", err)
			return 1
		}
		for _, p := range l.Packs {
			fmt.Fprintf(stdout, "%-10s %6d  %s  (%s)  sha256 %s\n", p.Origin, p.Tags, p.File, p.Title, p.SHA256[:16])
		}
		if m := tags.ReadManifest(dir); m != nil {
			fmt.Fprintf(stdout, "GraphSense packs: commit %s, fetched %s\n", m.Commit, m.Fetched)
		}
		fmt.Fprintf(stdout, "%d pack(s), %d tagged address(es)\n", len(l.Packs), l.Addresses())
		for _, e := range l.Errors {
			fmt.Fprintf(stderr, "  [!] %s\n", e)
		}
		return 0
	case "lookup":
		if len(rest) < 2 {
			return usage()
		}
		l, err := tags.Load(dir)
		if err != nil {
			fmt.Fprintf(stderr, "%v\n", err)
			return 1
		}
		for _, a := range rest[1:] {
			ts := l.Lookup(a)
			if len(ts) == 0 {
				fmt.Fprintf(stdout, "%s: no tag\n", a)
				continue
			}
			for _, t := range ts {
				fmt.Fprintf(stdout, "%s: %s", a, t.Label)
				if t.Category != "" {
					fmt.Fprintf(stdout, " [%s]", t.Category)
				}
				fmt.Fprintf(stdout, "  pack %q (%s)", t.Pack, t.PackFile)
				if t.Source != "" {
					fmt.Fprintf(stdout, "  source %s", t.Source)
				}
				if t.Confidence != "" {
					fmt.Fprintf(stdout, "  confidence %s", t.Confidence)
				}
				if t.LastMod != "" {
					fmt.Fprintf(stdout, "  as of %s", t.LastMod)
				}
				fmt.Fprintln(stdout)
			}
		}
		return 0
	case "import":
		if len(rest) < 2 {
			return usage()
		}
		code := 0
		for _, f := range rest[1:] {
			data, err := os.ReadFile(f)
			if err == nil {
				var path string
				var p tags.Pack
				path, p, err = tags.Import(dir, filepath.Base(f), data)
				if err == nil {
					fmt.Fprintf(stdout, "imported %s: %d tags, sha256 %s -> %s\n", f, p.Tags, p.SHA256, path)
					continue
				}
			}
			fmt.Fprintf(stderr, "%s: %v\n", f, err)
			code = 1
		}
		return code
	}
	return usage()
}
