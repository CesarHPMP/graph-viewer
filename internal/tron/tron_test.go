package tron

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/CesarHPMP/graph-viewer/internal/crawl"
)

func TestAddresses(t *testing.T) {
	// Known pair: the USDT contract.
	if got := ToHex(USDT); got != "0xa614f803b6fd780986a42c78ec9c7f77e6ded13c" || ToHex(USDT[:33]+"x") != "" {
		t.Fatalf("ToHex = %s", got)
	}
	if got := FromHex("41a614f803b6fd780986a42c78ec9c7f77e6ded13c"); got != USDT {
		t.Fatalf("FromHex = %s, want %s", got, USDT)
	}
	if !Valid(USDT) || Valid("TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6u") || Valid("0xabc") {
		t.Fatal("Valid gives wrong answers")
	}
}

// A tiny TronGrid: seed S gets 100 USDT from F, sends 60 to A (TRX 5 too)
// and 40 to H. H talks to 60 addresses, so it is a hub. A sends 60 on to B.
// Pages hold 2 items, to exercise fingerprints.
type xfer struct {
	from, to string
	ts       int64
	usdt     int64 // in units of 1e-6
	trx      int64 // in sun
	approval bool
}

func mock(t *testing.T, xs []xfer) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(parts) < 4 || parts[0] != "v1" || parts[1] != "accounts" {
			http.NotFound(w, r)
			return
		}
		addr := parts[2]
		trc20 := len(parts) == 5 && parts[4] == "trc20"
		q := r.URL.Query()
		lo, _ := strconv.ParseInt(q.Get("min_timestamp"), 10, 64)
		hi, _ := strconv.ParseInt(q.Get("max_timestamp"), 10, 64)
		var items []any
		for i, x := range xs {
			if x.from != addr && x.to != addr {
				continue
			}
			ms := x.ts * 1000
			if (lo > 0 && ms < lo) || (hi > 0 && ms > hi) {
				continue
			}
			h := fmt.Sprintf("%064x", i+1)
			if trc20 && (x.usdt > 0 || x.approval) {
				ty := "Transfer"
				if x.approval {
					ty = "Approval"
				}
				items = append(items, map[string]any{"transaction_id": h, "block_timestamp": ms, "from": x.from, "to": x.to, "type": ty, "value": strconv.FormatInt(x.usdt, 10),
					"token_info": map[string]any{"symbol": "USDT", "address": USDT, "decimals": 6}})
			}
			if !trc20 && x.trx > 0 {
				items = append(items, map[string]any{"txID": h, "blockNumber": 100 + i, "block_timestamp": ms, "ret": []any{map[string]any{"contractRet": "SUCCESS"}},
					"raw_data": map[string]any{"contract": []any{map[string]any{"type": "TransferContract", "parameter": map[string]any{"value": map[string]any{
						"owner_address": toHex(x.from), "to_address": toHex(x.to), "amount": x.trx}}}}}})
			}
		}
		start, _ := strconv.Atoi(q.Get("fingerprint"))
		end := min(start+2, len(items))
		meta := map[string]any{}
		if end < len(items) {
			meta["fingerprint"] = strconv.Itoa(end)
		}
		json.NewEncoder(w).Encode(map[string]any{"success": true, "data": items[start:end], "meta": meta})
	}))
}

var hexByAddr = map[string]string{}

func toHex(a string) string { return hexByAddr[a] }

func addr(n int) string {
	h := fmt.Sprintf("41%040x", n+1)
	a := FromHex(h)
	hexByAddr[a] = h
	return a
}

// testChain: S gets 100 USDT from F, sends 60 to A (TRX 5 too) and 40 to H,
// which pays 60 addresses (a hub). A sends 60 on to B.
func testChain() (xs []xfer, S, A, B, H string) {
	S, F, A, B, H := addr(1), addr(2), addr(3), addr(4), addr(5)
	day := int64(86400)
	t0 := int64(1700000000)
	xs = []xfer{
		{from: F, to: S, ts: t0, usdt: 100_000000},
		{from: S, to: A, ts: t0 + day, usdt: 60_000000},
		{from: S, to: A, ts: t0 + day + 60, trx: 5_000000},
		{from: S, to: H, ts: t0 + 2*day, usdt: 40_000000},
		{from: S, to: B, ts: t0 + 2*day, approval: true},
		{from: A, to: B, ts: t0 + 3*day, usdt: 60_000000},
		{from: S, to: A, ts: t0 + 400*day, usdt: 1_000000}, // outside the window
	}
	for i := 0; i < 60; i++ {
		xs = append(xs, xfer{from: H, to: addr(100 + i), ts: t0 + 3*day, usdt: 1_000000})
	}
	return xs, S, A, B, H
}

func TestCrawl(t *testing.T) {
	xs, S, A, B, H := testChain()
	srv := mock(t, xs)
	defer srv.Close()
	old := APIBase
	APIBase = srv.URL
	defer func() { APIBase = old }()

	dir := t.TempDir()
	a, err := crawl.Parse("t", []string{"--seed", S, "--rate-sleep", "0", "--out", filepath.Join(dir, "e.csv"), "--nodes-out", filepath.Join(dir, "n.csv")}, Options)
	if err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if err := Run(context.Background(), ConfigFrom(a), crawl.Log{Out: &out, Err: &errb}); err != nil {
		t.Fatalf("%v\n%s\n%s", err, out.String(), errb.String())
	}
	rows := readCSV(t, filepath.Join(dir, "e.csv"))
	nodes := readCSV(t, filepath.Join(dir, "n.csv"))
	role := map[string]string{}
	for _, n := range nodes {
		role[n["address"]] = n["role"]
	}
	if role[S] != "SEED" || role[A] != "PATH" || role[H] != "HUB_TERMINAL" || role[B] != "PATH" {
		t.Fatalf("roles: %v\n%s", role, out.String())
	}
	var trx, approvals, aToB int
	for _, r := range rows {
		if r["transfer_type"] == "trx" && r["amount"] == "5.0" && r["from"] == S && r["to"] == A {
			trx++
		}
		if r["from"] == S && r["to"] == B {
			approvals++
		}
		if r["from"] == A && r["to"] == B && r["asset"] == "USDT" && r["amount"] == "60.0" {
			aToB++
		}
	}
	if trx == 0 || approvals != 0 || aToB == 0 {
		t.Fatalf("trx=%d approvals=%d aToB=%d\n%s", trx, approvals, aToB, out.String())
	}
	if !strings.Contains(out.String(), "first and last INCOMING transactions") || !strings.Contains(out.String(), "1 of the seed's 4 payment(s) to follow are outside its window") {
		t.Fatalf("anchor: %s", out.String())
	}
}

func readCSV(t *testing.T, p string) []map[string]string {
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	recs, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]string
	for _, r := range recs[1:] {
		m := map[string]string{}
		for i, h := range recs[0] {
			m[h] = r[i]
		}
		out = append(out, m)
	}
	return out
}

// Stopping at any API call and continuing gives the same CSVs as one run.
func TestStopThenContinue(t *testing.T) {
	xs, S, _, _, _ := testChain()
	var calls atomic.Int64
	stopAt, cancel := int64(0), context.CancelFunc(nil)
	inner := mock(t, xs)
	defer inner.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == stopAt {
			cancel()
		}
		resp, err := http.Get(inner.URL + r.URL.RequestURI())
		if err == nil {
			defer resp.Body.Close()
			io.Copy(w, resp.Body)
		}
	}))
	defer srv.Close()
	old := APIBase
	APIBase = srv.URL
	defer func() { APIBase = old }()
	dir := t.TempDir()
	run := func(ctx context.Context, name string, extra ...string) error {
		a, err := crawl.Parse("t", append([]string{"--rate-sleep", "0", "--out", filepath.Join(dir, name+".csv"), "--nodes-out", filepath.Join(dir, name+"_n.csv")}, extra...), Options)
		if err != nil {
			t.Fatal(err)
		}
		return Run(ctx, ConfigFrom(a), crawl.Log{Out: io.Discard, Err: io.Discard})
	}
	if err := run(context.Background(), "full", "--seed", S); err != nil {
		t.Fatal(err)
	}
	want, wantNodes := sorted(t, dir, "full")
	for stop := int64(1); ; stop++ {
		part := fmt.Sprintf("part%d", stop)
		ctx, c := context.WithCancel(context.Background())
		cancel, stopAt = c, calls.Load()+stop
		err := run(ctx, part, "--seed", S)
		if err == nil {
			t.Logf("checked stops at calls 1 to %d", stop-1)
			break // finished before this call
		}
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(dir, part+".csv")); err != nil {
			continue // stopped before anything was found
		}
		stopAt = 0
		more := "more" + part
		if err := run(context.Background(), more, "--resume-from-nodes", filepath.Join(dir, part+"_n.csv"), "--resume-from-edges", filepath.Join(dir, part+".csv")); err != nil {
			t.Fatal(err)
		}
		if got, gotNodes := sorted(t, dir, more); got != want || gotNodes != wantNodes {
			t.Fatalf("stop at call %d + continue differs from one run:\n%s\n---\n%s\n%s\n---\n%s", stop, got, want, gotNodes, wantNodes)
		}
	}
}

// sorted is a run's edge rows and node rows, each sorted, as text.
func sorted(t *testing.T, dir, name string) (string, string) {
	text := func(p string) string {
		b, err := os.ReadFile(filepath.Join(dir, p))
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(string(b)), "\n")
		slices.Sort(lines)
		return strings.Join(lines, "\n")
	}
	return text(name + ".csv"), text(name + "_n.csv")
}

// The seed is paid on days 10 and 40 and pays P on days 11 and 41; P pays
// EARLY on day 20 and LATE on day 300. Backward, from the seed: P pays it on
// days 10 and 40, EARLY pays P on day 5 and LATE pays P on day 30.
// Every payment must be followed, whichever is listed first.
func TestCrawlStart(t *testing.T) {
	seed, funder, p, early, late := addr(1), addr(2), addr(3), addr(4), addr(5)
	pay := func(day int64, from, to string) xfer {
		return xfer{from: from, to: to, ts: 1700000000 + day*86400, usdt: 5_000000}
	}
	old := APIBase
	defer func() { APIBase = old }()
	for direction, xs := range map[string][]xfer{
		"forward":  {pay(10, funder, seed), pay(11, seed, p), pay(20, p, early), pay(40, funder, seed), pay(41, seed, p), pay(300, p, late)},
		"backward": {pay(5, early, p), pay(10, p, seed), pay(30, late, p), pay(40, p, seed)},
	} {
		srv := mock(t, xs)
		APIBase = srv.URL
		dir := t.TempDir()
		a, err := crawl.Parse("t", []string{"--seed", seed, "--direction", direction, "--rate-sleep", "0", "--out", filepath.Join(dir, "e.csv"), "--nodes-out", filepath.Join(dir, "n.csv")}, Options)
		if err != nil {
			t.Fatal(err)
		}
		if err := Run(context.Background(), ConfigFrom(a), crawl.Log{Out: io.Discard, Err: io.Discard}); err != nil {
			t.Fatal(err)
		}
		srv.Close()
		found := map[string]bool{}
		for _, n := range readCSV(t, filepath.Join(dir, "n.csv")) {
			found[n["address"]] = true
		}
		if !found[early] || !found[late] {
			t.Errorf("%s: followed only %v", direction, found)
		}
	}
}
