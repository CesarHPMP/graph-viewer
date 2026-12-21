package btc

import (
	"cmp"
	"sort"
	"strings"

	"github.com/CesarHPMP/graph-viewer/internal/labels"
	"github.com/CesarHPMP/graph-viewer/internal/pycsv"
)

// --analyze adds what commercial tracing tools are built on, using only the
// transactions this crawl fetched (no extra API calls):
//
//   - CoinJoin detection: a transaction that mixes several people's coins
//     into equal-sized outputs. Its inputs don't share an owner and its
//     outputs can't be told apart, so it is flagged and left out of
//     clustering.
//   - Clustering by common inputs: addresses spent together in one
//     (non-CoinJoin) transaction may share an owner. A lead only: published
//     precision is as low as 0.36 (arXiv 2607.07414).
//   - Public-key reuse: a P2PKH or P2WPKH input reveals its public key, and
//     the same key gives an EVM and a Tron address. One private key controls
//     all three; a lead, not proof that one person does.
//   - Change heuristics beyond the Python crawler's: in a two-output
//     payment, the output whose script type matches the inputs', or the one
//     that is not a round amount, is probably change.
//
// These are heuristics, as in any tracing tool: they are labelled as such in
// the output and never change which addresses the crawl expanded, so a run
// with --analyze lists the same transactions as one without.

type analysis struct {
	coinjoin map[string]bool              // txid
	postmix  map[string]bool              // txid that spends two or more CoinJoin outputs together
	change   map[string]map[string]string // txid -> output address -> reason
	cluster  map[string]string            // address -> cluster id
	size     map[string]int               // cluster id -> addresses
	members  map[string][]string          // cluster id -> addresses (sorted)
	entity   map[string]labels.Entity     // address -> known owner
	entityOf map[string]labels.Entity     // cluster id -> known owner, if its labelled members agree
	joinedBy map[string]string            // address -> first transaction that spent it with another address
	mergedBy map[string]string            // address -> transaction that merged the group it led into another
	conflict map[string]string            // cluster id -> the different owners its members are labelled with
	peel     map[string]string            // address -> peel chain id ("peel:" + its first address), if in no cluster
	evm      map[string]string            // address -> EVM address of the public key that spent it
}

type typedOut struct {
	addr, typ string
	sat       int64
}

func scriptOuts(t Tx) (ins, outs []typedOut) {
	vin, _ := t["vin"].([]any)
	for _, v := range vin {
		m, _ := v.(map[string]any)
		p, _ := m["prevout"].(map[string]any)
		a, _ := p["scriptpubkey_address"].(string)
		ty, _ := p["scriptpubkey_type"].(string)
		if a != "" {
			ins = append(ins, typedOut{a, ty, num(p["value"])})
		}
	}
	vout, _ := t["vout"].([]any)
	for _, v := range vout {
		m, _ := v.(map[string]any)
		a, _ := m["scriptpubkey_address"].(string)
		ty, _ := m["scriptpubkey_type"].(string)
		if a != "" {
			outs = append(outs, typedOut{a, ty, num(m["value"])})
		}
	}
	return
}

// isCoinJoin recognises two shapes, checked against real transactions in
// testdata/coinjoin.json:
//   - Wasabi 2: 20 and more input addresses, and 5 and more outputs of one
//     value (its denominations go down to 5,000 sats);
//   - Whirlpool and JoinMarket: 3 and more equal outputs of at least 10,000
//     sats, at least as many input addresses, at most one other output per
//     participant, and at least half the participants paying in the mixed
//     amount or more each.
//
// A batch payment or a wallet splitting coins into equal parts has one payer,
// so its equal outputs are funded by one address or a few.
func isCoinJoin(ins, outs []typedOut) bool {
	paid := map[string]int64{}
	for _, i := range ins {
		paid[i.addr] += i.sat
	}
	if len(paid) >= 20 && equalOutputs(outs, 5000).n >= 5 {
		return true
	}
	g := equalOutputs(outs, 10000)
	funders := 0
	for _, s := range paid {
		if s >= g.sat {
			funders++
		}
	}
	return g.n >= 3 && len(paid) >= g.n && funders >= max(2, (g.n+1)/2) && len(outs) <= 2*g.n+1
}

// equalOutputs finds the most repeated output value of at least min sats.
func equalOutputs(outs []typedOut, min int64) (best struct {
	sat int64
	n   int
}) {
	same := map[int64]int{}
	for _, o := range outs {
		if o.sat < min {
			continue
		}
		same[o.sat]++
		if n := same[o.sat]; n > best.n || (n == best.n && o.sat > best.sat) {
			best.sat, best.n = o.sat, n
		}
	}
	return
}

// changeGuess returns the likely change output of a two-output payment and
// why, or "" when the heuristics disagree or don't apply.
func changeGuess(ins, outs []typedOut) (string, string) {
	if len(outs) != 2 || len(ins) == 0 {
		return "", ""
	}
	inAddr := map[string]bool{}
	types := map[string]bool{}
	for _, i := range ins {
		inAddr[i.addr] = true
		types[i.typ] = true
	}
	if inAddr[outs[0].addr] || inAddr[outs[1].addr] {
		return "", "" // already handled as self_change by the crawler
	}
	var votes []struct {
		idx int
		why string
	}
	if len(types) == 1 {
		t := ins[0].typ
		if outs[0].typ == t && outs[1].typ != t {
			votes = append(votes, struct {
				idx int
				why string
			}{0, "same_script_type_as_inputs"})
		} else if outs[1].typ == t && outs[0].typ != t {
			votes = append(votes, struct {
				idx int
				why string
			}{1, "same_script_type_as_inputs"})
		}
	}
	round := func(s int64) bool { return s > 0 && s%100000 == 0 } // a multiple of 0.001 BTC
	if round(outs[0].sat) && !round(outs[1].sat) {
		votes = append(votes, struct {
			idx int
			why string
		}{1, "other_output_is_round"})
	} else if round(outs[1].sat) && !round(outs[0].sat) {
		votes = append(votes, struct {
			idx int
			why string
		}{0, "other_output_is_round"})
	}
	if len(votes) == 0 {
		return "", ""
	}
	for _, v := range votes[1:] {
		if v.idx != votes[0].idx {
			return "", "" // the heuristics disagree: say nothing
		}
	}
	why := votes[0].why
	if len(votes) > 1 {
		why = "same_script_type_as_inputs+other_output_is_round"
	}
	return outs[votes[0].idx].addr, why
}

func (k *crawler) analyze() *analysis {
	a := &analysis{coinjoin: map[string]bool{}, postmix: map[string]bool{}, change: map[string]map[string]string{}, cluster: map[string]string{}, size: map[string]int{}, members: map[string][]string{}, joinedBy: map[string]string{}, mergedBy: map[string]string{}, peel: map[string]string{}, evm: map[string]string{}}
	parent := map[string]string{}
	find := func(x string) string {
		for parent[x] != x {
			parent[x] = parent[parent[x]]
			x = parent[x]
		}
		return x
	}
	// Each merge is recorded on the group leader it absorbs, so every member
	// but the cluster id names one transaction, and those link the whole cluster.
	union := func(x, y, tx string) {
		rx, ry := find(x), find(y)
		if rx == ry {
			return
		}
		if ry < rx {
			rx, ry = ry, rx
		}
		parent[ry] = rx // the smallest address names the cluster
		a.mergedBy[ry] = tx
	}
	ids := make([]string, 0, len(k.c.seen))
	for id := range k.c.seen {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		spentKeys(k.c.seen[id], a.evm)
		ins, outs := scriptOuts(k.c.seen[id])
		if isCoinJoin(ins, outs) {
			a.coinjoin[id] = true
			continue
		}
		for _, i := range ins {
			if _, ok := parent[i.addr]; !ok {
				parent[i.addr] = i.addr
			}
		}
		for _, i := range ins[min(1, len(ins)):] {
			union(ins[0].addr, i.addr, id)
			if i.addr != ins[0].addr { // the evidence for both: ids are sorted, so the first such transaction
				a.joinedBy[ins[0].addr] = cmp.Or(a.joinedBy[ins[0].addr], id)
				a.joinedBy[i.addr] = cmp.Or(a.joinedBy[i.addr], id)
			}
		}
		if addr, why := changeGuess(ins, outs); addr != "" {
			if a.change[id] == nil {
				a.change[id] = map[string]string{}
			}
			a.change[id][addr] = why
		}
	}
	for x := range parent {
		r := find(x)
		a.cluster[x] = r
		a.size[r]++
		a.members[r] = append(a.members[r], x)
	}
	for _, m := range a.members {
		sort.Strings(m)
	}
	a.findPeelChains(k.c.seen, ids)
	a.findPostMixMerges(k.c.seen, ids)
	return a
}

// findPostMixMerges flags transactions (not themselves CoinJoins) that spend
// two or more CoinJoin outputs together: a lead that the mixed coins came
// back to one wallet.
func (a *analysis) findPostMixMerges(seen map[string]Tx, ids []string) {
	for _, id := range ids {
		vin, _ := seen[id]["vin"].([]any)
		mixed := 0
		for _, v := range vin {
			m, _ := v.(map[string]any)
			if prev, _ := m["txid"].(string); a.coinjoin[prev] {
				mixed++
			}
		}
		if mixed >= 2 && !a.coinjoin[id] {
			a.postmix[id] = true
		}
	}
}

// peelMin is the fewest payments in a row that make a peel chain.
const peelMin = 3

// findPeelChains marks peel chains: payments in a row that each spend one
// address into two outputs, the larger (the rest of the money) going on to
// be spent the same way. Addresses already in a common-input cluster keep
// that cluster, so the two heuristics are never stacked.
func (a *analysis) findPeelChains(seen map[string]Tx, ids []string) {
	next, via, isNext := map[string]string{}, map[string]string{}, map[string]bool{}
	for _, id := range ids {
		ins, outs := scriptOuts(seen[id])
		if a.coinjoin[id] || len(ins) == 0 || len(outs) != 2 || outs[0].sat == outs[1].sat || next[ins[0].addr] != "" {
			continue
		}
		from, rest := ins[0].addr, outs[0]
		if outs[1].sat > rest.sat {
			rest = outs[1]
		}
		if a.joinedBy[from] != "" || outs[0].addr == from || outs[1].addr == from {
			continue // several input addresses, or change back to the sender
		}
		next[from], via[from], isNext[rest.addr] = rest.addr, id, true
	}
	starts := make([]string, 0, len(next))
	for x := range next {
		if !isNext[x] {
			starts = append(starts, x)
		}
	}
	sort.Strings(starts)
	for _, start := range starts {
		chain, x := []string{start}, next[start]
		for ; x != "" && a.peel[x] == "" && len(chain) <= len(next); x = next[x] {
			chain = append(chain, x)
		}
		payments := len(chain) - 1
		if a.peel[x] != "" {
			payments++ // its last address paid into the chain at x
		}
		if payments < peelMin {
			continue // too short, even to join a chain it pays into
		}
		id := cmp.Or(a.peel[x], "peel:"+start)
		for i, x := range chain {
			if a.clusterOf(x) != "" {
				continue
			}
			a.peel[x] = id
			a.members[id] = append(a.members[id], x)
			a.size[id]++
			a.joinedBy[x] = cmp.Or(via[x], via[chain[max(i-1, 0)]]) // the payment it made, or the one that paid it
		}
	}
}

// groupOf is the cluster an address is drawn in: its common-input cluster,
// else its peel chain.
func (a *analysis) groupOf(addr string) string {
	return cmp.Or(a.clusterOf(addr), a.peel[addr])
}

var analysisEdgeFields = []string{"coinjoin", "likely_change", "likely_change_reason", "from_cluster", "to_cluster", "postmix_merge"}

// annotate adds the analysis columns to every edge row.
func (a *analysis) annotate(rows []*pycsv.Row) {
	for _, r := range rows {
		tx, to := r.String("tx_hash"), r.String("to")
		why := a.change[tx][to]
		vals := []pycsv.Value{a.coinjoin[tx], why != "", why, a.groupOf(r.String("from")), a.groupOf(to), a.postmix[tx]}
		for i, f := range analysisEdgeFields {
			r.Set(f, vals[i])
		}
	}
}

func (a *analysis) clusterOf(addr string) string {
	if c, ok := a.cluster[addr]; ok && a.size[c] > 1 {
		return c
	}
	return ""
}

// propagate gives every member of a cluster the owner known for any of its
// members, as the commercial tools do, unless its members are labelled with
// different owners: that cluster is listed in conflict instead.
func (a *analysis) propagate() {
	a.entityOf, a.conflict = map[string]labels.Entity{}, map[string]string{}
	owners := map[string]map[string]bool{} // cluster id -> owner names
	addrs := make([]string, 0, len(a.entity))
	for addr := range a.entity {
		addrs = append(addrs, addr)
	}
	sort.Strings(addrs) // the same owner details on every run
	for _, addr := range addrs {
		if c := a.clusterOf(addr); c != "" {
			if owners[c] == nil {
				owners[c] = map[string]bool{}
			}
			e := a.entity[addr]
			owners[c][strings.ToLower(strings.TrimSpace(cmp.Or(e.Name, e.Label)))] = true
			a.entityOf[c] = e
		}
	}
	for c, names := range owners {
		if len(names) > 1 {
			list := make([]string, 0, len(names))
			for n := range names {
				list = append(list, n)
			}
			sort.Strings(list)
			a.conflict[c] = strings.Join(list, ", ")
			delete(a.entityOf, c)
		}
	}
}

// ownerOf returns the known owner of an address and whether it was inferred
// from its cluster.
func (a *analysis) ownerOf(addr string) (labels.Entity, bool) {
	if e, ok := a.entity[addr]; ok {
		return e, false
	}
	if c := a.clusterOf(addr); c != "" {
		if e, ok := a.entityOf[c]; ok {
			return e, true
		}
	}
	return labels.Entity{}, false
}

// labelCandidates is what --lookup-labels asks about: the crawl's addresses,
// then a few other members of each hub's cluster, since a hub is often an
// exchange whose name is known for some of its addresses but not others.
func (k *crawler) labelCandidates() []string {
	out := append([]string{}, k.nodeOrder...)
	seen := map[string]bool{}
	for _, a := range out {
		seen[a] = true
	}
	for _, a := range k.nodeOrder {
		if k.nodes[a].Role != "HUB_TERMINAL" {
			continue
		}
		c := k.an.clusterOf(a)
		n := 0
		for _, m := range k.an.members[c] {
			if n >= 5 {
				break
			}
			if !seen[m] {
				seen[m] = true
				out = append(out, m)
				n++
			}
		}
	}
	return out
}
