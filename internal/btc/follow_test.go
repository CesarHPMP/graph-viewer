package btc

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/CesarHPMP/graph-viewer/internal/crawl"
	"github.com/CesarHPMP/graph-viewer/internal/pycsv"
)

// payment is a transaction: one a day, in the order they are listed.
type payment struct{ from, to []string }

func payTxid(i int) string { return fmt.Sprintf("%064x", i+1) }

// serveChain is an Esplora server with these payments. Addresses in answers get
// that body instead; EXCHANGE has a history too long to read.
func serveChain(t *testing.T, pays []payment, answers map[string]string) string {
	asTx := func(i int) Tx {
		var in, out []typedOut
		for _, a := range pays[i].from {
			in = append(in, typedOut{a, "v0_p2wpkh", 1000})
		}
		for _, a := range pays[i].to {
			out = append(out, typedOut{a, "v0_p2wpkh", 900})
		}
		x := tx(payTxid(i), in, out)
		x["status"] = map[string]any{"confirmed": true, "block_time": 1700000000 + i*crawl.DaySeconds}
		return x
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(r.URL.Path, "/") // /tx/ID, /address/X, /address/X/txs or /address/X/txs/chain/LAST
		txs := []Tx{}
		for i := len(pays) - 1; i >= 0; i-- { // newest first, like Esplora
			if parts[1] == "tx" && parts[2] == payTxid(i) {
				json.NewEncoder(w).Encode(asTx(i))
				return
			}
			if slices.Contains(pays[i].from, parts[2]) || slices.Contains(pays[i].to, parts[2]) {
				txs = append(txs, asTx(i))
			}
		}
		switch count := len(txs); {
		case answers[parts[2]] != "":
			fmt.Fprint(w, answers[parts[2]])
		case len(parts) > 3:
			if after := slices.IndexFunc(txs, func(t Tx) bool { return t.txid() == parts[len(parts)-1] }); after >= 0 {
				txs = txs[after+1:]
			}
			json.NewEncoder(w).Encode(txs[:min(len(txs), pageSize)])
		default:
			if parts[2] == "EXCHANGE" {
				count = 100000
			}
			json.NewEncoder(w).Encode(map[string]any{"chain_stats": map[string]any{"tx_count": count}})
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// runCrawl returns each address's role, the run's log and its error.
func runCrawl(t *testing.T, dir, url string, args ...string) (map[string]string, string, error) {
	a, err := crawl.Parse("t", append([]string{"--api-base", url, "--rate-sleep", "0", "--out", filepath.Join(dir, "e.csv"), "--nodes-out", filepath.Join(dir, "n.csv")}, args...), Options)
	if err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	err = Run(context.Background(), ConfigFrom(a), crawl.Log{Out: &log, Err: &log})
	_, nodes, _ := pycsv.ReadFile(filepath.Join(dir, "n.csv"))
	roles := map[string]string{}
	for _, n := range nodes {
		roles[n.String("address")] = n.String("role")
	}
	return roles, log.String(), err
}

func resumeArgs(dir string) []string {
	return []string{"--resume-from-nodes", filepath.Join(dir, "n.csv"), "--resume-from-edges", filepath.Join(dir, "e.csv"), "--resume-unexpanded"}
}

// An address checked before its turn comes is still followed: as the other
// output of the seed transaction, or as a change output paid again later.
func TestCheckedAddressIsFollowed(t *testing.T) {
	for name, c := range map[string]struct {
		seed string
		pays []payment
	}{
		"seed transaction": {payTxid(0), []payment{{[]string{"S"}, []string{"A", "Y"}}, {[]string{"A"}, []string{"Y"}}, {[]string{"Y"}, []string{"W"}}}},
		"change output":    {"S", []payment{{[]string{"F"}, []string{"S"}}, {[]string{"S", "Y"}, []string{"Z", "Y"}}, {[]string{"Z"}, []string{"Y"}}, {[]string{"Y"}, []string{"W"}}}},
	} {
		if roles, log, err := runCrawl(t, t.TempDir(), serveChain(t, c.pays, nil), "--seed", c.seed); err != nil || roles["W"] != "PATH" {
			t.Errorf("%s: W was not found: %v %v\n%s", name, roles, err, log)
		}
	}
}

// A change output paid again later is waiting to be expanded when the crawl
// stops at its limit: the run says so, and continuing expands it.
func TestContinueFollowsPaidChange(t *testing.T) {
	url := serveChain(t, []payment{{[]string{"F"}, []string{"S"}}, {[]string{"S", "Y"}, []string{"Z", "Y"}}, {[]string{"Z"}, []string{"Y"}}, {[]string{"Y"}, []string{"W"}}}, nil)
	dir := t.TempDir()
	if _, log, err := runCrawl(t, dir, url, "--seed", "S", "--max-addresses", "2"); err != nil || !strings.Contains(log, "found but not expanded: 1") {
		t.Errorf("Y is not counted as left over: %v\n%s", err, log)
	}
	if roles, log, err := runCrawl(t, t.TempDir(), url, resumeArgs(dir)...); err != nil || roles["W"] == "" {
		t.Errorf("continuing did not find W: %v %v\n%s", roles, err, log)
	}
}

// Continuing keeps the depth limit counted from the seed.
func TestContinueKeepsDepth(t *testing.T) {
	url := serveChain(t, []payment{{[]string{"S"}, []string{"A"}}, {[]string{"A"}, []string{"B"}}, {[]string{"B"}, []string{"C"}}, {[]string{"C"}, []string{"D"}}}, nil)
	full, part, more := t.TempDir(), t.TempDir(), t.TempDir()
	runCrawl(t, full, url, "--seed", "S", "--depth", "2")
	runCrawl(t, part, url, "--seed", "S", "--depth", "2", "--max-addresses", "2")
	runCrawl(t, more, url, append(resumeArgs(part), "--depth", "2")...)
	for _, f := range []string{"e.csv", "n.csv"} {
		want, _ := os.ReadFile(filepath.Join(full, f))
		if got, _ := os.ReadFile(filepath.Join(more, f)); string(got) != string(want) || len(want) == 0 {
			t.Errorf("%s after continuing:\n%s\nin one run:\n%s", f, got, want)
		}
	}
}

// A seed transaction that pays an exchange: its transactions are not read, so
// it is a hub, not an address expanded without finding any.
func TestSeedTransactionPaysHub(t *testing.T) {
	url := serveChain(t, []payment{{[]string{"S"}, []string{"A", "EXCHANGE"}}, {[]string{"A"}, []string{"B"}}}, nil)
	if roles, log, err := runCrawl(t, t.TempDir(), url, "--seed", payTxid(0)); err != nil || roles["EXCHANGE"] != "HUB_TERMINAL" {
		t.Errorf("%v %v\n%s", roles, err, log)
	}
}

// The transaction a crawl starts from is in its results, with who paid, even
// when its outputs were never spent, are hubs or could not be read.
func TestSeedTransactionIsInResults(t *testing.T) {
	url := serveChain(t, []payment{{[]string{"P"}, []string{"A", "B"}}, {[]string{"P"}, []string{"EXCHANGE"}}, {[]string{"P"}, []string{"BAD"}}, {[]string{"A"}, []string{"C"}}}, map[string]string{"BAD": "busy"})
	for i, want := range []string{"P>A P>B", "P>EXCHANGE", "P>BAD"} {
		for _, direction := range []string{"forward", "backward", "both"} {
			dir := t.TempDir()
			_, log, err := runCrawl(t, dir, url, "--seed", payTxid(i), "--direction", direction)
			_, rows, _ := pycsv.ReadFile(filepath.Join(dir, "e.csv"))
			got := map[string]bool{}
			for _, r := range rows {
				if r.String("tx_hash") == payTxid(i) {
					got[r.String("from")+">"+r.String("to")] = true
				}
			}
			if links := strings.Join(slices.Sorted(maps.Keys(got)), " "); err != nil || links != want {
				t.Errorf("%s: the seed transaction's links are %q, want %q (%v)\n%s", direction, links, want, err, log)
			}
		}
	}
}

// The nodes say which addresses were read, even one with nothing to follow,
// and continuing reads only the others.
func TestNodesSayWhatWasRead(t *testing.T) {
	url := serveChain(t, []payment{{[]string{"F"}, []string{"S"}}, {[]string{"S"}, []string{"A", "B"}}}, nil)
	dir := t.TempDir()
	read := func(dir string) string {
		_, nodes, _ := pycsv.ReadFile(filepath.Join(dir, "n.csv"))
		var got []string
		for _, n := range nodes {
			got = append(got, n.String("address")+"="+n.String("expanded"))
		}
		return strings.Join(got, " ")
	}
	if _, _, err := runCrawl(t, dir, url, "--seed", "S", "--max-addresses", "2"); err != nil || read(dir) != "S=True A=True B=False" {
		t.Errorf("capped: %s (%v)", read(dir), err)
	}
	more := t.TempDir()
	if _, log, err := runCrawl(t, more, url, resumeArgs(dir)...); err != nil || read(more) != "S=True A=True B=True" || strings.Contains(log, "] A ") {
		t.Errorf("continued: %s (%v)\n%s", read(more), err, log)
	}
}

// One unreadable answer fails that address only: the rest is saved, the log
// says so, and continuing finds what was missing.
func TestUnreadableAnswer(t *testing.T) {
	pays := []payment{{[]string{"F"}, []string{"S"}}, {[]string{"S"}, []string{"A", "D"}}, {[]string{"A"}, []string{"B"}}, {[]string{"D"}, []string{"E"}}}
	for _, answer := range []string{"<html>busy</html>", `{"error":"busy"}`, "null"} {
		dir := t.TempDir()
		roles, log, err := runCrawl(t, dir, serveChain(t, pays, map[string]string{"A": answer}), "--seed", "S")
		if err != nil || roles["A"] != "FETCH_FAILED" || roles["E"] != "PATH" || !strings.Contains(log, "giving up on A") {
			t.Errorf("%s: %v %v\n%s", answer, roles, err, log)
		}
		if roles, log, err := runCrawl(t, t.TempDir(), serveChain(t, pays, nil), resumeArgs(dir)...); err != nil || roles["B"] == "" || roles["A"] != "PATH" || strings.Contains(log, "FETCH FAILED") {
			t.Errorf("%s: continuing must find B and clear A: %v %v\n%s", answer, roles, err, log)
		}
		if _, _, err := runCrawl(t, t.TempDir(), serveChain(t, pays, map[string]string{"S": answer}), "--seed", "S"); err == nil {
			t.Errorf("%s: an unreadable seed must be an error", answer)
		}
	}
}

// busy is a chain where addr sent 60 payments to addresses of its own, after
// the payments first.
func busy(addr string, first ...payment) []payment {
	for i := range 60 {
		first = append(first, payment{[]string{addr}, []string{fmt.Sprintf("%s-%d", addr, i)}})
	}
	return first
}

// A seed with more transactions than are read is marked, and stays a seed that
// is expanded, also when the crawl is stopped in the middle of it and continued.
func TestBusySeedIsMarked(t *testing.T) {
	url := serveChain(t, busy("S"), nil)
	dir := t.TempDir()
	marked := func(dir string) bool {
		_, nodes, _ := pycsv.ReadFile(filepath.Join(dir, "n.csv"))
		return len(nodes) > 0 && nodes[0].String("hub_reason") == "history_truncated" && nodes[0].String("role") == "SEED" && nodes[0].String("expanded") == "True"
	}
	args := []string{"--depth", "1", "--hub-scan-max-pages", "1", "--hub-fanout-threshold", "2"} // 60 payments are many times that threshold
	if _, log, err := runCrawl(t, dir, url, append(args, "--seed", "S")...); err != nil || !marked(dir) {
		t.Errorf("first run: %v\n%s", err, log)
	}
	if err := crawl.WriteUnfinished(filepath.Join(dir, "n.csv"), "S"); err != nil {
		t.Fatal(err)
	}
	more := t.TempDir()
	if roles, log, err := runCrawl(t, more, url, append(args, resumeArgs(dir)...)...); err != nil || !marked(more) || roles["S-59"] != "PATH" {
		t.Errorf("continued: %v %v\n%s", roles, err, log)
	}
	url = serveChain(t, []payment{{[]string{"S"}, []string{"A"}}}, nil)
	if _, _, err := runCrawl(t, dir, url, append(args, "--seed", "S")...); err != nil || marked(dir) {
		t.Errorf("a seed read in full is marked (%v)", err)
	}
}

// A hub is expanded when its address is the seed, not when the seed is a
// transaction that paid it: what it does next is its other customers' money.
func TestOnlyATypedHubIsExpanded(t *testing.T) {
	url := serveChain(t, busy("HUB", payment{[]string{"V"}, []string{"HUB", "P"}}, payment{[]string{"P"}, []string{"Q"}}), nil)
	dir := t.TempDir()
	for name, args := range map[string][]string{"first run": {"--seed", payTxid(0), "--max-addresses", "1"}, "whole": {"--seed", payTxid(0)}} {
		roles, log, err := runCrawl(t, dir, url, args...)
		if err != nil || roles["HUB"] != "HUB_TERMINAL" || roles["HUB-1"] != "" {
			t.Errorf("%s: %v %v\n%s", name, roles, err, log)
		}
	}
	if roles, _, err := runCrawl(t, dir, url, "--seed", "HUB"); err != nil || roles["HUB"] != "SEED" || roles["HUB-1"] != "PATH" {
		t.Errorf("typed: %v %v", roles, err)
	}
	// Stopped before the hub's turn, the continued run leaves it closed too.
	url = serveChain(t, busy("HUB", payment{[]string{"V"}, []string{"P", "HUB"}}, payment{[]string{"P"}, []string{"Q"}}), nil)
	if roles, _, err := runCrawl(t, dir, url, "--seed", payTxid(0), "--max-addresses", "1"); err != nil || roles["HUB"] != "SEED" {
		t.Fatalf("stopped: %v %v", roles, err)
	}
	if roles, log, err := runCrawl(t, t.TempDir(), url, resumeArgs(dir)...); err != nil || roles["HUB"] != "HUB_TERMINAL" || roles["HUB-1"] != "" || roles["Q"] == "" {
		t.Errorf("continued: %v %v\n%s", roles, err, log)
	}
}

// Continuing a crawl that left nothing to expand, at any depth, says so and
// writes nothing.
func TestNothingLeftToContinue(t *testing.T) {
	url := serveChain(t, []payment{{[]string{"S"}, []string{"A"}}, {[]string{"A"}, []string{"B"}}, {[]string{"B"}, []string{"C"}}}, nil)
	dir, more := t.TempDir(), t.TempDir()
	if _, _, err := runCrawl(t, dir, url, "--seed", "S", "--depth", "1"); err != nil {
		t.Fatal(err)
	}
	if roles, log, err := runCrawl(t, more, url, append(resumeArgs(dir), "--depth", "4")...); err != nil || len(roles) > 0 || !strings.Contains(log, crawl.NothingLeft) {
		t.Errorf("%v %v\n%s", roles, err, log)
	}
}
