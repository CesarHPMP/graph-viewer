package casepkg

import (
	"archive/zip"
	"context"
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
