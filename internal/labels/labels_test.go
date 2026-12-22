package labels

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/CesarHPMP/graph-viewer/internal/crawl"
)

// An answer that says nothing about the address is a failed lookup, not an
// address without an owner.
func TestLookupUnreadableAnswer(t *testing.T) {
	old := APIBase
	defer func() { APIBase = old }()
	for _, body := range []string{`{}`, `<html>busy</html>`, `{"entity":{"name":"Unk`, `{"message":"try later"}`} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) }))
		APIBase = srv.URL
		var log bytes.Buffer
		_, answered, err := Lookup(context.Background(), "bitcoin", []string{"a"}, 10, nil, crawl.Log{Out: &log, Err: &log})
		srv.Close()
		if answered != 0 || err == nil {
			t.Errorf("%s: %d answered, err %v", body, answered, err)
		}
	}
}

func TestLookup(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		switch {
		case strings.HasSuffix(r.URL.Path, "/bitcoin/known"):
			w.Write([]byte(`{"entity":{"name":"Binance","category":"exchange","readableCategory":"Exchange"},"labels":[{"readableType":"Blackmail","readableCategory":"Crime"},{"readableType":"Exchange Cold Wallet"}]}`))
		case strings.HasSuffix(r.URL.Path, "/bitcoin/limit"):
			w.WriteHeader(429)
			w.Write([]byte(`{"code":"ANONYMOUS_DAILY_LIMIT_EXCEEDED","message":"Daily limit reached"}`))
		default:
			w.Write([]byte(`{"entity":{"name":"Unknown","category":"unknown"},"labels":[]}`))
		}
	}))
	defer srv.Close()
	old := APIBase
	APIBase = srv.URL
	defer func() { APIBase = old }()
	var out, errb bytes.Buffer
	got, answered, err := Lookup(context.Background(), "bitcoin", []string{"unknown", "known", "limit", "never"}, 10, nil, crawl.Log{Out: &out, Err: &errb})
	if len(got) != 1 || got["known"].Name != "Binance" || got["known"].Category != "Exchange" || got["known"].Label != "Blackmail (Crime), Exchange Cold Wallet" {
		t.Fatalf("got %v", got)
	}
	if answered != 2 || err == nil {
		t.Errorf("stopped at the limit: %d answered, err %v", answered, err)
	}
	if calls != 3 || !strings.Contains(errb.String(), "Daily limit") {
		t.Fatalf("calls=%d err=%s", calls, errb.String())
	}
}
