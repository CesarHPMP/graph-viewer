package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/CesarHPMP/graph-viewer/internal/audit"
	"github.com/CesarHPMP/graph-viewer/internal/crawl"
)

// TxPattern matches the transaction hashes the explorers take: EVM (0x…),
// Tron (the same 64 hex digits without 0x) and Solana.
var TxPattern = regexp.MustCompile(`^((0x)?[0-9a-fA-F]{64}|[1-9A-HJ-NP-Za-km-z]{80,90})$`)

// Run looks up the transactions and, with an audit folder, records every call
// and keeps the answers as evidence there, writing bridge.json next to the log.
// Pause is the seconds between explorer calls, so public servers are not hammered.
var Pause = 0.3

func Run(ctx context.Context, qs []Query, auditDir string, stamp audit.StampOptions, version string, log io.Writer) ([]Result, string, error) {
	var clean []Query
	seen := map[string]bool{}
	for _, q := range qs {
		q.Tx = strings.TrimSpace(q.Tx)
		if TxPattern.MatchString(q.Tx) && !seen[strings.ToLower(q.Tx)] {
			seen[strings.ToLower(q.Tx)] = true
			clean = append(clean, q)
		}
	}
	if len(clean) == 0 {
		return nil, "", fmt.Errorf("no transaction hashes to look up")
	}
	pause := func() { crawl.Sleep(ctx, Pause) }
	if auditDir == "" {
		return Lookup(ctx, nil, clean, pause), "", nil
	}
	l, err := audit.Create(auditDir, nil, true)
	if err != nil {
		return nil, "", err
	}
	host, _ := os.Hostname()
	// Plain strings: the audit log re-checks each entry in the form it was written.
	var txs, nets []string
	for _, q := range clean {
		txs, nets = append(txs, q.Tx), append(nets, q.Network)
	}
	l.Add("start", map[string]any{"tool": "graph-viewer", "version": version, "chain": "bridge", "args": txs, "networks": nets, "host": host, "thorchain_gateway": THORNodeAPI})
	fmt.Fprintf(log, "[bridge] looking up %d transaction(s) at LayerZero, Wormhole, Across, Circle CCTP, deBridge and THORChain (%s) ...\n", len(clean), THORNodeAPI)
	rs := Lookup(ctx, l.Transport(nil), clean, pause)
	n := 0
	for _, r := range rs {
		for _, h := range r.Hops {
			n++
			line := fmt.Sprintf("[bridge] %s: %s %s %s -> %s", crawl.Short(r.Tx), h.Bridge, h.Direction, h.SrcChain, h.DstChain)
			if h.To != "" {
				line += " to " + h.To
			}
			if h.Amount != "" {
				line += " (" + strings.TrimSpace(h.Amount+" "+h.Token) + ")"
			}
			fmt.Fprintln(log, line)
			l.Add("out", map[string]any{"text": line})
		}
		for _, e := range r.Errors {
			fmt.Fprintf(log, "[bridge] %s: %s\n", crawl.Short(r.Tx), e)
			l.Add("err", map[string]any{"text": e})
		}
	}
	out := filepath.Join(auditDir, "bridge.json")
	b, _ := json.MarshalIndent(map[string]any{"run_at": time.Now().UTC().Format(time.RFC3339), "results": rs}, "", "  ")
	if err := os.WriteFile(out, b, 0o644); err != nil {
		return rs, "", err
	}
	l.File("output", "bridge results", out)
	h, err := l.Close(map[string]any{"status": "finished", "transfers": n})
	if err != nil {
		return rs, "", err
	}
	fmt.Fprintf(log, "[bridge] %d cross-chain transfer(s) found\n[audit] log: %s\n[audit] final hash: %s\n", n, l.Path(), h)
	if stamp.OTS || stamp.TSA.URL != "" {
		sctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		if _, err := audit.Stamp(sctx, auditDir, stamp); err != nil {
			fmt.Fprintf(log, "[audit] timestamp failed: %v\n", err)
		}
		cancel()
	}
	return rs, h, nil
}
