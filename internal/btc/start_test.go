package btc

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/CesarHPMP/graph-viewer/internal/crawl"
	"github.com/CesarHPMP/graph-viewer/internal/pycsv"
)

// The seed is paid on days 10 and 40 and pays P on days 11 and 41; P pays
// EARLY on day 20 and LATE on day 300. Backward, from the seed: P pays it on
// days 10 and 40, EARLY pays P on day 5 and LATE pays P on day 30.
// Every payment must be followed, whichever is listed first.
func TestCrawlStart(t *testing.T) {
	const T0 = 1700000000
	for _, c := range []struct {
		direction string
		pays      map[int][2]string // day -> from, to
	}{
		{"forward", map[int][2]string{10: {"F", "S"}, 11: {"S", "P"}, 20: {"P", "EARLY"}, 40: {"F", "S"}, 41: {"S", "P"}, 300: {"P", "LATE"}}},
		{"backward", map[int][2]string{5: {"EARLY", "P"}, 10: {"P", "S"}, 30: {"LATE", "P"}, 40: {"P", "S"}}},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			parts := strings.Split(r.URL.Path, "/") // /address/X or /address/X/txs
			var days []int
			for d, p := range c.pays {
				if p[0] == parts[2] || p[1] == parts[2] {
					days = append(days, d)
				}
			}
			if len(parts) == 3 {
				json.NewEncoder(w).Encode(map[string]any{"chain_stats": map[string]any{"tx_count": len(days)}})
				return
			}
			sort.Sort(sort.Reverse(sort.IntSlice(days))) // newest first, like Esplora
			txs := []Tx{}
			for _, d := range days {
				x := tx(strings.Repeat("0", 60)+string(rune('a'+d%26))+c.pays[d][0], []typedOut{{c.pays[d][0], "v0_p2wpkh", 1000}}, []typedOut{{c.pays[d][1], "v0_p2wpkh", 900}})
				x["status"] = map[string]any{"confirmed": true, "block_time": T0 + d*crawl.DaySeconds}
				txs = append(txs, x)
			}
			json.NewEncoder(w).Encode(txs)
		}))
		dir := t.TempDir()
		a, err := crawl.Parse("t", []string{"--seed", "S", "--api-base", srv.URL, "--direction", c.direction, "--rate-sleep", "0", "--out", filepath.Join(dir, "e.csv"), "--nodes-out", filepath.Join(dir, "n.csv")}, Options)
		if err != nil {
			t.Fatal(err)
		}
		if err := Run(context.Background(), ConfigFrom(a), crawl.Log{Out: io.Discard, Err: io.Discard}); err != nil {
			t.Fatal(err)
		}
		srv.Close()
		_, nodes, _ := pycsv.ReadFile(filepath.Join(dir, "n.csv"))
		found := map[string]bool{}
		for _, n := range nodes {
			found[n.String("address")] = true
		}
		if !found["EARLY"] || !found["LATE"] {
			t.Errorf("%s: followed only %v", c.direction, found)
		}
	}
}
