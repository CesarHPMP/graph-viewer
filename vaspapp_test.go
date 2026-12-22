package main

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/CesarHPMP/graph-viewer/internal/vasp"
)

// A lookup belongs to the case it started in, even if another tab is opened
// before the answer comes: B's log and package must not carry A's run.
func TestSlowStepStaysInItsCase(t *testing.T) {
	tempHome(t)
	a := &App{}
	defer a.closeCaseLogs()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.LogStep("caseB", "tab switched", nil)
		w.Write([]byte(`{"conteudo":[{"CNPJ":"39.695.312"}]}`))
	}))
	defer srv.Close()
	vasp.API = srv.URL + "/"
	run := a.BCBLists("caseA", []string{"39695312"})["run_folder"].(string)
	for id, want := range map[string]int{"caseA": 1, "caseB": 0} {
		if es, _ := a.CaseSteps(id, []string{"bcb lists"}); len(es) != want {
			t.Errorf("%s has %d lookups, want %d", id, len(es), want)
		}
		if got := slices.Contains(runFolders(caseDir(id)), run); got != (want == 1) {
			t.Errorf("%s's package holds the run folder: %v", id, got)
		}
	}
}

func TestBCBLists(t *testing.T) {
	tempHome(t)
	body := `{"conteudo":[{"CNPJ":"39.695.312","Title":"Exch S.A.","Modalidade":"Corretora","Fase":"Em exame"}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) }))
	defer srv.Close()
	vasp.API = srv.URL + "/"
	a := &App{}
	defer a.closeCaseLogs() // Windows can't remove a folder with a file still open
	r := a.BCBLists("c1", []string{"39695312000110", "12.345.678/0001-90", "123.456.789-09", "1234567890123"})
	found, _ := r["results"].(map[string][]vasp.Entry)
	if len(found["39695312"]) != 2 || found["12345678"] == nil || len(found["12345678"]) != 0 || r["inconclusive"] != nil {
		t.Fatalf("%+v", r)
	}
	if u := r["unrecognised"].([]string); strings.Join(u, " ") != "***.456.789-** 1234567890123" {
		t.Errorf("a CNPJ with no root must be listed, a possible CPF masked: %q", u)
	}
	body = `{"conteudo":[]}`
	if r := a.BCBLists("c1", []string{"39695312"}); r["inconclusive"] != true || r["results"] != nil {
		t.Errorf("an empty list must be inconclusive: %+v", r)
	}
	if b := segmentText(t, "c1"); !strings.Contains(b, `"inconclusive":true`) {
		t.Error("the inconclusive lookup is not in the case log")
	}
}
