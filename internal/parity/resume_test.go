package parity

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/CesarHPMP/graph-viewer/internal/btc"
	"github.com/CesarHPMP/graph-viewer/internal/cli"
	"github.com/CesarHPMP/graph-viewer/internal/crawl"
	"github.com/CesarHPMP/graph-viewer/internal/eth"
	"github.com/CesarHPMP/graph-viewer/internal/mockchain"
	"github.com/CesarHPMP/graph-viewer/internal/pycsv"
)

// --resume-unexpanded (a Go-only option) must expand every PATH/SEED address
// that a capped first run found but never expanded.
func TestResumeUnexpanded(t *testing.T) {
	btcSrv := httptest.NewServer(mockchain.NewBTC())
	defer btcSrv.Close()
	ethSrv := httptest.NewServer(mockchain.NewETH())
	defer ethSrv.Close()
	btc.APIBase, eth.APIBase = btcSrv.URL+"/api", ethSrv.URL+"/v2/api"
	wd, _ := os.Getwd()
	defer os.Chdir(wd)

	for _, c := range []struct{ chain, seed, key string }{
		{"eth", mockchain.ESeed, "test"},
		{"btc", mockchain.BSeed, ""},
	} {
		t.Run(c.chain, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir) // back out before TempDir is removed, which Windows needs
			base := []string{c.chain, "--rate-sleep", "0", "--hub-fanout-threshold", "50"}
			if c.key != "" {
				base = append(base, "--api-key", c.key)
			}
			run := func(args ...string) string {
				var out, errb bytes.Buffer
				if code := cli.Main("test", append(append([]string{}, base...), args...), &out, &errb); code != 0 {
					t.Fatalf("exit %d: %s", code, errb.String())
				}
				return out.String()
			}
			run("--seed", c.seed, "--depth", "3", "--max-addresses", "2", "--out", "a.csv", "--nodes-out", "an.csv")
			_, nodes, _ := pycsv.ReadFile(filepath.Join(dir, "an.csv"))
			_, edges, _ := pycsv.ReadFile(filepath.Join(dir, "a.csv"))
			expanded := map[string]bool{}
			for _, r := range edges {
				expanded[r.String("node_address")] = true
			}
			var waiting []string
			for _, n := range nodes {
				if !expanded[n.String("address")] && n.String("role") != "HUB_TERMINAL" && n.String("change_candidate") != "True" {
					waiting = append(waiting, n.String("address"))
				}
			}
			if len(waiting) == 0 {
				t.Fatal("first run left nothing unexpanded; the test needs a tighter cap")
			}
			log := run("--resume-from-nodes", "an.csv", "--resume-from-edges", "a.csv", "--resume-unexpanded", "--depth", "0", "--max-addresses", "100", "--out", "b.csv", "--nodes-out", "bn.csv")
			for _, a := range waiting {
				if !strings.Contains(log, "] "+a+"  received_at=") {
					t.Errorf("%s was not expanded on resume", a)
				}
			}
		})
	}
}

// Stopping a crawl in the middle of an address and continuing with
// --resume-unexpanded must give the same edges as one uninterrupted run.
func TestStopThenContinue(t *testing.T) {
	for _, c := range [][2]string{{"eth", "1"}, {"eth", "2"}, {"btc", "1"}, {"btc", "2"}} { // the mock chains go on past depth 1
		chain, depth := c[0], c[1]
		t.Run(chain+" depth "+depth, func(t *testing.T) {
			var srv http.Handler = mockchain.NewETH()
			seed, base := mockchain.ESeed, []string{"--api-key", "test"}
			if chain == "btc" {
				srv, seed, base = mockchain.NewBTC(), mockchain.BSeed, []string{"--hub-scan-max-pages", "4"}
			}
			var calls atomic.Int64
			var cancel context.CancelFunc
			stopAfter := int64(-1)
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if n := calls.Add(1); n == stopAfter && cancel != nil {
					cancel()
				}
				srv.ServeHTTP(w, r)
			}))
			defer ts.Close()
			btc.APIBase, eth.APIBase = ts.URL+"/api", ts.URL+"/v2/api"
			dir := t.TempDir()
			if d := os.Getenv("GV_KEEP"); d != "" {
				dir = d
			}
			args := func(extra ...string) []string {
				return append(append([]string{"--rate-sleep", "0", "--depth", depth, "--max-addresses", "50"}, base...), extra...)
			}
			runOnce := func(ctx context.Context, a []string) error {
				p, err := crawl.Parse("t", a, map[string][]crawl.Opt{"eth": eth.Options, "btc": btc.Options}[chain])
				if err != nil {
					t.Fatal(err)
				}
				l := crawl.Log{Out: io.Discard, Err: io.Discard}
				if os.Getenv("GV_DEBUG") != "" {
					l = crawl.Log{Out: os.Stderr, Err: os.Stderr}
				}
				if chain == "eth" {
					return eth.Run(ctx, eth.ConfigFrom(p), l)
				}
				return btc.Run(ctx, btc.ConfigFrom(p), l)
			}
			full := filepath.Join(dir, "full")
			if err := runOnce(context.Background(), args("--seed", seed, "--out", full+".csv", "--nodes-out", full+"_n.csv")); err != nil {
				t.Fatal(err)
			}
			// Stop at each API call in turn, then continue.
			for stop := 1; stop <= 40; stop++ {
				part := filepath.Join(dir, fmt.Sprintf("part%d", stop))
				ctx, c := context.WithCancel(context.Background())
				cancel, stopAfter = c, calls.Load()+int64(stop)
				if err := runOnce(ctx, args("--seed", seed, "--out", part+".csv", "--nodes-out", part+"_n.csv")); !errors.Is(err, context.Canceled) {
					if err == nil {
						break // the run finished before this stop point
					}
					t.Fatalf("want a stopped run, got %v", err)
				}
				if _, err := os.Stat(part + ".csv"); err != nil {
					continue // stopped before anything was found: nothing to continue
				}
				cancel = nil
				more := filepath.Join(dir, fmt.Sprintf("more%d", stop))
				if err := runOnce(context.Background(), args("--resume-from-nodes", part+"_n.csv", "--resume-from-edges", part+".csv", "--resume-unexpanded", "--out", more+".csv", "--nodes-out", more+"_n.csv")); err != nil {
					t.Fatal(err)
				}
				if got, want := edgeSet(t, more+".csv"), edgeSet(t, full+".csv"); !sameKeys(got, want) {
					t.Errorf("stop at call %d + continue gave %d distinct edges, one run gave %d", stop, len(got), len(want))
				}
			}
		})
	}
}

// edgeSet counts expansion rows by (node, tx, from, to).
func edgeSet(t *testing.T, path string) map[string]int {
	_, rows, err := pycsv.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]int{}
	for _, r := range rows {
		if r.String("edge_relation") == "hub_inbound_only" {
			continue
		}
		m[r.String("node_address")+"|"+r.String("tx_hash")+"|"+r.String("from")+"|"+r.String("to")]++
	}
	return m
}

func sameKeys(a, b map[string]int) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}
