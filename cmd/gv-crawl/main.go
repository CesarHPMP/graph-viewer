// gv-crawl runs the built-in BTC and ETH crawlers without the app window.
//
//	gv-crawl eth --api-key KEY --seed 0x... --depth 2
//	gv-crawl btc --seed bc1... --depth 2 --audit case-12/run-1
//	gv-crawl verify case-12/run-1
package main

import (
	"os"

	"github.com/CesarHPMP/graph-viewer/internal/cli"
	"github.com/CesarHPMP/graph-viewer/internal/job"
)

// Version is set at build time with -ldflags "-X main.Version=v1.2.3".
var Version = "dev"

func main() {
	job.Version = Version
	os.Exit(cli.Main("gv-crawl", os.Args[1:], os.Stdout, os.Stderr))
}
