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

	"github.com/CesarHPMP/graph-viewer/internal/audit"
	"github.com/CesarHPMP/graph-viewer/internal/btc"
	"github.com/CesarHPMP/graph-viewer/internal/crawl"
	"github.com/CesarHPMP/graph-viewer/internal/job"
)

const ethDesc = "Crawl an ETH fund-flow tree via the Etherscan API, with per-node time windows anchored to receipt time and hub/contract terminal detection"
const btcDesc = "Crawl a BTC fund-flow tree via Blockstream.info API (no key required), with per-node time windows, full UTXO edge modelling, change address flagging, and hub detection."

// IsCrawlCommand reports whether args start with a crawler subcommand
// ("eth", "btc") or "verify".
func IsCrawlCommand(args []string) bool {
	return len(args) > 0 && (args[0] == "eth" || args[0] == "btc" || args[0] == "verify")
}

// Main runs "eth ...", "btc ..." or "verify ..." and returns the exit code.
func Main(prog string, args []string, stdout, stderr io.Writer) int {
	if !IsCrawlCommand(args) {
		fmt.Fprintf(stderr, "usage: %s eth|btc [options]   (add --help for the options)\n       %s verify FOLDER   (check an audit log)\n", prog, prog)
		return 2
	}
	if args[0] == "verify" {
		return Verify(prog, args[1:], stdout, stderr)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	log := crawl.Log{Out: stdout, Err: stderr}
	name := prog + " " + args[0]
	desc := ethDesc
	if args[0] == "btc" {
		desc = btcDesc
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

// Verify checks audit logs: "verify FOLDER [FOLDER...]", or "--json" first
// for a machine-readable report. Exit code 0 means every log checked out.
func Verify(prog string, args []string, stdout, stderr io.Writer) int {
	asJSON := len(args) > 0 && args[0] == "--json"
	if asJSON {
		args = args[1:]
	}
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprintf(stderr, "usage: %s verify [--json] FOLDER...\n\nRe-checks an audit log written with --audit: the hash chain of every entry,\nevery kept API response, and every input and output file.\n", prog)
		return 2
	}
	code := 0
	for _, dir := range args {
		r, err := audit.Verify(dir)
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
