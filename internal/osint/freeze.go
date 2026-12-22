package osint

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/CesarHPMP/graph-viewer/internal/tron"
)

// Frozen is a stablecoin its issuer has frozen at an address, read from the
// token contract itself.
type Frozen struct {
	Token   string  `json:"token"`
	Balance float64 `json:"balance"` // held at the address, now unmovable
}

// stable is a stablecoin whose issuer can freeze addresses: its contract and
// the 4-byte selector of the function that says whether one is frozen.
type stable struct{ token, contract, isFrozen string }

// Tether's isBlackListed(address) and Circle's isBlacklisted(address), as their
// contracts on each chain define them. Both tokens have 6 decimals.
var freezable = map[string][]stable{
	"eth":  {{"USDT", "0xdAC17F958D2ee523a2206206994597C13D831ec7", "e47d6060"}, {"USDC", "0xA0b86991c6218b36c1d19D4a2e9Eb0cE3606eB48", "fe575a87"}},
	"tron": {{"USDT", tron.USDT, "e47d6060"}, {"USDC", "TEkxiTehnzSmSe2XqrBj4w32RUN966rdz8", "fe575a87"}},
}

const balanceOf = "70a08231"

// FrozenList names the frozen tokens and what they hold, like "USDT 1200.50".
func (f *Finding) FrozenList() string {
	var p []string
	for _, z := range f.Frozen {
		p = append(p, fmt.Sprintf("%s %.2f", z.Token, z.Balance))
	}
	if len(p) > 0 && slices.Contains(f.Unchecked, "freeze") { // what was confirmed stays; the rest is unknown
		p = append(p, "other tokens inconclusive: the check failed")
	}
	return strings.Join(p, "; ")
}

// freezes asks each freezable stablecoin whether it froze the address and,
// if so, what it holds there. The state can change, so the read time is kept.
func (r *runner) freezes(f *Finding) {
	call := r.tronCall
	word := ""
	switch f.Chain {
	case "eth":
		if r.cfg.EtherscanKey == "" || !f.onEthereum() {
			return
		}
		call, word = r.ethCall, strings.TrimPrefix(strings.ToLower(f.Address), "0x")
	case "tron":
		word = strings.TrimPrefix(tron.ToHex(f.Address), "0x")
	}
	if len(word) != 40 {
		return
	}
	word = strings.Repeat("0", 24) + word // the address as one ABI word
	var history error
	f.Blacklist, history = r.blacklistHistory(f)
	r.check(f, "blacklist history", history)
	asOf := time.Now().UTC().Format(time.RFC3339)
	for _, s := range freezable[f.Chain] {
		frozen, err := call(s.contract, s.isFrozen+word)
		if err != nil {
			r.freezeFailed(f, asOf, fmt.Errorf("%s: %w", s.token, err))
			return
		}
		if frozen.Sign() == 0 {
			continue
		}
		held, err := call(s.contract, balanceOf+word)
		if err != nil {
			r.freezeFailed(f, asOf, fmt.Errorf("%s balance: %w", s.token, err))
			return
		}
		amount, _ := new(big.Float).Quo(new(big.Float).SetInt(held), big.NewFloat(1e6)).Float64()
		f.Frozen = append(f.Frozen, Frozen{s.token, amount})
		r.log.Errorf("  [!] FROZEN: %s %s at %s (%.2f held)", f.Chain, s.token, f.Address, amount)
	}
	f.FrozenAsOf = asOf // only a complete check has a read time
	r.check(f, "freeze", nil)
}

// freezeFailed records a freeze check that stopped partway: inconclusive,
// though a freeze already confirmed keeps its read time.
func (r *runner) freezeFailed(f *Finding, asOf string, err error) {
	r.check(f, "freeze", err)
	if len(f.Frozen) > 0 {
		f.FrozenAsOf = asOf
	}
}

// ethCall runs a read-only contract call on Ethereum through Etherscan.
func (r *runner) ethCall(contract, data string) (*big.Int, error) {
	var res struct{ Result string }
	if err := r.etherscan("ethereum", url.Values{"module": {"proxy"}, "action": {"eth_call"}, "to": {contract}, "data": {"0x" + data}, "tag": {"latest"}}, &res); err != nil {
		return nil, err
	}
	return word(strings.TrimPrefix(res.Result, "0x"))
}

// tronCall runs a read-only contract call through TronGrid.
func (r *runner) tronCall(contract, data string) (*big.Int, error) {
	body, _ := json.Marshal(map[string]any{"owner_address": contract, "contract_address": contract,
		"data": data, "visible": true})
	hdr := r.tronHeader()
	hdr["Content-Type"] = "application/json"
	b, code, err := r.send("POST", TronGridAPI+"/wallet/triggerconstantcontract", body, hdr)
	if err != nil {
		return nil, err
	}
	r.pause()
	var res struct {
		Result         struct{ Result bool } `json:"result"`
		ConstantResult []string              `json:"constant_result"`
	}
	if code != 200 || json.Unmarshal(b, &res) != nil || !res.Result.Result || len(res.ConstantResult) == 0 {
		return nil, fmt.Errorf("TronGrid: HTTP %d %.200s", code, b)
	}
	return word(res.ConstantResult[0])
}

// word reads a 32-byte hex result as a number.
func word(h string) (*big.Int, error) {
	n, ok := new(big.Int).SetString(h, 16)
	if !ok || len(h) != 64 {
		return nil, errors.New("unexpected contract answer " + h)
	}
	return n, nil
}
