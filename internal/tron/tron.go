// Package tron crawls the Tron network through the TronGrid API, following
// TRX transfers and TRC-20 token transfers (USDT above all, the token most
// used to move money in fraud and scam cases in Brazil).
//
// It works like the Ethereum crawler: from a seed address it follows money
// forward (or backward) for --depth hops, keeping only transfers inside a time
// window after each address first received funds, and stops at hubs
// (exchanges, contracts, addresses with very many counterparties) instead of
// expanding them. Its CSVs use the same layout as the extended Ethereum crawl,
// so the viewer reads them the same way.
package tron

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/CesarHPMP/graph-viewer/internal/crawl"
	"github.com/CesarHPMP/graph-viewer/internal/labels"
	"github.com/CesarHPMP/graph-viewer/internal/pycsv"
)

// APIBase is TronGrid's endpoint. Tests point it at a mock server.
var APIBase = "https://api.trongrid.io"

// USDT is Tether's official TRC-20 contract.
const USDT = "TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t"

var officialTokens = map[string]string{
	"USDT": USDT,
	"USDC": "TEkxiTehnzSmSe2XqrBj4w32RUN966rdz8",
	"USDD": "TXDk8mbtRbXeYuMNS83CfKPaYYT8XWv9Hz",
}

// Config holds the options.
type Config struct {
	APIKey             string
	Seed               string
	Depth              int
	MaxAddresses       int
	RateSleep          float64
	Out, NodesOut      string
	Exclude            []string
	WindowDays         int64
	Direction          string
	AnchorDate         string
	StartDate          string
	HubFanoutThreshold int
	MaxPages           int
	Tokens             []string // "all", "none", symbols or contracts
	NoTRX              bool
	LabelCSV           string
	LookupLabels       bool
	Identify           bool
	LookupLimit        int
	ResumeFromNodes    string
	ResumeFromEdges    string
	Transport          http.RoundTripper
}

// Options are the command-line flags.
var Options = []crawl.Opt{
	{Name: "--api-key", Kind: "str", Help: "TronGrid API key (optional; without one TronGrid allows few requests per second)"},
	{Name: "--seed", Kind: "str", Help: "Seed Tron address (T…; required for a fresh run)"},
	{Name: "--depth", Kind: "int", Default: 3, Help: "Max hops outward from the seed"},
	{Name: "--max-addresses", Kind: "int", Default: 150, Help: "Cap on total distinct addresses visited"},
	{Name: "--rate-sleep", Kind: "float", Default: 0.4, Help: "Seconds between API calls"},
	{Name: "--out", Kind: "str", Default: "tron_graph.csv", Help: "Output edges CSV path"},
	{Name: "--nodes-out", Kind: "str", Default: "tron_nodes_out.csv", Help: "Output nodes CSV path"},
	{Name: "--exclude", Kind: "list", Help: "Addresses to exclude from expansion"},
	{Name: "--window-days", Kind: "int", Default: 270, Help: "Window size in days (default ~9 months)"},
	{Name: "--direction", Kind: "str", Default: "forward", Choices: []string{"forward", "backward", "both"}},
	{Name: "--anchor-date", Kind: "str", Help: "YYYY-MM-DD: exact override for the seed's received_at"},
	{Name: "--start-date", Kind: "str", Help: "YYYY-MM-DD: start at the seed's first incoming transfer on/after this date"},
	{Name: "--hub-fanout-threshold", Kind: "int", Default: 50, Help: "An address with more distinct senders or recipients than this in its window is a hub and not expanded"},
	{Name: "--max-pages", Kind: "int", Default: 5, Help: "Pages of 200 transfers to read per address and kind; an address with more is treated as a hub"},
	{Name: "--tokens", Kind: "list", Help: "TRC-20 tokens to follow: USDT (default), USDC, USDD, contract addresses, 'all', or 'none'"},
	{Name: "--no-trx", Kind: "flag", Help: "Don't follow plain TRX transfers"},
	{Name: "--label-csv", Kind: "str", Help: "CSV with address,label[,category] columns"},
	{Name: "--identify-contracts", Kind: "flag", Help: "After the crawl, ask TronGrid which addresses are contracts and their names, and classify them as SWAP, BRIDGE, MIXER, TOKEN or CONTRACT (up to 300 addresses; adds is_contract, contract_name and contract_kind)"},
	{Name: "--lookup-labels", Kind: "flag", Help: "After the crawl, look the addresses up in CryptoLabel's free database of known owners (exchanges, services…). This sends the addresses to cryptolabel.io; 1,000 lookups a day without a key (GV_CRYPTOLABEL_KEY)"},
	{Name: "--lookup-limit", Kind: "int", Default: 200, Help: "Most addresses to look up with --lookup-labels"},
	{Name: "--resume-from-nodes", Kind: "str", Help: "Continue a stopped or capped run: its nodes CSV. Every address it found but didn't expand is expanded"},
	{Name: "--resume-from-edges", Kind: "str", Help: "Continue a stopped or capped run: its edges CSV"},
	{Name: "--audit", Kind: "str", Help: "Folder for a forensic audit log: a hash-chained record of every step and API call, the raw responses, and SHA-256 of every input and output file"},
	{Name: "--no-evidence", Kind: "flag", Help: "With --audit, record the hash of each API response but don't keep the response itself"},
	{Name: "--ots", Kind: "flag", Help: "With --audit, anchor the log's final hash in Bitcoin with OpenTimestamps"},
	{Name: "--tsa", Kind: "str", Help: "With --audit, get an RFC 3161 timestamp from this authority URL (an ICP-Brasil ACT, or 'freetsa'); credentials from GV_TSA_USER and GV_TSA_PASSWORD"},
}

// ConfigFrom converts parsed arguments.
func ConfigFrom(a crawl.Args) Config {
	return Config{
		APIKey: a.Str("--api-key"), Seed: strings.TrimSpace(a.Str("--seed")), Depth: a.Int("--depth"), MaxAddresses: a.Int("--max-addresses"),
		RateSleep: a.Float("--rate-sleep"), Out: a.Str("--out"), NodesOut: a.Str("--nodes-out"), Exclude: a.List("--exclude"),
		WindowDays: int64(a.Int("--window-days")), Direction: a.Str("--direction"), AnchorDate: a.Str("--anchor-date"),
		StartDate: a.Str("--start-date"), HubFanoutThreshold: a.Int("--hub-fanout-threshold"), MaxPages: a.Int("--max-pages"),
		Tokens: a.List("--tokens"), NoTRX: a.Flag("--no-trx"), LabelCSV: a.Str("--label-csv"),
		LookupLabels: a.Flag("--lookup-labels"), LookupLimit: a.Int("--lookup-limit"), Identify: a.Flag("--identify-contracts"),
		ResumeFromNodes: a.Str("--resume-from-nodes"), ResumeFromEdges: a.Str("--resume-from-edges"),
	}
}

// ---- addresses -------------------------------------------------------------

const b58 = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"

// FromHex turns a 41-prefixed hex address into its T… form.
func FromHex(h string) string {
	h = strings.TrimPrefix(strings.ToLower(h), "0x")
	if len(h) == 40 {
		h = "41" + h
	}
	b, err := hex.DecodeString(h)
	if err != nil || len(b) != 21 {
		return h
	}
	s1 := sha256.Sum256(b)
	s2 := sha256.Sum256(s1[:])
	full := append(b, s2[:4]...)
	n := new(big.Int).SetBytes(full)
	var out []byte
	m, zero := new(big.Int), big.NewInt(0)
	for n.Cmp(zero) > 0 {
		n.DivMod(n, big.NewInt(58), m)
		out = append([]byte{b58[m.Int64()]}, out...)
	}
	for _, c := range full {
		if c != 0 {
			break
		}
		out = append([]byte{'1'}, out...)
	}
	return string(out)
}

// Valid checks a T… address's checksum.
func Valid(a string) bool { return decode(a) != nil }

// ToHex turns a T… address into the 0x address the same key has on EVM
// networks, or "" if it isn't a valid Tron address.
func ToHex(a string) string {
	if b := decode(a); b != nil {
		return "0x" + hex.EncodeToString(b[1:])
	}
	return ""
}

// decode returns the 0x41 byte and key hash of a valid T… address, or nil.
func decode(a string) []byte {
	if len(a) != 34 || a[0] != 'T' {
		return nil
	}
	n := new(big.Int)
	for _, c := range []byte(a) {
		i := strings.IndexByte(b58, c)
		if i < 0 {
			return nil
		}
		n.Mul(n, big.NewInt(58)).Add(n, big.NewInt(int64(i)))
	}
	b := n.Bytes()
	if len(b) != 25 || b[0] != 0x41 {
		return nil
	}
	s1 := sha256.Sum256(b[:21])
	if s2 := sha256.Sum256(s1[:]); string(s2[:4]) != string(b[21:]) {
		return nil
	}
	return b[:21]
}

// ---- API ---------------------------------------------------------------------

type client struct {
	http     *http.Client
	key      string
	pace     crawl.Pace
	maxPages int
	log      crawl.Log
	ctx      context.Context
}

// get asks TronGrid, retrying rate limits and failures (see crawl.Fetch).
func (c *client) get(path string, q url.Values) (map[string]any, error) {
	u := APIBase + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	body, status, err := crawl.Fetch(c.ctx, c.http, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(c.ctx, "GET", u, nil)
		if err == nil {
			req.Header.Set("Accept", "application/json")
			if c.key != "" {
				req.Header.Set("TRON-PRO-API-KEY", c.key)
			}
		}
		return req, err
	}, nil, &c.pace, c.log)
	if err != nil {
		return nil, err
	}
	if status != 200 {
		return nil, fmt.Errorf("%w: TronGrid answered HTTP %d: %s", crawl.ErrFetchFailed, status, strings.TrimSpace(string(body[:min(len(body), 200)])))
	}
	var d map[string]any
	if err := json.Unmarshal(body, &d); err != nil {
		return nil, fmt.Errorf("%w: unreadable answer: %v", crawl.ErrFetchFailed, err)
	}
	if ok, has := d["success"].(bool); has && !ok {
		return nil, fmt.Errorf("%w: TronGrid error: %v", crawl.ErrFetchFailed, d["error"])
	}
	return d, nil
}

// Transfer is one movement of TRX or a token between two addresses.
type Transfer struct {
	Hash     string
	Block    int64
	TS       int64 // seconds
	From, To string
	Kind     string // "trx" or "token"
	Asset    string
	Amount   string // exact decimal
	Raw      string // integer amount as given
	Contract string
	Status   string
	Poisoned bool // looks like address poisoning (crawl.Poisoned)
	Repeat   int  // identical transfers before it in the same transaction
}

// failed says that a TRX transfer moved no money.
func (t Transfer) failed() bool { return t.Kind == "trx" && t.Status != "" && t.Status != "SUCCESS" }

func (t Transfer) id() string {
	id := t.Hash + ":" + t.Kind + ":" + t.From + ":" + t.To + ":" + t.Raw + ":" + t.Contract
	if t.Repeat > 0 { // TronGrid gives no event index
		id += "#" + strconv.Itoa(t.Repeat+1)
	}
	return id
}

// pages reads a TronGrid list, following fingerprints. capped is true when
// more pages remained after maxPages.
func (c *client) pages(path string, q url.Values, each func(map[string]any)) (capped bool, err error) {
	q.Set("limit", "200")
	q.Set("only_confirmed", "true")
	// Oldest first: a window is read from its start, and a page limit cuts
	// off the latest transfers, not the earliest.
	q.Set("order_by", "block_timestamp,asc")
	for p := 0; p < c.maxPages; p++ {
		d, err := c.get(path, q)
		if err != nil {
			return false, err // never read a failure as "no transfers"
		}
		items, _ := d["data"].([]any)
		if _, ok := d["data"]; !ok {
			return false, fmt.Errorf("%w: no list in TronGrid's answer: %v", crawl.ErrFetchFailed, d)
		}
		for _, x := range items {
			if m, ok := x.(map[string]any); ok {
				each(m)
			}
		}
		meta, _ := d["meta"].(map[string]any)
		fp, _ := meta["fingerprint"].(string)
		if fp == "" || len(items) == 0 {
			return false, nil
		}
		q.Set("fingerprint", fp)
	}
	return true, nil
}

func str(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case nil:
		return ""
	}
	return fmt.Sprint(v)
}

func scale(raw string, dec int) string {
	s, _ := crawl.Scale(raw, dec)
	return s
}

func window(q url.Values, lo, hi int64) url.Values {
	if lo > 0 {
		q.Set("min_timestamp", strconv.FormatInt(lo*1000, 10))
	}
	if hi > 0 {
		q.Set("max_timestamp", strconv.FormatInt(hi*1000+999, 10))
	}
	return q
}

// trx lists TRX transfers of addr between lo and hi (0: open).
func (c *client) trx(addr string, lo, hi int64) ([]Transfer, bool, error) {
	var out []Transfer
	capped, err := c.pages("/v1/accounts/"+addr+"/transactions", window(url.Values{}, lo, hi), func(m map[string]any) {
		raw, _ := m["raw_data"].(map[string]any)
		cs, _ := raw["contract"].([]any)
		if len(cs) == 0 {
			return
		}
		c0, _ := cs[0].(map[string]any)
		if str(c0["type"]) != "TransferContract" {
			return
		}
		par, _ := c0["parameter"].(map[string]any)
		v, _ := par["value"].(map[string]any)
		amt := str(v["amount"])
		status := ""
		if rets, ok := m["ret"].([]any); ok && len(rets) > 0 {
			if r0, ok := rets[0].(map[string]any); ok {
				status = str(r0["contractRet"])
			}
		}
		bt, _ := m["block_timestamp"].(float64)
		bn, _ := m["blockNumber"].(float64)
		out = append(out, Transfer{Hash: str(m["txID"]), Block: int64(bn), TS: int64(bt) / 1000, From: FromHex(str(v["owner_address"])), To: FromHex(str(v["to_address"])),
			Kind: "trx", Asset: "TRX", Amount: scale(amt, 6), Raw: amt, Status: status})
	})
	return out, capped, err
}

// tokens lists TRC-20 transfers of addr (one contract, or all when "").
func (c *client) tokens(addr, contract string, lo, hi int64) ([]Transfer, bool, error) {
	q := window(url.Values{}, lo, hi)
	if contract != "" {
		q.Set("contract_address", contract)
	}
	var out []Transfer
	repeats := map[string]int{}
	capped, err := c.pages("/v1/accounts/"+addr+"/transactions/trc20", q, func(m map[string]any) {
		if ty := str(m["type"]); ty != "" && ty != "Transfer" {
			return // approvals move no money
		}
		ti, _ := m["token_info"].(map[string]any)
		dec, _ := ti["decimals"].(float64)
		con := str(ti["address"])
		bt, _ := m["block_timestamp"].(float64)
		raw := str(m["value"])
		t := Transfer{Hash: str(m["transaction_id"]), TS: int64(bt) / 1000, From: str(m["from"]), To: str(m["to"]),
			Kind: "token", Asset: asset(str(ti["symbol"]), con), Amount: scale(raw, int(dec)), Raw: raw, Contract: con, Status: str(m["type"])}
		if id := t.id(); t.From != t.To { // one to itself can be listed once per side
			t.Repeat = repeats[id]
			repeats[id]++
		}
		out = append(out, t)
	})
	return out, capped, err
}

func asset(symbol, contract string) string {
	s := strings.TrimSpace(symbol)
	if s == "" {
		s = "token " + contract
	}
	if off := officialTokens[strings.ToUpper(s)]; off != "" && off != contract {
		return s + " (NOT the official contract)"
	}
	return s
}

// ---- crawl -------------------------------------------------------------------

type node struct {
	addr       string
	role       string
	depth      int64
	hubReason  string
	senders    pycsv.Value
	recipients pycsv.Value
}

type crawler struct {
	cfg       Config
	c         *client
	log       crawl.Log
	contracts []string // token contracts to follow; nil + all = every token
	all       bool
	visited   map[string]bool
	exclude   map[string]bool
	nodes     map[string]*node
	reached   crawl.Spans // when the followed money reached each address
	order     []string
	rows      []*pycsv.Row
	cache     map[string]fetched
	entities  map[string]labels.Entity
	named     map[string][2]string // contract address -> name, kind
	idDone    map[string]bool      // addresses asked about
	current   string               // address being expanded, kept as unfinished if the run stops
}

type fetched struct {
	list   []Transfer
	capped bool
}

// history is every followed transfer of addr between lo and hi, in time
// order, and whether a page limit cut it short.
func (k *crawler) history(addr string, lo, hi int64) ([]Transfer, bool, error) {
	key := fmt.Sprintf("%s|%d|%d", addr, lo, hi)
	if f, ok := k.cache[key]; ok {
		return f.list, f.capped, nil
	}
	var all []Transfer
	capped := false
	if !k.cfg.NoTRX {
		l, c, err := k.c.trx(addr, lo, hi)
		if err != nil {
			return nil, false, err
		}
		all, capped = append(all, l...), capped || c
	}
	targets := k.contracts
	if k.all {
		targets = []string{""}
	}
	for _, con := range targets {
		l, c, err := k.c.tokens(addr, con, lo, hi)
		if err != nil {
			return nil, false, err
		}
		all, capped = append(all, l...), capped || c
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].TS < all[j].TS })
	// Some endpoints list a transfer once per side; keep it once.
	seen := map[string]bool{}
	uniq := all[:0]
	for _, t := range all {
		if !seen[t.id()] {
			seen[t.id()] = true
			uniq = append(uniq, t)
		}
	}
	others, small := make([]string, len(uniq)), make([]bool, len(uniq))
	for i, t := range uniq {
		x, _ := strconv.ParseFloat(t.Amount, 64)
		others[i], small[i] = t.From, x < 1 // 1 TRX or 1 USDT is dust
		if t.From == addr {
			others[i] = t.To
		}
	}
	for i, p := range crawl.Poisoned(others, small) {
		if p {
			uniq[i].Poisoned = true
		}
	}
	k.cache[key] = fetched{uniq, capped}
	return uniq, capped, nil
}

// window is where to look for an address's transfers: see crawl.Span.
func (k *crawler) window(addr string) (int64, int64) {
	return k.reached[addr].Window(k.cfg.Direction, k.cfg.WindowDays)
}

// overPageLimit is the hub_reason of an address with more transfers than were read.
const overPageLimit = "history_over_page_limit"

// hub decides whether addr is a hub from its transfers in its own window.
func (k *crawler) hub(addr string, lo, hi int64) (bool, string, pycsv.Value, pycsv.Value, error) {
	list, capped, err := k.history(addr, lo, hi)
	if err != nil {
		return false, "", nil, nil, err
	}
	s, r := map[string]bool{}, map[string]bool{}
	for _, t := range list {
		if t.To == addr {
			s[t.From] = true
		}
		if t.From == addr {
			r[t.To] = true
		}
	}
	ds, dr := int64(len(s)), int64(len(r))
	th := k.cfg.HubFanoutThreshold
	switch {
	case capped:
		return true, overPageLimit, ds, dr, nil
	case len(s) > th || len(r) > th:
		return true, "high_fanout", ds, dr, nil
	}
	return false, "", ds, dr, nil
}

// fetchFailed records an address whose lookups failed through every retry:
// FETCH_FAILED, so it is never read as having no transfers.
func (k *crawler) fetchFailed(addr string, depth int64, err error) {
	k.log.Errorf("  [!] giving up on %s after repeated failures: %v", addr, err)
	k.record(addr, "FETCH_FAILED", depth, "", nil, nil)
	k.nodes[addr].role = "FETCH_FAILED"
}

func (k *crawler) record(addr, role string, depth int64, reason string, ds, dr pycsv.Value) {
	n, ok := k.nodes[addr]
	if !ok {
		k.nodes[addr] = &node{addr, role, depth, reason, ds, dr}
		k.order = append(k.order, addr)
		return
	}
	if depth < n.depth {
		n.depth = depth
	}
	if role == "HUB_TERMINAL" {
		n.role, n.hubReason = role, reason
	}
	if ds != nil {
		n.senders, n.recipients = ds, dr
	}
}

var edgeFields = []string{"tx_hash", "block", "timestamp", "datetime_utc", "from", "to", "network", "transfer_type", "asset", "amount", "token_contract", "status", "transfer_id",
	"node_address", "node_received_at", "node_window_low", "node_window_high", "discovered_from_node_depth", "in_window", "edge_relation", "target_is_hub", "target_hub_reason", "poisoning"}

func row(t Transfer, nodeAddr string, recv, lo, hi int64, depth int64, inWin bool) *pycsv.Row {
	r := pycsv.NewRow()
	var block pycsv.Value
	if t.Block > 0 {
		block = t.Block
	}
	vals := []pycsv.Value{t.Hash, block, t.TS, crawl.UTC(t.TS), t.From, t.To, "tron", t.Kind, t.Asset, t.Amount, t.Contract, t.Status, t.id(),
		nodeAddr, recv, lo, hi, depth, inWin, "expansion", false, "", t.Poisoned}
	for i, f := range edgeFields {
		r.Set(f, vals[i])
	}
	return r
}

// seedSpan is when the seed was paid, and why that may be only part of its
// history. Only transfers from the start date on are read, if there are any;
// with an anchor date, none are.
func (k *crawler) seedSpan(seed string) (span crawl.Span, cut string, err error) {
	var in, out []int64
	if k.cfg.AnchorDate == "" {
		var floor int64
		if k.cfg.StartDate != "" {
			if floor, err = crawl.ParseDate(k.cfg.StartDate); err != nil {
				return span, "", err
			}
		}
		list, capped, err := k.history(seed, floor, 0)
		if err == nil && len(list) == 0 && floor > 0 { // SeedSpan ignores the date, and says so
			list, capped, err = k.history(seed, 0, 0)
		}
		if err != nil {
			return span, "", err
		}
		if capped {
			cut = overPageLimit
			k.log.Errorf("  [!] the seed has more than %d pages of transfers: its window is set by the first ones only. Use --start-date, or raise --max-pages", k.cfg.MaxPages)
		}
		for _, t := range list {
			switch {
			case t.TS == 0 || t.failed():
			case t.From == seed:
				out = append(out, t.TS)
			default:
				in = append(in, t.TS)
			}
		}
	}
	span, err = crawl.SeedSpan(k.cfg.AnchorDate, k.cfg.StartDate, k.cfg.Direction, k.cfg.WindowDays, in, out, k.log)
	return span, cut, err
}

// next is the address to follow from addr through a transfer, "" for none.
func (k *crawler) next(addr string, t Transfer) string {
	switch {
	case t.From == t.To || t.failed():
	case k.cfg.Direction != "backward" && t.From == addr:
		return t.To
	case k.cfg.Direction != "forward" && t.To == addr:
		return t.From
	}
	return ""
}

type item struct {
	addr  string
	depth int64
}

func (k *crawler) run(queue []item) error {
	for len(queue) > 0 && len(k.visited) < k.cfg.MaxAddresses {
		q := queue[0]
		queue = queue[1:]
		if k.visited[q.addr] || k.exclude[q.addr] {
			continue
		}
		k.visited[q.addr] = true
		k.current = q.addr
		recv := k.reached[q.addr].First
		lo, hi := k.window(q.addr)
		// More payments can have widened its window since it was found, or it was
		// never checked. The transfers read here are kept for the listing below.
		if n := k.nodes[q.addr]; q.depth > 0 {
			isHub, reason, ds, dr, err := k.hub(q.addr, lo, hi)
			if errors.Is(err, crawl.ErrFetchFailed) {
				k.fetchFailed(q.addr, q.depth, err)
				continue
			} else if err != nil {
				return err
			}
			n.role, n.hubReason, n.senders, n.recipients = map[bool]string{true: "HUB_TERMINAL", false: "PATH"}[isHub], reason, ds, dr
			if isHub {
				continue
			}
		}
		k.log.Printf("[depth %d] %s  received_at=%s  window=[%s .. %s]  (%d/%d visited)", q.depth, q.addr, crawl.ISO(recv), crawl.ISO(lo), crawl.ISO(hi), len(k.visited), k.cfg.MaxAddresses)
		list, capped, err := k.history(q.addr, lo, hi)
		if errors.Is(err, crawl.ErrFetchFailed) && q.depth > 0 {
			k.fetchFailed(q.addr, q.depth, err)
			continue
		} else if err != nil {
			return err
		}
		if capped {
			k.nodes[q.addr].hubReason = overPageLimit
			k.log.Errorf("  [!] %s has more than %d pages of transfers in its window; only the first ones are listed", q.addr, k.cfg.MaxPages)
		}
		follow := func(ts int64) bool { return ts != 0 && lo <= ts && ts <= hi && q.depth < int64(k.cfg.Depth) }
		for _, t := range list {
			if a := k.next(q.addr, t); follow(t.TS) && !k.visited[a] {
				k.reached.Add(a, t.TS)
			}
		}
		for _, t := range list {
			inWin := t.TS != 0 && lo <= t.TS && t.TS <= hi
			r := row(t, q.addr, recv, lo, hi, q.depth, inWin)
			k.rows = append(k.rows, r)
			a := k.next(q.addr, t)
			if _, known := k.nodes[a]; a == "" || known || k.exclude[a] || !follow(t.TS) {
				continue
			}
			// Once enough addresses are queued to reach the cap, checking
			// more of them would only cost calls: list them unchecked.
			if len(k.visited)+len(queue) >= k.cfg.MaxAddresses {
				k.record(a, "PATH", q.depth+1, "not checked: --max-addresses reached", nil, nil)
				continue
			}
			nlo, nhi := k.window(a)
			isHub, reason, ds, dr, err := k.hub(a, nlo, nhi)
			if errors.Is(err, crawl.ErrFetchFailed) {
				k.fetchFailed(a, q.depth+1, err)
				continue
			} else if err != nil {
				return err
			}
			if isHub {
				r.Set("target_is_hub", true)
				r.Set("target_hub_reason", reason)
				k.record(a, "HUB_TERMINAL", q.depth+1, reason, ds, dr)
				continue
			}
			k.record(a, "PATH", q.depth+1, "", ds, dr)
			queue = append(queue, item{a, q.depth + 1})
		}
	}
	return nil
}

// start returns the first addresses to expand: the seed, or every address a
// previous run found but didn't expand.
func (k *crawler) start() ([]item, error) {
	if k.cfg.ResumeFromNodes != "" {
		return k.loadResume()
	}
	seed := k.cfg.Seed
	k.log.Printf("[seed] fetching transfers for %s ...", seed)
	span, cut, err := k.seedSpan(seed)
	if err != nil {
		return nil, err
	}
	k.reached[seed] = span
	k.record(seed, "SEED", 0, cut, nil, nil)
	return []item{{seed, 0}}, nil
}

// loadResume reads a previous run's CSVs. The address it was expanding when
// it stopped is expanded again from its first page.
func (k *crawler) loadResume() ([]item, error) {
	_, nrows, err := pycsv.ReadFile(k.cfg.ResumeFromNodes)
	if err != nil {
		return nil, err
	}
	_, erows, err := pycsv.ReadFile(k.cfg.ResumeFromEdges)
	if err != nil {
		return nil, err
	}
	unfinished := crawl.ReadUnfinished(k.cfg.ResumeFromNodes)
	for _, r := range erows {
		if a := r.String("node_address"); a != unfinished {
			r.Set("in_window", r.String("in_window") == "True")
			k.rows = append(k.rows, r)
			k.visited[a] = true
		}
	}
	var queue []item
	for _, r := range nrows {
		depth, _ := strconv.ParseInt(r.String("min_depth_seen"), 10, 64)
		n := &node{r.String("address"), r.String("role"), depth, r.String("hub_reason"), r.Get("distinct_senders"), r.Get("distinct_recipients")}
		k.nodes[n.addr] = n
		k.reached.Load(n.addr, r)
		k.order = append(k.order, n.addr)
		if r.String("expanded") == "True" && n.addr != unfinished {
			k.visited[n.addr] = true // expanded, even with no transfers to list
		}
		if !k.visited[n.addr] && n.role != "HUB_TERMINAL" {
			queue = append(queue, item{n.addr, depth})
		}
	}
	k.log.Printf("[resume] %d addresses already expanded, %d to go", len(k.visited), len(queue))
	return queue, nil
}

// Run crawls and writes the two CSVs.
func Run(ctx context.Context, cfg Config, log crawl.Log) error {
	if cfg.ResumeFromNodes == "" && !Valid(cfg.Seed) {
		return fmt.Errorf("--seed %q is not a valid Tron address (T… with 34 characters)", cfg.Seed)
	}
	if cfg.MaxPages < 1 {
		cfg.MaxPages = 1
	}
	k := &crawler{cfg: cfg, log: log, visited: map[string]bool{}, exclude: map[string]bool{}, nodes: map[string]*node{}, reached: crawl.Spans{}, cache: map[string]fetched{},
		c: &client{http: &http.Client{Timeout: 30 * time.Second, Transport: cfg.Transport}, key: cfg.APIKey, pace: crawl.Pace{Sleep: cfg.RateSleep, Floor: cfg.RateSleep, Max: 8}, maxPages: cfg.MaxPages, log: log, ctx: ctx}}
	for _, a := range cfg.Exclude {
		k.exclude[strings.TrimSpace(a)] = true
	}
	toks := cfg.Tokens
	if len(toks) == 0 {
		toks = []string{"USDT"}
	}
	for _, t := range toks {
		switch u := strings.ToUpper(strings.TrimSpace(t)); {
		case u == "ALL":
			k.all = true
		case u == "NONE" || u == "":
		case officialTokens[u] != "":
			k.contracts = append(k.contracts, officialTokens[u])
		case Valid(t):
			k.contracts = append(k.contracts, t)
		default:
			return fmt.Errorf("--tokens: %q is not a known token (USDT, USDC, USDD) or a Tron contract address", t)
		}
	}
	what := []string{}
	if !cfg.NoTRX {
		what = append(what, "TRX")
	}
	if k.all {
		what = append(what, "all TRC-20 tokens")
	} else if len(k.contracts) > 0 {
		what = append(what, "TRC-20 "+strings.Join(k.contracts, ", "))
	}
	if len(what) == 0 {
		return errors.New("nothing to follow: --no-trx with --tokens none")
	}
	log.Printf("[sources] Tron via TronGrid: %s", strings.Join(what, "; "))

	queue, crawlErr := k.start()
	if crawlErr == nil && len(queue) == 0 {
		log.Printf(crawl.NothingLeft)
		return nil
	}
	if crawlErr == nil {
		crawlErr = k.run(queue)
	}
	stopped := errors.Is(crawlErr, context.Canceled)
	if crawlErr != nil && !stopped {
		return crawlErr
	}
	if stopped {
		log.Errorf("\n[!] Stopped -- saving partial results ...")
	} else {
		k.current = ""
	}
	if len(k.rows) == 0 {
		log.Printf("No transfers found anywhere in the crawl. Nothing to write.")
		return crawlErr
	}
	if cfg.LookupLabels {
		lctx := ctx
		if stopped {
			lctx = context.Background()
		}
		k.entities, _, _ = labels.Lookup(lctx, "tron", k.order, cfg.LookupLimit, cfg.Transport, log)
	}
	if cfg.Identify {
		k.identify(stopped)
	}
	if err := k.write(); err != nil {
		return err
	}
	return crawlErr
}

func (k *crawler) write() error {
	var labels map[string]crawl.Label
	if k.cfg.LabelCSV != "" {
		var err error
		if labels, err = crawl.LoadLabels(k.cfg.LabelCSV, false, k.log); err != nil {
			return err
		}
	}
	fields := append([]string{}, edgeFields...)
	rows := k.rows
	if len(labels) > 0 {
		fields = append(fields, "from_label", "to_label")
		for _, r := range rows {
			r.Set("from_label", labels[r.String("from")].Label)
			r.Set("to_label", labels[r.String("to")].Label)
		}
	}
	if err := pycsv.WriteFile(k.cfg.Out, fields, rows); err != nil {
		return err
	}
	nf := []string{"address", "role", "min_depth_seen", "received_at", "is_contract", "hub_reason", "distinct_senders", "distinct_recipients", "expanded", "last_received_at"}
	if len(labels) > 0 {
		nf = append(nf, "label", "category")
	}
	if k.cfg.LookupLabels {
		nf = append(nf, "entity_name", "entity_category", "entity_label", "entity_source")
	}
	if k.cfg.Identify {
		nf = append(nf, "contract_name", "contract_kind")
	}
	var nrows []*pycsv.Row
	hubs, done, waiting, failed := 0, 0, 0, 0
	for _, a := range k.order {
		n := k.nodes[a]
		r := pycsv.NewRow()
		var isC pycsv.Value // unknown unless asked
		if k.idDone[a] {
			_, ok := k.named[a]
			isC = ok
		}
		expanded := k.visited[a] && a != k.current && n.role != "FETCH_FAILED" // read in full: continuing skips it
		first, last := k.reached.Cells(a)
		for i, v := range []pycsv.Value{n.addr, n.role, n.depth, first, isC, n.hubReason, n.senders, n.recipients, expanded, last} {
			r.Set(nf[i], v)
		}
		if len(labels) > 0 {
			r.Set("label", labels[a].Label)
			r.Set("category", labels[a].Category)
		}
		if k.cfg.LookupLabels {
			e := k.entities[a]
			r.Set("entity_name", e.Name)
			r.Set("entity_category", e.Category)
			r.Set("entity_label", e.Label)
			r.Set("entity_source", e.Source)
		}
		if k.cfg.Identify {
			r.Set("contract_name", k.named[a][0])
			r.Set("contract_kind", k.named[a][1])
		}
		nrows = append(nrows, r)
		switch {
		case n.role == "HUB_TERMINAL":
			hubs++
		case n.role == "FETCH_FAILED":
			failed++
		case expanded:
			done++
		default:
			waiting++
		}
	}
	if err := pycsv.WriteFile(k.cfg.NodesOut, nf, nrows); err != nil {
		return err
	}
	if err := crawl.WriteUnfinished(k.cfg.NodesOut, k.current); err != nil {
		return err
	}
	inWin := 0
	for _, r := range k.rows {
		if b, _ := r.Get("in_window").(bool); b {
			inWin++
		}
	}
	k.log.Printf("Wrote %d edge rows (%d in-window) across %d discovered addresses -> %s", len(k.rows), inWin, len(k.order), k.cfg.Out)
	k.log.Printf("  expanded: %d   hub/terminal (not expanded): %d   found but not expanded: %d   could not be read: %d", done, hubs, waiting, failed)
	crawl.LimitNote(k.log, len(k.visited), k.cfg.MaxAddresses, waiting)
	k.log.Printf("Node summary -> %s", k.cfg.NodesOut)
	return nil
}

// identify asks TronGrid which addresses are contracts, and their names.
func (k *crawler) identify(stopped bool) {
	k.named, k.idDone = map[string][2]string{}, map[string]bool{}
	c := *k.c
	if stopped {
		c.ctx = context.Background()
	}
	n := 0
	for i, a := range k.order {
		if i >= 300 {
			k.log.Errorf("  [contracts] checked the first 300 addresses only")
			break
		}
		d, err := c.get("/wallet/getcontract", url.Values{"value": {a}, "visible": {"true"}})
		if err != nil {
			if c.ctx.Err() != nil {
				break
			}
			continue
		}
		k.idDone[a] = true
		if _, ok := d["contract_address"]; !ok {
			continue
		}
		name, _ := d["name"].(string)
		kind := crawl.ContractKind(name)
		if name == "" {
			name, kind = "(no name)", "CONTRACT"
		}
		k.named[a] = [2]string{name, kind}
		n++
		if kind != "CONTRACT" && kind != "TOKEN" {
			k.log.Printf("  [contracts] %s is %s (%s)", a, name, kind)
		}
	}
	k.log.Printf("  [contracts] %d contract(s) among the addresses", n)
}
