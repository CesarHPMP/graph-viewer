package eth

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CesarHPMP/graph-viewer/internal/crawl"
)

// A seed receives 1 ETH, then sends 500 real USDT to A and 900 fake "USDT"
// to B. With --tokens USDT only the real one is followed; with --tokens all
// the fake one is listed and marked.
func TestTokens(t *testing.T) {
	const seed, a, b, f = "0x0000000000000000000000000000000000000001", "0x00000000000000000000000000000000000000aa", "0x00000000000000000000000000000000000000bb", "0x00000000000000000000000000000000000000ff"
	const fake = "0x1111111111111111111111111111111111111111"
	usdt := officialTokens["1"]["USDT"]
	var chains []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		chains = append(chains, q.Get("chainid"))
		res := []any{}
		addr := q.Get("address")
		switch q.Get("action") {
		case "eth_getCode":
			json.NewEncoder(w).Encode(map[string]any{"result": "0x"})
			return
		case "txlist":
			if addr == seed {
				res = append(res, map[string]any{"hash": "0x01", "blockNumber": "1", "timeStamp": "1700000000", "from": f, "to": seed, "value": "1000000000000000000", "isError": "0"})
			}
		case "tokentx":
			if addr == seed {
				real := map[string]any{"hash": "0x02", "blockNumber": "2", "timeStamp": "1700086400", "from": seed, "to": a, "value": "500000000", "tokenDecimal": "6", "tokenSymbol": "USDT", "contractAddress": usdt}
				bogus := map[string]any{"hash": "0x03", "blockNumber": "3", "timeStamp": "1700086500", "from": seed, "to": b, "value": "900000000000000000000", "tokenDecimal": "18", "tokenSymbol": "USDT", "contractAddress": fake}
				switch q.Get("contractaddress") {
				case usdt:
					res = append(res, real)
				case "":
					res = append(res, real, bogus)
				}
			}
		}
		st := "1"
		if len(res) == 0 {
			st = "0"
		}
		json.NewEncoder(w).Encode(map[string]any{"status": st, "message": "No transactions found", "result": res})
	}))
	defer srv.Close()
	old := APIBase
	APIBase = srv.URL
	defer func() { APIBase = old }()

	run := func(tokens ...string) []map[string]string {
		dir := t.TempDir()
		args := []string{"--api-key", "k", "--seed", seed, "--depth", "1", "--rate-sleep", "0", "--network", "ethereum", "--out", filepath.Join(dir, "e.csv"), "--nodes-out", filepath.Join(dir, "n.csv"), "--tokens"}
		pa, err := crawl.Parse("t", append(args, tokens...), Options)
		if err != nil {
			t.Fatal(err)
		}
		var out, errb bytes.Buffer
		if err := Run(context.Background(), ConfigFrom(pa), crawl.Log{Out: &out, Err: &errb}); err != nil {
			t.Fatalf("%v %s", err, errb.String())
		}
		fh, _ := os.Open(filepath.Join(dir, "e.csv"))
		defer fh.Close()
		recs, _ := csv.NewReader(fh).ReadAll()
		var rows []map[string]string
		for _, r := range recs[1:] {
			m := map[string]string{}
			for i, h := range recs[0] {
				m[h] = r[i]
			}
			rows = append(rows, m)
		}
		return rows
	}
	rows := run("USDT")
	var real int
	for _, r := range rows {
		if r["to"] == b {
			t.Fatal("fake token followed with --tokens USDT")
		}
		if r["to"] == a && r["asset"] == "USDT" && r["amount"] == "500.0" && r["value_eth"] == "" && r["transfer_type"] == "token" {
			real++
		}
	}
	if real != 1 {
		t.Fatalf("real USDT rows = %d: %v", real, rows)
	}
	marked := false
	for _, r := range run("all") {
		if r["to"] == b && r["asset"] == "USDT (NOT the official contract)" {
			marked = true
		}
	}
	if !marked {
		t.Fatal("fake USDT not marked")
	}
	for _, c := range chains {
		if c != "1" {
			t.Fatalf("chainid %q", c)
		}
	}
	if _, err := ParseTokens("USDT", Network{"x", "999", "X"}); err == nil {
		t.Fatal("unknown network's USDT accepted by symbol")
	}
}

// A rate limit that never lifts on A's lookups makes A FETCH_FAILED, not an
// address with no transactions, and a failed contract check isn't a wallet.
func TestFetchFailed(t *testing.T) {
	const seed, a = "0x0000000000000000000000000000000000000001", "0x00000000000000000000000000000000000000aa"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("address") == a {
			json.NewEncoder(w).Encode(map[string]any{"status": "0", "message": "NOTOK", "result": "Max rate limit reached"})
			return
		}
		if q.Get("action") == "eth_getCode" {
			json.NewEncoder(w).Encode(map[string]any{"result": "0x"})
			return
		}
		tx := map[string]any{"hash": "0x01", "blockNumber": "1", "timeStamp": "1700000000", "from": seed, "to": a, "value": "1", "isError": "0"}
		json.NewEncoder(w).Encode(map[string]any{"status": "1", "message": "OK", "result": []any{tx}})
	}))
	defer srv.Close()
	oldBase, oldScale := APIBase, crawl.RetryScale
	APIBase, crawl.RetryScale = srv.URL, 0
	defer func() { APIBase, crawl.RetryScale = oldBase, oldScale }()
	dir := t.TempDir()
	pa, err := crawl.Parse("t", []string{"--api-key", "k", "--seed", seed, "--depth", "2", "--rate-sleep", "0", "--out", filepath.Join(dir, "e.csv"), "--nodes-out", filepath.Join(dir, "n.csv")}, Options)
	if err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if err := Run(context.Background(), ConfigFrom(pa), crawl.Log{Out: &out, Err: &errb}); err != nil {
		t.Fatal(err)
	}
	nodes, _ := os.ReadFile(filepath.Join(dir, "n.csv"))
	if !bytes.Contains(nodes, []byte(a+",FETCH_FAILED")) || !bytes.Contains(errb.Bytes(), []byte("could not be fetched")) {
		t.Fatalf("nodes:\n%s\nlog:\n%s", nodes, errb.String())
	}
}

// A refused API key stops the crawl at once.
func TestBadKey(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		json.NewEncoder(w).Encode(map[string]any{"status": "0", "message": "NOTOK", "result": "Invalid API Key (#err2)|1"})
	}))
	defer srv.Close()
	old := APIBase
	APIBase = srv.URL
	defer func() { APIBase = old }()
	dir := t.TempDir()
	pa, _ := crawl.Parse("t", []string{"--api-key", "bad", "--seed", "0x0000000000000000000000000000000000000001", "--rate-sleep", "0", "--out", filepath.Join(dir, "e.csv"), "--nodes-out", filepath.Join(dir, "n.csv")}, Options)
	err := Run(context.Background(), ConfigFrom(pa), crawl.Log{Out: &bytes.Buffer{}, Err: &bytes.Buffer{}})
	if err == nil || !strings.Contains(err.Error(), "refused the API key") || calls != 1 {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
}

// A network the free key doesn't cover stops the crawl with one clear error.
func TestPaidNetwork(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		json.NewEncoder(w).Encode(map[string]any{"status": "0", "message": "NOTOK", "result": "Free API access is not supported for this chain. Please upgrade your api plan for full chain coverage. https://etherscan.io/apis"})
	}))
	defer srv.Close()
	old := APIBase
	APIBase = srv.URL
	defer func() { APIBase = old }()
	dir := t.TempDir()
	pa, _ := crawl.Parse("t", []string{"--api-key", "k", "--network", "base", "--seed", "0x0000000000000000000000000000000000000001", "--rate-sleep", "0", "--out", filepath.Join(dir, "e.csv"), "--nodes-out", filepath.Join(dir, "n.csv")}, Options)
	err := Run(context.Background(), ConfigFrom(pa), crawl.Log{Out: &bytes.Buffer{}, Err: &bytes.Buffer{}})
	if err == nil || !strings.Contains(err.Error(), "paid plan") || calls != 1 {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
}
