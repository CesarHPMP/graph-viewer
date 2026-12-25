package report

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/CesarHPMP/graph-viewer/internal/audit"
	"github.com/CesarHPMP/graph-viewer/internal/crawl"
	"github.com/CesarHPMP/graph-viewer/internal/eth"
)

// Every chain's name for a cut-short history is an open lead.
func TestOpenLeadsTruncated(t *testing.T) {
	nodes := table{role: "nodes", col: map[string]int{"address": 0, "role": 1, "hub_reason": 2}, rows: [][]string{
		{"btc", "HUB_TERMINAL", "history_truncated"},
		{"eth", "HUB_TERMINAL", "history_possibly_truncated"},
		{"tron", "HUB_TERMINAL", "history_over_page_limit"},
		{"hub", "HUB_TERMINAL", "high_fanout"},
	}}
	got := map[string]bool{}
	for _, l := range openLeads([]table{nodes}, "forward", nil) {
		got[l[0]] = true
	}
	if !got["btc"] || !got["eth"] || !got["tron"] || got["hub"] {
		t.Fatalf("leads: %v", got)
	}
}

// Who was only "paid" by a failed transaction is no lead: nothing arrived.
func TestOpenLeadsFailed(t *testing.T) {
	edges := table{role: "edges", col: map[string]int{"from": 0, "to": 1, "node_address": 2, "in_window": 3, "is_error": 4, "transfer_type": 5, "status": 6}, rows: [][]string{
		{"seed", "reverted", "seed", "True", "1", "", ""},
		{"seed", "failed", "seed", "True", "", "trx", "OUT_OF_ENERGY"},
		{"seed", "paid", "seed", "True", "0", "trx", "SUCCESS"},
		{"seed", "token", "seed", "True", "", "token", "Transfer"},
	}}
	var got []string
	for _, l := range openLeads([]table{edges}, "forward", nil) {
		got = append(got, l[0])
	}
	if !slices.Equal(got, []string{"paid", "token"}) {
		t.Errorf("leads: %v", got)
	}
}

// What a stopped crawl had not reached is no matter of depth or address limit.
func TestOpenLeadsStopped(t *testing.T) {
	nodes := table{role: "nodes", path: filepath.Join(t.TempDir(), "nodes.csv"), col: map[string]int{"address": 0, "role": 1}, rows: [][]string{{"seed", "PATH"}, {"last", "PATH"}, {"waiting", "PATH"}}}
	edges := table{role: "edges", col: map[string]int{"from": 0, "to": 1, "node_address": 2, "in_window": 3}, rows: [][]string{
		{"seed", "last", "seed", "True"}, {"seed", "deep", "seed", "True"}, {"last", "next", "last", "True"},
	}}
	if err := crawl.WriteUnfinished(nodes.path, "last"); err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"last", "coleta interrompida neste endereço"}, {"waiting", "encontrado e não expandido: coleta interrompida"},
		{"deep", "além da profundidade máxima"}, {"next", "encontrado quando a coleta foi interrompida"}}
	if got := openLeads([]table{nodes, edges}, "forward", nil); !reflect.DeepEqual(got, want) {
		t.Errorf("leads: %v", got)
	}
}

// An address that was read and has nothing to follow is no lead. A Bitcoin
// crawl that didn't save which ones were read doesn't blame a limit.
func TestOpenLeadsRead(t *testing.T) {
	nodes := table{role: "nodes", col: map[string]int{"address": 0, "role": 1, "change_candidate": 2, "expanded": 3}, rows: [][]string{{"unspent", "PATH", "False", "True"}, {"waiting", "PATH", "False", "False"}}}
	if got := openLeads([]table{nodes}, "forward", nil); !reflect.DeepEqual(got, [][]string{{"waiting", "encontrado e não expandido: limite de endereços"}}) {
		t.Errorf("leads: %v", got)
	}
	delete(nodes.col, "expanded")
	for _, l := range openLeads([]table{nodes}, "forward", nil) {
		if strings.Contains(l[1], "limite") {
			t.Errorf("older crawl: %v", l)
		}
	}
}

// An address the examiner told the crawler never to expand was not left out by
// a limit, whether the crawl listed it or only saw it in a link.
func TestOpenLeadsExcluded(t *testing.T) {
	nodes := table{role: "nodes", col: map[string]int{"address": 0, "role": 1}, rows: [][]string{{"seed", "SEED"}, {"0xaa", "PATH"}}}
	edges := table{role: "edges", col: map[string]int{"from": 0, "to": 1, "node_address": 2, "in_window": 3}, rows: [][]string{
		{"seed", "0xaa", "seed", "True"}, {"seed", "bc1b", "seed", "True"}, {"seed", "deep", "seed", "True"},
	}}
	excluded := argList([]any{"--seed", "seed", "--exclude", "0xAA", "bc1b", "--depth", "3"}, "--exclude")
	const why = "excluído da expansão pelo examinador"
	want := [][]string{{"0xaa", why}, {"bc1b", why}, {"deep", "além da profundidade máxima"}}
	if got := openLeads([]table{nodes, edges}, "forward", excluded); !reflect.DeepEqual(got, want) {
		t.Errorf("leads: %v", got)
	}
}

// The parameters of a crawl list the tokens it was asked for: the report says
// which of them it could not follow, in a case's report and in the crawl's own.
func TestUnfollowedTokens(t *testing.T) {
	const note = "Não seguido: USDT, porque o emissor não publica contrato na rede "
	for network, want := range map[string]bool{"base": true, "linea": true, "polygon": false} {
		args := []string{"--network", network, "--tokens", "USDT", "USDC", "--internal"}
		for kind, steps := range map[string][]map[string]any{
			"start":         {{"chain": "eth", "args": args}},
			"crawl started": {{"session": "viewer"}, {"chain": "eth", "run_folder": "/runs/1", "args": args}},
		} {
			dir := t.TempDir()
			l, _ := audit.Create(dir, nil, false)
			l.Add("start", steps[0])
			if len(steps) > 1 {
				l.Add(kind, steps[1])
			}
			l.Close(nil)
			page, _, err := Build(context.Background(), dir, Case{}, false, "test")
			if err != nil || strings.Contains(page, note+network) != want || strings.Contains(page, "%!") {
				t.Errorf("%s, %s: want the note %v (%v)", network, kind, want, err)
			}
		}
	}
}

// The coins whose old amounts get a warning are every network's, and the same
// in the page and in the report.
func TestCoinsWithOldAmounts(t *testing.T) {
	for _, n := range eth.Networks {
		if !coinAmount.MatchString("1 " + n.Native) {
			t.Errorf("no warning for %s", n.Native)
		}
	}
	page, err := os.ReadFile("../../frontend/dist/app.js")
	if err != nil || !strings.Contains(string(page), strings.TrimPrefix(coinAmount.String(), "(?i)")) {
		t.Errorf("app.js has another list of coins (%v)", err)
	}
}
