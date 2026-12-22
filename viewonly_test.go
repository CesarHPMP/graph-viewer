package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/CesarHPMP/graph-viewer/internal/tags"
	"github.com/CesarHPMP/graph-viewer/internal/watch"
)

// A locked view-only session refuses every change in the backend too.
func TestWriteTextFileStaysInRuns(t *testing.T) {
	tempHome(t)
	a := &App{}
	defer a.closeCaseLogs() // Windows can't remove a folder with a file still open
	runs, _ := a.RunsDir()
	if err := a.WriteTextFile(filepath.Join(runs, "eth-1", "labels.csv"), "x"); err != nil {
		t.Errorf("inside the runs folder: %v", err)
	}
	for _, p := range []string{filepath.Join(runs, "..", "evil.csv"), "/tmp/evil.csv", "relative.csv"} {
		if a.WriteTextFile(p, "x") == nil {
			t.Errorf("%s was written", p)
		}
	}
}

func TestViewOnlyBackend(t *testing.T) {
	a := &App{viewOnly: true}
	p := filepath.Join(t.TempDir(), "x.txt")
	_, e1 := a.WatchAdd("c1", "0xabc", "")
	_, e2 := a.CrossCaseRemove("c1", "x")
	_, e3 := a.TagsImport("c1", "x", "")
	_, e4 := a.MakePackage(PackageRequest{})
	_, e5 := a.StampLog("x", true, "")
	_, e6 := a.TagsWrite("c1", tags.Header{}, nil)
	for i, err := range []error{a.WriteTextFile(p, "x"), a.StartCrawl("eth", nil, ""), a.WatchNotify(watch.Notify{}), e1, e2, e3, e4, e5, e6} {
		if err == nil {
			t.Errorf("call %d went through in view-only", i)
		}
	}
	if _, err := os.Stat(p); err == nil {
		t.Error("a file was written in view-only")
	}
}
