// Package osint looks up what is publicly known about the addresses a crawl
// found: sanctions, balances, owner names, public mentions and scam reports.
// It is the Go version of osint_addresses.py, run like a crawl so every
// lookup lands in the audit log.
//
// Sources (each can be skipped):
//
//   - OFAC SDN list: the US Treasury's sanctions list, downloaded once per
//     run (sdn.xml), every "Digital Currency Address" entry.
//   - Balances: Esplora for Bitcoin, Etherscan for Ethereum (key), TronGrid
//     for Tron (TRX and USDT).
//   - Etherscan public name tags (Ethereum, scraped from the address page's
//     title; best effort, the page can change or refuse automated requests).
//   - CryptoLabel: free database of known owners (Bitcoin, Ethereum, Tron).
//   - GitHub code search (token): the address appearing in public code.
//   - Chainabuse scam reports (key; the free tier allows 10 calls a month).
package osint

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"github.com/CesarHPMP/graph-viewer/internal/tags"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/CesarHPMP/graph-viewer/internal/crawl"
	"github.com/CesarHPMP/graph-viewer/internal/eth"
	"github.com/CesarHPMP/graph-viewer/internal/labels"
	"github.com/CesarHPMP/graph-viewer/internal/pycsv"
	"github.com/CesarHPMP/graph-viewer/internal/tron"
)

// Endpoints; tests point them at a mock.
var (
	OFACURL       = "https://sanctionslistservice.ofac.treas.gov/api/publicationpreview/exports/sdn.xml"
	EtherscanAPI  = "https://api.etherscan.io/v2/api"
	EtherscanPage = "https://etherscan.io/address/"
	TronGridAPI   = "https://api.trongrid.io"
	GitHubAPI     = "https://api.github.com"
	ChainabuseAPI = "https://api.chainabuse.com/v0"
)

const usdtTron = tron.USDT

// Options is the osint command's option list.
var Options = []crawl.Opt{
	{Name: "--nodes", Kind: "list", Required: true, Help: "Nodes CSV(s) from a crawl (eth, btc or tron); each address's chain is taken from its format, and an EVM address's network from a network column, if there is one"},
	{Name: "--network", Kind: "str", Default: "ethereum", Help: "Network of the EVM addresses whose row names none (see eth --network)"},
	{Name: "--out", Kind: "str", Default: "osint.csv", Help: "One row per address: flags and findings (the viewer adds them to the entities)"},
	{Name: "--json-out", Kind: "str", Default: "", Help: "Full findings as JSON (default: the --out name with .json)"},
	{Name: "--limit", Kind: "int", Default: 300, Help: "Most addresses to look up"},
	{Name: "--only", Kind: "list", Help: "Look up only these addresses or transaction hashes (for example the ones selected in the viewer)"},
	{Name: "--txs", Kind: "list", Help: "Edges CSV(s) from a crawl: also search the web and forums for their transaction hashes"},
	{Name: "--etherscan-key", Kind: "str", Help: "Etherscan API key, for Ethereum balances and contract checks"},
	{Name: "--trongrid-key", Kind: "str", Help: "TronGrid API key (optional, faster)"},
	{Name: "--github-token", Kind: "str", Help: "GitHub token, to search public code for each address (code search allows about 10 searches a minute)"},
	{Name: "--chainabuse-key", Kind: "str", Help: "Chainabuse API key, to count scam reports (the free key allows 10 calls a month)"},
	{Name: "--reddit-id", Kind: "str", Help: "Reddit app id (a free \"script\" app at reddit.com/prefs/apps), to search Reddit for mentions"},
	{Name: "--reddit-secret", Kind: "str", Help: "Reddit app secret, with --reddit-id"},
	{Name: "--web-search-key", Kind: "str", Help: "Brave Search or Tavily API key, to search the whole web for mentions"},
	{Name: "--web-search", Kind: "str", Default: "brave", Choices: []string{"brave", "tavily"}, Help: "Which web search --web-search-key is for"},
	{Name: "--chainabuse-limit", Kind: "int", Default: 5, Help: "Most addresses to check on Chainabuse (sanctioned and flagged addresses go first)"},
	{Name: "--api-base", Kind: "str", Default: "blockstream", Help: "Bitcoin data source: blockstream, mempool, or a full Esplora URL"},
	{Name: "--ofac-file", Kind: "str", Help: "Use this copy of OFAC's sdn.xml instead of downloading it"},
	{Name: "--tags-dir", Kind: "str", Help: "Tag library folder (default ~/.graph-viewer/tags; fill it with \"graph-viewer tags update\")"},
	{Name: "--skip", Kind: "list", Help: "Sources to skip: library (local tag library), ofac, balance, tags (Etherscan name tags), cryptolabel, github, chainabuse, mentions (all of them), bitcointalk, hackernews, reddit, web"},
	{Name: "--flag-balance-btc", Kind: "float", Default: 0.5, Help: "Flag HIGH_BALANCE above this many BTC"},
	{Name: "--flag-balance-eth", Kind: "float", Default: 10.0, Help: "Flag HIGH_BALANCE above this many ETH"},
	{Name: "--flag-balance-usdt", Kind: "float", Default: 10000.0, Help: "Flag HIGH_BALANCE above this many USDT (Tron) or USDT plus USDC (Ethereum)"},
	{Name: "--rate-sleep", Kind: "float", Default: 0.35, Help: "Seconds between calls to the same service"},
	{Name: "--audit", Kind: "str", Help: "Folder for a forensic audit log of every lookup (see crawl --audit)"},
	{Name: "--no-evidence", Kind: "flag", Help: "With --audit, keep only hashes of responses, not the responses"},
	{Name: "--ots", Kind: "flag", Help: "With --audit, anchor the log in Bitcoin with OpenTimestamps"},
	{Name: "--tsa", Kind: "str", Help: "With --audit, RFC 3161 timestamp from this authority (freetsa or a URL)"},
}

// Desc describes the command.
const Desc = "Look up what is publicly known about a crawl's addresses: OFAC sanctions, balances, owner names (Etherscan tags, CryptoLabel), mentions in public GitHub code and Chainabuse scam reports"

// Config holds the options.
type Config struct {
	Nodes, Txs                 []string
	Network                    string
	RedditID, RedditSecret     string
	WebKey, WebProvider        string
	Out, JSONOut               string
	Limit                      int
	Only                       []string
	EtherscanKey, TronGridKey  string
	GitHubToken, ChainabuseKey string
	ChainabuseLimit            int
	APIBase                    string
	OFACFile                   string
	TagsDir                    string
	Skip                       map[string]bool
	FlagBTC, FlagETH, FlagUSDT float64
	RateSleep                  float64
	Transport                  http.RoundTripper
}

// ConfigFrom converts parsed options.
func ConfigFrom(a crawl.Args) Config {
	c := Config{
		Nodes: a.List("--nodes"), Network: a.Str("--network"), Txs: a.List("--txs"), RedditID: a.Str("--reddit-id"), RedditSecret: a.Str("--reddit-secret"),
		WebKey: a.Str("--web-search-key"), WebProvider: a.Str("--web-search"), Out: a.Str("--out"), JSONOut: a.Str("--json-out"), Limit: a.Int("--limit"), Only: a.List("--only"),
		EtherscanKey: a.Str("--etherscan-key"), TronGridKey: a.Str("--trongrid-key"), GitHubToken: a.Str("--github-token"),
		ChainabuseKey: a.Str("--chainabuse-key"), ChainabuseLimit: a.Int("--chainabuse-limit"), APIBase: a.Str("--api-base"),
		OFACFile: a.Str("--ofac-file"), TagsDir: a.Str("--tags-dir"), Skip: map[string]bool{},
		FlagBTC: a.Float("--flag-balance-btc"), FlagETH: a.Float("--flag-balance-eth"), FlagUSDT: a.Float("--flag-balance-usdt"),
		RateSleep: a.Float("--rate-sleep"),
	}
	for _, s := range a.List("--skip") {
		for _, x := range strings.Split(s, ",") { // "--skip a b" and "--skip a,b" both work
			if x = strings.TrimSpace(x); x != "" {
				c.Skip[strings.ToLower(x)] = true
			}
		}
	}
	if c.JSONOut == "" {
		c.JSONOut = strings.TrimSuffix(c.Out, ".csv") + ".json"
	}
	return c
}

// Secrets returns the keys to hide in logs.
func (c Config) Secrets() []string {
	return []string{c.EtherscanKey, c.TronGridKey, c.GitHubToken, c.ChainabuseKey, c.RedditSecret, c.WebKey}
}

// Finding is everything found about one address.
type Finding struct {
	Address    string         `json:"address"`
	Chain      string         `json:"chain"`
	Network    string         `json:"network,omitempty"` // the EVM network asked, "ethereum" or another
	Role       string         `json:"role,omitempty"`
	Flags      []string       `json:"flags"`
	Sanctions  []Sanction     `json:"ofac,omitempty"`
	Balance    *Balance       `json:"balance,omitempty"`
	Tag        string         `json:"etherscan_tag,omitempty"`
	Owner      *labels.Entity `json:"cryptolabel,omitempty"`
	GitHub     *GitHubHits    `json:"github,omitempty"`
	Chainabuse *AbuseReports  `json:"chainabuse,omitempty"`
	Mentions   *Mentions      `json:"mentions,omitempty"`
	LocalTags  []tags.Tag     `json:"tags,omitempty"`
	Frozen     []Frozen       `json:"frozen,omitempty"`
	FrozenAsOf string         `json:"frozen_checked_at,omitempty"` // UTC time the freeze check read the contracts
	Delegation *Delegation    `json:"eip7702,omitempty"`
	Blacklist  []BlackEvent   `json:"usdt_blacklist_history,omitempty"`
	Activator  *Activator     `json:"tron_activator,omitempty"`
	Checked    []string       `json:"checked,omitempty"`      // sources that answered
	Unchecked  []string       `json:"inconclusive,omitempty"` // sources that failed or were not asked; never read as clean
	Errors     []string       `json:"errors,omitempty"`
}

// Sanction is one OFAC SDN entry listing the address.
type Sanction struct {
	Name     string   `json:"name"`
	Programs []string `json:"programs"`
	IDType   string   `json:"id_type"`
	UID      string   `json:"sdn_uid"`
}

// Balance is the address's current holdings and activity.
type Balance struct {
	Amount     float64 `json:"amount"`
	Unit       string  `json:"unit"`
	USDT       float64 `json:"usdt,omitempty"`
	USDC       float64 `json:"usdc,omitempty"` // Ethereum
	TxCount    int64   `json:"tx_count,omitempty"`
	Received   float64 `json:"total_received,omitempty"`
	IsContract bool    `json:"is_contract,omitempty"`
}

// GitHubHits is a public code search for the address.
type GitHubHits struct {
	Total int      `json:"total"`
	URLs  []string `json:"urls,omitempty"`
}

// AbuseReports is the Chainabuse report count and categories.
type AbuseReports struct {
	Count      int      `json:"count"`
	Categories []string `json:"categories,omitempty"`
}

// ChainOf guesses an address's chain from its format; "tx" is a
// transaction hash.
func ChainOf(a string) string {
	switch {
	case txRe.MatchString(a):
		return "tx"
	case strings.HasPrefix(a, "0x") && len(a) == 42:
		return "eth"
	case strings.HasPrefix(a, "T") && len(a) == 34:
		return "tron"
	}
	return "btc"
}

var txRe = regexp.MustCompile(`^(0x)?[0-9a-fA-F]{64}$`)

type runner struct {
	ofacAsOf    string
	redditTok   string
	redditExp   time.Time
	cfg         Config
	log         crawl.Log
	hc          *http.Client
	ctx         context.Context
	ofac        map[string][]Sanction
	ofacErr     error           // why the list was not loaded; errSkipped once told
	libErr      error           // the same for the tag library
	dead        map[string]bool // hosts that refused or stopped answering in this run
	lib         *tags.Library
	sources     map[string]string                  // contract (hex, no 0x) -> "yes", "no" or "unknown": source verified on Etherscan
	black       map[string]map[string][]BlackEvent // chain -> address (lower case) -> USDT blacklist events
	blackErr    map[string]error
	busyFunders map[string]bool // Tron funder -> sent busyFunder or more transactions
	hubs        map[string]bool // addresses the crawl marked as hubs
}

// Run looks up every address and writes the CSV and JSON.
func Run(ctx context.Context, cfg Config, log crawl.Log) error {
	r := &runner{busyFunders: map[string]bool{}, hubs: map[string]bool{}, black: map[string]map[string][]BlackEvent{}, blackErr: map[string]error{}, sources: map[string]string{}, cfg: cfg, log: log, ctx: ctx, hc: &http.Client{Timeout: 60 * time.Second, Transport: cfg.Transport}}
	items, err := r.addresses()
	if err != nil {
		return err
	}
	log.Printf("[osint] %d address(es) to look up", len(items))
	for _, f := range items {
		r.hubs[f.Address] = f.Role == "HUB_TERMINAL"
	}
	if !cfg.Skip["ofac"] {
		if r.ofacErr = r.loadOFAC(); r.ofacErr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			log.Errorf("  [!] OFAC list not loaded: %v (sanctions NOT checked)", r.ofacErr)
		}
	}
	if !cfg.Skip["library"] {
		r.library(items)
	}
	var stopErr error
	done := 0
	for i, f := range items {
		if ctx.Err() != nil {
			stopErr = ctx.Err()
			break
		}
		r.basic(f)
		done = i + 1
		if done%25 == 0 {
			log.Printf("[osint] %d/%d done", done, len(items))
		}
	}
	items = items[:done]
	if !cfg.Skip["mentions"] && stopErr == nil {
		r.mentions(items)
		if ctx.Err() != nil {
			stopErr = ctx.Err()
		}
	}
	if !cfg.Skip["cryptolabel"] && stopErr == nil {
		r.owners(items)
	}
	if cfg.GitHubToken != "" && !cfg.Skip["github"] && stopErr == nil {
		r.github(items)
	}
	if cfg.ChainabuseKey != "" && !cfg.Skip["chainabuse"] && stopErr == nil {
		r.chainabuse(items)
	}
	for _, f := range items {
		for _, s := range r.wanted(f) {
			if !slices.Contains(f.Checked, s) && !slices.Contains(f.Unchecked, s) {
				f.Unchecked = append(f.Unchecked, s)
			}
		}
		r.flag(f) // reads what is unchecked
	}
	if len(items) == 0 {
		return stopErr
	}
	if err := r.write(items); err != nil {
		return err
	}
	return stopErr
}

func (r *runner) addresses() ([]*Finding, error) {
	only := map[string]bool{}
	for _, a := range r.cfg.Only {
		only[a] = true
		only[strings.ToLower(a)] = true
	}
	var out []*Finding
	seen := map[string]bool{}
	for _, p := range r.cfg.Nodes {
		_, rows, err := pycsv.ReadFile(p)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			a := strings.TrimSpace(row.String("address"))
			if a == "" {
				a = strings.TrimSpace(row.String("id"))
			}
			if a == "" || seen[a] {
				continue
			}
			ch := ChainOf(a)
			if ch == "eth" {
				a = strings.ToLower(a)
			}
			if len(only) > 0 && !only[a] {
				continue
			}
			seen[a] = true
			out = append(out, r.finding(a, row.String("role"), row.String("network")))
		}
	}
	for _, p := range r.cfg.Txs {
		_, rows, err := pycsv.ReadFile(p)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			h := strings.TrimSpace(row.String("tx_hash"))
			if strings.HasPrefix(h, "0x") {
				h = strings.ToLower(h)
			}
			if h == "" || seen[h] || !txRe.MatchString(h) || (len(only) > 0 && !only[h]) {
				continue
			}
			seen[h] = true
			out = append(out, &Finding{Address: h, Chain: "tx", Role: "TRANSACTION"})
		}
	}
	for _, a := range r.cfg.Only { // selected addresses not in any nodes file
		a = strings.TrimSpace(a)
		if ChainOf(a) == "eth" || strings.HasPrefix(a, "0x") {
			a = strings.ToLower(a)
		}
		if a != "" && !seen[a] {
			seen[a] = true
			out = append(out, r.finding(a, "", ""))
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no addresses found in the nodes file(s)")
	}
	if r.cfg.Limit > 0 && len(out) > r.cfg.Limit {
		r.log.Errorf("  [osint] looking up the first %d of %d addresses (--limit)", r.cfg.Limit, len(out))
		out = out[:r.cfg.Limit]
	}
	return out, nil
}

// finding starts an address's finding. networks lists the EVM networks its
// links are on, separated by ";": the first is asked, the others are not.
func (r *runner) finding(address, role, networks string) *Finding {
	f := &Finding{Address: address, Chain: ChainOf(address), Role: role}
	if f.Chain != "eth" {
		return f
	}
	for i, name := range strings.Split(cmp.Or(networks, r.cfg.Network), ";") {
		if n, err := eth.FindNetwork(name); err == nil {
			name = n.Name
		}
		if i == 0 {
			f.Network = name
		} else {
			f.Unchecked = append(f.Unchecked, "network "+name)
		}
	}
	return f
}

// onEthereum says whether f can be asked about in the sources that only know
// Ethereum: the stablecoin contracts, name tags and CryptoLabel.
func (f *Finding) onEthereum() bool { return f.Network == eth.Networks[0].Name }

// ---- HTTP --------------------------------------------------------------------

func (r *runner) get(u string, hdr map[string]string) ([]byte, int, error) {
	return r.send("GET", u, nil, hdr)
}

func (r *runner) send(method, u string, body []byte, hdr map[string]string) ([]byte, int, error) {
	return r.fetch(method, u, body, hdr, nil)
}

// errSkipped is a lookup not made, because its source already failed in this run.
var errSkipped = errors.New("not asked")

// giveUpAfter is how long one lookup may take, retries included: long enough
// for crawl.Fetch's 5-minute pause after three rate limits in a row.
var giveUpAfter = 6 * time.Minute

// fetch makes a request, retrying failures (see crawl.Fetch). A host that
// refuses or never answers is not asked again in this run.
func (r *runner) fetch(method, u string, body []byte, hdr map[string]string, limited func([]byte) bool) ([]byte, int, error) {
	p, err := url.Parse(u)
	if err != nil {
		return nil, 0, err
	}
	if r.dead[p.Host] {
		return nil, 0, errSkipped
	}
	ctx, cancel := context.WithTimeout(r.ctx, giveUpAfter)
	defer cancel()
	b, code, err := r.request(ctx, method, u, body, hdr, limited)
	if r.ctx.Err() != nil || err == nil && code != 401 && code != 402 && code != 403 {
		return b, code, err
	}
	if r.dead == nil {
		r.dead = map[string]bool{}
	}
	r.dead[p.Host] = true
	if errors.Is(err, context.DeadlineExceeded) {
		err = fmt.Errorf("no answer in %s, retries included", giveUpAfter)
	}
	r.log.Errorf("  [!] %s refused or did not answer (HTTP %d, %v); it is not asked again in this run, and what it did not answer is marked as not checked", p.Host, code, err)
	return b, code, err
}

func (r *runner) request(ctx context.Context, method, u string, body []byte, hdr map[string]string, limited func([]byte) bool) ([]byte, int, error) {
	return crawl.Fetch(ctx, r.hc, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, method, u, bytes.NewReader(body))
		if err == nil {
			req.Header.Set("User-Agent", "graph-viewer (github.com/CesarHPMP/graph-viewer)")
			for k, v := range hdr {
				req.Header.Set(k, v)
			}
		}
		return req, err
	}, limited, nil, crawl.Log{Out: io.Discard, Err: io.Discard})
}

func (r *runner) getJSON(u string, hdr map[string]string, v any) error {
	body, code, err := r.get(u, hdr)
	if err != nil {
		return err
	}
	if code != 200 {
		return fmt.Errorf("HTTP %d", code)
	}
	return json.Unmarshal(body, v)
}

func (r *runner) pause() { _ = crawl.Sleep(r.ctx, r.cfg.RateSleep) }

// ---- OFAC --------------------------------------------------------------------

type sdnList struct {
	Entries []struct {
		UID       string   `xml:"uid"`
		FirstName string   `xml:"firstName"`
		LastName  string   `xml:"lastName"`
		Programs  []string `xml:"programList>program"`
		IDs       []struct {
			Type   string `xml:"idType"`
			Number string `xml:"idNumber"`
		} `xml:"idList>id"`
	} `xml:"sdnEntry"`
}

func (r *runner) loadOFAC() error {
	var data []byte
	var err error
	if r.cfg.OFACFile != "" {
		data, err = os.ReadFile(r.cfg.OFACFile)
		r.log.Printf("[ofac] reading %s", r.cfg.OFACFile)
	} else {
		r.log.Printf("[ofac] downloading the SDN list from the US Treasury (about 30 MB) ...")
		var code int
		data, code, err = r.get(OFACURL, nil)
		if err == nil && code != 200 {
			err = fmt.Errorf("HTTP %d", code)
		}
		cache := OFACCache()
		if err == nil {
			// Keep a copy for offline use.
			if os.MkdirAll(filepath.Dir(cache), 0o755) == nil {
				tmp := cache + ".new"
				if os.WriteFile(tmp, data, 0o644) == nil {
					os.Rename(tmp, cache)
				}
			}
			r.ofacAsOf = time.Now().UTC().Format(time.RFC3339)
		} else if st, cerr := os.Stat(cache); cerr == nil {
			data, err = os.ReadFile(cache)
			r.ofacAsOf = st.ModTime().UTC().Format(time.RFC3339)
			if err == nil {
				sum := sha256.Sum256(data)
				r.log.Printf("[ofac] could not download the list; using the copy saved on %s, %s (SHA-256 %x)", st.ModTime().UTC().Format("2006-01-02 15:04 UTC"), cache, sum)
			}
		}
	}
	if err != nil {
		return err
	}
	var n int
	if r.ofac, n, err = ParseSDN(data); err != nil {
		return err
	}
	r.log.Printf("[ofac] %d sanctioned digital currency address(es) loaded", n)
	return nil
}

// ParseSDN reads OFAC's sdn.xml: every digital currency address, by address
// (EVM ones in lower case), and how many there are.
func ParseSDN(data []byte) (map[string][]Sanction, int, error) {
	var l sdnList
	if err := xml.Unmarshal(data, &l); err != nil {
		return nil, 0, fmt.Errorf("could not read the SDN list: %w", err)
	}
	out := map[string][]Sanction{}
	n := 0
	for _, e := range l.Entries {
		name := strings.TrimSpace(strings.TrimSpace(e.FirstName) + " " + strings.TrimSpace(e.LastName))
		for _, id := range e.IDs {
			if !strings.HasPrefix(id.Type, "Digital Currency Address") || id.Number == "" {
				continue
			}
			k := strings.TrimSpace(id.Number)
			if strings.HasPrefix(k, "0x") {
				k = strings.ToLower(k)
			}
			out[k] = append(out[k], Sanction{Name: name, Programs: e.Programs, IDType: id.Type, UID: e.UID})
			n++
		}
	}
	if n == 0 {
		return nil, 0, errors.New("the SDN list has no digital currency addresses (format changed?)")
	}
	return out, n, nil
}

// ---- per-address lookups ----------------------------------------------------

// check records whether a source answered for an address. What was not asked
// is no error, but it is unchecked all the same.
func (r *runner) check(f *Finding, source string, err error) {
	if err == nil {
		f.Checked = append(f.Checked, source)
		return
	}
	f.Unchecked = append(f.Unchecked, source)
	if !errors.Is(err, errSkipped) && r.ctx.Err() == nil {
		f.Errors = append(f.Errors, source+": "+err.Error())
	}
}

// Sources are the names check uses, in the order the report lists them.
var Sources = []string{"ofac", "library", "balance", "contract code", "stablecoin balance", "freeze", "blacklist history", "activator",
	"etherscan tags", "cryptolabel", "github", "chainabuse", "bitcointalk", "hackernews", "reddit", "web"}

// wanted lists the sources this run was asked to check for f.
func (r *runner) wanted(f *Finding) []string {
	eth, tron, address := f.Chain == "eth", f.Chain == "tron", f.Chain != "tx"
	balance := address && !r.cfg.Skip["balance"]
	on := map[string]bool{
		"ofac": address && !r.cfg.Skip["ofac"], "library": address && !r.cfg.Skip["library"],
		"balance": balance, "contract code": balance && eth, "stablecoin balance": balance && eth,
		"freeze": balance && (eth || tron), "blacklist history": balance && (eth || tron), "activator": balance && tron,
		"etherscan tags": eth && !r.cfg.Skip["tags"], "cryptolabel": address && !r.cfg.Skip["cryptolabel"],
		"github": r.cfg.GitHubToken != "" && !r.cfg.Skip["github"], "chainabuse": address && r.cfg.ChainabuseKey != "" && !r.cfg.Skip["chainabuse"],
	}
	for _, s := range r.mentionSources() {
		on[s] = true
	}
	var out []string
	for _, s := range Sources {
		if on[s] {
			out = append(out, s)
		}
	}
	return out
}

func (r *runner) basic(f *Finding) {
	if f.Chain == "tx" {
		return // sanctions, balances and tags are about addresses
	}
	if !r.cfg.Skip["library"] {
		if r.check(f, "library", r.libErr); r.libErr != nil {
			r.libErr = errSkipped
		}
	}
	if !r.cfg.Skip["ofac"] {
		if r.check(f, "ofac", r.ofacErr); r.ofacErr != nil {
			r.ofacErr = errSkipped
		}
		f.Sanctions = r.ofac[f.Address]
		if len(f.Sanctions) > 0 {
			r.log.Errorf("  [!] SANCTIONED: %s is on the OFAC SDN list (%s)", f.Address, f.Sanctions[0].Name)
		}
	}
	if !r.cfg.Skip["balance"] {
		switch {
		case f.Chain == "btc":
			r.check(f, "balance", r.btcBalance(f))
		case f.Chain == "eth" && r.cfg.EtherscanKey != "":
			err := r.ethBalance(f)
			if r.check(f, "balance", err); err == nil {
				r.check(f, "contract code", r.contractCode(f))
				if f.onEthereum() {
					r.check(f, "stablecoin balance", r.ethStablecoins(f))
				}
			}
		case f.Chain == "tron":
			err := r.tronBalance(f)
			if r.check(f, "balance", err); err == nil {
				r.check(f, "activator", r.activator(f))
			}
		}
		r.freezes(f)
	}
	if f.onEthereum() && !r.cfg.Skip["tags"] {
		r.check(f, "etherscan tags", r.ethTag(f))
	}
}

func esplora(v string) string {
	switch v {
	case "", "blockstream":
		return "https://blockstream.info/api"
	case "mempool":
		return "https://mempool.space/api"
	}
	return strings.TrimRight(v, "/")
}

func (r *runner) btcBalance(f *Finding) error {
	var d struct {
		Chain struct {
			Funded  int64 `json:"funded_txo_sum"`
			Spent   int64 `json:"spent_txo_sum"`
			TxCount int64 `json:"tx_count"`
		} `json:"chain_stats"`
	}
	err := r.getJSON(esplora(r.cfg.APIBase)+"/address/"+url.PathEscape(f.Address), nil, &d)
	if err != nil {
		return err
	}
	r.pause()
	c := d.Chain
	f.Balance = &Balance{Amount: float64(c.Funded-c.Spent) / 1e8, Unit: "BTC", TxCount: c.TxCount, Received: float64(c.Funded) / 1e8}
	return nil
}

// etherscan asks Etherscan about one network. One it doesn't know is an
// error, never a question about Ethereum.
func (r *runner) etherscan(network string, params url.Values, v any) error {
	n, err := eth.FindNetwork(network)
	if err != nil {
		return err
	}
	params.Set("chainid", n.ID)
	params.Set("apikey", r.cfg.EtherscanKey)
	body, code, err := r.fetch("GET", EtherscanAPI+"?"+params.Encode(), nil, nil, crawl.EtherscanRateLimited)
	if err != nil {
		return err
	}
	r.pause()
	if code != 200 {
		return fmt.Errorf("HTTP %d", code)
	}
	return json.Unmarshal(body, v)
}

func (r *runner) ethBalance(f *Finding) error {
	var b struct{ Status, Message, Result string }
	if err := r.etherscan(f.Network, url.Values{"module": {"account"}, "action": {"balance"}, "address": {f.Address}, "tag": {"latest"}}, &b); err != nil {
		return err
	}
	if b.Status != "1" {
		return fmt.Errorf("etherscan: %s %s", b.Message, b.Result)
	}
	wei, ok := new(big.Float).SetString(b.Result)
	if !ok {
		return fmt.Errorf("bad balance %q", b.Result)
	}
	amount, _ := new(big.Float).Quo(wei, big.NewFloat(1e18)).Float64()
	var n struct{ Result string }
	if err := r.etherscan(f.Network, url.Values{"module": {"proxy"}, "action": {"eth_getTransactionCount"}, "address": {f.Address}, "tag": {"latest"}}, &n); err != nil {
		return err
	}
	sent, err := strconv.ParseInt(strings.TrimPrefix(n.Result, "0x"), 16, 64)
	if err != nil {
		return fmt.Errorf("bad transaction count %q", n.Result)
	}
	network, _ := eth.FindNetwork(f.Network) // known: it just answered
	f.Balance = &Balance{Amount: amount, Unit: network.Native, TxCount: sent}
	return nil
}

// contractCode reads whether the address is a contract or an account that
// delegated to one.
func (r *runner) contractCode(f *Finding) error {
	var c struct{ Result string }
	if err := r.etherscan(f.Network, url.Values{"module": {"proxy"}, "action": {"eth_getCode"}, "address": {f.Address}, "tag": {"latest"}}, &c); err != nil {
		return err
	}
	if !strings.HasPrefix(c.Result, "0x") {
		return fmt.Errorf("etherscan: %s", c.Result)
	}
	r.delegation(f, c.Result)
	f.Balance.IsContract = f.Delegation == nil && c.Result != "0x" && c.Result != "0x0"
	return nil
}

// ethStablecoins reads the address's USDT and USDC (one call each). A failed
// read is an error, so a check never takes it for an empty balance.
func (r *runner) ethStablecoins(f *Finding) error {
	word := strings.Repeat("0", 24) + strings.TrimPrefix(strings.ToLower(f.Address), "0x")
	for _, s := range freezable["eth"] {
		held, err := r.ethCall(s.contract, balanceOf+word)
		if err != nil {
			f.Balance.USDT, f.Balance.USDC = 0, 0
			return fmt.Errorf("%s balance: %w", s.token, err)
		}
		v, _ := new(big.Float).Quo(new(big.Float).SetInt(held), big.NewFloat(1e6)).Float64()
		if s.token == "USDT" {
			f.Balance.USDT = v
		} else {
			f.Balance.USDC = v
		}
	}
	return nil
}

var titleRe = regexp.MustCompile(`(?is)<title>(.*?)</title>`)
var tagRe = regexp.MustCompile(`^(.*?)\s*\|\s*Address`)

func (r *runner) ethTag(f *Finding) error {
	body, code, err := r.get(EtherscanPage+f.Address, map[string]string{"Accept": "text/html", "User-Agent": "Mozilla/5.0 (compatible; graph-viewer)"})
	if err != nil {
		return err
	}
	_ = crawl.Sleep(r.ctx, 1)
	if code != 200 {
		return fmt.Errorf("HTTP %d (Etherscan may refuse automated page requests)", code)
	}
	m := titleRe.FindSubmatch(body)
	if m == nil {
		return errors.New("no <title> in the page")
	}
	title := strings.Join(strings.Fields(string(m[1])), " ")
	if !strings.Contains(strings.ToLower(title), "address") { // a captcha or an error page
		return fmt.Errorf("the page is not the address's: %q", title)
	}
	if t := tagRe.FindStringSubmatch(title); t != nil {
		tag := strings.TrimSpace(t[1])
		if tag != "" && !strings.EqualFold(tag, "etherscan") && !strings.HasPrefix(strings.ToLower(tag), "address") {
			f.Tag = tag
		}
	}
	return nil
}

// tronHeader is TronGrid's request header, with the key when there is one.
func (r *runner) tronHeader() map[string]string {
	hdr := map[string]string{"Accept": "application/json"}
	if r.cfg.TronGridKey != "" {
		hdr["TRON-PRO-API-KEY"] = r.cfg.TronGridKey
	}
	return hdr
}

func (r *runner) tronBalance(f *Finding) error {
	hdr := r.tronHeader()
	var d struct {
		Data []struct {
			Balance int64               `json:"balance"`
			TRC20   []map[string]string `json:"trc20"`
		} `json:"data"`
	}
	err := r.getJSON(TronGridAPI+"/v1/accounts/"+url.PathEscape(f.Address), hdr, &d)
	if err != nil {
		return err
	}
	r.pause()
	b := &Balance{Unit: "TRX"}
	if len(d.Data) > 0 {
		b.Amount = float64(d.Data[0].Balance) / 1e6
		for _, t := range d.Data[0].TRC20 {
			if v, ok := t[usdtTron]; ok {
				if x, err := strconv.ParseFloat(v, 64); err == nil {
					b.USDT = x / 1e6
				}
			}
		}
	}
	f.Balance = b
	return nil
}

func (r *runner) owners(items []*Finding) {
	for _, ch := range [][2]string{{"btc", "bitcoin"}, {"eth", "ethereum"}, {"tron", "tron"}} {
		var fs []*Finding
		var addrs []string
		for _, f := range items {
			if f.Chain == ch[0] && (ch[0] != "eth" || f.onEthereum()) {
				fs, addrs = append(fs, f), append(addrs, f.Address)
			}
		}
		if len(fs) == 0 {
			continue
		}
		found, answered, err := labels.Lookup(r.ctx, ch[1], addrs, len(addrs), r.cfg.Transport, r.log)
		for i, f := range fs[:min(answered+1, len(fs))] { // the one after the last answer failed
			if i == answered {
				r.check(f, "cryptolabel", err)
				break
			}
			r.check(f, "cryptolabel", nil)
			if e, ok := found[f.Address]; ok {
				f.Owner = &e
			}
		}
	}
}

func (r *runner) github(items []*Finding) {
	r.log.Printf("[github] searching public code (about 7 s per address) ...")
	hits := 0
	for _, f := range items {
		var d struct {
			Total int `json:"total_count"`
			Items []struct {
				HTMLURL string `json:"html_url"`
			} `json:"items"`
		}
		q := url.Values{"q": {`"` + f.Address + `"`}, "per_page": {"5"}}
		err := r.getJSON(GitHubAPI+"/search/code?"+q.Encode(), map[string]string{"Authorization": "Bearer " + r.cfg.GitHubToken, "Accept": "application/vnd.github+json"}, &d)
		r.check(f, "github", err)
		if errors.Is(err, errSkipped) {
			return
		}
		if err == nil {
			g := &GitHubHits{Total: d.Total}
			for _, it := range d.Items {
				g.URLs = append(g.URLs, it.HTMLURL)
			}
			f.GitHub = g
			if d.Total > 0 {
				hits++
			}
		}
		if crawl.Sleep(r.ctx, 6.5) != nil {
			return
		}
	}
	r.log.Printf("[github] %d address(es) appear in public code", hits)
}

func (r *runner) chainabuse(items []*Finding) {
	// The free key allows 10 calls a month: ask about the most interesting
	// addresses first.
	var order []*Finding
	for _, f := range items {
		if f.Chain != "tx" {
			order = append(order, f)
		}
	}
	score := func(f *Finding) int {
		s := 0
		if len(f.Sanctions) > 0 {
			s += 4
		}
		if f.Role == "SEED" {
			s += 2
		}
		if f.Role == "HUB_TERMINAL" {
			s--
		}
		if f.Mentions != nil && f.Mentions.Total > 0 {
			s += 3
		}
		return s
	}
	sort.SliceStable(order, func(i, j int) bool { return score(order[i]) > score(order[j]) })
	if len(order) > r.cfg.ChainabuseLimit {
		order = order[:r.cfg.ChainabuseLimit]
	}
	r.log.Printf("[chainabuse] checking %d address(es)", len(order))
	req := func(f *Finding) error {
		u := ChainabuseAPI + "/reports?" + url.Values{"address": {f.Address}, "perPage": {"50"}}.Encode()
		hreq, err := http.NewRequestWithContext(r.ctx, "GET", u, nil)
		if err != nil {
			return err
		}
		hreq.SetBasicAuth(r.cfg.ChainabuseKey, r.cfg.ChainabuseKey)
		hreq.Header.Set("Accept", "application/json")
		resp, err := r.hc.Do(hreq)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		if resp.StatusCode != 200 {
			return fmt.Errorf("HTTP %d: %.120s", resp.StatusCode, body)
		}
		var list []struct {
			ScamCategory string `json:"scamCategory"`
		}
		var wrap struct {
			Reports []struct {
				ScamCategory string `json:"scamCategory"`
			} `json:"reports"`
		}
		if json.Unmarshal(body, &list) != nil {
			if err := json.Unmarshal(body, &wrap); err != nil {
				return err
			}
			list = append(list, wrap.Reports...)
		}
		a := &AbuseReports{Count: len(list)}
		cats := map[string]bool{}
		for _, x := range list {
			if x.ScamCategory != "" && !cats[x.ScamCategory] {
				cats[x.ScamCategory] = true
				a.Categories = append(a.Categories, x.ScamCategory)
			}
		}
		f.Chainabuse = a
		return nil
	}
	for _, f := range order {
		err := req(f)
		r.check(f, "chainabuse", err)
		if err != nil {
			r.log.Errorf("  [chainabuse] %s: %v", f.Address, err)
			if strings.Contains(err.Error(), "401") || strings.Contains(err.Error(), "429") || strings.Contains(err.Error(), "403") {
				return
			}
		}
		r.pause()
	}
}

// ---- flags and output --------------------------------------------------------

var exchangeRe = regexp.MustCompile(`(?i)binance|coinbase|kraken|okx|okex|huobi|htx|bitfinex|bybit|kucoin|gate\.io|bitstamp|gemini|poloniex|bittrex|mercado bitcoin|foxbit|novadax|bitso|crypto\.com|upbit|bithumb|mexc`)

// A hack, scam or phishing site is often named after the exchange it hit or copied.
var attackRe = regexp.MustCompile(`(?i)hack|phish|scam|fake|exploit|compromised|heist|theft|stolen`)

// isExchange says whether a source attributes an address to an exchange: by
// the category it gives, or by the name when it gives none. isExchange in
// readers.js is the same rule; testdata/exchange-names.json checks both.
func isExchange(category, name string) bool {
	if category != "" {
		return strings.Contains(strings.ToLower(category), "exchange")
	}
	return exchangeRe.MatchString(name) && !attackRe.MatchString(name)
}

// crimeRe finds a crime label among CryptoLabel's. Its category says so
// ("Blackmail (Crime)"); results of v0.53.0 and earlier kept only the first label's name.
var crimeRe = regexp.MustCompile(`(?i)crime|blackmail|extortion|ransom|scam|fraud|phish|hack|theft|heist|stolen|exploit|darknet|launder|terror|ponzi|abuse|malware`)

// OwnerConflict describes CryptoLabel's answer when it calls an address both
// an exchange and a crime: such an address is reported as neither. It is ""
// otherwise. ownerConflict in readers.js is the same rule;
// testdata/owner-conflicts.json checks both.
func (f *Finding) OwnerConflict() string {
	o := f.Owner
	if o == nil || !crimeRe.MatchString(o.Label) {
		return ""
	}
	// By the name alone too: in name + label, "scam" would hide the exchange.
	if !isExchange(o.Category, o.Name) && !isExchange(o.Category, o.Name+" "+o.Label) {
		return ""
	}
	if o.Name == "" {
		return o.Label
	}
	return o.Name + " (" + cmp.Or(o.Category, "name only") + ") / " + o.Label
}

func (r *runner) flag(f *Finding) {
	add := func(s string) { f.Flags = append(f.Flags, s) }
	if len(f.Sanctions) > 0 {
		add("SANCTIONED")
	}
	if len(f.Frozen) > 0 {
		add("FROZEN")
	}
	if f.Delegation != nil {
		add("DELEGATED")
	}
	if len(f.Blacklist) > 0 {
		add("BLACKLIST_HISTORY")
	}
	if f.Chainabuse != nil && f.Chainabuse.Count > 0 {
		add("SCAM_REPORTS")
	}
	named, exchange := f.Tag != "", isExchange("", f.Tag)
	for _, t := range f.LocalTags {
		switch {
		case t.Abuse != "" || t.Category == "sanction":
			addOnce(f, "ABUSE")
		case t.Category == "black_list": // a list as it was on the tag's date: neither abuse nor a name
			addOnce(f, "BLACKLIST_TAG")
			continue
		case t.Category == "mixing_service" || t.Category == "coinjoin":
			addOnce(f, "MIXER")
		case strings.HasPrefix(t.Category, "defi"):
			addOnce(f, "DEFI")
		}
		named = true
		exchange = exchange || t.Abuse == "" && isExchange(t.Category, t.Label)
	}
	if f.OwnerConflict() != "" {
		add("LABEL_CONFLICT")
	} else if o := f.Owner; o != nil {
		named = true
		exchange = exchange || isExchange(o.Category, o.Name+" "+o.Label)
	}
	if exchange {
		add("EXCHANGE")
	} else if named {
		add("NAMED")
	}
	if f.GitHub != nil && f.GitHub.Total > 0 {
		add("GITHUB_MENTIONS")
	}
	if f.Mentions != nil && f.Mentions.Total > 0 {
		add("MENTIONED")
	}
	if b := f.Balance; b != nil {
		if b.IsContract {
			add("CONTRACT")
		}
		known := !slices.Contains(f.Unchecked, "stablecoin balance") // else it may hold some
		high := (b.Unit == "BTC" && b.Amount > r.cfg.FlagBTC) || (b.Unit == "ETH" && b.Amount > r.cfg.FlagETH) || b.USDT+b.USDC > r.cfg.FlagUSDT
		if high {
			add("HIGH_BALANCE")
		} else if known && b.Amount == 0 && b.USDT == 0 && b.USDC == 0 && (b.Received > 0 || b.TxCount > 0) {
			add("EMPTIED")
		}
	}
	if f.Role == "HUB_TERMINAL" {
		add("HUB")
	}
}

// Notable reports whether a finding deserves attention: EMPTIED, CONTRACT and
// HUB describe most addresses in a crawl and are only context.
func (f *Finding) Notable() bool {
	for _, fl := range f.Flags {
		switch fl {
		case "SANCTIONED", "FROZEN", "BLACKLIST_HISTORY", "DELEGATED", "SCAM_REPORTS", "ABUSE", "BLACKLIST_TAG", "MIXER", "DEFI", "LABEL_CONFLICT", "EXCHANGE", "NAMED", "GITHUB_MENTIONS", "MENTIONED", "HIGH_BALANCE":
			return true
		}
	}
	return false
}

// Summary is a one-line description for the viewer's label.
func (f *Finding) Summary() string {
	var p []string
	if len(f.Sanctions) > 0 {
		p = append(p, "OFAC SANCTIONED: "+f.Sanctions[0].Name)
	}
	if len(f.Frozen) > 0 {
		p = append(p, "FROZEN: "+f.FrozenList())
	}
	if len(f.Blacklist) > 0 {
		p = append(p, "USDT blacklist: "+f.BlacklistText())
	}
	if d := f.Delegation; d != nil {
		s := "EIP-7702: delegated to " + d.To
		if d.Unverified {
			s += " (unverified code)"
		}
		p = append(p, s)
		if d.Sweeper != "" {
			p = append(p, "possible sweeper: "+d.Sweeper)
		}
	}
	if f.Chainabuse != nil && f.Chainabuse.Count > 0 {
		p = append(p, fmt.Sprintf("%d scam report(s)", f.Chainabuse.Count))
	}
	if len(f.LocalTags) > 0 {
		p = append(p, tags.Summary(f.LocalTags))
	}
	conflict := f.OwnerConflict()
	if conflict != "" {
		p = append(p, "conflicting labels: "+conflict)
	}
	if len(f.LocalTags) == 0 || f.LocalTags[0].Category == "black_list" { // a blacklist names nobody
		switch o := f.Owner; {
		case f.Tag != "":
			p = append(p, f.Tag)
		case conflict == "" && o != nil && o.Name+o.Label != "":
			p = append(p, cmp.Or(o.Name, o.Label))
		}
	}
	if f.Mentions != nil && f.Mentions.Total > 0 {
		p = append(p, "mentioned: "+CountList(f.Mentions.Counts))
	}
	return strings.Join(p, " · ")
}

var csvFields = []string{"address", "chain", "network", "label", "osint_flags", "ofac_sanctioned", "ofac_entity", "ofac_programs", "frozen", "frozen_checked_at", "usdt_blacklist_history", "tron_activator", "tron_activated_at", "tron_activation_tx", "delegated_to", "delegated_checked_at", "delegate_unverified", "possible_sweeper", "balance", "balance_unit", "usdt_balance", "usdc_balance", "tx_count", "is_contract", "is_contract_network", "etherscan_tag", "owner_name", "owner_category", "owner_label", "github_mentions", "github_urls", "chainabuse_reports", "chainabuse_categories", "bitcointalk_mentions", "bitcointalk_links", "hackernews_mentions", "hackernews_links", "reddit_mentions", "reddit_links", "web_mentions", "web_links", "tag_label", "tag_category", "tag_abuse", "tag_source", "tag_pack", "tag_confidence", "tag_lastmod", "osint_checked", "osint_unchecked", "osint_errors"}

func (r *runner) write(items []*Finding) error {
	now := time.Now().UTC().Format(time.RFC3339)
	var rows []*pycsv.Row
	flagged := 0
	for _, f := range items {
		if f.Notable() {
			flagged++
		}
		row := pycsv.NewRow()
		set := func(k string, v pycsv.Value) {
			if s, ok := v.(string); ok {
				v = crawl.SafeCell(s) // names and links come from outside sources
			}
			row.Set(k, v)
		}
		set("address", f.Address)
		set("chain", f.Chain)
		set("network", f.Network)
		set("label", f.Summary())
		set("osint_flags", strings.Join(f.Flags, " "))
		if slices.Contains(f.Checked, "ofac") {
			set("ofac_sanctioned", len(f.Sanctions) > 0)
		} else {
			set("ofac_sanctioned", "")
		}
		set("frozen", f.FrozenList())
		set("frozen_checked_at", f.FrozenAsOf)
		set("usdt_blacklist_history", f.BlacklistText())
		if a := f.Activator; a != nil {
			set("tron_activator", a.Address)
			set("tron_activated_at", a.Time)
			set("tron_activation_tx", a.Tx)
		}
		if d := f.Delegation; d != nil {
			set("delegated_to", d.To)
			set("delegated_checked_at", d.AsOf)
			set("delegate_unverified", d.Unverified)
			set("possible_sweeper", d.Sweeper)
		}
		var names, progs []string
		for _, s := range f.Sanctions {
			names = append(names, s.Name+" (SDN "+s.UID+")")
			progs = append(progs, s.Programs...)
		}
		set("ofac_entity", strings.Join(names, "; "))
		set("ofac_programs", strings.Join(progs, " "))
		if b := f.Balance; b != nil {
			set("balance", b.Amount)
			set("balance_unit", b.Unit)
			if b.Unit != "BTC" && !slices.Contains(f.Unchecked, "stablecoin balance") {
				set("usdt_balance", b.USDT)
			} else {
				set("usdt_balance", "")
			}
			if b.Unit == "ETH" && !slices.Contains(f.Unchecked, "stablecoin balance") {
				set("usdc_balance", b.USDC)
			} else {
				set("usdc_balance", "")
			}
			if b.Unit == "TRX" {
				set("tx_count", "") // TronGrid's account record has no count
			} else {
				set("tx_count", b.TxCount)
			}
			set("is_contract", b.IsContract)
			if b.IsContract {
				set("is_contract_network", f.Network)
			}
			if slices.Contains(f.Unchecked, "contract code") {
				set("is_contract", "")
			}
		} else {
			for _, k := range []string{"balance", "balance_unit", "usdt_balance", "usdc_balance", "tx_count", "is_contract"} {
				set(k, "")
			}
		}
		set("etherscan_tag", f.Tag)
		if o := f.Owner; o != nil {
			set("owner_name", o.Name)
			set("owner_category", o.Category)
			set("owner_label", o.Label)
		} else {
			set("owner_name", "")
			set("owner_category", "")
			set("owner_label", "")
		}
		if g := f.GitHub; g != nil {
			set("github_mentions", int64(g.Total))
			set("github_urls", strings.Join(g.URLs, " "))
		} else {
			set("github_mentions", "")
			set("github_urls", "")
		}
		if c := f.Chainabuse; c != nil {
			set("chainabuse_reports", int64(c.Count))
			set("chainabuse_categories", strings.Join(c.Categories, " "))
		} else {
			set("chainabuse_reports", "")
			set("chainabuse_categories", "")
		}
		for _, s := range mentionNames {
			if slices.Contains(f.Checked, s) {
				set(s+"_mentions", int64(f.Mentions.Counts[s]))
				set(s+"_links", f.Mentions.Links(s))
			}
		}
		var tl, tc, ta, ts, tp, tf, tm []string
		for _, t := range f.LocalTags {
			tl = append(tl, t.Label)
			tc = append(tc, t.Category)
			ta = append(ta, t.Abuse)
			ts = append(ts, t.Source)
			tp = append(tp, t.Pack+" ("+t.PackFile+")")
			tf = append(tf, t.Confidence)
			tm = append(tm, t.LastMod)
		}
		for k, v := range map[string][]string{"tag_label": tl, "tag_category": tc, "tag_abuse": ta, "tag_source": ts, "tag_pack": tp, "tag_confidence": tf, "tag_lastmod": tm} {
			set(k, strings.Join(v, "\n"))
		}
		var checked []string // each source and when it answered, one per line
		for _, s := range f.Checked {
			checked = append(checked, s+" "+now)
		}
		set("osint_checked", strings.Join(checked, "\n"))
		set("osint_unchecked", strings.Join(f.Unchecked, ", "))
		set("osint_errors", strings.Join(f.Errors, "; "))
		rows = append(rows, row)
	}
	if err := pycsv.WriteFile(r.cfg.Out, csvFields, rows); err != nil {
		return err
	}
	sources := []string{} // those that answered at least once
	for _, s := range Sources {
		if slices.ContainsFunc(items, func(f *Finding) bool { return slices.Contains(f.Checked, s) }) {
			sources = append(sources, s)
		}
	}
	data, err := json.MarshalIndent(map[string]any{
		"metadata": map[string]any{
			"run_at": now, "address_count": len(items), "sources": sources, "per_source": true, // checked and inconclusive are complete
			"nodes_input": r.cfg.Nodes, "tag_packs": r.libPacks(), "ofac_as_of": r.ofacAsOf,
		},
		"results": items,
	}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(r.cfg.JSONOut, data, 0o644); err != nil {
		return err
	}
	counts := map[string]int{}
	for _, f := range items {
		for _, fl := range f.Flags {
			counts[fl]++
		}
	}
	var parts []string
	for _, k := range []string{"SANCTIONED", "FROZEN", "BLACKLIST_HISTORY", "DELEGATED", "SCAM_REPORTS", "ABUSE", "BLACKLIST_TAG", "MIXER", "DEFI", "MENTIONED", "EXCHANGE", "NAMED", "GITHUB_MENTIONS", "HIGH_BALANCE", "EMPTIED", "CONTRACT", "HUB"} {
		if counts[k] > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", k, counts[k]))
		}
	}
	r.log.Printf("\n[osint] %d address(es) looked up, %d worth a look; flags: %s", len(items), flagged, strings.Join(parts, ", "))
	r.log.Printf("[osint] wrote %s and %s", r.cfg.Out, r.cfg.JSONOut)
	return nil
}

func addOnce(f *Finding, flag string) {
	for _, x := range f.Flags {
		if x == flag {
			return
		}
	}
	f.Flags = append(f.Flags, flag)
}

// library matches addresses against the local tag library. Nothing is sent
// anywhere.
func (r *runner) library(items []*Finding) {
	dir := r.cfg.TagsDir
	if dir == "" {
		dir = tags.DefaultDir()
	}
	lib, err := tags.Load(dir)
	if err != nil {
		r.libErr = err
		r.log.Errorf("  [!] tag library not loaded: %v", err)
		return
	}
	if len(lib.Packs) == 0 {
		r.libErr = errors.New("the tag library is empty")
		r.log.Errorf("  [!] the tag library is empty, so it adds nothing to this run (Tags → Download GraphSense's tags in the app, or \"graph-viewer tags update\")")
		return
	}
	r.lib = lib
	msg := fmt.Sprintf("[tags] library %s: %d pack(s), %d tagged addresses", dir, len(lib.Packs), lib.Addresses())
	if m := tags.ReadManifest(dir); m != nil {
		msg += fmt.Sprintf("; GraphSense commit %s", m.Commit)
	}
	r.log.Printf("%s", msg)
	n := 0
	for _, f := range items {
		if f.Chain == "tx" {
			continue
		}
		if ts := lib.Lookup(f.Address); len(ts) > 0 {
			f.LocalTags = ts
			n++
			r.log.Printf("[tags] %s: %s", f.Address, tags.Summary(ts))
		}
	}
	r.log.Printf("[tags] %d of %d address(es) tagged", n, len(items))
}

// libPacks lists the packs used, with their hashes, for the JSON record.
func (r *runner) libPacks() []tags.Pack {
	if r.lib == nil {
		return nil
	}
	return r.lib.Packs
}

// OFACCache is where the last downloaded SDN list is kept for offline use.
// Tests point it elsewhere.
var OFACCache = func() string {
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".graph-viewer", "cache", "ofac-sdn.xml")
}
