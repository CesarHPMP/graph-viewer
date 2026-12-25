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
			w.Write([]byte(`{"data":[{"pathway":{"srcEid":30102,"dstEid":30110,"sender":{"name":"Stargate","chain":"bsc"},"receiver":{"chain":"arbitrum"}},"source":{"tx":{"txHash":"` + txL + `","from":"0xaaa","blockTimestamp":1797577375}},"destination":{"status":"SUCCEEDED","tx":{"txHash":"0xdst"}},"status":{"name":"DELIVERED"},"guid":"0xg1"}]}`))
		case r.URL.Path == "/wh/operations" && q.Get("txHash") == txW:
			w.Write([]byte(`{"operations":[{"id":"2/000abc/42","content":{"standarizedProperties":{"appIds":["PORTAL_TOKEN_BRIDGE"],"fromChain":2,"fromAddress":"0xbbb","toChain":1,"toAddress":"SoLRecipient","tokenAddress":"0xtok","amount":"150000000","normalizedDecimals":8}},"sourceChain":{"chainId":2,"timestamp":"2026-12-18T06:43:11Z","transaction":{"txHash":"` + txW + `"}},"targetChain":{"chainId":1,"status":"completed","transaction":{"txHash":"SolTx"}}}]}`))
		case r.URL.Path == "/wh/operations":
			w.Write([]byte(`{"operations":[]}`))
		case r.URL.Path == "/across/deposit" && q.Get("depositTxnRef") == txA:
			w.Write([]byte(`{"deposit":{"originChainId":"1","destinationChainId":"42161","depositor":"0xccc","recipient":"0xddd","inputToken":"0xA0b86991c6218b36c1d19D4a2e9Eb0cE3606eB48","outputToken":"0xaf88d065e77c8cC2239327C5EDb3A432268e5831","outputAmount":"523053883","depositTxHash":"` + txA + `","status":"filled","fillTx":"0xfill","depositId":"77"}}`))
		case r.URL.Path == "/circle/messages/0" && q.Get("transactionHash") == txA:
			w.Write([]byte(`{"messages":[{"status":"complete","eventNonce":"9","destinationMintTxHash":"SolMintTx","decodedMessage":{"destinationDomain":"5","decodedMessageBody":{"mintRecipient":"SolMint","amount":"2500000","messageSender":"0xeee"}}}]}`))
		case r.URL.Path == "/deb/Transaction/"+txW+"/orderIds":
			w.Write([]byte(`{"orderIds":[{"stringValue":"0xord"}]}`))
		case r.URL.Path == "/deb/Orders/0xord":
			w.Write([]byte(`{"makerSrc":{"stringValue":"0xfff"},"receiverDst":{"stringValue":"TRecv"},"takeOfferWithMetadata":{"chainId":{"stringValue":"100000026"},"finalAmount":{"stringValue":"7000000"},"symbol":"USDT","decimals":6},"giveOfferWithMetadata":{"chainId":{"stringValue":"42161"}},"state":"Fulfilled","createdSrcEventMetadata":{"transactionHash":{"stringValue":"` + txW + `"}},"fulfilledDstEventMetadata":{"transactionHash":{"stringValue":"trontx"}}}`))
		case r.URL.Path == "/midgard/v2/actions": // it knows none of these
			w.Write([]byte(`{"actions":[]}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	Pause = 0
	LayerZeroAPI, WormholeAPI, AcrossAPI, CircleAPI, DeBridgeAPI, THORNodeAPI, MidgardAPI = srv.URL+"/lz", srv.URL+"/wh", srv.URL+"/across", srv.URL+"/circle", srv.URL+"/deb", srv.URL+"/thor", srv.URL+"/midgard"
	dir := filepath.Join(t.TempDir(), "run")
	var log strings.Builder
	rs, head, err := Run(context.Background(), []Query{{Tx: txA}, {Tx: txW}, {Tx: txL}, {Tx: "not-a-hash"}}, dir, audit.StampOptions{}, "test", &log)
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 3 || head == "" {
		t.Fatalf("results %d head %q", len(rs), head)
	}
	a, w, l := rs[0].Hops, rs[1].Hops, rs[2].Hops
	if len(a) != 2 || a[1].Bridge != "Circle CCTP" || a[1].DstChain != "solana" || a[1].To != "SolMint" || a[1].Amount != "2.5" || a[1].DstTx != "SolMintTx" {
		t.Errorf("cctp %+v", a)
	}
	if len(w) != 2 || w[1].Bridge != "deBridge" || w[1].SrcChain != "arbitrum" || w[1].DstChain != "tron" || w[1].To != "TRecv" || w[1].Amount != "7" || w[1].DstTx != "trontx" {
		t.Errorf("debridge %+v", w)
	}
	if a[0].Bridge != "Across" || a[0].DstChain != "arbitrum" || a[0].To != "0xddd" || a[0].Amount != "523.053883" || a[0].Token != "USDC" || a[0].DstTx != "0xfill" {
		t.Errorf("across %+v", a)
	}
	if w[0].DstChain != "solana" || w[0].To != "SoLRecipient" || w[0].Amount != "1.5" || w[0].DstTx != "SolTx" || w[0].Direction != "out" {
		t.Errorf("wormhole %+v", w)
	}
	if len(l) != 1 || l[0].App != "Stargate" || l[0].DstChain != "arbitrum" || l[0].DstTx != "0xdst" {
		t.Errorf("layerzero %+v", l)
	}
	for _, h := range []Hop{a[0], a[1], w[0], w[1], l[0]} {
		if Grade(h) != "confirmada" || h.MatchedBy == "" {
			t.Errorf("%s: %q by %q", h.Bridge, Grade(h), h.MatchedBy)
		}
	}
	if a[1].MatchedBy != "CCTP nonce 9, source domain 0" || w[0].MatchedBy != "Wormhole VAA (emitter chain/emitter/sequence) 2/000abc/42" {
		t.Errorf("matched by: %q, %q", a[1].MatchedBy, w[0].MatchedBy)
	}
	if g := Grade(Hop{MatchedBy: "deBridge orderId 1", DstTx: "0xd", Status: "OrderCancelled"}); g != "não confirmada: status OrderCancelled" {
		t.Errorf("a cancelled order with a destination tx graded %q", g)
	}
	if g := Grade(Hop{MatchedBy: "deBridge orderId 1"}); g != "não resolvida" {
		t.Errorf("an unfilled order graded %q", g)
	}
	if rep, _ := audit.Verify(dir); !rep.OK() || rep.Responses != 38 {
		t.Errorf("audit %+v", rep)
	}
	if _, err := os.Stat(filepath.Join(dir, "bridge.json")); err != nil {
		t.Error(err)
	}
	// With the network known, Circle is asked once per transaction, not up to 9 times.
	// Circle is asked about the transaction's chain only; a known non-CCTP
	// chain skips it, and an unknown name tries all 9 chains.
	calls := func(network string) int {
		d := filepath.Join(t.TempDir(), "n")
		if _, _, err := Run(context.Background(), []Query{{Tx: txW, Network: network}}, d, audit.StampOptions{}, "test", &log); err != nil {
			t.Fatal(err)
		}
		rep, _ := audit.Verify(d)
		return rep.Responses
	}
	if eth, bsc, odd := calls("ethereum"), calls("bsc"), calls("nonsense"); bsc != eth-1 || odd != eth+8 {
		t.Errorf("calls: ethereum %d, bsc %d, unknown %d", eth, bsc, odd)
	}
}

// The amount received is in the units of the token received: USDT has 6
// decimals on Ethereum and 18 on BNB Smart Chain. An unknown token's isn't scaled.
func TestAcrossReceivedToken(t *testing.T) {
	var received string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"deposit":{"originChainId":1,"destinationChainId":56,"inputToken":"0xdac17f958d2ee523a2206206994597c13d831ec7","inputAmount":"1000000000",` + received + `,"depositTxHash":"0x1"}}`))
	}))
	defer srv.Close()
	old := AcrossAPI
	AcrossAPI = srv.URL
	defer func() { AcrossAPI = old }()
	for answer, want := range map[string][2]string{
		`"outputToken":"0x55d398326f99059fF775485246999027B3197955","outputAmount":"999000000000000000000"`: {"999", "USDT"},
		`"outputToken":"0xUnknown","outputAmount":"999000"`:                                                 {"999000 (base units)", "0xUnknown"},
	} {
		received = answer
		hops, err := across(context.Background(), srv.Client(), "0x1")
		if err != nil || len(hops) != 1 || [2]string{hops[0].Amount, hops[0].Token} != want {
			t.Errorf("%+v (%v), want %v", hops, err, want)
		}
	}
}

// Tron hashes are 64 hex digits without 0x; explorers may answer with 0x.
func TestTronHashes(t *testing.T) {
	const tron = "db127edfe1e19cb477e3cd41e142c4ec922bd865914e2c1444e8cba6814c8609"
	if !TxPattern.MatchString(tron) || !TxPattern.MatchString("0x"+tron) || TxPattern.MatchString(tron[1:]) {
		t.Error("TxPattern should take a Tron hash with or without 0x, and only 64 digits")
	}
	if !sameTx("0x"+strings.ToUpper(tron), tron) || sameTx(tron, txA) {
		t.Error("sameTx should ignore case and 0x only")
	}
	if !knownChain("tron") || knownChain("nonsense") {
		t.Error("knownChain")
	}
}
