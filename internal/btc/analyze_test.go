package btc

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/CesarHPMP/graph-viewer/internal/crawl"
	"github.com/CesarHPMP/graph-viewer/internal/labels"
	"github.com/CesarHPMP/graph-viewer/internal/pycsv"
)

func tx(id string, ins, outs []typedOut) Tx {
	vin := []any{}
	for _, i := range ins {
		vin = append(vin, map[string]any{"prevout": map[string]any{"scriptpubkey_address": i.addr, "scriptpubkey_type": i.typ, "value": float64(i.sat)}})
	}
	vout := []any{}
	for _, o := range outs {
		vout = append(vout, map[string]any{"scriptpubkey_address": o.addr, "scriptpubkey_type": o.typ, "value": float64(o.sat)})
	}
	return Tx{"txid": id, "vin": vin, "vout": vout}
}

func TestAnalyze(t *testing.T) {
	w := "v0_p2wpkh"
	k := &crawler{c: &client{seen: map[string]Tx{}}, log: crawl.Log{}}
	// t1: A and B spent together -> one cluster; pays 0.5 BTC round to P,
	// change to C (same type as inputs, not round).
	k.c.seen["t1"] = tx("t1", []typedOut{{"A", w, 60_000_000}, {"B", w, 10_000_000}}, []typedOut{{"P", "p2pkh", 50_000_000}, {"C", w, 19_990_000}})
	// t2: C and D spent together -> their own cluster. C being t1's likely
	// change does not merge it into A/B: only common inputs cluster.
	k.c.seen["t2"] = tx("t2", []typedOut{{"C", w, 19_990_000}, {"D", w, 5}}, []typedOut{{"Q", w, 1}})
	// t3: a CoinJoin: 5 inputs from different people, 5 equal outputs.
	var ins, outs []typedOut
	for _, x := range []string{"E", "F", "G", "H", "I"} {
		ins = append(ins, typedOut{x, w, 10_100_000})
		outs = append(outs, typedOut{x + "2", w, 10_000_000})
	}
	k.c.seen["t3"] = tx("t3", ins, outs)
	// t4: heuristics disagree (round output has the inputs' type) -> no guess.
	k.c.seen["t4"] = tx("t4", []typedOut{{"J", w, 3_000_000}}, []typedOut{{"K", w, 1_000_000}, {"L", "p2pkh", 1_990_000}})

	// t5..t7: t7 joins the groups of t5 and t6, so it must be recorded too.
	k.c.seen["t5"] = tx("t5", []typedOut{{"X", w, 5}, {"Y", w, 5}}, []typedOut{{"Q", w, 1}})
	k.c.seen["t6"] = tx("t6", []typedOut{{"Z", w, 5}, {"W", w, 5}}, []typedOut{{"Q", w, 1}})
	k.c.seen["t7"] = tx("t7", []typedOut{{"Y", w, 5}, {"Z", w, 5}}, []typedOut{{"Q", w, 1}})
	// p1..p4: a peel chain of four payments; s1..s2 a run too short to be one.
	for i, from := range []string{"P1", "P2", "P3", "P4"} {
		k.c.seen[fmt.Sprintf("p%d", i+1)] = tx(fmt.Sprintf("p%d", i+1), []typedOut{{from, w, 1000}}, []typedOut{{fmt.Sprintf("P%d", i+2), w, 900}, {"shop", w, 90}})
	}
	// m1..m3: three payments that end at P5, so the P chain joins them; d1:
	// one payment into P4, too short to join.
	k.c.seen["d1"] = tx("d1", []typedOut{{"D1", w, 1000}}, []typedOut{{"P4", w, 900}, {"shop", w, 90}})
	for i, from := range []string{"M1", "M2", "M3"} {
		to := fmt.Sprintf("M%d", i+2)
		if from == "M3" {
			to = "P5"
		}
		k.c.seen[fmt.Sprintf("m%d", i+1)] = tx(fmt.Sprintf("m%d", i+1), []typedOut{{from, w, 1000}}, []typedOut{{to, w, 900}, {"shop", w, 90}})
	}
	for i, from := range []string{"S1", "S2"} {
		k.c.seen[fmt.Sprintf("s%d", i+1)] = tx(fmt.Sprintf("s%d", i+1), []typedOut{{from, w, 1000}}, []typedOut{{fmt.Sprintf("S%d", i+2), w, 900}, {"shop", w, 90}})
	}

	// x1 spends two outputs of the CoinJoin t3 together: a post-mix merge.
	k.c.seen["x1"] = Tx{"txid": "x1", "vin": []any{map[string]any{"txid": "t3"}, map[string]any{"txid": "t3"}}, "vout": []any{}}

	a := k.analyze()
	if !a.postmix["x1"] || a.postmix["t3"] || a.postmix["t1"] {
		t.Fatalf("postmix: %v", a.postmix)
	}
	if !a.coinjoin["t3"] || a.coinjoin["t1"] {
		t.Fatalf("coinjoin: %v", a.coinjoin)
	}
	if a.clusterOf("B") != "A" || a.size["A"] != 2 || a.clusterOf("D") != "C" || a.clusterOf("P") != "" {
		t.Fatalf("clusters: B=%q A size %d D=%q P=%q", a.clusterOf("B"), a.size["A"], a.clusterOf("D"), a.clusterOf("P"))
	}
	if a.clusterOf("E") != "" {
		t.Fatal("CoinJoin inputs were clustered")
	}
	if why := a.change["t1"]["C"]; why != "same_script_type_as_inputs+other_output_is_round" {
		t.Fatalf("t1 change: %q", why)
	}
	if len(a.change["t4"]) != 0 {
		t.Fatalf("t4 should have no guess: %v", a.change["t4"])
	}
	if a.joinedBy["B"] != "t1" || a.joinedBy["A"] != "t1" || a.joinedBy["D"] != "t2" || a.joinedBy["J"] != "" {
		t.Fatalf("joinedBy: %v", a.joinedBy)
	}
	var merges []string
	for _, m := range a.members["W"] {
		if a.mergedBy[m] != "" {
			merges = append(merges, a.mergedBy[m])
		}
	}
	if sort.Strings(merges); strings.Join(merges, " ") != "t5 t6 t7" {
		t.Fatalf("merges of cluster W: %v", merges)
	}
	// M1..M3 come first (sorted) and take P5; P1..P4 make four payments, so they join once each.
	if a.groupOf("P1") != "peel:M1" || a.groupOf("P5") != "peel:M1" || a.size["peel:M1"] != 8 || a.joinedBy["P2"] != "p2" || a.groupOf("D1") != "" || a.groupOf("S2") != "" || a.groupOf("A") != "A" {
		t.Fatalf("peel: P1=%q P5=%q size %d P2 by %q D1=%q S2=%q", a.groupOf("P1"), a.groupOf("P5"), a.size["peel:M1"], a.joinedBy["P2"], a.groupOf("D1"), a.groupOf("S2"))
	}
	a.entity = map[string]labels.Entity{"A": {Name: "Binance"}, "B": {Name: "Kraken"}, "C": {Name: "Kraken"}, "D": {Name: " kraken"}}
	a.propagate()
	if a.conflict["A"] != "binance, kraken" || a.conflict["C"] != "" {
		t.Fatalf("conflict: %v", a.conflict)
	}
	if _, ok := a.entityOf["C"]; !ok { // "Kraken" and " kraken" agree
		t.Fatal("no owner inferred for cluster C")
	}
	if _, ok := a.entityOf["A"]; ok {
		t.Fatal("an owner was inferred for a cluster with conflicting labels")
	}
	r := pycsv.NewRow()
	r.Set("tx_hash", "t1")
	r.Set("from", "A")
	r.Set("to", "C")
	a.annotate([]*pycsv.Row{r})
	if r.Get("likely_change") != true || r.String("from_cluster") != "A" {
		t.Fatalf("annotate: %v", r.Vals)
	}
}

func TestOpReturn(t *testing.T) {
	memo := "=:ETH.ETH:0xab:0"
	out := func(asm string) any { return map[string]any{"scriptpubkey_type": "op_return", "scriptpubkey_asm": asm} }
	tx := Tx{"vout": []any{map[string]any{"scriptpubkey_address": "bc1x", "value": 5.0},
		out("OP_RETURN OP_PUSHBYTES_16 " + hex.EncodeToString([]byte(memo))), out("OP_RETURN OP_PUSHBYTES_2 00ff"),
		out("OP_RETURN OP_PUSHBYTES_6 " + hex.EncodeToString([]byte("ação")))}}
	if got := tx.OpReturn(); got != memo+" | 0x00ff | ação" {
		t.Errorf("got %q", got)
	}
	if (Tx{}).OpReturn() != "" {
		t.Error("a transaction without OP_RETURN gave data")
	}
}

// Real mainnet transactions (December 2026), addresses renamed.
func TestCoinJoinRealTransactions(t *testing.T) {
	data, err := os.ReadFile("testdata/coinjoin.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Tx, Why  string
		CoinJoin bool
		Ins      [][2]any
		Outs     []int64
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		var ins, outs []typedOut
		for _, i := range c.Ins {
			ins = append(ins, typedOut{i[0].(string), "", int64(i[1].(float64))})
		}
		for _, v := range c.Outs {
			outs = append(outs, typedOut{"o", "", v})
		}
		if got := isCoinJoin(ins, outs); got != c.CoinJoin {
			t.Errorf("%s (%s): coinjoin %v", c.Tx[:12], c.Why, got)
		}
	}
}
