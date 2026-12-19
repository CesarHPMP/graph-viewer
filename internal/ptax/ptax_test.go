package ptax

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRates(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("@dataInicial") != "'02-05-2024'" || r.URL.Query().Get("@dataFinalCotacao") != "'02-17-2024'" {
			t.Errorf("query %s", r.URL.RawQuery)
		}
		w.Write([]byte(`{"value":[{"cotacaoVenda":4.9723,"dataHoraCotacao":"2024-02-14 16:08:18.894"},{"cotacaoVenda":4.9761,"dataHoraCotacao":"2024-02-16 15:17:16.154"}]}`))
	}))
	defer srv.Close()
	API = srv.URL
	rs, err := Rates(context.Background(), nil, []string{"2024-02-17", "2024-02-15"})
	// A Saturday takes Friday's bulletin; a day with none takes the last before it.
	if err != nil || len(rs) != 2 || rs[0].Sell != 4.9761 || rs[1].Sell != 4.9723 || rs[1].Bulletin != "2024-02-14 16:08:18.894" {
		t.Fatalf("%+v %v", rs, err)
	}
}
