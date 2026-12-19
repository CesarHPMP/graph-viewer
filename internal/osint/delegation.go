package osint

import (
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/CesarHPMP/graph-viewer/internal/tags"
)

// Delegation is an EIP-7702 delegation: an ordinary account (EOA) whose code
// points at a contract that now runs for it. Sweeper drainers use it, but so
// do smart wallets, so it is reported as a fact with its read time, and as a
// possible sweeper only when a tag already flags the contract.
type Delegation struct {
	To         string `json:"to"`
	AsOf       string `json:"checked_at"`           // UTC time the code was read
	Unverified bool   `json:"unverified,omitempty"` // Etherscan has no verified source for To
	Sweeper    string `json:"possible_sweeper,omitempty"`
}

// delegation reads an EIP-7702 designator (0xef0100 and an address) from an
// account's code, or returns nil.
func (r *runner) delegation(code string) *Delegation {
	to, ok := strings.CutPrefix(strings.ToLower(code), "0xef0100")
	if !ok || len(to) != 40 {
		return nil
	}
	d := &Delegation{To: "0x" + to, AsOf: time.Now().UTC().Format(time.RFC3339), Unverified: !r.verified(to)}
	if r.lib == nil {
		return d
	}
	ts := r.lib.Lookup(d.To)
	flagged := func(t tags.Tag) bool { return t.Abuse != "" || t.Category == "black_list" || t.Category == "sanction" }
	if slices.ContainsFunc(ts, flagged) {
		d.Sweeper = tags.Summary(ts)
	}
	return d
}

// verified asks Etherscan, once per contract, whether its source is verified.
func (r *runner) verified(to string) bool {
	if v, ok := r.sources[to]; ok {
		return v
	}
	var res struct{ Result []struct{ SourceCode string } }
	err := r.etherscan(url.Values{"module": {"contract"}, "action": {"getsourcecode"}, "address": {"0x" + to}}, &res)
	if err != nil {
		return true // unknown: don't claim it is unverified
	}
	r.sources[to] = len(res.Result) > 0 && res.Result[0].SourceCode != ""
	return r.sources[to]
}
