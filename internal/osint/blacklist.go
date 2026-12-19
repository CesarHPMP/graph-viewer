package osint

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/sha3"
)

// BlackEvent is one change to Tether's USDT blacklist on Ethereum.
type BlackEvent struct {
	Event  string  `json:"event"` // AddedBlackList, RemovedBlackList or DestroyedBlackFunds
	Time   string  `json:"time"`
	Tx     string  `json:"tx"`
	Amount float64 `json:"amount,omitempty"` // USDT destroyed
}

// blackTopics maps each blacklist event's topic0 to its name.
var blackTopics = map[string]string{}

func init() {
	for _, sig := range []string{"AddedBlackList(address)", "RemovedBlackList(address)", "DestroyedBlackFunds(address,uint256)"} {
		h := sha3.NewLegacyKeccak256()
		h.Write([]byte(sig))
		blackTopics["0x"+hex.EncodeToString(h.Sum(nil))] = sig[:strings.Index(sig, "(")]
	}
}

// blacklistHistory returns an Ethereum address's USDT blacklist events, oldest
// first. The address is in each event's data, not an indexed topic, so every
// event is fetched once per run (a few thousand, kept as evidence by the
// audit transport) and matched here.
func (r *runner) blacklistHistory(addr string) ([]BlackEvent, error) {
	if r.black == nil && r.blackErr == nil {
		r.black, r.blackErr = r.fetchBlacklist()
	}
	return r.black[strings.ToLower(addr)], r.blackErr
}

func (r *runner) fetchBlacklist() (map[string][]BlackEvent, error) {
	const page = 1000
	out := map[string][]BlackEvent{}
	for topic, name := range blackTopics {
		for from := int64(0); ; {
			logs, err := r.usdtLogs(topic, from, page)
			if err != nil {
				return nil, fmt.Errorf("USDT blacklist history: %w", err)
			}
			// A full page may stop inside a block: drop that block's events and
			// fetch it again from its start, unless it filled the whole page.
			next := int64(-1)
			if len(logs) == page {
				last := hexInt(logs[page-1].BlockNumber)
				for len(logs) > 0 && hexInt(logs[len(logs)-1].BlockNumber) == last {
					logs = logs[:len(logs)-1]
				}
				next = last
				if len(logs) == 0 {
					return nil, fmt.Errorf("USDT blacklist history: more than %d %s events in block %d", page, name, last)
				}
			}
			for _, l := range logs {
				if len(l.Data) < 66 {
					continue
				}
				e := BlackEvent{name, time.Unix(hexInt(l.TimeStamp), 0).UTC().Format(time.RFC3339), l.TransactionHash, 0}
				if amount, err := word(l.Data[min(len(l.Data), 66):min(len(l.Data), 130)]); err == nil && name == "DestroyedBlackFunds" {
					e.Amount, _ = new(big.Float).Quo(new(big.Float).SetInt(amount), big.NewFloat(1e6)).Float64() // 6 decimals
				}
				a := "0x" + l.Data[26:66]
				out[a] = append(out[a], e)
			}
			if next < 0 {
				break
			}
			from = next
		}
	}
	for _, es := range out {
		sort.SliceStable(es, func(i, j int) bool { return es[i].Time < es[j].Time })
	}
	return out, nil
}

type usdtLog struct{ Data, BlockNumber, TimeStamp, TransactionHash string }

// usdtLogs fetches up to n USDT events with topic0 from block from onwards.
func (r *runner) usdtLogs(topic string, from int64, n int) ([]usdtLog, error) {
	var res struct {
		Status, Message string
		Result          json.RawMessage
	}
	q := url.Values{"module": {"logs"}, "action": {"getLogs"}, "address": {freezable["eth"][0].contract}, "topic0": {topic},
		"fromBlock": {strconv.FormatInt(from, 10)}, "toBlock": {"latest"}, "page": {"1"}, "offset": {strconv.Itoa(n)}}
	if err := r.etherscan(q, &res); err != nil {
		return nil, err
	}
	var logs []usdtLog
	if json.Unmarshal(res.Result, &logs) != nil { // "No records found" comes with an empty list
		return nil, fmt.Errorf("etherscan: %s %.200s", res.Message, res.Result)
	}
	return logs, nil
}

func hexInt(s string) int64 {
	v, _ := strconv.ParseInt(strings.TrimPrefix(s, "0x"), 16, 64)
	return v
}

// BlacklistText describes the history, like "added 2023-05-01, removed 2024-02-03".
func (f *Finding) BlacklistText() string {
	var p []string
	for _, e := range f.Blacklist {
		s := map[string]string{"AddedBlackList": "added", "RemovedBlackList": "removed", "DestroyedBlackFunds": "funds destroyed"}[e.Event] + " " + e.Time[:10]
		if e.Amount > 0 {
			s += fmt.Sprintf(" (%.2f USDT)", e.Amount)
		}
		p = append(p, s)
	}
	return strings.Join(p, ", ")
}
