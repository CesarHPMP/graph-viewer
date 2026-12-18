package parity

import (
	"bytes"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/CesarHPMP/graph-viewer/internal/cli"
	"github.com/CesarHPMP/graph-viewer/internal/eth"
	"github.com/CesarHPMP/graph-viewer/internal/mockchain"
)

// --identify-contracts names contract nodes, following proxies.
func TestIdentifyContracts(t *testing.T) {
	srv := httptest.NewServer(mockchain.NewETH())
	defer srv.Close()
	old := eth.APIBase
	eth.APIBase = srv.URL + "/v2/api"
	defer func() { eth.APIBase = old }()
	dir := t.TempDir()
	var out, errb bytes.Buffer
	n := dir + "/n.csv"
	if code := cli.Main("t", []string{"eth", "--seed", mockchain.ESeed, "--depth", "2", "--rate-sleep", "0", "--api-key", "K", "--out", dir + "/e.csv", "--nodes-out", n, "--identify-contracts"}, &out, &errb); code != 0 {
		t.Fatal(errb.String())
	}
	b, _ := os.ReadFile(n)
	lines := strings.Split(string(b), "\n")
	if !strings.HasSuffix(strings.TrimSpace(lines[0]), "contract_name,contract_kind") {
		t.Fatal(lines[0])
	}
	found := false
	for _, l := range lines {
		if strings.HasPrefix(l, mockchain.EC) {
			found = strings.HasSuffix(strings.TrimSpace(l), "UniversalRouter,SWAP")
		}
	}
	if !found || !strings.Contains(out.String(), "UniversalRouter (SWAP)") {
		t.Fatalf("%s\n%s", b, out.String())
	}
}
