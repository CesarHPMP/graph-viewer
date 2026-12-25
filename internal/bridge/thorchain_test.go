package bridge

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/CesarHPMP/graph-viewer/internal/crawl"
)

func TestTHORChain(t *testing.T) {
	in := func(c byte) string { return strings.Repeat(string(c), 64) }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tx := `{"tx":{"id":"X","chain":"BTC","from_address":"bc1from","memo":"=:e:0xdest:0"}`
		if r.URL.Path == "/v2/actions" {
			w.Write([]byte(`{"actions":[]}`))
			return
		}
		switch strings.TrimPrefix(r.URL.Path, "/thorchain/tx/status/") {
		case in('A'): // done: one payout tied by OUT:, one THORChain fee with no tx id
			w.Write([]byte(tx + `,"out_txs":[{"id":"OUTTX","chain":"ETH","to_address":"0xdest","coins":[{"asset":"ETH.ETH","amount":"150000000"}],"memo":"OUT:` + in('A') + `"},{"id":"0000","chain":"THOR","to_address":"thor1fee","memo":"OUT:` + in('A') + `"}],"stages":{"swap_status":{"streaming":{}}}}`))
		case in('B'): // refunded
			w.Write([]byte(tx + `,"out_txs":[{"id":"BACK","chain":"BTC","to_address":"bc1from","memo":"REFUND:` + in('B') + `"}]}`))
		case in('C'): // observed, nothing paid yet
			w.Write([]byte(tx + `,"planned_out_txs":[{"refund":false}]}`))
		case in('E'):
			w.WriteHeader(503)
		default: // THORNode answers 200 with only stages for a hash it never saw
			w.Write([]byte(`{"stages":{"inbound_observed":{"completed":false}}}`))
		}
	}))
	defer srv.Close()
	THORNodeAPI, MidgardAPI, crawl.RetryScale = srv.URL, srv.URL, 0
	defer func() { crawl.RetryScale = 1 }()
	ctx, hc := context.Background(), srv.Client()
	a, _ := thorchain(ctx, hc, strings.ToLower(in('A')))
	if len(a) != 2 || a[0].DstTx != "OUTTX" || a[0].DstChain != "ethereum" || a[0].Amount != "1.5" || a[0].App != "streaming swap" || Grade(a[0]) != "confirmada" || a[1].DstTx != "" {
		t.Errorf("done: %+v", a)
	}
	if b, _ := thorchain(ctx, hc, in('B')); len(b) != 1 || b[0].Status != "refund" || Grade(b[0]) != "confirmada (reembolso à origem)" {
		t.Errorf("refund: %+v", b)
	}
	if c, _ := thorchain(ctx, hc, in('C')); len(c) != 1 || c[0].To != "0xdest" || c[0].DstChain != "ethereum" || Grade(c[0]) != "indício" {
		t.Errorf("pending: %+v", c)
	}
	if d, err := thorchain(ctx, hc, in('D')); d != nil || err != nil {
		t.Errorf("unknown: %+v %v", d, err)
	}
	if _, err := thorchain(ctx, hc, in('E')); err == nil {
		t.Error("a THORNode failure read as no swap")
	}
}

// thorServer stands in for THORNode, which knows the deposits given, and for
// Midgard, which gives the actions of each transaction.
func thorServer(t *testing.T, deposits, actions map[string]string) *http.Client {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/actions" {
			a, ok := actions[r.URL.Query().Get("txid")]
			if !ok {
				w.WriteHeader(503)
			}
			w.Write([]byte(`{"actions":[` + a + `]}`))
			return
		}
		d, ok := deposits[strings.TrimPrefix(r.URL.Path, "/thorchain/tx/status/")]
		if !ok {
			d = `{"stages":{}}`
		}
		w.Write([]byte(d))
	}))
	t.Cleanup(srv.Close)
	THORNodeAPI, MidgardAPI, crawl.RetryScale = srv.URL, srv.URL, 0
	t.Cleanup(func() { crawl.RetryScale = 1 })
	return srv.Client()
}

func TestTHORChainFromThePayout(t *testing.T) {
	deposit, payout, lost := strings.Repeat("A", 64), strings.Repeat("B", 64), strings.Repeat("C", 64)
	old, liquidity := strings.Repeat("1", 64), strings.Repeat("2", 64)
	solana := "22Amnhea7pScRJ9qpfSRxX54155Hozcht5vZXrxVLGgRPW7rHh6vv2pyR1t1CyrvEDyZHWSh6J6hyzHCPnE5HmSM"
	in := `{"in":[{"txID":"` + deposit + `"}]}`
	hc := thorServer(t, map[string]string{deposit: `{"tx":{"chain":"TRON","from_address":"Tfrom","memo":"=:b:bc1to::t1:80"},"out_txs":[
		{"id":"000","chain":"THOR","to_address":"thor1fee","memo":"OUT:` + deposit + `"},
		{"id":"` + payout + `","chain":"BTC","to_address":"bc1to","memo":"OUT:` + deposit + `"},
		{"id":"` + solana + `","chain":"SOL","to_address":"solto","memo":"OUT:` + deposit + `"}]}`},
		map[string]string{payout: in, solana: in, lost: in, strings.Repeat("D", 64): "",
			old: `{"type":"swap","in":[{"txID":"` + old + `"}]}`, liquidity: `{"type":"addLiquidity","in":[{"txID":"` + liquidity + `"}]}`})
	look := func(tx string) Result {
		return Lookup(context.Background(), hc.Transport, []Query{{tx, "bitcoin"}}, nil)[0]
	}
	for tx, to := range map[string]string{strings.ToLower(payout): "bc1to", solana: "solto"} {
		if r := look(tx); len(r.Hops) != 1 || r.Hops[0].Direction != "in" || r.Hops[0].SrcTx != deposit || r.Hops[0].From != "Tfrom" || r.Hops[0].To != to || Grade(r.Hops[0]) != "confirmada" {
			t.Errorf("payout %s: %+v", tx, r)
		}
	}
	for _, tx := range []string{strings.Repeat("D", 64), liquidity} {
		if r := look(tx); len(r.Hops) != 0 || len(r.Errors) != 0 {
			t.Errorf("not a swap: %+v", r)
		}
	}
	for _, tx := range []string{lost, old, strings.Repeat("E", 64)} { // THORNode lacks the payout, or the deposit; Midgard is down
		if r := look(tx); len(r.Hops) != 0 || len(r.Errors) != 1 {
			t.Errorf("read as no swap: %+v", r)
		}
	}
}

func TestTHORChainMemos(t *testing.T) {
	tx := strings.Repeat("A", 64)
	for memo, want := range map[string][3]string{
		"=:e:0xdest:0":                    {"ethereum", "0xdest", ""},
		"=:tr:TDest/TRefund:1/3/0:t1:15":  {"tron", "TDest", "TRefund"},
		"=:o:SoDest":                      {"solana", "SoDest", ""},
		"=:m:4Dest":                       {"monero", "4Dest", ""},
		"=:z:t1Dest":                      {"zcash", "t1Dest", ""},
		"=<:ETH.USDT-0XDAC:0xdest/bc1r:9": {"ethereum", "0xdest", "bc1r"},
		"SWAP:BTC.BTC:bc1dest":            {"bitcoin", "bc1dest", ""},
		"=:BTC~BTC:thor1dest":             {"thorchain", "thor1dest", ""}, // held on THORChain, not sent to Bitcoin
		"=:ETH-USDT-0XDAC:thor1dest":      {"thorchain", "thor1dest", ""},
		"=:BTC/BTC:thor1dest":             {"thorchain", "thor1dest", ""},
		"=:RUNE:thor1dest":                {"thorchain", "thor1dest", ""},
		"+:BTC.BTC:thor1member":           {"", "", ""}, // adds liquidity, swaps nothing
	} {
		hc := thorServer(t, map[string]string{tx: `{"tx":{"chain":"BTC","memo":"` + memo + `"}}`}, nil)
		h, err := thorchain(context.Background(), hc, tx)
		if err != nil || len(h) != 1 || [3]string{h[0].DstChain, h[0].To, h[0].Refund} != want {
			t.Errorf("%s: %+v %v", memo, h, err)
		}
	}
}

// The cut of whoever arranged the swap is not the customer's destination, and
// does not mean that the customer was paid.
func TestTHORChainAffiliateFee(t *testing.T) {
	tx := strings.Repeat("A", 64)
	out := func(to string) string {
		return `{"id":"000","chain":"THOR","to_address":"` + to + `","memo":"OUT:` + tx + `"}`
	}
	for _, c := range []struct{ memo, outs, bridges, to string }{
		{"=:tr:TDest::t1:80", out("thor1fee"), "THORChain affiliate fee,THORChain", "TDest"},
		{"=:r:thor1dest::t1:80", out("thor1fee") + "," + out("thor1dest"), "THORChain affiliate fee,THORChain", "thor1dest"},
		{"=:BTC~BTC:thor1dest", out("thor1dest"), "THORChain", "thor1dest"},
	} {
		hc := thorServer(t, map[string]string{tx: `{"tx":{"chain":"BTC","memo":"` + c.memo + `"},"out_txs":[` + c.outs + `]}`}, nil)
		hops, err := thorchain(context.Background(), hc, tx)
		var names []string
		for _, h := range hops {
			names = append(names, h.Bridge)
		}
		if err != nil || strings.Join(names, ",") != c.bridges || hops[len(hops)-1].To != c.to {
			t.Errorf("%s: %+v %v", c.memo, hops, err)
		}
	}
}
