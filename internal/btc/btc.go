// Package btc is a Go port of btc_crawler.py: it follows BTC from a seed
// address or transaction through the Blockstream.info API (no key), models
// every input->output pair as an edge, flags likely change outputs and
// high-fanout hubs, and writes the same two CSVs.
package btc

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/CesarHPMP/graph-viewer/internal/crawl"
	"github.com/CesarHPMP/graph-viewer/internal/labels"
	"github.com/CesarHPMP/graph-viewer/internal/pycsv"
)

const (
	pageSize = 25 // Blockstream returns max 25 confirmed txs per page
)

// APIBase can be changed (for example to a self-hosted Esplora server).
var APIBase = "https://blockstream.info/api"

// Config holds the command-line options.
type Config struct {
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
	NoHubDetection     bool
	HubFanoutThreshold int
	HubScanMaxPages    int
	LabelCSV           string
	ResumeFromNodes    string
	ResumeFromEdges    string
	ResumeUnexpanded   bool
	// Transport, if set, carries every API call (the audit log uses it).
	Transport http.RoundTripper
	// APIBase picks the Esplora server: "" or "blockstream" for
	// blockstream.info, "mempool" for mempool.space, or a full URL.
	APIBase string
	// Beyond the Python crawler (see analyze.go).
	Analyze      bool
	LookupLabels bool
	LookupLimit  int
}

// apiBaseFor resolves the --api-base option.
func apiBaseFor(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "blockstream":
		return APIBase
	case "mempool", "mempool.space":
		return "https://mempool.space/api"
	}
	return strings.TrimRight(strings.TrimSpace(v), "/")
}

// ErrFetchFailed means the server never gave a real answer (see crawl.Fetch).
var ErrFetchFailed = crawl.ErrFetchFailed

// errBadRequest is the server rejecting an address or transaction as invalid.
// It counts as a failed fetch, so other addresses are marked FETCH_FAILED.
var errBadRequest = fmt.Errorf("%w: the Bitcoin API rejected the request", ErrFetchFailed)

// ---- API ------------------------------------------------------------------

type client struct {
	base string
	http *http.Client
	pace crawl.Pace
	log  crawl.Log
	ctx  context.Context
	seen map[string]Tx // every transaction fetched, for --analyze
}

// get fetches a URL (see crawl.Fetch for retries); nil, nil means a confirmed 404.
func (c *client) get(url string) (any, error) {
	body, status, err := crawl.Fetch(c.ctx, c.http, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(c.ctx, "GET", url, nil)
		if err == nil {
			req.Header.Set("User-Agent", "btc-crawler/1.0")
		}
		return req, err
	}, nil, &c.pace, c.log)
	switch {
	case err != nil:
		return nil, err
	case status == 404:
		return nil, nil
	case status == 400: // a malformed address or txid: retrying can't help
		return nil, fmt.Errorf("%w: %s", errBadRequest, strings.TrimSpace(string(body[:min(len(body), 300)])))
	case status != 200:
		return nil, fmt.Errorf("%w: HTTP %d for url: %s", crawl.ErrFetchFailed, status, url)
	}
	var data any
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	if err := d.Decode(&data); err != nil || data == nil {
		return nil, fmt.Errorf("%w: unreadable answer: %v", ErrFetchFailed, err)
	}
	return data, nil
}

func num(v any) int64 {
	switch t := v.(type) {
	case json.Number:
		if n, err := t.Int64(); err == nil {
			return n
		}
		f, _ := t.Float64()
		return int64(f)
	case float64:
		return int64(t)
	}
	return 0
}

// addressStats returns the total tx count, or -1 for a 404.
func (c *client) addressStats(addr string) (int64, error) {
	data, err := c.get(c.base + "/address/" + addr)
	if err != nil {
		return 0, err
	}
	m, ok := data.(map[string]any)
	if !ok {
		return -1, nil
	}
	count := func(k string) int64 {
		s, _ := m[k].(map[string]any)
		return num(s["tx_count"])
	}
	return count("chain_stats") + count("mempool_stats"), nil
}

// addressTxs fetches up to maxPages pages; truncated means more likely exist.
func (c *client) addressTxs(addr string, maxPages int) ([]Tx, bool, error) {
	var all []Tx
	url := c.base + "/address/" + addr + "/txs"
	truncated := false
	for page := 0; page < maxPages; {
		data, err := c.get(url)
		if err != nil {
			return all, false, err
		}
		list, ok := data.([]any)
		if !ok && data != nil {
			return all, false, fmt.Errorf("%w: unexpected answer to %s", ErrFetchFailed, url)
		}
		if len(list) == 0 {
			break
		}
		for _, x := range list {
			if m, ok := x.(map[string]any); ok {
				all = append(all, Tx(m))
				if c.seen != nil {
					c.seen[Tx(m).txid()] = Tx(m)
				}
			}
		}
		if len(list) < pageSize {
			break
		}
		last, _ := list[len(list)-1].(map[string]any)
		txid, _ := last["txid"].(string)
		url = c.base + "/address/" + addr + "/txs/chain/" + txid
		page++
		if page >= maxPages {
			truncated = true
		}
	}
	return all, truncated, nil
}

// ---- transactions ---------------------------------------------------------

// Tx is one Esplora transaction.
type Tx map[string]any

type pair struct {
	addr string
	sat  int64
}

// time returns the confirmed block time, or 0 when unconfirmed.
func (t Tx) time() int64 {
	s, _ := t["status"].(map[string]any)
	return num(s["block_time"])
}

func (t Tx) txid() string { s, _ := t["txid"].(string); return s }

func (t Tx) inputs() []pair {
	var out []pair
	vin, _ := t["vin"].([]any)
	for _, v := range vin {
		m, _ := v.(map[string]any)
		p, _ := m["prevout"].(map[string]any)
		if a, _ := p["scriptpubkey_address"].(string); a != "" {
			out = append(out, pair{a, num(p["value"])})
		}
	}
	return out
}

// mined says that a transaction pays newly created coins, so nobody sent them.
func (t Tx) mined() bool {
	vin, _ := t["vin"].([]any)
	if len(vin) != 1 {
		return false
	}
	in, _ := vin[0].(map[string]any)
	return in["is_coinbase"] == true
}

func (t Tx) outputs() []pair {
	var out []pair
	vout, _ := t["vout"].([]any)
	for _, v := range vout {
		m, _ := v.(map[string]any)
		if a, _ := m["scriptpubkey_address"].(string); a != "" {
			out = append(out, pair{a, num(m["value"])})
		}
	}
	return out
}

// addOpReturns adds an op_return column to the edges, only when some
// transaction carries one (so crawls without any stay as the Python
// crawler writes them).
func (k *crawler) addOpReturns() {
	if len(k.memos) == 0 {
		return
	}
	for _, r := range k.rows {
		r.Set("op_return", k.memos[r.String("tx_hash")])
	}
}

// OpReturn is the data a transaction carries in OP_RETURN outputs (protocol
// memos such as THORChain's), as text when it is printable UTF-8, else as hex; several
// outputs are joined with " | ".
func (t Tx) OpReturn() string {
	var out []string
	vout, _ := t["vout"].([]any)
	for _, v := range vout {
		m, _ := v.(map[string]any)
		if m["scriptpubkey_type"] != "op_return" {
			continue
		}
		asm, _ := m["scriptpubkey_asm"].(string)
		var data []byte
		for _, f := range strings.Fields(asm) {
			if b, err := hex.DecodeString(f); err == nil && !strings.HasPrefix(f, "OP_") {
				data = append(data, b...)
			}
		}
		if len(data) == 0 {
			continue
		}
		s := string(data)
		if !utf8.ValidString(s) || strings.IndexFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
			s = "0x" + hex.EncodeToString(data)
		}
		out = append(out, s)
	}
	return strings.Join(out, " | ")
}

// HopSeen asks the Esplora server at base whether transaction txid spends
// from one address and pays the other, so a saved trace can be checked
// against a second source, pausing HopSleep seconds after each answer. A
// transaction the server does not know is ErrTxNotFound. rt carries the
// request, so it can be logged.
func HopSeen(ctx context.Context, rt http.RoundTripper, base, txid, from, to string) (bool, error) {
	quiet := crawl.Log{Out: io.Discard, Err: io.Discard}
	c := &client{base: base, http: &http.Client{Timeout: 30 * time.Second, Transport: rt}, pace: crawl.Pace{Sleep: HopSleep, Floor: HopSleep, Max: 4}, log: quiet, ctx: ctx}
	d, err := c.get(base + "/tx/" + txid)
	t, _ := d.(map[string]any)
	if err == nil && t == nil {
		return false, ErrTxNotFound
	}
	return set(Tx(t).inputs())[from] && set(Tx(t).outputs())[to], err
}

// HopSleep is HopSeen's pause between calls, so public servers are not hammered.
var HopSleep = 0.5

var ErrTxNotFound = errors.New("transaction not found")

func set(ps []pair) map[string]bool {
	s := make(map[string]bool, len(ps))
	for _, p := range ps {
		s[p.addr] = true
	}
	return s
}

func satToBTC(sat int64) float64 { return float64(sat) / 1e8 }

// ---- crawl ----------------------------------------------------------------

type hubResult struct {
	isHub        bool
	reason       string
	dSend, dRecv pycsv.Value // nil | int64
	txs          []Tx        // an address that is no hub: its whole history, to expand it later
}

// Node is one row of the nodes CSV.
type Node struct {
	Address            string
	Role               string
	MinDepth           int64
	HubReason          string
	DistinctSenders    pycsv.Value
	DistinctRecipients pycsv.Value
	ChangeCandidate    pycsv.Value // nil | bool
}

type queued struct {
	addr      string
	depth     int64
	txs       []Tx
	hasTxs    bool // Python: cached_txs is not None (an empty list still counts)
	ancestors map[string]bool
	truncated bool
	base      int64 // depth offset of the frontier entry this came from
}

type frontierItem struct {
	addr        string
	role        string
	depth, base int64 // it is queued at depth, plus base in the files
}

type crawler struct {
	cfg         Config
	c           *client
	log         crawl.Log
	visited     map[string]bool
	visitedN    int
	hubCache    map[string]hubResult
	rows        []*pycsv.Row
	memos       map[string]string // txid -> OP_RETURN data
	nodes       map[string]*Node
	reached     crawl.Spans     // when the followed money reached each address
	expanded    map[string]bool // addresses whose transactions were read and listed
	nodeOrder   []string
	depthOffset int64
	unfinished  string // address being expanded when the run was stopped
	fromTx      bool   // the seed is a transaction: nobody typed the addresses it paid
	exclude     map[string]bool
	an          *analysis // with --analyze or --lookup-labels
}

func seenMap(cfg Config) map[string]Tx {
	if cfg.Analyze || cfg.LookupLabels {
		return map[string]Tx{}
	}
	return nil
}

func (k *crawler) visit(a string) {
	if !k.visited[a] {
		k.visited[a] = true
		k.visitedN++
	}
}

func (k *crawler) recordNode(addr, role string, depth int64, hubReason string, dSend, dRecv pycsv.Value, change bool) {
	abs := depth + k.depthOffset
	n, ok := k.nodes[addr]
	if !ok {
		k.nodes[addr] = &Node{addr, role, abs, hubReason, dSend, dRecv, change}
		k.nodeOrder = append(k.nodeOrder, addr)
		return
	}
	if abs < n.MinDepth {
		n.MinDepth = abs
	}
	if role == "HUB_TERMINAL" {
		n.Role = "HUB_TERMINAL"
	}
	if hubReason != "" {
		n.HubReason = hubReason
	}
	if dSend != nil {
		n.DistinctSenders = dSend
	}
	if dRecv != nil {
		n.DistinctRecipients = dRecv
	}
	if !change { // also paid as someone else's money: expanded, and continued if the run stops first
		n.ChangeCandidate = false
	}
}

func (k *crawler) classifyHub(addr string, txs []Tx, truncated bool) hubResult {
	if k.cfg.NoHubDetection {
		return hubResult{}
	}
	if r, ok := k.hubCache[addr]; ok {
		return r
	}
	senders, recipients := map[string]bool{}, map[string]bool{}
	for _, t := range txs {
		in, out := set(t.inputs()), set(t.outputs())
		if out[addr] {
			for a := range in {
				senders[a] = true
			}
		}
		if in[addr] {
			for a := range out {
				recipients[a] = true
			}
		}
	}
	delete(senders, "")
	delete(senders, addr)
	delete(recipients, "")
	delete(recipients, addr)
	ds, dr := int64(len(senders)), int64(len(recipients))
	th := k.cfg.HubFanoutThreshold
	r := hubResult{false, "", ds, dr, txs}
	if len(senders) > th || len(recipients) > th {
		r = hubResult{true, "high_fanout", ds, dr, nil}
	} else if truncated {
		r = hubResult{true, "history_truncated", ds, dr, nil}
	}
	k.hubCache[addr] = r
	return r
}

// classifyFast is classify_hub_fast(): one cheap stats call decides the easy
// cases before any paginated fetch. txs/hasTxs is what was fetched.
func (k *crawler) classifyFast(addr string) (hubResult, []Tx, bool, bool, error) {
	if k.cfg.NoHubDetection {
		return hubResult{}, []Tx{}, true, false, nil
	}
	if r, ok := k.hubCache[addr]; ok {
		return r, r.txs, true, false, nil
	}
	th := int64(k.cfg.HubFanoutThreshold)
	count, err := k.c.addressStats(addr)
	if err != nil {
		return hubResult{}, nil, false, false, err
	}
	if count >= 0 && count >= th*20 {
		r := hubResult{true, "high_tx_volume", nil, nil, nil}
		k.hubCache[addr] = r
		return r, []Tx{}, true, false, nil
	}
	pages := k.cfg.HubScanMaxPages
	if count >= 0 && count <= th+2 {
		pages = int((count + pageSize - 1) / pageSize)
		if pages < 1 {
			pages = 1
		}
	}
	txs, truncated, err := k.c.addressTxs(addr, pages)
	if err != nil {
		return hubResult{}, nil, false, false, err
	}
	if txs == nil {
		txs = []Tx{}
	}
	return k.classifyHub(addr, txs, truncated), txs, true, truncated, nil
}

var txHashRe = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

func (k *crawler) resolveSeedTx(txid string) ([]frontierItem, error) {
	k.log.Printf("[seed-tx] resolving transaction %s ...", txid)
	data, err := k.c.get(k.c.base + "/tx/" + txid)
	if err != nil {
		return nil, err
	}
	m, ok := data.(map[string]any)
	if !ok || len(m) == 0 {
		k.log.Errorf("  [!] could not fetch transaction %s", txid)
		return nil, nil
	}
	t := Tx(m)
	ts := t.time()
	if ts == 0 {
		k.log.Errorf("  [!] transaction %s is unconfirmed -- can't anchor received_at", txid)
		return nil, nil
	}
	outs, ins := t.outputs(), t.inputs()
	k.log.Printf("[seed-tx] confirmed at %s", crawl.ISO(ts))
	k.log.Printf("[seed-tx] %d input(s) -> %d output(s)", len(ins), len(outs))
	var f []frontierItem
	for _, p := range outs {
		k.log.Printf("  -> output: %s  (%.8f BTC)", p.addr, satToBTC(p.sat))
		k.reached.Add(p.addr, ts)
		f = append(f, frontierItem{p.addr, "SEED", 0, 0})
	}
	if len(f) == 0 {
		k.log.Errorf("  [!] no spendable output addresses found in %s", txid)
	}
	// Written here, not by an address: a forward crawl skips what its outputs
	// received, and an output that is a hub writes no rows.
	if k.c.seen != nil {
		k.c.seen[t.txid()] = t
	}
	k.addRows(t, "", []pycsv.Value{nil, nil, nil, int64(0)}, true, nil, nil)
	k.fromTx = true
	return f, nil
}

var edgeFields = []string{"tx_hash", "block_time", "datetime_utc", "from", "to", "from_value_btc", "to_value_btc", "fee_btc", "node_address", "node_received_at", "node_window_low", "node_window_high", "discovered_from_node_depth", "in_window", "is_change_candidate", "change_reason", "target_is_hub", "target_hub_reason", "dwell_seconds"}

func withAncestor(a map[string]bool, addr string) map[string]bool {
	n := make(map[string]bool, len(a)+1)
	for k := range a {
		n[k] = true
	}
	n[addr] = true
	return n
}

// next lists the addresses to follow from addr through one transaction.
func (k *crawler) next(addr string, t Tx) []pair {
	ins, outs := t.inputs(), t.outputs()
	var out []pair
	if k.cfg.Direction != "backward" && set(ins)[addr] {
		out = append(out, outs...)
	}
	if k.cfg.Direction != "forward" && set(outs)[addr] {
		out = append(out, ins...)
	}
	return out
}

// addRows writes a row for each input and output pair of a transaction. reached
// is the found-by address's node_received_at, window and depth.
func (k *crawler) addRows(t Tx, foundBy string, reached []pycsv.Value, inWin bool, ancestors map[string]bool, dwell pycsv.Value) {
	txid, ts := t.txid(), t.time()
	if s := t.OpReturn(); s != "" {
		k.memos[txid] = s
	}
	ins, outs := t.inputs(), t.outputs()
	inSet := set(ins)
	var totIn, totOut int64
	for _, p := range ins {
		totIn += p.sat
	}
	for _, p := range outs {
		totOut += p.sat
	}
	var fee pycsv.Value
	if totIn != 0 && totOut != 0 {
		fee = satToBTC(totIn - totOut)
	}
	for _, in := range ins {
		for _, out := range outs {
			change, reason := false, ""
			if inSet[out.addr] {
				change, reason = true, "self_change"
			} else if ancestors[out.addr] {
				change, reason = true, "round_trip"
			}
			r := pycsv.NewRow()
			vals := append([]pycsv.Value{txid, ts, crawl.UTC(ts), in.addr, out.addr, satToBTC(in.sat), satToBTC(out.sat), fee, foundBy}, reached...)
			vals = append(vals, inWin, change, reason, false, "", dwell)
			for i, f := range edgeFields {
				r.Set(f, vals[i])
			}
			k.rows = append(k.rows, r)
		}
	}
}

func (k *crawler) run(frontier []frontierItem) (err error) {
	// When the run is stopped halfway through an address, remember it: the
	// partial result is still saved, and --resume-unexpanded expands it again.
	current := ""
	defer func() {
		if current != "" && errors.Is(err, context.Canceled) {
			k.unfinished = current
		}
	}()
	var queue []queued
	if frontier == nil {
		seed := k.cfg.Seed
		if txHashRe.MatchString(seed) {
			f, err := k.resolveSeedTx(seed)
			if err != nil {
				return err
			}
			if len(f) == 0 {
				k.log.Errorf("Could not resolve seed transaction. Nothing to crawl.")
				return nil
			}
			k.log.Printf("")
			for _, it := range f {
				k.recordNode(it.addr, "SEED", 0, "", nil, nil, false)
				queue = append(queue, queued{it.addr, 0, nil, false, map[string]bool{it.addr: true}, false, 0})
			}
		} else {
			k.log.Printf("[seed] fetching transactions for %s ...", seed)
			txs, truncated, err := k.c.addressTxs(seed, k.cfg.HubScanMaxPages)
			if err != nil {
				return err
			}
			extra := ""
			if truncated {
				extra = " [TRUNCATED -- more history exists beyond hub-scan-max-pages]"
			}
			k.log.Printf("[seed] fetched %d transaction(s)%s", len(txs), extra)
			var in, out []int64
			for _, t := range txs {
				switch ts := t.time(); {
				case ts == 0:
				case set(t.inputs())[seed]: // change that comes back is no receipt
					out = append(out, ts)
				default:
					in = append(in, ts)
				}
			}
			if k.reached[seed], err = crawl.SeedSpan(k.cfg.AnchorDate, k.cfg.StartDate, k.cfg.Direction, k.cfg.WindowDays, in, out, k.log); err != nil {
				return err
			}
			k.recordNode(seed, "SEED", 0, "", nil, nil, false)
			if txs == nil {
				txs = []Tx{}
			}
			queue = append(queue, queued{seed, 0, txs, true, map[string]bool{seed: true}, truncated, 0})
		}
	} else {
		k.log.Printf("[resume] re-queuing %d frontier address(es)\n", len(frontier))
		for _, f := range frontier {
			if f.role == "HUB_TERMINAL" {
				k.log.Printf("  [skip] %s is a frozen HUB_TERMINAL", f.addr)
				continue
			}
			if k.visited[f.addr] {
				delete(k.visited, f.addr)
				k.visitedN--
			}
			queue = append(queue, queued{f.addr, f.depth, nil, false, map[string]bool{f.addr: true}, false, f.base})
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
		recv := k.reached[addr].First
		lo, hi := k.reached[addr].Window(k.cfg.Direction, k.cfg.WindowDays)
		k.log.Printf("[depth %d] %s  received_at=%s  window=[%s .. %s]  (%d/%d visited)",
			depth, addr, crawl.ISO(recv), crawl.ISO(lo), crawl.ISO(hi), k.visitedN, k.cfg.MaxAddresses)

		// Only the address the user typed is expanded even if it is a hub.
		typed := !k.fromTx && k.nodes[addr] != nil && k.nodes[addr].Role == "SEED"
		var h hubResult
		var err error
		txs, truncated, hasTxs := q.txs, q.truncated, q.hasTxs
		if typed && !hasTxs { // continued: read it as the first run did
			txs, truncated, err = k.c.addressTxs(addr, k.cfg.HubScanMaxPages)
			hasTxs = true
		}
		if hasTxs && err == nil {
			h = k.classifyHub(addr, txs, truncated)
		} else if err == nil {
			h, txs, _, _, err = k.classifyFast(addr)
		}
		if errors.Is(err, ErrFetchFailed) {
			k.log.Errorf("  [!] giving up on %s after repeated failures: %v", addr, err)
			k.recordNode(addr, "FETCH_FAILED", depth, "", nil, nil, false)
			continue
		} else if err != nil {
			return err
		}
		if typed && truncated {
			k.nodes[addr].HubReason = "history_truncated"
		}
		if h.isHub && !typed {
			k.recordNode(addr, "HUB_TERMINAL", depth, h.reason, h.dSend, h.dRecv, false)
			k.log.Printf("  [hub] %s flagged as HUB_TERMINAL (%s)", addr, h.reason)
			continue
		} else if k.nodes[addr] == nil {
			role := "SEED"
			if depth > 0 {
				role = "PATH"
			}
			k.recordNode(addr, role, depth, "", h.dSend, h.dRecv, false)
		} else if n := k.nodes[addr]; n.Role == "FETCH_FAILED" { // it answers now
			k.recordNode(addr, "PATH", depth, "", h.dSend, h.dRecv, false)
			n.Role = "PATH"
		}

		k.expanded[addr] = true
		mined := 0
		for _, t := range txs {
			if t.mined() {
				mined++
			}
		}
		if mined > 0 {
			k.log.Printf("  [mined] %d transaction(s) paid %s newly mined coins: nobody sent them, so they have no link in the results", mined, addr)
		}
		follow := func(ts int64) bool { return ts != 0 && lo <= ts && ts <= hi && depth < int64(k.cfg.Depth) }
		for _, t := range txs {
			for _, p := range k.next(addr, t) {
				if follow(t.time()) && !k.visited[p.addr] {
					k.reached.Add(p.addr, t.time())
				}
			}
		}
		for _, t := range txs {
			ts := t.time()
			if ts == 0 {
				continue
			}
			inWin := lo <= ts && ts <= hi
			txid := t.txid()
			ins, outs := t.inputs(), t.outputs()
			inSet, outSet := set(ins), set(outs)
			isSender, isRecipient := inSet[addr], outSet[addr]
			switch k.cfg.Direction {
			case "forward":
				if !isSender {
					continue
				}
			case "backward":
				if !isRecipient {
					continue
				}
			default:
				if !isSender && !isRecipient {
					continue
				}
			}
			var dwell pycsv.Value
			if recv != 0 {
				dwell = ts - recv
			}
			k.addRows(t, addr, []pycsv.Value{recv, lo, hi, depth + k.depthOffset}, inWin, q.ancestors, dwell)
			if !follow(ts) {
				continue
			}
			newAnc := withAncestor(q.ancestors, addr)
			markHub := func(match func(*pycsv.Row) bool, reason string) {
				for i := len(k.rows) - 1; i >= 0; i-- {
					if r := k.rows[i]; r.String("tx_hash") == txid && match(r) {
						r.Set("target_is_hub", true)
						r.Set("target_hub_reason", reason)
						return
					}
				}
			}
			if (k.cfg.Direction == "forward" || k.cfg.Direction == "both") && isSender {
				for _, out := range outs {
					a := out.addr
					if a == "" || k.visited[a] || k.exclude[a] {
						continue
					}
					change, reason := false, ""
					if inSet[a] {
						change, reason = true, "self_change"
					} else if q.ancestors[a] {
						change, reason = true, "round_trip"
					}
					hh, otxs, has, trunc, err := k.classifyFast(a)
					if errors.Is(err, ErrFetchFailed) {
						k.log.Errorf("  [!] giving up on %s after repeated failures: %v", a, err)
						k.recordNode(a, "FETCH_FAILED", depth+1, "", nil, nil, change)
						continue
					} else if err != nil {
						return err
					}
					if hh.isHub {
						markHub(func(r *pycsv.Row) bool { return r.String("to") == a }, hh.reason)
						k.recordNode(a, "HUB_TERMINAL", depth+1, hh.reason, hh.dSend, hh.dRecv, change)
						continue
					}
					k.recordNode(a, "PATH", depth+1, "", hh.dSend, hh.dRecv, change)
					if change {
						k.log.Printf("  [change] %s flagged as change candidate (%s), not expanding", a, reason)
						continue
					}
					queue = append(queue, queued{a, depth + 1, otxs, has, newAnc, trunc, q.base})
				}
			}
			if (k.cfg.Direction == "backward" || k.cfg.Direction == "both") && isRecipient {
				for _, in := range ins {
					a := in.addr
					if a == "" || k.visited[a] || k.exclude[a] {
						continue
					}
					hh, itxs, has, trunc, err := k.classifyFast(a)
					if errors.Is(err, ErrFetchFailed) {
						k.log.Errorf("  [!] giving up on %s after repeated failures: %v", a, err)
						k.recordNode(a, "FETCH_FAILED", depth+1, "", nil, nil, false)
						continue
					} else if err != nil {
						return err
					}
					if hh.isHub {
						markHub(func(r *pycsv.Row) bool { return r.String("from") == a }, hh.reason)
						k.recordNode(a, "HUB_TERMINAL", depth+1, hh.reason, hh.dSend, hh.dRecv, false)
						continue
					}
					k.recordNode(a, "PATH", depth+1, "", hh.dSend, hh.dRecv, false)
					queue = append(queue, queued{a, depth + 1, itxs, has, newAnc, trunc, q.base})
				}
			}
		}
	}
	return nil
}

// ---- resume ---------------------------------------------------------------

func (k *crawler) loadResume() ([]frontierItem, error) {
	_, nrows, err := pycsv.ReadFile(k.cfg.ResumeFromNodes)
	if err != nil {
		return nil, err
	}
	for _, r := range nrows {
		a := r.String("address")
		depth, _ := crawl.ParseInt(r.String("min_depth_seen")).(int64)
		k.reached.Load(a, r)
		var change pycsv.Value
		if s := r.String("change_candidate"); s != "" && s != "None" {
			change = s == "True" || s == "true" || s == "1"
		}
		if r.String("expanded") == "True" { // even with no transactions to list
			k.expanded[a] = true
		}
		if _, seen := k.nodes[a]; !seen {
			k.nodeOrder = append(k.nodeOrder, a)
		}
		k.nodes[a] = &Node{a, r.String("role"), depth, r.String("hub_reason"),
			crawl.ParseInt(r.String("distinct_senders")), crawl.ParseInt(r.String("distinct_recipients")), change}
	}
	_, erows, err := pycsv.ReadFile(k.cfg.ResumeFromEdges)
	if err != nil {
		return nil, err
	}
	for _, r := range erows {
		for _, c := range []string{"block_time", "node_received_at", "node_window_low", "node_window_high", "discovered_from_node_depth", "dwell_seconds"} {
			r.Set(c, crawl.ParseInt(r.String(c)))
		}
		for _, c := range []string{"in_window", "is_change_candidate", "target_is_hub"} {
			switch r.String(c) {
			case "True":
				r.Set(c, true)
			case "False":
				r.Set(c, false)
			default:
				r.Set(c, nil)
			}
		}
		for _, c := range []string{"from_value_btc", "to_value_btc", "fee_btc"} {
			s := r.String(c)
			if f, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil && s != "" && s != "None" {
				r.Set(c, f)
			} else {
				r.Set(c, nil)
			}
		}
		k.rows = append(k.rows, r)
		k.expanded[r.String("node_address")] = true
		k.fromTx = k.fromTx || r.String("node_address") == "" // see resolveSeedTx
	}
	for _, a := range k.nodeOrder {
		k.visit(a)
	}
	if len(k.nodes) == 0 {
		return []frontierItem{}, nil
	}
	if k.cfg.ResumeUnexpanded {
		return k.unexpandedFrontier(), nil
	}
	var deepest int64 = -1 << 62
	for _, n := range k.nodes {
		if n.MinDepth > deepest {
			deepest = n.MinDepth
		}
	}
	frontier := []frontierItem{}
	for _, a := range k.nodeOrder {
		if n := k.nodes[a]; n.MinDepth == deepest {
			frontier = append(frontier, frontierItem{a, n.Role, 0, deepest})
		}
	}
	k.depthOffset = deepest
	return frontier, nil
}

// ---- entry point ----------------------------------------------------------

// Run performs a crawl and writes both CSVs. Stopping the context saves the
// partial result (like Ctrl+C in the Python version) and returns context.Canceled.
func Run(ctx context.Context, cfg Config, log crawl.Log) error {
	isResume := cfg.ResumeFromNodes != "" && cfg.ResumeFromEdges != ""
	if (cfg.ResumeFromNodes != "" || cfg.ResumeFromEdges != "") && !isResume {
		return errors.New("--resume-from-nodes and --resume-from-edges must be given together")
	}
	if !isResume && cfg.Seed == "" {
		return errors.New("--seed is required for a fresh run")
	}
	k := &crawler{
		cfg: cfg, log: log,
		c: &client{
			seen: seenMap(cfg), base: apiBaseFor(cfg.APIBase),
			http: &http.Client{Timeout: 30 * time.Second, Transport: cfg.Transport},
			pace: crawl.Pace{Sleep: cfg.RateSleep, Floor: cfg.RateSleep, Max: 4}, log: log, ctx: ctx,
		},
		visited: map[string]bool{}, hubCache: map[string]hubResult{}, nodes: map[string]*Node{}, reached: crawl.Spans{}, expanded: map[string]bool{}, exclude: map[string]bool{}, memos: map[string]string{},
	}
	for _, a := range cfg.Exclude {
		k.exclude[a] = true // BTC addresses are case-sensitive
	}
	var frontier []frontierItem
	if isResume {
		log.Printf("[resume] loading from %s / %s ...", cfg.ResumeFromNodes, cfg.ResumeFromEdges)
		var err error
		if frontier, err = k.loadResume(); err != nil {
			return err
		}
		log.Printf("[resume] loaded %d addresses, %d edge rows. Frontier depth = %d (%d address(es)).\n", len(k.nodes), len(k.rows), k.depthOffset, len(frontier))
		if len(k.nodes) >= cfg.MaxAddresses {
			log.Errorf("  [!] WARNING: previous run already hit %d addresses >= --max-addresses %d. Raise --max-addresses to continue.", len(k.nodes), cfg.MaxAddresses)
		}
		if len(frontier) == 0 {
			log.Printf(crawl.NothingLeft)
			return nil
		}
		k.cfg.AnchorDate, k.cfg.StartDate = "", ""
	}
	crawlErr := k.run(frontier)
	stopped := errors.Is(crawlErr, context.Canceled) || errors.Is(crawlErr, context.DeadlineExceeded)
	if crawlErr != nil && !stopped {
		if errors.Is(crawlErr, errBadRequest) {
			log.Errorf("\n[!] FATAL: %v", crawlErr)
			log.Errorf("    Check the seed: it should be a Bitcoin address or a 64-character transaction hash.")
		} else if errors.Is(crawlErr, ErrFetchFailed) {
			log.Errorf("\n[!] FATAL: %v", crawlErr)
			log.Errorf("    The seed address could not be fetched -- this is NOT the same as 'no transactions.' Try raising --rate-sleep, waiting a bit, or checking your network/Blockstream's status before retrying.")
		}
		return crawlErr
	}
	if stopped {
		log.Errorf("\n[!] Interrupted -- saving partial results ...")
	}
	if len(k.rows) == 0 {
		if stopped {
			log.Errorf("[!] Interrupted before any transactions were found. Nothing to write.")
		} else {
			log.Printf("No transactions found. Nothing to write.")
		}
		return crawlErr
	}
	if stopped {
		log.Errorf("[!] Writing partial results (%d edge rows, %d nodes) before exiting ...", len(k.rows), len(k.nodes))
	}
	if cfg.Analyze || cfg.LookupLabels {
		k.an = k.analyze()
		if cfg.Analyze {
			k.an.annotate(k.rows)
			big, peels := 0, 0
			for c, n := range k.an.size {
				if strings.HasPrefix(c, "peel:") {
					peels++
				} else if n > 1 {
					big++
				}
			}
			log.Printf("\n[analyze] %d transaction(s) look like CoinJoins (not clustered); %d multi-address cluster(s) from common inputs; %d peel chain(s); %d post-mix merge(s)", len(k.an.coinjoin), big, peels, len(k.an.postmix))
		}
		if cfg.LookupLabels {
			lctx := ctx
			if stopped {
				lctx = context.Background()
			}
			k.an.entity, _, _ = labels.Lookup(lctx, "bitcoin", k.labelCandidates(), cfg.LookupLimit, cfg.Transport, log)
			k.an.propagate()
			for c, owners := range k.an.conflict {
				log.Errorf("[analyze] cluster %s holds addresses labelled as different owners (%s): common inputs may join different owners, so no owner was inferred for it", c, owners)
			}
		}
	}
	if err := k.write(stopped); err != nil {
		return err
	}
	return crawlErr
}

func (k *crawler) write(interrupted bool) error {
	cfg, log := k.cfg, k.log
	var labels map[string]crawl.Label
	if cfg.LabelCSV != "" {
		var err error
		if labels, err = crawl.LoadLabels(cfg.LabelCSV, false, log); err != nil {
			return err
		}
		matched := 0
		for _, a := range k.nodeOrder {
			if _, ok := labels[a]; ok {
				matched++
			}
		}
		log.Printf("[labels] loaded %d label(s) (%d match discovered nodes)", len(labels), matched)
	}
	k.addOpReturns()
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
	nodeFields := []string{"address", "role", "min_depth_seen", "received_at", "hub_reason", "distinct_senders", "distinct_recipients", "change_candidate", "expanded", "last_received_at"}
	if len(labels) > 0 {
		nodeFields = append(nodeFields, "label", "category")
	}
	if k.an != nil && cfg.Analyze {
		nodeFields = append(nodeFields, "cluster_id", "cluster_size", "cluster_joined_by", "same_key_evm")
	}
	if k.an != nil && cfg.LookupLabels {
		nodeFields = append(nodeFields, "entity_name", "entity_category", "entity_label", "entity_source", "cluster_owner_conflict")
	}
	var nrows []*pycsv.Row
	hubs, expanded, waiting, failed := 0, 0, 0, 0
	for _, a := range k.nodeOrder {
		n := k.nodes[a]
		r := pycsv.NewRow()
		first, last := k.reached.Cells(a)
		for i, v := range []pycsv.Value{n.Address, n.Role, n.MinDepth, first, n.HubReason, n.DistinctSenders, n.DistinctRecipients, n.ChangeCandidate, k.expanded[a] && a != k.unfinished, last} {
			r.Set(nodeFields[i], v)
		}
		if len(labels) > 0 {
			r.Set("label", labels[a].Label)
			r.Set("category", labels[a].Category)
		}
		if k.an != nil && cfg.Analyze {
			c := k.an.groupOf(a)
			var sz pycsv.Value
			if c != "" {
				sz = int64(k.an.size[c])
			}
			r.Set("cluster_id", c)
			r.Set("cluster_size", sz)
			r.Set("cluster_joined_by", k.an.joinedBy[a])
			r.Set("same_key_evm", k.an.evm[a])
		}
		if k.an != nil && cfg.LookupLabels {
			e, inferred := k.an.ownerOf(a)
			src := e.Source
			if inferred {
				src = strings.TrimSpace(src + " via cluster " + k.an.clusterOf(a) + " (common-input heuristic, lead)")
			}
			r.Set("entity_name", e.Name)
			r.Set("entity_category", e.Category)
			r.Set("entity_label", e.Label)
			r.Set("entity_source", src)
			r.Set("cluster_owner_conflict", k.an.conflict[k.an.clusterOf(a)])
		}
		nrows = append(nrows, r)
		switch n.Role {
		case "HUB_TERMINAL":
			hubs++
		case "PATH", "SEED":
			if k.expanded[a] {
				expanded++
			} else if n.ChangeCandidate != true { // change outputs are never expanded, by design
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
	if k.an != nil && cfg.Analyze {
		if err := k.writeClusters(); err != nil {
			return err
		}
	}
	inWin, changed := 0, 0
	for _, r := range k.rows {
		if b, _ := r.Get("in_window").(bool); b {
			inWin++
		}
		if b, _ := r.Get("is_change_candidate").(bool); b {
			changed++
		}
	}
	log.Printf("\nWrote %d edge rows (%d in-window, %d change-flagged) -> %s", len(k.rows), inWin, changed, cfg.Out)
	extra := ""
	if failed > 0 {
		extra = fmt.Sprintf("   FETCH FAILED (unresolved): %d", failed)
	}
	log.Printf("  expanded: %d   hub/terminal: %d   found but not expanded: %d%s", expanded, hubs, waiting, extra)
	crawl.LimitNote(log, k.visitedN, cfg.MaxAddresses, waiting)
	log.Printf("Node summary -> %s", cfg.NodesOut)
	if failed > 0 {
		log.Errorf("  [!] %d address(es) could not be fetched after retries -- see role=FETCH_FAILED in %s. These were NOT treated as having zero transactions; consider re-running with --resume-from-nodes/--resume-from-edges and a higher --rate-sleep to retry them.", failed, cfg.NodesOut)
	}
	if interrupted {
		log.Errorf("\n[!] Run was interrupted. To continue from where you left off:\n    --resume-from-nodes %s --resume-from-edges %s", cfg.NodesOut, cfg.Out)
	}
	flags := crawl.FlagBotLike(k.rows, "block_time")
	if len(flags) > 0 {
		log.Printf("\n--- Addresses with unusually regular send timing (manual review suggested) ---")
		for _, f := range flags {
			log.Printf("  %s: %s", f.Addr, f)
		}
	} else {
		log.Printf("\nNo strongly regular timing patterns detected.")
	}
	return nil
}

// Options describes the command-line flags, matching btc_crawler.py.
var Options = []crawl.Opt{
	{Name: "--seed", Kind: "str", Help: "Seed BTC address OR transaction hash (64 hex chars)"},
	{Name: "--depth", Kind: "int", Default: 3, Help: "Max hops from the seed"},
	{Name: "--max-addresses", Kind: "int", Default: 150, Help: "Cap on total distinct addresses visited"},
	{Name: "--rate-sleep", Kind: "float", Default: 0.5, Help: "Seconds between API calls"},
	{Name: "--out", Kind: "str", Default: "btc_graph.csv", Help: "Output edges CSV"},
	{Name: "--nodes-out", Kind: "str", Default: "btc_nodes_out.csv", Help: "Output nodes CSV"},
	{Name: "--exclude", Kind: "list", Help: "Addresses to never expand"},
	{Name: "--window-days", Kind: "int", Default: 270, Help: "Window size in days"},
	{Name: "--direction", Kind: "str", Default: "forward", Choices: []string{"forward", "backward", "both"}},
	{Name: "--anchor-date", Kind: "str", Help: "YYYY-MM-DD: exact override for the seed's received_at"},
	{Name: "--start-date", Kind: "str", Help: "YYYY-MM-DD: start at the seed's first incoming tx on/after this date"},
	{Name: "--no-hub-detection", Kind: "flag"},
	{Name: "--hub-fanout-threshold", Kind: "int", Default: 50},
	{Name: "--hub-scan-max-pages", Kind: "int", Default: 40, Help: "Max 25-tx pages fetched per address for hub classification"},
	{Name: "--label-csv", Kind: "str", Help: "CSV with address,label[,category] columns"},
	{Name: "--analyze", Kind: "flag", Help: "Flag CoinJoins, group addresses spent together into clusters (written to <nodes>_clusters.csv) and mark likely change by script type and round amounts. Uses only fetched data and doesn't change what is crawled"},
	{Name: "--lookup-labels", Kind: "flag", Help: "After the crawl, look the addresses up in CryptoLabel's free database of known owners (exchanges, services…). This sends the addresses to cryptolabel.io; 1,000 lookups a day without a key (GV_CRYPTOLABEL_KEY)"},
	{Name: "--lookup-limit", Kind: "int", Default: 200, Help: "Most addresses to look up with --lookup-labels"},
	{Name: "--audit", Kind: "str", Help: "Folder for a forensic audit log: a hash-chained record of every step and API call, the raw responses, and SHA-256 of every input and output file"},
	{Name: "--no-evidence", Kind: "flag", Help: "With --audit, record the hash of each API response but don't keep the response itself"},
	{Name: "--ots", Kind: "flag", Help: "With --audit, anchor the log's final hash in Bitcoin with OpenTimestamps (free; complete after a few hours, run verify --online then)"},
	{Name: "--tsa", Kind: "str", Help: "With --audit, get an RFC 3161 timestamp of the log's final hash from this authority URL (in Brazil, an ICP-Brasil ACT; 'freetsa' for the free test service). Credentials, if needed, come from GV_TSA_USER and GV_TSA_PASSWORD"},
	{Name: "--resume-from-nodes", Kind: "str"},
	{Name: "--resume-from-edges", Kind: "str"},
	{Name: "--resume-unexpanded", Kind: "flag", Help: "On resume, continue from every address the earlier run found but did not expand (e.g. after stopping it), not just its deepest level. --depth still counts from the seed"},
	{Name: "--api-base", Kind: "str", Help: "Bitcoin data source: blockstream (default), mempool, or the URL of an Esplora API"},
}

// ClustersPath is where --analyze lists cluster members: next to the nodes
// file, as <nodes>_clusters.csv.
func ClustersPath(nodesOut string) string {
	return strings.TrimSuffix(nodesOut, ".csv") + "_clusters.csv"
}

// writeClusters lists every member of each multi-address cluster that
// contains an address of the crawl.
func (k *crawler) writeClusters() error {
	keep := map[string]bool{}
	for _, a := range k.nodeOrder {
		if c := k.an.groupOf(a); c != "" {
			keep[c] = true
		}
	}
	ids := make([]string, 0, len(keep))
	for c := range keep {
		ids = append(ids, c)
	}
	sort.Strings(ids)
	var rows []*pycsv.Row
	for _, c := range ids {
		for _, m := range k.an.members[c] {
			r := pycsv.NewRow()
			_, inCrawl := k.nodes[m]
			r.Set("cluster_id", c)
			r.Set("address", m)
			r.Set("cluster_size", int64(k.an.size[c]))
			r.Set("in_crawl", inCrawl)
			r.Set("joined_by", k.an.joinedBy[m])
			r.Set("merged_by", k.an.mergedBy[m])
			rows = append(rows, r)
		}
	}
	return pycsv.WriteFile(ClustersPath(k.cfg.NodesOut), []string{"cluster_id", "address", "cluster_size", "in_crawl", "joined_by", "merged_by"}, rows)
}

// ConfigFrom converts parsed arguments into a Config.
func ConfigFrom(a crawl.Args) Config {
	return Config{
		Seed: a.Str("--seed"), Depth: a.Int("--depth"), MaxAddresses: a.Int("--max-addresses"), RateSleep: a.Float("--rate-sleep"),
		Out: a.Str("--out"), NodesOut: a.Str("--nodes-out"), Exclude: a.List("--exclude"), WindowDays: int64(a.Int("--window-days")),
		Direction: a.Str("--direction"), AnchorDate: a.Str("--anchor-date"), StartDate: a.Str("--start-date"),
		NoHubDetection: a.Flag("--no-hub-detection"), HubFanoutThreshold: a.Int("--hub-fanout-threshold"),
		HubScanMaxPages: a.Int("--hub-scan-max-pages"), LabelCSV: a.Str("--label-csv"),
		ResumeFromNodes: a.Str("--resume-from-nodes"), ResumeFromEdges: a.Str("--resume-from-edges"), ResumeUnexpanded: a.Flag("--resume-unexpanded"),
		APIBase: a.Str("--api-base"),
		Analyze: a.Flag("--analyze"), LookupLabels: a.Flag("--lookup-labels"), LookupLimit: a.Int("--lookup-limit"),
	}
}

// unexpandedFrontier is the --resume-unexpanded frontier: every address the
// earlier run found but never expanded (for example because it was stopped or
// hit --max-addresses), each continuing from its own depth. Hubs stay frozen;
// addresses that failed to fetch are retried.
func (k *crawler) unexpandedFrontier() []frontierItem {
	// An address the earlier run was stopped in the middle of is expanded
	// again from scratch, so its partial rows go.
	// Addresses only that one had found are forgotten too: expanding it
	// again finds them, as an uninterrupted run would have.
	unfinished := crawl.ReadUnfinished(k.cfg.ResumeFromNodes)
	if _, known := k.nodes[unfinished]; unfinished != "" && known {
		delete(k.expanded, unfinished)
		kept := k.rows[:0]
		found, stillSeen := map[string]bool{}, map[string]bool{}
		for _, r := range k.rows {
			if r.String("node_address") == unfinished {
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
	frontier := []frontierItem{}
	k.depthOffset = -1
	for _, a := range k.nodeOrder {
		n := k.nodes[a]
		if k.expanded[a] || n.Role == "HUB_TERMINAL" || n.ChangeCandidate == true {
			continue // change outputs are never expanded, by design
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
