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
			w.Write([]byte(`{"entity":null,"labels":[]}`))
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
