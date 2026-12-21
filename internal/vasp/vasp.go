// Package vasp reads the Banco Central do Brasil's two published lists of
// virtual-asset service providers (Res. BCB 520): institutions authorised
// under art. 22 and companies that applied under art. 88. They feed a page
// on bcb.gov.br and are not a documented open-data service, so any answer
// not in the expected shape is an error, never an empty list. Entries are
// matched only by the 8-digit CNPJ root.
package vasp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/CesarHPMP/graph-viewer/internal/crawl"
)

// API is where both lists are served.
var API = "https://www.bcb.gov.br/api/servico/sitebcb/"

// Entry is one listing of a company.
type Entry struct {
	List  string `json:"list"`  // "art. 22" or "art. 88"
	Title string `json:"title"` // the company's name as listed
	Kind  string `json:"kind"`  // Modalidade or TipoAtuacao
	Phase string `json:"phase"` // Fase (art. 88 only)
}

// Lists holds both lists by CNPJ root, with how many entries each had.
type Lists struct {
	ByRoot map[string][]Entry `json:"-"`
	Counts map[string]int     `json:"counts"`
}

var nonDigits = regexp.MustCompile(`\D`)

// Root is a CNPJ's 8-digit root, from the full 14 digits or the root in any
// punctuation; "" when it has neither length.
func Root(cnpj string) string {
	d := nonDigits.ReplaceAllString(cnpj, "")
	if len(d) == 14 {
		d = d[:8]
	}
	if len(d) > 8 || len(d) < 7 { // a lost leading zero leaves 7
		return ""
	}
	return fmt.Sprintf("%08s", d)
}

// Masked hides the middle of an 11-digit number, which may be a CPF.
func Masked(s string) string {
	d := nonDigits.ReplaceAllString(s, "")
	if len(d) != 11 {
		return s
	}
	return "***." + d[3:6] + "." + d[6:9] + "-**"
}

// Fetch reads both lists through rt (an audit transport keeps them as
// evidence). It fails if either list is missing, malformed or empty.
func Fetch(ctx context.Context, rt http.RoundTripper) (Lists, error) {
	l := Lists{ByRoot: map[string][]Entry{}, Counts: map[string]int{}}
	for _, src := range []struct{ path, list string }{{"ifs-autorizadas-ativos-virtuais", "art. 22"}, {"SPSVAs_autorizacao", "art. 88"}} {
		body, status, err := crawl.Fetch(ctx, &http.Client{Transport: rt, Timeout: time.Minute}, func() (*http.Request, error) {
			return http.NewRequestWithContext(ctx, "GET", API+src.path, nil)
		}, nil, nil, crawl.Log{Out: io.Discard, Err: io.Discard})
		if err == nil && status != 200 {
			err = fmt.Errorf("HTTP %d", status)
		}
		var d struct {
			Items []struct{ CNPJ, Title, Modalidade, TipoAtuacao, Fase string } `json:"conteudo"`
		}
		if err == nil {
			err = json.Unmarshal(body, &d)
		}
		if err == nil && len(d.Items) == 0 {
			err = fmt.Errorf("no entries")
		}
		if err != nil {
			return l, fmt.Errorf("BCB %s list: %w", src.list, err)
		}
		for _, x := range d.Items {
			r := Root(x.CNPJ)
			if r == "" || x.Title == "" {
				return l, fmt.Errorf("BCB %s list: unexpected entry %q", src.list, x.CNPJ)
			}
			l.ByRoot[r] = append(l.ByRoot[r], Entry{src.list, strings.TrimSpace(x.Title), x.Modalidade + x.TipoAtuacao, x.Fase})
		}
		l.Counts[src.list] = len(d.Items)
	}
	return l, nil
}
