package bridge

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CesarHPMP/graph-viewer/internal/audit"
)

const (
	txA = "0x3ef06d95f53bb3fc00d244baa27ddf1bcd9aeb424eb740583ecef7f750fefc5d"
	txW = "0x40ead5cb954850e361bfcab4df134fa9eebcdc3a79b308d845d144ee8785596a"
	txL = "0x5ec214af5d88506804b03b015b7601bff060bd80585aa9f048f62377d8bd7f2e"
)

func TestLookup(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case strings.HasPrefix(r.URL.Path, "/lz/messages/tx/") && strings.HasSuffix(r.URL.Path, txL):
			w.Write([]byte(`{"data":[{"pathway":{"srcEid":30102,"dstEid":30110,"sender":{"name":"Stargate","chain":"bsc"},"receiver":{"chain":"arbitrum"}},"source":{"tx":{"txHash":"` + txL + `","from":"0xaaa","blockTimestamp":1797577375}},"destination":{"status":"SUCCEEDED","tx":{"txHash":"0xdst"}},"status":{"name":"DELIVERED"}}]}`))
		case r.URL.Path == "/wh/operations" && q.Get("txHash") == txW:
			w.Write([]byte(`{"operations":[{"content":{"standarizedProperties":{"appIds":["PORTAL_TOKEN_BRIDGE"],"fromChain":2,"fromAddress":"0xbbb","toChain":1,"toAddress":"SoLRecipient","tokenAddress":"0xtok","amount":"150000000","normalizedDecimals":8}},"sourceChain":{"chainId":2,"timestamp":"2026-12-18T06:43:11Z","transaction":{"txHash":"` + txW + `"}},"targetChain":{"chainId":1,"status":"completed","transaction":{"txHash":"SolTx"}}}]}`))
		case r.URL.Path == "/wh/operations":
			w.Write([]byte(`{"operations":[]}`))
		case r.URL.Path == "/across/deposit" && q.Get("depositTxnRef") == txA:
			w.Write([]byte(`{"deposit":{"originChainId":"1","destinationChainId":"42161","depositor":"0xccc","recipient":"0xddd","inputToken":"0xA0b86991c6218b36c1d19D4a2e9Eb0cE3606eB48","outputAmount":"523053883","depositTxHash":"` + txA + `","status":"filled","fillTx":"0xfill"}}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	LayerZeroAPI, WormholeAPI, AcrossAPI = srv.URL+"/lz", srv.URL+"/wh", srv.URL+"/across"
	dir := filepath.Join(t.TempDir(), "run")
	var log strings.Builder
	rs, head, err := Run(context.Background(), []string{txA, txW, txL, "not-a-hash"}, dir, audit.StampOptions{}, "test", &log)
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 3 || head == "" {
		t.Fatalf("results %d head %q", len(rs), head)
	}
	a, w, l := rs[0].Hops, rs[1].Hops, rs[2].Hops
	if len(a) != 1 || a[0].Bridge != "Across" || a[0].DstChain != "arbitrum" || a[0].To != "0xddd" || a[0].Amount != "523.053883" || a[0].Token != "USDC" || a[0].DstTx != "0xfill" {
		t.Errorf("across %+v", a)
	}
	if len(w) != 1 || w[0].DstChain != "solana" || w[0].To != "SoLRecipient" || w[0].Amount != "1.5" || w[0].DstTx != "SolTx" || w[0].Direction != "out" {
		t.Errorf("wormhole %+v", w)
	}
	if len(l) != 1 || l[0].App != "Stargate" || l[0].DstChain != "arbitrum" || l[0].DstTx != "0xdst" {
		t.Errorf("layerzero %+v", l)
	}
	if rep, _ := audit.Verify(dir); !rep.OK() || rep.Responses != 9 {
		t.Errorf("audit %+v", rep)
	}
	if _, err := os.Stat(filepath.Join(dir, "bridge.json")); err != nil {
		t.Error(err)
	}
}
