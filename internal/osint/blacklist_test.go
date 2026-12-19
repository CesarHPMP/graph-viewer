package osint

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/CesarHPMP/graph-viewer/internal/crawl"
	"github.com/CesarHPMP/graph-viewer/internal/tron"
)

func TestBlacklistHistory(t *testing.T) {
	addr := strings.Repeat("0", 24) + "ab" + strings.Repeat("0", 38)
	logs := map[string]string{ // event name -> its logs
		"AddedBlackList":      `[{"data":"0x` + addr + `","blockNumber":"0x20","logIndex":"0x1","timeStamp":"0x5f5e1000","transactionHash":"0xa1"}]`,
		"DestroyedBlackFunds": `[{"data":"0x` + addr + fmt.Sprintf("%064x", 2500000) + `","blockNumber":"0x20","logIndex":"0x2","timeStamp":"0x5f5e1000","transactionHash":"0xd1"}]`,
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
	r := &runner{log: crawl.Log{Out: io.Discard, Err: io.Discard}, black: map[string]map[string][]BlackEvent{}, blackErr: map[string]error{}, ctx: context.Background(), hc: srv.Client()}
	got, err := r.blacklistHistory(&Finding{Chain: "eth", Address: "0xAB" + strings.Repeat("0", 38)})
	if err != nil || len(got) != 2 || got[0].Event != "AddedBlackList" || got[1].Amount != 2.5 || got[1].Tx != "0xd1" {
		t.Fatalf("got %+v, %v", got, err)
	}
	r.blacklistHistory(&Finding{Chain: "eth", Address: "0x" + strings.Repeat("1", 40)})
	if calls != 3 {
		t.Errorf("events fetched %d times, want once per event type", calls)
	}
	f := &Finding{Blacklist: got}
	if s := f.BlacklistText(); s != "added 2020-09-13, funds destroyed 2020-09-13 (2.50 USDT)" {
		t.Errorf("text: %s", s)
	}
}

func TestTronBlacklistHistory(t *testing.T) {
	user := "0x" + strings.Repeat("ab", 20)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case q.Get("event_name") == "AddedBlackList" && q.Get("fingerprint") == "":
			w.Write([]byte(`{"data":[{"block_number":5,"block_timestamp":1600000000000,"transaction_id":"t1","event_index":0,"result":{"_user":"` + user + `"}}],"meta":{"fingerprint":"p2"}}`))
		case q.Get("event_name") == "AddedBlackList":
			w.Write([]byte(`{"data":[{"block_number":9,"block_timestamp":1600000100000,"transaction_id":"t3","event_index":0,"result":{"_user":"` + user + `"}}],"meta":{}}`))
		case q.Get("event_name") == "RemovedBlackList":
			w.Write([]byte(`{"data":[{"block_number":7,"block_timestamp":1600000050000,"transaction_id":"t2","event_index":0,"result":{"_user":"` + user + `"}}],"meta":{}}`))
		default:
			w.Write([]byte(`{"data":[],"meta":{}}`))
		}
	}))
	defer srv.Close()
	old := TronGridAPI
	TronGridAPI = srv.URL
	defer func() { TronGridAPI = old }()
	r := &runner{log: crawl.Log{Out: io.Discard, Err: io.Discard}, black: map[string]map[string][]BlackEvent{}, blackErr: map[string]error{}, ctx: context.Background(), hc: srv.Client()}
	got, err := r.blacklistHistory(&Finding{Chain: "tron", Address: tron.FromHex(user)})
	if err != nil || len(got) != 3 || got[0].Tx != "t1" || got[1].Event != "RemovedBlackList" || got[2].Tx != "t3" {
		t.Fatalf("got %+v, %v", got, err)
	}
}
