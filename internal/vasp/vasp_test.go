package vasp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func serve(t *testing.T, art22, art88 string) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ifs-autorizadas-ativos-virtuais" {
			w.Write([]byte(art22))
		} else {
			w.Write([]byte(art88))
		}
	}))
	t.Cleanup(srv.Close)
	API = srv.URL + "/"
}

func TestFetch(t *testing.T) {
	serve(t, `{"conteudo":[{"CNPJ":"39695312","Title":"Exch DTVM","TipoAtuacao":"Intermediação"},{"CNPJ":"00000000","Title":"Banco","TipoAtuacao":"Custódia"}]}`,
		`{"conteudo":[{"CNPJ":"39.695.312","Title":"Exch S.A.","Modalidade":"Corretora","Fase":"Em exame"}]}`)
	l, err := Fetch(context.Background(), nil)
	// The dotted and the bare root are the same company; so is the full CNPJ.
	if err != nil || len(l.ByRoot[Root("39.695.312/0001-10")]) != 2 || l.Counts["art. 22"] != 2 || l.Counts["art. 88"] != 1 {
		t.Fatalf("%+v %v", l, err)
	}
	if Root("191") != "" || Root("0000000") != "00000000" || Root("12.345.678/0001-90") != "12345678" {
		t.Error("Root")
	}
	// A changed shape or an empty list is an error, never "not listed".
	for _, bad := range []string{`{"items":[{"CNPJ":"1"}]}`, `{"conteudo":[]}`, `<html>`, `{"conteudo":[{"cnpj_raiz":"39695312"}]}`} {
		serve(t, bad, `{"conteudo":[{"CNPJ":"39.695.312","Title":"X"}]}`)
		if _, err := Fetch(context.Background(), nil); err == nil {
			t.Errorf("%s gave no error", bad)
		}
	}
}
