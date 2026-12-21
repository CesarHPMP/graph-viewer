package tags

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

type toServer struct{ url string }

func (t toServer) RoundTrip(r *http.Request) (*http.Response, error) {
	r2 := r.Clone(r.Context())
	r2.URL.Scheme, r2.URL.Host = "http", strings.TrimPrefix(t.url, "http://")
	return http.DefaultTransport.RoundTrip(r2)
}

func TestOpenSanctionsPacks(t *testing.T) {
	ftm := `{"id":"w1","caption":"0xAbC0000000000000000000000000000000000001","schema":"CryptoWallet","first_seen":"2024-07-26T08:23:28","properties":{"holder":["o1"],"publicKey":["0xAbC0000000000000000000000000000000000001"],"currency":["Ethereum"]}}
{"id":"o1","caption":"Lazarus Group","schema":"Organization","properties":{}}
{"id":"s1","schema":"Sanction","properties":{"entity":["w1"],"startDate":["2025-04-29"],"authorityId":["FO 43/25"],"endDate":["2026-01-01"]}}
`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(ftm)) }))
	defer srv.Close()
	dir := t.TempDir()
	ps, err := UpdateOpenSanctions(t.Context(), dir, toServer{srv.URL}, time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC))
	if err != nil || len(ps) != len(OpenSanctionsLists) {
		t.Fatalf("packs %v, err %v", ps, err)
	}
	l, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	ts := l.Lookup("0xabc0000000000000000000000000000000000001")
	if len(ts) != 2 || ts[0].Category != "sanction" || !strings.HasPrefix(ts[0].Label, "Listado por ") || !strings.HasSuffix(ts[0].Label, " em 2025-04-29 (FO 43/25), encerrado em 2026-01-01: Lazarus Group") {
		t.Fatalf("tags %+v", ts)
	}
	if b, _ := os.ReadFile(ps[0].File); !strings.Contains(string(b), "CC BY-NC 4.0") {
		t.Fatal("the pack doesn't state its licence")
	}
}
