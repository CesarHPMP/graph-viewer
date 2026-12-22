package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CesarHPMP/graph-viewer/internal/audit"
	"github.com/CesarHPMP/graph-viewer/internal/casepkg"
)

// One tab is one case: its steps go to its own log, which each session
// continues as a new segment chained to the last.
func TestCaseLogsPerCaseAndChained(t *testing.T) {
	tempHome(t)
	a := &App{ctx: context.Background()}
	defer a.closeCaseLogs() // Windows can't remove a folder with a file still open
	a.LogStep("caseA", "add entity", map[string]any{"value": "only-in-A"})
	a.LogStep("caseB", "add entity", map[string]any{"value": "only-in-B"})
	res, err := a.MakePackage(PackageRequest{Case: "caseA", Name: "A", Graph: "{}"})
	if err != nil {
		t.Fatal(err)
	}
	if body := zipText(t, res.Path); !strings.Contains(body, "only-in-A") || strings.Contains(body, "only-in-B") {
		t.Error("case A's package must hold its own steps and none of case B's")
	}
	if op, err := casepkg.Open(context.Background(), res.Path, t.TempDir(), false); err != nil || !op.OK {
		t.Errorf("the package does not verify: %v %v", err, op.Problems)
	}
	// The app dies: no closing entry. The next session records that and links on.
	last := audit.Segments(caseDir("caseA"))[0]
	head, _, _ := audit.LastEntry(filepath.Join(last, audit.FileName))
	b := &App{}
	b.LogStep("caseA", "add entity", map[string]any{"value": "day two"})
	segs := audit.Segments(caseDir("caseA"))
	if len(segs) != 2 {
		t.Fatalf("want two segments, got %d", len(segs))
	}
	es, _ := audit.ReadEntries(filepath.Join(segs[1], audit.FileName))
	if d := es[0].Data; d["previous_final_hash"] != head || d["previous_closed"] != false || d["previous_segment"] != filepath.Base(last) {
		t.Errorf("second segment's link: %v", d)
	}
	b.closeCaseLogs()
	r, all, err := audit.CheckCase(context.Background(), caseDir("caseA"), false)
	if err != nil || !r.OK() || len(all) != r.Entries || !r.Closed {
		t.Fatalf("chain should verify: %v %+v", err, r.Problems)
	}
	// A removed segment breaks the chain. The first is still open (the app
	// "died"), which Windows won't let go, so remove the second of three.
	c := &App{}
	c.LogStep("caseA", "add entity", map[string]any{"value": "day three"})
	c.closeCaseLogs()
	if err := os.Rename(segs[1], filepath.Join(t.TempDir(), "gone")); err != nil {
		t.Fatal(err)
	}
	if r, _, _ := audit.CheckCase(context.Background(), caseDir("caseA"), false); r.OK() {
		t.Error("a removed segment went unnoticed")
	}
	if _, err := a.LogStep("../x", "add entity", nil); err == nil {
		t.Error("a case id that is a path was accepted")
	}
}

func segmentText(t *testing.T, id string) string {
	b, err := os.ReadFile(filepath.Join(audit.Segments(caseDir(id))[0], audit.FileName))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func zipText(t *testing.T, path string) string {
	z, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	var sb strings.Builder
	for _, f := range z.File {
		r, _ := f.Open()
		io.Copy(&sb, r)
		r.Close()
	}
	return sb.String()
}

// Imported files are not kept by the app: the originals are picked again, only
// those the case log holds go in, and the package names the ones left out.
func TestPackageImportedFiles(t *testing.T) {
	tempHome(t)
	a := &App{ctx: context.Background()}
	defer a.closeCaseLogs()
	sum := func(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
	for _, body := range []string{"picked rows", "missing rows"} {
		a.LogStep("caseA", "file opened", map[string]any{"name": "extrato.csv", "sha256": sum(body)})
	}
	pack := func(body string) (casepkg.Result, error) {
		return a.MakePackage(PackageRequest{Case: "caseA", Name: "A", Graph: "{}", Files: []string{base64.StdEncoding.EncodeToString([]byte(body))}})
	}
	if _, err := pack("another case's rows"); err == nil {
		t.Error("a file the case never opened was packaged")
	}
	res, err := pack("picked rows")
	if err != nil {
		t.Fatal(err)
	}
	body := zipText(t, res.Path)
	if !strings.Contains(body, "picked rows") || !strings.Contains(body, `NOT INCLUDED: imported file "extrato.csv", SHA-256 `+sum("missing rows")) {
		t.Error("the package must hold the picked file and name the missing one")
	}
	if op, err := casepkg.Open(context.Background(), res.Path, t.TempDir(), false); err != nil || !op.OK {
		t.Errorf("the package does not verify: %v %v", err, op.Problems)
	}
}

// tempHome points the home folder at a new temp dir on every OS: Windows reads USERPROFILE, not HOME.
func tempHome(t *testing.T) {
	d := t.TempDir()
	t.Setenv("HOME", d)
	t.Setenv("USERPROFILE", d)
}
