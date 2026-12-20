package osint

import (
	"cmp"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/CesarHPMP/graph-viewer/internal/tron"
	"golang.org/x/crypto/sha3"
)

// BlackEvent is one change to Tether's USDT blacklist.
type BlackEvent struct {
	Event  string  `json:"event"` // AddedBlackList, RemovedBlackList or DestroyedBlackFunds
	Time   string  `json:"time"`
	Tx     string  `json:"tx"`
	Amount float64 `json:"amount,omitempty"` // USDT destroyed
	Block  int64   `json:"block"`
	Index  int64   `json:"log_index"` // the event's place in its block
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

// blacklistHistory returns an Ethereum or Tron address's USDT blacklist
// events, oldest first. The address is in each event's data, not an indexed
// topic, so a chain's events are all fetched once per run, when its first
// address comes up (a few thousand, kept as evidence by the audit
// transport), and matched here.
func (r *runner) blacklistHistory(f *Finding) ([]BlackEvent, error) {
	fetch := map[string]func() (map[string][]BlackEvent, error){"eth": r.ethBlacklist, "tron": r.tronBlacklist}[f.Chain]
	if fetch == nil {
		return nil, nil
	}
	if _, done := r.black[f.Chain]; !done {
		bl, err := fetch()
		total := map[string]int{}
		for _, es := range bl {
			sort.Slice(es, func(i, j int) bool {
				return es[i].Block < es[j].Block || es[i].Block == es[j].Block && es[i].Index < es[j].Index
			})
			for _, e := range es {
				total[e.Event]++
			}
		}
		if err != nil {
			r.log.Errorf("  [!] USDT blacklist history on %s could not be read, so it is inconclusive for every address: %v", f.Chain, err)
		} else {
			r.log.Printf("[osint] USDT blacklist events on %s: AddedBlackList %d, RemovedBlackList %d, DestroyedBlackFunds %d",
				f.Chain, total["AddedBlackList"], total["RemovedBlackList"], total["DestroyedBlackFunds"])
		}
		r.black[f.Chain], r.blackErr[f.Chain] = bl, err
	}
	return r.black[f.Chain][strings.ToLower(f.Address)], r.blackErr[f.Chain]
}

func (r *runner) ethBlacklist() (map[string][]BlackEvent, error) {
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
				e := BlackEvent{name, time.Unix(hexInt(l.TimeStamp), 0).UTC().Format(time.RFC3339), l.TransactionHash, 0, hexInt(l.BlockNumber), hexInt(l.LogIndex)}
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
	return out, nil
}

type usdtLog struct{ Data, BlockNumber, TimeStamp, TransactionHash, LogIndex string }

// tronBlacklist reads USDT's blacklist events on Tron from TronGrid, 200 a
// page, following fingerprints. Addresses are keyed in base58, lower case.
func (r *runner) tronBlacklist() (map[string][]BlackEvent, error) {
	out := map[string][]BlackEvent{}
	for _, name := range blackTopics {
		q := url.Values{"event_name": {name}, "limit": {"200"}, "only_confirmed": {"true"}, "order_by": {"block_timestamp,asc"}}
		for {
			var d struct {
				Data []struct {
					BlockNumber    int64             `json:"block_number"`
					BlockTimestamp int64             `json:"block_timestamp"`
					TransactionID  string            `json:"transaction_id"`
					EventIndex     int64             `json:"event_index"`
					Result         map[string]string `json:"result"`
				}
				Meta struct{ Fingerprint string }
			}
			err := r.getJSON(TronGridAPI+"/v1/contracts/"+tron.USDT+"/events?"+q.Encode(), r.tronHeader(), &d)
			r.pause()
			if err != nil {
				return nil, fmt.Errorf("USDT blacklist history (Tron): %w", err)
			}
			for _, x := range d.Data {
				who := cmp.Or(x.Result["_user"], x.Result["_blackListedUser"])
				if !strings.HasPrefix(who, "T") {
					who = tron.FromHex(who)
				}
				e := BlackEvent{name, time.UnixMilli(x.BlockTimestamp).UTC().Format(time.RFC3339), x.TransactionID, 0, x.BlockNumber, x.EventIndex}
				if v, ok := new(big.Float).SetString(x.Result["_balance"]); ok {
					e.Amount, _ = v.Quo(v, big.NewFloat(1e6)).Float64() // 6 decimals
				}
				out[strings.ToLower(who)] = append(out[strings.ToLower(who)], e)
			}
			if d.Meta.Fingerprint == "" || len(d.Data) == 0 || d.Meta.Fingerprint == q.Get("fingerprint") {
				break
			}
			q.Set("fingerprint", d.Meta.Fingerprint)
		}
	}
	return out, nil
}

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
	if slices.Contains(f.Unchecked, "blacklist history") {
		return "inconclusive: the history could not be read"
	}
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
