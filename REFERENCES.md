# References

Graph Viewer is built on other people's research, data and software. This page credits all of it. Licence texts for the bundled code are in [THIRD_PARTY_NOTICES.txt](THIRD_PARTY_NOTICES.txt).

## Research behind the heuristics

These are the works behind the heuristics the app uses and the error rates it quotes. The chain-of-custody report cites them in full in its methodology annex.

- Meiklejohn, S., Pomarole, M., Jordan, G., Levchenko, K., McCoy, D., Voelker, G. M., & Savage, S. (2013). A fistful of bitcoins: Characterizing payments among men with no names. In *Proceedings of the 2013 Internet Measurement Conference (IMC '13)* (pp. 127–140). ACM. https://doi.org/10.1145/2504730.2504747. *Origin of the common-input clustering and change heuristics.*
- Müller, L., Elsner, J., Niedermayer, T., Haslhofer, B., Goger, T., Kühl, N., & Rückert, C. (2026). *How reliable is the multi-input heuristic for Bitcoin address clustering in law enforcement contexts?* arXiv:2607.07414. https://arxiv.org/abs/2607.07414. *Source of the 0.36 full-cluster precision the app quotes.*
- Schnoering, H., Bresson, R., & Vazirgiannis, M. (2026). *Refining heuristic-based Bitcoin address clustering with graph neural networks.* arXiv:2609.01942. https://arxiv.org/abs/2609.01942. *Source of the 22.7% false-positive rate.*
- Gong, Y., Chow, K. P., & Yiu, S. M. (2025). Improved Bitcoin simulation model and address heuristic method. *Forensic Science International: Digital Investigation* (DFRWS USA 2025). https://dfrws.org/wp-content/uploads/2025/05/Improved-Bitcoin-simulation-model-and-address-heuristic-method.pdf. *Source of the 64.7% clustering error when change detection is added.*
- Kappos, G., Yousaf, H., Stütz, R., Rollet, S., Haslhofer, B., & Meiklejohn, S. (2022). How to peel a million: Validating and expanding Bitcoin clusters. In *31st USENIX Security Symposium*. USENIX Association. https://arxiv.org/abs/2205.13882. *Basis of peel-chain detection.*
- Lubbertsen, K., van Eeten, M., & van Wegberg, R. (2025). Ghost clusters: Evaluating attribution of illicit services through cryptocurrency tracing. In *34th USENIX Security Symposium* (pp. 1357–1374). USENIX Association. https://www.usenix.org/conference/usenixsecurity25/presentation/lubbertsen. *Why a missing label doesn't mean there is no service behind an address.*
- Liu, E., Ryan, M., Zhou, L., & Berrang, P. (2025). *Evasion under blockchain sanctions.* arXiv:2507.11721. https://arxiv.org/abs/2507.11721. *Why the dust filter matters: tiny amounts can "taint" huge ones.*

## Data sources

The app reads these services. It keeps each raw response as evidence with its SHA-256 hash, so every fact can be traced back to its source.

| Source | Used for |
|---|---|
| [Etherscan API v2](https://docs.etherscan.io/) | Ethereum and EVM transfers, contract names, name tags, balances |
| [Blockstream Esplora](https://github.com/Blockstream/esplora) and [mempool.space](https://mempool.space/docs/api) | Bitcoin transactions and addresses |
| [TronGrid](https://developers.tron.network/docs/trongrid) | Tron transfers and contracts |
| [GraphSense TagPacks](https://github.com/graphsense/graphsense-tagpacks) (MIT) | Public address tags |
| [CryptoLabel](https://cryptolabel.io) | Free known-owner labels |
| [OFAC Specially Designated Nationals list](https://www.treasury.gov/ofac/downloads/sdn.xml) (U.S. Treasury) | Sanctioned addresses |
| [Chainabuse](https://www.chainabuse.com) | Scam reports |
| [ninjastic.space](https://ninjastic.space) (BitcoinTalk archive), [Hacker News Search by Algolia](https://hn.algolia.com/api), [Reddit](https://www.reddit.com/dev/api/), [GitHub code search](https://docs.github.com/rest/search), [Brave Search API](https://brave.com/search/api/), [Tavily](https://tavily.com) | Public mentions of addresses and transactions |
| [LayerZero Scan](https://layerzeroscan.com), [Wormholescan](https://wormholescan.io), [Across](https://across.to), [Circle CCTP (Iris API)](https://developers.circle.com/stablecoins/cctp-apis), [deBridge](https://debridge.finance) | Following funds across bridges |
| [OpenTimestamps](https://opentimestamps.org) public calendars | Anchoring audit logs in Bitcoin |
| [FreeTSA](https://freetsa.org), or any RFC 3161 authority such as an ICP-Brasil ACT | Trusted timestamps |
| [ntfy](https://ntfy.sh), [Telegram Bot API](https://core.telegram.org/bots/api) | Watch-list alerts, only when the user sets them up |

## Software

| Software | Licence | Used for |
|---|---|---|
| [Wails](https://wails.io) 2.11 | MIT | The desktop window |
| [graphology](https://graphology.github.io) 0.26.0 and graphology-library 0.8.0 | MIT | The graph model and layouts |
| [sigma.js](https://www.sigmajs.org) 3.0.2 | MIT | Drawing the graph |
| [fflate](https://github.com/101arrowz/fflate) 0.8.2 | MIT | Reading Maltego .mtgx archives |
| [Manrope](https://github.com/sharanda/manrope) font | SIL OFL 1.1 | The interface type |
| [digitorus/timestamp](https://github.com/digitorus/timestamp) and [digitorus/pkcs7](https://github.com/digitorus/pkcs7) | BSD-2-Clause, MIT | RFC 3161 timestamp requests |
| [golang.org/x/crypto](https://pkg.go.dev/golang.org/x/crypto) | BSD-3-Clause | RIPEMD-160 for OpenTimestamps |
| [gopkg.in/yaml.v3](https://github.com/go-yaml/yaml) | MIT and Apache-2.0 | Reading TagPacks |
| [Go](https://go.dev) | BSD-3-Clause | The language and standard library |

The crawlers are Go ports of the original Python BTC and ETH crawlers, and parity tests check that they produce the same output.

## Standards and law

- Brasil. Decreto-Lei nº 3.689/1941 (Código de Processo Penal), arts. 158-A a 158-F (cadeia de custódia), incluídos pela Lei nº 13.964/2019.
- ABNT NBR ISO/IEC 27037:2013. Diretrizes para identificação, coleta, aquisição e preservação de evidência digital.
- Brasil. Medida Provisória nº 2.200-2/2001 (ICP-Brasil), and ITI documents DOC-ICP-11 and DOC-ICP-12 (time stamping).
- Adams, C., Cain, P., Pinkas, D., & Zuccherato, R. (2001). *Internet X.509 Public Key Infrastructure Time-Stamp Protocol (TSP)* (RFC 3161). IETF. https://www.rfc-editor.org/rfc/rfc3161.
- Todd, P. OpenTimestamps: scalable, trust-minimized, distributed timestamping with Bitcoin. https://opentimestamps.org.
