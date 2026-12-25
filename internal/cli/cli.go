// Package cli runs the crawlers from the command line: "eth ..." or "btc ...",
// with the same options as the original Python scripts.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/CesarHPMP/graph-viewer/internal/audit"
	"github.com/CesarHPMP/graph-viewer/internal/bridge"
	"github.com/CesarHPMP/graph-viewer/internal/btc"
	"github.com/CesarHPMP/graph-viewer/internal/casepkg"
	"github.com/CesarHPMP/graph-viewer/internal/crawl"
	"github.com/CesarHPMP/graph-viewer/internal/job"
	"github.com/CesarHPMP/graph-viewer/internal/offline"
	"github.com/CesarHPMP/graph-viewer/internal/osint"
	"github.com/CesarHPMP/graph-viewer/internal/report"
	"github.com/CesarHPMP/graph-viewer/internal/tags"
	"github.com/CesarHPMP/graph-viewer/internal/watch"
)

const ethDesc = "Crawl an ETH fund-flow tree via the Etherscan API, with per-node time windows anchored to receipt time and hub/contract terminal detection"
const tronDesc = "Crawl a Tron fund-flow tree (TRX and TRC-20 tokens, USDT by default) via the TronGrid API, with per-node time windows and hub detection"
const btcDesc = "Crawl a BTC fund-flow tree via Blockstream.info API (no key required), with per-node time windows, full UTXO edge modelling, change address flagging, and hub detection."

// IsCrawlCommand reports whether args start with a crawler subcommand
// ("eth", "btc") or "verify".
func IsCrawlCommand(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "eth", "btc", "tron", "osint", "verify", "stamp", "report", "tags", "watch", "review", "bridge":
		return true
	}
	return false
}

// Main runs "eth ...", "btc ..." or "verify ..." and returns the exit code.
func Main(prog string, args []string, stdout, stderr io.Writer) int {
	offline.Install()
	kept := args[:0:0]
	for _, a := range args {
		if a == "--offline" {
			offline.Set(true)
			continue
		}
		kept = append(kept, a)
	}
	args = kept
	if offline.On() {
		fmt.Fprintln(stderr, "offline mode: only this computer and the local network will be contacted")
	}
	if !IsCrawlCommand(args) {
		fmt.Fprintf(stderr, "usage: %s eth|btc|tron|osint [options]   (add --help for the options)\n       %s verify FOLDER   (check an audit log)\n       %s stamp FOLDER    (timestamp an audit log)\n       %s tags update|list|lookup|import   (attribution tag library)\n       %s watch add|remove|list|check|notify   (alerts when funds move)\n", prog, prog, prog, prog, prog)
		return 2
	}
	switch args[0] {
	case "verify":
		return Verify(prog, args[1:], stdout, stderr)
	case "review":
		return Review(prog, args[1:], stdout, stderr)
	case "bridge":
		return Bridge(prog, args[1:], stdout, stderr)
	case "stamp":
		return Stamp(prog, args[1:], stdout, stderr)
	case "report":
		return Report(prog, args[1:], stdout, stderr)
	case "tags":
		return Tags(prog, args[1:], stdout, stderr)
	case "watch":
		return Watch(prog, args[1:], stdout, stderr)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	log := crawl.Log{Out: stdout, Err: stderr}
	name := prog + " " + args[0]
	desc := ethDesc
	switch args[0] {
	case "btc":
		desc = btcDesc
	case "tron":
		desc = tronDesc
	case "osint":
		desc = osint.Desc
	}
	j, err := job.Prepare(prog, args[0], args[1:])
	if errors.Is(err, crawl.ErrHelp) {
		fmt.Fprint(stdout, crawl.Usage(name, desc, job.Options(args[0])))
		return 0
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	err = j.Run(ctx, log)
	switch {
	case err == nil:
		return 0
	case errors.Is(err, context.Canceled):
		return 130
	default:
		if !errors.Is(err, btc.ErrFetchFailed) {
			fmt.Fprintf(stderr, "%s: error: %v\n", name, err)
		}
		return 1
	}
}

// Verify checks audit logs: "verify [--json] [--online] FOLDER...". Exit
// code 0 means every log checked out.
func Verify(prog string, args []string, stdout, stderr io.Writer) int {
	asJSON, online := false, false
	var dirs []string
	for _, a := range args {
		switch a {
		case "--json":
			asJSON = true
		case "--online":
			online = true
		case "-h", "--help":
			dirs = nil
			args = nil
		default:
			dirs = append(dirs, a)
		}
	}
	if len(dirs) == 0 {
		fmt.Fprintf(stderr, "usage: %s verify [--json] [--online] FOLDER|CASE.zip...\n\nRe-checks an audit log written with --audit, or a case package (.zip) with\nevery log inside it: the hash chain of every entry,\nevery kept API response, every input and output file, and the timestamp\nproofs in its timestamps folder. With --online, pending OpenTimestamps\nproofs are completed and Bitcoin anchors are checked against the block.\n", prog)
		return 2
	}
	code := 0
	for _, dir := range dirs {
		if strings.HasSuffix(strings.ToLower(dir), ".zip") {
			if !verifyPackage(dir, online, asJSON, stdout, stderr) {
				code = 1
			}
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		r, _, err := audit.CheckCase(ctx, dir, online)
		cancel()
		if err != nil {
			fmt.Fprintf(stderr, "%s: %v\n", dir, err)
			code = 1
			continue
		}
		if !r.OK() {
			code = 1
		}
		if asJSON {
			b, _ := json.MarshalIndent(r, "", "  ")
			fmt.Fprintln(stdout, string(b))
			continue
		}
		fmt.Fprintf(stdout, "%s\n", r.Path)
		fmt.Fprintf(stdout, "  entries: %d   API responses: %d (%d kept and re-hashed)   files re-hashed: %d\n", r.Entries, r.Responses, r.Evidence, r.Files)
		fmt.Fprintf(stdout, "  final hash: %s\n", r.Head)
		for _, t := range r.Timestamps {
			seq := "an unknown entry"
			if t.Seq > 0 {
				seq = fmt.Sprintf("entry %d", t.Seq)
			}
			fmt.Fprintf(stdout, "  timestamp (%s) of %s: %s\n", t.Kind, seq, t.Status)
			for _, d := range t.Details {
				fmt.Fprintf(stdout, "    %s\n", d)
			}
		}
		if len(r.Timestamps) == 0 {
			fmt.Fprintf(stdout, "  no timestamps (add one with: %s stamp %s)\n", prog, dir)
		}
		for _, n := range r.Notes {
			fmt.Fprintf(stdout, "  note: %s\n", n)
		}
		for _, p := range r.Problems {
			fmt.Fprintf(stdout, "  PROBLEM (line %d): %s\n", p.Line, p.What)
		}
		if r.OK() {
			fmt.Fprintln(stdout, "  OK: the log is intact and every file matches its recorded hash")
		} else {
			fmt.Fprintf(stdout, "  FAILED: %d problem(s)\n", len(r.Problems))
		}
	}
	return code
}

// Stamp timestamps the latest entry of audit logs: "stamp [--ots] [--tsa
// URL] FOLDER...". With neither option it uses OpenTimestamps.
func Stamp(prog string, args []string, stdout, stderr io.Writer) int {
	var o audit.StampOptions
	var dirs []string
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--ots":
			o.OTS = true
		case a == "--tsa" && i+1 < len(args):
			i++
			o.TSA = job.TSAConfig(args[i])
		case strings.HasPrefix(a, "--tsa="):
			o.TSA = job.TSAConfig(strings.TrimPrefix(a, "--tsa="))
		case a == "-h" || a == "--help" || strings.HasPrefix(a, "-"):
			dirs = nil
			i = len(args)
		default:
			dirs = append(dirs, a)
		}
	}
	if len(dirs) == 0 {
		fmt.Fprintf(stderr, "usage: %s stamp [--ots] [--tsa URL|freetsa] FOLDER...\n\nTimestamps the latest entry of an audit log (which covers every entry before\nit). --ots anchors it in Bitcoin with OpenTimestamps; --tsa gets an RFC 3161\ntimestamp from an authority, such as an ICP-Brasil ACT (credentials from\nGV_TSA_USER and GV_TSA_PASSWORD). With neither, OpenTimestamps is used.\nProofs go in the log's timestamps folder; check them with verify.\n", prog)
		return 2
	}
	if !o.OTS && o.TSA.URL == "" {
		o.OTS = true
	}
	code := 0
	for _, dir := range dirs {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		r, err := audit.Stamp(ctx, dir, o)
		cancel()
		fmt.Fprintf(stdout, "%s: entry %d, hash %s\n", dir, r.Seq, r.Hash)
		job.PrintStamp(stdout, r, err)
		if err != nil || r.OTSError != "" || r.TSAError != "" {
			code = 1
		}
	}
	return code
}

// Report writes a chain-of-custody report in Portuguese for an audit log:
// "report [--online] [--case N] [--examiner NAME] [--org ORG] [--notes TEXT]
// [--out FILE] FOLDER". The report's own SHA-256 is printed and saved next to
// it.
func Report(prog string, args []string, stdout, stderr io.Writer) int {
	var c report.Case
	online, out, dir := false, "", ""
	usage := func() int {
		fmt.Fprintf(stderr, "usage: %s report [--online] [--case N] [--examiner NAME] [--org ORG] [--notes TEXT] [--out FILE] FOLDER\n\nWrites a chain-of-custody report in Portuguese (relatório de cadeia de custódia,\nCPP art. 158-B) for an audit log, as an HTML page to print or save as PDF.\nWithout --out it goes to FOLDER/relatorio-cadeia-de-custodia.html.\nWith --online, pending OpenTimestamps proofs are completed first, and each\nsaved Bitcoin trace hop is checked against a second server.\n", prog)
		return 2
	}
	val := func(i *int) (string, bool) {
		a := args[*i]
		if k := strings.IndexByte(a, '='); k > 0 {
			return a[k+1:], true
		}
		if *i+1 >= len(args) {
			return "", false
		}
		*i++
		return args[*i], true
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		name := a
		if k := strings.IndexByte(a, '='); k > 0 {
			name = a[:k]
		}
		var ok = true
		switch name {
		case "--online":
			online = true
		case "--case":
			c.Number, ok = val(&i)
		case "--examiner":
			c.Examiner, ok = val(&i)
		case "--org":
			c.Org, ok = val(&i)
		case "--notes":
			c.Notes, ok = val(&i)
		case "--out":
			out, ok = val(&i)
		default:
			if strings.HasPrefix(a, "-") || dir != "" {
				return usage()
			}
			dir = a
		}
		if !ok {
			return usage()
		}
	}
	if dir == "" {
		return usage()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	page, r, err := report.Build(ctx, dir, c, online, job.Version)
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", dir, err)
		return 1
	}
	if out == "" {
		out = filepath.Join(filepath.Dir(r.Path), "relatorio-cadeia-de-custodia.html")
	}
	if err := os.WriteFile(out, []byte(page), 0o644); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	sum, _, _ := audit.HashFile(out)
	os.WriteFile(out+".sha256", []byte(sum+"  "+filepath.Base(out)+"\n"), 0o644)
	fmt.Fprintf(stdout, "report: %s\nSHA-256: %s\n", out, sum)
	if !r.OK() {
		fmt.Fprintf(stdout, "the log has %d problem(s); the report lists them\n", len(r.Problems))
		return 1
	}
	return 0
}

// Tags manages the local attribution tag library.
func Tags(prog string, args []string, stdout, stderr io.Writer) int {
	dir := tags.DefaultDir()
	var rest []string
	for i := 0; i < len(args); i++ {
		if args[i] == "--dir" && i+1 < len(args) {
			dir = args[i+1]
			i++
			continue
		}
		rest = append(rest, args[i])
	}
	usage := func() int {
		fmt.Fprintf(stderr, `usage: %[1]s tags update            download GraphSense's public TagPacks (MIT) into the library
       %[1]s tags opensanctions     download OpenSanctions' crypto wallet lists (CC BY-NC 4.0: non-commercial use only)
       %[1]s tags list              list the packs in the library
       %[1]s tags lookup ADDRESS... show who each address belongs to, by which pack and source
       %[1]s tags import FILE...    add TagPack YAML files (yours or a colleague's)
Options: --dir FOLDER (default %[2]s)

Lookups are local: no address is sent anywhere. Packs use GraphSense's
TagPack format, so files written by the app can be shared or contributed.
`, prog, dir)
		return 2
	}
	if len(rest) == 0 {
		return usage()
	}
	switch rest[0] {
	case "update":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		if _, err := tags.Update(ctx, dir, nil, func(f string, a ...any) { fmt.Fprintf(stdout, f+"\n", a...) }); err != nil {
			fmt.Fprintf(stderr, "tags update: %v\n", err)
			return 1
		}
		return 0
	case "opensanctions":
		fmt.Fprintln(stdout, tags.OpenSanctionsLicence)
		ps, err := tags.UpdateOpenSanctions(context.Background(), dir, nil, time.Now().UTC())
		for _, p := range ps {
			fmt.Fprintf(stdout, "%6d  %s  sha256 %s\n", p.Tags, p.File, p.SHA256)
		}
		if err != nil {
			fmt.Fprintf(stderr, "tags opensanctions: %v\n", err)
			return 1
		}
		return 0
	case "list":
		l, err := tags.Load(dir)
		if err != nil {
			fmt.Fprintf(stderr, "%v\n", err)
			return 1
		}
		for _, p := range l.Packs {
			fmt.Fprintf(stdout, "%-10s %6d  %s  (%s)  sha256 %s\n", p.Origin, p.Tags, p.File, p.Title, p.SHA256[:16])
		}
		if m := tags.ReadManifest(dir); m != nil {
			fmt.Fprintf(stdout, "GraphSense packs: commit %s, fetched %s\n", m.Commit, m.Fetched)
		}
		fmt.Fprintf(stdout, "%d pack(s), %d tagged address(es)\n", len(l.Packs), l.Addresses())
		for _, e := range l.Errors {
			fmt.Fprintf(stderr, "  [!] %s\n", e)
		}
		return 0
	case "lookup":
		if len(rest) < 2 {
			return usage()
		}
		l, err := tags.Load(dir)
		if err != nil {
			fmt.Fprintf(stderr, "%v\n", err)
			return 1
		}
		for _, a := range rest[1:] {
			ts := l.Lookup(a)
			if len(ts) == 0 {
				fmt.Fprintf(stdout, "%s: no tag\n", a)
				continue
			}
			for _, t := range ts {
				fmt.Fprintf(stdout, "%s: %s", a, t.Label)
				if t.Category != "" {
					fmt.Fprintf(stdout, " [%s]", t.Category)
				}
				fmt.Fprintf(stdout, "  pack %q (%s)", t.Pack, t.PackFile)
				if t.Source != "" {
					fmt.Fprintf(stdout, "  source %s", t.Source)
				}
				if t.Confidence != "" {
					fmt.Fprintf(stdout, "  confidence %s", t.Confidence)
				}
				if t.LastMod != "" {
					fmt.Fprintf(stdout, "  as of %s", t.LastMod)
				}
				fmt.Fprintln(stdout)
			}
		}
		return 0
	case "import":
		if len(rest) < 2 {
			return usage()
		}
		code := 0
		for _, f := range rest[1:] {
			data, err := os.ReadFile(f)
			if err == nil {
				var path string
				var p tags.Pack
				path, p, err = tags.Import(dir, filepath.Base(f), data)
				if err == nil {
					fmt.Fprintf(stdout, "imported %s: %d tags, sha256 %s -> %s\n", f, p.Tags, p.SHA256, path)
					continue
				}
			}
			fmt.Fprintf(stderr, "%s: %v\n", f, err)
			code = 1
		}
		return code
	}
	return usage()
}

// Watch manages watched addresses and checks them for movements.
func Watch(prog string, args []string, stdout, stderr io.Writer) int {
	path := watch.DefaultPath()
	opt := map[string]string{}
	var rest []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "--") && a != "--help" {
			if i+1 >= len(args) {
				fmt.Fprintf(stderr, "%s needs a value\n", a)
				return 2
			}
			opt[a] = args[i+1]
			i++
			continue
		}
		rest = append(rest, a)
	}
	if v := opt["--file"]; v != "" {
		path = v
	}
	usage := func() int {
		fmt.Fprintf(stderr, `usage: %[1]s watch add ADDRESS [--note TEXT]
       %[1]s watch remove ADDRESS
       %[1]s watch list
       %[1]s watch check [--every 15m] [--etherscan-key K] [--trongrid-key K] [--api-base mempool]
       %[1]s watch notify [--desktop on|off] [--ntfy URL] [--telegram-token T --telegram-chat ID]
       %[1]s watch test-alert

Each check is an audited balance lookup kept in ~/.graph-viewer/runs/watch-*,
with the raw API answers as evidence. When an address's balance or number of
transactions changed since the last check, an alert goes to the desktop and,
if set, an ntfy topic or a Telegram chat. Keys can also come from the
GV_ETHERSCAN_KEY and GV_TRONGRID_KEY environment variables. Ethereum needs an
Etherscan key. The list is %[2]s (--file to use another).
`, prog, path)
		return 2
	}
	if len(rest) == 0 {
		return usage()
	}
	st, err := watch.Load(path)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	switch rest[0] {
	case "add":
		if len(rest) < 2 {
			return usage()
		}
		for _, a := range rest[1:] {
			e, err := st.Add(a, opt["--note"], "")
			if err != nil {
				fmt.Fprintln(stderr, err)
				return 1
			}
			fmt.Fprintf(stdout, "watching %s (%s)\n", e.Address, e.Chain)
		}
		return save(st, stderr)
	case "remove":
		if len(rest) < 2 {
			return usage()
		}
		for _, a := range rest[1:] {
			if !st.Remove(a, "") {
				fmt.Fprintf(stderr, "%s was not watched\n", a)
			}
		}
		return save(st, stderr)
	case "list":
		for _, e := range st.Entries {
			last := "never checked"
			if e.Last != nil {
				last = fmt.Sprintf("%v %s, %d tx, checked %s", e.Last.Amount, e.Last.Unit, e.Last.TxCount, e.Last.Checked)
			}
			fmt.Fprintf(stdout, "%s  %-4s  %s  %s\n", e.Address, e.Chain, last, e.Note)
		}
		n := st.Notify
		fmt.Fprintf(stdout, "%d address(es). Alerts: desktop %v, ntfy %v, telegram %v\n", len(st.Entries), n.Desktop, n.Ntfy != "", n.TelegramToken != "")
		return 0
	case "notify":
		if v, ok := opt["--desktop"]; ok {
			st.Notify.Desktop = v == "on" || v == "true" || v == "yes"
		}
		if v, ok := opt["--ntfy"]; ok {
			st.Notify.Ntfy = v
		}
		if v, ok := opt["--telegram-token"]; ok {
			st.Notify.TelegramToken = v
		}
		if v, ok := opt["--telegram-chat"]; ok {
			st.Notify.TelegramChat = v
		}
		return save(st, stderr)
	case "test-alert":
		for _, l := range watch.Send(context.Background(), st.Notify, "Graph Viewer test alert", "Alerts for watched addresses will look like this.", nil) {
			fmt.Fprintln(stdout, l)
		}
		return 0
	case "check":
		key := func(flag, env string) string {
			if v := opt[flag]; v != "" {
				return v
			}
			return os.Getenv(env)
		}
		home, _ := os.UserHomeDir()
		o := watch.Options{RunsDir: filepath.Join(home, ".graph-viewer", "runs"), EtherscanKey: key("--etherscan-key", "GV_ETHERSCAN_KEY"),
			TronGridKey: key("--trongrid-key", "GV_TRONGRID_KEY"), APIBase: opt["--api-base"], Prog: prog}
		every := time.Duration(0)
		if v := opt["--every"]; v != "" {
			d, err := time.ParseDuration(v)
			if err != nil || d < time.Minute {
				fmt.Fprintln(stderr, "--every needs a duration of at least 1m, e.g. 15m or 1h")
				return 2
			}
			every = d
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		log := crawl.Log{Out: io.Discard, Err: stderr}
		for {
			res, err := watch.Check(ctx, st, o, log)
			if err != nil {
				fmt.Fprintf(stderr, "check failed: %v\n", err)
				if every == 0 {
					return 1
				}
			} else {
				fmt.Fprintf(stdout, "%s checked %d address(es): %d moved, %d first seen. Evidence: %s (audit %s)\n", time.Now().Format("2006-01-02 15:04"), res.Checked, len(res.Changes), res.Baselines, res.RunDir, res.AuditHash)
				for _, e := range res.Errors {
					fmt.Fprintf(stderr, "  [!] %s\n", e)
				}
				if len(res.Changes) > 0 {
					title, body := watch.Message(res.Changes)
					fmt.Fprintf(stdout, "%s\n%s\n", title, body)
					for _, l := range watch.Send(ctx, st.Notify, title, body, nil) {
						fmt.Fprintf(stdout, "  alert %s\n", l)
					}
				}
			}
			if every == 0 {
				return 0
			}
			select {
			case <-ctx.Done():
				return 0
			case <-time.After(every):
			}
			if fresh, err := watch.Load(path); err == nil {
				st = fresh // pick up addresses added meanwhile
			}
		}
	}
	return usage()
}

func save(st *watch.Store, stderr io.Writer) int {
	if err := st.Save(); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

// verifyPackage unpacks a case package into a temporary folder and checks the
// package log and every log in it.
func verifyPackage(path string, online, asJSON bool, stdout, stderr io.Writer) bool {
	tmp, err := os.MkdirTemp("", "gv-verify-")
	if err != nil {
		fmt.Fprintln(stderr, err)
		return false
	}
	defer os.RemoveAll(tmp)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	o, err := casepkg.Open(ctx, path, tmp, online)
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", path, err)
		return false
	}
	if asJSON {
		b, _ := json.MarshalIndent(o, "", "  ")
		fmt.Fprintln(stdout, string(b))
		return o.OK
	}
	fmt.Fprintf(stdout, "%s\n  package SHA-256: %s\n  files listed in the package log: %d, all re-hashed\n  package log final hash: %s\n", path, o.SHA256, o.Package.Files, o.Package.Head)
	for _, pc := range o.Package.Timestamps {
		fmt.Fprintf(stdout, "  timestamp %s: %s\n", pc.File, firstNonEmpty(pc.Problem, pc.Status))
	}
	names := make([]string, 0, len(o.Logs))
	for n := range o.Logs {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		r := o.Logs[n]
		state := "intact"
		if !r.OK() {
			state = "PROBLEMS"
		}
		fmt.Fprintf(stdout, "  logs/%s: %d entries, %d responses, %d files: %s\n", n, r.Entries, r.Evidence, r.Files, state)
	}
	for _, rv := range o.Reviews {
		state := "intact"
		if !rv.Intact {
			state = "PROBLEMS"
		}
		fmt.Fprintf(stdout, "  review by %s (%s) at %s: %s; %s\n", rv.Reviewer, firstNonEmpty(rv.Role, "no role given"), rv.Time, casepkg.Verdicts[rv.Verdict], state)
		if rv.Remarks != "" {
			fmt.Fprintf(stdout, "    remarks: %s\n", rv.Remarks)
		}
	}
	if o.OK {
		fmt.Fprintln(stdout, "  result: OK, nothing was changed")
	} else {
		fmt.Fprintln(stdout, "  result: FAILED")
		for _, p := range o.Problems {
			fmt.Fprintf(stdout, "    %s\n", p)
		}
	}
	return o.OK
}

func firstNonEmpty(a ...string) string {
	for _, s := range a {
		if s != "" {
			return s
		}
	}
	return ""
}

// Review records a reviewer's sign-off on a case package, writing a new
// package with the review added; the original is not changed.
func Review(prog string, args []string, stdout, stderr io.Writer) int {
	var file string
	s := casepkg.SignOff{Version: job.Version}
	usage := func() int {
		fmt.Fprintf(stderr, "usage: %s review CASE.zip --reviewer NAME --verdict approved|remarks|objections [--role ROLE] [--remarks TEXT] [--ots] [--tsa URL]\n\nChecks the package, then records your sign-off in a timestamped review log\nand writes CASE_reviewed-TIME.zip next to it. The original is not changed.\n", prog)
		return 2
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		next := func() string {
			if i+1 < len(args) {
				i++
				return args[i]
			}
			return ""
		}
		switch a {
		case "--reviewer":
			s.Reviewer = next()
		case "--role":
			s.Role = next()
		case "--verdict":
			s.Verdict = next()
		case "--remarks":
			s.Remarks = next()
		case "--ots":
			s.Stamp.OTS = true
		case "--tsa":
			s.Stamp.TSA = job.TSAConfig(next())
		case "-h", "--help":
			return usage()
		default:
			if strings.HasPrefix(a, "-") || file != "" {
				return usage()
			}
			file = a
		}
	}
	if file == "" {
		return usage()
	}
	tmp, err := os.MkdirTemp("", "gv-review-")
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer os.RemoveAll(tmp)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	o, err := casepkg.Open(ctx, file, tmp, false)
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", file, err)
		return 1
	}
	if !o.OK {
		fmt.Fprintf(stderr, "warning: the package did not verify (%d problem(s)); the review records that\n", len(o.Problems))
	}
	h, _ := os.UserHomeDir()
	r, err := casepkg.Sign(ctx, o, s, filepath.Join(h, ".graph-viewer", "case-packages"))
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "review recorded: %s\n  SHA-256 %s\n  review log final hash %s\n", r.Path, r.SHA256, r.LogHash)
	if r.StampErr != "" {
		fmt.Fprintf(stdout, "  timestamp failed: %s\n", r.StampErr)
	} else if r.Stamped {
		fmt.Fprintln(stdout, "  timestamped")
	}
	return 0
}

// Bridge looks up where cross-chain transfers went.
func Bridge(prog string, args []string, stdout, stderr io.Writer) int {
	var txs []string
	var dir string
	var st audit.StampOptions
	asJSON, network := false, ""
	for i := 0; i < len(args); i++ {
		switch a := args[i]; a {
		case "--audit":
			if i+1 < len(args) {
				i++
				dir = args[i]
			}
		case "--network":
			if i+1 < len(args) {
				i++
				network = args[i]
			}
		case "--ots":
			st.OTS = true
		case "--tsa":
			if i+1 < len(args) {
				i++
				st.TSA = job.TSAConfig(args[i])
			}
		case "--json":
			asJSON = true
		case "-h", "--help":
			txs = nil
			i = len(args)
		default:
			txs = append(txs, a)
		}
	}
	if len(txs) == 0 {
		fmt.Fprintf(stderr, "usage: %s bridge [--network NAME] [--audit FOLDER [--ots] [--tsa URL]] [--json] TXHASH...\n\nAsks the LayerZero, Wormhole, Across, Circle CCTP and deBridge explorers and THORChain where each transaction's\ncross-chain transfer went (or came from): the other chain, its transaction\nand, where given, the recipient. --network (e.g. ethereum, base) is the chain the\ntransactions are on; it saves Circle CCTP lookups, which otherwise try each chain.\n", prog)
		return 2
	}
	if dir == "" && (st.OTS || st.TSA.URL != "") {
		fmt.Fprintln(stderr, "--ots and --tsa need --audit FOLDER")
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	qs := make([]bridge.Query, len(txs))
	for i, tx := range txs {
		qs[i] = bridge.Query{Tx: tx, Network: network}
	}
	rs, _, err := bridge.Run(ctx, qs, dir, st, job.Version, stderr)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if asJSON {
		b, _ := json.MarshalIndent(rs, "", "  ")
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	found := 0
	for _, r := range rs {
		for _, h := range r.Hops {
			found++
			name, verb := h.Bridge, "sent"
			if h.App != "" {
				name += " (" + h.App + ")"
			}
			if h.Direction == "in" {
				verb = "received"
			}
			fmt.Fprintf(stdout, "%s\n  %s, %s: %s -> %s\n", r.Tx, name, verb, h.SrcChain, h.DstChain)
			if h.From != "" {
				fmt.Fprintf(stdout, "  from %s\n", h.From)
			}
			if h.To != "" {
				fmt.Fprintf(stdout, "  to   %s\n", h.To)
			}
			if h.Amount != "" {
				fmt.Fprintf(stdout, "  amount %s %s\n", h.Amount, h.Token)
			}
			fmt.Fprintf(stdout, "  source tx %s\n  destination tx %s\n  status %s, %s\n", h.SrcTx, firstNonEmpty(h.DstTx, "(not yet)"), h.Status, h.Time)
		}
		if len(r.Hops) == 0 && len(r.Errors) == 0 {
			fmt.Fprintf(stdout, "%s\n  no cross-chain transfer known to LayerZero, Wormhole, Across, Circle CCTP, deBridge or THORChain\n", r.Tx)
		}
		for _, e := range r.Errors {
			fmt.Fprintf(stdout, "%s\n  lookup failed: %s\n", r.Tx, e)
		}
	}
	return 0
}
