// Package bridge follows funds across chains: given a source transaction, it
// asks the public explorers of LayerZero (Stargate and other apps), Wormhole
// (Portal, NTT), Across, Circle CCTP and deBridge where the transfer arrived: the destination chain,
// transaction and, where the explorer gives it, the recipient.
package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/CesarHPMP/graph-viewer/internal/crawl"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Explorer API addresses; tests point them at a local server.
var (
	LayerZeroAPI = "https://scan.layerzero-api.com/v1"
	WormholeAPI  = "https://api.wormholescan.io/api/v1"
	AcrossAPI    = "https://app.across.to/api"
	CircleAPI    = "https://iris-api.circle.com/v2"
	DeBridgeAPI  = "https://stats-api.dln.trade/api"
)

// Hop is one transfer from a source transaction to another chain.
type Hop struct {
	Bridge   string `json:"bridge"`
	App      string `json:"app,omitempty"` // e.g. Stargate, Portal, NTT
	SrcChain string `json:"src_chain"`
	SrcTx    string `json:"src_tx"`
	From     string `json:"from,omitempty"`
	DstChain string `json:"dst_chain"`
	DstTx    string `json:"dst_tx,omitempty"`
	To       string `json:"to,omitempty"`
	Refund   string `json:"refund_to,omitempty"` // where the sender asked a refund to go
	Amount   string `json:"amount,omitempty"`    // in token units when known
	Token    string `json:"token,omitempty"`
	Status   string `json:"status,omitempty"`
	Time     string `json:"time,omitempty"`
	Link     string `json:"link,omitempty"` // explorer page
	// MatchedBy is the identifier the explorer used to tie the two sides
	// together; Grade derives the link's evidence grade from it.
	MatchedBy string `json:"matched_by,omitempty"`
	// Direction is "out" when the looked-up transaction sent the funds,
	// "in" when it received them from another chain.
	Direction string `json:"direction"`
}

// Result is what one transaction gave.
type Result struct {
	Tx     string   `json:"tx"`
	Hops   []Hop    `json:"hops"`
	Errors []string `json:"errors,omitempty"`
}

// Query is a transaction to look up and, when known, the chain it is on
// (so Circle CCTP is asked about that chain only).
type Query struct {
	Tx      string `json:"tx"`
	Network string `json:"network"`
}

// Lookup asks every explorer about each transaction. pause runs between
// calls (rate limits).
func Lookup(ctx context.Context, rt http.RoundTripper, qs []Query, pause func()) []Result {
	hc := &http.Client{Timeout: 30 * time.Second, Transport: rt}
	var out []Result
	for _, q := range qs {
		tx := strings.TrimSpace(q.Tx)
		if tx == "" {
			continue
		}
		cctpOn := func(ctx context.Context, hc *http.Client, tx string) ([]Hop, error) {
			return cctp(ctx, hc, tx, q.Network, pause)
		}
		r := Result{Tx: tx}
		followers := []func(context.Context, *http.Client, string) ([]Hop, error){layerZero, wormhole, across, cctpOn, deBridge, thorchain}
		if strings.EqualFold(q.Network, "bitcoin") {
			followers = followers[5:] // only THORChain swaps leave Bitcoin here
		}
		for _, f := range followers {
			if ctx.Err() != nil {
				break
			}
			hs, err := f(ctx, hc, tx)
			if err != nil {
				r.Errors = append(r.Errors, err.Error())
			}
			for _, h := range hs {
				h.Direction = "out"
				if !sameTx(h.SrcTx, tx) && sameTx(h.DstTx, tx) {
					h.Direction = "in"
				}
				r.Hops = append(r.Hops, h)
			}
			if pause != nil {
				pause()
			}
		}
		out = append(out, r)
	}
	return out
}

// Grade: confirmada when a shared identifier ties the source to a
// destination transaction, indício when the source only states where the
// money should go (a THORChain memo with no outbound yet), else não resolvida.
// Amounts and times alone never confirm a link.
func Grade(h Hop) string {
	switch {
	case h.MatchedBy != "" && h.DstTx != "" && h.Status == "refund":
		return "confirmada (reembolso à origem)"
	case h.MatchedBy != "" && h.DstTx != "" && finished.MatchString(h.Status):
		return "confirmada"
	case h.MatchedBy != "" && h.DstTx != "":
		return "não confirmada: status " + firstOf(h.Status, "desconhecido")
	case strings.HasPrefix(h.MatchedBy, "THORChain memo"):
		return "indício"
	}
	return "não resolvida"
}

// finished are the explorers' words for a delivered transfer.
var finished = regexp.MustCompile(`(?i)^(delivered|succeeded|completed?|filled|fulfilled|sentunlock|claimedunlock|done)$`)

// sameTx compares hashes ignoring case and a 0x prefix (Tron hashes come both ways).
func sameTx(a, b string) bool {
	trim := func(s string) string { return strings.TrimPrefix(strings.ToLower(s), "0x") }
	return trim(a) == trim(b)
}

// get fetches u (see crawl.Fetch for retries) and decodes it into v. 404
// and 400 mean a transfer this explorer doesn't know.
func get(ctx context.Context, hc *http.Client, u string, v any) (int, error) {
	b, status, err := crawl.Fetch(ctx, hc, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
		if err == nil {
			req.Header.Set("Accept", "application/json")
		}
		return req, err
	}, nil, nil, crawl.Log{Out: io.Discard, Err: io.Discard})
	switch {
	case err != nil:
		return 0, err
	case status == 404 || status == 400:
		return status, nil
	case status != 200:
		return status, fmt.Errorf("HTTP %d", status)
	}
	return 200, json.Unmarshal(b, v)
}

// ---------- LayerZero ----------

var lzChains = map[int]string{30101: "ethereum", 30102: "bsc", 30106: "avalanche", 30109: "polygon", 30110: "arbitrum", 30111: "optimism", 30184: "base", 30183: "linea", 30165: "zksync", 30181: "mantle", 30214: "scroll", 30420: "tron", 30168: "solana", 30332: "sonic", 30362: "berachain", 30367: "hyperliquid"}

func layerZero(ctx context.Context, hc *http.Client, tx string) ([]Hop, error) {
	var d struct {
		Data []struct {
			Pathway struct {
				SrcEid   int                                   `json:"srcEid"`
				DstEid   int                                   `json:"dstEid"`
				Sender   struct{ Address, Name, Chain string } `json:"sender"`
				Receiver struct{ Address, Name, Chain string } `json:"receiver"`
			} `json:"pathway"`
			Source struct {
				Status string `json:"status"`
				Tx     struct {
					TxHash         string `json:"txHash"`
					From           string `json:"from"`
					BlockTimestamp int64  `json:"blockTimestamp"`
				} `json:"tx"`
			} `json:"source"`
			Destination struct {
				Status string `json:"status"`
				Tx     struct {
					TxHash string `json:"txHash"`
				} `json:"tx"`
			} `json:"destination"`
			GUID   string `json:"guid"`
			Status struct {
				Name string `json:"name"`
			} `json:"status"`
		} `json:"data"`
	}
	if code, err := get(ctx, hc, LayerZeroAPI+"/messages/tx/"+url.PathEscape(tx), &d); err != nil || code != 200 {
		if err != nil {
			return nil, fmt.Errorf("layerzero: %v", err)
		}
		return nil, nil
	}
	var out []Hop
	for _, m := range d.Data {
		p := m.Pathway
		h := Hop{Bridge: "LayerZero", App: firstOf(p.Sender.Name, p.Receiver.Name), SrcTx: m.Source.Tx.TxHash, From: m.Source.Tx.From,
			SrcChain: firstOf(p.Sender.Chain, lzChains[p.SrcEid], strconv.Itoa(p.SrcEid)), DstChain: firstOf(p.Receiver.Chain, lzChains[p.DstEid], strconv.Itoa(p.DstEid)),
			DstTx: m.Destination.Tx.TxHash, Status: firstOf(m.Status.Name, m.Destination.Status), Link: "https://layerzeroscan.com/tx/" + m.Source.Tx.TxHash}
		if m.GUID != "" {
			h.MatchedBy = "LayerZero GUID " + m.GUID
		}
		if m.Source.Tx.BlockTimestamp > 0 {
			h.Time = time.Unix(m.Source.Tx.BlockTimestamp, 0).UTC().Format(time.RFC3339)
		}
		out = append(out, h)
	}
	return out, nil
}

// ---------- Wormhole ----------

var whChains = map[int]string{1: "solana", 2: "ethereum", 4: "bsc", 5: "polygon", 6: "avalanche", 10: "fantom", 13: "klaytn", 14: "celo", 15: "near", 16: "moonbeam", 21: "sui", 22: "aptos", 23: "arbitrum", 24: "optimism", 30: "base", 34: "scroll", 35: "mantle", 38: "linea", 40: "sei", 44: "unichain", 47: "hyperevm"}

func wormhole(ctx context.Context, hc *http.Client, tx string) ([]Hop, error) {
	var d struct {
		Operations []struct {
			ID      string `json:"id"`
			Content struct {
				SP struct {
					AppIDs      []string `json:"appIds"`
					FromChain   int      `json:"fromChain"`
					FromAddress string   `json:"fromAddress"`
					ToChain     int      `json:"toChain"`
					ToAddress   string   `json:"toAddress"`
					TokenAddr   string   `json:"tokenAddress"`
					Amount      string   `json:"amount"`
					Decimals    int      `json:"normalizedDecimals"`
				} `json:"standarizedProperties"`
			} `json:"content"`
			Source struct {
				ChainID   int    `json:"chainId"`
				Timestamp string `json:"timestamp"`
				From      string `json:"from"`
				Tx        struct {
					TxHash string `json:"txHash"`
				} `json:"transaction"`
			} `json:"sourceChain"`
			Target *struct {
				ChainID int    `json:"chainId"`
				Status  string `json:"status"`
				Tx      struct {
					TxHash string `json:"txHash"`
				} `json:"transaction"`
			} `json:"targetChain"`
		} `json:"operations"`
	}
	if code, err := get(ctx, hc, WormholeAPI+"/operations?txHash="+url.QueryEscape(tx), &d); err != nil || code != 200 {
		if err != nil {
			return nil, fmt.Errorf("wormhole: %v", err)
		}
		return nil, nil
	}
	var out []Hop
	for _, o := range d.Operations {
		sp := o.Content.SP
		to := sp.ToChain
		h := Hop{Bridge: "Wormhole", App: strings.Join(sp.AppIDs, ", "), SrcTx: o.Source.Tx.TxHash, From: firstOf(sp.FromAddress, o.Source.From),
			SrcChain: chainName(whChains, firstInt(o.Source.ChainID, sp.FromChain)), To: sp.ToAddress, Token: sp.TokenAddr, Time: o.Source.Timestamp,
			Link: "https://wormholescan.io/#/tx/" + o.Source.Tx.TxHash, Status: "pending"}
		if o.ID != "" {
			h.MatchedBy = "Wormhole VAA (emitter chain/emitter/sequence) " + o.ID
		}
		if sp.Amount != "" && sp.Decimals > 0 {
			h.Amount = scale(sp.Amount, sp.Decimals)
		}
		if o.Target != nil {
			to = firstInt(o.Target.ChainID, to)
			h.DstTx, h.Status = o.Target.Tx.TxHash, o.Target.Status
		}
		h.DstChain = chainName(whChains, to)
		out = append(out, h)
	}
	return out, nil
}

// ---------- Across ----------

// knownChain reports whether any explorer table names this chain.
func knownChain(name string) bool {
	for _, m := range []map[int]string{cctpDomains, evmChains, lzChains, whChains} {
		for _, n := range m {
			if strings.EqualFold(n, name) {
				return true
			}
		}
	}
	return false
}

var evmChains = map[int]string{1: "ethereum", 10: "optimism", 56: "bsc", 130: "unichain", 137: "polygon", 324: "zksync", 480: "worldchain", 534352: "scroll", 999: "hyperevm", 8453: "base", 34443: "mode", 42161: "arbitrum", 59144: "linea", 81457: "blast", 7777777: "zora", 34268394551451: "solana", 7565164: "solana", 100000026: "tron"}

func across(ctx context.Context, hc *http.Client, tx string) ([]Hop, error) {
	var d struct {
		Deposit struct {
			OriginChainID      json.Number `json:"originChainId"`
			DestinationChainID json.Number `json:"destinationChainId"`
			Depositor          string      `json:"depositor"`
			Recipient          string      `json:"recipient"`
			OutputToken        string      `json:"outputToken"`
			OutputAmount       string      `json:"outputAmount"`
			DepositTxHash      string      `json:"depositTxHash"`
			DepositTime        string      `json:"depositBlockTimestamp"`
			Status             string      `json:"status"`
			FillTx             string      `json:"fillTx"`
			DepositID          json.Number `json:"depositId"`
		} `json:"deposit"`
	}
	if code, err := get(ctx, hc, AcrossAPI+"/deposit?depositTxnRef="+url.QueryEscape(tx), &d); err != nil || code != 200 {
		if err != nil {
			return nil, fmt.Errorf("across: %v", err)
		}
		return nil, nil
	}
	dp := d.Deposit
	if dp.DepositTxHash == "" {
		return nil, nil
	}
	oc, _ := dp.OriginChainID.Int64()
	dc, _ := dp.DestinationChainID.Int64()
	h := Hop{Bridge: "Across", SrcChain: chainName(evmChains, int(oc)), SrcTx: dp.DepositTxHash, From: dp.Depositor,
		DstChain: chainName(evmChains, int(dc)), DstTx: dp.FillTx, To: dp.Recipient, Token: dp.OutputToken, Status: dp.Status, Time: dp.DepositTime,
		Link: "https://app.across.to/transactions"}
	if dp.DepositID != "" {
		h.MatchedBy = fmt.Sprintf("Across depositId %s (origin chain %d)", dp.DepositID, oc)
	}
	if tok, ok := knownTokens[strings.ToLower(dp.OutputToken)]; ok { // the sent token can have other decimals
		h.Amount, h.Token = scale(dp.OutputAmount, tok.dec), tok.sym
	} else {
		h.Amount = dp.OutputAmount + " (base units)"
	}
	return []Hop{h}, nil
}

// ---------- Circle CCTP ----------

// Circle's domain numbers; the source domain must be known, so without a
// network each is tried in turn.
var cctpDomains = map[int]string{0: "ethereum", 1: "avalanche", 2: "optimism", 3: "arbitrum", 5: "solana", 6: "base", 7: "polygon", 10: "unichain", 11: "linea", 14: "worldchain"}

func cctp(ctx context.Context, hc *http.Client, tx, network string, pause func()) ([]Hop, error) {
	if !knownChain(network) {
		network = "" // a name we don't know: try each chain
	}
	asked := 0
	for _, dom := range []int{0, 3, 6, 2, 7, 1, 10, 11, 14, 5} { // busiest first
		chain := cctpDomains[dom]
		if (dom == 5) == strings.HasPrefix(tx, "0x") { // only Solana (domain 5) has non-0x hashes
			continue
		}
		if network != "" && !strings.EqualFold(network, chain) {
			continue
		}
		if asked++; asked > 1 && pause != nil {
			pause()
		}
		var d struct {
			Messages []struct {
				Status string `json:"status"`
				Nonce  string `json:"eventNonce"`
				DstTx  string `json:"destinationMintTxHash"`
				Msg    struct {
					Dst  json.Number `json:"destinationDomain"`
					Body struct {
						MintRecipient string `json:"mintRecipient"`
						Amount        string `json:"amount"`
						Sender        string `json:"messageSender"`
					} `json:"decodedMessageBody"`
				} `json:"decodedMessage"`
			} `json:"messages"`
		}
		if _, err := get(ctx, hc, fmt.Sprintf("%s/messages/%d?transactionHash=%s", CircleAPI, dom, url.QueryEscape(tx)), &d); err != nil {
			return nil, fmt.Errorf("cctp: %v", err)
		}
		var out []Hop
		for _, m := range d.Messages {
			dst, _ := m.Msg.Dst.Int64()
			h := Hop{Bridge: "Circle CCTP", SrcChain: chain, SrcTx: tx, From: m.Msg.Body.Sender, DstChain: chainName(cctpDomains, int(dst)), DstTx: m.DstTx,
				To: m.Msg.Body.MintRecipient, Amount: scale(m.Msg.Body.Amount, 6), Token: "USDC", Status: m.Status}
			if m.Nonce != "" {
				h.MatchedBy = fmt.Sprintf("CCTP nonce %s, source domain %d", m.Nonce, dom)
			}
			out = append(out, h)
		}
		if len(out) > 0 {
			return out, nil
		}
	}
	return nil, nil
}

// ---------- deBridge ----------

type sv struct {
	S string `json:"stringValue"`
}

func deBridge(ctx context.Context, hc *http.Client, tx string) ([]Hop, error) {
	var ids struct {
		OrderIDs []sv `json:"orderIds"`
	}
	if _, err := get(ctx, hc, DeBridgeAPI+"/Transaction/"+url.PathEscape(tx)+"/orderIds", &ids); err != nil {
		return nil, fmt.Errorf("debridge: %v", err)
	}
	var out []Hop
	for _, id := range ids.OrderIDs {
		type offer struct {
			Chain  sv     `json:"chainId"`
			Amount sv     `json:"finalAmount"`
			Symbol string `json:"symbol"`
			Dec    int    `json:"decimals"`
		}
		type event struct {
			Tx   sv    `json:"transactionHash"`
			Time int64 `json:"blockTimeStamp"`
		}
		var o struct {
			Maker    sv     `json:"makerSrc"`
			Receiver sv     `json:"receiverDst"`
			Give     offer  `json:"giveOfferWithMetadata"`
			Take     offer  `json:"takeOfferWithMetadata"`
			State    string `json:"state"`
			Created  event  `json:"createdSrcEventMetadata"`
			Filled   *event `json:"fulfilledDstEventMetadata"`
		}
		if _, err := get(ctx, hc, DeBridgeAPI+"/Orders/"+url.PathEscape(id.S), &o); err != nil {
			return out, fmt.Errorf("debridge: %v", err)
		}
		src, _ := strconv.Atoi(o.Give.Chain.S)
		dst, _ := strconv.Atoi(o.Take.Chain.S)
		h := Hop{Bridge: "deBridge", SrcChain: chainName(evmChains, src), SrcTx: firstOf(o.Created.Tx.S, tx), From: o.Maker.S, DstChain: chainName(evmChains, dst),
			To: o.Receiver.S, Amount: scale(o.Take.Amount.S, o.Take.Dec), Token: o.Take.Symbol, Status: o.State, Link: "https://app.debridge.finance/order?orderId=" + id.S,
			MatchedBy: "deBridge orderId " + id.S}
		if o.Filled != nil {
			h.DstTx = o.Filled.Tx.S
		}
		if o.Created.Time > 0 {
			h.Time = time.Unix(o.Created.Time, 0).UTC().Format(time.RFC3339)
		}
		out = append(out, h)
	}
	return out, nil
}

type token struct {
	sym string
	dec int
}

// Common tokens on each network, to show amounts in units. The decimals are the
// contract's own: USDT and USDC have 18 on BNB Smart Chain and 6 elsewhere.
var knownTokens = map[string]token{
	"0xa0b86991c6218b36c1d19d4a2e9eb0ce3606eb48": {"USDC", 6},
	"0xdac17f958d2ee523a2206206994597c13d831ec7": {"USDT", 6},
	"0xc02aaa39b223fe8d0a0e5c4f27ead9083c756cc2": {"WETH", 18},
	"0x2260fac5e5542a773aa44fbcfedf7c193bc2c599": {"WBTC", 8},
	"0x6b175474e89094c44da98b954eedeac495271d0f": {"DAI", 18},
	"0x4200000000000000000000000000000000000006": {"WETH", 18}, // OP and Base
	"0xaf88d065e77c8cc2239327c5edb3a432268e5831": {"USDC", 6},  // Arbitrum
	"0xfd086bc7cd5c481dcc9c85ebe478a1c0b69fcbb9": {"USDT", 6},
	"0x0b2c639c533813f4aa9d7837caf62653d097ff85": {"USDC", 6}, // OP
	"0x94b008aa00579c1307b0ef2c499ad98a8ce58e58": {"USDT", 6},
	"0x833589fcd6edb6e08f4c7c32d4f71b54bda02913": {"USDC", 6}, // Base
	"0x3c499c542cef5e3811e1192ce70d8cc03d5c3359": {"USDC", 6}, // Polygon
	"0xc2132d05d31c914a87c6611c10748aeb04b58e8f": {"USDT", 6},
	"0x176211869ca2b568f2a7d4ee941e073a821ee1ff": {"USDC", 6},  // Linea
	"0x8ac76a51cc950d9822d68b83fe1ad97b32cd580d": {"USDC", 18}, // BNB Smart Chain
	"0x55d398326f99059ff775485246999027b3197955": {"USDT", 18},
}

func scale(v string, dec int) string {
	if s, ok := crawl.Scale(v, dec); ok {
		return strings.TrimSuffix(s, ".0")
	}
	return v
}

func chainName(m map[int]string, id int) string {
	if n, ok := m[id]; ok {
		return n
	}
	if id == 0 {
		return ""
	}
	return "chain " + strconv.Itoa(id)
}

func firstOf(a ...string) string {
	for _, s := range a {
		if s != "" {
			return s
		}
	}
	return ""
}

func firstInt(a ...int) int {
	for _, n := range a {
		if n != 0 {
			return n
		}
	}
	return 0
}
