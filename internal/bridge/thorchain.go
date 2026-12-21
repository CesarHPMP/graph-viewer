package bridge

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// THORNodeAPI is a THORNode REST endpoint: Liquify's public gateway, which
// needs no key (the community nodes once used no longer resolve).
var THORNodeAPI = "https://gateway.liquify.com/chain/thorchain_api"

// THORChain's short asset codes in memos (=:e:0x… is a swap to ETH.ETH).
var thorShort = map[string]string{"a": "AVAX", "b": "BTC", "c": "BCH", "d": "DOGE", "e": "ETH", "f": "BASE", "g": "GAIA", "l": "LTC", "r": "THOR", "s": "BSC", "x": "XRP"}

type thorTx struct {
	ID    string `json:"id"`
	Chain string `json:"chain"`
	From  string `json:"from_address"`
	To    string `json:"to_address"`
	Coins []struct{ Asset, Amount string }
	Memo  string `json:"memo"`
}

// thorchain asks THORNode what became of an inbound transaction: each
// outbound carries OUT:<inbound hash> (or REFUND:<inbound hash>) as its memo,
// which ties the two sides; before any outbound, the inbound's memo only
// states where the swap should pay.
func thorchain(ctx context.Context, hc *http.Client, tx string) ([]Hop, error) {
	var d struct {
		Tx      *thorTx  `json:"tx"`
		Out     []thorTx `json:"out_txs"`
		Planned []struct {
			Refund bool `json:"refund"`
		} `json:"planned_out_txs"`
		Stages struct {
			Swap struct {
				Streaming *struct{} `json:"streaming"`
			} `json:"swap_status"`
		} `json:"stages"`
	}
	in := strings.ToUpper(strings.TrimPrefix(strings.ToLower(tx), "0x"))
	code, err := get(ctx, hc, THORNodeAPI+"/thorchain/tx/status/"+url.PathEscape(in), &d)
	switch {
	case err != nil:
		return nil, fmt.Errorf("thorchain: %v", err)
	case code != 200 && code != 404: // a failed lookup is not "no swap"
		return nil, fmt.Errorf("thorchain: THORNode answered HTTP %d", code)
	case d.Tx == nil:
		return nil, nil // THORNode never saw this transaction
	}
	base := Hop{Bridge: "THORChain", SrcChain: thorChain(d.Tx.Chain), SrcTx: tx, From: d.Tx.From, Status: "pending",
		Link: "https://thorchain.net/tx/" + in}
	if d.Stages.Swap.Streaming != nil {
		base.App = "streaming swap"
	}
	var out []Hop
	for _, o := range d.Out {
		h := base
		h.DstChain, h.To, h.Status = thorChain(o.Chain), o.To, "done"
		if strings.Trim(o.ID, "0") != "" { // THORChain's own payouts have no transaction id
			h.DstTx = o.ID
		}
		if len(o.Coins) > 0 {
			h.Amount, h.Token = scale(o.Coins[0].Amount, 8), o.Coins[0].Asset // THORChain counts every asset in 1e-8
		}
		if kind, ref, _ := strings.Cut(o.Memo, ":"); strings.EqualFold(ref, in) && (kind == "OUT" || kind == "REFUND") {
			h.MatchedBy = "THORChain " + o.Memo + " memo"
			if kind == "REFUND" {
				h.Status = "refund"
			}
		}
		out = append(out, h)
	}
	if len(out) > 0 {
		return out, nil
	}
	h := base
	h.MatchedBy = "THORChain memo " + d.Tx.Memo
	if f := strings.Split(d.Tx.Memo, ":"); len(f) > 2 && (f[0] == "=" || strings.EqualFold(f[0], "swap") || f[0] == "s") {
		chain, _, _ := strings.Cut(f[1], ".")
		h.DstChain, h.To = thorChain(cmp.Or(thorShort[strings.ToLower(chain)], chain)), f[2]
	}
	for _, p := range d.Planned {
		if p.Refund {
			h.Status = "refund"
		}
	}
	return []Hop{h}, nil
}

// thorChain names a THORChain chain code the way the other explorers do.
func thorChain(c string) string {
	if n, ok := map[string]string{"ETH": "ethereum", "BTC": "bitcoin", "BSC": "bsc", "AVAX": "avalanche", "BASE": "base", "LTC": "litecoin", "DOGE": "dogecoin", "BCH": "bitcoincash", "THOR": "thorchain", "GAIA": "cosmos", "XRP": "xrp"}[strings.ToUpper(c)]; ok {
		return n
	}
	return strings.ToLower(c)
}
