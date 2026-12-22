package casepkg

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CesarHPMP/graph-viewer/internal/audit"
)

func run(t *testing.T, dir string) {
	os.MkdirAll(dir, 0o755)
	out := filepath.Join(dir, "edges.csv")
	os.WriteFile(out, []byte("a,b\n"), 0o644)
	l, err := audit.Create(dir, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	l.Add("start", map[string]any{"tool": "t"})
	l.File("output", "edges", out)
	l.Close(map[string]any{"status": "finished"})
}

func TestBuildOpenTamper(t *testing.T) {
	tmp := t.TempDir()
	runDir := filepath.Join(tmp, "runs", "eth-1")
	run(t, runDir)
	res, err := Build(context.Background(), filepath.Join(tmp, "out"), Input{Name: "IP 12/2026", Graph: []byte(`{"nodes":[]}`), Logs: []string{runDir}, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Files < 4 || len(res.Folders) != 1 {
		t.Fatalf("result %+v", res)
	}
	if !IsPackage(res.Path) {
		t.Fatal("not recognised as a package")
	}
	// The original run folder can go: the copy inside the package is enough.
	os.RemoveAll(filepath.Join(tmp, "runs"))
	o, err := Open(context.Background(), res.Path, filepath.Join(tmp, "open"), false)
	if err != nil || !o.OK {
		t.Fatalf("open: %v %+v", err, o.Problems)
	}
	if b, _ := os.ReadFile(o.Graph); string(b) != `{"nodes":[]}` {
		t.Fatalf("graph %q", b)
	}

	// A reviewer signs off: a new package, the original untouched.
	before, _, _ := audit.HashFile(res.Path)
	if _, err := Sign(context.Background(), o, SignOff{Reviewer: "Perito B", Verdict: "remarks"}, tmp); err == nil {
		t.Fatal("remarks without text accepted")
	}
	sg, err := Sign(context.Background(), o, SignOff{Reviewer: "Perito B", Verdict: "approved", Version: "test"}, filepath.Join(tmp, "signed"))
	if err != nil {
		t.Fatal(err)
	}
	if after, _, _ := audit.HashFile(res.Path); after != before {
		t.Fatal("original package changed")
	}
	o2, err := Open(context.Background(), sg.Path, filepath.Join(tmp, "open3"), false)
	if err != nil || !o2.OK || len(o2.Reviews) != 1 || o2.Reviews[0].Reviewer != "Perito B" || o2.Reviews[0].Verdict != "approved" || !o2.Reviews[0].Intact || o2.Reviews[0].Reviewed != o.SHA256 {
		t.Fatalf("signed package: %v %+v %+v", err, o2.Problems, o2.Reviews)
	}
	// A file slipped in that the package log doesn't list is caught.
	os.WriteFile(filepath.Join(o2.Dir, "case", "extra.txt"), []byte("x"), 0o644)
	extra := filepath.Join(tmp, "extra.zip")
	if err := zipDir(o2.Dir, o2.Prefix, extra); err != nil {
		t.Fatal(err)
	}
	o3, _ := Open(context.Background(), extra, filepath.Join(tmp, "open4"), false)
	if o3.OK || !strings.Contains(strings.Join(o3.Problems, " "), "extra.txt") {
		t.Fatalf("added file not caught: %+v", o3.Problems)
	}

	// Change one file inside the zip: the package log catches it.
	bad := filepath.Join(tmp, "bad.zip")
	zr, _ := zip.OpenReader(res.Path)
	f, _ := os.Create(bad)
	zw := zip.NewWriter(f)
	for _, e := range zr.File {
		w, _ := zw.Create(e.Name)
		rc, _ := e.Open()
		if strings.HasSuffix(e.Name, "case/graph.json") {
			io.WriteString(w, `{"nodes":[{"id":"x"}]}`)
		} else {
			io.Copy(w, rc)
		}
		rc.Close()
	}
	zw.Close()
	f.Close()
	zr.Close()
	o, err = Open(context.Background(), bad, filepath.Join(tmp, "open2"), false)
	if err != nil {
		t.Fatal(err)
	}
	if o.OK || len(o.Problems) == 0 || !strings.Contains(strings.Join(o.Problems, " "), "graph.json") {
		t.Fatalf("change not caught: %+v", o.Problems)
	}
}

// Two dots in a name are no path trick: the file is unpacked and the package
// verifies. A real one is still never written outside the folder.
func TestOpenDotsInNames(t *testing.T) {
	tmp := t.TempDir()
	data := []byte("a,b\n")
	res, err := Build(context.Background(), filepath.Join(tmp, "out"), Input{Name: "c", Graph: []byte("{}"), Version: "test",
		Imported: []Imported{{Name: "extrato..final.csv", SHA256: fmt.Sprintf("%x", sha256.Sum256(data)), Data: data}}})
	if err != nil {
		t.Fatal(err)
	}
	o, err := Open(context.Background(), res.Path, filepath.Join(tmp, "open"), false)
	if err != nil || !o.OK {
		t.Fatalf("an honest package failed: %v %v", err, o.Problems)
	}
	trick := filepath.Join(tmp, "trick.zip")
	f, _ := os.Create(trick)
	zw := zip.NewWriter(f)
	for _, name := range []string{Marker, "../../evil.txt", "case/../../../evil.txt", "/evil.txt"} {
		w, _ := zw.Create("p/" + name)
		w.Write([]byte("x"))
	}
	zw.Close()
	f.Close()
	Open(context.Background(), trick, filepath.Join(tmp, "in", "side"), false)
	filepath.WalkDir(tmp, func(p string, _ os.DirEntry, _ error) error {
		if rel, _ := filepath.Rel(filepath.Join(tmp, "in", "side"), p); filepath.Base(p) == "evil.txt" && !filepath.IsLocal(rel) {
			t.Error("written outside the folder: " + p)
		}
		return nil
	})
}
