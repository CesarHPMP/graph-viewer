package tron

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CesarHPMP/graph-viewer/internal/crawl"
)

// runCrawl crawls the test chain, with answers changing what TronGrid sends,
// and returns each address's role, the rows and the error.
func runCrawl(t *testing.T, dir string, xs []xfer, answer func(path, body string) string, args ...string) (map[string]string, []map[string]string, error) {
	inner := mock(t, xs)
	defer inner.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := httptest.NewRecorder()
		inner.Config.Handler.ServeHTTP(rec, r)
		fmt.Fprint(w, answer(r.URL.Path, rec.Body.String()))
	}))
	defer srv.Close()
	old := APIBase
	APIBase = srv.URL
	defer func() { APIBase = old }()
	edges, nodes := filepath.Join(dir, "e.csv"), filepath.Join(dir, "n.csv")
	a, err := crawl.Parse("t", append([]string{"--rate-sleep", "0", "--out", edges, "--nodes-out", nodes}, args...), Options)
	if err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	err = Run(context.Background(), ConfigFrom(a), crawl.Log{Out: &log, Err: &log})
	os.WriteFile(filepath.Join(dir, "log.txt"), log.Bytes(), 0o644)
	if err != nil {
		return nil, nil, err
	}
	roles := map[string]string{}
	for _, n := range readCSV(t, nodes) {
		roles[n["address"]] = n["role"]
	}
	return roles, readCSV(t, edges), nil
}

// One unreadable answer fails that address only: the rest is saved, and
// continuing finds what was missing.
func TestUnreadableAnswer(t *testing.T) {
	xs, S, A, B, H := testChain()
	for _, bad := range []string{"<html>busy</html>", `{"Error":"busy"}`} {
		badFor := func(addr string) func(string, string) string {
			return func(path, body string) string {
				if strings.Contains(path, addr) {
					return bad
				}
				return body
			}
		}
		dir := t.TempDir()
		roles, _, err := runCrawl(t, dir, xs, badFor(A), "--seed", S)
		if err != nil || roles[A] != "FETCH_FAILED" || roles[H] != "HUB_TERMINAL" {
			t.Errorf("%s: %v %v", bad, roles, err)
		}
		roles, _, err = runCrawl(t, t.TempDir(), xs, badFor("nobody"), "--resume-from-nodes", filepath.Join(dir, "n.csv"), "--resume-from-edges", filepath.Join(dir, "e.csv"))
		if err != nil || roles[A] != "PATH" || roles[B] != "PATH" {
			t.Errorf("%s: continuing did not find B: %v %v", bad, roles, err)
		}
		if _, _, err := runCrawl(t, t.TempDir(), xs, badFor(S), "--seed", S); err == nil {
			t.Errorf("%s: an unreadable seed must be an error", bad)
		}
	}
}

// A TRX transfer that failed moved no money, so it does not date the seed.
func TestFailedTransferDatesNoSeed(t *testing.T) {
	xs, S, _, _, _ := testChain()
	early := xs[0].ts - 86400
	xs = append(xs, xfer{from: addr(2), to: S, ts: early, trx: 5_000000})
	failed := func(_, body string) string {
		return strings.ReplaceAll(body, "SUCCESS", "OUT_OF_ENERGY")
	}
	_, rows, err := runCrawl(t, t.TempDir(), xs, failed, "--seed", S)
	if err != nil || rows[0]["node_received_at"] != fmt.Sprint(xs[0].ts) {
		t.Errorf("seed dated %s, want %d (%v)", rows[0]["node_received_at"], xs[0].ts, err)
	}
}

func asSent(_, body string) string { return body }

// A seed with more transfers than are read is marked as cut short, whether its
// dates or its own window ran into the page limit.
func TestBusySeedIsMarked(t *testing.T) {
	day := int64(86400)
	for name, days := range map[string][]int64{"its window": {0, 1, 2}, "its dates only": {0, 1, 400}, "": {0, 1}} {
		S, xs := addr(1), []xfer{}
		for _, d := range days {
			xs = append(xs, xfer{from: addr(2), to: S, ts: 1700000000 + d*day, usdt: 1_000000})
		}
		dir := t.TempDir()
		if _, _, err := runCrawl(t, dir, xs, asSent, "--seed", S, "--max-pages", "1"); err != nil {
			t.Fatal(err)
		}
		n := readCSV(t, filepath.Join(dir, "n.csv"))[0]
		if want := map[bool]string{true: "history_over_page_limit"}[name != ""]; n["hub_reason"] != want || n["role"] != "SEED" {
			t.Errorf("over the page limit in %q: %v", name, n)
		}
	}
}

// A start date after the seed's last transfer is ignored, as the log says.
func TestStartDateAfterLastTransfer(t *testing.T) {
	xs, S, A, _, _ := testChain()
	dir := t.TempDir()
	roles, _, err := runCrawl(t, dir, xs, asSent, "--seed", S, "--start-date", "2030-01-01")
	log, _ := os.ReadFile(filepath.Join(dir, "log.txt"))
	if err != nil || roles[A] != "PATH" || !strings.Contains(string(log), "the date is ignored") {
		t.Errorf("%v %v\n%s", roles, err, log)
	}
}

// The summary counts what was read, not what failed or was left at the limit,
// and says when the limit stopped the crawl.
func TestSummaryCounts(t *testing.T) {
	xs, S, A, _, _ := testChain()
	failA := func(path, body string) string {
		if strings.Contains(path, A) {
			return "busy"
		}
		return body
	}
	for _, c := range []struct {
		limit, want string
		answer      func(string, string) string
	}{
		{"1", "expanded: 1   hub/terminal (not expanded): 0   found but not expanded: 2   could not be read: 0\n  [!] stopped at --max-addresses 1: 2 ", asSent},
		{"100", "expanded: 3   hub/terminal (not expanded): 1   found but not expanded: 0   could not be read: 0\nNode", asSent},
		{"100", "expanded: 1   hub/terminal (not expanded): 1   found but not expanded: 0   could not be read: 1\nNode", failA},
	} {
		dir := t.TempDir()
		_, _, err := runCrawl(t, dir, xs, c.answer, "--seed", S, "--max-addresses", c.limit)
		if log, _ := os.ReadFile(filepath.Join(dir, "log.txt")); err != nil || !strings.Contains(string(log), c.want) {
			t.Errorf("limit %s: %v, want %q\n%s", c.limit, err, c.want, log)
		}
	}
}
