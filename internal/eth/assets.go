package eth

import (
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/CesarHPMP/graph-viewer/internal/crawl"
	"github.com/CesarHPMP/graph-viewer/internal/pycsv"
)

// Beyond the Python crawler: other EVM networks, ERC-20 token transfers
// (USDT, USDC…) and internal transfers. All are off by default, so a plain
// run behaves exactly like eth_crawler.py; when any is on, every edge row
// gets six more columns (network, transfer_type, asset, amount,
// token_contract, transfer_id) and value_eth is left empty on token rows.

// Network is an EVM chain served by Etherscan's V2 API.
type Network struct {
	Name   string
	ID     string
	Native string
}

// Networks lists the networks by name. A chain id number works too.
var Networks = []Network{
	{"ethereum", "1", "ETH"},
	{"bsc", "56", "BNB"},
	{"polygon", "137", "POL"},
	{"arbitrum", "42161", "ETH"},
	{"optimism", "10", "ETH"},
	{"base", "8453", "ETH"},
	{"avalanche", "43114", "AVAX"},
	{"linea", "59144", "ETH"},
	{"celo", "42220", "CELO"},
}

// FindNetwork accepts a name ("polygon") or a chain id ("137").
func FindNetwork(s string) (Network, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return Networks[0], nil
	}
	for _, n := range Networks {
		if n.Name == s || n.ID == s {
			return n, nil
		}
	}
	if _, err := strconv.Atoi(s); err == nil {
		return Network{"chain " + s, s, "native"}, nil
	}
	names := make([]string, len(Networks))
	for i, n := range Networks {
		names[i] = n.Name
	}
	return Network{}, fmt.Errorf("unknown network %q (use one of %s, or a chain id)", s, strings.Join(names, ", "))
}

// officialTokens are the issuers' own contracts for the stablecoins that
// matter most in fraud cases: Tether's from tether.to/en/supported-protocols,
// Circle's from developers.circle.com/stablecoins/usdc-contract-addresses.
// Anyone can deploy a token called "USDT", so
// tokens are chosen by contract, never by name. The Brazilian real tokens are
// only those whose issuer publishes the contract: BRZ (transfero.com), BRLA
// (Avenia's terms of use, full addresses) and BRL1 (Bitso's developer docs). BRZ matches the
// shortened addresses Transfero shows and the token's on-chain symbol.
var officialTokens = map[string]map[string]string{
	"1": {
		"BRZ":  "0x01d33fd36ec67c6ada32cf36b31e88ee190b1839",
		"USDT": "0xdac17f958d2ee523a2206206994597c13d831ec7",
		"USDC": "0xa0b86991c6218b36c1d19d4a2e9eb0ce3606eb48",
		"DAI":  "0x6b175474e89094c44da98b954eedeac495271d0f",
		"WETH": "0xc02aaa39b223fe8d0a0e5c4f27ead9083c756cc2",
	},
	"56": {
		"USDT": "0x55d398326f99059ff775485246999027b3197955",
		"USDC": "0x8ac76a51cc950d9822d68b83fe1ad97b32cd580d",
	},
	"137": {
		"USDT": "0xc2132d05d31c914a87c6611c10748aeb04b58e8f",
		"USDC": "0x3c499c542cef5e3811e1192ce70d8cc03d5c3359",
		"BRZ":  "0x4ed141110f6eeeaba9a1df36d8c26f684d2475dc",
		"BRLA": "0xe6a537a407488807f0bbeb0038b79004f19dddfb",
		"BRL1": "0x5c067c80c00ecd2345b05e83a3e758ef799c40b5",
	},
	"42220": {
		"USDT": "0x48065fbbe25f71c9282ddf5e1cd6d6a887483d5e",
		"USDC": "0xceba9300f2b948710d2653dd7b07f33a8b32118c",
		"BRLA": "0xfecb3f7c54e2caae9dc6ac9060a822d47e053760",
	},
	"43114": {
		"USDT": "0x9702230a8ea53601f5cd2dc00fdbc13d4df4a8c7",
		"USDC": "0xb97ef9ef8734c71904d8002f8b6bc66dd9c48a6e",
	},
	"59144": {
		"USDC": "0x176211869ca2b568f2a7d4ee941e073a821ee1ff",
	},
	"42161": {
		"USDT": "0xfd086bc7cd5c481dcc9c85ebe478a1c0b69fcbb9",
		"USDC": "0xaf88d065e77c8cc2239327c5edb3a432268e5831",
	},
	"10": {
		"USDT": "0x94b008aa00579c1307b0ef2c499ad98a8ce58e58",
		"USDC": "0x0b2c639c533813f4aa9d7837caf62653d097ff85",
	},
	"8453": {
		"USDC": "0x833589fcd6edb6e08f4c7c32d4f71b54bda02913",
	},
}

// noOfficial says whether symbol is a main stablecoin with no contract of its
// issuer listed for the network, as USDT on Base and Linea: a token of that
// name there can't be told from a fake one.
func noOfficial(symbol string, net Network) bool {
	return (symbol == "USDT" || symbol == "USDC") && officialTokens[net.ID][symbol] == ""
}

// TokenFilter says which ERC-20 transfers to follow.
type TokenFilter struct {
	All        bool
	Contracts  []string // lower-case contract addresses
	Unfollowed []string // symbols asked for that have no official contract on the network
}

// ParseTokens reads --tokens: "all", or symbols and/or contract addresses
// separated by commas or spaces ("USDT,USDC", "0xdac1…").
func ParseTokens(v string, net Network) (TokenFilter, error) {
	var f TokenFilter
	for _, t := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' }) {
		switch u := strings.ToUpper(t); {
		case u == "ALL":
			f.All = true
		case strings.HasPrefix(strings.ToLower(t), "0x") && len(t) == 42:
			f.Contracts = append(f.Contracts, strings.ToLower(t))
		case officialTokens[net.ID][u] != "":
			f.Contracts = append(f.Contracts, officialTokens[net.ID][u])
		case noOfficial(u, net) && officialTokens[net.ID] != nil:
			f.Unfollowed = append(f.Unfollowed, u)
		default:
			return f, fmt.Errorf("--tokens: no known %s contract for %q on %s; give its contract address instead", u, t, net.Name)
		}
	}
	if f.All { // which includes them
		f.Unfollowed = nil
	}
	return f, nil
}

func (f TokenFilter) on() bool { return f.All || len(f.Contracts) > 0 }

// extended reports whether any of the new sources is on.
func (k *crawler) extended() bool {
	return k.cfg.Tokens.on() || k.cfg.Internal || k.cfg.Net.ID != "1"
}

// list fetches every page of an account list action ("txlist",
// "txlistinternal", "tokentx"). Etherscan serves at most 10,000 rows this
// way: truncated says all of them came back, so there may be more.
func (c *client) list(action, address string, extra url.Values) (all []Tx, truncated bool, err error) {
	const pageSize, maxPages = 1000, 10
	for page := 1; page <= maxPages; page++ {
		p := url.Values{
			"module": {"account"}, "action": {action}, "address": {address},
			"startblock": {"0"}, "endblock": {"999999999999"}, // OP and Arbitrum are past block 100,000,000
			"page": {strconv.Itoa(page)}, "offset": {strconv.Itoa(pageSize)}, "sort": {"asc"},
		}
		for k, v := range extra {
			p[k] = v
		}
		data, err := c.get(p)
		if err != nil {
			return all, false, err
		}
		if data["status"] != "1" {
			msg, _ := data["message"].(string)
			if msg == "No transactions found" || strings.HasPrefix(msg, "No token transfers") || strings.HasPrefix(msg, "No internal transactions") {
				return all, false, nil
			}
			return all, false, fmt.Errorf("%w: Etherscan refused %s for %s: %s (%v)", crawl.ErrFetchFailed, action, address, msg, data["result"])
		}
		items, ok := data["result"].([]any)
		if !ok {
			return all, false, fmt.Errorf("%w: unexpected Etherscan answer to %s for %s", crawl.ErrFetchFailed, action, address)
		}
		for _, x := range items {
			if m, ok := x.(map[string]any); ok {
				all = append(all, Tx(m))
			}
		}
		if len(items) < pageSize {
			return all, false, nil
		}
	}
	c.log.Errorf("  [!] %s has %d or more rows of %s, the most Etherscan lists: its history may be longer", address, pageSize*maxPages, action)
	return all, true, nil
}

// history is everything the crawl follows for an address: the normal
// transactions (exactly what the Python crawler fetched) plus, when asked,
// internal and token transfers, merged in time order. truncated says some
// list was cut at Etherscan's 10,000-row limit.
func (k *crawler) history(addr string) ([]Tx, bool, error) {
	txs, truncated, err := k.c.list("txlist", addr, nil)
	if err != nil || !k.extended() {
		return txs, truncated, err
	}
	for _, t := range txs {
		t["_type"] = "normal"
	}
	more := func(kind, action string, extra url.Values) error {
		got, cut, err := k.c.list(action, addr, extra)
		repeats := map[string]int{}
		for _, t := range got {
			t["_type"] = kind
			id := transferID(t)
			if repeats[id]++; repeats[id] > 1 && !strings.EqualFold(t.s("from"), t.s("to")) { // one to itself can be listed once per side
				t["_repeat"] = strconv.Itoa(repeats[id])
			}
		}
		txs, truncated = append(txs, got...), truncated || cut
		return err
	}
	if k.cfg.Internal {
		if err := more("internal", "txlistinternal", nil); err != nil {
			return txs, truncated, err
		}
	}
	if k.cfg.Tokens.All {
		if err := more("token", "tokentx", nil); err != nil {
			return txs, truncated, err
		}
	} else {
		for _, c := range k.cfg.Tokens.Contracts {
			if err := more("token", "tokentx", url.Values{"contractaddress": {c}}); err != nil {
				return txs, truncated, err
			}
		}
	}
	order := map[string]int{"normal": 0, "internal": 1, "token": 2}
	sort.SliceStable(txs, func(i, j int) bool {
		a, b := tsOf(txs[i]), tsOf(txs[j])
		if a != b {
			return a < b
		}
		return order[txs[i].s("_type")] < order[txs[j].s("_type")]
	})
	markPoisoning(addr, txs)
	return txs, truncated, nil
}

// markPoisoning tags transfers that look like address poisoning.
func markPoisoning(addr string, txs []Tx) {
	others, small := make([]string, len(txs)), make([]bool, len(txs))
	for i, t := range txs {
		others[i] = strings.ToLower(t.s("from"))
		if strings.EqualFold(others[i], addr) {
			others[i] = strings.ToLower(t.s("to"))
		}
		amount := weiToEth(t)
		if t.s("_type") == "token" {
			amount = tokenAmount(t.s("value"), t.s("tokenDecimal"))
		}
		x, err := strconv.ParseFloat(fmt.Sprint(amount), 64)
		ok := amount != nil && err == nil
		small[i] = ok && x < 0.001 || ok && t.s("_type") == "token" && x < 1 // dust: a real payment of 0.5 ETH is common
	}
	for i, p := range crawl.Poisoned(others, small) {
		if p {
			txs[i]["_poison"] = "1"
		}
	}
}

var extraFields = []string{"network", "transfer_type", "asset", "amount", "token_contract", "transfer_id", "poisoning"}

// transferID tells a transfer from the others of its transaction. Etherscan
// gives token transfers no log index, so identical ones are numbered: #2, #3…
func transferID(t Tx) string {
	id := t.s("hash") + ":" + t.s("_type")
	if t.s("_type") == "normal" {
		return id
	}
	id += ":" + strings.ToLower(t.s("from")) + ":" + strings.ToLower(t.s("to")) + ":" + t.s("value")
	if t.s("_type") == "token" {
		id += ":" + strings.ToLower(t.s("contractAddress"))
	}
	if ti := t.s("traceId"); ti != "" {
		id += ":" + ti
	}
	if n := t.s("_repeat"); n != "" {
		id += "#" + n
	}
	return id
}

// addExtra fills the extra columns of an edge row for extended crawls.
func addExtra(r *pycsv.Row, t Tx, net Network) {
	kind := t.s("_type")
	if kind == "" {
		return
	}
	asset, amount, contract := net.Native, weiToEth(t), ""
	if kind == "token" {
		contract = strings.ToLower(t.s("contractAddress"))
		asset = tokenAsset(t.s("tokenSymbol"), contract, net)
		amount = tokenAmount(t.s("value"), t.s("tokenDecimal"))
		r.Set("value_eth", nil)
	}
	for i, v := range []pycsv.Value{net.Name, kind, asset, amount, contract, transferID(t), t.s("_poison") != ""} {
		r.Set(extraFields[i], v)
	}
}

// tokenAsset names a token. A token using a well-known symbol from another
// contract is marked as such, since fake "USDT" tokens are a common trick.
func tokenAsset(symbol, contract string, net Network) string {
	s := strings.TrimSpace(symbol)
	if s == "" {
		s = "token " + contract
	}
	if noOfficial(strings.ToUpper(s), net) {
		return s + " (contract not checked)"
	}
	if off := officialTokens[net.ID][strings.ToUpper(s)]; off != "" && off != contract {
		return s + " (NOT the official contract)"
	}
	return s
}

// tokenAmount is the token amount as an exact decimal.
func tokenAmount(value, decimals string) pycsv.Value {
	v, ok := pyInt(value)
	if !ok {
		return nil
	}
	d, err := strconv.Atoi(strings.TrimSpace(decimals))
	if err != nil || d < 0 || d > 77 {
		d = 0
	}
	s, _ := crawl.Scale(v.String(), d)
	return s
}
