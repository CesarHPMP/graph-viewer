package audit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A well-chained log can still carry a nonsense hash; Verify must report it,
// not panic.
func TestVerifyShortHash(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "out.csv"), []byte("a"), 0o644)
	l, err := Create(dir, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	l.Add("output", map[string]any{"path": "out.csv", "sha256": "ab"})
	l.Close(nil)
	r, err := Verify(dir)
	if err != nil || r.OK() {
		t.Fatalf("want a problem, got %+v, %v", r.Problems, err)
	}
}

// An entry that can't be written fails the run when the log is closed.
func TestLostEntry(t *testing.T) {
	l, err := Create(t.TempDir(), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	l.f.Close() // the disk goes away
	if _, err := l.Add("log", map[string]any{"text": "x"}); err == nil {
		t.Fatal("a failed write was not reported")
	}
	if _, err := l.Writer("log", &strings.Builder{}).Write([]byte("line\n")); err == nil {
		t.Error("the line writer hid a failed write")
	}
	if _, err := l.Close(nil); err == nil || !strings.Contains(err.Error(), "could not be written") {
		t.Errorf("Close: %v", err)
	}
}
