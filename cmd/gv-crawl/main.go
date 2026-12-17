// gv-crawl runs the built-in BTC and ETH crawlers without the app window.
//
//	gv-crawl eth --api-key KEY --seed 0x... --depth 2
//	gv-crawl btc --seed bc1... --depth 2
package main

import (
	"os"

	"github.com/CesarHPMP/graph-viewer/internal/cli"
)

func main() { os.Exit(cli.Main("gv-crawl", os.Args[1:], os.Stdout, os.Stderr)) }
