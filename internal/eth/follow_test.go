package eth

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/CesarHPMP/graph-viewer/internal/crawl"
	"github.com/CesarHPMP/graph-viewer/internal/pycsv"
)

func addrOf(c string) string { return "0x" + strings.Repeat(c, 40) }

// chain is F -> 1 -> a -> b -> c, a payment a day; reverted names the ones that
// failed. answers replaces what an address gets, by address or action|address.
func chain(t *testing.T, reverted string, answers map[string]string) {
	pays := [][2]string{{addrOf("f"), addrOf("1")}, {addrOf("1"), addrOf("a")}, {addrOf("a"), addrOf("b")}, {addrOf("b"), addrOf("c")}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		a, res := q.Get("address"), []any{}
		for _, key := range []string{a, q.Get("action") + "|" + a} {
			if answers[key] != "" {
				fmt.Fprint(w, answers[key])
				return
			}
		}
		if q.Get("action") == "eth_getCode" {
			fmt.Fprint(w, `{"result":"0x"}`)
			return
		}
		for day, p := range pays {
			if p[0] == a || p[1] == a {
				isError := map[bool]string{true: "1", false: "0"}[strings.Contains(reverted, strconv.Itoa(day))]
				res = append(res, map[string]any{"hash": "0x" + strconv.Itoa(day), "blockNumber": "1", "timeStamp": strconv.Itoa(1700000000 + day*crawl.DaySeconds), "from": p[0], "to": p[1], "value": "1000000000000000000", "isError": isError})
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"status": "1", "message": "OK", "result": res})
	}))
	old := APIBase
	APIBase = srv.URL
	t.Cleanup(func() { APIBase = old; srv.Close() })
}

// runCrawl returns each address's role, the rows by transaction and the error.
func runCrawl(t *testing.T, dir string, args ...string) (map[string]string, map[string]*pycsv.Row, error) {
	edges, nodes := filepath.Join(dir, "e.csv"), filepath.Join(dir, "n.csv")
	a, err := crawl.Parse("t", append([]string{"--api-key", "k", "--rate-sleep", "0", "--depth", "4", "--out", edges, "--nodes-out", nodes}, args...), Options)
	if err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	err = Run(context.Background(), ConfigFrom(a), crawl.Log{Out: &log, Err: &log})
	t.Log(log.String())
	_, nrows, _ := pycsv.ReadFile(nodes)
	_, erows, _ := pycsv.ReadFile(edges)
	roles, rows := map[string]string{}, map[string]*pycsv.Row{}
	for _, r := range nrows {
		roles[r.String("address")] = r.String("role")
	}
	for _, r := range erows {
		rows[r.String("tx_hash")] = r
	}
	return roles, rows, err
}

func resumeArgs(dir string) []string {
	return []string{"--resume-from-nodes", filepath.Join(dir, "n.csv"), "--resume-from-edges", filepath.Join(dir, "e.csv"), "--resume-unexpanded"}
}

// A reverted payment moved no money: it is not followed either way and does
// not date the seed, but its row stays in the CSV as evidence.
func TestRevertedPayment(t *testing.T) {
	chain(t, "1", nil)
	roles, rows, err := runCrawl(t, t.TempDir(), "--seed", addrOf("1"))
	if err != nil || roles[addrOf("a")] != "" || rows["0x1"] == nil || rows["0x1"].String("is_error") != "1" {
		t.Errorf("forward: %v %v", roles, err)
	}
	if roles, _, err = runCrawl(t, t.TempDir(), "--seed", addrOf("a"), "--direction", "backward"); err != nil || roles[addrOf("1")] != "" {
		t.Errorf("backward: %v %v", roles, err)
	}
	chain(t, "0", nil)
	if _, rows, _ = runCrawl(t, t.TempDir(), "--seed", addrOf("1")); rows["0x1"] == nil || rows["0x1"].String("node_received_at") == "1700000000" {
		t.Error("the seed is dated by a payment that reverted")
	}
}

// An error in place of the contract code is never read as "a wallet" or as
// "a contract": the address failed, and continuing checks it again.
func TestFailedContractCheck(t *testing.T) {
	for _, answer := range []string{`{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"header not found"}}`, `{"status":"0","message":"NOTOK","result":"Error! Something went wrong"}`} {
		chain(t, "", map[string]string{"eth_getCode|" + addrOf("b"): answer})
		dir := t.TempDir()
		roles, _, err := runCrawl(t, dir, "--seed", addrOf("1"))
		if err != nil || roles[addrOf("b")] != "FETCH_FAILED" || roles[addrOf("c")] != "" {
			t.Errorf("%s: %v %v", answer, roles, err)
		}
		for code, want := range map[string][2]string{"0x60": {"HUB_TERMINAL", ""}, "0x": {"PATH", "PATH"}} {
			chain(t, "", map[string]string{"eth_getCode|" + addrOf("b"): `{"result":"` + code + `"}`})
			roles, _, err := runCrawl(t, t.TempDir(), resumeArgs(dir)...)
			if got := [2]string{roles[addrOf("b")], roles[addrOf("c")]}; err != nil || got != want {
				t.Errorf("continued with code %s: b and c are %v, want %v (%v)", code, got, want, err)
			}
		}
	}
}

// An unreadable answer fails that address only. A refusal no retry can fix
// ends the crawl with an error. Either way what was found is saved, and
// continuing finds the rest.
func TestBadAnswerKeepsTheCrawl(t *testing.T) {
	for answer, ends := range map[string]bool{"<html>busy</html>": false, `{"status":"0","message":"NOTOK","result":"Free API limit reached"}`: true} {
		dir := t.TempDir()
		chain(t, "", map[string]string{addrOf("b"): answer})
		roles, _, err := runCrawl(t, dir, "--seed", addrOf("1"), "--identify-contracts")
		if (err != nil) != ends || roles[addrOf("a")] != "PATH" {
			t.Errorf("%s: %v %v", answer, roles, err)
		}
		chain(t, "", nil)
		if roles, _, err := runCrawl(t, t.TempDir(), resumeArgs(dir)...); err != nil || roles[addrOf("c")] == "" {
			t.Errorf("%s: continuing did not find c: %v %v", answer, roles, err)
		}
		chain(t, "", map[string]string{addrOf("1"): answer})
		if _, _, err := runCrawl(t, t.TempDir(), "--seed", addrOf("1")); err == nil {
			t.Errorf("%s: an unreadable seed must be an error", answer)
		}
	}
}

// A contract whose name could not be asked is not "not verified": it gets no
// name and the log says why.
func TestFailedContractName(t *testing.T) {
	const unverified = `{"status":"1","message":"OK","result":[{"ContractName":"","SourceCode":""}]}`
	for answer, want := range map[string]string{unverified: "(not verified)", `{"status":"0","message":"NOTOK","result":"Error! Something went wrong"}`: "", "<html>busy</html>": ""} {
		chain(t, "", map[string]string{"eth_getCode|" + addrOf("b"): `{"result":"0x60"}`, "getsourcecode|" + addrOf("b"): answer})
		dir := t.TempDir()
		if _, _, err := runCrawl(t, dir, "--seed", addrOf("1"), "--identify-contracts"); err != nil {
			t.Fatal(err)
		}
		_, nodes, _ := pycsv.ReadFile(filepath.Join(dir, "n.csv"))
		for _, n := range nodes {
			if n.String("address") == addrOf("b") && n.String("contract_name") != want {
				t.Errorf("%s: named %q, want %q", answer, n.String("contract_name"), want)
			}
		}
	}
}

// A crawl ended by a refused request does not ask for contract names: every
// refusal would read as "not verified".
func TestRefusedCrawlNamesNoContract(t *testing.T) {
	chain(t, "", map[string]string{"eth_getCode|" + addrOf("1"): `{"result":"0x60"}`, addrOf("b"): `{"status":"0","message":"NOTOK","result":"Free API limit reached"}`})
	dir := t.TempDir()
	if _, _, err := runCrawl(t, dir, "--seed", addrOf("a"), "--direction", "both", "--identify-contracts"); err == nil {
		t.Error("the refusal must be an error")
	}
	_, nodes, _ := pycsv.ReadFile(filepath.Join(dir, "n.csv"))
	for _, n := range nodes {
		if n.String("contract_name") != "" {
			t.Errorf("%s is named %s", n.String("address"), n.String("contract_name"))
		}
	}
	if len(nodes) != 2 {
		t.Errorf("want the seed and the contract, got %d nodes", len(nodes))
	}
}

// An address exists on every network, so continuing on another one would mix
// the two in one file without failing. It is refused.
func TestContinueOnAnotherNetwork(t *testing.T) {
	chain(t, "", nil)
	for _, c := range []struct{ first, then []string }{
		{[]string{"--network", "polygon"}, nil},
		{nil, []string{"--network", "polygon"}},
	} {
		dir, more := t.TempDir(), t.TempDir()
		if _, _, err := runCrawl(t, dir, append(c.first, "--seed", addrOf("1"), "--max-addresses", "1")...); err != nil {
			t.Fatal(err)
		}
		if _, rows, err := runCrawl(t, more, append(resumeArgs(dir), c.then...)...); err == nil || !strings.Contains(err.Error(), "polygon") || len(rows) > 0 {
			t.Errorf("%v continued with %v: %d rows, %v", c.first, c.then, len(rows), err)
		}
		if roles, _, err := runCrawl(t, more, append(resumeArgs(dir), c.first...)...); err != nil || roles[addrOf("c")] == "" {
			t.Errorf("%v continued on its own network: %v %v", c.first, roles, err)
		}
	}
}

// Continuing a crawl that left nothing to expand writes nothing.
func TestNothingLeftToContinue(t *testing.T) {
	chain(t, "", nil)
	dir := t.TempDir()
	if _, _, err := runCrawl(t, dir, "--seed", addrOf("1"), "--depth", "1"); err != nil {
		t.Fatal(err)
	}
	if roles, _, err := runCrawl(t, t.TempDir(), resumeArgs(dir)...); err != nil || len(roles) > 0 {
		t.Errorf("%v %v", roles, err)
	}
}
