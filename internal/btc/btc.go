// Package btc is a Go port of btc_crawler.py: it follows BTC from a seed
// address or transaction through the Blockstream.info API (no key), models
// every input->output pair as an edge, flags likely change outputs and
// high-fanout hubs, and writes the same two CSVs.
package btc

import (
	"context"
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

	"github.com/CesarHPMP/graph-viewer/internal/crawl"
	"github.com/CesarHPMP/graph-viewer/internal/labels"
	"github.com/CesarHPMP/graph-viewer/internal/pycsv"
)

const (
	pageSize = 25 // Blockstream returns max 25 confirmed txs per page
	day      = crawl.DaySeconds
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

// ErrFetchFailed means the server never gave a real answer (rate limiting or
// network errors through every retry). It is never treated as "no data".
var ErrFetchFailed = errors.New("fetch failed")

// errBadRequest is the server rejecting an address or transaction as invalid.
// It counts as a failed fetch, so other addresses are marked FETCH_FAILED.
var errBadRequest = fmt.Errorf("%w: the Bitcoin API rejected the request", ErrFetchFailed)

// ---- API ------------------------------------------------------------------

type client struct {
	base  string
	http  *http.Client
	sleep float64
	floor float64 // the --rate-sleep asked for; sleep returns to it
	okRun int     // calls in a row without a 429
	log   crawl.Log
	ctx   context.Context
	seen  map[string]Tx // every transaction fetched, for --analyze
}

// get fetches a URL with backoff on 429s; nil, nil means a confirmed 404.
func (c *client) get(url string) (any, error) {
	const retries, maxBackoff, sustained, cooldown = 8, 120.0, 3, 300.0
	backoff, n429 := 10.0, 0
	for attempt := 0; attempt < retries; attempt++ {
		req, err := http.NewRequestWithContext(c.ctx, "GET", url, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "btc-crawler/1.0")
		resp, err := c.http.Do(req)
		if err == nil && resp.StatusCode == 429 {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			n429++
			c.okRun = 0
			// Public Esplora servers throttle per client: wait longer between
			// calls for the rest of the run, so later calls stop hitting the limit.
			if c.sleep < 4 {
				c.sleep = min(max(c.sleep*2, 1), 4)
				c.log.Errorf("  [!] slowing down: now waiting %ss between calls", strconv.FormatFloat(c.sleep, 'f', -1, 64))
			}
			if n429 >= sustained {
				c.log.Errorf("  [!] sustained rate-limiting detected (%d consecutive 429s). Pausing %ds to let the session recover ...", n429, int(cooldown))
				if err := crawl.Sleep(c.ctx, cooldown); err != nil {
					return nil, err
				}
				backoff, n429 = 10, 0
			} else {
				c.log.Errorf("  [!] rate limited, sleeping %ds (attempt %d/%d) ...", int(backoff), attempt+1, retries)
				if err := crawl.Sleep(c.ctx, backoff); err != nil {
					return nil, err
				}
				backoff = min(backoff*2, maxBackoff)
			}
			continue
		}
		if err == nil {
			n429 = 0
			// After a long stretch without 429s, speed back up step by step.
			if c.okRun++; c.sleep > c.floor && c.okRun >= 25 {
				c.sleep, c.okRun = max(c.floor, c.sleep/2), 0
				c.log.Errorf("  [i] no rate limits lately: now waiting %ss between calls", strconv.FormatFloat(c.sleep, 'f', -1, 64))
			}
			var data any
			func() {
				defer resp.Body.Close()
				if resp.StatusCode == 404 {
					data, err = nil, nil
					return
				}
				if resp.StatusCode == 400 { // a malformed address or txid: retrying can't help
					b, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
					err = fmt.Errorf("%w: %s", errBadRequest, strings.TrimSpace(string(b)))
					return
				}
				if resp.StatusCode >= 400 {
					err = fmt.Errorf("%d %s for url: %s", resp.StatusCode, http.StatusText(resp.StatusCode), url)
					return
				}
				d := json.NewDecoder(resp.Body)
				d.UseNumber()
				err = d.Decode(&data)
			}()
			if errors.Is(err, errBadRequest) {
				return nil, err
			}
			if err == nil {
				if resp.StatusCode == 404 {
					return nil, nil
				}
				return data, crawl.Sleep(c.ctx, c.sleep)
			}
		}
		if c.ctx.Err() != nil {
			return nil, c.ctx.Err()
		}
		c.log.Errorf("  [!] request failed (%s): %v", url, err)
		if err := crawl.Sleep(c.ctx, c.sleep*float64(attempt+1)); err != nil {
			return nil, err
		}
	}
	return nil, fmt.Errorf("%w: exhausted %d retries fetching %s -- server kept rate-limiting or erroring. Do NOT treat this as 'no data.'", ErrFetchFailed, retries, url)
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
		list, _ := data.([]any)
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

// HopSeen asks the Esplora server at base whether transaction txid spends
// from one address and pays the other, so a saved trace can be checked
// against a second source, pausing HopSleep seconds after each answer. A
// transaction the server does not know is ErrTxNotFound. rt carries the
// request, so it can be logged.
func HopSeen(ctx context.Context, rt http.RoundTripper, base, txid, from, to string) (bool, error) {
	quiet := crawl.Log{Out: io.Discard, Err: io.Discard}
	c := &client{base: base, http: &http.Client{Timeout: 30 * time.Second, Transport: rt}, sleep: HopSleep, floor: HopSleep, log: quiet, ctx: ctx}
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

func determineSeedReceivedAt(seed string, txs []Tx, anchor, start string, log crawl.Log) (int64, string, error) {
	if anchor != "" {
		ts, err := crawl.ParseDate(anchor)
		return ts, "user-specified exact date " + anchor, err
	}
	pays := func(t Tx) bool { return set(t.outputs())[seed] }
	if start != "" {
		floor, err := crawl.ParseDate(start)
		if err != nil {
			return 0, "", err
		}
		var incoming, any []int64
		for _, t := range txs {
			if ts := t.time(); ts != 0 && ts >= floor {
				any = append(any, ts)
				if pays(t) {
					incoming = append(incoming, ts)
				}
			}
		}
		if len(incoming) > 0 {
			return maxOf(incoming), "most recent INCOMING tx on/after --start-date " + start, nil
		}
		if len(any) > 0 {
			return maxOf(any), "no incoming tx on/after --start-date; used most recent tx of any kind", nil
		}
		log.Errorf("  [!] no transactions found on/after --start-date %s; falling back to auto-detection", start)
	}
	var incoming, all []int64
	for _, t := range txs {
		if ts := t.time(); ts != 0 {
			all = append(all, ts)
			if pays(t) {
				incoming = append(incoming, ts)
			}
		}
	}
	if len(incoming) > 0 {
		return crawl.MedianInt(incoming), "median of seed's INCOMING tx timestamps", nil
	}
	if len(all) > 0 {
		return crawl.MedianInt(all), "seed had no incoming txs -- used median of all txs", nil
	}
	return time.Now().Unix(), "seed had no transactions -- defaulted to now()", nil
}

func maxOf(v []int64) int64 {
	m := v[0]
	for _, x := range v[1:] {
		if x > m {
			m = x
		}
	}
	return m
}

// ---- crawl ----------------------------------------------------------------

type hubResult struct {
	isHub        bool
	reason       string
	dSend, dRecv pycsv.Value // nil | int64
}

// Node is one row of the nodes CSV.
type Node struct {
	Address            string
	Role               string
	MinDepth           int64
	ReceivedAt         pycsv.Value
	HubReason          string
	DistinctSenders    pycsv.Value
	DistinctRecipients pycsv.Value
	ChangeCandidate    pycsv.Value // nil | bool
}

type queued struct {
	addr       string
	depth      int64
	receivedAt int64
	txs        []Tx
	hasTxs     bool // Python: cached_txs is not None (an empty list still counts)
	ancestors  map[string]bool
	truncated  bool
	base       int64 // depth offset of the frontier entry this came from
}

type frontierItem struct {
	addr       string
	receivedAt int64
	role       string
	base       int64 // depth of this address in the earlier run
}

type crawler struct {
	cfg         Config
	c           *client
	log         crawl.Log
	visited     map[string]bool
	visitedN    int
	hubCache    map[string]hubResult
	rows        []*pycsv.Row
	nodes       map[string]*Node
	nodeOrder   []string
	depthOffset int64
	unfinished  string // address being expanded when the run was stopped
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

func (k *crawler) recordNode(addr, role string, depth int64, recv pycsv.Value, hubReason string, dSend, dRecv pycsv.Value, change bool) {
	abs := depth + k.depthOffset
	n, ok := k.nodes[addr]
	if !ok {
		k.nodes[addr] = &Node{addr, role, abs, recv, hubReason, dSend, dRecv, change}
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
	if change {
		n.ChangeCandidate = true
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
	r := hubResult{false, "", ds, dr}
	if len(senders) > th || len(recipients) > th {
		r = hubResult{true, "high_fanout", ds, dr}
	} else if truncated {
		r = hubResult{true, "history_truncated", ds, dr}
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
		return r, []Tx{}, true, false, nil
	}
	th := int64(k.cfg.HubFanoutThreshold)
	count, err := k.c.addressStats(addr)
	if err != nil {
		return hubResult{}, nil, false, false, err
	}
	if count >= 0 && count >= th*20 {
		r := hubResult{true, "high_tx_volume", nil, nil}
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
		f = append(f, frontierItem{p.addr, ts, "SEED", 0})
	}
	if len(f) == 0 {
		k.log.Errorf("  [!] no spendable output addresses found in %s", txid)
	}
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
				k.recordNode(it.addr, "SEED", 0, it.receivedAt, "", nil, nil, false)
				queue = append(queue, queued{it.addr, 0, it.receivedAt, nil, false, map[string]bool{it.addr: true}, false, 0})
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
			recv, source, err := determineSeedReceivedAt(seed, txs, k.cfg.AnchorDate, k.cfg.StartDate, k.log)
			if err != nil {
				return err
			}
			k.log.Printf("[anchor] seed received_at = %s  (%s)\n", crawl.ISO(recv), source)
			k.recordNode(seed, "SEED", 0, recv, "", nil, nil, false)
			if txs == nil {
				txs = []Tx{}
			}
			queue = append(queue, queued{seed, 0, recv, txs, true, map[string]bool{seed: true}, truncated, 0})
		}
	} else {
		k.log.Printf("[resume] re-queuing %d frontier address(es) as new depth 0 (depth_offset=%d)\n", len(frontier), k.depthOffset)
		for _, f := range frontier {
			if f.role == "HUB_TERMINAL" {
				k.log.Printf("  [skip] %s is a frozen HUB_TERMINAL", f.addr)
				continue
			}
			if k.visited[f.addr] {
				delete(k.visited, f.addr)
				k.visitedN--
			}
			queue = append(queue, queued{f.addr, 0, f.receivedAt, nil, false, map[string]bool{f.addr: true}, false, f.base})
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
		w := k.cfg.WindowDays * day
		lo, hi := q.receivedAt-w, q.receivedAt+w
		switch k.cfg.Direction {
		case "forward":
			lo = q.receivedAt
		case "backward":
			hi = q.receivedAt
		}
		k.log.Printf("[depth %d] %s  received_at=%s  window=[%s .. %s]  (%d/%d visited)",
			depth, addr, crawl.ISO(q.receivedAt), crawl.ISO(lo), crawl.ISO(hi), k.visitedN, k.cfg.MaxAddresses)

		var h hubResult
		txs := q.txs
		if q.hasTxs {
			h = k.classifyHub(addr, txs, q.truncated)
		} else {
			var err error
			h, txs, _, _, err = k.classifyFast(addr)
			if errors.Is(err, ErrFetchFailed) {
				k.log.Errorf("  [!] giving up on %s after repeated failures: %v", addr, err)
				k.recordNode(addr, "FETCH_FAILED", depth, q.receivedAt, "", nil, nil, false)
				continue
			} else if err != nil {
				return err
			}
		}
		if h.isHub && (k.nodes[addr] == nil || k.nodes[addr].Role != "SEED") {
			k.recordNode(addr, "HUB_TERMINAL", depth, q.receivedAt, h.reason, h.dSend, h.dRecv, false)
			k.log.Printf("  [hub] %s flagged as HUB_TERMINAL (%s)", addr, h.reason)
			continue
		} else if k.nodes[addr] == nil {
			role := "SEED"
			if depth > 0 {
				role = "PATH"
			}
			k.recordNode(addr, role, depth, q.receivedAt, "", h.dSend, h.dRecv, false)
		}

		for _, t := range txs {
			ts := t.time()
			if ts == 0 {
				continue
			}
			inWin := lo <= ts && ts <= hi
			txid := t.txid()
			dt := crawl.UTC(ts)
			ins, outs := t.inputs(), t.outputs()
			inSet, outSet := set(ins), set(outs)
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
			if q.receivedAt != 0 {
				dwell = ts - q.receivedAt
			}
			for _, in := range ins {
				for _, out := range outs {
					change, reason := false, ""
					if inSet[out.addr] {
						change, reason = true, "self_change"
					} else if q.ancestors[out.addr] {
						change, reason = true, "round_trip"
					}
					r := pycsv.NewRow()
					vals := []pycsv.Value{txid, ts, dt, in.addr, out.addr, satToBTC(in.sat), satToBTC(out.sat), fee, addr, q.receivedAt, lo, hi, depth + k.depthOffset, inWin, change, reason, false, "", dwell}
					for i, f := range edgeFields {
						r.Set(f, vals[i])
					}
					k.rows = append(k.rows, r)
				}
			}
			if !inWin || depth >= int64(k.cfg.Depth) {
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
						k.recordNode(a, "FETCH_FAILED", depth+1, ts, "", nil, nil, change)
						continue
					} else if err != nil {
						return err
					}
					if hh.isHub {
						markHub(func(r *pycsv.Row) bool { return r.String("to") == a }, hh.reason)
						k.recordNode(a, "HUB_TERMINAL", depth+1, ts, hh.reason, hh.dSend, hh.dRecv, change)
						continue
					}
					k.recordNode(a, "PATH", depth+1, ts, "", hh.dSend, hh.dRecv, change)
					if change {
						k.log.Printf("  [change] %s flagged as change candidate (%s), not expanding", a, reason)
						continue
					}
					queue = append(queue, queued{a, depth + 1, ts, otxs, has, newAnc, trunc, q.base})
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
						k.recordNode(a, "FETCH_FAILED", depth+1, ts, "", nil, nil, false)
						continue
					} else if err != nil {
						return err
					}
					if hh.isHub {
						markHub(func(r *pycsv.Row) bool { return r.String("from") == a }, hh.reason)
						k.recordNode(a, "HUB_TERMINAL", depth+1, ts, hh.reason, hh.dSend, hh.dRecv, false)
						continue
					}
					k.recordNode(a, "PATH", depth+1, ts, "", hh.dSend, hh.dRecv, false)
					queue = append(queue, queued{a, depth + 1, ts, itxs, has, newAnc, trunc, q.base})
				}
			}
		}
	}
	return nil
}

// ---- resume ---------------------------------------------------------------

func parseIntV(v string) pycsv.Value {
	if v == "" || v == "None" {
		return nil
	}
	n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil {
		return nil
	}
	return n
}

func (k *crawler) loadResume() ([]frontierItem, error) {
	_, nrows, err := pycsv.ReadFile(k.cfg.ResumeFromNodes)
	if err != nil {
		return nil, err
	}
	for _, r := range nrows {
		a := r.String("address")
		depth, _ := parseIntV(r.String("min_depth_seen")).(int64)
		var change pycsv.Value
		if s := r.String("change_candidate"); s != "" && s != "None" {
			change = s == "True" || s == "true" || s == "1"
		}
		if _, seen := k.nodes[a]; !seen {
			k.nodeOrder = append(k.nodeOrder, a)
		}
		k.nodes[a] = &Node{a, r.String("role"), depth, parseIntV(r.String("received_at")), r.String("hub_reason"),
			parseIntV(r.String("distinct_senders")), parseIntV(r.String("distinct_recipients")), change}
	}
	_, erows, err := pycsv.ReadFile(k.cfg.ResumeFromEdges)
	if err != nil {
		return nil, err
	}
	for _, r := range erows {
		for _, c := range []string{"block_time", "node_received_at", "node_window_low", "node_window_high", "discovered_from_node_depth", "dwell_seconds"} {
			r.Set(c, parseIntV(r.String(c)))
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
	}
	for _, a := range k.nodeOrder {
		k.visit(a)
	}
	if len(k.nodes) == 0 {
		return []frontierItem{}, nil
	}
	if k.cfg.ResumeUnexpanded {
		return k.unexpandedFrontier(func(r *pycsv.Row) bool { return true }), nil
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
			recv, _ := n.ReceivedAt.(int64)
			frontier = append(frontier, frontierItem{a, recv, n.Role, deepest})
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
			http:  &http.Client{Timeout: 30 * time.Second, Transport: cfg.Transport},
			sleep: cfg.RateSleep, floor: cfg.RateSleep, log: log, ctx: ctx,
		},
		visited: map[string]bool{}, hubCache: map[string]hubResult{}, nodes: map[string]*Node{}, exclude: map[string]bool{},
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
			k.an.entity = labels.Lookup(lctx, "bitcoin", k.labelCandidates(), cfg.LookupLimit, cfg.Transport, log)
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
	nodeFields := []string{"address", "role", "min_depth_seen", "received_at", "hub_reason", "distinct_senders", "distinct_recipients", "change_candidate"}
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
	hubs, paths, failed := 0, 0, 0
	for _, a := range k.nodeOrder {
		n := k.nodes[a]
		r := pycsv.NewRow()
		for i, v := range []pycsv.Value{n.Address, n.Role, n.MinDepth, n.ReceivedAt, n.HubReason, n.DistinctSenders, n.DistinctRecipients, n.ChangeCandidate} {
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
			paths++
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
	log.Printf("  expanded: %d   hub/terminal: %d%s", paths, hubs, extra)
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
	{Name: "--start-date", Kind: "str", Help: "YYYY-MM-DD: ignore txs before this date when finding the seed's received_at"},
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
	{Name: "--resume-unexpanded", Kind: "flag", Help: "On resume, continue from every address the earlier run found but did not expand (e.g. after stopping it), not just its deepest level"},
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
		if expanded[a] || n.Role == "HUB_TERMINAL" || n.ChangeCandidate == true {
			continue // change outputs are never expanded, by design
		}
		recv, _ := n.ReceivedAt.(int64)
		frontier = append(frontier, frontierItem{a, recv, n.Role, n.MinDepth})
		if k.depthOffset < 0 || n.MinDepth < k.depthOffset {
			k.depthOffset = n.MinDepth
		}
	}
	if k.depthOffset < 0 {
		k.depthOffset = 0
	}
	return frontier
}
