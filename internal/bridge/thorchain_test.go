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
	THORNodeAPI, crawl.RetryScale = srv.URL, 0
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
