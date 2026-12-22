package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CesarHPMP/graph-viewer/internal/audit"
)

func TestCrossCaseLookup(t *testing.T) {
	tempHome(t)
	other := t.TempDir()
	os.MkdirAll(filepath.Join(other, "run"), 0o755)
	os.WriteFile(filepath.Join(other, "run", "n.csv"), []byte("address,role\n0xAbC,PATH\n0xhub,HUB_TERMINAL\n"), 0o644)
	os.WriteFile(filepath.Join(other, "e.csv"), []byte("from,to\n0xabc,0xdef\n"), 0o644)
	a := &App{}
	defer a.closeCaseLogs() // Windows can't remove a folder with a file still open
	if got := a.CrossCaseLookup("c1", []string{"0xabc"}, nil, nil); len(got) != 0 {
		t.Fatalf("off by default, got %v", got)
	}
	os.MkdirAll(filepath.Dir(crossCasePath()), 0o755)
	a.saveCrossCase("c1", crossCase{Folders: []string{other}}, "cross-case folder added")
	got := a.CrossCaseLookup("c1", []string{"0xabc", "0xhub", "0xdef"}, nil, nil)
	if len(got) != 1 || len(got["0xabc"]) != 1 || got["0xabc"][0].File != filepath.Join(other, "run", "n.csv") {
		t.Errorf("want only 0xabc, from the nodes CSV: %v", got)
	}
	if got := a.CrossCaseLookup("c1", []string{"0xabc"}, []string{filepath.Join(other, "run")}, nil); len(got) != 0 {
		t.Errorf("a file this graph came from counted: %v", got)
	}
	sum, _, _ := audit.HashFile(filepath.Join(other, "run", "n.csv"))
	if got := a.CrossCaseLookup("c1", []string{"0xabc"}, nil, []string{sum}); len(got) != 0 {
		t.Errorf("a file opened in this graph counted: %v", got)
	}
	b, _ := os.ReadFile(filepath.Join(audit.Segments(caseDir("c1"))[0], "audit.jsonl"))
	if strings.Contains(string(b), other) {
		t.Error("the case log names another case's folder")
	}
	if fs, _ := a.CrossCaseRemove("c1", other); len(fs) != 0 {
		t.Errorf("not removed: %v", fs)
	}
}
