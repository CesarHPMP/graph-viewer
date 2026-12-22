package osint

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/CesarHPMP/graph-viewer/internal/crawl"
	"github.com/CesarHPMP/graph-viewer/internal/tron"
)

func TestBlacklistHistory(t *testing.T) {
	addr := strings.Repeat("0", 24) + "ab" + strings.Repeat("0", 38)
	logs := map[string]string{ // event name -> its logs
		"AddedBlackList":      `[{"data":"0x` + addr + `","blockNumber":"0x20","logIndex":"0x1","timeStamp":"0x5f5e1000","transactionHash":"0xa1"}]`,
		"DestroyedBlackFunds": `[{"data":"0x` + addr + fmt.Sprintf("%064x", 2500000) + `","blockNumber":"0x20","logIndex":"0x2","timeStamp":"0x5f5e1000","transactionHash":"0xd1"}]`,
	}
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		name := blackTopics[r.URL.Query().Get("topic0")]
		if logs[name] == "" {
			w.Write([]byte(`{"status":"0","message":"No records found","result":[]}`))
			return
		}
		w.Write([]byte(`{"status":"1","message":"OK","result":` + logs[name] + `}`))
	}))
	defer srv.Close()
	old := EtherscanAPI
	EtherscanAPI = srv.URL
	defer func() { EtherscanAPI = old }()
	r := &runner{log: crawl.Log{Out: io.Discard, Err: io.Discard}, black: map[string]map[string][]BlackEvent{}, blackErr: map[string]error{}, ctx: context.Background(), hc: srv.Client()}
	got, err := r.blacklistHistory(&Finding{Chain: "eth", Network: "ethereum", Address: "0xAB" + strings.Repeat("0", 38)})
	if err != nil || len(got) != 2 || got[0].Event != "AddedBlackList" || got[1].Amount != 2.5 || got[1].Tx != "0xd1" {
		t.Fatalf("got %+v, %v", got, err)
	}
	r.blacklistHistory(&Finding{Chain: "eth", Network: "ethereum", Address: "0x" + strings.Repeat("1", 40)})
	if calls != 3 {
		t.Errorf("events fetched %d times, want once per event type", calls)
	}
	f := &Finding{Blacklist: got}
	if s := f.BlacklistText(); s != "added 2020-09-13, funds destroyed 2020-09-13 (2.50 USDT)" {
		t.Errorf("text: %s", s)
	}
}

func TestTronBlacklistHistory(t *testing.T) {
	user := "0x" + strings.Repeat("ab", 20)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case q.Get("event_name") == "AddedBlackList" && q.Get("fingerprint") == "":
			w.Write([]byte(`{"data":[{"block_number":5,"block_timestamp":1600000000000,"transaction_id":"t1","event_index":0,"result":{"_user":"` + user + `"}}],"meta":{"fingerprint":"p2"}}`))
		case q.Get("event_name") == "AddedBlackList":
			w.Write([]byte(`{"data":[{"block_number":9,"block_timestamp":1600000100000,"transaction_id":"t3","event_index":0,"result":{"_user":"` + user + `"}}],"meta":{}}`))
		case q.Get("event_name") == "RemovedBlackList":
			w.Write([]byte(`{"data":[{"block_number":7,"block_timestamp":1600000050000,"transaction_id":"t2","event_index":0,"result":{"_user":"` + user + `"}}],"meta":{}}`))
		default:
			w.Write([]byte(`{"data":[],"meta":{}}`))
		}
	}))
	defer srv.Close()
	old := TronGridAPI
	TronGridAPI = srv.URL
	defer func() { TronGridAPI = old }()
	r := &runner{log: crawl.Log{Out: io.Discard, Err: io.Discard}, black: map[string]map[string][]BlackEvent{}, blackErr: map[string]error{}, ctx: context.Background(), hc: srv.Client()}
	got, err := r.blacklistHistory(&Finding{Chain: "tron", Address: tron.FromHex(user)})
	if err != nil || len(got) != 3 || got[0].Tx != "t1" || got[1].Event != "RemovedBlackList" || got[2].Tx != "t3" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

// Etherscan's rate-limit answer is retried, and a check that still fails is
// inconclusive, never clean.
func TestFreezeCheckRateLimit(t *testing.T) {
	limited, broken := 1, false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case broken || limited > 0:
			limited--
			w.Write([]byte(`{"status":"0","message":"NOTOK","result":"Max calls per sec rate limit reached (3/sec)"}`))
		case r.URL.Query().Get("module") == "logs":
			w.Write([]byte(`{"status":"0","message":"No records found","result":[]}`))
		default:
			w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":"0x` + strings.Repeat("0", 64) + `"}`))
		}
	}))
	defer srv.Close()
	old, wait := EtherscanAPI, crawl.RetryScale
	EtherscanAPI, crawl.RetryScale = srv.URL, 0
	defer func() { EtherscanAPI, crawl.RetryScale = old, wait }()
	run := func() *Finding {
		r := &runner{log: crawl.Log{Out: io.Discard, Err: io.Discard}, black: map[string]map[string][]BlackEvent{}, blackErr: map[string]error{},
			ctx: context.Background(), hc: srv.Client(), cfg: Config{EtherscanKey: "k"}}
		f := &Finding{Chain: "eth", Network: "ethereum", Address: "0x" + strings.Repeat("1", 40)}
		r.freezes(f)
		return f
	}
	if f := run(); len(f.Unchecked) != 0 || f.FrozenAsOf == "" || f.FrozenList() != "" {
		t.Fatalf("after one rate-limit answer: %+v", f)
	}
	broken = true
	if f := run(); f.FrozenAsOf != "" || !slices.Equal(f.Unchecked, []string{"blacklist history", "freeze"}) || len(f.Checked) != 0 {
		t.Fatalf("a failed check: checked %v, unchecked %v, at %q", f.Checked, f.Unchecked, f.FrozenAsOf)
	}
	// A freeze confirmed before a later token's call failed stays, with its read time.
	f := &Finding{Frozen: []Frozen{{"USDT", 25}}}
	(&runner{ctx: context.Background()}).freezeFailed(f, "2026-12-20T00:00:00Z", errSkipped)
	if f.FrozenList() != "USDT 25.00; other tokens inconclusive: the check failed" || f.FrozenAsOf == "" {
		t.Errorf("partial check: %q at %q", f.FrozenList(), f.FrozenAsOf)
	}
}

func TestEthStablecoins(t *testing.T) {
	broken := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if broken {
			w.Write([]byte(`{"status":"0","message":"NOTOK","result":"Invalid API Key"}`))
			return
		}
		held := map[string]string{"0xdac17f958d2ee523a2206206994597c13d831ec7": "1312d00", "0xa0b86991c6218b36c1d19d4a2e9eb0ce3606eb48": "4c4b40"}[strings.ToLower(r.URL.Query().Get("to"))]
		w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":"0x` + strings.Repeat("0", 64-len(held)) + held + `"}`))
	}))
	defer srv.Close()
	old, wait := EtherscanAPI, crawl.RetryScale
	EtherscanAPI, crawl.RetryScale = srv.URL, 0
	defer func() { EtherscanAPI, crawl.RetryScale = old, wait }()
	r := &runner{log: crawl.Log{Out: io.Discard, Err: io.Discard}, ctx: context.Background(), hc: srv.Client(), cfg: Config{EtherscanKey: "k"}}
	f := &Finding{Chain: "eth", Network: "ethereum", Address: "0x" + strings.Repeat("1", 40), Balance: &Balance{Unit: "ETH"}}
	if err := r.ethStablecoins(f); err != nil || f.Balance.USDT != 20 || f.Balance.USDC != 5 {
		t.Fatalf("got USDT %v, USDC %v, %v", f.Balance.USDT, f.Balance.USDC, err)
	}
	broken = true
	f.Balance.TxCount = 3 // an empty-looking address with activity would be EMPTIED
	if r.check(f, "stablecoin balance", r.ethStablecoins(f)); !slices.Contains(f.Unchecked, "stablecoin balance") {
		t.Errorf("a failed read was taken as a balance: %v", f.Errors)
	}
	if r.flag(f); len(f.Flags) != 0 {
		t.Errorf("flags from an unread balance: %v", f.Flags)
	}
}
