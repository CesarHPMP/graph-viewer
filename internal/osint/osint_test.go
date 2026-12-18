package osint

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CesarHPMP/graph-viewer/internal/crawl"
	"github.com/CesarHPMP/graph-viewer/internal/labels"
)

const sdn = `<?xml version="1.0"?><sdnList xmlns="http://tempuri.org/sdnList.xsd">
<sdnEntry><uid>1</uid><lastName>BAD ACTOR</lastName><programList><program>CYBER2</program></programList>
<idList><id><idType>Digital Currency Address - XBT</idType><idNumber>1BadBtc</idNumber></id>
<id><idType>Passport</idType><idNumber>X123</idNumber></id>
<id><idType>Digital Currency Address - ETH</idType><idNumber>0xAbCdEf0000000000000000000000000000000001</idNumber></id></idList></sdnEntry>
</sdnList>`

func TestRun(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		switch {
		case p == "/sdn.xml":
			w.Write([]byte(sdn))
		case strings.HasPrefix(p, "/esplora/address/"):
			w.Write([]byte(`{"address":"x","chain_stats":{"funded_txo_sum":300000000,"spent_txo_sum":300000000,"tx_count":4}}`))
		case strings.HasPrefix(p, "/v1/accounts/"):
			w.Write([]byte(`{"data":[{"balance":2000000,"trc20":[{"` + usdtTron + `":"25000000000"}]}]}`))
		case strings.HasPrefix(p, "/labels/address/tron/"):
			w.Write([]byte(`{"entity":{"name":"Binance","readableCategory":"Exchange"},"labels":[{"readableType":"Hot Wallet"}]}`))
		case strings.HasPrefix(p, "/labels/"):
			w.Write([]byte(`{"entity":{"name":"Unknown"},"labels":[]}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	OFACURL, TronGridAPI = srv.URL+"/sdn.xml", srv.URL
	old := labels.APIBase
	labels.APIBase = srv.URL + "/labels"
	defer func() { labels.APIBase = old }()

	dir := t.TempDir()
	nodes := filepath.Join(dir, "n.csv")
	os.WriteFile(nodes, []byte("address,role\n1BadBtc,SEED\n0xABCDEF0000000000000000000000000000000001,PATH\nTJRabPrwbZy45sbavfcjinPJC18kjpRTv8,HUB_TERMINAL\n"), 0o644)
	cfg := Config{Nodes: []string{nodes}, Out: filepath.Join(dir, "o.csv"), JSONOut: filepath.Join(dir, "o.json"), Limit: 10,
		APIBase: srv.URL + "/esplora", Skip: map[string]bool{"tags": true}, FlagBTC: 0.5, FlagETH: 10, FlagUSDT: 10000}
	var out, errb bytes.Buffer
	if err := Run(context.Background(), cfg, crawl.Log{Out: &out, Err: &errb}); err != nil {
		t.Fatal(err, errb.String())
	}
	var res struct{ Results []Finding }
	b, _ := os.ReadFile(cfg.JSONOut)
	json.Unmarshal(b, &res)
	got := map[string]Finding{}
	for _, f := range res.Results {
		got[f.Address] = f
	}
	if f := got["1BadBtc"]; len(f.Sanctions) != 1 || f.Sanctions[0].Name != "BAD ACTOR" || strings.Join(f.Flags, " ") != "SANCTIONED EMPTIED" {
		t.Fatalf("btc: %+v", f)
	}
	if f := got["0xabcdef0000000000000000000000000000000001"]; len(f.Sanctions) != 1 {
		t.Fatalf("eth (case-insensitive match): %+v", f)
	}
	if f := got["TJRabPrwbZy45sbavfcjinPJC18kjpRTv8"]; f.Balance == nil || f.Balance.USDT != 25000 || strings.Join(f.Flags, " ") != "EXCHANGE HIGH_BALANCE HUB" || f.Summary() != "Binance" {
		t.Fatalf("tron: %+v %v", f, f.Balance)
	}
	csv, _ := os.ReadFile(cfg.Out)
	if !strings.Contains(string(csv), "OFAC SANCTIONED: BAD ACTOR") || strings.Contains(string(csv), "X123") {
		t.Fatalf("csv:\n%s", csv)
	}
}
