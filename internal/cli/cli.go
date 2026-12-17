// Package cli runs the crawlers from the command line: "eth ..." or "btc ...",
// with the same options as the original Python scripts.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"

	"github.com/CesarHPMP/graph-viewer/internal/btc"
	"github.com/CesarHPMP/graph-viewer/internal/crawl"
	"github.com/CesarHPMP/graph-viewer/internal/eth"
)

const ethDesc = "Crawl an ETH fund-flow tree via the Etherscan API, with per-node time windows anchored to receipt time and hub/contract terminal detection"
const btcDesc = "Crawl a BTC fund-flow tree via Blockstream.info API (no key required), with per-node time windows, full UTXO edge modelling, change address flagging, and hub detection."

// IsCrawlCommand reports whether args start with a crawler subcommand.
func IsCrawlCommand(args []string) bool {
	return len(args) > 0 && (args[0] == "eth" || args[0] == "btc")
}

// Main runs "eth ..." or "btc ..." and returns the process exit code.
func Main(prog string, args []string, stdout, stderr io.Writer) int {
	if !IsCrawlCommand(args) {
		fmt.Fprintf(stderr, "usage: %s eth|btc [options]   (add --help for the options)\n", prog)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	log := crawl.Log{Out: stdout, Err: stderr}
	name := prog + " " + args[0]
	opts, desc := eth.Options, ethDesc
	if args[0] == "btc" {
		opts, desc = btc.Options, btcDesc
	}
	a, err := crawl.Parse(name, args[1:], opts)
	if errors.Is(err, crawl.ErrHelp) {
		fmt.Fprint(stdout, crawl.Usage(name, desc, opts))
		return 0
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if args[0] == "eth" {
		err = eth.Run(ctx, eth.ConfigFrom(a), log)
	} else {
		err = btc.Run(ctx, btc.ConfigFrom(a), log)
	}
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
