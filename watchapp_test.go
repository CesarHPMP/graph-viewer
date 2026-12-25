package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CesarHPMP/graph-viewer/internal/offline"
	"github.com/CesarHPMP/graph-viewer/internal/watch"
)

// Each case's watch check logs, to that case only, a run that holds only that
// case's addresses (segredo); an address two cases watch is checked for both,
// and each case's entry records the alerts it sent.
func TestWatchCheckPerCase(t *testing.T) {
	tempHome(t)
	offline.Install()
	offline.Set(true) // only the local test server below can answer
	watch.Pace = "0"
	t.Cleanup(func() { offline.Set(false); watch.Pace = "" })
	txs, alerts := 1, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			alerts++
			return
		}
		fmt.Fprintf(w, `{"chain_stats":{"funded_txo_sum":100000000,"spent_txo_sum":0,"tx_count":%d}}`, txs)
	}))
	defer srv.Close()
	a := &App{}
	defer a.closeCaseLogs()
	own, shared := "1A1zP1eP5QGefi2DMPTfTL5SLmv7DivfNa", "bc1qar0srrr7xfkvy5l643lydnw9re59gtzzwf5mdq"
	for _, w := range [][2]string{{"c1", own}, {"c1", shared}, {"c2", shared}} {
		if _, err := a.WatchAdd(w[0], w[1], ""); err != nil {
			t.Fatal(err)
		}
	}
	a.WatchNotify(watch.Notify{Ntfy: srv.URL + "/topic"})
	for range 2 { // a baseline, then one new transaction everywhere
		if _, err := a.WatchCheck("", "", srv.URL); err != nil {
			t.Fatal(err)
		}
		txs++
	}
	for c, want := range map[string]int{"c1": 2, "c2": 1} {
		es, _ := a.CaseSteps(c, []string{"watch checked"})
		if len(es) != 2 {
			t.Fatalf("case %s has %d watch checks", c, len(es))
		}
		csv, _ := os.ReadFile(filepath.Join(es[1].Data["run_folder"].(string), "addresses.csv"))
		moved, _ := es[1].Data["moved"].([]any)
		sent, _ := es[1].Data["alerts"].([]any)
		if strings.Count(string(csv), "WATCHED") != want || !strings.Contains(string(csv), shared) || len(moved) != want || len(sent) == 0 {
			t.Errorf("case %s: run holds %q, moved %v, alerts %v", c, csv, moved, sent)
		}
	}
	if alerts != 2 {
		t.Errorf("%d alerts sent, want one per case", alerts)
	}
}

// What changes in the list while a check runs stays changed: an address added
// is kept, one removed stays out, and the check's own result is saved.
func TestWatchListChangesDuringCheck(t *testing.T) {
	tempHome(t)
	offline.Install()
	offline.Set(true) // only the local test server below can answer
	watch.Pace = "0"
	t.Cleanup(func() { offline.Set(false); watch.Pace = "" })
	a := &App{}
	defer a.closeCaseLogs()
	kept, removed, added := "1A1zP1eP5QGefi2DMPTfTL5SLmv7DivfNa", "34xp4vRoCGJym3xR7yCVPFHoCNxv4Twseo", "bc1qar0srrr7xfkvy5l643lydnw9re59gtzzwf5mdq"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.WatchAdd("c", added, "")
		a.WatchRemove("c", removed)
		fmt.Fprint(w, `{"chain_stats":{"funded_txo_sum":100000000,"spent_txo_sum":0,"tx_count":1}}`)
	}))
	defer srv.Close()
	a.WatchAdd("c", kept, "")
	a.WatchAdd("c", removed, "")
	if _, err := a.WatchCheck("", "", srv.URL); err != nil {
		t.Fatal(err)
	}
	s, err := a.WatchList()
	if err != nil || len(s.Entries) != 2 || s.Entries[0].Address != kept || s.Entries[0].Last == nil || s.Entries[1].Address != added {
		t.Errorf("after the check: %+v (%v)", s.Entries, err)
	}
}
