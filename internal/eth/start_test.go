package eth

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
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
	type pay struct {
		day      int
		from, to string
	}
	addr := func(c string) string { return "0x" + strings.Repeat(c, 40) }
	seed, funder, p, early, late := addr("1"), addr("2"), addr("3"), addr("4"), addr("5")
	old := APIBase
	defer func() { APIBase = old }()
	for direction, pays := range map[string][]pay{ // oldest first, like Etherscan
		"forward":  {{10, funder, seed}, {11, seed, p}, {20, p, early}, {40, funder, seed}, {41, seed, p}, {300, p, late}},
		"backward": {{5, early, p}, {10, p, seed}, {30, late, p}, {40, p, seed}},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			res := []any{}
			switch q.Get("action") {
			case "eth_getCode":
				json.NewEncoder(w).Encode(map[string]any{"result": "0x"})
				return
			case "txlist":
				for _, x := range pays {
					if a := q.Get("address"); a == x.from || a == x.to {
						res = append(res, map[string]any{"hash": "0x" + strconv.Itoa(x.day), "blockNumber": strconv.Itoa(x.day), "timeStamp": strconv.Itoa(1700000000 + x.day*crawl.DaySeconds), "from": x.from, "to": x.to, "value": "1000000000000000000", "isError": "0"})
					}
				}
			}
			json.NewEncoder(w).Encode(map[string]any{"status": "1", "message": "OK", "result": res})
		}))
		APIBase = srv.URL
		dir := t.TempDir()
		a, err := crawl.Parse("t", []string{"--api-key", "k", "--seed", seed, "--direction", direction, "--rate-sleep", "0", "--out", filepath.Join(dir, "e.csv"), "--nodes-out", filepath.Join(dir, "n.csv")}, Options)
		if err != nil {
			t.Fatal(err)
		}
		if err := Run(context.Background(), ConfigFrom(a), crawl.Log{Out: io.Discard, Err: io.Discard}); err != nil {
			t.Fatal(err)
		}
		srv.Close()
		_, nodes, _ := pycsv.ReadFile(filepath.Join(dir, "n.csv"))
		var found []string
		for _, n := range nodes {
			found = append(found, n.String("address"))
		}
		if !slices.Contains(found, early) || !slices.Contains(found, late) {
			t.Errorf("%s: followed only %v", direction, found)
		}
	}
}
