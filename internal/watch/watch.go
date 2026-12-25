// Package watch keeps a list of addresses to watch and checks whether funds
// moved since the last check. Each check is an audited OSINT balance run, so
// the evidence of a movement (the raw API answers) is kept and hashed like a
// crawl's. Alerts go to the desktop, an ntfy topic or a Telegram chat.
package watch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/CesarHPMP/graph-viewer/internal/crawl"
	"github.com/CesarHPMP/graph-viewer/internal/job"
	"github.com/CesarHPMP/graph-viewer/internal/osint"
)

// State is what an address looked like at one check.
type State struct {
	Checked  string  `json:"checked"`
	Amount   float64 `json:"amount"`
	Unit     string  `json:"unit"`
	USDT     float64 `json:"usdt,omitempty"`
	USDC     float64 `json:"usdc,omitempty"`
	TxCount  int64   `json:"tx_count,omitempty"`
	Received float64 `json:"total_received,omitempty"`
	RunDir   string  `json:"run_dir,omitempty"`
}

// Entry is one watched address.
type Entry struct {
	Address string `json:"address"`
	Chain   string `json:"chain"`
	Note    string `json:"note,omitempty"`
	Added   string `json:"added"`
	Last    *State `json:"last,omitempty"`
	Case    string `json:"case,omitempty"` // the case (tab) that watches it; checks log to that case only
}

// Notify says where alerts go. Empty fields are off.
type Notify struct {
	Desktop       bool   `json:"desktop"`
	Ntfy          string `json:"ntfy,omitempty"`           // e.g. https://ntfy.sh/your-secret-topic
	TelegramToken string `json:"telegram_token,omitempty"` // a bot token from @BotFather
	TelegramChat  string `json:"telegram_chat,omitempty"`
}

// Store is the watch list file.
type Store struct {
	Entries []Entry `json:"entries"`
	Notify  Notify  `json:"notify"`
	path    string
}

var mu sync.Mutex

// DefaultPath is ~/.graph-viewer/watch.json.
func DefaultPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return filepath.Join(home, ".graph-viewer", "watch.json")
}

// Load reads the watch list; a missing file is an empty list with desktop
// alerts on.
func Load(path string) (*Store, error) {
	s := &Store{path: path, Notify: Notify{Desktop: true}, Entries: []Entry{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, s); err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	if s.Entries == nil {
		s.Entries = []Entry{}
	}
	return s, nil
}

// Save writes the list (0600: it may hold a Telegram token).
func (s *Store) Save() error {
	mu.Lock()
	defer mu.Unlock()
	return s.write()
}

// Update changes the list as it is on disk now, so that what a slower step
// read earlier never overwrites another's change. It returns the new list.
func Update(path string, change func(*Store) error) (*Store, error) {
	mu.Lock()
	defer mu.Unlock()
	s, err := Load(path)
	if err != nil {
		return nil, err
	}
	if err := change(s); err != nil {
		return nil, err
	}
	return s, s.write()
}

func (s *Store) write() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(s, "", "  ")
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

var addrRe = regexp.MustCompile(`^(0x[0-9a-fA-F]{40}|T[1-9A-HJ-NP-Za-km-z]{33}|(bc1|[13])[a-zA-HJ-NP-Z0-9]{25,62})$`)

// is says whether e is addr as watched by caseID. An entry from before cases
// belongs to any case, and caseID "" (the command line) matches every case.
func (e Entry) is(addr, caseID string) bool {
	return strings.EqualFold(e.Address, strings.TrimSpace(addr)) && (caseID == "" || e.Case == "" || e.Case == caseID)
}

// Add watches an address for a case ("" for none); each case has its own
// entry and state. Adding one twice only updates the note.
func (s *Store) Add(addr, note, caseID string) (Entry, error) {
	addr = strings.TrimSpace(addr)
	if !addrRe.MatchString(addr) {
		return Entry{}, fmt.Errorf("%q is not a Bitcoin, Ethereum or Tron address", addr)
	}
	chain := osint.ChainOf(addr)
	for i, e := range s.Entries {
		if e.is(addr, caseID) {
			if note != "" {
				s.Entries[i].Note = note
			}
			if s.Entries[i].Case == "" {
				s.Entries[i].Case = caseID
			}
			return s.Entries[i], nil
		}
	}
	e := Entry{Address: addr, Chain: chain, Note: strings.TrimSpace(note), Added: time.Now().UTC().Format(time.RFC3339), Case: caseID}
	s.Entries = append(s.Entries, e)
	return e, nil
}

// Remove stops a case watching an address and reports whether it was watched.
func (s *Store) Remove(addr, caseID string) bool {
	for i, e := range s.Entries {
		if e.is(addr, caseID) {
			s.Entries = append(s.Entries[:i], s.Entries[i+1:]...)
			return true
		}
	}
	return false
}

// Change is a movement found by a check.
type Change struct {
	Address string `json:"address"`
	Chain   string `json:"chain"`
	Note    string `json:"note,omitempty"`
	What    string `json:"what"`
	Before  State  `json:"before"`
	After   State  `json:"after"`
}

// Options for one check.
type Options struct {
	RunsDir      string // each check gets RunsDir/watch-<time>
	EtherscanKey string // needed for Ethereum balances
	TronGridKey  string
	APIBase      string // Bitcoin source: blockstream, mempool or an Esplora URL
	Prog         string
	Transport    http.RoundTripper // for alerts, in tests
	Only         func(Entry) bool  // checks only these entries; nil checks every one
}

// Pace, if set, is the seconds between balance calls (tests set "0").
var Pace string

// Result of one check.
type Result struct {
	RunDir    string   `json:"run_dir"`
	AuditHash string   `json:"audit_hash"`
	Checked   int      `json:"checked"`
	Changes   []Change `json:"changes"`
	Baselines int      `json:"baselines"` // addresses seen for the first time
	Errors    []string `json:"errors,omitempty"`
}

// Check looks up every watched address once, compares with the last check
// and saves the new state of those still watched.
func Check(ctx context.Context, s *Store, o Options, log crawl.Log) (Result, error) {
	var res Result
	var picked []int
	for i, e := range s.Entries {
		if o.Only == nil || o.Only(e) {
			picked = append(picked, i)
		}
	}
	if len(picked) == 0 {
		return res, errors.New("no addresses are watched")
	}
	if o.Prog == "" {
		o.Prog = "graph-viewer"
	}
	dir := filepath.Join(o.RunsDir, "watch-"+time.Now().Format("2006-01-02T15-04-05"))
	for i := 2; ; i++ {
		if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
			break
		}
		dir = filepath.Join(o.RunsDir, fmt.Sprintf("watch-%s-%d", time.Now().Format("2006-01-02T15-04-05"), i))
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return res, err
	}
	res.RunDir = dir
	var b strings.Builder
	b.WriteString("address,role\n")
	for _, i := range picked {
		b.WriteString(s.Entries[i].Address + ",WATCHED\n")
	}
	nodes := filepath.Join(dir, "addresses.csv")
	if err := os.WriteFile(nodes, []byte(b.String()), 0o644); err != nil {
		return res, err
	}
	args := []string{"--nodes", nodes, "--out", filepath.Join(dir, "osint.csv"), "--limit", fmt.Sprint(len(picked)),
		"--skip", "library", "ofac", "tags", "cryptolabel", "mentions", "github", "chainabuse", "--audit", dir}
	if o.EtherscanKey != "" {
		args = append(args, "--etherscan-key", o.EtherscanKey)
	}
	if o.TronGridKey != "" {
		args = append(args, "--trongrid-key", o.TronGridKey)
	}
	if Pace != "" {
		args = append(args, "--rate-sleep", Pace)
	}
	if o.APIBase != "" && o.APIBase != "blockstream" {
		args = append(args, "--api-base", o.APIBase)
	}
	j, err := job.Prepare(o.Prog, "osint", args)
	if err != nil {
		return res, err
	}
	if err := j.Run(ctx, log); err != nil {
		return res, err
	}
	res.AuditHash = j.FinalHash
	data, err := os.ReadFile(filepath.Join(dir, "osint.json"))
	if err != nil {
		return res, err
	}
	var out struct {
		Results []osint.Finding `json:"results"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return res, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	by := map[string]osint.Finding{}
	for _, f := range out.Results {
		by[strings.ToLower(f.Address)] = f
	}
	for _, i := range picked {
		e := s.Entries[i]
		f, ok := by[strings.ToLower(e.Address)]
		if !ok {
			continue
		}
		if failed(f) {
			msg := e.Address + ": no balance"
			if len(f.Errors) > 0 {
				msg += " (" + strings.Join(f.Errors, "; ") + ")"
			} else if e.Chain == "eth" && o.EtherscanKey == "" {
				msg += " (Ethereum needs an Etherscan key)"
			}
			res.Errors = append(res.Errors, msg)
			continue
		}
		res.Checked++
		st := State{Checked: now, Amount: f.Balance.Amount, Unit: f.Balance.Unit, USDT: f.Balance.USDT, USDC: f.Balance.USDC, TxCount: f.Balance.TxCount, Received: f.Balance.Received, RunDir: dir}
		if e.Last == nil {
			res.Baselines++
		} else if what := diff(*e.Last, st); what != "" {
			res.Changes = append(res.Changes, Change{Address: e.Address, Chain: e.Chain, Note: e.Note, What: what, Before: *e.Last, After: st})
		}
		s.Entries[i].Last = &st
	}
	_, err = Update(s.path, func(now *Store) error {
		for _, i := range picked {
			e := s.Entries[i]
			for j, x := range now.Entries {
				if x.Address == e.Address && x.Case == e.Case {
					now.Entries[j].Last = e.Last
				}
			}
		}
		return nil
	})
	return res, err
}

// failed says whether a check could not read the address's balance, in part
// or whole; its last state is then kept.
func failed(f osint.Finding) bool {
	return f.Balance == nil || slices.Contains(f.Unchecked, "stablecoin balance")
}

func diff(a, b State) string {
	var p []string
	if b.TxCount != a.TxCount {
		p = append(p, fmt.Sprintf("%+d transaction(s)", b.TxCount-a.TxCount))
	}
	if d := b.Amount - a.Amount; math.Abs(d) > 1e-9 {
		p = append(p, fmt.Sprintf("balance %s → %s %s (%+.8g)", num(a.Amount), num(b.Amount), b.Unit, d))
	}
	if d := b.USDT - a.USDT; math.Abs(d) > 1e-6 {
		p = append(p, fmt.Sprintf("USDT %s → %s (%+.6g)", num(a.USDT), num(b.USDT), d))
	}
	if d := b.USDC - a.USDC; math.Abs(d) > 1e-6 {
		p = append(p, fmt.Sprintf("USDC %s → %s (%+.6g)", num(a.USDC), num(b.USDC), d))
	}
	return strings.Join(p, ", ")
}

func num(f float64) string {
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.8f", f), "0"), ".")
}

// Message is the alert text for a set of changes.
func Message(cs []Change) (string, string) {
	title := fmt.Sprintf("Funds moved at %d watched address(es)", len(cs))
	if len(cs) == 1 {
		title = "Funds moved: " + crawl.Short(cs[0].Address)
		if cs[0].Note != "" {
			title += " (" + cs[0].Note + ")"
		}
	}
	var b strings.Builder
	for _, c := range cs {
		fmt.Fprintf(&b, "%s", c.Address)
		if c.Note != "" {
			fmt.Fprintf(&b, " (%s)", c.Note)
		}
		fmt.Fprintf(&b, ": %s\n", c.What)
	}
	return title, strings.TrimSpace(b.String())
}

// Telegram's API address; replaced in tests.
var TelegramAPI = "https://api.telegram.org"

// Send delivers an alert everywhere the store says. It returns one line per
// channel tried, for the log.
func Send(ctx context.Context, n Notify, title, body string, rt http.RoundTripper) []string {
	var out []string
	if n.Desktop {
		if p, err := exec.LookPath("notify-send"); err == nil {
			err = exec.CommandContext(ctx, p, "-a", "Graph Viewer", "-u", "critical", title, body).Run()
			out = append(out, result("desktop", err))
		} else {
			out = append(out, "desktop: notify-send is not installed")
		}
	}
	hc := &http.Client{Timeout: 30 * time.Second, Transport: rt}
	post := func(req *http.Request) error {
		resp, err := hc.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		io.Copy(io.Discard, resp.Body)
		if resp.StatusCode/100 != 2 {
			return fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		return nil
	}
	if n.Ntfy != "" {
		req, err := http.NewRequestWithContext(ctx, "POST", n.Ntfy, strings.NewReader(body))
		if err == nil {
			req.Header.Set("Title", title)
			req.Header.Set("Priority", "high")
			req.Header.Set("Tags", "rotating_light")
			err = post(req)
		}
		out = append(out, result("ntfy", err))
	}
	if n.TelegramToken != "" && n.TelegramChat != "" {
		form := url.Values{"chat_id": {n.TelegramChat}, "text": {title + "\n\n" + body}, "disable_web_page_preview": {"true"}}
		req, err := http.NewRequestWithContext(ctx, "POST", TelegramAPI+"/bot"+n.TelegramToken+"/sendMessage", bytes.NewBufferString(form.Encode()))
		if err == nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			err = post(req)
			if err != nil {
				err = errors.New(strings.ReplaceAll(err.Error(), n.TelegramToken, "***"))
			}
		}
		out = append(out, result("telegram", err))
	}
	return out
}

func result(ch string, err error) string {
	if err != nil {
		return ch + ": not sent (" + err.Error() + ")"
	}
	return ch + ": sent"
}
