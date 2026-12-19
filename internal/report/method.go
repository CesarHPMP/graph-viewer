package report

import (
	"html"
	"strings"
)

// method is one heuristic the annex describes, shown only when the log says it ran.
type method struct {
	ran  func(chain, args string, steps map[string]int) bool
	text string
}

var methods = []method{
	{func(c, a string, _ map[string]int) bool {
		return isCrawl(c) && !strings.Contains(a, "--no-hub-detection")
	},
		`<b>Hub / terminal.</b> Endereços com mais contrapartes que o limite na janela de tempo (ou contratos) não são expandidos. Indicam um provável serviço (exchange, pool), não quem o opera.`},
	{func(c, _ string, _ map[string]int) bool { return c == "btc" },
		`<b>Provável troco.</b> Num pagamento com duas saídas, a saída com o mesmo tipo de script das entradas, ou de valor não redondo, é marcada como provável troco. É só um rótulo e nunca agrupa endereços. Regras de troco envelhecem com as carteiras; somadas ao agrupamento por entradas comuns, erraram em média 64,7% em dados simulados (Gong, Chow e Yiu, DFRWS USA 2025).`},
	{func(_, a string, _ map[string]int) bool { return strings.Contains(a, "--analyze") },
		`<b>CoinJoin.</b> Transação com entradas de vários endereços e ao menos três saídas de valor idêntico. Suas entradas não são agrupadas e suas saídas não se distinguem: a trilha através dela deve ser tratada como interrompida.`},
	{func(_, a string, _ map[string]int) bool { return strings.Contains(a, "--analyze") },
		`<b>Agrupamento por entradas comuns.</b> Endereços gastos juntos numa transação (exceto CoinJoin) podem ter o mesmo dono. Frente a dados de titularidade reportados por exchanges europeias, a precisão sobre agrupamentos completos foi de apenas 0,36 (Müller et al., 2026, arXiv 2607.07414), e outro estudo mediu 22,7% de falsos positivos (Schnoering et al., 2026, arXiv 2609.01942). <b>Agrupamentos são pistas de investigação, não prova de identidade.</b>`},
	{func(_, a string, _ map[string]int) bool { return strings.Contains(a, "--analyze") },
		`<b>Cadeias de descascamento (peel chains).</b> Três ou mais pagamentos seguidos em que cada um gasta um único endereço em duas saídas, e a maior segue para o pagamento seguinte, recebem o agrupamento <code>peel:</code> e o primeiro endereço. Endereços já agrupados por entradas comuns mantêm esse agrupamento. É uma heurística: <b>uma pista de investigação, não prova de identidade.</b>`},
	{func(_, a string, s map[string]int) bool {
		return strings.Contains(a, "--lookup-labels") || strings.Contains(a, "--label-csv") || s["tags applied"]+s["labels applied"] > 0
	}, `<b>Rótulos de terceiros</b> (CryptoLabel, TagPacks do GraphSense, arquivos de rótulos). Indicam quem a fonte diz estar por trás do endereço, com a fonte e a data de cada rótulo. Mesmo ferramentas comerciais cobriram só de 24,5% a 94,9% dos serviços apreendidos estudados (Ghost Clusters, USENIX Security 2025).`},
	{func(_, _ string, s map[string]int) bool { return s["tags applied"] > 0 },
		`<b>Provável endereço de depósito.</b> Um endereço cujas saídas vão todas para uma mesma exchange rotulada é marcado como provável depósito, um palpite, até o examinador confirmá-lo com o fundamento (seção 5-B).`},
	{func(c, _ string, _ map[string]int) bool { return c == "bridge" },
		`<b>Travessia de pontes (bridges).</b> O destino vem do registro do próprio explorador da ponte (LayerZero, Wormhole, Across, Circle CCTP, deBridge) para a transação de origem. Quando o explorador não informa o valor, ele é tomado da transação de origem já presente no grafo.`},
	{func(_, _ string, s map[string]int) bool { return s["trace path"]+s["trace saved"] > 0 },
		`<b>Trilha de fundos.</b> Segue o dinheiro só por transações datadas na chegada a cada endereço ou depois; transações sem data podem ter ocorrido a qualquer momento. Mostra um caminho possível, não o único, nem prova que os mesmos valores o percorreram.`},
}

func isCrawl(chain string) bool { return chain == "btc" || chain == "eth" || chain == "tron" }

// methodology is the annex naming each heuristic the log shows was used, its
// published error rate, and the limits that hold for every analysis.
func methodology(f facts, version string) string {
	chain, args := "", ""
	if f.start != nil {
		chain = str(f.start.Data["chain"])
		if a, ok := f.start.Data["args"].([]any); ok {
			args = joinArgs(a)
		}
	}
	var b strings.Builder
	b.WriteString(`<h2>Anexo — Metodologia e limites</h2><ul class="small">`)
	for _, m := range methods {
		if m.ran(chain, args, f.steps) {
			b.WriteString(`<li>` + m.text + `</li>`)
		}
	}
	b.WriteString(`<li><b>Ausência de rótulo.</b> Um endereço sem rótulo não significa que não haja uma exchange ou outro serviço por trás dele.</li>
<li><b>Fontes de dados.</b> Os servidores da seção 4, cujas respostas brutas ficam guardadas como evidência com seu SHA-256.</li>
<li><b>Ferramenta.</b> Graph Viewer ` + html.EscapeString(version) + `, código aberto em github.com/CesarHPMP/graph-viewer.</li>
<li><b>Reprodução.</b> Qualquer pessoa pode refazer a verificação com os comandos da seção 9.</li></ul>`)
	return b.String()
}
