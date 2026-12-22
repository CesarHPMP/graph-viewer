package parity

import (
	"bytes"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CesarHPMP/graph-viewer/internal/btc"
	"github.com/CesarHPMP/graph-viewer/internal/cli"
	"github.com/CesarHPMP/graph-viewer/internal/eth"
	"github.com/CesarHPMP/graph-viewer/internal/mockchain"
)

// A crawl that stops at --max-addresses counts only what it expanded and
// says how many addresses it left; one that finishes says nothing is left.
func TestAddressLimit(t *testing.T) {
	btcSrv := httptest.NewServer(mockchain.NewBTC())
	defer btcSrv.Close()
	ethSrv := httptest.NewServer(mockchain.NewETH())
	defer ethSrv.Close()
	btc.APIBase, eth.APIBase = btcSrv.URL+"/api", ethSrv.URL+"/v2/api"
	for _, c := range []struct{ chain, seed, limit, expanded string }{
		{"btc", mockchain.BSeed, "2", "expanded: 2 "},
		{"eth", mockchain.ESeed, "2", "expanded (PATH/SEED): 2 "},
		{"btc", mockchain.BSeed, "100", ""},
		{"eth", mockchain.ESeed, "100", ""},
	} {
		dir := t.TempDir()
		args := []string{c.chain, "--seed", c.seed, "--max-addresses", c.limit, "--rate-sleep", "0", "--out", filepath.Join(dir, "e.csv"), "--nodes-out", filepath.Join(dir, "n.csv")}
		if c.chain == "eth" {
			args = append(args, "--api-key", "k")
		}
		var out, errb bytes.Buffer
		if code := cli.Main("t", args, &out, &errb); code != 0 {
			t.Fatal(errb.String())
		}
		capped := c.limit == "2"
		if !strings.Contains(out.String(), c.expanded) || strings.Contains(out.String(), "found but not expanded: 0") == capped || strings.Contains(errb.String(), "stopped at --max-addresses 2: ") != capped {
			t.Errorf("%s, limit %s:\n%s\n%s", c.chain, c.limit, out.String(), errb.String())
		}
	}
}
