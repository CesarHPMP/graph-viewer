// Package mockchain serves small, made-up Bitcoin (Esplora) and Ethereum
// (Etherscan V2) histories over HTTP. Tests run the Go crawlers against it,
// and scripts/parity.sh runs the original Python crawlers against the same
// server to produce the golden files in testdata/. The data exercises change
// outputs, round trips, hubs, huge and truncated histories, pagination,
// contracts, coinbase and unconfirmed transactions, and odd values.
package mockchain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

// T0 is the base time of both made-up histories (2023-11-14 22:13:20 UTC).
const T0 = 1700000000

const day = 86400

func id(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

// ---- Bitcoin ----------------------------------------------------------------

type io struct {
	Addr string
	Sat  int64
}

type btx struct {
	Txid      string
	Time      int64 // 0 = unconfirmed
	Ins, Outs []io
	Coinbase  bool
}

// BTC is a made-up Bitcoin history.
type BTC struct {
	txs    map[string]*btx
	byAddr map[string][]*btx
	extra  map[string]int64 // extra tx_count reported by /address (huge hubs)
}

// BTC addresses used in the history.
const (
	BSeed = "bc1qseed0000000000000000000000000000000"
	BX    = "bc1qfunder00000000000000000000000000000"
	BA    = "bc1qalpha000000000000000000000000000000"
	BB    = "bc1qbravohub0000000000000000000000000000"
	BC    = "bc1qcharlie0000000000000000000000000000"
	BD    = "bc1qdelta000000000000000000000000000000"
	BE    = "bc1qecho0000000000000000000000000000000"
	BF    = "bc1qfoxtrot0000000000000000000000000000"
	BG    = "bc1qgolf0000000000000000000000000000000"
	BH    = "3HugeExchangeHotWallet111111111111"
	BT    = "1TruncatedHistory11111111111111111"
	BQ    = "1SteadySender111111111111111111111"
)

// BTCSeedTx is the transaction in which the seed pays A and B.
var BTCSeedTx = id("btc-1")

func NewBTC() *BTC {
	w := &BTC{txs: map[string]*btx{}, byAddr: map[string][]*btx{}, extra: map[string]int64{}}
	add := func(key string, t int64, ins, outs []io, coinbase bool) {
		x := &btx{id(key), t, ins, outs, coinbase}
		w.txs[x.Txid] = x
		seen := map[string]bool{}
		for _, p := range append(append([]io{}, ins...), outs...) {
			if !seen[p.Addr] {
				seen[p.Addr] = true
				w.byAddr[p.Addr] = append(w.byAddr[p.Addr], x)
			}
		}
	}
	add("btc-0", T0, []io{{BX, 200000000}}, []io{{BSeed, 150000000}, {BX, 49990000}}, false)
	add("btc-1", T0+3600, []io{{BSeed, 150000000}}, []io{{BA, 70000000}, {BB, 30000000}, {BSeed, 49980000}}, false)
	add("btc-2", T0+7200, []io{{BA, 70000000}}, []io{{BC, 50000000}, {BD, 19000000}}, false)
	add("btc-cb", T0+5000, nil, []io{{BA, 625000000}}, true)
	add("btc-3", T0+10000, []io{{BC, 50000000}}, []io{{BSeed, 20000000}, {BE, 29000000}}, false)
	add("btc-4", T0+20000, []io{{BD, 19000000}}, []io{{BH, 18000000}}, false)
	add("btc-5", T0+30000, []io{{BE, 29000000}}, []io{{BT, 28000000}}, false)
	add("btc-old", T0+400*day, []io{{BSeed, 10000000}}, []io{{BF, 9990000}}, false)
	add("btc-unconf", 0, []io{{BSeed, 5000000}}, []io{{BG, 4990000}}, false)
	add("btc-multi", T0+8000, []io{{BA, 1000}, {BD, 2500}}, []io{{BE, 3000}, {BF, 333}}, false)
	for i := 0; i < 60; i++ { // B receives from 60 different senders: a hub
		add(fmt.Sprintf("btc-hub-%d", i), T0-int64(i+1)*day, []io{{fmt.Sprintf("bc1qpayer%02d00000000000000000000000000", i), 1000000}}, []io{{BB, 990000}}, false)
	}
	for i := 0; i < 120; i++ { // T has a long, boring history
		add(fmt.Sprintf("btc-trunc-%d", i), T0+40000+int64(i)*600, []io{{BQ, 50000}}, []io{{BT, 49000}}, false)
	}
	w.extra[BH] = 1500
	for _, l := range w.byAddr { // newest first, unconfirmed on top, like Esplora
		sort.SliceStable(l, func(i, j int) bool {
			ti, tj := l[i].Time, l[j].Time
			if ti == 0 || tj == 0 {
				return ti == 0 && tj != 0
			}
			if ti != tj {
				return ti > tj
			}
			return l[i].Txid < l[j].Txid
		})
	}
	return w
}

func (x *btx) json() map[string]any {
	vin := []any{}
	for _, p := range x.Ins {
		vin = append(vin, map[string]any{"txid": id("prev-" + x.Txid + p.Addr), "vout": 0, "is_coinbase": false,
			"prevout": map[string]any{"scriptpubkey_address": p.Addr, "value": p.Sat, "scriptpubkey_type": "v0_p2wpkh"}})
	}
	if x.Coinbase {
		vin = append(vin, map[string]any{"is_coinbase": true, "prevout": nil})
	}
	vout := []any{}
	for _, p := range x.Outs {
		vout = append(vout, map[string]any{"scriptpubkey_address": p.Addr, "value": p.Sat, "scriptpubkey_type": "v0_p2wpkh"})
	}
	vout = append(vout, map[string]any{"scriptpubkey_type": "op_return", "value": 0}) // no address
	status := map[string]any{"confirmed": false}
	if x.Time != 0 {
		status = map[string]any{"confirmed": true, "block_height": 800000 + (x.Time-T0)/600, "block_time": x.Time}
	}
	return map[string]any{"txid": x.Txid, "version": 2, "vin": vin, "vout": vout, "status": status}
}

func (w *BTC) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) > 0 && parts[0] == "api" {
		parts = parts[1:]
	}
	send := func(v any) { rw.Header().Set("Content-Type", "application/json"); json.NewEncoder(rw).Encode(v) }
	switch {
	case len(parts) == 2 && parts[0] == "tx":
		x, ok := w.txs[parts[1]]
		if !ok {
			http.Error(rw, "Transaction not found", 404)
			return
		}
		send(x.json())
	case len(parts) == 2 && parts[0] == "address":
		var conf, mem int64
		for _, x := range w.byAddr[parts[1]] {
			if x.Time == 0 {
				mem++
			} else {
				conf++
			}
		}
		send(map[string]any{"address": parts[1], "chain_stats": map[string]any{"tx_count": conf + w.extra[parts[1]]}, "mempool_stats": map[string]any{"tx_count": mem}})
	case len(parts) >= 3 && parts[0] == "address" && parts[2] == "txs":
		l := w.byAddr[parts[1]]
		var page []any
		if len(parts) == 3 { // first page: mempool txs plus up to 25 confirmed
			n := 0
			for _, x := range l {
				if x.Time == 0 {
					page = append(page, x.json())
				} else if n < 25 {
					page = append(page, x.json())
					n++
				}
			}
		} else if len(parts) == 5 && parts[3] == "chain" {
			after := false
			for _, x := range l {
				if x.Time == 0 {
					continue
				}
				if after && len(page) < 25 {
					page = append(page, x.json())
				}
				if x.Txid == parts[4] {
					after = true
				}
			}
		}
		if page == nil {
			page = []any{}
		}
		send(page)
	default:
		http.NotFound(rw, r)
	}
}

// ---- Ethereum ---------------------------------------------------------------

type etx map[string]string

// ETH is a made-up Ethereum history.
type ETH struct {
	txs  []etx
	code map[string]string
}

// ETH addresses used in the history (some appear mixed-case in transactions).
const (
	ESeed  = "0x5eed000000000000000000000000000000000001"
	EF     = "0xf00d000000000000000000000000000000000002"
	EA     = "0xa1fa000000000000000000000000000000000003"
	EB     = "0xb0b0000000000000000000000000000000000004"
	EC     = "0xc0de000000000000000000000000000000000005" // a contract
	ED     = "0xdddd000000000000000000000000000000000006"
	EHub   = "0x4ab0000000000000000000000000000000000007" // > 50 senders, > 1000 txs
	EOld   = "0x01d0000000000000000000000000000000000008"
	ESelfy = "0x5e1f000000000000000000000000000000000009"
)

func NewETH() *ETH {
	w := &ETH{code: map[string]string{EC: "0x608060405234801561001057600080fd5b50"}}
	n := 0
	add := func(t int64, from, to, value string, extra etx) {
		n++
		x := etx{"blockNumber": strconv.FormatInt(18000000+(t-T0)/12, 10), "timeStamp": strconv.FormatInt(t, 10),
			"hash": "0x" + id(fmt.Sprintf("eth-%d", n)), "nonce": strconv.Itoa(n), "from": from, "to": to, "value": value,
			"gas": "21000", "gasPrice": "30000000000", "gasUsed": "21000", "isError": "0", "txreceipt_status": "1",
			"input": "0x", "contractAddress": "", "methodId": "0x", "functionName": ""}
		for k, v := range extra {
			x[k] = v
		}
		w.txs = append(w.txs, x)
	}
	add(T0, EF, ESeed, "1500000000000000000", nil)
	add(T0+100, EF, strings.ToUpper(ESeed[:2])+ESeed[2:], "2000000000000000", nil)
	add(T0+3600, ESeed, EA, "700123456789012345", nil)
	add(T0+3700, ESeed, EC, "0", etx{"methodId": "0xa9059cbb", "functionName": "transfer(address _to, uint256 _value)", "input": "0xa9059cbb", "gasUsed": "51234"})
	add(T0+3800, "0x5EED000000000000000000000000000000000001", ESelfy, "1", nil)
	add(T0+7200, EA, EB, "300000000000000000", nil)
	add(T0+7300, EA, EHub, "1000000000000000000000000", nil) // 1e24 wei
	add(T0+7400, EA, ED, "123", etx{"isError": "1"})
	add(T0+9000, EB, "", "0", etx{"contractAddress": "0xcccc00000000000000000000000000000000000a", "functionName": "", "gasUsed": "900000"})
	add(T0+9100, EB, ED, "250000000000000000", nil)
	add(T0+9200, ED, ESeed, "99999999999999999", nil) // back to the seed
	add(T0+400*day, ESeed, EOld, "5000000000000000000", nil)
	add(T0-30*day, EOld, ESeed, "7000000000000000000", nil)
	for i := 0; i < 1200; i++ {
		add(T0-int64(i+1)*600, fmt.Sprintf("0x%04x0000000000000000000000000000000000ff", i%60), EHub, "10000000000000000", nil)
	}
	add(T0+9500, ESelfy, ESelfy, "42", nil)
	sort.SliceStable(w.txs, func(i, j int) bool { return w.txs[i]["timeStamp"] < w.txs[j]["timeStamp"] })
	return w
}

func (w *ETH) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	send := func(v any) { rw.Header().Set("Content-Type", "application/json"); json.NewEncoder(rw).Encode(v) }
	if q.Get("chainid") != "1" || q.Get("apikey") == "" {
		send(map[string]any{"status": "0", "message": "NOTOK", "result": "Missing chainid or apikey"})
		return
	}
	addr := strings.ToLower(q.Get("address"))
	switch q.Get("module") + "/" + q.Get("action") {
	case "proxy/eth_getCode":
		code := w.code[addr]
		if code == "" {
			code = "0x"
		}
		send(map[string]any{"jsonrpc": "2.0", "id": 1, "result": code})
	case "contract/getsourcecode":
		names := map[string][2]string{EC: {"TransparentUpgradeableProxy", "0x1111000000000000000000000000000000000001"}, "0x1111000000000000000000000000000000000001": {"UniversalRouter", ""}}
		n := names[addr]
		send(map[string]any{"status": "1", "message": "OK", "result": []any{map[string]any{"ContractName": n[0], "Implementation": n[1], "Proxy": map[bool]string{true: "1", false: "0"}[n[1] != ""]}}})
	case "account/txlist":
		var all []etx
		for _, x := range w.txs {
			if strings.ToLower(x["from"]) == addr || strings.ToLower(x["to"]) == addr {
				all = append(all, x)
			}
		}
		page, _ := strconv.Atoi(q.Get("page"))
		off, _ := strconv.Atoi(q.Get("offset"))
		lo := (page - 1) * off
		if lo >= len(all) || lo < 0 {
			send(map[string]any{"status": "0", "message": "No transactions found", "result": []any{}})
			return
		}
		hi := min(lo+off, len(all))
		send(map[string]any{"status": "1", "message": "OK", "result": all[lo:hi]})
	default:
		send(map[string]any{"status": "0", "message": "NOTOK", "result": "Error! Invalid action"})
	}
}
