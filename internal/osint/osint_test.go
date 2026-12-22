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

// A bech32 address is the same in capitals, on the list or asked about.
func TestSDNAddressForm(t *testing.T) {
	list := func(addr string) map[string][]Sanction {
		found, _, err := ParseSDN([]byte(strings.Replace(sdn, "0xAbCdEf0000000000000000000000000000000001", addr, 1)))
		if err != nil {
			t.Fatal(err)
		}
		return found
	}
	if len(list("BC1QBAD")["bc1qbad"]) != 1 || len(list("0XBAD")["0xbad"]) != 1 || len(list("TBaD")["TBaD"]) != 1 {
		t.Error("a listed address is not found by its usual form")
	}
}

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
		case p == "/wallet/triggerconstantcontract":
			var q struct{ Data string }
			json.NewDecoder(r.Body).Decode(&q)
			answer := map[string]string{"e47d6060": "1", "fe575a87": "0", "70a08231": "17d7840"}[q.Data[:8]] // USDT frozen, 25 held
			w.Write([]byte(`{"result":{"result":true},"constant_result":["` + strings.Repeat("0", 64-len(answer)) + answer + `"]}`))
		case p == "/sdn.xml":
			w.Write([]byte(sdn))
		case strings.HasPrefix(p, "/esplora/address/"):
			w.Write([]byte(`{"address":"x","chain_stats":{"funded_txo_sum":300000000,"spent_txo_sum":300000000,"tx_count":4}}`))
		case strings.HasPrefix(p, "/v1/accounts/"):
			w.Write([]byte(`{"data":[{"balance":2000000,"trc20":[{"` + usdtTron + `":"25000000000"}]}]}`))
		case strings.HasPrefix(p, "/labels/address/tron/"):
			w.Write([]byte(`{"entity":{"name":"Binance","readableCategory":"Exchange"},"labels":[{"readableType":"Hot Wallet"}]}`))
		case p == "/ninja/posts":
			if r.URL.Query().Get("content") == "1BadBtc" {
				w.Write([]byte(`{"result":"success","data":{"total_results":3,"posts":[{"post_id":9,"topic_id":7,"author":"victim","title":"<b>Scam</b> campaign","date":"2024-01-01","content":"send to <b>1BadBtc</b> now"}]}}`))
			} else {
				w.Write([]byte(`{"result":"success","data":{"total_results":0,"posts":[]}}`))
			}
		case p == "/hn/search":
			w.Write([]byte(`{"nbHits":0,"hits":[]}`))
		case strings.HasPrefix(p, "/labels/"):
			w.Write([]byte(`{"entity":{"name":"Unknown"},"labels":[]}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	OFACURL, TronGridAPI, NinjasticAPI, HNAPI = srv.URL+"/sdn.xml", srv.URL, srv.URL+"/ninja", srv.URL+"/hn"
	cacheFile := filepath.Join(t.TempDir(), "sdn.xml")
	OFACCache = func() string { return cacheFile }
	old := labels.APIBase
	labels.APIBase = srv.URL + "/labels"
	defer func() { labels.APIBase = old }()

	dir := t.TempDir()
	nodes := filepath.Join(dir, "n.csv")
	os.WriteFile(nodes, []byte("address,role\n1BadBtc,SEED\n0xABCDEF0000000000000000000000000000000001,PATH\nTJRabPrwbZy45sbavfcjinPJC18kjpRTv8,HUB_TERMINAL\n"), 0o644)
	edges := filepath.Join(dir, "e.csv")
	os.WriteFile(edges, []byte("tx_hash,from,to\n"+strings.Repeat("ab", 32)+",1BadBtc,x\n"), 0o644)
	tagDir := filepath.Join(dir, "tags")
	os.MkdirAll(filepath.Join(tagDir, "mine"), 0o755)
	os.WriteFile(filepath.Join(tagDir, "mine", "case.yaml"), []byte("title: Case 12\ncreator: Examiner\ncategory: user\nabuse: scam\nsource: forum post\ntags:\n- address: '0xabcdef0000000000000000000000000000000001'\n  label: Fake exchange\n"), 0o644)
	cfg := Config{Nodes: []string{nodes}, Txs: []string{edges}, Out: filepath.Join(dir, "o.csv"), JSONOut: filepath.Join(dir, "o.json"), Limit: 10,
		APIBase: srv.URL + "/esplora", Skip: map[string]bool{"tags": true}, TagsDir: tagDir, FlagBTC: 0.5, FlagETH: 10, FlagUSDT: 10000}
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
	if f := got["1BadBtc"]; len(f.Sanctions) != 1 || f.Sanctions[0].Name != "BAD ACTOR" || strings.Join(f.Flags, " ") != "SANCTIONED MENTIONED EMPTIED" ||
		f.Mentions.Total != 1 || f.Mentions.Reported["bitcointalk"] != 3 || f.Mentions.Items[0].Excerpt != "send to 1BadBtc now" || f.Mentions.Items[0].URL != "https://bitcointalk.org/index.php?topic=7.msg9#msg9" || f.Mentions.Items[0].Title != "Scam campaign" {
		t.Fatalf("btc: %+v", f)
	}
	if f := got["0xabcdef0000000000000000000000000000000001"]; len(f.Sanctions) != 1 || len(f.LocalTags) != 1 || f.LocalTags[0].Abuse != "scam" ||
		!strings.Contains(strings.Join(f.Flags, " "), "ABUSE") || !strings.Contains(f.Summary(), "Fake exchange (user)") {
		t.Fatalf("eth (case-insensitive match): %+v", f)
	}
	if f := got["TJRabPrwbZy45sbavfcjinPJC18kjpRTv8"]; f.Balance == nil || f.Balance.USDT != 25000 || strings.Join(f.Flags, " ") != "FROZEN EXCHANGE HIGH_BALANCE HUB" ||
		f.Summary() != "FROZEN: USDT 25.00 · Binance" || f.FrozenAsOf == "" {
		t.Fatalf("tron: %+v %v", f, f.Balance)
	}
	if f := got[strings.Repeat("ab", 32)]; f.Chain != "tx" || f.Mentions == nil || f.Balance != nil {
		t.Fatalf("tx: %+v", f)
	}
	csv, _ := os.ReadFile(cfg.Out)
	if !strings.Contains(string(csv), "OFAC SANCTIONED: BAD ACTOR") || strings.Contains(string(csv), "X123") {
		t.Fatalf("csv:\n%s", csv)
	}
}
