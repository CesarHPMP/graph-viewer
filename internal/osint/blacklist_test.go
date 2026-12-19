package osint

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBlacklistHistory(t *testing.T) {
	addr := strings.Repeat("0", 24) + "ab" + strings.Repeat("0", 38)
	logs := map[string]string{ // event name -> its logs
		"AddedBlackList":      `[{"data":"0x` + addr + `","blockNumber":"0x10","timeStamp":"0x5f5e1000","transactionHash":"0xa1"}]`,
		"DestroyedBlackFunds": `[{"data":"0x` + addr + fmt.Sprintf("%064x", 2500000) + `","blockNumber":"0x20","timeStamp":"0x5f5e2000","transactionHash":"0xd1"}]`,
	}
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		name := blackTopics[r.URL.Query().Get("topic0")]
		if logs[name] == "" {
			w.Write([]byte(`{"status":"0","message":"No records found","result":[]}`))
			return
		}
		w.Write([]byte(`{"status":"1","message":"OK","result":` + logs[name] + `}`))
	}))
	defer srv.Close()
	old := EtherscanAPI
	EtherscanAPI = srv.URL
	defer func() { EtherscanAPI = old }()
	r := &runner{ctx: context.Background(), hc: srv.Client()}
	got, err := r.blacklistHistory("0xAB" + strings.Repeat("0", 38))
	if err != nil || len(got) != 2 || got[0].Event != "AddedBlackList" || got[1].Amount != 2.5 || got[1].Tx != "0xd1" {
		t.Fatalf("got %+v, %v", got, err)
	}
	r.blacklistHistory("0x" + strings.Repeat("1", 40))
	if calls != 3 {
		t.Errorf("events fetched %d times, want once per event type", calls)
	}
	f := &Finding{Blacklist: got}
	if s := f.BlacklistText(); s != "added 2020-09-13, funds destroyed 2020-09-13 (2.50 USDT)" {
		t.Errorf("text: %s", s)
	}
}
