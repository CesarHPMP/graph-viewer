package parity

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CesarHPMP/graph-viewer/internal/audit"
	"github.com/CesarHPMP/graph-viewer/internal/btc"
	"github.com/CesarHPMP/graph-viewer/internal/cli"
	"github.com/CesarHPMP/graph-viewer/internal/eth"
	"github.com/CesarHPMP/graph-viewer/internal/mockchain"
)

// A crawl with --audit writes the same CSVs as one without, plus a log that
// verifies, records every API call, keeps no secret, and catches tampering.
func TestAuditLog(t *testing.T) {
	btcSrv := httptest.NewServer(mockchain.NewBTC())
	defer btcSrv.Close()
	ethSrv := httptest.NewServer(mockchain.NewETH())
	defer ethSrv.Close()
	btc.APIBase, eth.APIBase = btcSrv.URL+"/api", ethSrv.URL+"/v2/api"
	wd, _ := os.Getwd()
	defer os.Chdir(wd)
	const key = "SECRETKEY123"

	for _, c := range []struct{ chain, seed string }{{"eth", mockchain.ESeed}, {"btc", mockchain.BSeed}} {
		t.Run(c.chain, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir) // back out before TempDir is removed, which Windows needs
			base := []string{c.chain, "--seed", c.seed, "--depth", "2", "--rate-sleep", "0"}
			if c.chain == "eth" {
				base = append(base, "--api-key", key)
			}
			run := func(extra ...string) (string, string) {
				var out, errb bytes.Buffer
				if code := cli.Main("t", append(append([]string{}, base...), extra...), &out, &errb); code != 0 {
					t.Fatalf("exit %d: %s", code, errb.String())
				}
				return out.String(), errb.String()
			}
			out1, _ := run("--out", "plain.csv", "--nodes-out", "plain_n.csv")
			out2, err2 := run("--out", "aud.csv", "--nodes-out", "aud_n.csv", "--audit", "case")
			for _, pair := range [][2]string{{"plain.csv", "aud.csv"}, {"plain_n.csv", "aud_n.csv"}} {
				a, _ := os.ReadFile(pair[0])
				b, _ := os.ReadFile(pair[1])
				if !bytes.Equal(a, b) {
					t.Errorf("%s differs from %s: the audit log changed the results", pair[1], pair[0])
				}
			}
			if strings.ReplaceAll(out1, "plain", "aud") != out2 {
				t.Errorf("stdout changed with --audit")
			}
			if !strings.Contains(err2, "[audit] final hash: ") {
				t.Errorf("no final hash printed: %q", err2)
			}

			r, err := audit.Verify("case")
			if err != nil || !r.OK() || !r.Closed {
				t.Fatalf("fresh log does not verify: %+v %v", r, err)
			}
			if r.Responses == 0 || r.Evidence != r.Responses || r.Files < 2 {
				t.Errorf("expected every response kept and both outputs hashed: %+v", r)
			}
			logBytes, _ := os.ReadFile(filepath.Join("case", audit.FileName))
			if c.chain == "eth" && bytes.Contains(logBytes, []byte(key)) {
				t.Error("the API key was written to the audit log")
			}
			kinds := map[string]int{}
			for _, ln := range bytes.Split(bytes.TrimSpace(logBytes), []byte("\n")) {
				var e audit.Entry
				json.Unmarshal(ln, &e)
				kinds[e.Kind]++
			}
			if kinds["start"] != 1 || kinds["end"] != 1 || kinds["request"] != kinds["response"] || kinds["out"] == 0 || kinds["output"] < 2 {
				t.Errorf("unexpected entry kinds: %v", kinds)
			}

			// Tampering: each of these must be caught.
			lines := bytes.Split(bytes.TrimSpace(logBytes), []byte("\n"))
			tamper := map[string]func() []byte{
				"edit a line": func() []byte {
					l := append([][]byte{}, lines...)
					l[3] = bytes.Replace(l[3], []byte(`"kind":"`), []byte(`"kind":"x`), 1)
					return bytes.Join(l, []byte("\n"))
				},
				"remove a line": func() []byte {
					l := append(append([][]byte{}, lines[:4]...), lines[5:]...)
					return bytes.Join(l, []byte("\n"))
				},
				"swap two lines": func() []byte {
					l := append([][]byte{}, lines...)
					l[4], l[5] = l[5], l[4]
					return bytes.Join(l, []byte("\n"))
				},
			}
			for name, f := range tamper {
				d := filepath.Join(dir, "t-"+strings.ReplaceAll(name, " ", "-"))
				os.MkdirAll(d, 0o755)
				os.WriteFile(filepath.Join(d, audit.FileName), f(), 0o644)
				os.Symlink(filepath.Join(dir, "case", "evidence"), filepath.Join(d, "evidence"))
				if r, _ := audit.Verify(d); r.OK() {
					t.Errorf("%s: not detected", name)
				}
			}
			// An output CSV edited after the run.
			os.WriteFile("aud.csv", append(mustRead(t, "aud.csv"), []byte("x\n")...), 0o644)
			if r, _ := audit.Verify("case"); r.OK() {
				t.Error("edited output file: not detected")
			}
			// A kept response replaced.
			ev, _ := filepath.Glob(filepath.Join("case", "evidence", "*.gz"))
			if len(ev) == 0 {
				t.Fatal("no evidence kept")
			}
			other, _ := os.ReadFile(ev[len(ev)-1])
			if len(ev) > 1 {
				os.WriteFile(ev[0], other, 0o644)
				if r, _ := audit.Verify("case"); r.OK() {
					t.Error("replaced evidence: not detected")
				}
			}
			// The log is never overwritten.
			var out, errb bytes.Buffer
			if code := cli.Main("t", append(append([]string{}, base...), "--audit", "case", "--out", "z.csv", "--nodes-out", "zn.csv"), &out, &errb); code == 0 {
				t.Error("an existing audit log was reused")
			}
		})
	}
}

func mustRead(t *testing.T, p string) []byte {
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
