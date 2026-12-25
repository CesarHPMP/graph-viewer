package report

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CesarHPMP/graph-viewer/internal/audit"
	"github.com/CesarHPMP/graph-viewer/internal/btc"
)

func TestReport(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "e.csv")
	os.WriteFile(out, []byte("tx_hash,datetime_utc,from,to,node_address,in_window,amount,asset\n0xt1,2018-12-01 02:00:00,0xpath,0xnext,0xpath,True,5,USDT\n0xt2,,0xpath,0xold,0xpath,False,,\n0xt3,,0xprev,0xpath,0xpath,True,,\n"), 0o644)
	l, err := audit.Create(dir, []string{"SECRET"}, true)
	if err != nil {
		t.Fatal(err)
	}
	l.Add("start", map[string]any{"tool": "graph-viewer", "version": "test", "chain": "eth", "args": []string{"--api-key", "SECRET", "--seed", "0xabc", "--lookup-labels"}, "host": "h", "os": "linux"})
	l.Add("request", map[string]any{"method": "GET", "url": "https://api.etherscan.io/v2/api?apikey=SECRET"})
	l.Add("response", map[string]any{"status": 200, "bytes": 10, "sha256": strings.Repeat("a", 64), "server_date": "Mon, 01 Jan 2024 00:00:00 GMT"})
	l.File("output", "edges", out)
	nodes := filepath.Join(dir, "n.csv")
	os.WriteFile(nodes, []byte("address,role,hub_reason,distinct_senders,distinct_recipients,label\n0xhub,HUB_TERMINAL,high_fanout,900,40,\n0xnamed,HUB_TERMINAL,high_fanout,800,30,Binance\n0xpath,PATH,,,,\n0xfail,FETCH_FAILED,,,,\n0xwait,PATH,,,,\n0xtagged,HUB_TERMINAL,high_fanout,700,20,\n"), 0o644)
	os.WriteFile(nodes+".unfinished", []byte("0xstop\n"), 0o644)
	l.File("output", "nodes", nodes)
	l.Add("trace saved", map[string]any{"name": "Vítima até exchange", "direction": "forward", "bottleneck": map[string]any{"amount": 1.5, "unit": "ETH", "hop": 1}, "shape": map[string]any{"hops": 2, "span_h": 50, "dwell_h": 50, "dwell_hop": 2, "retained": 0.5, "median_retention": 0.5}, "swaps": []any{map[string]any{"hop": 1, "in": "WETH", "out": "USDT", "tx": "0xs1"}}, "saved_at": "2026-12-18T05:00:00Z", "hops": []any{
		map[string]any{"value": "0xvictim", "label": "", "link": map[string]any{"forward": true, "label": "1.5 ETH", "date": "2026-12-01T10:00:00Z", "tx_hashes": "0xh1\n0xh2", "brl": "R$ 7,46", "ptax": "4,9710 (boletim 2024-02-15 15:48:58)", "brl_missing": "0"}},
		map[string]any{"value": "0xexch", "label": "Binance <deposit>"}}})
	l.Attach("resposta.pdf", []byte("exchange reply"), map[string]any{"entity": "0xexch"})
	l.Add("ptax lookup", map[string]any{"run_folder": "x", "days": 1, "rates": 1})
	l.Add("convergence", map[string]any{"victims": []string{"V1", "V2"}, "note": "counts paths, not money", "more": 7, "top": []map[string]any{{"address": "0xmeet", "tag": "mula?", "victims": 2, "paths": [][]string{{"V1", "0xmeet"}, {"V2", "0xmid", "0xmeet"}}}}})
	l.Add("trace saved", map[string]any{"name": "Depois da resposta"})
	l.Add("quesito", map[string]any{"number": 3, "question": "Q3", "answer": "A3", "traces": []string{"Depois da resposta"}, "entities": []string{}})
	l.Add("quesito", map[string]any{"number": 4, "question": "Q4", "answer": "A4", "traces": []string{"Tarde demais"}, "entities": []string{}})
	l.Add("trace saved", map[string]any{"name": "Tarde demais"}) // after the answer: not cited
	l.Add("quesito", map[string]any{"number": 2, "question": "Os fundos chegaram à exchange?", "answer": "Sim, ver trilha.", "traces": []string{"Vítima até exchange"}, "entities": []string{}})
	l.Add("asset seized", map[string]any{"address": "TSTATE", "asset": "USDT", "amount": 1500.5, "watched": true, "txid": "0xh1", "txid_in_graph": "in the graph, not touching this address", "date": "2024-02-15", "brl": "R$ 7.456,50", "ptax": "4.971 (boletim 2024-02-15 15:48:58)", "depositary": "Banco X"})
	l.Add("exchange reply", map[string]any{"file": "resposta.csv", "rows": [][]string{{"0xh1", "0xseed", "confirmed", "ANA (***.456.789-**)"}, {"0xzz", "0xelse", "not_in_graph", ""}}})
	l.Add("tags applied", map[string]any{"entities": 1, "values": []any{"0xtagged"}})
	l.Add("exchange contacts", map[string]any{"rows": []any{map[string]any{"exchange": "removida", "unit": "ETH"}}})
	l.Add("exchange contacts", map[string]any{"btc_capped": true, "more": 7, "rows": []any{
		map[string]any{"exchange": "binance", "address": "0xnext", "received": true, "other": "0xpath", "others": 3, "tx": "0xt1", "date": "2018-12-01T02:00:00.000Z", "amount": 5.5, "unit": "USDT"},
		map[string]any{"exchange": "kucoin", "address": "0xk", "other": "0xpath", "others": 1, "date": "2019-01-02", "amount": nil, "unit": "BTC"}}})
	l.Add("finding rejected", map[string]any{"entity": "0xexch", "finding": "Binance deposit", "basis": "ofício 12/2026"})
	l.Close(map[string]any{"status": "finished"})

	page, r, err := Build(context.Background(), dir, Case{Number: "IP <1>", Examiner: "Perita"}, false, "test")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ÍNTEGRO", "I – Reconhecimento", "X – Descarte", "0xabc", "api.etherscan.io", "IP &lt;1&gt;", r.Head, "concluída", "5-C. Trilhas", "5-B. Conclusões", "Descartado:", "ofício 12/2026", "Vítima até exchange", "→ 1.5 ETH · 01/12/2026 10:00:00.000", "0xh1 0xh2", "Binance &lt;deposit&gt;", "≈ R$ 7,46 pela PTAX de venda 4,9710", "Valor em reais na data", "5-J. Quesitos", "5-K. Convergência de vítimas", "Conta caminhos, não valores", "V2 → 0xmid → 0xmeet", "0xmeet (mula?)", "E mais 7 endereços", "trilha “Depois da resposta”", "Quesito 2", "Resposta do examinador: Sim, ver trilha.", "trilha “Vítima até exchange”", "5-H. Respostas de exchanges", "5-I. Inventário de ativos apreendidos", "R$ 7.456,50 (4.971 (boletim", "Banco X", "<td>1500,5</td>", "sem tocar este endereço: confira o hash", "<td>sim</td>", "ANA (***.456.789-**)", "informado pela exchange (tx 0xzz), fora do grafo", "entrou WETH e saiu USDT na mesma transação <code>0xs1</code>", "No máximo 50,0% do valor da primeira ligação", "2,1 dias, antes da ligação #2", "Forma do caminho: descreve", "Em um salto típico, seguiu no máximo 50,0%", "No máximo 1,5 ETH</b> podem ter percorrido o caminho inteiro: a ligação #1"} {
		if !strings.Contains(page, want) {
			t.Errorf("report lacks %q", want)
		}
	}
	if i := strings.Index(page, "%!"); i >= 0 {
		t.Error("a format verb does not match its value: " + page[max(0, i-80):i+40])
	}
	if strings.Contains(page, "Tarde demais”") {
		t.Error("a quesito cites a trace saved after it")
	}
	if !strings.Contains(page, "5-D. Prováveis serviços") || !strings.Contains(page, "0xhub") || strings.Contains(page, "0xnamed") {
		t.Error("unlabelled services: want 0xhub listed, not the named 0xnamed")
	}
	if strings.Contains(page, `"hash">0xtagged`) || strings.Contains(page, "0xold") || strings.Contains(page, "0xprev") {
		t.Error("a tagged hub or an out-of-window link is listed")
	}
	if !strings.Contains(page, "<b>Perdas em DEX.</b>") || !strings.Contains(page, "PARK, E.") || strings.Contains(page, "REITER") {
		t.Error("an ETH crawl's annex: want the DEX note and its source, and no co-spend source")
	}
	if !strings.Contains(page, "5-F. Anexos") || !strings.Contains(page, "resposta.pdf") || !strings.Contains(page, "dados pessoais") || !r.OK() {
		t.Errorf("attachment not listed, or the log fails: %v", r.Problems)
	}
	for _, want := range []string{"5-G. Contatos com exchanges", "E mais 7 no grafo",
		`<td>binance</td><td class="hash">0xnext</td><td>entrou na exchange, vindo de</td><td class="hash">0xpath e mais 2</td><td class="hash">0xt1</td><td>2018-12-01 02:00:00</td><td>2018-12-01 00:00:00</td><td>5,5 USDT</td>`,
		`<td>kucoin</td><td class="hash">0xk</td><td>saiu da exchange para</td><td class="hash">0xpath</td><td class="hash">—</td><td>2019-01-02</td><td>—</td><td>—</td>`} {
		if !strings.Contains(page, want) {
			t.Errorf("exchange contacts lack %q", want)
		}
	}
	if strings.Contains(page, "<td>removida") {
		t.Error("only the latest exchange contacts describe the graph of this report")
	}
	for _, want := range []string{"5-E. Pendências", "0xnext</td><td>além da profundidade", "0xwait</td><td>encontrado e não expandido", "0xfail</td><td>consulta falhou", "0xstop</td><td>coleta interrompida"} {
		if !strings.Contains(page, want) {
			t.Errorf("open leads lack %q", want)
		}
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
	evs, _ := filepath.Glob(filepath.Join(dir, "evidence", "*.gz"))
	os.WriteFile(evs[0], []byte("tampered"), 0o644)
	if rep, _ := audit.Verify(dir); rep.OK() {
		t.Error("a changed attachment passed verification")
	}
	os.WriteFile(out, []byte("changed\n"), 0o644)
	page, _, _ = Build(context.Background(), dir, Case{}, false, "test")
	if !strings.Contains(page, "FALHA") {
		t.Error("changed output not reported")
	}
	if !strings.Contains(page, "e.csv: SHA-256 diferente") || strings.Contains(page, "0xnext</td><td>além") {
		t.Error("a changed edges CSV was still used")
	}
	// A proof that doesn't belong to the log is a problem.
	os.MkdirAll(filepath.Join(dir, audit.TimestampDir), 0o755)
	os.WriteFile(filepath.Join(dir, audit.TimestampDir, strings.Repeat("0", 64)+".tsr"), []byte("junk"), 0o644)
	rep, _ := audit.Check(context.Background(), dir, false)
	if len(rep.Timestamps) != 1 || rep.Timestamps[0].Problem == "" {
		t.Errorf("bad proof not caught: %+v", rep.Timestamps)
	}
}

func TestCrossChainSection(t *testing.T) {
	dir := t.TempDir()
	l, _ := audit.Create(dir, nil, false)
	l.Add("start", map[string]any{"tool": "graph-viewer", "chain": "bridge"})
	file := filepath.Join(dir, "bridge.json")
	os.WriteFile(file, []byte(`{"results":[{"tx":"0xs","hops":[{"bridge":"deBridge","src_chain":"arbitrum","src_tx":"0xs","dst_chain":"tron","dst_tx":"t1","status":"Fulfilled","matched_by":"deBridge orderId 0xord"}]}]}`), 0o644)
	l.File("output", "bridge results", file)
	l.Close(nil)
	page, _, err := Build(context.Background(), dir, Case{}, false, "test")
	if err != nil || !strings.Contains(page, "5-L. Transferências entre redes") || !strings.Contains(page, "<td>confirmada</td><td>deBridge orderId 0xord</td>") {
		t.Errorf("cross-chain section missing (%v)", err)
	}
}

func TestConfirmHop(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tx/good" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"vin":[{"prevout":{"scriptpubkey_address":"1a"}}],"vout":[{"scriptpubkey_address":"1b"}]}`))
	}))
	defer srv.Close()
	ctx := context.Background()
	btc.HopSleep = 0
	if got := confirmHop(ctx, nil, srv.URL, "x", "1a", "1b", "good"); got != "confirmado em x" {
		t.Error(got)
	}
	if got := confirmHop(ctx, nil, srv.URL, "x", "1a", "1b", "good\nmissing"); got != "NÃO confirmado: a transação missing não foi encontrada em x" {
		t.Error(got)
	}
	if got := confirmHop(ctx, nil, srv.URL, "x", "1b", "1a", "good"); !strings.HasPrefix(got, "NÃO") {
		t.Error("a reversed hop was confirmed")
	}
	if got := confirmHop(ctx, nil, srv.URL, "x", "1a", "1b", strings.Repeat("good ", 25)); got != "confirmado em x (20 de 25 transações conferidas)" {
		t.Error(got)
	}
}

// A case's log in two segments: the report reads both, prints a withdrawn
// trace struck, and a quesito cites the trace it names by hash, not name.
func TestReportCaseChain(t *testing.T) {
	dir := t.TempDir()
	l1, _ := audit.Create(filepath.Join(dir, "s1"), nil, false)
	l1.Add("start", map[string]any{"session": "viewer", "host": "pc-one"})
	t1, _ := l1.Add("trace saved", map[string]any{"name": "Dup", "saved_at": "2026-12-20T10:00:00Z"})
	t2, _ := l1.Add("trace saved", map[string]any{"name": "Dup", "saved_at": "2026-12-20T11:00:00Z"})
	h1, _ := l1.Close(map[string]any{"status": "app closed"})
	l2, _ := audit.Create(filepath.Join(dir, "s2"), nil, false)
	l2.Add("start", map[string]any{"session": "viewer", "host": "pc-two", "previous_segment": "s1", "previous_final_hash": h1, "previous_closed": true})
	l2.Add("trace withdrawn", map[string]any{"trace": t1, "name": "Dup"})
	l2.Add("quesito", map[string]any{"number": 1, "question": "Q", "answer": "A", "traces": []string{t2}})
	l2.Add("routes between", map[string]any{"from": "0xa", "to": "0xb", "entities": 4, "links": 3, "chokepoints": []string{"0xmid"}, "links_hidden_by_filters": 2,
		"max_flow": map[string]any{"amount": 2.5, "unit": "ETH", "undated_transactions": 1}})
	page, r, err := Build(context.Background(), dir, Case{}, false, "test") // the second session is still open
	if err != nil || !r.OK() || r.Entries != 8 {
		t.Fatalf("chain: %v %+v, %d entries", err, r.Problems, r.Entries)
	}
	if i := strings.Index(page, "%!"); i >= 0 {
		t.Error("a format verb does not match its value: " + page[max(0, i-80):i+40])
	}
	if strings.Count(page, "<s>Dup</s>") != 1 || !strings.Contains(page, "retirada pelo examinador") {
		t.Error("the withdrawn trace must print once, struck")
	}
	if !strings.Contains(page, "(entrada 1.3, hash "+t2+")") || strings.Contains(page, "hash "+t1+")") {
		t.Error("the quesito must cite the trace it names by session, entry and hash, and only that one")
	}
	if !strings.Contains(page, "(entrada 2.4; 4 entidades e 3 ligações conectam os dois; 2 ligações ocultas por filtros): todos os caminhos em ordem temporal encontrados no grafo coletado passam por <code>0xmid</code>") || !strings.Contains(page, "não expandido pela coleta") {
		t.Error("chokepoints: want the structural wording and the caveat")
	}
	if !strings.Contains(page, "<b>2 ligações e 0 entidades ocultas por filtros ficaram de fora</b>") {
		t.Error("routes with filters on must say what was left out")
	}
	if !strings.Contains(page, "<b>No máximo 2,5 ETH</b> podem ter ido de <code>0xa</code> a <code>0xb</code> pelas transações do grafo coletado") || !strings.Contains(page, "1 transação(ões) sem data") {
		t.Error("max flow: want the upper-bound wording and the undated count")
	}
	if !strings.Contains(page, "não (o aplicativo ainda estava aberto") || strings.Contains(page, "a coleta pode ter sido interrompida") {
		t.Error("an open case log is an open session, not an interrupted crawl")
	}
	es, _ := audit.ReadEntries(filepath.Join(dir, "s1", audit.FileName))
	if !strings.Contains(page, "<td>"+fmtTime(es[0].Time)+" — não encerrado</td>") || !strings.Contains(page, "pc-one") || !strings.Contains(page, "pc-two") {
		t.Error("the header must give the first session's start, no end while open, and every session's computer")
	}
}

// The BCB lists section: listings by CNPJ root, "não consta" only after a
// good answer, and inconclusive for all when the lookup failed.
func TestReportBCBLists(t *testing.T) {
	ok := audit.Entry{Kind: "bcb lists", Data: map[string]any{"consulted_at": "2026-12-21T18:00:00Z", "run_folder": "/r", "counts": map[string]any{"art. 22": 25.0, "art. 88": 120.0},
		"results": map[string]any{"39695312": []any{map[string]any{"list": "art. 88", "title": "Exch S.A.", "kind": "Corretora", "phase": "Em exame"}}, "12345678": []any{}}, "unrecognised": []any{"***.456.789-**"}}}
	var b strings.Builder
	bcbSection(func(f string, a ...any) { fmt.Fprintf(&b, f, a...) }, ok, "2.3")
	for _, want := range []string{"art. 88: Exch S.A., Corretora, Em exame", "não consta em nenhuma das duas listas", "art. 22: 25; art. 88: 120", "Não é certidão", "entrada 2.3", "não consultado (1): ***.456.789-**"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("lacks %q", want)
		}
	}
	b.Reset()
	bcbSection(func(f string, a ...any) { fmt.Fprintf(&b, f, a...) }, audit.Entry{Kind: "bcb lists", Data: map[string]any{"inconclusive": true, "error": "BCB art. 22 list: no entries"}}, "1")
	if !strings.Contains(b.String(), "Inconclusivo") || strings.Contains(b.String(), "não consta") {
		t.Error("a failed lookup must be inconclusive, never not listed")
	}
}

// The sanctions list section: listed addresses, "none" only when a list was
// checked, and "not checked" when none was saved or the check failed.
func TestReportSanctions(t *testing.T) {
	section := func(d map[string]any) string {
		es := []audit.Entry{{Kind: "sanctions check", Data: map[string]any{"entities": 1.0, "error": "older check"}, Hash: "a"}, {Kind: "sanctions check", Data: d, Hash: "b"}}
		var b strings.Builder
		findings(func(f string, a ...any) { fmt.Fprintf(&b, f, a...) }, es, facts{ref: map[string]string{"b": "2.3"}}, audit.Report{}, nil, "")
		return b.String()
	}
	older := func(viewer bool) string { // a log without the step
		var b strings.Builder
		findings(func(f string, a ...any) { fmt.Fprintf(&b, f, a...) }, nil, facts{viewer: viewer}, audit.Report{}, nil, "")
		return b.String()
	}
	saved := map[string]any{"entities": 7.0, "list_saved": "2026-12-20T10:00:00Z", "list_sha256": "c0ffee"}
	none := section(saved)
	saved["listed"] = map[string]any{"0xbad": []any{map[string]any{"name": "EVIL <CO>", "programs": []any{"CYBER2", "DPRK3"}, "sdn_uid": "42"}}}
	const noMatch, notChecked = "Nenhuma das", "Não verificado"
	for _, c := range []struct {
		page string
		want []string
		not  []string
	}{
		{section(saved), []string{"5-N.", "0xbad", "EVIL &lt;CO&gt; (programas CYBER2, DPRK3; registro SDN 42)", "20/12/2026 10:00:00", "c0ffee", "entrada 2.3"}, []string{noMatch, notChecked, "older check", "%!"}},
		{none, []string{noMatch + " 7", "c0ffee"}, []string{notChecked, "%!"}},
		{section(map[string]any{"entities": 7.0, "addresses": 5.0, "list_saved": "2026-12-20T10:00:00Z"}), []string{noMatch + " 5", "2 entidades não foram verificadas"}, []string{notChecked, noMatch + " 7", "%!"}},
		{section(map[string]any{"entities": 2.0, "addresses": 0.0, "list_saved": "2026-12-20T10:00:00Z"}), []string{"2 entidades não foram verificadas"}, []string{noMatch, "%!"}},
		{section(map[string]any{"entities": 7.0, "list_saved": ""}), []string{notChecked, "nenhuma cópia da lista"}, []string{noMatch, "%!"}},
		{section(map[string]any{"entities": 7.0, "error": "bad <xml>"}), []string{notChecked, "bad &lt;xml&gt;"}, []string{noMatch, "%!"}},
		{section(map[string]any{"entities": 0.0, "list_saved": "2026-12-20T10:00:00Z"}), []string{notChecked}, []string{noMatch, "%!"}},
		{older(true), []string{"5-N.", notChecked, "de novo"}, []string{noMatch, "%!"}},
		{older(false), nil, []string{"5-N."}}, // a crawl's or OSINT run's own log
	} {
		for _, s := range c.want {
			if !strings.Contains(c.page, s) {
				t.Errorf("lacks %q: %s", s, c.page)
			}
		}
		for _, s := range c.not {
			if strings.Contains(c.page, s) {
				t.Errorf("has %q: %s", s, c.page)
			}
		}
	}
}

// A case report has the findings of every OSINT run added to its graph, and
// names a run whose files are gone or no longer match what the case log holds.
func TestCaseReportOSINT(t *testing.T) {
	root := t.TempDir()
	run := func(name, address string) map[string]any {
		dir := filepath.Join(root, name)
		l, _ := audit.Create(dir, nil, false)
		l.Add("start", map[string]any{"tool": "graph-viewer", "chain": "osint"})
		file := filepath.Join(dir, "osint.json")
		os.WriteFile(file, []byte(`{"metadata":{"run_at":"2026-12-22T10:00:00Z","per_source":true},"results":[{"address":"`+address+`","flags":["NAMED"],"etherscan_tag":"Tag of `+address+`","checked":["etherscan tags"]}]}`), 0o644)
		l.File("output", "osint json", file)
		hash, _ := l.Close(nil)
		return map[string]any{"run_folder": dir, "audit_final_hash": hash}
	}
	caseDir := filepath.Join(root, "case")
	l, _ := audit.Create(filepath.Join(caseDir, "s1"), nil, false)
	l.Add("start", map[string]any{"session": "viewer"})
	l.Add("osint loaded", run("one", "0xone"))
	l.Add("osint loaded", run("two", "0xtwo"))
	l.Add("osint loaded", run("changed", "0xchanged"))
	l.Add("osint loaded", map[string]any{"run_folder": filepath.Join(root, "gone"), "audit_final_hash": "x"})
	replaced := run("replaced", "0xreplaced")
	replaced["audit_final_hash"] = strings.Repeat("0", 64)
	l.Add("osint loaded", replaced)
	l.Close(nil)
	os.WriteFile(filepath.Join(root, "changed", "osint.json"), []byte(`{"results":[{"address":"0xforged","flags":["NAMED"]}]}`), 0o644)
	page, _, err := Build(context.Background(), caseDir, Case{}, false, "test")
	if err != nil || strings.Contains(page, "%!") {
		t.Fatal(err, "or a format verb does not match its value")
	}
	for _, want := range []string{"(UTC) (entrada 2 do registro)", "Tag of 0xone", "(UTC) (entrada 3 do registro)", "Tag of 0xtwo",
		"Consulta (entrada 4 do registro) não incluída", "Consulta (entrada 5 do registro) não incluída", "Consulta (entrada 6 do registro) não incluída"} {
		if !strings.Contains(page, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(page, "0xforged") || strings.Contains(page, "Tag of 0xreplaced") || strings.Count(page, "<h2>5-A.") != 1 {
		t.Error("findings that don't match the case log were used, or the section repeats")
	}
}

// What an OSINT source did not answer is in the report, even when no address
// has a finding, and never as a blank or as nothing found.
func TestOSINTCoverage(t *testing.T) {
	page := func(meta, results string) string {
		dir := t.TempDir()
		l, _ := audit.Create(dir, nil, false)
		l.Add("start", map[string]any{"tool": "graph-viewer", "chain": "osint"})
		file := filepath.Join(dir, "osint.json")
		os.WriteFile(file, []byte(`{"metadata":{"run_at":"2026-12-22T10:00:00Z"`+meta+`},"results":[`+results+`]}`), 0o644)
		l.File("output", "osint json", file)
		l.Close(nil)
		p, _, err := Build(context.Background(), dir, Case{}, false, "test")
		if err != nil || strings.Contains(p, "%!") {
			t.Fatal(err, "or a format verb does not match its value")
		}
		return p
	}
	failed := `{"address":"0xa","checked":["cryptolabel"],"inconclusive":["freeze"],"errors":["freeze: USDT: HTTP 500"]},{"address":"0xb","inconclusive":["freeze","cryptolabel"]}`
	p := page(`,"per_source":true`, failed)
	for _, want := range []string{"5-A.", `<td>Congelamento de USDT e USDC</td><td>0 de 2</td><td class="hash">0xa, 0xb (primeiro erro: USDT: HTTP 500)</td>`, `<td>CryptoLabel</td><td>1 de 2</td><td class="hash">0xb</td>`} {
		if !strings.Contains(p, want) {
			t.Errorf("missing %q", want)
		}
	}
	m := page(`,"per_source":true`, `{"address":"0xa","flags":["MENTIONED"],"mentions":{"total":1,"counts":{"web":1},"items":[{"source":"web","url":"https://e/1","excerpt":"0xa"},{"source":"web","url":"https://e/2"}]}}`)
	if !strings.Contains(m, "no texto: 1 (web 1): https://e/1") || !strings.Contains(m, "não confirmadas (o texto recebido não traz o endereço ou hash): https://e/2") {
		t.Error("confirmed and possible mentions must be told apart")
	}
	old := page("", `{"address":"0xa","flags":["MENTIONED"],"mentions":{"total":3,"counts":{"bitcointalk":3},"items":[{"source":"bitcointalk","url":"https://e/3"}]}}`)
	if !strings.Contains(old, "3 (bitcointalk 3): https://e/3. Esta consulta não conferiu") || strings.Contains(old, "o texto recebido não traz") {
		t.Error("a run of an earlier version did not check the text of its mentions")
	}
	if p := page("", `{"address":"0xa","flags":["NAMED"],"inconclusive":["stablecoin balance"]}`); !strings.Contains(p, "sem resposta da fonte ou não consultado nesta consulta: Saldo em USDT e USDC (") || strings.Contains(p, "Com resposta") {
		t.Error("a run of an earlier version: the failed balance must be named, without counts it did not record")
	}
	other := page("", `{"address":"0xa","chain":"eth","network":"polygon","flags":["HIGH_BALANCE"],"balance":{"amount":5,"unit":"POL"},"inconclusive":["network arbitrum"]}`)
	if !strings.Contains(other, "Saldo na rede polygon: 5 POL") || !strings.Contains(other, "nesta consulta: Rede arbitrum (") {
		t.Error("a balance must name its network, and the networks not asked must be named")
	}
	quiet := page(`,"per_source":true`, `{"address":"0xa","chain":"eth","network":"base","checked":["balance"],"inconclusive":["network arbitrum"]}`)
	if !strings.Contains(quiet, `<td>Rede arbitrum</td><td>0 de 1</td><td class="hash">0xa</td>`) {
		t.Error("a network not asked must be named for an address without findings too")
	}
	if p := page("", `{"address":"0xa","errors":["balance: HTTP 500"]}`); strings.Contains(p, "nas fontes que responderam") || !strings.Contains(p, "não registrava quais fontes responderam") {
		t.Error("a run of an earlier version can't say which sources answered")
	}
	if p := page("", `{`); !strings.Contains(p, "não incluída: os resultados (osint.json) não puderam ser lidos") {
		t.Error("an unreadable osint.json must be named, not passed over")
	}
	eth := page("", `{"address":"0xa","chain":"eth","flags":["FROZEN"],"frozen":[{"token":"USDT","balance":7}]}`)
	if !strings.Contains(eth, "stablecoin na rede ethereum") {
		t.Error("a run that names no network asked Ethereum")
	}
}

// Traces and routes saved from a graph with old amounts say so: Bitcoin ones
// not capped, or other coins that may count failed transactions.
func TestOldAmounts(t *testing.T) {
	hops := func(label string) []any {
		return []any{map[string]any{"value": "a", "link": map[string]any{"label": label}}}
	}
	flow := func(unit string) map[string]any { return map[string]any{"amount": 2.5, "unit": unit} }
	for _, c := range []struct {
		kind string
		data map[string]any
		want int
	}{
		{"trace saved", map[string]any{"hops": hops("17.3 BTC")}, 1}, // saved before v0.48.0: no marker
		{"trace saved", map[string]any{"hops": hops("17.3 BTC"), "btc_capped": false}, 1},
		{"trace saved", map[string]any{"hops": hops("0.03 BTC"), "btc_capped": true}, 0},
		{"trace saved", map[string]any{"hops": hops("2 ETH"), "no_failed": true}, 0},
		{"trace saved", map[string]any{"hops": hops("2 ETH")}, 1},
		{"trace saved", map[string]any{"hops": hops("2 WETH")}, 0},
		{"routes between", map[string]any{"max_flow": flow("BTC")}, 1},
		{"routes between", map[string]any{"max_flow": flow("BTC"), "btc_capped": true}, 0},
		{"routes between", map[string]any{"max_flow": flow("ETH"), "no_failed": true}, 0},
		{"routes between", map[string]any{"max_flow": flow("TRX"), "no_failed": false}, 1},
		{"exchange contacts", map[string]any{"rows": []any{map[string]any{"unit": "BTC"}}, "btc_capped": false}, 1},
		{"exchange contacts", map[string]any{"rows": []any{map[string]any{"unit": "BTC"}}, "btc_capped": true}, 0},
		{"exchange contacts", map[string]any{"rows": []any{map[string]any{"unit": "ETH"}}}, 1},
		{"exchange contacts", map[string]any{"rows": []any{map[string]any{"unit": "ETH"}}, "no_failed": true}, 0},
	} {
		dir := t.TempDir()
		l, _ := audit.Create(dir, nil, false)
		l.Add("start", map[string]any{"session": "viewer"})
		l.Add(c.kind, c.data)
		l.Close(nil)
		page, _, err := Build(context.Background(), dir, Case{}, false, "test")
		if got := strings.Count(page, "Os valores em Bitcoin acima") + strings.Count(page, "que falharam e não moveram dinheiro"); err != nil || got != c.want {
			t.Errorf("%s %v: %d warnings, want %d (%v)", c.kind, c.data, got, c.want, err)
		}
	}
}

// Each statement about what was checked or collected follows from the log.
func TestReportStatementsAreTrue(t *testing.T) {
	root := t.TempDir()
	n := 0
	page := func(steps func(l *audit.Log)) string {
		n++
		dir := filepath.Join(root, fmt.Sprint(n))
		l, _ := audit.Create(dir, nil, false)
		l.Add("start", map[string]any{"session": "viewer"})
		steps(l)
		l.Close(nil)
		p, r, err := Build(context.Background(), dir, Case{}, false, "test")
		if err != nil || !r.OK() || strings.Contains(p, "%!") {
			t.Fatal(err, r.Problems, "or a format verb does not match its value")
		}
		return p
	}
	input := filepath.Join(root, "in.csv")
	write := func(s string) { os.WriteFile(input, []byte(s), 0o644) }
	write("a")
	const nothing, matched, noCrawl = "nenhum arquivo ou resposta foi comparado", "correspondem aos hashes", "não fez coletas nem consultas"
	crawled := func(l *audit.Log) {
		l.Add("crawl started", map[string]any{"chain": "btc", "run_folder": "/runs/b1", "args": []string{"--seed", "bc1seed", "--depth", "2", "--max-addresses", "150", "--window-days", "270", "--direction", "backward"}})
		l.Add("crawl loaded", map[string]any{"run_folder": "/runs/b1", "audit_final_hash": "f1f1"})
		for dir, end := range map[string]map[string]any{"/runs/s1": {"stopped": true}, "/runs/f1": {"stopped": false, "error": "daily limit used up"}} {
			l.Add("crawl started", map[string]any{"chain": "eth", "run_folder": dir})
			end["run_folder"], end["audit_final_hash"] = dir, "e2e2"
			l.Add("crawl loaded", end)
		}
		l.Add("crawl started", map[string]any{"chain": "eth", "run_folder": "/runs/e1", "args": []string{"--resume-from-nodes", "n.csv", "--depth", "3"}})
	}
	notLoaded := func(l *audit.Log) {
		for why, end := range map[string]map[string]any{"no output": {"error": "bad key"}, "no transactions": {}, "tab closed": {"stopped": true}} {
			end["run_folder"], end["audit_final_hash"], end["not_loaded"] = "/runs/"+why, "e2e2", why
			l.Add("crawl started", map[string]any{"chain": "btc", "run_folder": "/runs/" + why})
			l.Add("crawl ended", end)
		}
	}
	const noOSINT, noContacts = "nenhuma consulta OSINT deste registro", "este registro não tem a verificação"
	for _, c := range []struct {
		page      string
		want, not []string
	}{
		{page(func(*audit.Log) {}), []string{"5-A.", noOSINT, "5-G.", noContacts}, nil},
		{page(func(l *audit.Log) { l.Add("exchange contacts", map[string]any{"rows": []any{}}) }), []string{"5-G.", "Nenhuma transação do grafo com endereço atribuído"}, nil},
		{page(notLoaded), []string{"não carregado no grafo: a coleta não gravou nenhum resultado; hash final do registro e2e2; falhou antes do fim: bad key.</td>",
			"não carregado no grafo: nenhuma transação encontrada; hash final do registro e2e2.</td>", "não carregado no grafo: a aba foi fechada; hash final do registro e2e2; interrompida pelo usuário.</td>"}, []string{"resultado parcial"}},
		{page(func(*audit.Log) {}), []string{nothing, noCrawl, "abertos na sessão: 0.", "não contém consultas a servidores"}, []string{matched, "todos os arquivos", "seção 4", "seção 5:", "<th>Coleta (entrada"}},
		{page(func(l *audit.Log) { l.File("input", "x", input) }), []string{", e os arquivos e respostas re-verificados (1) " + matched}, []string{nothing, "mudaram ou não estão"}},
		{page(func(l *audit.Log) { l.Attach("a.pdf", []byte("a"), map[string]any{}) }), []string{", e os arquivos e respostas re-verificados (1) " + matched, "<td>1 de 1</td>"}, []string{nothing}},
		{page(func(l *audit.Log) { l.File("input", "x", input); write("b") }), []string{nothing, "1 arquivo(s) de entrada mudaram"}, []string{matched}},
		{page(func(l *audit.Log) { l.Add("export", map[string]any{"path": "/x.csv", "sha256": "aa"}) }), []string{nothing, "exportados não são lidos de novo", "abertos na sessão: 0.", "cada arquivo da seção 5"}, []string{matched}},
		{page(func(l *audit.Log) { l.Add("file opened", map[string]any{"name": "x.csv", "sha256": "aa"}) }), []string{noCrawl, "abertos na sessão: 1, com o SHA-256 registrado na seção 5"}, nil},
		{page(crawled), []string{"Feitas pelo próprio aplicativo: coleta iniciada (4)", "BTC: semente bc1seed; profundidade 2; no máximo 150 endereços; janela de 270 dias; seguindo a origem dos fundos",
			"<code>/runs/b1</code>; hash final do registro f1f1.</td>", "<code>/runs/s1</code>; hash final do registro e2e2; interrompida pelo usuário; resultado parcial", "<code>/runs/f1</code>; hash final do registro e2e2; falhou antes do fim: daily limit used up; resultado parcial", "ETH: continuação de uma coleta anterior; profundidade 3", "<code>/runs/e1</code>; resultado não carregado no grafo", "Cada coleta ou consulta feita pelo aplicativo tem registro próprio"},
			[]string{noCrawl, "Não se aplica", "seção 4"}},
	} {
		for _, s := range c.want {
			if !strings.Contains(c.page, s) {
				t.Errorf("lacks %q", s)
			}
		}
		for _, s := range c.not {
			if strings.Contains(c.page, s) {
				t.Errorf("has %q", s)
			}
		}
	}
}

// An address CryptoLabel calls both an exchange and a crime is a conflict in
// the report, also from a run that kept only the first label; a mention's
// title and an exchange's source are printed.
func TestReportNamesSources(t *testing.T) {
	dir := t.TempDir()
	l, _ := audit.Create(dir, nil, false)
	l.Add("start", map[string]any{"session": "viewer"})
	l.Add("exchange contacts", map[string]any{"rows": []any{map[string]any{"exchange": "kraken", "source": "CryptoLabel", "unit": "BTC"}}, "btc_capped": true})
	file := filepath.Join(dir, "osint.json")
	os.WriteFile(file, []byte(`{"metadata":{"run_at":"2026-12-22T10:00:00Z","per_source":true},"results":[
		{"address":"bc1a","flags":["EXCHANGE"],"cryptolabel":{"Name":"Binance","Category":"Exchange","Label":"Blackmail"},
		"mentions":{"total":1,"counts":{"web":1},"items":[{"source":"web","url":"https://e/1","title":"Ransom <address>","excerpt":"bc1a"}]}},
		{"address":"bc1b","flags":["EXCHANGE"],"cryptolabel":{"Name":"Kraken","Category":"Exchange","Label":"Exchange Cold Wallet"}}]}`), 0o644)
	l.File("output", "osint json", file)
	l.Close(nil)
	page, _, err := Build(context.Background(), dir, Case{}, false, "test")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"CryptoLabel, rótulos contraditórios: Binance (Exchange) / Blackmail.", "https://e/1 (“Ransom &lt;address&gt;”)", "CryptoLabel: Kraken Exchange Cold Wallet", `kraken<br><span class="small">fonte: CryptoLabel</span>`} {
		if !strings.Contains(page, want) {
			t.Errorf("lacks %q", want)
		}
	}
}

// The event log prints an edited entity's CPF and CNPJ masked; hashes, amounts
// and blocks stay as they are.
func TestEventLogMasksIDs(t *testing.T) {
	dir := t.TempDir()
	l, _ := audit.Create(dir, nil, false)
	l.Add("start", map[string]any{"session": "viewer"})
	edit := func(name, value string) {
		l.Add("edit entity", map[string]any{"after": map[string]any{"props": [][]any{{name, value}}}, "before": map[string]any{"props": []any{}}})
	}
	edit("Exchange client (CPF/CNPJ completo)", "Ana \"A\" 12345678901")
	edit("Titulares (CPF/CNPJ completo)", "Bia 1234567890; Loja 12345678000195")
	edit("Obs", "Caio 987.654.321-00 e 98.765.432/0001-10")
	edit("block_time", "1700000000")
	l.Close(nil)
	page, _, err := Build(context.Background(), dir, Case{}, false, "test")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"***.456.789-**", "***.345.678-**", "**.345.678/****-**", "***.654.321-**", "**.765.432/****-**", "1700000000"} {
		if !strings.Contains(page, want) {
			t.Errorf("lacks %q", want)
		}
	}
	for _, full := range []string{"12345678901", "1234567890", "12345678000195", "987.654.321-00", "98.765.432/0001-10"} {
		if strings.Contains(page, full) {
			t.Errorf("has %q", full)
		}
	}
}

// A run's own results that are not the ones its log recorded are named, not
// printed: changed after the run, or never written by it.
func TestChangedResultsAreNotUsed(t *testing.T) {
	for _, logged := range []bool{true, false} {
		dir := t.TempDir()
		l, _ := audit.Create(dir, nil, false)
		l.Add("start", map[string]any{"tool": "graph-viewer"})
		for name, forged := range map[string]string{
			"osint.json":  `{"metadata":{"per_source":true},"results":[{"address":"0xa","flags":["NAMED"],"cryptolabel":{"Name":"FORGED"}}]}`,
			"bridge.json": `{"results":[{"tx":"0xs","hops":[{"bridge":"FORGED","src_tx":"0xs"}]}]}`,
		} {
			file := filepath.Join(dir, name)
			if logged {
				os.WriteFile(file, []byte(`{"results":[]}`), 0o644)
				l.File("output", name, file)
			}
			os.WriteFile(file, []byte(forged), 0o644)
		}
		l.Close(nil)
		page, _, err := Build(context.Background(), dir, Case{}, false, "test")
		if err != nil || strings.Contains(page, "FORGED") || !strings.Contains(page, "não incluída: osint.json não confere") || !strings.Contains(page, "(5-L) não incluídas: bridge.json não confere") {
			t.Errorf("logged %v: forged results used, or not named (%v)", logged, err)
		}
	}
}
