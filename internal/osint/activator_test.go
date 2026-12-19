package osint

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/CesarHPMP/graph-viewer/internal/tron"
)

func TestActivator(t *testing.T) {
	funder, busy := "41"+strings.Repeat("a", 40), "41"+strings.Repeat("b", 40)
	tx := func(typ, owner string) string {
		return fmt.Sprintf(`{"txID":"t-%s","block_timestamp":1600000000000,"raw_data":{"contract":[{"type":"%s","parameter":{"value":{"owner_address":"%s"}}}]}}`, owner[2:4], typ, owner)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/TNew/transactions"):
			w.Write([]byte(`{"data":[` + tx("TriggerSmartContract", busy) + `,` + tx("TransferContract", funder) + `]}`))
		case strings.HasSuffix(r.URL.Path, "/TFromBusy/transactions"):
			w.Write([]byte(`{"data":[` + tx("TransferContract", busy) + `]}`))
		case strings.Contains(r.URL.Path, tron.FromHex(busy)):
			w.Write([]byte(`{"data":[` + strings.TrimSuffix(strings.Repeat(tx("TransferContract", busy)+",", 200), ",") + `]}`))
		default:
			w.Write([]byte(`{"data":[]}`))
		}
	}))
	defer srv.Close()
	old := TronGridAPI
	TronGridAPI = srv.URL
	defer func() { TronGridAPI = old }()
	r := &runner{busyFunders: map[string]bool{}, hubs: map[string]bool{}, ctx: context.Background(), hc: srv.Client()}
	f := &Finding{Address: "TNew"}
	if err := r.activator(f); err != nil || f.Activator == nil || f.Activator.Address != tron.FromHex(funder) || f.Activator.Tx != "t-aa" {
		t.Fatalf("got %+v, %v", f.Activator, err)
	}
	g := &Finding{Address: "TFromBusy"}
	if r.activator(g); g.Activator != nil {
		t.Errorf("a funder with 200 outgoing transactions counted: %+v", g.Activator)
	}
	r.hubs[tron.FromHex(funder)] = true
	h := &Finding{Address: "TNew"}
	if r.activator(h); h.Activator != nil {
		t.Errorf("a hub counted: %+v", h.Activator)
	}
}
