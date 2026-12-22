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
		`<b>Hub / terminal.</b> Endereços com mais contrapartes que o limite (em Bitcoin e nas redes EVM, em todo o histórico lido; em Tron, na janela de tempo) não são expandidos, nem contratos das redes EVM. Indicam um provável serviço (exchange, pool), não quem o opera; os que nenhum rótulo identifica aparecem na seção 5-D.`},
	{func(c, _ string, _ map[string]int) bool { return c == "btc" },
		`<b>Provável troco.</b> Num pagamento com duas saídas, a saída com o mesmo tipo de script das entradas, ou de valor não redondo, é marcada como provável troco. É só um rótulo e nunca agrupa endereços. Regras de troco envelhecem com as carteiras; somadas ao agrupamento por entradas comuns, erraram em média 64,7% em dados simulados (Gong, Chow e Yiu, 2025).`},
	{func(_, a string, _ map[string]int) bool { return strings.Contains(a, "--analyze") },
		`<b>CoinJoin.</b> Transação com entradas de vários endereços e ao menos três saídas de valor idêntico. Suas entradas não são agrupadas e suas saídas não se distinguem: a trilha através dela deve ser tratada como interrompida. Uma transação posterior que gasta juntas duas ou mais saídas de CoinJoin é marcada como <i>post-mix merge</i>: uma pista de que as moedas misturadas voltaram a uma mesma carteira, não prova.`},
	{func(_, a string, _ map[string]int) bool { return strings.Contains(a, "--analyze") },
		`<b>Agrupamento por entradas comuns</b> (Meiklejohn et al., 2013). Endereços gastos juntos numa transação (exceto CoinJoin) podem ter o mesmo dono. Frente a dados de titularidade reportados por exchanges europeias, a precisão sobre agrupamentos completos foi de apenas 0,36 (Müller et al., 2026), e outro estudo mediu 22,7% de falsos positivos (Schnoering, Bresson e Vazirgiannis, 2026). Um teste fora da amostra, com transações reais de um misturador no Ethereum convertidas ao formato CoinJoin, concluiu que a heurística é "prone to hallucinating structure in data where none is present" (Reiter, 2025). <b>Agrupamentos são pistas de investigação, não prova de identidade.</b>`},
	{func(_, a string, _ map[string]int) bool { return strings.Contains(a, "--analyze") },
		`<b>Cadeias de descascamento (peel chains)</b> (Kappos et al., 2022). Três ou mais pagamentos seguidos em que cada um gasta um único endereço em duas saídas, e a maior segue para o pagamento seguinte, recebem o agrupamento <code>peel:</code> e o primeiro endereço. Endereços já agrupados por entradas comuns mantêm esse agrupamento. É uma heurística: <b>uma pista de investigação, não prova de identidade.</b>`},
	{func(c, a string, _ map[string]int) bool {
		return c == "tron" || c == "eth" && (strings.Contains(a, "--tokens") || strings.Contains(a, "--internal"))
	},
		`<b>Possível envenenamento de endereço</b> (Tsuchiya et al., 2025). Transferência nula ou de poeira (menos de 1 token, de 1 TRX ou de 0,001 da moeda nativa EVM) com um endereço cujos quatro primeiros e quatro últimos caracteres coincidem com os de outra contraparte. O sósia é plantado no histórico da vítima para ser copiado por engano. É uma heurística: uma pista de investigação.`},
	{func(_, a string, s map[string]int) bool {
		return strings.Contains(a, "--lookup-labels") || strings.Contains(a, "--label-csv") || s["tags applied"]+s["labels applied"] > 0
	}, `<b>Rótulos de terceiros</b> (CryptoLabel, TagPacks do GraphSense, arquivos de rótulos). Indicam quem a fonte diz estar por trás do endereço, com a fonte e a data de cada rótulo. Mesmo ferramentas comerciais cobriram só de 24,5% a 94,9% dos serviços apreendidos estudados (Lubbertsen, van Eeten e van Wegberg, 2025).`},
	{func(c, _ string, _ map[string]int) bool { return c == "eth" },
		`<b>Perdas em DEX.</b> Uma transferência pode ser encenada como uma perda comum numa corretora descentralizada (sanduíche ou arbitragem), em que o remetente parece só perder e o destinatário só lucrar; testes publicados mostraram que ferramentas forenses usuais não ligam os dois (Park et al., 2026). A falta de uma ligação através de uma DEX não prova que nenhum valor passou por ela.`},
	{func(_, _ string, s map[string]int) bool { return s["tags applied"] > 0 },
		`<b>Provável endereço de depósito.</b> Um endereço cujas saídas vão todas para uma mesma exchange rotulada é marcado como provável depósito, um palpite, até o examinador confirmá-lo com o fundamento (seção 5-B).`},
	{func(_, _ string, s map[string]int) bool { return s["deposit clusters"] > 0 },
		`<b>Agrupamento por endereço de depósito</b> (Victor, 2020). A exchange dá a cada cliente um endereço de depósito próprio, então os endereços EVM que pagam um mesmo depósito podem ser do mesmo cliente. Mas qualquer remetente, inclusive a vítima ou quem fez um pagamento, pode pagar um endereço de depósito; confirme com a exchange. O endereço semente da coleta fica de fora. Só vale para depósitos que um TagPack nomeia, nunca para os prováveis depósitos deduzidos, e fica separado do agrupamento por entradas comuns. Quando vários desses endereços têm o mesmo primeiro financiador no grafo (sem rótulo), isso é anotado como outra pista. É uma heurística: <b>uma pista de investigação, não prova de identidade.</b>`},
	{func(c, _ string, _ map[string]int) bool { return c == "bridge" },
		`<b>Travessia de pontes (bridges).</b> O destino vem do registro do próprio explorador da ponte (LayerZero, Wormhole, Across, Circle CCTP, deBridge, THORChain) para a transação de origem. Quando o explorador não informa o valor, ele é tomado da transação de origem já presente no grafo.`},
	{func(_, _ string, s map[string]int) bool { return s["simba records read"] > 0 },
		`<b>Dados bancários do SIMBA</b> (leiaute MI-001, Ministério Público Federal, 2021). Os arquivos EXTRATO, ORIGEM_DESTINO e TITULARES são lidos como entregues pelo banco: cada contraparte de um lançamento vira uma ligação datada em reais, a crédito (C) ou débito (D) da conta investigada. Linhas sem lançamento correspondente ou com natureza diferente de C e D são contadas e registradas, não usadas. CPF e CNPJ aparecem mascarados nos rótulos e completos apenas nas propriedades da conta.`},
	{func(_, _ string, s map[string]int) bool { return s["ptax lookup"] > 0 },
		`<b>Valor em reais na data</b> (Banco Central do Brasil, PTAX). Cada transação de USDT ou USDC é multiplicada pela taxa PTAX de venda do dólar do seu dia no horário de Brasília (boletim de fechamento; em fins de semana e feriados, o último boletim anterior). Trata a stablecoin como equivalente a um dólar, o que pode diferir do preço de mercado. A resposta do Banco Central fica guardada como evidência.`},
	{func(_, _ string, s map[string]int) bool { return s["trace path"]+s["trace saved"] > 0 },
		`<b>Trilha de fundos.</b> Segue o dinheiro só por transações datadas na chegada a cada endereço ou depois; transações sem data podem ter ocorrido a qualquer momento. Mostra um caminho possível, não o único, nem prova que os mesmos valores o percorreram.`},
}

// sources are the works the annex cites, listed in full under it when a shown
// line cites them by the short form.
var sources = [][2]string{
	{"Reiter, 2025", `REITER, J. Out-of-sample testing the co-spend heuristic. ChainArgos. SSRN 5974455, 2025. Disponível em: https://papers.ssrn.com/sol3/papers.cfm?abstract_id=5974455.`},
	{"Park et al., 2026", `PARK, E.; SONG, K.; KIM, W. H.; SONG, W.; KANG, M. S. Extending blockchain untraceability with plausible deniability. arXiv:2605.13132, 2026. Disponível em: https://arxiv.org/abs/2605.13132.`},
	{"Victor, 2020", `VICTOR, F. Address clustering heuristics for Ethereum. In: <i>Financial Cryptography and Data Security (FC 2020)</i>. Lecture Notes in Computer Science, v. 12059. Cham: Springer, 2020. p. 617–633. DOI: 10.1007/978-3-030-51280-4_33.`},
	{"Meiklejohn et al., 2013", `MEIKLEJOHN, S. et al. A fistful of bitcoins: characterizing payments among men with no names. In: <i>Proceedings of the 2013 Internet Measurement Conference (IMC '13)</i>. Barcelona: ACM, 2013. p. 127–140. DOI: 10.1145/2504730.2504747.`},
	{"Gong, Chow e Yiu, 2025", `GONG, Y.; CHOW, K. P.; YIU, S. M. Improved Bitcoin simulation model and address heuristic method. <i>Forensic Science International: Digital Investigation</i>, v. 53, art. 301935, 2025 (DFRWS USA 2025). Disponível em: https://dfrws.org/wp-content/uploads/2025/05/Improved-Bitcoin-simulation-model-and-address-heuristic-method.pdf.`},
	{"Müller et al., 2026", `MÜLLER, L.; ELSNER, J.; NIEDERMAYER, T.; HASLHOFER, B.; GOGER, T.; KÜHL, N.; RÜCKERT, C. How reliable is the multi-input heuristic for Bitcoin address clustering in law enforcement contexts? arXiv:2607.07414, 2026. Disponível em: https://arxiv.org/abs/2607.07414.`},
	{"Schnoering, Bresson e Vazirgiannis, 2026", `SCHNOERING, H.; BRESSON, R.; VAZIRGIANNIS, M. Refining heuristic-based Bitcoin address clustering with graph neural networks. arXiv:2609.01942, 2026. Disponível em: https://arxiv.org/abs/2609.01942.`},
	{"Kappos et al., 2022", `KAPPOS, G.; YOUSAF, H.; STÜTZ, R.; ROLLET, S.; HASLHOFER, B.; MEIKLEJOHN, S. How to peel a million: validating and expanding Bitcoin clusters. In: <i>31st USENIX Security Symposium</i>. Boston: USENIX, 2022. arXiv:2205.13882.`},
	{"Tsuchiya et al., 2025", `TSUCHIYA, T.; DONG, J.-D.; SOSKA, K.; CHRISTIN, N. Blockchain address poisoning. In: <i>34th USENIX Security Symposium</i>. Seattle: USENIX, 2025. p. 1243–1262.`},
	{"Lubbertsen, van Eeten e van Wegberg, 2025", `LUBBERTSEN, K.; VAN EETEN, M.; VAN WEGBERG, R. Ghost clusters: evaluating attribution of illicit services through cryptocurrency tracing. In: <i>34th USENIX Security Symposium</i>. Seattle: USENIX, 2025. p. 1357–1374.`},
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
	shown := b.String()
	source := "Este registro não contém consultas a servidores."
	if len(f.hosts) > 0 {
		source = "Os servidores da seção 4, cujas respostas brutas ficam guardadas como evidência com seu SHA-256."
	} else if len(f.runs) > 0 {
		source = "Cada coleta ou consulta feita pelo aplicativo tem registro próprio, com os servidores consultados, as respostas brutas e seu SHA-256."
	}
	b.WriteString(`<li><b>Ausência de rótulo.</b> Um endereço sem rótulo não significa que não haja uma exchange ou outro serviço por trás dele.</li>
<li><b>Fontes de dados.</b> ` + source + `</li>
<li><b>Ferramenta.</b> Graph Viewer ` + html.EscapeString(version) + `, código aberto em github.com/CesarHPMP/graph-viewer.</li>
<li><b>Reprodução.</b> Qualquer pessoa pode refazer a verificação com os comandos da seção 9.</li></ul>`)
	refs := ""
	for _, s := range sources {
		if strings.Contains(shown, s[0]) {
			refs += `<li>` + s[1] + `</li>`
		}
	}
	if refs != "" {
		b.WriteString(`<p class="small"><b>Obras citadas no anexo</b></p><ul class="small">` + refs + `</ul>`)
	}
	return b.String()
}
