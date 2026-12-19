package btc

import (
	"fmt"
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
	// m1..m3: a chain of three payments that pays into P3, already on P1's chain.
	for i, from := range []string{"M1", "M2", "M3"} {
		to := fmt.Sprintf("M%d", i+2)
		if from == "M3" {
			to = "P3"
		}
		k.c.seen[fmt.Sprintf("m%d", i+1)] = tx(fmt.Sprintf("m%d", i+1), []typedOut{{from, w, 1000}}, []typedOut{{to, w, 900}, {"shop", w, 90}})
	}
	for i, from := range []string{"S1", "S2"} {
		k.c.seen[fmt.Sprintf("s%d", i+1)] = tx(fmt.Sprintf("s%d", i+1), []typedOut{{from, w, 1000}}, []typedOut{{fmt.Sprintf("S%d", i+2), w, 900}, {"shop", w, 90}})
	}

	a := k.analyze()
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
	// M1..M3 run into P3 first (sorted), taking P3..P5; P1, P2 then join them once each.
	if a.groupOf("P1") != "peel:M1" || a.groupOf("P3") != "peel:M1" || a.size["peel:M1"] != 8 || a.joinedBy["P5"] != "p4" || a.groupOf("S2") != "" || a.groupOf("A") != "A" {
		t.Fatalf("peel: P1=%q P3=%q size %d P5 by %q S2=%q", a.groupOf("P1"), a.groupOf("P3"), a.size["peel:M1"], a.joinedBy["P5"], a.groupOf("S2"))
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
