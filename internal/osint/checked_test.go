package osint

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/CesarHPMP/graph-viewer/internal/crawl"
	"github.com/CesarHPMP/graph-viewer/internal/labels"
	"github.com/CesarHPMP/graph-viewer/internal/pycsv"
)

// Sources that fail, refuse or run out of lookups: no address may read as
// clean, and a source that failed once is not asked again.
func TestFailedSourcesAreUnchecked(t *testing.T) {
	calls := map[string]int{}
	serve := func(name string, status func(call int) int, body string) string {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls[name]++
			w.WriteHeader(status(calls[name]))
			w.Write([]byte(body))
		}))
		t.Cleanup(srv.Close)
		return srv.URL
	}
	always := func(code int) func(int) int { return func(int) int { return code } }
	urls := []*string{&OFACURL, &EtherscanPage, &NinjasticAPI, &HNAPI, &labels.APIBase}
	old := make([]string, len(urls))
	for i, u := range urls {
		old[i] = *u
	}
	oldCache, oldScale := OFACCache, crawl.RetryScale
	t.Cleanup(func() {
		for i, u := range urls {
			*u = old[i]
		}
		OFACCache, crawl.RetryScale = oldCache, oldScale
	})
	crawl.RetryScale = 0
	dir := t.TempDir()
	OFACCache = func() string { return filepath.Join(dir, "none", "sdn.xml") }
	OFACURL = serve("ofac", always(404), "")
	EtherscanPage = serve("tags", always(403), "") + "/"
	NinjasticAPI = serve("bitcointalk", always(500), "")
	HNAPI = serve("hackernews", always(200), `{"nbHits":0,"hits":[]}`)
	labels.APIBase = serve("cryptolabel", func(call int) int { // the daily limit, after one answer
		if call > 1 {
			return 429
		}
		return 200
	}, `{"entity":{"name":"Unknown"},"labels":[],"message":"Daily limit reached"}`)

	addrs := []string{"0x" + strings.Repeat("1", 40), "0x" + strings.Repeat("2", 40), "0x" + strings.Repeat("3", 40)}
	nodes := filepath.Join(dir, "n.csv")
	os.WriteFile(nodes, []byte("address\n"+strings.Join(addrs, "\n")+"\n"), 0o644)
	cfg := Config{Nodes: []string{nodes}, Out: filepath.Join(dir, "o.csv"), JSONOut: filepath.Join(dir, "o.json"), TagsDir: filepath.Join(dir, "no-tags"), Skip: map[string]bool{}}
	if err := Run(context.Background(), cfg, crawl.Log{Out: io.Discard, Err: io.Discard}); err != nil {
		t.Fatal(err)
	}
	var res struct {
		Metadata struct{ Sources []string }
		Results  []Finding
	}
	b, _ := os.ReadFile(cfg.JSONOut)
	json.Unmarshal(b, &res)
	if len(res.Results) != 3 || !slices.Equal(res.Metadata.Sources, []string{"cryptolabel", "hackernews"}) {
		t.Fatalf("sources that answered: %v", res.Metadata.Sources)
	}
	for i, f := range res.Results {
		for _, s := range []string{"ofac", "library", "balance", "freeze", "etherscan tags", "bitcointalk"} {
			if slices.Contains(f.Checked, s) || !slices.Contains(f.Unchecked, s) {
				t.Errorf("address %d: %s reads as checked (%v, not %v)", i, s, f.Checked, f.Unchecked)
			}
		}
		if slices.Contains(f.Checked, "cryptolabel") != (i == 0) || !slices.Contains(f.Checked, "hackernews") {
			t.Errorf("address %d: checked %v", i, f.Checked)
		}
	}
	if calls["tags"] != 1 || calls["bitcointalk"] != 8 || calls["cryptolabel"] != 2 {
		t.Errorf("a source that failed was asked again: %v", calls)
	}
	_, rows, _ := pycsv.ReadFile(cfg.Out)
	for _, r := range rows {
		if r.String("ofac_sanctioned") != "" || !strings.Contains(r.String("osint_unchecked"), "ofac") {
			t.Errorf("not checked against OFAC, but the CSV says %q", r.String("ofac_sanctioned"))
		}
	}
}

// A captcha or an error page in place of the address's page is not an address
// without a name tag.
func TestTagPageMustBeTheAddress(t *testing.T) {
	title := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("<title>" + title + "</title>"))
	}))
	old := EtherscanPage
	EtherscanPage = srv.URL + "/"
	defer func() { EtherscanPage = old; srv.Close() }()
	addr := "0x" + strings.Repeat("1", 40)
	for page, want := range map[string]string{
		"Just a moment...": "error", "Attention Required! | Cloudflare": "error", "Etherscan Maintenance": "error",
		"Address " + addr + " | Etherscan": "", "Binance 14 | Address: " + addr + " | Etherscan": "Binance 14",
	} {
		title = page
		f := &Finding{Address: addr}
		r := &runner{ctx: context.Background(), hc: srv.Client(), log: crawl.Log{Out: io.Discard, Err: io.Discard}}
		err := r.ethTag(f)
		got := f.Tag
		if err != nil {
			got = "error"
		}
		if got != want {
			t.Errorf("%s: got %q, want %q", page, got, want)
		}
	}
}

// A lookup may not hold the run for long, however the source fails.
func TestLookupGivesUp(t *testing.T) {
	stop := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-stop }))
	defer srv.Close()
	defer close(stop)
	old := giveUpAfter
	giveUpAfter = 50e6 // 50 ms
	defer func() { giveUpAfter = old }()
	r := &runner{ctx: context.Background(), hc: srv.Client(), log: crawl.Log{Out: io.Discard, Err: io.Discard}}
	if _, _, err := r.get(srv.URL, nil); err == nil || !strings.Contains(err.Error(), "no answer in") {
		t.Errorf("got %v", err)
	}
	if _, _, err := r.get(srv.URL, nil); err != errSkipped {
		t.Errorf("asked again: %v", err)
	}
}

// An unreadable contract code is neither "not a contract" nor a contract.
func TestContractCodeFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"status":"0","message":"NOTOK","result":"Invalid API Key"}`))
	}))
	defer srv.Close()
	old := EtherscanAPI
	EtherscanAPI = srv.URL
	defer func() { EtherscanAPI = old }()
	r := &runner{ctx: context.Background(), hc: srv.Client(), log: crawl.Log{Out: io.Discard, Err: io.Discard}}
	f := &Finding{Balance: &Balance{Unit: "ETH"}}
	if err := r.contractCode(f); err == nil || f.Balance.IsContract {
		t.Errorf("error text read as contract code: %v, %+v", err, f.Balance)
	}
}

// A transaction count that could not be read is not a count of 0.
func TestTxCountFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("action") == "balance" {
			w.Write([]byte(`{"status":"1","result":"1000000000000000000"}`))
			return
		}
		w.Write([]byte(`{"status":"0","message":"NOTOK","result":"Invalid API Key"}`))
	}))
	defer srv.Close()
	old := EtherscanAPI
	EtherscanAPI = srv.URL
	defer func() { EtherscanAPI = old }()
	r := &runner{ctx: context.Background(), hc: srv.Client(), log: crawl.Log{Out: io.Discard, Err: io.Discard}}
	f := &Finding{}
	if err := r.ethBalance(f); err == nil || f.Balance != nil {
		t.Errorf("a failed count read as an answer: %v, %+v", err, f.Balance)
	}
}

// Three rate limits in a row bring a 5-minute pause: the source answers
// after it, and is not given up on before.
func TestRateLimitIsWaitedOut(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls++; calls <= 3 {
			w.WriteHeader(429)
		}
	}))
	defer srv.Close()
	oldScale, oldGiveUp := crawl.RetryScale, giveUpAfter
	defer func() { crawl.RetryScale, giveUpAfter = oldScale, oldGiveUp }()
	crawl.RetryScale = 0.005 // every wait 200 times shorter
	giveUpAfter /= 200
	r := &runner{ctx: context.Background(), hc: srv.Client(), log: crawl.Log{Out: io.Discard, Err: io.Discard}}
	if _, code, err := r.get(srv.URL, nil); code != 200 || err != nil {
		t.Errorf("after the pause: HTTP %d, %v", code, err)
	}
}
