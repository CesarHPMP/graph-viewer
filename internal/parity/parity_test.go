// Package parity checks that the Go crawlers write exactly what the original
// Python crawlers wrote (testdata/golden, made by scripts/parity.py) for the
// same made-up chains: CSVs and log output, byte for byte, except that Go
// writes amounts as exact decimals where Python rounded them to a float
// (0.700123456789012345 for Python's 0.7001234567890123): such cells count
// as equal when they are the same float.
package parity

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/CesarHPMP/graph-viewer/internal/btc"
	"github.com/CesarHPMP/graph-viewer/internal/cli"
	"github.com/CesarHPMP/graph-viewer/internal/eth"
	"github.com/CesarHPMP/graph-viewer/internal/mockchain"
)

func TestMatchesPython(t *testing.T) {
	td, _ := filepath.Abs("../../testdata")
	btcSrv := httptest.NewServer(mockchain.NewBTC())
	defer btcSrv.Close()
	ethSrv := httptest.NewServer(mockchain.NewETH())
	defer ethSrv.Close()
	btc.APIBase, eth.APIBase = btcSrv.URL+"/api", ethSrv.URL+"/v2/api"

	spec, err := os.ReadFile(filepath.Join(td, "scenarios.txt"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("btc-1"))
	root := t.TempDir()
	wd, _ := os.Getwd()
	defer os.Chdir(wd)

	for _, line := range strings.Split(string(spec), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		p := strings.Split(line, "|")
		name, chain := strings.TrimSpace(p[0]), strings.TrimSpace(p[1])
		args := strings.Fields(strings.ReplaceAll(p[2], "BTC_SEED_TX", hex.EncodeToString(sum[:])))
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(root, name)
			os.MkdirAll(dir, 0o755)
			for _, f := range []string{"labels_btc.csv", "labels_eth.csv"} {
				b, _ := os.ReadFile(filepath.Join(td, f))
				os.WriteFile(filepath.Join(dir, f), b, 0o644)
			}
			t.Chdir(dir) // back out before TempDir is removed, which Windows needs
			var out, errb bytes.Buffer
			code := cli.Main("test", append([]string{chain}, args...), &out, &errb)
			if code != 0 {
				t.Fatalf("exit %d: %s", code, errb.String())
			}
			os.WriteFile("stdout.txt", out.Bytes(), 0o644)
			os.WriteFile("stderr.txt", errb.Bytes(), 0o644)
			golden := filepath.Join(td, "golden", name)
			entries, err := os.ReadDir(golden)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range entries {
				want, _ := os.ReadFile(filepath.Join(golden, e.Name()))
				got, err := os.ReadFile(filepath.Join(dir, e.Name()))
				if err != nil {
					t.Errorf("%s: not written", e.Name())
					continue
				}
				if !bytes.Equal(got, want) && !sameButExact(want, got) {
					t.Errorf("%s differs from Python:\n%s", e.Name(), firstDiff(want, got))
				}
			}
		})
	}
}

// sameButExact says two CSVs differ only in cells that hold the same float.
func sameButExact(want, got []byte) bool {
	w, g := strings.Split(string(want), "\n"), strings.Split(string(got), "\n")
	if len(w) != len(g) {
		return false
	}
	for i := range w {
		a, b := strings.Split(w[i], ","), strings.Split(g[i], ",")
		if len(a) != len(b) {
			return false
		}
		for j := range a {
			x, errA := strconv.ParseFloat(a[j], 64)
			y, errB := strconv.ParseFloat(b[j], 64)
			if a[j] != b[j] && (errA != nil || errB != nil || x != y) {
				return false
			}
		}
	}
	return true
}

func firstDiff(want, got []byte) string {
	w, g := strings.Split(string(want), "\n"), strings.Split(string(got), "\n")
	for i := 0; i < len(w) || i < len(g); i++ {
		var a, b string
		if i < len(w) {
			a = w[i]
		}
		if i < len(g) {
			b = g[i]
		}
		if a != b {
			return "line " + itoa(i+1) + "\n  python: " + a + "\n  go:     " + b
		}
	}
	return "(lengths differ)"
}

func itoa(n int) string { return strconv.Itoa(n) }
