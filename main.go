// Graph Viewer: a desktop viewer for Maltego graphs and BTC/ETH fund-flow
// crawls, with the crawlers built in.
//
//	graph-viewer                 open the app
//	graph-viewer eth|btc|tron [opts]  run a crawler in the terminal (see --help)
package main

import (
	"embed"
	"fmt"
	"io/fs"
	"os"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"

	"github.com/CesarHPMP/graph-viewer/internal/cli"
	"github.com/CesarHPMP/graph-viewer/internal/job"
	"github.com/CesarHPMP/graph-viewer/internal/offline"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed build/appicon.png
var icon []byte

// Version is set at build time with -ldflags "-X main.Version=v1.2.3".
var Version = "dev"

func main() {
	job.Version = Version
	offline.Install()
	args := os.Args[1:]
	if cli.IsCrawlCommand(args) {
		os.Exit(cli.Main("graph-viewer", args, os.Stdout, os.Stderr))
	}
	if len(args) > 0 && (args[0] == "--version" || args[0] == "version") {
		fmt.Println("graph-viewer", Version)
		return
	}
	if len(args) > 0 && (args[0] == "-h" || args[0] == "--help" || args[0] == "help") {
		fmt.Println("usage: graph-viewer               open the app\n       graph-viewer eth [options]  crawl Ethereum (Etherscan)\n       graph-viewer btc [options]  crawl Bitcoin (Blockstream)\n       graph-viewer tron [options] crawl Tron: TRX and USDT (TronGrid)\n       graph-viewer osint [options] OSINT on a crawl's addresses (sanctions, owners, balances…)\n       graph-viewer verify FOLDER  check an audit log and its timestamps\n       graph-viewer stamp FOLDER   timestamp an audit log (OpenTimestamps / RFC 3161)\n       graph-viewer report FOLDER  chain-of-custody report in Portuguese\n       graph-viewer review CASE.zip --reviewer NAME --verdict V  sign off a case package\n       graph-viewer bridge TXHASH...  where a cross-chain transfer went (LayerZero, Wormhole, Across, Circle CCTP, deBridge, THORChain)\n       graph-viewer [--view-only] [FILE]  open FILE; --view-only locks the session against changes\n       graph-viewer --version\n\nAdd --offline to any command (or set GV_OFFLINE=1) to contact only this computer and the local network.")
		return
	}
	page, err := fs.Sub(assets, "frontend/dist")
	if err != nil {
		panic(err)
	}
	app := NewApp()
	var lerr error
	if app.viewOnly, app.startFile, lerr = parseLaunchArgs(args); lerr != nil {
		fmt.Fprintln(os.Stderr, "graph-viewer:", lerr)
		os.Exit(2)
	}
	err = wails.Run(&options.App{
		Title:            "Graph Viewer",
		Width:            1440,
		Height:           900,
		MinWidth:         900,
		MinHeight:        600,
		BackgroundColour: &options.RGBA{R: 16, G: 20, B: 24, A: 255},
		AssetServer:      &assetserver.Options{Assets: page},
		OnStartup:        app.startup,
		OnShutdown:       app.shutdown,
		OnDomReady:       app.domReady,
		Bind:             []any{app},
		Linux: &linux.Options{
			Icon:        icon,
			ProgramName: "graph-viewer",
		},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}
