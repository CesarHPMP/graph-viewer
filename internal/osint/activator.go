package osint

import (
	"net/url"
	"time"

	"github.com/CesarHPMP/graph-viewer/internal/tron"
)

// Activator is who first sent TRX to a Tron address, which activates it: a
// lead to whoever set the account up. Hubs, tagged addresses and funders
// with many outgoing transactions (exchanges activate countless accounts)
// are left out, as they say nothing about the owner.
type Activator struct {
	Address string `json:"address"`
	Tx      string `json:"tx"`
	Time    string `json:"time"`
}

// busyFunder is how many outgoing transactions make a funder a likely service.
const busyFunder = 200

type tronTxs struct {
	Data []struct {
		TxID           string `json:"txID"`
		BlockTimestamp int64  `json:"block_timestamp"`
		RawData        struct {
			Contract []struct {
				Type      string
				Parameter struct {
					Value struct {
						OwnerAddress string `json:"owner_address"`
					}
				}
			}
		} `json:"raw_data"`
	}
}

// activator reads f's oldest incoming transaction. Any transfer to a new
// address creates it, so there is an activator to name only when that is a
// TRX transfer or an account creation: TRC10 and TRC20 transfers (listed
// apart by TronGrid) may come first, and then nothing is recorded.
func (r *runner) activator(f *Finding) error {
	var d tronTxs
	if err := r.oldestIncoming(f.Address, "", &d); err != nil || len(d.Data) == 0 {
		return err
	}
	t, c := d.Data[0], d.Data[0].RawData.Contract
	if len(c) == 0 || (c[0].Type != "TransferContract" && c[0].Type != "AccountCreateContract") {
		return nil
	}
	var token struct {
		Data []struct {
			BlockTimestamp int64 `json:"block_timestamp"`
		}
	}
	if err := r.oldestIncoming(f.Address, "/trc20", &token); err != nil || len(token.Data) > 0 && token.Data[0].BlockTimestamp < t.BlockTimestamp {
		return err
	}
	from := tron.FromHex(c[0].Parameter.Value.OwnerAddress)
	busy, err := r.busy(from)
	if err != nil || busy || r.hubs[from] || (r.lib != nil && len(r.lib.Lookup(from)) > 0) {
		return err
	}
	f.Activator = &Activator{from, t.TxID, time.UnixMilli(t.BlockTimestamp).UTC().Format(time.RFC3339)}
	return nil
}

// oldestIncoming reads an address's oldest incoming transaction from TronGrid's
// list at /transactions plus kind ("" or "/trc20").
func (r *runner) oldestIncoming(addr, kind string, v any) error {
	q := url.Values{"only_to": {"true"}, "only_confirmed": {"true"}, "order_by": {"block_timestamp,asc"}, "limit": {"1"}}
	err := r.getJSON(TronGridAPI+"/v1/accounts/"+url.PathEscape(addr)+"/transactions"+kind+"?"+q.Encode(), r.tronHeader(), v)
	r.pause()
	return err
}

// busy says, once per address, whether it sent busyFunder or more transactions.
func (r *runner) busy(a string) (bool, error) {
	if v, ok := r.busyFunders[a]; ok {
		return v, nil
	}
	var d tronTxs
	q := url.Values{"only_from": {"true"}, "only_confirmed": {"true"}, "limit": {"200"}}
	err := r.getJSON(TronGridAPI+"/v1/accounts/"+url.PathEscape(a)+"/transactions?"+q.Encode(), r.tronHeader(), &d)
	r.pause()
	if err != nil {
		return false, err
	}
	r.busyFunders[a] = len(d.Data) >= busyFunder
	return r.busyFunders[a], nil
}
