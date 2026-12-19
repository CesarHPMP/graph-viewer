package report

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CesarHPMP/graph-viewer/internal/audit"
)

func TestReport(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "e.csv")
	os.WriteFile(out, []byte("a,b\n1,2\n"), 0o644)
	l, err := audit.Create(dir, []string{"SECRET"}, true)
	if err != nil {
		t.Fatal(err)
	}
	l.Add("start", map[string]any{"tool": "graph-viewer", "version": "test", "chain": "eth", "args": []string{"--api-key", "SECRET", "--seed", "0xabc", "--lookup-labels"}, "host": "h", "os": "linux"})
	l.Add("request", map[string]any{"method": "GET", "url": "https://api.etherscan.io/v2/api?apikey=SECRET"})
	l.Add("response", map[string]any{"status": 200, "bytes": 10, "sha256": strings.Repeat("a", 64), "server_date": "Mon, 01 Jan 2024 00:00:00 GMT"})
	l.File("output", "edges", out)
	nodes := filepath.Join(dir, "n.csv")
	os.WriteFile(nodes, []byte("address,role,hub_reason,distinct_senders,distinct_recipients,label\n0xhub,HUB_TERMINAL,high_fanout,900,40,\n0xnamed,HUB_TERMINAL,high_fanout,800,30,Binance\n0xpath,PATH,,,,\n"), 0o644)
	l.File("output", "nodes", nodes)
	l.Add("trace saved", map[string]any{"name": "Vítima até exchange", "direction": "forward", "saved_at": "2026-12-18T05:00:00Z", "hops": []any{
		map[string]any{"value": "0xvictim", "label": "", "link": map[string]any{"forward": true, "label": "1.5 ETH", "date": "2026-12-01T10:00:00Z", "tx_hashes": "0xh1\n0xh2"}},
		map[string]any{"value": "0xexch", "label": "Binance <deposit>"}}})
	l.Add("finding rejected", map[string]any{"entity": "0xexch", "finding": "Binance deposit", "basis": "ofício 12/2026"})
	l.Close(map[string]any{"status": "finished"})

	page, r, err := Build(context.Background(), dir, Case{Number: "IP <1>", Examiner: "Perita"}, false, "test")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ÍNTEGRO", "I – Reconhecimento", "X – Descarte", "0xabc", "api.etherscan.io", "IP &lt;1&gt;", r.Head, "concluída", "5-C. Trilhas", "5-B. Conclusões", "Descartado:", "ofício 12/2026", "Vítima até exchange", "→ 1.5 ETH · 01/12/2026 10:00:00.000", "0xh1 0xh2", "Binance &lt;deposit&gt;"} {
		if !strings.Contains(page, want) {
			t.Errorf("report lacks %q", want)
		}
	}
	if !strings.Contains(page, "5-D. Prováveis serviços") || !strings.Contains(page, "0xhub") || strings.Contains(page, "0xnamed") {
		t.Error("unlabelled services: want 0xhub listed, not the named 0xnamed")
	}
	// The annex names the heuristics that ran (hub detection, labels, trace), not the others.
	for want, in := range map[string]bool{"Hub / terminal": true, "Rótulos de terceiros": true, "Trilha de fundos": true, "Ausência de rótulo": true, "Agrupamento por entradas comuns": false, "Provável troco": false, "LUBBERTSEN, K.": true, "MÜLLER, L.": false} {
		if strings.Contains(page, want) != in {
			t.Errorf("annex: %q present = %v, want %v", want, !in, in)
		}
	}
	if strings.Contains(page, "SECRET") {
		t.Error("secret in report")
	}
	os.WriteFile(out, []byte("changed\n"), 0o644)
	page, _, _ = Build(context.Background(), dir, Case{}, false, "test")
	if !strings.Contains(page, "FALHA") {
		t.Error("changed output not reported")
	}
	// A proof that doesn't belong to the log is a problem.
	os.MkdirAll(filepath.Join(dir, audit.TimestampDir), 0o755)
	os.WriteFile(filepath.Join(dir, audit.TimestampDir, strings.Repeat("0", 64)+".tsr"), []byte("junk"), 0o644)
	rep, _ := audit.Check(context.Background(), dir, false)
	if len(rep.Timestamps) != 1 || rep.Timestamps[0].Problem == "" {
		t.Errorf("bad proof not caught: %+v", rep.Timestamps)
	}
}
