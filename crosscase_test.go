package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCrossCaseLookup(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	other := t.TempDir()
	os.MkdirAll(filepath.Join(other, "run"), 0o755)
	os.WriteFile(filepath.Join(other, "run", "n.csv"), []byte("address,role\n0xAbC,PATH\n0xhub,HUB_TERMINAL\n"), 0o644)
	os.WriteFile(filepath.Join(other, "e.csv"), []byte("from,to\n0xabc,0xdef\n"), 0o644)
	a := &App{}
	if got := a.CrossCaseLookup([]string{"0xabc"}); len(got) != 0 {
		t.Fatalf("off by default, got %v", got)
	}
	os.MkdirAll(filepath.Dir(crossCasePath()), 0o755)
	a.saveCrossCase(crossCase{Folders: []string{other}}, "cross-case folder added", other)
	got := a.CrossCaseLookup([]string{"0xabc", "0xhub", "0xdef"})
	if len(got) != 1 || len(got["0xabc"]) != 1 || got["0xabc"][0].File != filepath.Join(other, "run", "n.csv") {
		t.Errorf("want only 0xabc, from the nodes CSV: %v", got)
	}
	if fs, _ := a.CrossCaseRemove(other); len(fs) != 0 {
		t.Errorf("not removed: %v", fs)
	}
}
