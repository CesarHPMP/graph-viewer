// Package report writes a chain-of-custody report (relatório de cadeia de
// custódia) in Portuguese for an audit log: a printable HTML page that lays
// the log out along the stages of art. 158-B of the Brazilian Code of
// Criminal Procedure (CPP, as amended by Lei 13.964/2019) and the practices
// of ABNT NBR ISO/IEC 27037, with every hash and timestamp needed to check
// it independently.
//
// The report describes what the log records. Stages the software cannot
// attest (receiving, transport between people, disposal) are left as fields
// for the examiner to fill in and sign.
package report

import (
	"cmp"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/CesarHPMP/graph-viewer/internal/audit"
	"github.com/CesarHPMP/graph-viewer/internal/bridge"
	"github.com/CesarHPMP/graph-viewer/internal/btc"
	"github.com/CesarHPMP/graph-viewer/internal/crawl"
	"github.com/CesarHPMP/graph-viewer/internal/eth"
	"github.com/CesarHPMP/graph-viewer/internal/osint"

	_ "time/tzdata" // America/Sao_Paulo on systems without zone files
)

// Case holds the details the examiner gives; all optional.
type Case struct {
	Number   string // número do caso / procedimento
	Examiner string // perito / responsável
	Org      string // órgão / unidade
	Notes    string // observações
}

// Build checks the log, or every segment of a case's log (online when
// asked, which also completes pending OpenTimestamps proofs) and returns the
// report as HTML.
func Build(ctx context.Context, dir string, c Case, online bool, version string) (string, audit.Report, error) {
	r, entries, err := audit.CheckCase(ctx, dir, online)
	if err != nil {
		return "", r, err
	}
	var hops map[string]string
	if online {
		hops = checkHops(ctx, r.Dir(), entries)
	}
	var crossChain []bridge.Hop
	if err := asLogged(dir, "bridge.json", entries); err == nil {
		crossChain = loadBridge(dir)
	} else {
		r.Notes = append(r.Notes, "Transferências entre redes (5-L) não incluídas: "+err.Error())
	}
	return render(r, entries, c, version, time.Now().UTC(), hops, osintRuns(ctx, dir, entries), crossChain), r, nil
}

// checkHops asks a second Bitcoin server whether each saved-trace hop's
// transactions really link its two addresses, keyed by sender, receiver and
// hashes. Blockstream and mempool.space share one API, so the second is the
// one the crawl did not use. Every answer is kept as evidence in an audit
// log of its own, in a new folder under dir/segunda-fonte.
func checkHops(ctx context.Context, dir string, es []audit.Entry) map[string]string {
	var links [][3]string // sender, receiver, hashes
	for _, e := range es {
		hops, _ := e.Data["hops"].([]any)
		for i := 0; e.Kind == "trace saved" && i+1 < len(hops); i++ {
			if from, to, txs := hopLink(hops[i], hops[i+1]); txs != "" && isBTC(from) {
				links = append(links, [3]string{from, to, txs})
			}
		}
	}
	if len(links) == 0 {
		return nil
	}
	f := gather(es)
	src, note := "mempool.space", ""
	if f.hosts[src] > 0 {
		src = "blockstream.info"
	}
	if f.hosts[src] > 0 {
		note = "; não independente: a coleta também usou este servidor"
	}
	now := time.Now().UTC()
	rel := filepath.Join("segunda-fonte", now.Format("20060102T150405Z"))
	l, err := audit.Create(filepath.Join(dir, rel), nil, true)
	if err != nil {
		return nil
	}
	defer l.Close(map[string]any{"status": "finished"})
	l.Add("start", map[string]any{"tool": "graph-viewer report", "purpose": "second-source check of saved Bitcoin trace hops", "server": src})
	note += fmt.Sprintf("; %s, respostas em %s", now.Format("02/01/2006 15:04 UTC"), filepath.Join(rel, audit.FileName))
	out := map[string]string{}
	for _, k := range links {
		out[k[0]+k[1]+k[2]] = confirmHop(ctx, l.Transport(http.DefaultTransport), "https://"+src+"/api", src, k[0], k[1], k[2]) + note
	}
	return out
}

// hopLink returns the sender, receiver and transaction hashes of the link
// from one saved hop to the next.
func hopLink(hop, next any) (from, to, txs string) {
	m, _ := hop.(map[string]any)
	n, _ := next.(map[string]any)
	l, _ := m["link"].(map[string]any)
	from, to = str(m["value"]), str(n["value"])
	if f, _ := l["forward"].(bool); !f {
		from, to = to, from
	}
	return from, to, str(l["tx_hashes"])
}

func isBTC(a string) bool {
	return strings.HasPrefix(a, "1") || strings.HasPrefix(a, "3") || strings.HasPrefix(a, "bc1")
}

// confirmHop checks up to 20 transactions of one hop at base, stopping at
// the first that does not link from to to.
func confirmHop(ctx context.Context, rt http.RoundTripper, base, src, from, to, txs string) string {
	const most = 20
	all := strings.Fields(txs)
	for _, tx := range all[:min(len(all), most)] {
		ok, err := btc.HopSeen(ctx, rt, base, tx, from, to)
		if errors.Is(err, btc.ErrTxNotFound) {
			return "NÃO confirmado: a transação " + tx + " não foi encontrada em " + src
		}
		if err != nil {
			return "não conferido em " + src + ": " + err.Error()
		}
		if !ok {
			return "NÃO confirmado em " + src + ": a transação " + tx + " não liga estes endereços"
		}
	}
	if len(all) > most {
		return fmt.Sprintf("confirmado em %s (%d de %d transações conferidas)", src, most, len(all))
	}
	return "confirmado em " + src
}

// osintRow is one address's findings, split into facts a reader can check
// against the named source as of the check time, and leads: third-party
// attributions and mentions that still need confirming.
type osintRow struct {
	Address, Chain, Flags string
	Facts, Leads          []string
}

// osintRun is an OSINT run for the report: its notable findings, and for each
// source it was asked to check how many addresses got an answer and which did
// not, so that no answer never reads as nothing found.
type osintRun struct {
	Entry    string // hash of the case log entry that names the run, if one does
	Problem  string // why the run's findings are not used
	AsOf     string
	Rows     []osintRow
	Coverage [][3]string // source, answered, not answered and why
	Old      bool        // of a version that did not record who answered
}

// ptSource names OSINT's sources (osint.Sources).
var ptSource = map[string]string{"ofac": "Lista SDN da OFAC", "library": "Biblioteca de etiquetas", "balance": "Saldo e atividade", "contract code": "Código do contrato",
	"stablecoin balance": "Saldo em USDT e USDC", "freeze": "Congelamento de USDT e USDC", "blacklist history": "Histórico na lista negra do USDT", "activator": "Ativação da conta Tron",
	"etherscan tags": "Etiquetas do Etherscan", "cryptolabel": "CryptoLabel", "github": "GitHub", "chainabuse": "Chainabuse",
	"bitcointalk": "BitcoinTalk (ninjastic.space)", "hackernews": "Hacker News", "reddit": "Reddit", "web": "Busca na web"}

// uncheckedPT names a source, or a network that was not asked ("network base").
func uncheckedPT(s string) string {
	return cmp.Or(ptSource[s], strings.Replace(s, "network ", "Rede ", 1))
}

// coverage says, per source, how many addresses it answered for, and which
// have links on a network that was not asked.
func coverage(fs []*osint.Finding) [][3]string {
	networks := map[string]bool{}
	for _, f := range fs {
		for _, u := range f.Unchecked {
			if strings.HasPrefix(u, "network ") {
				networks[u] = true
			}
		}
	}
	var out [][3]string
	for _, s := range slices.Concat(osint.Sources, slices.Sorted(maps.Keys(networks))) {
		answered, why := 0, ""
		var missing []string
		for _, f := range fs {
			if slices.Contains(f.Checked, s) {
				answered++
			} else if slices.Contains(f.Unchecked, s) {
				missing = append(missing, f.Address)
			}
			for _, e := range f.Errors {
				if msg, ok := strings.CutPrefix(e, s+": "); ok && why == "" {
					why = " (primeiro erro: " + msg + ")"
				}
			}
		}
		if answered+len(missing) == 0 {
			continue
		}
		const shown = 5
		text := strings.Join(missing[:min(len(missing), shown)], ", ")
		if len(missing) > shown {
			text += fmt.Sprintf(" e mais %d", len(missing)-shown)
		}
		out = append(out, [3]string{uncheckedPT(s), fmt.Sprintf("%d de %d", answered, answered+len(missing)), orDash(text + why)})
	}
	return out
}

// asLogged says why a results file next to the log can't be used: its SHA-256
// is not the one the log has for it. Without such a file there is no error.
func asLogged(dir, name string, es []audit.Entry) error {
	sum, _, err := audit.HashFile(filepath.Join(dir, name))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	for _, e := range es {
		if err == nil && e.Kind == "output" && strings.HasSuffix(str(e.Data["path"]), name) && str(e.Data["sha256"]) == sum {
			return nil
		}
	}
	return cmp.Or(err, fmt.Errorf("%s não confere com o SHA-256 registrado; o arquivo mudou depois da consulta", name))
}

// loadBridge reads a bridge run's links (bridge.json next to the log), if
// this folder is one.
func loadBridge(dir string) []bridge.Hop {
	var d struct{ Results []bridge.Result }
	if b, err := os.ReadFile(filepath.Join(dir, "bridge.json")); err != nil || json.Unmarshal(b, &d) != nil {
		return nil
	}
	var out []bridge.Hop
	for _, r := range d.Results {
		out = append(out, r.Hops...)
	}
	return out
}

// osintRuns reads the findings of dir's own OSINT run, or of every run a case
// log says was added to its graph. Such a run must still have the final hash
// the case log holds, and files that match its own log.
func osintRuns(ctx context.Context, dir string, es []audit.Entry) []osintRun {
	var out []osintRun
	if err := asLogged(dir, "osint.json", es); err != nil {
		out = append(out, osintRun{Problem: err.Error()})
	} else if _, err := os.Stat(filepath.Join(dir, "osint.json")); err == nil {
		out = append(out, loadOSINT(dir))
	}
	for _, e := range es {
		if e.Kind != "osint loaded" {
			continue
		}
		folder := str(e.Data["run_folder"])
		r, err := audit.Check(ctx, folder, false)
		var run osintRun
		switch {
		case err != nil:
			run.Problem = "o registro da consulta não pôde ser lido: " + err.Error()
		case !r.OK() || r.Head != str(e.Data["audit_final_hash"]):
			run.Problem = "os arquivos em " + folder + " não conferem com o que foi registrado"
		default:
			run = loadOSINT(folder)
		}
		run.Entry = e.Hash
		out = append(out, run)
	}
	return out
}

// loadOSINT reads an OSINT run's findings (osint.json next to the log),
// keeping the addresses worth a look.
func loadOSINT(dir string) osintRun {
	data, err := os.ReadFile(filepath.Join(dir, "osint.json"))
	var d struct {
		Metadata struct {
			RunAt     string `json:"run_at"`
			OFACAsOf  string `json:"ofac_as_of"`
			PerSource bool   `json:"per_source"`
		} `json:"metadata"`
		Results []*osint.Finding
	}
	if err == nil {
		err = json.Unmarshal(data, &d)
	}
	if err != nil {
		return osintRun{Problem: "os resultados (osint.json) não puderam ser lidos: " + err.Error()}
	}
	out := osintRun{AsOf: d.Metadata.RunAt, Old: !d.Metadata.PerSource}
	if d.Metadata.PerSource { // earlier versions did not record who answered
		out.Coverage = coverage(d.Results)
	}
	for _, f := range d.Results {
		if !f.Notable() {
			continue
		}
		network := cmp.Or(f.Network, map[string]string{"btc": "bitcoin", "eth": "ethereum"}[f.Chain], f.Chain)
		var facts, leads []string
		for _, s := range f.Sanctions {
			l := "Consta da lista SDN da OFAC"
			if d.Metadata.OFACAsOf != "" {
				l += " (lista obtida em " + fmtTime(d.Metadata.OFACAsOf) + ")"
			}
			facts = append(facts, l+": "+s.Name+" (programas "+strings.Join(s.Programs, ", ")+")")
		}
		if len(f.Frozen) > 0 {
			var p []string
			for _, z := range f.Frozen {
				p = append(p, fmt.Sprintf("%s %.2f", z.Token, z.Balance))
			}
			facts = append(facts, "Congelado pelo emissor da stablecoin na rede "+network+", conforme o próprio contrato do token: "+strings.Join(p, ", ")+
				" (leitura em "+fmtTime(f.FrozenAsOf)+"; a situação pode mudar depois)")
		}
		if len(f.Unchecked) > 0 {
			var p []string
			for _, u := range f.Unchecked {
				p = append(p, uncheckedPT(u))
			}
			facts = append(facts, "Não verificado, sem resposta da fonte ou não consultado nesta consulta: "+strings.Join(p, ", ")+
				" (não indica ausência de registro)")
		}
		if len(f.Blacklist) > 0 {
			var p []string
			for _, e := range f.Blacklist {
				s := ptBlackEvent[e.Event] + " em " + fmtTime(e.Time) + " (tx " + e.Tx + ")"
				if e.Amount > 0 {
					s += fmt.Sprintf(", %.2f USDT destruídos", e.Amount)
				}
				p = append(p, s)
			}
			facts = append(facts, "Histórico na lista negra do USDT (rede "+network+"), conforme os eventos do próprio contrato: "+strings.Join(p, "; "))
		}
		if a := f.Activator; a != nil {
			leads = append(leads, "Conta Tron ativada por "+a.Address+" (primeiro envio de TRX, em "+fmtTime(a.Time)+", tx "+a.Tx+"): pista de quem a criou; serviços e grandes remetentes ficam de fora")
		}
		if d := f.Delegation; d != nil {
			t := "Conta delegada (EIP-7702) ao contrato " + d.To + " (leitura em " + fmtTime(d.AsOf) + "; a delegação pode mudar depois)"
			if d.Unverified {
				t += "; contrato delegado sem código verificado no Etherscan"
			}
			facts = append(facts, t)
			if d.Sweeper != "" {
				leads = append(leads, "Possível sweeper: o contrato delegado tem etiqueta de abuso ("+d.Sweeper+")")
			}
		}
		if b := f.Balance; b != nil {
			t := fmt.Sprintf("Saldo na rede %s: %g %s", network, b.Amount, b.Unit)
			if b.USDT != 0 {
				t += fmt.Sprintf(", %g USDT", b.USDT)
			}
			if b.TxCount > 0 {
				t += fmt.Sprintf("; %d transações", b.TxCount)
			}
			facts = append(facts, t)
		}
		for _, t := range f.LocalTags {
			l := "Biblioteca de etiquetas (" + t.Pack + "): " + t.Label
			if t.Category != "" {
				l += " [" + t.Category + "]"
			}
			if t.Source != "" {
				l += ", fonte " + t.Source
			}
			leads = append(leads, l)
		}
		if f.Tag != "" {
			leads = append(leads, "Etiqueta pública no Etherscan: "+f.Tag)
		}
		if c := f.OwnerConflict(); c != "" {
			leads = append(leads, "CryptoLabel, rótulos contraditórios: "+c+". A mesma fonte o chama de exchange e lhe atribui um crime; por isso não é tratado como exchange com base nela")
		} else if f.Owner != nil {
			leads = append(leads, "CryptoLabel: "+strings.TrimSpace(f.Owner.Name+" "+f.Owner.Label))
		}
		if f.Chainabuse != nil && f.Chainabuse.Count > 0 {
			leads = append(leads, fmt.Sprintf("Chainabuse: %d denúncia(s) %s", f.Chainabuse.Count, strings.Join(f.Chainabuse.Categories, ", ")))
		}
		if m := f.Mentions; m != nil {
			var sure, unsure []string
			for _, it := range m.Items {
				if it.Excerpt != "" {
					sure = append(sure, titled(it))
				} else {
					unsure = append(unsure, titled(it))
				}
			}
			if len(sure) > 0 {
				leads = append(leads, fmt.Sprintf("Menções públicas, com o endereço ou hash no texto: %d (%s): %s", m.Total, osint.CountList(m.Counts), strings.Join(sure[:min(len(sure), 3)], " ")))
			}
			if len(unsure) > 0 && !d.Metadata.PerSource { // earlier versions kept no excerpts
				leads = append(leads, fmt.Sprintf("Menções públicas informadas pelas fontes: %d (%s): %s. Esta consulta não conferiu se o texto traz o endereço ou hash", m.Total, osint.CountList(m.Counts), strings.Join(unsure[:min(len(unsure), 3)], " ")))
			} else if len(unsure) > 0 {
				leads = append(leads, "Possíveis menções, não confirmadas (o texto recebido não traz o endereço ou hash): "+strings.Join(unsure[:min(len(unsure), 3)], " "))
			}
		}
		if f.GitHub != nil && f.GitHub.Total > 0 {
			leads = append(leads, fmt.Sprintf("GitHub: citado em %d arquivo(s) de código público", f.GitHub.Total))
		}
		out.Rows = append(out.Rows, osintRow{f.Address, network, strings.Join(f.Flags, " "), facts, leads})
	}
	return out
}

// titled is a mention's link with the title its page gives.
func titled(m osint.Mention) string {
	if m.Title == "" {
		return m.URL
	}
	return m.URL + " (“" + m.Title + "”)"
}

// table is a nodes or edges CSV the crawl wrote.
type table struct {
	role, path string
	rows       [][]string // without the header
	col        map[string]int
}

func (t table) get(r []string, name string) string {
	if i, ok := t.col[name]; ok {
		return r[i] // ReadAll checked every row has every column
	}
	return ""
}

// crawlTables reads the nodes and edges CSVs the log records, relative paths
// against the log's folder. A file that no longer has its logged SHA-256
// proves nothing, so it is left out and named in skipped with the reason.
func crawlTables(dir string, outputs []audit.Entry) (tables []table, skipped []string) {
	for _, o := range outputs {
		t := table{role: str(o.Data["role"]), path: str(o.Data["path"])}
		if t.role != "nodes" && t.role != "edges" {
			continue
		}
		if !filepath.IsAbs(t.path) {
			t.path = filepath.Join(dir, t.path)
		}
		sum, _, err := audit.HashFile(t.path)
		if err == nil && sum != str(o.Data["sha256"]) {
			err = fmt.Errorf("SHA-256 diferente do registrado; o arquivo mudou depois da coleta")
		}
		if err == nil {
			t.rows, t.col, err = readCSV(t.path)
		}
		if err != nil {
			skipped = append(skipped, filepath.Base(t.path)+": "+err.Error())
			continue
		}
		tables = append(tables, t)
	}
	return tables, skipped
}

func readCSV(path string) ([][]string, map[string]int, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil || len(rows) == 0 {
		return nil, nil, err
	}
	col := map[string]int{}
	for i, name := range rows[0] {
		col[name] = i
	}
	return rows[1:], col, nil
}

// unlabelledServices lists the crawl's hubs that no label, known owner,
// contract name or tag applied in the viewer explains, with the metrics that
// made them hubs.
func unlabelledServices(tables []table, tagged map[string]bool) [][]string {
	var out [][]string
	for _, t := range tables {
		for _, r := range t.rows {
			a := t.get(r, "address")
			if t.role == "nodes" && t.get(r, "role") == "HUB_TERMINAL" && !tagged[a] && t.get(r, "label")+t.get(r, "entity_name")+t.get(r, "contract_name") == "" {
				out = append(out, []string{a, t.get(r, "hub_reason"), t.get(r, "distinct_senders"), t.get(r, "distinct_recipients")})
			}
		}
	}
	return out
}

// openLeads lists where the crawl stopped short, as [address, reason], by
// the rule a resumed crawl uses (see btc.unexpandedFrontier): the address a
// stopped run was in the middle of, addresses found but never expanded
// (hubs and change outputs are left out by design), and the next hop past
// the depth limit. The crawlers expand addresses at the maximum depth but
// record their next hops only as links, so those are the addresses on the
// crawl's direction side ("forward", "backward" or "both") of a link that
// no nodes CSV lists. excluded are the addresses the examiner told the
// crawler never to expand, in lower case.
func openLeads(tables []table, direction string, excluded map[string]bool) [][]string {
	var out [][]string
	stoppedAt := ""
	seen, expanded := map[string]bool{}, map[string]bool{}
	add := func(a, why string) {
		if a != "" && !seen[a] {
			seen[a] = true
			if excluded[strings.ToLower(a)] {
				why = "excluído da expansão pelo examinador"
			}
			out = append(out, []string{a, why})
		}
	}
	for _, t := range tables {
		for _, r := range t.rows {
			if t.role == "edges" && expansion(t, r) {
				expanded[t.get(r, "node_address")] = true
			}
		}
	}
	for _, t := range tables {
		if t.role != "nodes" {
			continue
		}
		stoppedAt = crawl.ReadUnfinished(t.path)
		add(stoppedAt, "coleta interrompida neste endereço")
		notExpanded := "encontrado e não expandido: limite de endereços"
		if stoppedAt != "" {
			notExpanded = "encontrado e não expandido: coleta interrompida"
		}
		_, bitcoin := t.col["change_candidate"]
		if _, saved := t.col["expanded"]; bitcoin && !saved && direction != "both" { // a crawl from before v0.54.1
			notExpanded = "sem transações listadas: não expandido ou sem movimentação a seguir"
		}
		for _, r := range t.rows {
			a, role := t.get(r, "address"), t.get(r, "role")
			switch {
			case role == "FETCH_FAILED":
				add(a, "consulta falhou")
			case strings.HasPrefix(t.get(r, "hub_reason"), "history_"): // any chain's cut-short history
				add(a, "histórico talvez maior que o limite da API: nem todas as transações foram lidas")
			case !expanded[a] && t.get(r, "expanded") != "True" && role != "HUB_TERMINAL" && t.get(r, "change_candidate") != "True":
				add(a, notExpanded)
			}
			seen[a] = true
		}
	}
	for _, t := range tables {
		for _, r := range t.rows {
			from, to, node := t.get(r, "from"), t.get(r, "to"), t.get(r, "node_address")
			if t.role != "edges" || !expansion(t, r) || t.get(r, "in_window") != "True" || failedTx(t, r) {
				continue
			}
			why := "além da profundidade máxima"
			if node == stoppedAt {
				why = "encontrado quando a coleta foi interrompida"
			}
			if from == node && direction != "backward" {
				add(to, why)
			}
			if to == node && direction != "forward" {
				add(from, why)
			}
		}
	}
	return out
}

// expansion says whether an edges row came from expanding its node_address:
// Bitcoin rows all do, EVM and Tron rows say so in edge_relation.
func expansion(t table, r []string) bool {
	rel := t.get(r, "edge_relation")
	return rel == "" || rel == "expansion"
}

// failedTx says whether an EVM or Tron edges row is a transaction that failed
// and moved no money, as failedTx in readers.js does.
func failedTx(t table, r []string) bool {
	status := t.get(r, "status")
	return t.get(r, "is_error") == "1" || t.get(r, "transfer_type") == "trx" && status != "" && status != "SUCCESS"
}

// brasilia is Brazil's official time, with the daylight saving it had until 2019.
var brasilia, _ = time.LoadLocation("America/Sao_Paulo")

// taggedValues collects the addresses tags matched in the viewer, as logged.
func taggedValues(es []audit.Entry) map[string]bool {
	out := map[string]bool{}
	for _, e := range es {
		if e.Kind != "tags applied" {
			continue
		}
		vs, _ := e.Data["values"].([]any)
		for _, v := range vs {
			out[str(v)] = true
		}
	}
	return out
}

type facts struct {
	start, end         *audit.Entry      // the first start; the last session's end, if it has one
	sessions           [][2]*audit.Entry // each session's start and end (nil while open)
	ref                map[string]string // entry hash -> its number, "S.N" when there are several sessions
	requests, failures int
	responses          int
	bytes              float64
	kept               int
	reused             int
	firstReused        string
	lastReused         string
	hosts              map[string]int
	firstServer        string
	lastServer         string
	inputs, outputs    []audit.Entry
	files              []audit.Entry // viewer: opened/exported files
	viewer             bool
	steps              map[string]int
	runs               []audit.Entry          // viewer: the first step of each crawl or lookup the app made
	runEnd             map[string]audit.Entry // run folder -> its last step, which has its log's final hash once its results were loaded
}

func gather(es []audit.Entry) facts {
	f := facts{hosts: map[string]int{}, steps: map[string]int{}, runEnd: map[string]audit.Entry{}}
	for i := range es {
		e := &es[i]
		f.steps[e.Kind]++
		if dir := str(e.Data["run_folder"]); dir != "" {
			if _, seen := f.runEnd[dir]; !seen {
				f.runs = append(f.runs, *e)
			}
			f.runEnd[dir] = *e
		}
		switch e.Kind {
		case "start":
			f.sessions = append(f.sessions, [2]*audit.Entry{e, nil})
			f.start = cmp.Or(f.start, e)
			if s, _ := e.Data["session"].(string); s == "viewer" {
				f.viewer = true
			}
		case "end":
			if n := len(f.sessions); n > 0 {
				f.sessions[n-1][1] = e
			}
		case "request":
			f.requests++
			if u, err := url.Parse(str(e.Data["url"])); err == nil {
				f.hosts[u.Host]++
			}
		case "response":
			if str(e.Data["error"]) != "" {
				f.failures++
				continue
			}
			f.responses++
			if n, ok := e.Data["bytes"].(float64); ok {
				f.bytes += n
			}
			if str(e.Data["evidence"]) != "" {
				f.kept++
			}
			if r, _ := e.Data["reused"].(bool); r {
				f.reused++
				ff := str(e.Data["first_fetched"])
				if f.firstReused == "" || ff < f.firstReused {
					f.firstReused = ff
				}
				if ff > f.lastReused {
					f.lastReused = ff
				}
			}
			if d := str(e.Data["server_date"]); d != "" {
				if f.firstServer == "" {
					f.firstServer = d
				}
				f.lastServer = d
			}
		case "input":
			f.inputs = append(f.inputs, *e)
		case "output":
			f.outputs = append(f.outputs, *e)
		case "file opened", "export", "file":
			f.files = append(f.files, *e)
		}
	}
	if n := len(f.sessions); n > 0 {
		f.end = f.sessions[n-1][1]
	}
	f.ref = map[string]string{}
	k := 0
	for _, e := range es {
		if e.Kind == "start" {
			k++
		}
		f.ref[e.Hash] = strconv.Itoa(e.Seq)
		if len(f.sessions) > 1 {
			f.ref[e.Hash] = fmt.Sprintf("%d.%d", k, e.Seq)
		}
	}
	return f
}

func str(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case nil:
		return ""
	case float64:
		if x == float64(int64(x)) {
			return fmt.Sprintf("%d", int64(x))
		}
		return fmt.Sprintf("%g", x)
	default:
		b, _ := json.Marshal(x)
		return string(b)
	}
}

var h = html.EscapeString

func render(r audit.Report, es []audit.Entry, c Case, version string, now time.Time, hopChecks map[string]string, open []osintRun, crossChain []bridge.Hop) string {
	f := gather(es)
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }
	dash := func(s string) string {
		if strings.TrimSpace(s) == "" {
			return `<span class="fill">&nbsp;</span>`
		}
		return h(s)
	}

	w(`<!DOCTYPE html>
<html lang="pt-BR"><head><meta charset="utf-8">
<title>Relatório de cadeia de custódia %s</title>
<style>
body{font:11pt/1.45 "DejaVu Sans",Arial,sans-serif;color:#111;max-width:60em;margin:2em auto;padding:0 1em}
h1{font-size:17pt;margin:0 0 .2em}h2{font-size:13pt;border-bottom:1px solid #999;margin-top:1.6em;padding-bottom:.15em}
table{border-collapse:collapse;width:100%%;margin:.4em 0;font-size:9.5pt}th,td{border:1px solid #bbb;padding:3px 5px;text-align:left;vertical-align:top;overflow-wrap:anywhere}
th{background:#eee;overflow-wrap:normal}code,.hash{font:9pt "DejaVu Sans Mono",monospace;word-break:break-all}
.ok{color:#075e1f;font-weight:bold}.bad{color:#9b0b0b;font-weight:bold}.muted{color:#555}
.fill{display:inline-block;min-width:16em;border-bottom:1px solid #333}
.sign{margin-top:3em;display:flex;gap:3em}.sign div{flex:1;border-top:1px solid #333;padding-top:.3em;text-align:center}
.small{font-size:9pt}ul.cell{margin:0;padding-left:1.1em}@media print{body{margin:0;max-width:none}h2{page-break-after:avoid}tr{page-break-inside:avoid}}
</style></head><body>
`, h(c.Number))
	w(`<h1>Relatório de cadeia de custódia de vestígios digitais</h1>
<p class="muted">Gerado pelo Graph Viewer %s em %s (UTC) a partir do registro de auditoria <code>%s</code>.</p>
`, h(version), now.Format("02/01/2006 15:04:05"), h(r.Path))

	// 1. Identificação
	w(`<h2>1. Identificação</h2><table>
<tr><th style="width:28%%">Caso / procedimento</th><td>%s</td></tr>
<tr><th>Perito / responsável</th><td>%s</td></tr>
<tr><th>Órgão / unidade</th><td>%s</td></tr>
`, dash(c.Number), dash(c.Examiner), dash(c.Org))
	if f.start != nil {
		d := f.start.Data
		kind := "Coleta de dados de blockchain (" + strings.ToUpper(str(d["chain"])) + ")"
		if f.viewer {
			kind = "Sessão de análise no visualizador de grafos"
		}
		if len(f.sessions) > 1 {
			kind = fmt.Sprintf("%d sessões de análise no visualizador de grafos (abaixo)", len(f.sessions))
		}
		w(`<tr><th>Natureza do registro</th><td>%s</td></tr>
<tr><th>Ferramenta</th><td>%s %s</td></tr>
<tr><th>Computador / sistema</th><td>%s — %s</td></tr>
<tr><th>Início / fim (relógio local, UTC)</th><td>%s — %s</td></tr>
`, h(kind), h(str(d["tool"])), h(str(d["version"])), h(str(d["host"])), h(str(d["os"])), h(fmtTime(f.start.Time)), h(endTime(f.end)))
		if args, ok := d["args"].([]any); ok {
			w(`<tr><th>Parâmetros da coleta</th><td><code>%s</code>%s</td></tr>`, h(joinArgs(args)), h(unfollowedPT(args)))
		}
	}
	for _, e := range f.runs {
		if e.Kind == "crawl started" {
			crawlRow(w, e, f)
		}
	}
	if c.Notes != "" {
		w(`<tr><th>Observações</th><td>%s</td></tr>`, h(c.Notes))
	}
	w(`</table>`)
	if len(f.sessions) > 1 {
		w(`<p class="small">Sessões encadeadas pelo hash final de cada uma. As entradas do registro são citadas como S.N: sessão S, entrada N.</p>
<table><tr><th>Sessão</th><th>Início</th><th>Fim</th><th>Computador</th><th>Versão</th></tr>`)
		for i, x := range f.sessions {
			w(`<tr><td>%d</td><td>%s</td><td>%s</td><td>%s</td><td>%s</td></tr>`, i+1, h(fmtTime(x[0].Time)), h(endTime(x[1])), h(str(x[0].Data["host"])), h(str(x[0].Data["version"])))
		}
		w(`</table>`)
	}

	// 2. Resultado da verificação
	status := `<span class="ok">ÍNTEGRO</span> — a cadeia de hashes confere` + comparedPT(r, f) + "."
	if !r.OK() {
		status = fmt.Sprintf(`<span class="bad">FALHA</span> — %d problema(s) encontrado(s); ver seção 8.`, len(r.Problems))
	}
	w(`<h2>2. Resultado da verificação</h2><table>
<tr><th style="width:28%%">Situação</th><td>%s</td></tr>
<tr><th>Entradas no registro</th><td>%d</td></tr>
<tr><th>Hash final (SHA-256)</th><td class="hash">%s</td></tr>
<tr><th>Respostas de API e anexos re-verificados</th><td>%d de %d</td></tr>
<tr><th>Arquivos re-verificados</th><td>%d</td></tr>
<tr><th>Registro encerrado</th><td>%s</td></tr>
</table>
<p class="small">Cada entrada do registro contém o SHA-256 da entrada anterior; o hash final, portanto, resume todo o registro. Qualquer alteração, inclusão, remoção ou reordenação de entradas muda esse valor e é detectada na verificação.</p>
`, status, r.Entries, h(r.Head), r.Evidence, r.Responses+f.steps["attachment"], r.Files, closedPT(r.Closed, f.viewer))

	// 3. Etapas do art. 158-B
	w(`<h2>3. Etapas da cadeia de custódia (CPP, art. 158-B)</h2>
<p class="small">Correspondência entre as etapas legais e o que este registro documenta. As etapas que dependem de ação humana fora do software ficam para preenchimento do responsável.</p>
<table><tr><th style="width:20%%">Etapa</th><th>Registro</th></tr>`)
	seed, direction := "", "forward"
	if f.start != nil {
		if args, ok := f.start.Data["args"].([]any); ok {
			seed = argValue(args, "--seed")
			direction = cmp.Or(argValue(args, "--direction"), direction)
		}
	}
	hosts := hostList(f.hosts)
	if f.viewer {
		stage := func(n, text string) { w(`<tr><td>%s</td><td>%s</td></tr>`, n, text) }
		opened := fmt.Sprintf("Arquivos já coletados abertos na sessão: %d", f.steps["file opened"])
		if f.steps["file opened"] > 0 {
			opened += ", com o SHA-256 registrado na seção 5"
		}
		stage("I – Reconhecimento", opened+".")
		stage("II – Isolamento", "Modo somente leitura: "+viewOnly(es)+".")
		stage("III – Fixação", fmt.Sprintf("Registro passo a passo de %d ações, com data e hora de cada uma (seção 7).", r.Entries))
		if len(f.runs) == 0 {
			stage("IV – Coleta", "O aplicativo não fez coletas nem consultas neste registro. "+opened+".")
		} else {
			made := map[string]int{}
			for _, e := range f.runs {
				made[e.Kind]++
			}
			stage("IV – Coleta", "Feitas pelo próprio aplicativo: "+h(stepList(made))+". Cada uma tem registro próprio, com as respostas brutas. "+opened+".")
		}
		stage("V – Acondicionamento", "Arquivos identificados pelo SHA-256; o registro é encadeado por hashes.")
		stage("VI – Transporte", `<span class="fill">&nbsp;</span>`)
		stage("VII – Recebimento", `<span class="fill">&nbsp;</span>`)
		stage("VIII – Processamento", fmt.Sprintf("Ações de análise registradas: %s.", h(stepList(f.steps))))
		stage("IX – Armazenamento", "Registro em <code>"+h(r.Dir())+"</code>; carimbos de tempo na seção 6.")
		stage("X – Descarte", `<span class="fill">&nbsp;</span>`)
	} else {
		stage := func(n, text string) { w(`<tr><td>%s</td><td>%s</td></tr>`, n, text) }
		stage("I – Reconhecimento", "Ponto de partida da coleta (semente): <code>"+h(orDash(seed))+"</code>; parâmetros completos na seção 1.")
		stage("II – Isolamento", "Dados públicos de blockchain, consultados apenas para leitura nas fontes: "+h(hosts)+". A coleta não altera a origem.")
		stage("III – Fixação", fmt.Sprintf("Registro passo a passo de %d entradas, com data e hora de cada requisição e resposta e o horário informado pelo servidor (%s a %s).", r.Entries, h(orDash(f.firstServer)), h(orDash(f.lastServer))))
		stage("IV – Coleta", fmt.Sprintf("%d requisições, %d respostas (%s), %d falhas de rede.", f.requests, f.responses, size(f.bytes), f.failures))
		stage("V – Acondicionamento", fmt.Sprintf("%d respostas brutas guardadas em <code>evidence/</code>, comprimidas e nomeadas pelo próprio SHA-256 (lacre digital).", f.kept))
		stage("VI – Transporte", `<span class="fill">&nbsp;</span> <span class="small muted">(cópias conferem-se pelo hash final)</span>`)
		stage("VII – Recebimento", `<span class="fill">&nbsp;</span>`)
		stage("VIII – Processamento", fmt.Sprintf("Arquivos gerados: %d, com SHA-256 registrado ao fim da coleta (seção 5).", len(f.outputs)))
		stage("IX – Armazenamento", "Registro e evidências em <code>"+h(r.Dir())+"</code>; carimbos de tempo na seção 6.")
		stage("X – Descarte", `<span class="fill">&nbsp;</span>`)
	}
	w(`</table>`)

	// 4. Fontes
	if len(f.hosts) > 0 {
		w(`<h2>4. Fontes consultadas</h2><table><tr><th>Servidor</th><th>Requisições</th></tr>`)
		for _, k := range sortedKeys(f.hosts) {
			w(`<tr><td>%s</td><td>%d</td></tr>`, h(k), f.hosts[k])
		}
		w(`</table><p class="small">Chaves de API e senhas aparecem como <code>***</code> no registro.</p>`)
		if f.reused > 0 {
			w(`<p><b>Respostas reaproveitadas:</b> %d das %d respostas vieram de consultas anteriores guardadas neste computador (opção <code>--reuse</code>), obtidas originalmente entre %s e %s (UTC). Cada uma está registrada como reaproveitada, com a data informada pelo servidor na consulta original, e seu conteúdo foi preservado como evidência como as demais.</p>`, f.reused, f.responses, h(fmtTime(f.firstReused)), h(fmtTime(f.lastReused)))
		}
	}

	// 5. Arquivos
	all := append(append(append([]audit.Entry{}, f.inputs...), f.outputs...), f.files...)
	if len(all) > 0 {
		w(`<h2>5. Arquivos e seus hashes</h2><table><tr><th>Entrada</th><th style="width:11%%">Tipo</th><th>Arquivo</th><th style="width:11%%">Tamanho</th><th style="width:22%%">SHA-256</th></tr>`)
		for _, e := range all {
			kind := map[string]string{"input": "entrada", "output": "saída", "file opened": "aberto", "export": "exportado", "file": "arquivo"}[e.Kind]
			role := str(e.Data["role"])
			if role != "" {
				kind += " (" + role + ")"
			}
			name := str(e.Data["path"])
			if name == "" {
				name = str(e.Data["name"])
			}
			sum := str(e.Data["sha256"])
			if sum == "" {
				sum = "ausente: " + str(e.Data["missing"])
			}
			w(`<tr><td>%s</td><td>%s</td><td><code>%s</code></td><td>%s</td><td class="hash">%s</td></tr>`, f.ref[e.Hash], h(kind), h(name), size(num(e.Data["bytes"])), h(sum))
		}
		w(`</table>`)
	}

	if len(open) == 0 && f.viewer {
		w(`<h2>5-A. Achados de fontes abertas (OSINT)</h2>
<p><b>Não verificado</b>: nenhuma consulta OSINT deste registro foi adicionada ao grafo. Não indica ausência de achados.</p>`)
	}
	osintSection(w, open, f.ref)
	findings(w, es, f, r, hopChecks, direction)
	if len(crossChain) > 0 {
		w(`<h2>5-L. Transferências entre redes</h2>
<p class="small"><b>Confirmada</b>: um identificador comum liga a transação de origem à de destino (o campo está indicado) e o explorador diz que a transferência foi entregue; num reembolso da THORChain o dinheiro voltou à origem e não atravessou. <b>Não confirmada</b>: há transação de destino, mas o status não é de entrega (pendente, cancelada ou falhou). <b>Indício</b>: a origem só declara o destino, sem transação de saída. <b>Não resolvida</b>: nenhum identificador liga os dois lados. Valor e horário não bastam para confirmar.</p>
<table><tr><th>Ponte</th><th>Origem</th><th>Destino</th><th>Prova</th><th>Identificador</th></tr>`)
		const shown = 100
		for _, b := range crossChain[:min(len(crossChain), shown)] {
			w(`<tr><td>%s</td><td>%s<br><span class="hash">%s</span></td><td>%s<br><span class="hash">%s</span></td><td>%s</td><td>%s</td></tr>`,
				h(b.Bridge), h(b.SrcChain), h(b.SrcTx), h(b.DstChain), h(orDash(b.DstTx)), h(bridge.Grade(b)), h(orDash(b.MatchedBy)))
		}
		w(`</table>`)
		if len(crossChain) > shown {
			w(`<p class="small">E mais %d em bridge.json.</p>`, len(crossChain)-shown)
		}
	}

	// 6. Carimbos de tempo
	w(`<h2>6. Carimbos de tempo</h2>`)
	if len(r.Timestamps) == 0 {
		w(`<p>Nenhum carimbo de tempo foi obtido para este registro. O horário das entradas é o do relógio deste computador e, nas respostas, o informado por cada servidor.</p>`)
	} else {
		w(`<table><tr><th>Tipo</th><th>Entrada coberta</th><th>Situação</th><th>Data/hora</th><th>Arquivo</th></tr>`)
		for _, t := range r.Timestamps {
			kind := t.Kind
			st := h(ptStatus(t))
			if t.Problem != "" {
				st = `<span class="bad">` + h(t.Problem) + `</span>`
			}
			extra := ""
			if t.Authority != "" {
				extra = `<br><span class="small">` + h(t.Authority) + `</span>`
			}
			for _, d := range t.Details {
				if strings.Contains(d, "ICP-Brasil") {
					extra += `<br><span class="small">` + h(ptICP(d)) + `</span>`
				}
			}
			w(`<tr><td>%s</td><td>%d</td><td>%s%s</td><td>%s</td><td><code>%s</code></td></tr>`, h(kind), t.Seq, st, extra, h(orDash(t.Time)), h(t.File))
		}
		w(`</table><p class="small">O carimbo de tempo prova que o hash final (e, por ele, todo o registro) já existia no momento indicado. No Brasil, o carimbo emitido por Autoridade de Carimbo do Tempo (ACT) credenciada na ICP-Brasil (MP 2.200-2/2001) tem presunção de validade; o OpenTimestamps ancora o hash na blockchain do Bitcoin e pode ser conferido por qualquer pessoa, sem depender de terceiros.</p>`)
	}

	// 7. Registro de eventos
	w(`<h2>7. Registro de eventos</h2><table><tr><th>#</th><th style="width:14%%">Data/hora (UTC)</th><th style="width:14%%">Evento</th><th>Detalhes</th><th style="width:22%%">Hash da entrada</th></tr>`)
	for _, e := range es {
		w(`<tr><td>%s</td><td>%s</td><td>%s</td><td>%s</td><td class="hash">%s</td></tr>`, f.ref[e.Hash], h(fmtTime(e.Time)), h(ptKind(e.Kind)), h(summary(e)), h(e.Hash))
	}
	w(`</table>`)

	// 8. Problemas e observações
	if len(r.Problems)+len(r.Notes) > 0 {
		w(`<h2>8. Problemas e observações da verificação</h2><ul>`)
		for _, p := range r.Problems {
			w(`<li class="bad">Entrada %d: %s</li>`, p.Line, h(p.What))
		}
		for _, n := range r.Notes {
			w(`<li>%s</li>`, h(n))
		}
		w(`</ul>`)
	}

	// 9. Como conferir
	dir, rehash := r.Dir(), ""
	if len(all) > 0 {
		rehash = "\n<li>Recalcular o hash de cada arquivo da seção 5: <code>sha256sum ARQUIVO</code></li>"
	}
	w(`<h2>9. Como conferir de forma independente</h2><ol class="small">
<li>Verificar o registro, as evidências e os arquivos: <code>graph-viewer verify --online %s</code></li>%s
<li>OpenTimestamps (cliente oficial): <code>ots verify -d %s %s/timestamps/%s.ots</code></li>
<li>RFC 3161 (OpenSSL): <code>openssl ts -verify -in %s/timestamps/%s.tsr -digest %s -CAfile CADEIA_DA_ACT.pem</code></li>
</ol>`, h(dir), rehash, h(r.Head), h(dir), h(r.Head), h(dir), h(r.Head), h(r.Head))

	// Fundamentação
	w(`<h2>10. Referências</h2><ul class="small">
<li>Código de Processo Penal, arts. 158-A a 158-F (cadeia de custódia), incluídos pela Lei nº 13.964/2019.</li>
<li>ABNT NBR ISO/IEC 27037:2013 — Diretrizes para identificação, coleta, aquisição e preservação de evidência digital.</li>
<li>Medida Provisória nº 2.200-2/2001 (ICP-Brasil) e DOC-ICP-11/12 (carimbo do tempo).</li>
<li>IETF RFC 3161 (Time-Stamp Protocol) e formato OpenTimestamps (opentimestamps.org).</li>
</ul>`)

	b.WriteString(methodology(f, version))

	w(`<div class="sign"><div>Perito / responsável pela coleta</div><div>Recebido por (nome, data e hora)</div></div>
<p class="small muted" style="margin-top:2em">Este relatório resume o registro de auditoria; em caso de divergência prevalece o registro, conferido pelo hash final acima.</p>
</body></html>
`)
	return b.String()
}

// comparedPT says what the check compared besides the hash chain, if anything.
func comparedPT(r audit.Report, f facts) string {
	s := "; nenhum arquivo ou resposta foi comparado com seu hash nesta verificação"
	if n := r.Files + r.Evidence; n > 0 {
		s = fmt.Sprintf(", e os arquivos e respostas re-verificados (%d) correspondem aos hashes registrados", n)
	}
	if r.Unmatched > 0 {
		s += fmt.Sprintf("; %d arquivo(s) de entrada mudaram ou não estão mais no lugar (seção 8)", r.Unmatched)
	}
	if f.steps["file opened"]+f.steps["export"] > 0 {
		s += "; os arquivos abertos e exportados não são lidos de novo aqui: compare-os com os hashes da seção 5"
	}
	return s
}

// crawlRow says where a crawl made by the app started, how far it could go
// and where its own log is.
func crawlRow(w func(string, ...any), e audit.Entry, f facts) {
	args, _ := e.Data["args"].([]any)
	seed := "semente " + argValue(args, "--seed")
	if argValue(args, "--resume-from-nodes") != "" {
		seed = "continuação de uma coleta anterior"
	}
	way := map[string]string{"forward": "seguindo o destino dos fundos", "backward": "seguindo a origem dos fundos", "both": "nos dois sentidos"}[argValue(args, "--direction")]
	folder := str(e.Data["run_folder"])
	end, partial := "resultado não carregado no grafo", "; resultado parcial"
	last := f.runEnd[folder].Data
	why := str(last["not_loaded"])
	if why != "" {
		end += ": " + map[string]string{"no output": "a coleta não gravou nenhum resultado", "no transactions": "nenhuma transação encontrada", "tab closed": "a aba foi fechada"}[why]
		partial = ""
	}
	if hash := str(last["audit_final_hash"]); hash != "" && why == "" {
		end = "hash final do registro " + hash
	} else if hash != "" {
		end += "; hash final do registro " + hash
	}
	if err := str(last["error"]); err != "" {
		end += "; falhou antes do fim: " + err + partial
	} else if last["stopped"] == true {
		end += "; interrompida pelo usuário" + partial
	}
	w(`<tr><th>Coleta (entrada %s)</th><td>%s: %s; profundidade %s; no máximo %s endereços; janela de %s dias; %s.<br>Parâmetros: <code>%s</code>%s<br>Registro próprio em <code>%s</code>; %s.</td></tr>
`, f.ref[e.Hash], h(strings.ToUpper(str(e.Data["chain"]))), h(seed), h(argValue(args, "--depth")), h(argValue(args, "--max-addresses")), h(argValue(args, "--window-days")), h(way), h(joinArgs(args)), h(unfollowedPT(args)), h(folder), h(end))
}

// unfollowedPT names the tokens a crawl was asked for and could not follow.
func unfollowedPT(args []any) string {
	net, _ := eth.FindNetwork(argValue(args, "--network"))
	tokens := strings.Join(slices.Collect(maps.Keys(argList(args, "--tokens"))), " ")
	f, _ := eth.ParseTokens(tokens, net)
	if len(f.Unfollowed) == 0 {
		return ""
	}
	return ". Não seguido: " + strings.Join(f.Unfollowed, ", ") + ", porque o emissor não publica contrato na rede " + net.Name + "."
}

// osintSection writes 5-A: what each OSINT run found and which sources answered.
func osintSection(w func(string, ...any), runs []osintRun, ref map[string]string) {
	if len(runs) == 0 {
		return
	}
	w(`<h2>5-A. Achados de fontes abertas (OSINT)</h2>
<p class="small">As respostas brutas de cada fonte estão preservadas como evidência no registro de cada consulta. <b>Fatos</b> são dados que qualquer pessoa pode conferir na fonte indicada, valendo para o momento da consulta (saldos mudam; a lista da OFAC é atualizada). <b>Indícios</b> são atribuições de terceiros (etiquetas, rótulos de titularidade, denúncias, menções) e devem ser confirmados por outros meios antes de servirem de conclusão.</p>`)
	for _, o := range runs {
		entry := ""
		if o.Entry != "" {
			entry = " (entrada " + ref[o.Entry] + " do registro)"
		}
		if o.Problem != "" {
			w(`<p class="bad">Consulta%s não incluída: %s.</p>`, entry, h(o.Problem))
			continue
		}
		w(`<h3>Consulta feita em %s (UTC)%s</h3>`, h(fmtTime(o.AsOf)), entry)
		if len(o.Coverage) > 0 {
			w(`<p class="small">O que cada fonte respondeu. <b>Sem resposta</b> não significa que nada exista: a fonte falhou, recusou ou não chegou a ser consultada. Fontes que não aparecem não foram pedidas nesta consulta.</p>
<table><tr><th>Fonte</th><th>Com resposta</th><th>Sem resposta</th></tr>`)
			for _, c := range o.Coverage {
				w(`<tr><td>%s</td><td>%s</td><td class="hash">%s</td></tr>`, h(c[0]), h(c[1]), h(c[2]))
			}
			w(`</table>`)
		}
		if o.Old {
			w(`<p class="small">Esta consulta é de uma versão que não registrava quais fontes responderam: o que não aparece aqui pode não ter sido verificado.</p>`)
		}
		if len(o.Rows) == 0 {
			if !o.Old {
				w(`<p>Nenhum achado a destacar nas fontes que responderam.</p>`)
			}
			continue
		}
		w(`<table><tr><th>Endereço ou transação</th><th>Rede</th><th>Fatos (na data da consulta)</th><th>Indícios a confirmar</th></tr>`)
		for _, x := range o.Rows {
			w(`<tr><td class="hash">%s</td><td>%s</td><td>%s</td><td>%s</td></tr>`, h(x.Address), h(x.Chain), list(x.Facts), list(x.Leads))
		}
		w(`</table>`)
	}
}

// findings writes sections 5-B to 5-N: what the examiner concluded, traced,
// attached and asked, from the case log.
func findings(w func(string, ...any), es []audit.Entry, f facts, r audit.Report, hopChecks map[string]string, direction string) {
	// 5-B. The examiner's verdicts on findings, from the case log.
	var verdicts []audit.Entry
	for _, e := range es {
		if e.Kind == "finding confirmed" || e.Kind == "finding rejected" {
			verdicts = append(verdicts, e)
		}
	}
	if len(verdicts) > 0 {
		w(`<h2>5-B. Conclusões do examinador</h2>
<p class="small">Indícios que o examinador confirmou ou descartou, com o fundamento informado, na ordem em que foram registrados. Indícios não listados aqui não foram confirmados.</p>
<table><tr><th>Data/hora (UTC)</th><th>Endereço ou entidade</th><th>Conclusão</th><th>Fundamento</th><th>Entrada do registro</th></tr>`)
		for _, e := range verdicts {
			v := "Confirmado"
			if e.Kind == "finding rejected" {
				v = "Descartado"
			}
			w(`<tr><td>%s</td><td class="hash">%s</td><td><b>%s:</b> %s</td><td>%s</td><td>%s</td></tr>`, h(fmtTime(e.Time)), h(str(e.Data["entity"])), v, h(str(e.Data["finding"])), h(str(e.Data["basis"])), f.ref[e.Hash])
		}
		w(`</table>`)
	}

	// 5-C. Saved traces, from the case log. A withdrawn trace stays, struck.
	withdrawn := map[string]audit.Entry{} // saved trace's hash -> the step that withdrew it
	for _, e := range es {
		if e.Kind == "trace withdrawn" {
			withdrawn[str(e.Data["trace"])] = e
		}
	}
	first := true
	for _, e := range es {
		if e.Kind != "trace saved" {
			continue
		}
		if first {
			w(`<h2>5-C. Trilhas de fundos salvas pelo examinador</h2>
<p class="small">Caminhos escolhidos pelo examinador no grafo e gravados no registro de auditoria no momento em que foram salvos. Cada linha é um endereço; a última coluna descreve a ligação que leva ao endereço da linha seguinte.</p>`)
			first = false
		}
		dir := map[string]string{"forward": "no sentido do fluxo de fundos", "backward": "no sentido inverso (do segundo endereço ao primeiro)", "mixed": "com ligações percorridas nos dois sentidos"}[str(e.Data["direction"])]
		name := h(str(e.Data["name"]))
		if x, ok := withdrawn[e.Hash]; ok {
			name = "<s>" + name + "</s>"
			dir += fmt.Sprintf("; <b>retirada pelo examinador em %s</b> (entrada %s, hash <code>%s</code>), mantida aqui porque o registro não apaga o que foi gravado", h(fmtTime(x.Time)), f.ref[x.Hash], h(x.Hash))
		}
		w(`<h3>%s</h3><p class="small">Salva em %s (entrada %s do registro, hash <code>%s</code>); caminho %s.</p>
`, name, h(fmtTime(str(e.Data["saved_at"]))), f.ref[e.Hash], h(e.Hash), dir)
		if b, ok := e.Data["bottleneck"].(map[string]any); ok {
			w(`<p class="small"><b>No máximo %s %s</b> podem ter percorrido o caminho inteiro: a ligação #%d não leva mais. É um limite superior, não o valor movimentado.</p>`,
				strings.Replace(strconv.FormatFloat(num(b["amount"]), 'f', -1, 64), ".", ",", 1), h(str(b["unit"])), int(num(b["hop"])))
		}
		w("%s", oldAmounts(e.Data))
		if m, ok := e.Data["shape"].(map[string]any); ok {
			shapeTable(w, m)
		}
		swaps, _ := e.Data["swaps"].([]any)
		for _, x := range swaps {
			s, _ := x.(map[string]any)
			w(`<p class="small"><b>Possível troca (inferida)</b> após a ligação #%d: entrou %s e saiu %s na mesma transação <code>%s</code>. Regra: um endereço que recebe um ativo e envia outro na mesma transação; não indica a taxa nem os valores trocados.</p>`,
				int(num(s["hop"])), h(str(s["in"])), h(str(s["out"])), h(str(s["tx"])))
		}
		w(`<table><tr><th>#</th><th>Endereço</th><th>Rótulo</th><th>Ligação ao próximo</th></tr>`)
		hops, _ := e.Data["hops"].([]any)
		for i, x := range hops {
			m, _ := x.(map[string]any)
			link := ""
			if l, ok := m["link"].(map[string]any); ok {
				arrow := "→"
				if f, _ := l["forward"].(bool); !f {
					arrow = "← (contra a seta)"
				}
				link = arrow + " " + str(l["label"])
				if d := str(l["date"]); d != "" {
					link += " · " + fmtTime(d)
				}
				if brl := str(l["brl"]); brl != "" {
					link += " · ≈ " + brl + " pela PTAX de venda " + str(l["ptax"])
					if n := str(l["brl_missing"]); n != "" && n != "0" {
						link += " (" + n + " transação(ões) sem data não convertida(s))"
					}
				}
				link = h(link)
				if tx := str(l["tx_hashes"]); tx != "" {
					link += `<br><span class="hash">` + h(strings.ReplaceAll(tx, "\n", " ")) + `</span>`
				}
				if i+1 < len(hops) {
					if from, to, txs := hopLink(x, hops[i+1]); hopChecks[from+to+txs] != "" {
						link += "<br>Segunda fonte: " + h(hopChecks[from+to+txs])
					}
				}
				w(`<tr><td>%d</td><td class="hash">%s</td><td>%s</td><td>%s</td></tr>`, i+1, h(str(m["value"])), h(str(m["label"])), link)
				continue
			}
			w(`<tr><td>%d</td><td class="hash">%s</td><td>%s</td><td>%s</td></tr>`, i+1, h(str(m["value"])), h(str(m["label"])), "")
		}
		w(`</table>`)
	}

	// 5-D. Hubs nobody has named: a service is likely, its owner unknown.
	tables, skipped := crawlTables(r.Dir(), f.outputs)
	if len(skipped) > 0 {
		w(`<p class="small"><b>Arquivos da coleta não usados nas seções 5-D e 5-E:</b> %s</p>`, h(strings.Join(skipped, "; ")))
	}
	if svc := unlabelledServices(tables, taggedValues(es)); len(svc) > 0 {
		w(`<h2>5-D. Prováveis serviços sem rótulo</h2>
<p class="small">Endereços que se comportam como serviço (exchange, pool, custodiante): muitas contrapartes ou muitas transações, e por isso não expandidos. Nenhum rótulo da coleta nem etiqueta aplicada no visualizador e registrada neste log os identifica. <b>Serviço provável, titular desconhecido:</b> valores que chegam a eles não devem ser atribuídos ao investigado sem outra prova.</p>
<table><tr><th>Endereço</th><th>Motivo</th><th>Remetentes distintos</th><th>Destinatários distintos</th></tr>`)
		for _, s := range svc {
			w(`<tr><td class="hash">%s</td><td>%s</td><td>%s</td><td>%s</td></tr>`, h(s[0]), h(s[1]), h(s[2]), h(s[3]))
		}
		w(`</table>`)
	}

	// 5-E. Where the crawl stopped short: leads still open.
	// Transactions an exchange reported that the graph doesn't have are leads too.
	excluded := map[string]bool{}
	if f.start != nil {
		args, _ := f.start.Data["args"].([]any)
		excluded = argList(args, "--exclude")
	}
	leads, replies := openLeads(tables, direction, excluded), [][]string{}
	for _, e := range es {
		if e.Kind != "exchange reply" {
			continue
		}
		rows, _ := e.Data["rows"].([]any)
		for _, x := range rows {
			if r, _ := x.([]any); len(r) == 4 {
				replies = append(replies, []string{str(e.Data["file"]), str(r[0]), str(r[1]), str(r[2]), str(r[3])})
				if str(r[2]) == "not_in_graph" {
					leads = append(leads, []string{str(r[1]), "informado pela exchange (tx " + str(r[0]) + "), fora do grafo"})
				}
			}
		}
	}
	if len(leads) > 0 {
		const shown = 100
		w(`<h2>5-E. Pendências da coleta</h2>
<p class="small">%d endereços onde a coleta parou antes do fim. Ligações a partir deles não foram seguidas; uma nova coleta a partir deles pode completar o caminho.</p>
<table><tr><th>Endereço</th><th>Motivo</th></tr>`, len(leads))
		for _, l := range leads[:min(len(leads), shown)] {
			w(`<tr><td class="hash">%s</td><td>%s</td></tr>`, h(l[0]), h(l[1]))
		}
		w(`</table>`)
		if len(leads) > shown {
			w(`<p class="small">Mais %d no arquivo de ligações da coleta.</p>`, len(leads)-shown)
		}
	}

	// 5-F. Files the examiner attached to entities, kept by hash.
	first = true
	for _, e := range es {
		if e.Kind != "attachment" {
			continue
		}
		if first {
			w(`<h2>5-F. Anexos de evidência</h2>
<p class="small">Arquivos anexados pelo examinador a uma entidade (por exemplo, a resposta de uma exchange), guardados na pasta do registro pelo SHA-256 e conferidos na verificação. <b>Anexos podem conter dados pessoais</b> (LGPD, Lei 13.709/2018): compartilhe-os só na medida em que o caso permitir.</p>
<table><tr><th>Data/hora</th><th>Entidade</th><th>Arquivo</th><th>SHA-256</th><th>Tamanho</th><th>Entrada</th></tr>`)
			first = false
		}
		w(`<tr><td>%s</td><td class="hash">%s</td><td>%s</td><td class="hash">%s</td><td>%s</td><td>%s</td></tr>`, h(fmtTime(e.Time)), h(str(e.Data["entity"])), h(str(e.Data["name"])), h(str(e.Data["sha256"])), h(size(num(e.Data["bytes"]))), f.ref[e.Hash])
	}
	if !first {
		w(`</table>`)
	}

	// 5-G. Where funds touched an exchange: what to ask the exchange for.
	// The app logs them from the graph, imported or crawled, before each report.
	var contacts *audit.Entry
	for i := range es {
		if es[i].Kind == "exchange contacts" {
			contacts = &es[i]
		}
	}
	if contacts != nil {
		exchangeSection(w, *contacts, f.ref[contacts.Hash])
	} else if f.viewer {
		w(`<h2>5-G. Contatos com exchanges</h2>
<p><b>Não verificado</b>: este registro não tem a verificação. Gere o relatório de novo pelo aplicativo, com o grafo aberto. Não indica ausência de contatos.</p>`)
	}

	// 5-H. What exchanges answered, checked against the graph.
	if len(replies) > 0 {
		w(`<h2>5-H. Respostas de exchanges</h2>
<p class="small">Transações informadas por exchanges em resposta a ofício, conferidas com o grafo: <b>confirmada</b> quando a transação está no grafo e toca o endereço informado; <b>endereço não está nas ligações do grafo para essa transação</b> quando ela está no grafo sem esse endereço, o que pode só significar que a coleta não seguiu essa saída; <b>fora do grafo</b> quando o grafo não a tem (listada também em 5-E). CPF e CNPJ mascarados.</p>
<table><tr><th>Arquivo</th><th>Transação</th><th>Endereço</th><th>Situação</th><th>Cliente</th></tr>`)
		pt := map[string]string{"confirmed": "confirmada", "other_address": "endereço não está nas ligações do grafo para essa transação", "not_in_graph": "fora do grafo"}
		const shown = 100
		for _, r := range replies[:min(len(replies), shown)] {
			w(`<tr><td>%s</td><td class="hash">%s</td><td class="hash">%s</td><td>%s</td><td>%s</td></tr>`, h(r[0]), h(r[1]), h(r[2]), h(pt[r[3]]), h(r[4]))
		}
		w(`</table>`)
		if len(replies) > shown {
			w(`<p class="small">E mais %d no registro de auditoria.</p>`, len(replies)-shown)
		}
	}

	// 5-I. Assets moved into state-held wallets, as the examiner recorded them.
	first = true
	for _, e := range es {
		if e.Kind != "asset seized" {
			continue
		}
		if first {
			w(`<h2>5-I. Inventário de ativos apreendidos</h2>
<p class="small">Registrados pelo examinador no visualizador. Valor em reais pela PTAX de venda do dia (apenas USDT e USDC). Endereços monitorados: o visualizador alerta qualquer movimentação.</p>
<table><tr><th>Endereço</th><th>Ativo</th><th>Quantidade</th><th>Data</th><th>Bloco</th><th>Transação de entrada</th><th>Valor na data (PTAX)</th><th>Depositário</th><th>Monitorado</th></tr>`)
			first = false
		}
		val := orDash(str(e.Data["brl"]))
		if p := str(e.Data["ptax"]); p != "" {
			val += " (" + p + ")"
		}
		tx := h(orDash(str(e.Data["txid"])))
		if c := str(e.Data["txid_in_graph"]); c != "" {
			tx += `<br><span class="small">` + h(map[string]string{"not in the graph": "fora do grafo", "touches this address": "no grafo, toca este endereço",
				"in the graph, not touching this address": "no grafo, sem tocar este endereço: confira o hash"}[c]) + `</span>`
		}
		watched := "não"
		if b, _ := e.Data["watched"].(bool); b {
			watched = "sim"
		}
		w(`<tr><td class="hash">%s</td><td>%s</td><td>%s</td><td>%s</td><td>%s</td><td class="hash">%s</td><td>%s</td><td>%s</td><td>%s</td></tr>`, h(str(e.Data["address"])), h(str(e.Data["asset"])),
			strings.Replace(strconv.FormatFloat(num(e.Data["amount"]), 'f', -1, 64), ".", ",", 1), h(str(e.Data["date"])), h(orDash(str(e.Data["block"]))), tx, h(val), h(orDash(str(e.Data["depositary"]))), watched)
	}
	if !first {
		w(`</table>`)
	}

	// 5-J. The court's questions, answered in the examiner's own words.
	quesitos := map[int]int{}              // the index of the last entry for each number
	listed := func(v any, s string) bool { // whether a logged list of strings has s
		l, _ := v.([]any)
		return slices.ContainsFunc(l, func(x any) bool { return str(x) == s })
	}
	for i, e := range es {
		if e.Kind == "quesito" {
			quesitos[int(num(e.Data["number"]))] = i
		}
	}
	if len(quesitos) > 0 {
		w(`<h2>5-J. Quesitos</h2>
<p class="small">Perguntas do juízo ou da autoridade requisitante, com a resposta escrita pelo examinador e os registros em que ela se apoia, identificados pela entrada e pelo hash no registro de auditoria. A ferramenta não redige conclusões.</p>`)
		for _, n := range slices.Sorted(maps.Keys(quesitos)) {
			e := es[quesitos[n]]
			w(`<h3>Quesito %d</h3><p><b>%s</b></p><p>Resposta do examinador: %s</p>`, n, h(str(e.Data["question"])), h(str(e.Data["answer"])))
			var basis []string
			for _, x := range es[:quesitos[n]] { // only records made before the answer
				switch {
				// by hash; logs before 0.44 cite traces by name
				case x.Kind == "trace saved" && (listed(e.Data["traces"], x.Hash) || listed(e.Data["traces"], str(x.Data["name"]))):
					basis = append(basis, h(fmt.Sprintf("trilha “%s” (entrada %s, hash %s)", str(x.Data["name"]), f.ref[x.Hash], x.Hash)))
				case (x.Kind == "attachment" || strings.HasPrefix(x.Kind, "finding ")) && listed(e.Data["entities"], str(x.Data["entity"])):
					what := "conclusão: " + str(x.Data["finding"])
					if x.Kind == "attachment" {
						what = "anexo " + str(x.Data["name"]) + ", SHA-256 " + str(x.Data["sha256"])
					}
					basis = append(basis, h(fmt.Sprintf("%s, %s (entrada %s, hash %s)", str(x.Data["entity"]), what, f.ref[x.Hash], x.Hash)))
				}
			}
			if len(basis) > 0 {
				w(`<ul class="small"><li>%s</li></ul>`, strings.Join(basis, "</li><li>"))
			}
		}
	}

	// 5-K. Where several victims' money paths meet, from the latest analysis.
	var conv *audit.Entry
	for i := range es {
		if es[i].Kind == "convergence" {
			conv = &es[i]
		}
	}
	if conv != nil {
		victims, _ := conv.Data["victims"].([]any)
		top, _ := conv.Data["top"].([]any)
		w(`<h2>5-K. Convergência de vítimas</h2>
<p class="small">Endereços que mais vítimas (%d sementes que o examinador marcou como vítimas) alcançam no grafo, seguindo as ligações em ordem de tempo (entrada %s do registro). <b>Conta caminhos, não valores</b>: um endereço alcançável a partir de uma vítima pode não ter recebido nenhum recurso dela.</p>`, len(victims), f.ref[conv.Hash])
		if b, _ := conv.Data["services_left_out"].(bool); b {
			w(`<p class="small">Concentradores e serviços conhecidos (exchanges, DeFi, mixers, pela biblioteca de etiquetas ou pelo OSINT) foram deixados de fora.</p>`)
		}
		if len(top) == 0 {
			w(`<p>Nenhum endereço é alcançado por mais de uma vítima.</p>`)
		}
		for _, x := range top {
			t, _ := x.(map[string]any)
			paths, _ := t["paths"].([]any)
			tag := ""
			if s := str(t["tag"]); s != "" {
				tag = " (" + h(s) + ")"
			}
			w(`<h3 class="hash">%s%s</h3><p class="small">Alcançado por %d vítimas:</p><ul class="small">`, h(str(t["address"])), tag, int(num(t["victims"])))
			for _, p := range paths {
				hops, _ := p.([]any)
				labels := make([]string, len(hops))
				for i, hp := range hops {
					labels[i] = h(str(hp))
				}
				w(`<li class="hash">%s</li>`, strings.Join(labels, " → "))
			}
			w(`</ul>`)
		}
		if n := int(num(conv.Data["more"])); n > 0 {
			w(`<p class="small">E mais %d endereços alcançados por 2 ou mais vítimas.</p>`, n)
		}
	}

	// 5-M. The Banco Central's lists of virtual-asset providers, latest lookup.
	var bcb *audit.Entry
	for i := range es {
		if es[i].Kind == "bcb lists" {
			bcb = &es[i]
		}
	}
	if bcb != nil {
		bcbSection(w, *bcb, f.ref[bcb.Hash])
	}

	// 5-L. Entities every time-ordered route between two ends passes through.
	var routes []audit.Entry
	for _, e := range es {
		if e.Kind == "routes between" {
			routes = append(routes, e)
		}
	}
	if len(routes) > 0 {
		w(`<h2>5-L. Pontos de passagem entre dois endereços</h2>
<p class="small">Fato estrutural do grafo coletado, não do dinheiro: um endereço não expandido pela coleta pode abrir outro caminho.</p>`)
	}
	for _, e := range routes[max(0, len(routes)-20):] {
		ch, ok := e.Data["chokepoints"].([]any)
		var text string
		switch {
		case !ok:
			text = "subgrafo grande demais para testar pontos de passagem (mais de 500 entidades)."
		case len(ch) == 0:
			text = "nenhuma entidade isolada está em todos os caminhos em ordem temporal encontrados."
		default:
			names := make([]string, len(ch))
			for i, x := range ch {
				names[i] = "<code>" + h(str(x)) + "</code>"
			}
			text = "todos os caminhos em ordem temporal encontrados no grafo coletado passam por " + strings.Join(names, ", ") + "."
		}
		w(`<p class="small">De <code>%s</code> até <code>%s</code> (entrada %s; %d entidades e %d ligações conectam os dois; %d ligações ocultas por filtros): %s</p>`,
			h(str(e.Data["from"])), h(str(e.Data["to"])), f.ref[e.Hash], int(num(e.Data["entities"])), int(num(e.Data["links"])), int(num(e.Data["links_hidden_by_filters"])), text)
		if l, n := int(num(e.Data["links_hidden_by_filters"])), int(num(e.Data["entities_hidden_by_filters"])); l+n > 0 {
			w(`<p class="small"><b>%d ligações e %d entidades ocultas por filtros ficaram de fora</b>: o limite real pode ser maior, e pode haver caminhos que não passam pelos pontos listados.</p>`, l, n)
		}
		if m, ok := e.Data["max_flow"].(map[string]any); ok {
			w(`<p class="small"><b>No máximo %s %s</b> podem ter ido de <code>%s</code> a <code>%s</code> pelas transações do grafo coletado, somando todos os caminhos em ordem temporal. É um limite superior, não o valor movimentado; %d transação(ões) sem data foram admitidas em qualquer momento.</p>`,
				strings.Replace(strconv.FormatFloat(num(m["amount"]), 'f', -1, 64), ".", ",", 1), h(str(m["unit"])), h(str(e.Data["from"])), h(str(e.Data["to"])), int(num(m["undated_transactions"])))
			w("%s", oldAmounts(e.Data))
		}
	}
	if len(routes) > 20 {
		w(`<p class="small">E mais %d análises anteriores no registro (seção 7).</p>`, len(routes)-20)
	}

	// 5-N. The graph's entities on the saved OFAC list, checked before each
	// report the app writes. A case log without the check says so.
	var sanctions *audit.Entry
	for i := range es {
		if es[i].Kind == "sanctions check" {
			sanctions = &es[i]
		}
	}
	if sanctions != nil {
		sanctionsSection(w, sanctions.Data, f.ref[sanctions.Hash])
	} else if f.viewer {
		w(`<h2>5-N. Lista de sanções da OFAC</h2>
<p><b>Não verificado</b>: este registro não tem a verificação. Gere o relatório de novo pelo aplicativo, com o grafo aberto. Não indica ausência de registro.</p>`)
	}
}

func viewOnly(es []audit.Entry) string {
	for _, e := range es {
		if e.Kind == "view only" {
			if l, _ := e.Data["locked"].(bool); l {
				return "sim, bloqueado durante toda a sessão"
			}
			if on, _ := e.Data["on"].(bool); on {
				return "ativado em parte da sessão"
			}
		}
	}
	return "não utilizado"
}

func ptStatus(t audit.ProofCheck) string {
	s := t.Status
	switch {
	case strings.HasPrefix(s, "anchored in Bitcoin block"):
		return "ancorado no bloco " + strings.TrimPrefix(s, "anchored in Bitcoin block ") + " do Bitcoin (conferido)"
	case strings.HasPrefix(s, "signed by the authority"):
		return "assinado pela autoridade (assinatura conferida)"
	case strings.HasPrefix(s, "pending"):
		return "pendente: aguardando confirmação no Bitcoin (algumas horas); rode verify --online depois"
	case strings.HasPrefix(s, "complete (Bitcoin block"):
		return "completo; conferir com verify --online"
	}
	return s
}

func ptICP(d string) string {
	if strings.HasPrefix(d, "no ") {
		return "sem certificado da ICP-Brasil"
	}
	return "declara ICP-Brasil (cadeia não conferida)"
}

var kindsPT = map[string]string{
	"start": "início", "end": "fim", "request": "requisição", "response": "resposta",
	"input": "arquivo de entrada", "output": "arquivo de saída", "out": "saída", "err": "mensagem",
	"file opened": "arquivo aberto", "graph loaded": "grafo carregado", "session restored": "sessão restaurada", "tab switched": "aba trocada", "tab closed": "aba fechada",
	"export": "exportação", "attachment": "anexo", "view only": "somente leitura", "trace path": "caminho traçado",
	"crawl started": "coleta iniciada", "osint started": "consulta OSINT iniciada", "bridge lookup": "consulta a pontes", "ptax lookup": "consulta à PTAX", "bcb lists": "consulta às listas do Banco Central", "watch checked": "verificação de endereços monitorados", "crawl loaded": "coleta carregada", "crawl ended": "coleta encerrada sem carregar", "labels applied": "rótulos aplicados",
	"rows pasted": "linhas coladas", "undo": "desfazer", "copied to clipboard": "copiado",
	"audit log verified": "registro verificado", "routes between": "caminhos entre dois endereços", "trace withdrawn": "trilha retirada", "exchange contacts": "contatos com exchanges", "sanctions check": "verificação da lista da OFAC",
}

// An amount in Bitcoin, or in a coin whose transactions can fail.
var (
	bitcoinAmount = regexp.MustCompile(`\d BTC\b`)
	coinAmount    = regexp.MustCompile(`(?i)\d (ETH|BNB|POL|AVAX|CELO|TRX|native)\b`)
)

// oldAmounts warns about a saved trace, route or exchange contact whose graph
// did not cap each Bitcoin link at what its sender put in (before v0.48.0), or
// may count failed transactions (before v0.54.0).
func oldAmounts(d map[string]any) string {
	capped, _ := d["btc_capped"].(bool)
	noFailed, _ := d["no_failed"].(bool)
	flow, _ := d["max_flow"].(map[string]any)
	amounts := "0 " + str(flow["unit"])
	hops, _ := d["hops"].([]any)
	for _, x := range hops {
		hop, _ := x.(map[string]any)
		link, _ := hop["link"].(map[string]any)
		amounts += "\n" + str(link["label"])
	}
	rows, _ := d["rows"].([]any) // exchange contacts
	for _, x := range rows {
		row, _ := x.(map[string]any)
		amounts += "\n0 " + str(row["unit"])
	}
	warning := ""
	if !capped && bitcoinAmount.MatchString(amounts) {
		warning += `<p class="small"><b>Os valores em Bitcoin acima e nas ligações podem estar incorretos:</b> o grafo desta análise foi salvo antes da versão 0.48.0, veio de um arquivo que não informa como foram calculados ou tem transações com linhas incompletas. Em transações com vários remetentes, cada ligação podia mostrar a saída inteira, e não o limite do que o remetente colocou. Importe de novo o CSV da coleta em uma aba nova e refaça a análise antes de usar estes valores.</p>`
	}
	if !noFailed && coinAmount.MatchString(amounts) {
		warning += `<p class="small"><b>Os valores em ETH, TRX e outras moedas nativas acima e nas ligações podem incluir transações que falharam e não moveram dinheiro:</b> o grafo desta análise foi salvo antes da versão 0.54.0 ou veio de um arquivo que não informa como foram calculados. Importe de novo o CSV da coleta em uma aba nova e refaça a análise antes de usar estes valores.</p>`
	}
	return warning
}

// shapeTable prints a saved trace's shape metrics, each with its formula.
func shapeTable(w func(string, ...any), m map[string]any) {
	pct := func(k string) string {
		return strings.Replace(strconv.FormatFloat(100*num(m[k]), 'f', 1, 64), ".", ",", 1) + "%"
	}
	hours := func(k string) string {
		if hr := num(m[k]); hr >= 48 {
			return strings.Replace(strconv.FormatFloat(hr/24, 'f', 1, 64), ".", ",", 1) + " dias"
		}
		return strings.Replace(strconv.FormatFloat(num(m[k]), 'f', 1, 64), ".", ",", 1) + " h"
	}
	n := int(num(m["hops"]))
	w(`<p class="small">Forma do caminho: descreve o tempo e o valor dos saltos; não indica ilicitude.</p>`)
	w(`<table><tr><th>Medida</th><th>Valor</th><th>Fórmula</th><th>Leitura</th></tr>`)
	for _, r := range [][4]string{
		{"Saltos", strconv.Itoa(n), "número de ligações", fmt.Sprintf("O caminho tem %d ligações.", n)},
		{"Duração total", hours("span_h"), "t(última) − t(primeira)", "Do primeiro ao último salto passaram " + hours("span_h") + "."},
		{"Maior espera", hours("dwell_h"), "máx(tᵢ − tᵢ₋₁)", fmt.Sprintf("A maior pausa entre dois saltos foi de %s, antes da ligação #%d.", hours("dwell_h"), int(num(m["dwell_hop"])))},
		{"Retido ao final", "no máximo " + pct("retained"), "mín(aᵢ) ÷ a₁", "No máximo " + pct("retained") + " do valor da primeira ligação chegou ao fim."},
	} {
		w(`<tr><td>%s</td><td>%s</td><td>%s</td><td>%s</td></tr>`, r[0], r[1], h(r[2]), h(r[3]))
	}
	if m["median_retention"] != nil { // a single hop has no retention between hops
		w(`<tr><td>Retenção mediana por salto</td><td>%s</td><td>mediana de mín(1, aᵢ ÷ aᵢ₋₁), sem CoinJoin</td><td>Em um salto típico, seguiu no máximo %s do valor anterior.</td></tr>`, pct("median_retention"), pct("median_retention"))
	}
	w(`</table>`)
}

var ptBlackEvent = map[string]string{"AddedBlackList": "incluído", "RemovedBlackList": "removido", "DestroyedBlackFunds": "fundos destruídos"}

func ptKind(k string) string {
	if v, ok := kindsPT[k]; ok {
		return v
	}
	return k
}

var (
	writtenID = regexp.MustCompile(`\b\d{3}\.\d{3}\.\d{3}-\d{2}\b|\b\d{2}\.\d{3}\.\d{3}/\d{4}-\d{2}\b`)
	idProp    = regexp.MustCompile(`(?i)\["[^"]*(cpf|cnpj)[^"]*","(\\.|[^"\\])*"`)
	bareID    = regexp.MustCompile(`\b\d{9,14}\b`)
)

// maskIDs hides the CPF and CNPJ in a step's data, as withMaskedIds does in
// app.js: written with dots, or bare in a property named CPF or CNPJ.
func maskIDs(s string) string {
	mask := func(id string) string {
		d := strings.NewReplacer(".", "", "-", "", "/", "").Replace(id)
		if len(d) <= 11 || strings.HasPrefix(d, "000") { // banks drop a CPF's leading zeros, or add more
			d = fmt.Sprintf("%014s", d)[3:]
			return "***." + d[3:6] + "." + d[6:9] + "-**"
		}
		d = fmt.Sprintf("%014s", d)
		return "**." + d[2:5] + "." + d[5:8] + "/****-**"
	}
	s = writtenID.ReplaceAllStringFunc(s, mask)
	return idProp.ReplaceAllStringFunc(s, func(p string) string { return bareID.ReplaceAllStringFunc(p, mask) })
}

func summary(e audit.Entry) string {
	d := e.Data
	switch e.Kind {
	case "request":
		return str(d["method"]) + " " + str(d["url"])
	case "response":
		if s := str(d["error"]); s != "" {
			return "erro: " + s
		}
		return fmt.Sprintf("HTTP %s, %s, SHA-256 %s", str(d["status"]), size(num(d["bytes"])), str(d["sha256"]))
	case "out", "err":
		return str(d["line"]) + str(d["text"])
	case "start":
		return str(d["tool"]) + " " + str(d["version"])
	}
	keys := make([]string, 0, len(d))
	for k := range d {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := []string{}
	for _, k := range keys {
		v := maskIDs(str(d[k]))
		if len(v) > 160 {
			v = v[:160] + "…"
		}
		parts = append(parts, k+": "+v)
	}
	return strings.Join(parts, "; ")
}

func num(v any) float64 { f, _ := v.(float64); return f }

func size(n float64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", n/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", n/(1<<10))
	}
	return fmt.Sprintf("%d bytes", int64(n))
}

func fmtTime(s string) string {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return s
	}
	return t.UTC().Format("02/01/2006 15:04:05.000")
}

func endTime(e *audit.Entry) string {
	if e == nil {
		return "não encerrado"
	}
	st := str(e.Data["status"])
	if v, ok := map[string]string{"finished": "concluída", "stopped": "interrompida pelo usuário", "failed": "falhou", "app closed": "aplicativo fechado"}[st]; ok {
		st = v
	}
	return fmtTime(e.Time) + " (" + st + ")"
}

func closedPT(closed, viewer bool) string {
	if closed {
		return "sim"
	}
	if viewer {
		return "não (o aplicativo ainda estava aberto, ou foi interrompido, quando este relatório foi gerado)"
	}
	return "não (a coleta pode ter sido interrompida)"
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

func joinArgs(a []any) string {
	s := make([]string, len(a))
	for i, x := range a {
		s[i] = str(x)
	}
	return strings.Join(s, " ")
}

func argValue(a []any, name string) string {
	for i, x := range a {
		s := str(x)
		if s == name && i+1 < len(a) {
			return str(a[i+1])
		}
		if strings.HasPrefix(s, name+"=") {
			return strings.TrimPrefix(s, name+"=")
		}
	}
	return ""
}

// argList is the set of a list option's values, in lower case.
func argList(a []any, name string) map[string]bool {
	out, inside := map[string]bool{}, false
	for _, x := range a {
		s := str(x)
		if strings.HasPrefix(s, "--") {
			var option string
			option, s, _ = strings.Cut(s, "=")
			inside = option == name
		}
		if inside && s != "" {
			out[strings.ToLower(s)] = true
		}
	}
	return out
}

func hostList(m map[string]int) string {
	if len(m) == 0 {
		return "—"
	}
	return strings.Join(sortedKeys(m), ", ")
}

func sortedKeys(m map[string]int) []string {
	k := make([]string, 0, len(m))
	for x := range m {
		k = append(k, x)
	}
	sort.Strings(k)
	return k
}

func stepList(m map[string]int) string {
	parts := []string{}
	for _, k := range sortedKeys(m) {
		if k == "start" || k == "end" {
			continue
		}
		parts = append(parts, fmt.Sprintf("%s (%d)", ptKind(k), m[k]))
	}
	if len(parts) == 0 {
		return "nenhuma"
	}
	return strings.Join(parts, ", ")
}

// list renders lines as an HTML list, or a dash.
func list(ls []string) string {
	if len(ls) == 0 {
		return "—"
	}
	var b strings.Builder
	b.WriteString(`<ul class="cell">`)
	for _, l := range ls {
		b.WriteString("<li>" + h(l) + "</li>")
	}
	b.WriteString("</ul>")
	return b.String()
}

// exchangeSection prints an "exchange contacts" step: the graph's transactions
// with addresses attributed to an exchange, and what to ask it for.
func exchangeSection(w func(string, ...any), e audit.Entry, ref string) {
	rows, _ := e.Data["rows"].([]any)
	w(`<h2>5-G. Contatos com exchanges</h2>`)
	if len(rows) == 0 {
		w(`<p>Nenhuma transação do grafo com endereço atribuído a uma exchange, como estava ao gerar o relatório (entrada %s do registro). Só indica que nenhuma etiqueta ou consulta aponta uma; não afasta o contato.</p>`, ref)
		return
	}
	w(`<p class="small">Transações do grafo com endereços que uma etiqueta ou o OSINT atribui a uma exchange, ou que o visualizador apontou como provável endereço de depósito (um palpite), como estavam ao gerar o relatório (entrada %s do registro). Base para pedir dados à exchange. Ligações de tokens falsos ou só de provável envenenamento de endereço ficam de fora. Em Bitcoin, o valor é um limite superior: uma transação pode ter vários remetentes e destinatários; fica em branco quando o grafo não guarda o total que passou pelo endereço. Horário oficial de Brasília (America/Sao_Paulo), com o horário de verão vigente até 2019.</p>
<table><tr><th>Exchange</th><th>Endereço</th><th>Sentido</th><th>Outra parte</th><th>Transação</th><th>Data/hora (UTC)</th><th>Data/hora (Brasília)</th><th>Valor</th></tr>`, ref)
	for _, x := range rows {
		r, _ := x.(map[string]any)
		way := "saiu da exchange para"
		if in, _ := r["received"].(bool); in {
			way = "entrou na exchange, vindo de"
		}
		other := h(str(r["other"]))
		if n := int(num(r["others"])); n > 1 {
			other += fmt.Sprintf(" e mais %d", n-1)
		}
		utc, brt := str(r["date"]), ""
		if t, err := time.Parse(time.RFC3339, utc); err == nil {
			utc, brt = t.UTC().Format(time.DateTime), t.In(brasilia).Format(time.DateTime)
		}
		amount := ""
		if v := num(r["amount"]); v > 0 {
			amount = strings.Replace(strconv.FormatFloat(v, 'f', -1, 64), ".", ",", 1) + " " + str(r["unit"])
		}
		exchange := h(str(r["exchange"]))
		if s := str(r["source"]); s != "" {
			exchange += `<br><span class="small">fonte: ` + h(s) + `</span>`
		}
		w(`<tr><td>%s</td><td class="hash">%s</td><td>%s</td><td class="hash">%s</td><td class="hash">%s</td><td>%s</td><td>%s</td><td>%s</td></tr>`,
			exchange, h(str(r["address"])), way, other, h(orDash(str(r["tx"]))), h(orDash(utc)), h(orDash(brt)), h(orDash(amount)))
	}
	w(`</table>`)
	if n := int(num(e.Data["more"])); n > 0 {
		w(`<p class="small">E mais %d no grafo.</p>`, n)
	}
	w("%s", oldAmounts(e.Data))
	w(`<p class="small"><b>Dados a solicitar à exchange, por endereço:</b> titular da conta (nome, CPF ou CNPJ) e dados cadastrais e de KYC; endereços de depósito atribuídos à conta; histórico de depósitos e saques, com hashes, valores e datas; contas bancárias e chaves PIX vinculadas; registros de acesso (IP, porta lógica, data e hora com fuso) e dispositivos usados.</p>`)
}

// sanctionsSection prints a "sanctions check" step: the graph's entities on
// the saved OFAC list, or that they were not checked.
func sanctionsSection(w func(string, ...any), d map[string]any, ref string) {
	n := int(num(d["entities"]))
	compared := n
	if v, ok := d["addresses"]; ok { // older logs count the entities only
		compared = int(num(v))
	}
	w(`<h2>5-N. Lista de sanções da OFAC</h2>`)
	problem := str(d["error"])
	switch {
	case problem != "":
	case n == 0:
		problem = "o grafo estava vazio"
	case str(d["list_saved"]) == "":
		problem = "nenhuma cópia da lista estava salva neste computador"
	}
	if problem != "" {
		w(`<p><b>Não verificado</b> (entrada %s do registro): %s. Não indica ausência de registro.</p>`, ref, h(problem))
		return
	}
	w(`<p class="small">Comparação exata do nome exibido de cada uma das %d entidades do grafo (o endereço, salvo se foi renomeada), de qualquer rede, como estava ao gerar o relatório (entrada %s do registro), com os endereços de criptoativos da lista SDN da OFAC (Tesouro dos EUA). Cópia da lista salva em %s (UTC), SHA-256 <code>%s</code>. A lista é atualizada: confira a versão vigente. Ela traz só os endereços que a OFAC conhece, e não constar dela não afasta ligação com pessoa sancionada.</p>`,
		n, ref, h(fmtTime(str(d["list_saved"]))), h(str(d["list_sha256"])))
	var listed map[string][]osint.Sanction
	logged, _ := json.Marshal(d["listed"])
	if err := json.Unmarshal(logged, &listed); err != nil {
		w(`<p class="bad">As correspondências registradas não puderam ser lidas: %s.</p>`, h(err.Error()))
		return
	}
	if compared < n {
		w(`<p><b>%d entidades não foram verificadas:</b> o nome exibido não é um endereço (foram renomeadas, ou são pessoas, contas ou transações).</p>`, n-compared)
	}
	if len(listed) == 0 {
		if compared > 0 {
			w(`<p>Nenhuma das %d consta da lista.</p>`, compared)
		}
		return
	}
	w(`<table><tr><th>Endereço</th><th>Consta como</th></tr>`)
	for _, a := range slices.Sorted(maps.Keys(listed)) {
		var names []string
		for _, s := range listed[a] {
			names = append(names, fmt.Sprintf("%s (programas %s; registro SDN %s)", s.Name, strings.Join(s.Programs, ", "), s.UID))
		}
		w(`<tr><td class="hash">%s</td><td>%s</td></tr>`, h(a), list(names))
	}
	w(`</table>`)
}

// bcbSection prints a "bcb lists" step: each CNPJ root's listings, or
// inconclusive for all when the lookup failed.
func bcbSection(w func(string, ...any), e audit.Entry, ref string) {
	d := e.Data
	w(`<h2>5-M. Listas do Banco Central (Res. BCB 520)</h2>
<p class="small">Situação nas listas publicadas pelo Banco Central (art. 22 / art. 88, Res. BCB 520), consultadas em %s (entrada %s; respostas guardadas com SHA-256 em <code>%s</code>). Não é certidão; a fonte não informa a data da lista. Busca apenas pela raiz do CNPJ (8 dígitos) registrada pelo examinador na entidade.</p>`,
		h(fmtTime(str(d["consulted_at"]))), ref, h(str(d["run_folder"])))
	if b, _ := d["inconclusive"].(bool); b {
		w(`<p><b>Inconclusivo</b> para todos os CNPJs consultados: %s</p>`, h(str(d["error"])))
		return
	}
	c, _ := d["counts"].(map[string]any)
	w(`<p class="small">Itens nas listas: art. 22: %d; art. 88: %d.</p><table><tr><th>Raiz do CNPJ</th><th>Situação</th></tr>`, int(num(c["art. 22"])), int(num(c["art. 88"])))
	rs, _ := d["results"].(map[string]any)
	roots := slices.Sorted(maps.Keys(rs))
	for _, r := range roots[:min(50, len(roots))] {
		var where []string
		ls, _ := rs[r].([]any)
		for _, x := range ls {
			m, _ := x.(map[string]any)
			where = append(where, h(strings.Trim(str(m["list"])+": "+str(m["title"])+", "+str(m["kind"])+", "+str(m["phase"]), ", ")))
		}
		if len(where) == 0 {
			where = []string{"não consta em nenhuma das duas listas"}
		}
		w(`<tr><td class="hash">%s</td><td>%s</td></tr>`, h(r), strings.Join(where, "<br>"))
	}
	w(`</table>`)
	if len(roots) > 50 {
		w(`<p class="small">E mais %d raízes de CNPJ (seção 7).</p>`, len(roots)-50)
	}
	if u, _ := d["unrecognised"].([]any); len(u) > 0 {
		var docs []string
		for _, x := range u[:min(50, len(u))] {
			docs = append(docs, h(str(x)))
		}
		w(`<p>CNPJ não reconhecido (nem raiz de 8 nem CNPJ de 14 dígitos): não consultado (%d): %s</p>`, len(u), strings.Join(docs, "; "))
		if len(u) > 50 {
			w(`<p class="small">E mais %d.</p>`, len(u)-50)
		}
	}
}
