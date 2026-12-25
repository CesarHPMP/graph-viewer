// Package crawl holds what the ETH and BTC crawlers share: logging, stoppable
// sleeps, argument parsing in argparse's style, labels and the timing heuristic.
package crawl

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/CesarHPMP/graph-viewer/internal/pycsv"
)

const DaySeconds = 86400

// Log carries a crawl's two output streams (stdout and stderr in the CLI,
// the log pane in the app).
type Log struct{ Out, Err io.Writer }

func (l Log) Printf(format string, a ...any) { fmt.Fprintf(l.Out, format+"\n", a...) }
func (l Log) Errorf(format string, a ...any) { fmt.Fprintf(l.Err, format+"\n", a...) }

// SafeCell keeps a spreadsheet from running text as a formula: text that
// starts with = + - or @ (and isn't a number) gets a leading quote.
func SafeCell(s string) string {
	if _, err := strconv.ParseFloat(s, 64); err != nil && s != "" && strings.ContainsRune("=+-@", rune(s[0])) {
		return "'" + s
	}
	return s
}

// Sleep waits, or returns the context's error as soon as the run is stopped.
func Sleep(ctx context.Context, seconds float64) error {
	if seconds <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(time.Duration(seconds * float64(time.Second)))
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// ISO is datetime.fromtimestamp(ts, tz=utc).isoformat(), or "n/a" for 0.
func ISO(ts int64) string {
	if ts == 0 {
		return "n/a"
	}
	return time.Unix(ts, 0).UTC().Format("2006-01-02T15:04:05") + "+00:00"
}

// UTC is time.strftime("%Y-%m-%d %H:%M:%S", time.gmtime(ts)).
func UTC(ts int64) string { return time.Unix(ts, 0).UTC().Format("2006-01-02 15:04:05") }

// ParseDate parses YYYY-MM-DD as midnight UTC.
func ParseDate(s string) (int64, error) {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return 0, fmt.Errorf("time data '%s' does not match format '%%Y-%%m-%%d'", s)
	}
	return t.Unix(), nil
}

// ParseInt reads an integer cell; an empty or unreadable one is nil.
func ParseInt(v string) pycsv.Value {
	n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil {
		return nil
	}
	return n
}

// NothingLeft is said, and nothing is written, when a run to continue has no
// address left to expand.
const NothingLeft = "Nothing was left to continue: every address that crawl could expand within its depth is already expanded. This doesn't mean the trail ends there. For more hops, run a new crawl with a greater --depth."

// LimitNote says when a crawl stopped at --max-addresses with addresses left.
func LimitNote(log Log, visited, limit, waiting int) {
	if waiting > 0 && visited >= limit {
		log.Errorf("  [!] stopped at --max-addresses %d: %d address(es) found were not expanded. Raise the limit and continue the crawl to follow them.", limit, waiting)
	}
}

// Label is one entry of an address,label[,category] CSV.
type Label struct{ Label, Category string }

// LoadLabels reads a label CSV; lower folds addresses (ETH), BTC keeps case.
func LoadLabels(path string, lower bool, log Log) (map[string]Label, error) {
	labels := map[string]Label{}
	fields, rows, err := pycsv.ReadFile(path)
	if err != nil {
		return nil, err
	}
	has := false
	for _, f := range fields {
		if strings.ToLower(strings.TrimSpace(f)) == "address" {
			has = true
		}
	}
	if !has {
		if lower {
			log.Errorf("  [!] --label-csv %s has no 'address' column -- expected header like 'address,label,category'. No labels loaded.", path)
		} else {
			log.Errorf("  [!] --label-csv has no 'address' column")
		}
		return labels, nil
	}
	for _, raw := range rows {
		row := map[string]string{}
		for _, k := range raw.Keys {
			row[strings.ToLower(strings.TrimSpace(k))] = raw.String(k)
		}
		addr := strings.TrimSpace(row["address"])
		if lower {
			addr = strings.ToLower(addr)
		}
		if addr == "" {
			continue
		}
		labels[addr] = Label{strings.TrimSpace(row["label"]), strings.TrimSpace(row["category"])}
	}
	return labels, nil
}

// BotFlag is one address with unusually regular send timing.
type BotFlag struct {
	Addr    string
	TxCount int
	MeanSec float64
	CV      float64
}

func (f BotFlag) String() string {
	return fmt.Sprintf("{'tx_count': %d, 'mean_interval_sec': %s, 'coefficient_of_variation': %s}",
		f.TxCount, pycsv.PyFloat(f.MeanSec), pycsv.PyFloat(f.CV))
}

func round(x float64, n int) float64 {
	p := math.Pow(10, float64(n))
	return math.RoundToEven(x*p) / p
}

// FlagBotLike mirrors flag_bot_like_patterns(): in-window send times per
// sender, flagged when their intervals have a coefficient of variation < 0.15.
func FlagBotLike(rows []*pycsv.Row, timeKey string) []BotFlag {
	const minTx, cvMax = 6, 0.15
	by := map[string][]int64{}
	var order []string
	for _, r := range rows {
		ts, _ := r.Get(timeKey).(int64)
		inw, _ := r.Get("in_window").(bool)
		if ts == 0 || !inw {
			continue
		}
		from := r.String("from")
		if _, ok := by[from]; !ok {
			order = append(order, from)
		}
		by[from] = append(by[from], ts)
	}
	var flags []BotFlag
	for _, addr := range order {
		seen := map[int64]bool{}
		var ts []int64
		for _, t := range by[addr] {
			if !seen[t] {
				seen[t] = true
				ts = append(ts, t)
			}
		}
		sort.Slice(ts, func(i, j int) bool { return ts[i] < ts[j] })
		if len(ts) < minTx {
			continue
		}
		var sum float64
		deltas := make([]float64, len(ts)-1)
		for i := 1; i < len(ts); i++ {
			deltas[i-1] = float64(ts[i] - ts[i-1])
			sum += deltas[i-1]
		}
		mean := sum / float64(len(deltas))
		if mean == 0 {
			continue
		}
		var v float64
		for _, d := range deltas {
			v += (d - mean) * (d - mean)
		}
		cv := math.Sqrt(v/float64(len(deltas))) / mean
		if cv < cvMax {
			flags = append(flags, BotFlag{addr, len(ts), round(mean, 2), round(cv, 3)})
		}
	}
	return flags
}

// ---- argparse-style options ----------------------------------------------

type Opt struct {
	Name     string // "--api-key"
	Kind     string // "str", "int", "float", "flag", "list"
	Default  any
	Choices  []string
	Required bool
	Help     string
}

type Args map[string]any

func (a Args) Str(k string) string {
	s, _ := a[k].(string)
	return s
}
func (a Args) Int(k string) int       { v, _ := a[k].(int); return v }
func (a Args) Float(k string) float64 { v, _ := a[k].(float64); return v }
func (a Args) Flag(k string) bool     { v, _ := a[k].(bool); return v }
func (a Args) List(k string) []string { v, _ := a[k].([]string); return v }

// Usage lists the options for --help.
func Usage(prog, desc string, opts []Opt) string {
	var b strings.Builder
	fmt.Fprintf(&b, "usage: %s [options]\n\n%s\n\noptions:\n", prog, desc)
	for _, o := range opts {
		arg := ""
		switch o.Kind {
		case "list":
			arg = " [ADDR ...]"
		case "flag":
		default:
			arg = " " + strings.ToUpper(strings.ReplaceAll(strings.TrimPrefix(o.Name, "--"), "-", "_"))
		}
		fmt.Fprintf(&b, "  %s%s\n", o.Name, arg)
		if o.Help != "" {
			fmt.Fprintf(&b, "        %s\n", o.Help)
		}
	}
	return b.String()
}

// ErrHelp is returned by Parse for -h/--help.
var ErrHelp = fmt.Errorf("help requested")

// Parse reads argv like argparse would for these options.
func Parse(prog string, argv []string, opts []Opt) (Args, error) {
	byName := map[string]Opt{}
	out := Args{}
	for _, o := range opts {
		byName[o.Name] = o
		switch o.Kind {
		case "flag":
			out[o.Name] = false
		case "list":
			out[o.Name] = []string{}
		default:
			out[o.Name] = o.Default
		}
	}
	for i := 0; i < len(argv); i++ {
		a, val, hasVal := argv[i], "", false
		if a == "-h" || a == "--help" {
			return nil, ErrHelp
		}
		if strings.HasPrefix(a, "--") && strings.Contains(a, "=") {
			a, val, _ = strings.Cut(a, "=")
			hasVal = true
		}
		o, ok := byName[a]
		if !ok {
			return nil, fmt.Errorf("%s: error: unrecognized arguments: %s", prog, argv[i])
		}
		switch o.Kind {
		case "flag":
			out[o.Name] = true
			continue
		case "list":
			var list []string
			if hasVal {
				list = append(list, val)
			}
			for i+1 < len(argv) && !strings.HasPrefix(argv[i+1], "--") {
				i++
				list = append(list, argv[i])
			}
			out[o.Name] = list
			continue
		}
		if !hasVal {
			if i+1 >= len(argv) {
				return nil, fmt.Errorf("%s: error: argument %s: expected one argument", prog, a)
			}
			i++
			val = argv[i]
		}
		switch o.Kind {
		case "int":
			n, err := strconv.Atoi(strings.TrimSpace(val))
			if err != nil {
				return nil, fmt.Errorf("%s: error: argument %s: invalid int value: '%s'", prog, a, val)
			}
			out[o.Name] = n
		case "float":
			n, err := strconv.ParseFloat(strings.TrimSpace(val), 64)
			if err != nil {
				return nil, fmt.Errorf("%s: error: argument %s: invalid float value: '%s'", prog, a, val)
			}
			out[o.Name] = n
		default:
			if len(o.Choices) > 0 {
				okc := false
				for _, c := range o.Choices {
					okc = okc || c == val
				}
				if !okc {
					q := make([]string, len(o.Choices))
					for j, c := range o.Choices {
						q[j] = "'" + c + "'"
					}
					return nil, fmt.Errorf("%s: error: argument %s: invalid choice: '%s' (choose from %s)", prog, a, val, strings.Join(q, ", "))
				}
			}
			out[o.Name] = val
		}
	}
	for _, o := range opts {
		if o.Required && out[o.Name] == nil {
			return nil, fmt.Errorf("%s: error: the following arguments are required: %s", prog, o.Name)
		}
	}
	return out, nil
}

// WriteUnfinished records, next to a nodes CSV, the address a stopped run was
// in the middle of ("<nodes>.unfinished"), or removes a stale record.
func WriteUnfinished(nodesPath, addr string) error {
	p := nodesPath + ".unfinished"
	if addr == "" {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	return os.WriteFile(p, []byte(addr+"\n"), 0o644)
}

// ReadUnfinished returns the address recorded by WriteUnfinished, or "".
func ReadUnfinished(nodesPath string) string {
	b, err := os.ReadFile(nodesPath + ".unfinished")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// Short abbreviates a long address or hash for messages: head…tail.
func Short(s string) string {
	if len(s) > 16 {
		return s[:8] + "…" + s[len(s)-6:]
	}
	return s
}
