package bridge

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// THORNodeAPI is a THORNode REST endpoint and MidgardAPI is THORChain's index:
// both on Liquify's public gateway, which needs no key (the community nodes
// once used no longer resolve).
var (
	THORNodeAPI = "https://gateway.liquify.com/chain/thorchain_api"
	MidgardAPI  = "https://gateway.liquify.com/chain/thorchain_midgard"
)

// THORChain's short asset codes in memos (=:e:0x… is a swap to ETH.ETH), from
// THORNode's common/asset.go.
var thorShort = map[string]string{"a": "AVAX", "ad": "ADA", "b": "BTC", "c": "BCH", "d": "DOGE", "do": "DOT", "e": "ETH", "f": "BASE", "g": "GAIA", "l": "LTC", "m": "XMR",
	"o": "SOL", "p": "POL", "r": "THOR", "s": "BSC", "ta": "TAO", "tr": "TRON", "u": "SUI", "x": "XRP", "z": "ZEC"}

type thorTx struct {
	ID    string `json:"id"`
	Chain string `json:"chain"`
	From  string `json:"from_address"`
	To    string `json:"to_address"`
	Coins []struct{ Asset, Amount string }
	Memo  string `json:"memo"`
}

// thorchain follows a swap from either side. THORNode only knows deposits, so
// for any other transaction Midgard is asked which deposit it paid out.
func thorchain(ctx context.Context, hc *http.Client, tx string) ([]Hop, error) {
	deposit, err := thorDeposit(ctx, hc, tx)
	if err != nil || deposit != nil {
		return deposit, err
	}
	var d struct {
		Actions []struct {
			Type string                  `json:"type"`
			In   []struct{ TxID string } `json:"in"`
		} `json:"actions"`
	}
	code, err := get(ctx, hc, MidgardAPI+"/v2/actions?txid="+url.QueryEscape(thorID(tx)), &d)
	switch {
	case err != nil:
		return nil, fmt.Errorf("thorchain: Midgard: %v", err)
	case code != 200: // it answers 200 for a transaction it doesn't know
		return nil, fmt.Errorf("thorchain: Midgard answered HTTP %d", code)
	}
	for _, a := range d.Actions {
		for _, in := range a.In {
			if sameTx(in.TxID, tx) {
				if a.Type == "swap" || a.Type == "refund" { // THORNode has dropped swaps from 2024
					return nil, fmt.Errorf("thorchain: this is a swap deposit that Midgard knows, but THORNode no longer shows; see https://thorchain.net/tx/%s", thorID(tx))
				}
				continue
			}
			hops, err := thorDeposit(ctx, hc, in.TxID)
			hops = slices.DeleteFunc(hops, func(h Hop) bool { return !sameTx(h.DstTx, tx) })
			if err == nil && len(hops) == 0 {
				err = fmt.Errorf("thorchain: Midgard says deposit %s paid this transaction, but THORNode doesn't show it", in.TxID)
			}
			return hops, err
		}
	}
	return nil, nil
}

// thorID writes a transaction id as THORChain does: hex in capitals without
// 0x, Solana's as it is.
func thorID(tx string) string {
	if hex := strings.TrimPrefix(strings.ToLower(tx), "0x"); len(hex) == 64 {
		return strings.ToUpper(hex)
	}
	return tx
}

// thorDeposit asks THORNode what became of an inbound transaction: each
// outbound carries OUT:<inbound hash> (or REFUND:<inbound hash>) as its memo,
// which ties the two sides; before any outbound, the inbound's memo only
// states where the swap should pay.
func thorDeposit(ctx context.Context, hc *http.Client, tx string) ([]Hop, error) {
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
	in := thorID(tx)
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
	base.DstChain, base.To, base.Refund = swapTarget(d.Tx.Memo)
	var out []Hop
	paid := false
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
		if h.Status == "done" && affiliateFee(h, base) {
			h.Bridge = "THORChain affiliate fee"
		} else {
			paid = true
		}
		out = append(out, h)
	}
	if paid {
		return out, nil
	}
	h := base
	h.MatchedBy = "THORChain memo " + d.Tx.Memo
	for _, p := range d.Planned {
		if p.Refund {
			h.Status = "refund"
		}
	}
	return append(out, h), nil
}

// swapTarget reads a swap memo, KIND:ASSET:ADDRESS[/REFUND ADDRESS]:…, for the
// chain and address it pays and the address a refund goes to.
func swapTarget(memo string) (chain, to, refund string) {
	f := strings.Split(memo, ":")
	if len(f) < 3 || !slices.Contains([]string{"=", "=<", "s", "swap"}, strings.ToLower(f[0])) {
		return "", "", ""
	}
	to, refund, _ = strings.Cut(f[2], "/")
	chain = "THOR" // where RUNE and the assets written BTC~BTC, BTC-BTC and BTC/BTC are held
	if i := strings.IndexAny(f[1], ".~-/"); i >= 0 && f[1][i] == '.' {
		chain = f[1][:i]
	} else if short, ok := thorShort[strings.ToLower(f[1])]; ok {
		chain = short
	}
	return thorChain(chain), to, refund
}

// affiliateFee tells the cut paid on THORChain to whoever arranged the swap
// from the payment to the customer.
func affiliateFee(paid, swap Hop) bool {
	if swap.DstChain == "thorchain" {
		return strings.HasPrefix(swap.To, "thor1") && paid.To != swap.To
	}
	return swap.DstChain != "" && paid.DstChain == "thorchain"
}

// thorChain names a THORChain chain code the way the other explorers do.
func thorChain(c string) string {
	if n, ok := map[string]string{"ETH": "ethereum", "BTC": "bitcoin", "BSC": "bsc", "AVAX": "avalanche", "BASE": "base", "LTC": "litecoin", "DOGE": "dogecoin", "BCH": "bitcoincash", "THOR": "thorchain", "GAIA": "cosmos", "XRP": "xrp",
		"SOL": "solana", "POL": "polygon", "XMR": "monero", "ZEC": "zcash", "ADA": "cardano", "DOT": "polkadot", "TAO": "bittensor"}[strings.ToUpper(c)]; ok {
		return n
	}
	return strings.ToLower(c)
}
