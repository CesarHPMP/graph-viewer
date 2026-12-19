package osint

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDelegation(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Query().Get("address") == "0x"+"11"+"00000000000000000000000000000000000022" {
			w.Write([]byte(`{"status":"1","result":[{"SourceCode":""}]}`))
			return
		}
		w.Write([]byte(`{"status":"1","result":[{"SourceCode":"contract W {}"}]}`))
	}))
	defer srv.Close()
	old := EtherscanAPI
	EtherscanAPI = srv.URL
	defer func() { EtherscanAPI = old }()
	r := &runner{sources: map[string]string{}, ctx: context.Background(), hc: srv.Client()}
	f := &Finding{}
	r.delegation(f, "0xef0100"+"11"+"00000000000000000000000000000000000022")
	d := f.Delegation
	if d == nil || d.To != "0x1100000000000000000000000000000000000022" || !d.Unverified || d.AsOf == "" || d.Sweeper != "" {
		t.Fatalf("got %+v", d)
	}
	r.delegation(&Finding{}, "0xEF0100"+"11"+"00000000000000000000000000000000000022")
	if calls != 1 {
		t.Errorf("source check not cached: %d calls", calls)
	}
	if r.delegation(f, "0xef0100"+"33"+"00000000000000000000000000000000000044"); f.Delegation == nil || f.Delegation.Unverified {
		t.Errorf("verified delegate: %+v", f.Delegation)
	}
	for _, code := range []string{"0x", "0x6080604052", "0xef010011"} {
		g := &Finding{}
		if r.delegation(g, code); g.Delegation != nil {
			t.Errorf("%s read as a delegation", code)
		}
	}
	f = &Finding{Delegation: d}
	(&runner{}).flag(f)
	if !f.Notable() || f.Flags[0] != "DELEGATED" {
		t.Errorf("flags: %v", f.Flags)
	}
	r.sources["5500000000000000000000000000000000000066"] = "unknown" // a failed check, cached
	f = &Finding{}
	r.delegation(f, "0xef0100"+"55"+"00000000000000000000000000000000000066")
	if f.Delegation.Unverified || len(f.Errors) != 1 || calls != 2 {
		t.Errorf("failed check: %+v, %v, %d calls", f.Delegation, f.Errors, calls)
	}
}
