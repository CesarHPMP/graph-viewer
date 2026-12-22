package osint

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/CesarHPMP/graph-viewer/internal/crawl"
	"github.com/CesarHPMP/graph-viewer/internal/labels"
	"github.com/CesarHPMP/graph-viewer/internal/pycsv"
)

// Each EVM address is asked about on its own network. What can't be asked
// there is not checked: Ethereum is never asked instead.
func TestAddressNetwork(t *testing.T) {
	asked := map[string][]string{} // address -> chain ids asked
	names := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("chainid") == "" { // the name sources
			names++
			w.Write([]byte(`<title>Somebody | Address</title>`))
			return
		}
		if a := q.Get("address"); q.Get("module") != "logs" {
			asked[a] = append(asked[a], q.Get("chainid"))
		}
		switch {
		case q.Get("chainid") == "8453":
			w.Write([]byte(`{"status":"0","message":"NOTOK","result":"Free API access is not supported for this chain."}`))
		case q.Get("module") == "logs":
			w.Write([]byte(`{"status":"0","message":"No records found","result":[]}`))
		case q.Get("action") == "balance":
			w.Write([]byte(`{"status":"1","message":"OK","result":"20000000000000000000"}`))
		case q.Get("action") == "eth_call":
			w.Write([]byte(`{"result":"0x` + strings.Repeat("0", 64) + `"}`))
		case q.Get("action") == "eth_getCode":
			w.Write([]byte(`{"result":"0x"}`))
		default:
			w.Write([]byte(`{"result":"0x1"}`))
		}
	}))
	defer srv.Close()
	oldAPI, oldPage, oldLabels := EtherscanAPI, EtherscanPage, labels.APIBase
	EtherscanAPI, EtherscanPage, labels.APIBase = srv.URL, srv.URL+"/", srv.URL
	defer func() { EtherscanAPI, EtherscanPage, labels.APIBase = oldAPI, oldPage, oldLabels }()

	a := func(digit string) string { return "0x" + strings.Repeat(digit, 40) }
	dir := t.TempDir()
	nodes := filepath.Join(dir, "nodes.csv")
	os.WriteFile(nodes, []byte("address,role,network\n"+a("1")+",,polygon\n"+a("2")+",,Arbitrum;ethereum\n"+a("3")+",,zksync\n"+a("4")+",,base\n"+a("5")+",,\n"), 0o644)
	cfg := Config{Nodes: []string{nodes}, Out: filepath.Join(dir, "o.csv"), JSONOut: filepath.Join(dir, "o.json"), EtherscanKey: "k", FlagETH: 10, FlagUSDT: 1e4,
		Skip: map[string]bool{"ofac": true, "library": true, "mentions": true}}
	if err := Run(context.Background(), cfg, crawl.Log{Out: io.Discard, Err: io.Discard}); err != nil {
		t.Fatal(err)
	}
	for digit, want := range map[string]string{"1": "137", "2": "42161", "3": "", "4": "8453", "5": "1"} {
		got := asked[a(digit)]
		slices.Sort(got)
		if s := strings.Join(slices.Compact(got), " "); s != want {
			t.Errorf("%s: asked on chains %q, want %q", a(digit), s, want)
		}
	}
	_, rows, err := pycsv.ReadFile(cfg.Out)
	if err != nil {
		t.Fatal(err)
	}
	const ethereumOnly = "stablecoin balance, freeze, blacklist history, etherscan tags, cryptolabel"
	for i, want := range [][5]string{ // network, unit, flags, not checked, part of the errors
		{"polygon", "POL", "", ethereumOnly, ""},
		{"arbitrum", "ETH", "HIGH_BALANCE", "network ethereum, " + ethereumOnly, ""},
		{"zksync", "", "", "balance, contract code, " + ethereumOnly, `unknown network "zksync"`},
		{"base", "", "", "balance, contract code, " + ethereumOnly, "Free API access is not supported"},
		{"ethereum", "ETH", "HIGH_BALANCE", "", ""},
	} {
		r := rows[i]
		unchecked := r.String("osint_unchecked")
		if i == 4 { // its name sources are other tests' work
			unchecked = ""
		}
		flags := strings.ReplaceAll(r.String("osint_flags"), "NAMED ", "")
		if r.String("network") != want[0] || r.String("balance_unit") != want[1] || flags != want[2] || unchecked != want[3] || !strings.Contains(r.String("osint_errors"), want[4]) {
			t.Errorf("row %d: network %q, unit %q, flags %q, unchecked %q, errors %q; want %q", i, r.String("network"), r.String("balance_unit"), flags, unchecked, r.String("osint_errors"), want)
		}
	}
	if names != 2 { // the Ethereum address: its page and CryptoLabel
		t.Errorf("%d questions to the sources that only know Ethereum, want 2", names)
	}
}
