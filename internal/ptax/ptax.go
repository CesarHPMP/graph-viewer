// Package ptax reads the Banco Central do Brasil's PTAX dollar rate, to give
// a US dollar stablecoin transfer its value in reais on the day it happened.
package ptax

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/CesarHPMP/graph-viewer/internal/crawl"
)

// API is the BCB open-data PTAX service.
var API = "https://olinda.bcb.gov.br/olinda/servico/PTAX/versao/v1/odata"

// Rate is the PTAX selling rate that applies to a day: that day's closing
// bulletin, or on a weekend or holiday the last one before it.
type Rate struct {
	Day      string  `json:"day"`      // YYYY-MM-DD asked for
	Bulletin string  `json:"bulletin"` // date and time of the bulletin used
	Sell     float64 `json:"sell"`     // reais per dollar (cotacaoVenda)
}

// Rates looks up the rate for each day (YYYY-MM-DD) with one request for the
// whole span, through rt (an audit transport keeps the answer as evidence).
func Rates(ctx context.Context, rt http.RoundTripper, days []string) ([]Rate, error) {
	if len(days) == 0 {
		return nil, nil
	}
	first, err := time.Parse(time.DateOnly, slices.Min(days))
	if err != nil {
		return nil, err
	}
	last, err := time.Parse(time.DateOnly, slices.Max(days))
	if err != nil {
		return nil, err
	}
	q := url.Values{"@dataInicial": {first.AddDate(0, 0, -10).Format("'01-02-2006'")},
		"@dataFinalCotacao": {last.Format("'01-02-2006'")}, "$format": {"json"}}
	body, status, err := crawl.Fetch(ctx, &http.Client{Transport: rt, Timeout: time.Minute}, func() (*http.Request, error) {
		return http.NewRequestWithContext(ctx, "GET", API+"/CotacaoDolarPeriodo(dataInicial=@dataInicial,dataFinalCotacao=@dataFinalCotacao)?"+q.Encode(), nil)
	}, nil, nil, crawl.Log{Out: io.Discard, Err: io.Discard})
	if err != nil {
		return nil, err
	}
	var d struct {
		Value []struct {
			Sell float64 `json:"cotacaoVenda"`
			When string  `json:"dataHoraCotacao"`
		} `json:"value"`
	}
	if status != 200 {
		return nil, fmt.Errorf("PTAX: HTTP %d", status)
	}
	if err := json.Unmarshal(body, &d); err != nil {
		return nil, fmt.Errorf("PTAX: %w", err)
	}
	var out []Rate
	for _, day := range days {
		r := Rate{Day: day}
		for _, v := range d.Value { // the latest bulletin on or before day
			if len(v.When) >= 10 && v.When[:10] <= day && v.When > r.Bulletin {
				r.Bulletin, r.Sell = v.When, v.Sell
			}
		}
		if r.Sell > 0 {
			out = append(out, r)
		}
	}
	return out, nil
}
