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

// delegation records an EIP-7702 designator (0xef0100 and an address) in an
// account's code as f.Delegation.
func (r *runner) delegation(f *Finding, code string) {
	to, ok := strings.CutPrefix(strings.ToLower(code), "0xef0100")
	if !ok || len(to) != 40 {
		return
	}
	verified, known := r.verified(f.Network, to)
	if !known {
		f.Errors = append(f.Errors, "verificação do código do contrato delegado indisponível")
	}
	d := &Delegation{To: "0x" + to, AsOf: time.Now().UTC().Format(time.RFC3339), Unverified: known && !verified}
	f.Delegation = d
	if r.lib == nil {
		return
	}
	ts := r.lib.Lookup(d.To)
	flagged := func(t tags.Tag) bool { return t.Abuse != "" || t.Category == "sanction" }
	if slices.ContainsFunc(ts, flagged) {
		d.Sweeper = tags.Summary(ts)
	}
}

// verified asks Etherscan, once per network and contract, whether its source is verified;
// known is false when it couldn't say, which is cached too.
func (r *runner) verified(network, to string) (verified, known bool) {
	key := network + to
	if v, ok := r.sources[key]; ok {
		return v == "yes", v != "unknown"
	}
	var res struct{ Result []struct{ SourceCode string } }
	err := r.etherscan(network, url.Values{"module": {"contract"}, "action": {"getsourcecode"}, "address": {"0x" + to}}, &res)
	switch {
	case err != nil:
		r.sources[key] = "unknown"
	case len(res.Result) > 0 && res.Result[0].SourceCode != "":
		r.sources[key] = "yes"
	default:
		r.sources[key] = "no"
	}
	return r.verified(network, to)
}
