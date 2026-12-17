// Command server serves the made-up chains from package mockchain, for
// scripts/parity.py.
package main

import (
	"flag"
	"log"
	"net/http"

	"github.com/CesarHPMP/graph-viewer/internal/mockchain"
)

func main() {
	btc := flag.String("btc", "127.0.0.1:18555", "address for the Esplora mock")
	eth := flag.String("eth", "127.0.0.1:18556", "address for the Etherscan mock")
	flag.Parse()
	go func() { log.Fatal(http.ListenAndServe(*btc, mockchain.NewBTC())) }()
	log.Fatal(http.ListenAndServe(*eth, mockchain.NewETH()))
}
