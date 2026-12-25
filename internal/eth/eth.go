// Package eth is a Go port of eth_crawler.py: it follows ETH from a seed
// address through the Etherscan V2 API with per-address time windows and
// hub/contract terminal detection, and writes the same two CSVs.
package eth

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/CesarHPMP/graph-viewer/internal/crawl"
	"github.com/CesarHPMP/graph-viewer/internal/labels"
	"github.com/CesarHPMP/graph-viewer/internal/pycsv"
)

// APIBase is the Etherscan V2 endpoint (V1 is deprecated; V2 needs chainid).
// Tests point it at a local mock server.
var APIBase = "https://api.etherscan.io/v2/api"

// Blockscout serves the same calls as Etherscan, without a key, from one
// explorer per network: OP, which Etherscan now serves only on a paid plan,
// and Celo, which both serve free (to cross-check the two). It differs in
// two ways, both handled in client: no chainid or apikey parameters, and
// contract code comes from its JSON-RPC endpoint (it has no proxy module).
// BlockscoutPro serves every Blockscout network to a free key from
// dev.blockscout.com (5 calls a second); the public explorers below allow
// about 10 calls per 12 minutes without one.
var BlockscoutPro = "https://api.blockscout.com/"

// KeylessPace is the least time between keyless Blockscout calls: the
// public explorers allow about 10 calls per 12 minutes.
var KeylessPace = 72.0

var Blockscout = map[string]string{"10": "https://explorer.optimism.io/api", "42220": "https://celo.blockscout.com/api"}

// Config holds the command-line options.
type Config struct {
	APIKey             string
	Seed               string
	Depth              int
	MaxAddresses       int
	RateSleep          float64
	Out, NodesOut      string
	Exclude            []string
	WindowDays         int64
	Direction          string // forward | backward | both
	AnchorDate         string
	StartDate          string
	NoHubDetection     bool
	HubFanoutThreshold int
	TerminalMode       string // leaf | inbound_only
	ResumeFromNodes    string
	ResumeFromEdges    string
	ResumeUnexpanded   bool
	// Transport, if set, carries every API call (the audit log uses it).
	Transport    http.RoundTripper
	ReexpandHubs bool
	LabelCSV     string
	// Beyond the Python crawler (see assets.go).
	NetworkName  string // --network: name or chain id
	Source       string // --source: etherscan or blockscout
	TokensSpec   string // --tokens: "all", symbols or contracts
	Internal     bool
	LookupLabels bool
	LookupLimit  int
	Identify     bool        // --identify-contracts
	Net          Network     // resolved from NetworkName by Run
	Tokens       TokenFilter // resolved from TokensSpec by Run
}

// Tx is one Etherscan txlist entry (all values are strings in the API).
type Tx map[string]any

func (t Tx) s(k string) string {
	switch v := t[k].(type) {
	case string:
		return v
	case nil:
		return ""
	default:
		return fmt.Sprint(v)
	}
}

// val is tx.get(k) as Python saw it: nil when the key is missing.
func (t Tx) val(k string) pycsv.Value {
	v, ok := t[k]
	if !ok || v == nil {
		return nil
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

// pyInt is int(s) for a decimal string; ok is false where Python would raise.
func pyInt(s string) (*big.Int, bool) {
	s = strings.ReplaceAll(strings.TrimSpace(s), "_", "")
	n, ok := new(big.Int).SetString(strings.TrimPrefix(s, "+"), 10)
	return n, ok
}

// weiToEth is the value in ETH as an exact decimal (None when value is not
// an integer).
func weiToEth(t Tx) pycsv.Value {
	v := "0"
	if _, ok := t["value"]; ok {
		v = t.s("value")
	}
	if n, ok := pyInt(v); ok {
		s, _ := crawl.Scale(n.String(), 18)
		return s
	}
	return nil
}

// tsOf is int(tx.get("timeStamp", "0") or 0).
func tsOf(t Tx) int64 {
	v := t.s("timeStamp")
	if v == "" {
		return 0
	}
	n, ok := pyInt(v)
	if !ok {
		return 0
	}
	return n.Int64()
}

// reverted says that a transaction failed: it moved no money.
func (t Tx) reverted() bool { return t.s("isError") == "1" }

type client struct {
	blockscout string // the network's Blockscout API, when it is the source
	chainID    string
	http       *http.Client
	key        string
	pace       crawl.Pace
	log        crawl.Log
	ctx        context.Context
}

// get asks Etherscan, retrying rate limits and failures (see crawl.Fetch).
func (c *client) get(params url.Values) (map[string]any, error) {
	base := c.blockscout
	if base == "" {
		base = APIBase
		params.Set("chainid", c.chainID)
	}
	if c.key != "" {
		params.Set("apikey", c.key)
	}
	return c.fetch("GET", base+"?"+params.Encode(), "")
}

func (c *client) fetch(method, u, body string) (map[string]any, error) {
	resp, status, err := crawl.Fetch(c.ctx, c.http, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(c.ctx, method, u, strings.NewReader(body))
		if err == nil && body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		return req, err
	}, crawl.EtherscanRateLimited, &c.pace, c.log)
	if err != nil {
		return nil, err
	}
	if status == 401 { // Blockscout's answer to a bad key: no retry can fix it
		return nil, errors.New("blockscout refused the API key")
	}
	if status != 200 {
		return nil, fmt.Errorf("%w: the explorer answered HTTP %d", crawl.ErrFetchFailed, status)
	}
	var data map[string]any
	if err := json.Unmarshal(resp, &data); err != nil {
		return nil, fmt.Errorf("%w: unreadable answer: %v", crawl.ErrFetchFailed, err)
	}
	// These fail every call alike: stop the crawl, not one address.
	if r := fmt.Sprint(data["result"]); data["status"] == "0" {
		flat := strings.ToLower(strings.ReplaceAll(r, " ", ""))
		for text, why := range refusals {
			if strings.Contains(flat, text) {
				return nil, fmt.Errorf("%s: %s", why, r)
			}
		}
	}
	return data, nil
}

// refusals are Etherscan answers that no retry can fix, by their text
// without spaces. Since Nov 2025 BNB Smart Chain, Base, OP and Avalanche
// need a paid plan.
var refusals = map[string]string{
	"apikey":                      "etherscan refused the API key",
	"freeapiaccessisnotsupported": "etherscan serves this network only on a paid plan (pago no Etherscan); for optimism and celo use --source blockscout",
	"unsupportedchainid":          "etherscan doesn't support this network",
	"freeapilimitreached":         "etherscan's daily limit for free keys on this network is used up",
}

// code is the address's contract code, "0x" for a plain wallet. A failed
// lookup is an error, never read as "a wallet".
func (c *client) code(address string) (string, error) {
	var data map[string]any
	var err error
	if c.blockscout != "" {
		rpc := c.blockscout + "/eth-rpc"
		if c.key != "" { // the Pro API's JSON-RPC endpoint
			rpc = strings.TrimSuffix(c.blockscout, "api") + "json-rpc?apikey=" + url.QueryEscape(c.key)
		}
		data, err = c.fetch("POST", rpc, `{"jsonrpc":"2.0","method":"eth_getCode","params":["`+address+`","latest"],"id":1}`)
	} else {
		data, err = c.get(url.Values{"module": {"proxy"}, "action": {"eth_getCode"}, "address": {address}, "tag": {"latest"}})
	}
	if err != nil {
		return "", err
	}
	code, _ := data["result"].(string)
	if !strings.HasPrefix(code, "0x") {
		return "", fmt.Errorf("%w: no contract code in the answer: %v", crawl.ErrFetchFailed, data)
	}
	return code, nil
}

type hubResult struct {
	isHub        bool
	reason       string
	isContract   pycsv.Value // nil | bool
	dSend, dRecv pycsv.Value // nil | int64
	fanoutTxs    []Tx
	fetched      bool // fanoutTxs is a real fetched list (Python: not None)
}

// Node is one row of the nodes CSV.
type Node struct {
	Address            string
	Role               string
	MinDepth           int64
	IsContract         pycsv.Value
	HubReason          string
	DistinctSenders    pycsv.Value
	DistinctRecipients pycsv.Value
}

type frontierItem struct {
	addr        string
	role        string
	depth, base int64 // it is queued at depth, plus base in the files
}

type queued struct {
	addr   string
	depth  int64
	txs    []Tx
	hasTxs bool
	base   int64 // depth offset of the frontier entry this came from
}

type crawler struct {
	cfg         Config
	c           *client
	log         crawl.Log
	visited     map[string]bool
	visitedN    int
	codeCache   map[string]string
	hubCache    map[string]hubResult
	inboundDone map[string]bool
	rows        []*pycsv.Row
	nodes       map[string]*Node
	reached     crawl.Spans     // when the followed money reached each address
	expanded    map[string]bool // addresses whose transactions were read and listed
	nodeOrder   []string
	depthOffset int64
	unfinished  string // address being expanded when the run was stopped
	exclude     map[string]bool
	entities    map[string]labels.Entity
	contracts   map[string][2]string // address -> verified name, kind
}

func (k *crawler) visit(a string) {
	if !k.visited[a] {
		k.visited[a] = true
		k.visitedN++
	}
}

func (k *crawler) unvisit(a string) {
	if k.visited[a] {
		delete(k.visited, a)
		k.visitedN--
	}
}

func (k *crawler) recordNode(addr, role string, depth int64, isContract pycsv.Value, hubReason string, dSend, dRecv pycsv.Value) {
	abs := depth + k.depthOffset
	n, ok := k.nodes[addr]
	if !ok {
		k.nodes[addr] = &Node{addr, role, abs, isContract, hubReason, dSend, dRecv}
		k.nodeOrder = append(k.nodeOrder, addr)
		return
	}
	if abs < n.MinDepth {
		n.MinDepth = abs
	}
	if role == "HUB_TERMINAL" {
		n.Role = "HUB_TERMINAL"
	} else if n.Role == "HUB_TERMINAL" && k.cfg.ReexpandHubs {
		n.Role = role
	}
	if hubReason != "" {
		n.HubReason = hubReason
	} else if k.cfg.ReexpandHubs && role != "HUB_TERMINAL" {
		n.HubReason = ""
	}
	if isContract != nil {
		n.IsContract = isContract
	}
	if dSend != nil {
		n.DistinctSenders = dSend
	}
	if dRecv != nil {
		n.DistinctRecipients = dRecv
	}
}

// fetchFailed records an address whose lookups failed through every retry:
// FETCH_FAILED, so it is never read as having no transactions, and resuming
// the crawl tries it again.
func (k *crawler) fetchFailed(addr string, depth int64, err error) {
	k.log.Errorf("  [!] giving up on %s after repeated failures: %v", addr, err)
	k.recordNode(addr, "FETCH_FAILED", depth, nil, "", nil, nil)
	k.nodes[addr].Role = "FETCH_FAILED"
}

func (k *crawler) classifyHub(addr string) (hubResult, error) {
	if k.cfg.NoHubDetection {
		return hubResult{}, nil
	}
	if r, ok := k.hubCache[addr]; ok {
		return r, nil
	}
	code, ok := k.codeCache[addr]
	if !ok {
		var err error
		code, err = k.c.code(addr)
		if err != nil {
			return hubResult{}, err
		}
		k.codeCache[addr] = code
	}
	if code != "0x" && code != "0x0" {
		r := hubResult{isHub: true, reason: "contract", isContract: true}
		k.hubCache[addr] = r
		return r, nil
	}
	txs, truncated, err := k.history(addr)
	if err != nil {
		return hubResult{}, err
	}
	senders, recipients := map[string]bool{}, map[string]bool{}
	for _, t := range txs {
		from, to := strings.ToLower(t.s("from")), strings.ToLower(t.s("to"))
		if to == addr {
			senders[from] = true
		}
		if from == addr {
			recipients[to] = true
		}
	}
	delete(senders, "")
	delete(recipients, "")
	th := k.cfg.HubFanoutThreshold
	r := hubResult{isContract: false, dSend: int64(len(senders)), dRecv: int64(len(recipients)), fanoutTxs: txs, fetched: true}
	if len(senders) > th || len(recipients) > th {
		r.isHub, r.reason = true, "high_fanout_eoa"
	} else if truncated { // more than Etherscan lists: too busy to expand, as in the BTC crawler
		r.isHub, r.reason = true, "history_possibly_truncated"
	}
	k.hubCache[addr] = r
	return r, nil
}

func (k *crawler) logHubInbound(addr, reason string, h hubResult, discoveringHash string, depthForRow int64) error {
	if k.inboundDone[addr] {
		return nil
	}
	k.inboundDone[addr] = true
	txs := h.fanoutTxs
	if !h.fetched {
		var err error
		if txs, _, err = k.history(addr); err != nil {
			return err
		}
	}
	for _, t := range txs {
		from, to := strings.ToLower(t.s("from")), strings.ToLower(t.s("to"))
		if to != addr || t.s("hash") == discoveringHash {
			continue
		}
		ts := tsOf(t)
		dt := ""
		if ts != 0 {
			dt = crawl.UTC(ts)
		}
		r := edgeRow(t, ts, dt, from, to, addr, nil, nil, nil, depthForRow, nil, "hub_inbound_only", true, reason)
		addExtra(r, t, k.cfg.Net)
		k.rows = append(k.rows, r)
	}
	return nil
}

var edgeFields = []string{"tx_hash", "block", "timestamp", "datetime_utc", "from", "to", "value_eth", "gas_used", "is_error", "method_id", "function_name", "node_address", "node_received_at", "node_window_low", "node_window_high", "discovered_from_node_depth", "in_window", "edge_relation", "target_is_hub", "target_hub_reason"}

func edgeRow(t Tx, ts int64, dt, from, to, node string, recv, lo, hi pycsv.Value, depth int64, inWindow pycsv.Value, relation string, isHub bool, hubReason string) *pycsv.Row {
	r := pycsv.NewRow()
	fn := t.val("functionName")
	if fn == nil {
		fn = ""
	}
	method := t.val("methodId")
	if m, ok := method.(string); ok && m != "" && !strings.HasPrefix(m, "0x") {
		method = "0x" + m // Blockscout leaves the prefix out on token transfers
	}
	vals := []pycsv.Value{t.val("hash"), t.val("blockNumber"), ts, dt, from, to, weiToEth(t), t.val("gasUsed"), t.val("isError"), method, fn, node, recv, lo, hi, depth, inWindow, relation, isHub, hubReason}
	for i, f := range edgeFields {
		r.Set(f, vals[i])
	}
	return r
}

// next lists the addresses to follow from addr through one transaction.
func (k *crawler) next(addr string, t Tx) []string {
	if t.reverted() {
		return nil
	}
	from, to := strings.ToLower(t.s("from")), strings.ToLower(t.s("to"))
	var out []string
	if k.cfg.Direction != "backward" && from == addr {
		out = append(out, to)
	}
	if k.cfg.Direction != "forward" && to == addr {
		out = append(out, from)
	}
	return out
}

func (k *crawler) run(frontier []frontierItem) (err error) {
	// When the run ends halfway through an address, remember it: the
	// partial result is still saved, and --resume-unexpanded expands it again.
	current := ""
	defer func() {
		if current != "" && err != nil {
			k.unfinished = current
		}
	}()
	seed := strings.ToLower(k.cfg.Seed)
	var queue []queued
	recheck := map[string]bool{} // continued addresses that were a hub, or whose check may never have been answered
	if frontier == nil {
		k.log.Printf("[seed] fetching transactions for %s ...", seed)
		txs, truncated, err := k.history(seed)
		if err != nil {
			return fmt.Errorf("the seed's transactions could not be fetched: %w", err)
		}
		var in, out []int64
		for _, t := range txs {
			switch ts := tsOf(t); {
			case ts == 0 || t.reverted():
			case strings.ToLower(t.s("from")) == seed:
				out = append(out, ts)
			case strings.ToLower(t.s("to")) == seed:
				in = append(in, ts)
			}
		}
		if k.reached[seed], err = crawl.SeedSpan(k.cfg.AnchorDate, k.cfg.StartDate, k.cfg.Direction, k.cfg.WindowDays, in, out, k.log); err != nil {
			return err
		}
		k.recordNode(seed, "SEED", 0, nil, map[bool]string{true: "history_possibly_truncated"}[truncated], nil, nil)
		queue = append(queue, queued{seed, 0, txs, true, 0})
	} else {
		k.log.Printf("[resume] re-queuing %d frontier address(es)\n", len(frontier))
		for _, f := range frontier {
			a := strings.ToLower(f.addr)
			if f.role == "HUB_TERMINAL" && !k.cfg.ReexpandHubs {
				k.log.Printf("  [skip] %s is a frozen HUB_TERMINAL, not re-queuing (use --reexpand-hubs to override)", a)
				continue
			}
			k.unvisit(a)
			if f.role == "HUB_TERMINAL" || f.role == "FETCH_FAILED" {
				recheck[a] = true
			}
			queue = append(queue, queued{a, f.depth, nil, false, f.base})
		}
	}

	for len(queue) > 0 && k.visitedN < k.cfg.MaxAddresses {
		q := queue[0]
		queue = queue[1:]
		addr, depth := q.addr, q.depth
		k.depthOffset = q.base
		current = ""
		if k.visited[addr] || k.exclude[addr] {
			continue
		}
		k.visit(addr)
		current = addr

		if recheck[addr] {
			delete(k.hubCache, addr)
			h, err := k.classifyHub(addr)
			if errors.Is(err, crawl.ErrFetchFailed) {
				k.fetchFailed(addr, depth, err)
				continue
			} else if err != nil {
				return err
			}
			if h.isHub {
				k.log.Printf("  [recheck] %s is a hub (reason=%s), not expanding", addr, h.reason)
				k.recordNode(addr, "HUB_TERMINAL", depth, h.isContract, h.reason, h.dSend, h.dRecv)
				continue
			}
			k.log.Printf("  [recheck] %s is not a hub, expanding", addr)
			k.recordNode(addr, "PATH", depth, h.isContract, "", h.dSend, h.dRecv)
			k.nodes[addr].Role = "PATH"
			if !q.hasTxs && h.fetched {
				q.txs, q.hasTxs = h.fanoutTxs, true
			}
		}

		recv := k.reached[addr].First
		lo, hi := k.reached[addr].Window(k.cfg.Direction, k.cfg.WindowDays)
		k.log.Printf("[depth %d] %s  received_at=%s  window=[%s .. %s]  (%d/%d visited)",
			depth, addr, crawl.ISO(recv), crawl.ISO(lo), crawl.ISO(hi), k.visitedN, k.cfg.MaxAddresses)

		txs := q.txs
		if !q.hasTxs {
			var err error
			var truncated bool
			if txs, truncated, err = k.history(addr); errors.Is(err, crawl.ErrFetchFailed) {
				k.fetchFailed(addr, depth, err)
				continue
			} else if err != nil {
				return err
			}
			if truncated {
				k.nodes[addr].HubReason = "history_possibly_truncated"
			}
		}

		k.expanded[addr] = true
		follow := func(ts int64) bool { return ts != 0 && lo <= ts && ts <= hi && depth < int64(k.cfg.Depth) }
		for _, t := range txs {
			for _, a := range k.next(addr, t) {
				if follow(tsOf(t)) && !k.visited[a] {
					k.reached.Add(a, tsOf(t))
				}
			}
		}
		for _, t := range txs {
			from, to := strings.ToLower(t.s("from")), strings.ToLower(t.s("to"))
			ts := tsOf(t)
			inWin := ts != 0 && lo <= ts && ts <= hi
			dt := ""
			if ts != 0 {
				dt = crawl.UTC(ts)
			}
			row := edgeRow(t, ts, dt, from, to, addr, recv, lo, hi, depth+k.depthOffset, inWin, "expansion", false, "")
			addExtra(row, t, k.cfg.Net)
			k.rows = append(k.rows, row)
			if !follow(ts) {
				continue
			}
			for _, newAddr := range k.next(addr, t) {
				if newAddr == "" || k.visited[newAddr] || k.exclude[newAddr] || k.nodes[newAddr] != nil && k.nodes[newAddr].Role == "FETCH_FAILED" {
					continue
				}
				h, err := k.classifyHub(newAddr)
				if errors.Is(err, crawl.ErrFetchFailed) {
					k.fetchFailed(newAddr, depth+1, err)
					continue
				} else if err != nil {
					return err
				}
				if h.isHub {
					row.Set("target_is_hub", true)
					row.Set("target_hub_reason", h.reason)
					k.recordNode(newAddr, "HUB_TERMINAL", depth+1, h.isContract, h.reason, h.dSend, h.dRecv)
					if k.cfg.TerminalMode == "inbound_only" {
						if err := k.logHubInbound(newAddr, h.reason, h, t.s("hash"), depth+1+k.depthOffset); err != nil {
							return err
						}
					}
					continue
				}
				k.recordNode(newAddr, "PATH", depth+1, h.isContract, "", h.dSend, h.dRecv)
				queue = append(queue, queued{newAddr, depth + 1, nil, false, q.base})
			}
		}
	}
	return nil
}

// ---- resume ---------------------------------------------------------------

func parseBoolV(v string) pycsv.Value {
	if v == "" || v == "None" {
		return nil
	}
	return v == "True" || v == "true" || v == "1"
}

func (k *crawler) loadResume() ([]frontierItem, error) {
	_, nrows, err := pycsv.ReadFile(k.cfg.ResumeFromNodes)
	if err != nil {
		return nil, err
	}
	for _, r := range nrows {
		a := strings.ToLower(r.String("address"))
		depth, _ := crawl.ParseInt(r.String("min_depth_seen")).(int64)
		if _, seen := k.nodes[a]; !seen {
			k.nodeOrder = append(k.nodeOrder, a)
		}
		k.reached.Load(a, r)
		k.nodes[a] = &Node{a, r.String("role"), depth, parseBoolV(r.String("is_contract")),
			r.String("hub_reason"), crawl.ParseInt(r.String("distinct_senders")), crawl.ParseInt(r.String("distinct_recipients"))}
	}
	_, erows, err := pycsv.ReadFile(k.cfg.ResumeFromEdges)
	if err != nil {
		return nil, err
	}
	for _, r := range erows {
		if n := cmp.Or(r.String("network"), Networks[0].Name); n != k.cfg.Net.Name { // plain Ethereum crawls don't name it
			return nil, fmt.Errorf("the crawl to continue has transactions on %s, not %s: choose that network to continue it", n, k.cfg.Net.Name)
		}
		ts := int64(0)
		if s := r.String("timestamp"); s != "" {
			ts, _ = crawl.ParseInt(s).(int64)
		}
		r.Set("timestamp", ts)
		for _, c := range []string{"node_received_at", "node_window_low", "node_window_high", "discovered_from_node_depth"} {
			if s := r.String(c); s != "" {
				r.Set(c, crawl.ParseInt(s))
			} else {
				r.Set(c, nil)
			}
		}
		switch r.String("in_window") {
		case "True":
			r.Set("in_window", true)
		case "False":
			r.Set("in_window", false)
		default:
			r.Set("in_window", nil)
		}
		r.Set("target_is_hub", r.String("target_is_hub") == "True")
		if s := strings.TrimSpace(r.String("value_eth")); s != "" && s != "None" {
			if _, err := strconv.ParseFloat(s, 64); err == nil {
				r.Set("value_eth", s) // kept as written: exact
			} else {
				r.Set("value_eth", nil)
			}
		} else {
			r.Set("value_eth", nil)
		}
		k.rows = append(k.rows, r)
	}
	for _, a := range k.nodeOrder {
		k.visit(a)
	}
	if len(k.nodes) == 0 {
		return []frontierItem{}, nil
	}
	if k.cfg.ResumeUnexpanded {
		return k.unexpandedFrontier(func(r *pycsv.Row) bool { return r.String("edge_relation") == "expansion" }), nil
	}
	var deepest int64 = -1 << 62
	for _, n := range k.nodes {
		if n.MinDepth > deepest {
			deepest = n.MinDepth
		}
	}
	frontier := []frontierItem{}
	for _, a := range k.nodeOrder {
		n := k.nodes[a]
		if n.MinDepth == deepest {
			frontier = append(frontier, frontierItem{n.Address, n.Role, 0, deepest})
		}
	}
	k.depthOffset = deepest
	return frontier, nil
}

// ---- entry point ----------------------------------------------------------

// Run performs a crawl and writes both CSVs. A stopped context or an error in
// mid-crawl still writes whatever was collected so far, and is returned.
func Run(ctx context.Context, cfg Config, log crawl.Log) error {
	isResume := cfg.ResumeFromNodes != "" && cfg.ResumeFromEdges != ""
	if (cfg.ResumeFromNodes != "" || cfg.ResumeFromEdges != "") && !isResume {
		return errors.New("--resume-from-nodes and --resume-from-edges must be given together")
	}
	if !isResume && cfg.Seed == "" {
		return errors.New("--seed is required for a fresh run (or pass --resume-from-nodes/--resume-from-edges to resume)")
	}
	var err error
	if cfg.Net, err = FindNetwork(cfg.NetworkName); err != nil {
		return err
	}
	if cfg.Tokens, err = ParseTokens(cfg.TokensSpec, cfg.Net); err != nil {
		return err
	}
	blockscout := Blockscout[cfg.Net.ID]
	switch {
	case cfg.Source != "blockscout":
		blockscout = ""
		if cfg.APIKey == "" {
			return errors.New("--api-key is required with Etherscan (or use --source blockscout where it is offered)")
		}
	case blockscout == "":
		return fmt.Errorf("blockscout isn't offered for %s: only optimism and celo", cfg.Net.Name)
	case cfg.APIKey != "":
		blockscout = BlockscoutPro + cfg.Net.ID + "/api"
		log.Printf("[source] Blockscout Pro API with your key: %s", blockscout)
	default:
		cfg.RateSleep = max(cfg.RateSleep, KeylessPace)
		log.Printf("[source] Blockscout without a key: %s, one call every %g s, so this is slow (a free key from dev.blockscout.com allows 5 a second)", blockscout, cfg.RateSleep)
	}
	if cfg.Net.ID != "1" || cfg.Tokens.on() || cfg.Internal {
		what := []string{"network " + cfg.Net.Name + " (chain " + cfg.Net.ID + ")"}
		if cfg.Tokens.All {
			what = append(what, "all ERC-20 tokens")
		} else if len(cfg.Tokens.Contracts) > 0 {
			what = append(what, "ERC-20 tokens "+strings.Join(cfg.Tokens.Contracts, ", "))
		}
		if cfg.Internal {
			what = append(what, "internal transfers")
		}
		log.Printf("[sources] %s", strings.Join(what, "; "))
	}
	for _, symbol := range cfg.Tokens.Unfollowed {
		log.Errorf("  [!] %s is NOT followed: its issuer lists no contract on %s. To follow a token of that name, give its contract address in --tokens", symbol, cfg.Net.Name)
	}
	k := &crawler{
		cfg: cfg, log: log,
		c:       &client{blockscout: blockscout, chainID: cfg.Net.ID, http: &http.Client{Timeout: 15 * time.Second, Transport: cfg.Transport}, key: cfg.APIKey, pace: crawl.Pace{Sleep: cfg.RateSleep, Floor: cfg.RateSleep, Max: 4}, log: log, ctx: ctx},
		visited: map[string]bool{}, codeCache: map[string]string{}, hubCache: map[string]hubResult{},
		inboundDone: map[string]bool{}, nodes: map[string]*Node{}, reached: crawl.Spans{}, expanded: map[string]bool{}, exclude: map[string]bool{},
	}
	for _, a := range cfg.Exclude {
		k.exclude[strings.ToLower(a)] = true
	}
	var frontier []frontierItem
	if isResume {
		log.Printf("[resume] loading previous run from %s / %s ...", cfg.ResumeFromNodes, cfg.ResumeFromEdges)
		var err error
		if frontier, err = k.loadResume(); err != nil {
			return err
		}
		log.Printf("[resume] loaded %d addresses, %d edge rows. Previous deepest frontier = depth %d (%d address(es)).",
			len(k.nodes), len(k.rows), k.depthOffset, len(frontier))
		if len(k.nodes) >= cfg.MaxAddresses {
			log.Errorf("  [!] WARNING: previous run already discovered %d addresses, >= --max-addresses %d. Since the cap is shared across runs, this resume may expand little or nothing -- raise --max-addresses to continue.", len(k.nodes), cfg.MaxAddresses)
		}
		log.Printf("")
		if len(frontier) == 0 {
			log.Printf(crawl.NothingLeft)
			return nil
		}
		if cfg.Seed == "" {
			k.cfg.Seed = frontier[0].addr
		}
		k.cfg.AnchorDate, k.cfg.StartDate = "", ""
	}
	crawlErr := k.run(frontier)
	stopped := errors.Is(crawlErr, context.Canceled) || errors.Is(crawlErr, context.DeadlineExceeded)
	if crawlErr != nil && !stopped && len(k.rows) == 0 {
		return crawlErr
	}
	if crawlErr != nil {
		log.Errorf("\n[!] Stopped -- saving partial results ...")
	}
	if len(k.rows) == 0 {
		log.Printf("No transactions found anywhere in the crawl. Nothing to write.")
		return crawlErr
	}
	if cfg.LookupLabels {
		lctx := ctx
		if stopped {
			lctx = context.Background()
		}
		if cfg.Net.ID != "1" {
			log.Errorf("  [labels] CryptoLabel covers Ethereum mainnet only; no lookups on %s", cfg.Net.Name)
		} else {
			k.entities, _, _ = labels.Lookup(lctx, "ethereum", k.nodeOrder, cfg.LookupLimit, cfg.Transport, log)
		}
	}
	if cfg.Identify && (crawlErr == nil || stopped) { // after a refused key, every answer would read as "not verified"
		k.identify(stopped)
	}
	if err := k.write(); err != nil {
		return err
	}
	return crawlErr
}

// identify asks Etherscan for the verified name of each contract node and
// classifies it. Proxies are followed to their implementation's name.
func (k *crawler) identify(stopped bool) {
	k.contracts = map[string][2]string{}
	c := *k.c
	if stopped {
		c.ctx = context.Background()
	}
	name := func(addr string) (string, string, error) {
		data, err := c.get(url.Values{"module": {"contract"}, "action": {"getsourcecode"}, "address": {addr}})
		if err != nil {
			return "", "", err
		}
		res, _ := data["result"].([]any)
		if data["status"] != "1" || len(res) == 0 {
			return "", "", fmt.Errorf("the explorer answered %v", data["result"])
		}
		m, _ := res[0].(map[string]any)
		n, _ := m["ContractName"].(string)
		impl, _ := m["Implementation"].(string)
		return n, impl, nil
	}
	n := 0
	for _, a := range k.nodeOrder {
		if b, _ := k.nodes[a].IsContract.(bool); !b {
			continue
		}
		nm, impl, err := name(a)
		if err == nil && impl != "" && !strings.EqualFold(impl, a) {
			var in string
			if in, _, err = name(impl); in != "" {
				nm = in
			}
		}
		if err != nil { // left without a name, so it stays an open lead
			k.log.Errorf("  [contracts] %s not checked: %v", a, err)
			continue
		}
		if nm == "" {
			nm = "(not verified)"
			k.contracts[a] = [2]string{nm, "CONTRACT"}
		} else {
			k.contracts[a] = [2]string{nm, crawl.ContractKind(nm)}
		}
		n++
		if kd := k.contracts[a][1]; kd != "CONTRACT" && kd != "TOKEN" {
			k.log.Printf("  [contracts] %s is %s (%s)", a, nm, kd)
		}
	}
	k.log.Printf("  [contracts] identified %d contract(s)", n)
}

func (k *crawler) write() error {
	cfg, log := k.cfg, k.log
	var labels map[string]crawl.Label
	if cfg.LabelCSV != "" {
		var err error
		if labels, err = crawl.LoadLabels(cfg.LabelCSV, true, log); err != nil {
			return err
		}
		matched := 0
		for _, a := range k.nodeOrder {
			if _, ok := labels[a]; ok {
				matched++
			}
		}
		log.Printf("[labels] loaded %d labeled address(es) from %s (%d match discovered nodes)", len(labels), cfg.LabelCSV, matched)
	}
	fields := append([]string(nil), k.rows[0].Keys...)
	rows := k.rows
	if len(labels) > 0 {
		fields = append(fields, "from_label", "to_label")
		rows = make([]*pycsv.Row, len(k.rows))
		for i, r := range k.rows {
			c := r.Clone()
			c.Set("from_label", labels[r.String("from")].Label)
			c.Set("to_label", labels[r.String("to")].Label)
			rows[i] = c
		}
	}
	if err := pycsv.WriteFile(cfg.Out, fields, rows); err != nil {
		return err
	}
	nodeFields := []string{"address", "role", "min_depth_seen", "received_at", "is_contract", "hub_reason", "distinct_senders", "distinct_recipients", "last_received_at"}
	if len(labels) > 0 {
		nodeFields = append(nodeFields, "label", "category")
	}
	if cfg.LookupLabels {
		nodeFields = append(nodeFields, "entity_name", "entity_category", "entity_label", "entity_source")
	}
	if cfg.Identify {
		nodeFields = append(nodeFields, "contract_name", "contract_kind")
	}
	nrows := make([]*pycsv.Row, 0, len(k.nodeOrder))
	for _, r := range k.rows { // those of an earlier run, when continuing one
		k.expanded[r.String("node_address")] = true
	}
	inWin, hubs, expanded, waiting, failed := 0, 0, 0, 0, 0
	for _, a := range k.nodeOrder {
		n := k.nodes[a]
		r := pycsv.NewRow()
		first, last := k.reached.Cells(a)
		for i, v := range []pycsv.Value{n.Address, n.Role, n.MinDepth, first, n.IsContract, n.HubReason, n.DistinctSenders, n.DistinctRecipients, last} {
			r.Set(nodeFields[i], v)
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
			r.Set("contract_name", k.contracts[a][0])
			r.Set("contract_kind", k.contracts[a][1])
		}
		nrows = append(nrows, r)
		switch n.Role {
		case "HUB_TERMINAL":
			hubs++
		case "PATH", "SEED":
			if k.expanded[a] {
				expanded++
			} else {
				waiting++
			}
		case "FETCH_FAILED":
			failed++
		}
	}
	if err := pycsv.WriteFile(cfg.NodesOut, nodeFields, nrows); err != nil {
		return err
	}
	if err := crawl.WriteUnfinished(cfg.NodesOut, k.unfinished); err != nil {
		return err
	}
	for _, r := range k.rows {
		if b, _ := r.Get("in_window").(bool); b {
			inWin++
		}
	}
	log.Printf("\nWrote %d edge rows (%d in-window) across %d discovered addresses -> %s", len(k.rows), inWin, len(k.nodes), cfg.Out)
	log.Printf("  expanded (PATH/SEED): %d   hub/terminal (not expanded): %d   found but not expanded: %d", expanded, hubs, waiting)
	crawl.LimitNote(log, k.visitedN, cfg.MaxAddresses, waiting)
	log.Printf("Node summary -> %s", cfg.NodesOut)
	if failed > 0 {
		log.Errorf("  [!] %d address(es) could not be fetched after retries -- see role=FETCH_FAILED in %s. These were NOT treated as having zero transactions; resume the crawl (--resume-from-nodes/--resume-from-edges) to retry them.", failed, cfg.NodesOut)
	}
	flags := crawl.FlagBotLike(k.rows, "timestamp")
	if len(flags) > 0 {
		log.Printf("\n--- Addresses with unusually regular send timing, in-window only (manual review suggested) ---")
		for _, f := range flags {
			log.Printf("%s: %s", f.Addr, f)
		}
	} else {
		log.Printf("\nNo strongly regular timing patterns detected in this crawl.")
	}
	return nil
}

// Options describes the command-line flags, matching eth_crawler.py.
var Options = []crawl.Opt{
	{Name: "--api-key", Kind: "str", Help: "Etherscan API key; with --source blockscout, an optional free Blockscout key (dev.blockscout.com)"},
	{Name: "--seed", Kind: "str", Help: "Seed ETH address (required for a fresh run)"},
	{Name: "--depth", Kind: "int", Default: 3, Help: "Max hops outward from the depth-0 frontier"},
	{Name: "--max-addresses", Kind: "int", Default: 150, Help: "Cap on total distinct addresses visited"},
	{Name: "--rate-sleep", Kind: "float", Default: 0.25, Help: "Seconds between API calls"},
	{Name: "--out", Kind: "str", Default: "eth_graph.csv", Help: "Output edges CSV path"},
	{Name: "--nodes-out", Kind: "str", Default: "eth_nodes_out.csv", Help: "Output nodes CSV path"},
	{Name: "--exclude", Kind: "list", Help: "Addresses to exclude from expansion"},
	{Name: "--window-days", Kind: "int", Default: 270, Help: "Window size in days (default ~9 months)"},
	{Name: "--direction", Kind: "str", Default: "forward", Choices: []string{"forward", "backward", "both"}},
	{Name: "--anchor-date", Kind: "str", Help: "YYYY-MM-DD: exact override for the seed's received_at"},
	{Name: "--start-date", Kind: "str", Help: "YYYY-MM-DD: start at the seed's first incoming tx on/after this date"},
	{Name: "--no-hub-detection", Kind: "flag", Help: "Disable contract/fanout hub detection"},
	{Name: "--hub-fanout-threshold", Kind: "int", Default: 50},
	{Name: "--terminal-mode", Kind: "str", Default: "leaf", Choices: []string{"leaf", "inbound_only"}},
	{Name: "--resume-from-nodes", Kind: "str"},
	{Name: "--resume-from-edges", Kind: "str"},
	{Name: "--resume-unexpanded", Kind: "flag", Help: "On resume, continue from every address the earlier run found but did not expand (e.g. after stopping it), not just its deepest level. --depth still counts from the seed"},
	{Name: "--reexpand-hubs", Kind: "flag"},
	{Name: "--label-csv", Kind: "str", Help: "CSV with address,label[,category] columns"},
	{Name: "--source", Kind: "str", Default: "etherscan", Choices: []string{"etherscan", "blockscout"}, Help: "Where to read the network: Etherscan (needs --api-key) or Blockscout (optimism and celo; a free key is optional but far faster)"},
	{Name: "--network", Kind: "str", Default: "ethereum", Help: "EVM network to crawl through Etherscan: ethereum, polygon, arbitrum, linea, celo; bsc, base, optimism and avalanche need a paid Etherscan plan (optimism and celo also work keyless with --source blockscout); or a chain id"},
	{Name: "--tokens", Kind: "list", Help: "Also follow ERC-20 transfers: 'all', or tokens by symbol (USDT USDC DAI WETH, BRZ BRLA BRL1; official contracts only) or contract address"},
	{Name: "--internal", Kind: "flag", Help: "Also follow internal transfers (value moved by contracts)"},
	{Name: "--identify-contracts", Kind: "flag", Help: "After the crawl, ask Etherscan for the verified name of every contract found and classify it as SWAP (router, DEX), BRIDGE (funds leave for another chain), MIXER, TOKEN or CONTRACT; adds contract_name and contract_kind to the nodes file"},
	{Name: "--lookup-labels", Kind: "flag", Help: "After the crawl, look the addresses up in CryptoLabel's free database of known owners (exchanges, services…). This sends the addresses to cryptolabel.io; 1,000 lookups a day without a key (GV_CRYPTOLABEL_KEY)"},
	{Name: "--lookup-limit", Kind: "int", Default: 200, Help: "Most addresses to look up with --lookup-labels"},
	{Name: "--audit", Kind: "str", Help: "Folder for a forensic audit log: a hash-chained record of every step and API call, the raw responses, and SHA-256 of every input and output file"},
	{Name: "--no-evidence", Kind: "flag", Help: "With --audit, record the hash of each API response but don't keep the response itself"},
	{Name: "--ots", Kind: "flag", Help: "With --audit, anchor the log's final hash in Bitcoin with OpenTimestamps (free; complete after a few hours, run verify --online then)"},
	{Name: "--tsa", Kind: "str", Help: "With --audit, get an RFC 3161 timestamp of the log's final hash from this authority URL (in Brazil, an ICP-Brasil ACT; 'freetsa' for the free test service). Credentials, if needed, come from GV_TSA_USER and GV_TSA_PASSWORD"},
}

// ConfigFrom converts parsed arguments into a Config.
func ConfigFrom(a crawl.Args) Config {
	return Config{
		APIKey: a.Str("--api-key"), Seed: a.Str("--seed"), Depth: a.Int("--depth"), MaxAddresses: a.Int("--max-addresses"),
		RateSleep: a.Float("--rate-sleep"), Out: a.Str("--out"), NodesOut: a.Str("--nodes-out"), Exclude: a.List("--exclude"),
		WindowDays: int64(a.Int("--window-days")), Direction: a.Str("--direction"), AnchorDate: a.Str("--anchor-date"),
		StartDate: a.Str("--start-date"), NoHubDetection: a.Flag("--no-hub-detection"), HubFanoutThreshold: a.Int("--hub-fanout-threshold"),
		TerminalMode: a.Str("--terminal-mode"), ResumeFromNodes: a.Str("--resume-from-nodes"), ResumeFromEdges: a.Str("--resume-from-edges"), ResumeUnexpanded: a.Flag("--resume-unexpanded"),
		ReexpandHubs: a.Flag("--reexpand-hubs"), LabelCSV: a.Str("--label-csv"),
		NetworkName: a.Str("--network"), Source: a.Str("--source"), TokensSpec: strings.Join(a.List("--tokens"), ","), Internal: a.Flag("--internal"),
		LookupLabels: a.Flag("--lookup-labels"), LookupLimit: a.Int("--lookup-limit"), Identify: a.Flag("--identify-contracts"),
	}
}

// unexpandedFrontier is the --resume-unexpanded frontier: every address the
// earlier run found but never expanded (for example because it was stopped or
// hit --max-addresses), each continuing from its own depth. Hubs stay frozen;
// addresses that failed to fetch are retried.
func (k *crawler) unexpandedFrontier(isExpansion func(*pycsv.Row) bool) []frontierItem {
	// An address the earlier run was stopped in the middle of is expanded
	// again from scratch, so its partial rows go.
	// Addresses only that one had found are forgotten too: expanding it
	// again finds them, as an uninterrupted run would have.
	unfinished := crawl.ReadUnfinished(k.cfg.ResumeFromNodes)
	if _, known := k.nodes[unfinished]; unfinished != "" && known {
		kept := k.rows[:0]
		found, stillSeen := map[string]bool{}, map[string]bool{}
		for _, r := range k.rows {
			if isExpansion(r) && r.String("node_address") == unfinished {
				found[r.String("from")], found[r.String("to")] = true, true
				continue
			}
			kept = append(kept, r)
			stillSeen[r.String("from")], stillSeen[r.String("to")] = true, true
		}
		k.rows = kept
		order := k.nodeOrder[:0]
		for _, a := range k.nodeOrder {
			if a != unfinished && found[a] && !stillSeen[a] {
				delete(k.nodes, a)
				if k.visited[a] {
					delete(k.visited, a)
					k.visitedN--
				}
				continue
			}
			order = append(order, a)
		}
		k.nodeOrder = order
	}
	expanded := map[string]bool{}
	for _, r := range k.rows {
		if isExpansion(r) {
			expanded[r.String("node_address")] = true
		}
	}
	frontier := []frontierItem{}
	k.depthOffset = -1
	for _, a := range k.nodeOrder {
		n := k.nodes[a]
		if expanded[a] || n.Role == "HUB_TERMINAL" {
			continue
		}
		frontier = append(frontier, frontierItem{a, n.Role, n.MinDepth, 0})
		if k.depthOffset < 0 || n.MinDepth < k.depthOffset {
			k.depthOffset = n.MinDepth
		}
	}
	if k.depthOffset < 0 {
		k.depthOffset = 0
	}
	return frontier
}
