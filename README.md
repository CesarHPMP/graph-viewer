# Graph Viewer

A fast desktop viewer for Maltego graphs and blockchain fund-flow crawls, with
Bitcoin, Ethereum (and other EVM networks) and Tron crawlers built in. One binary for Linux, no Python, no
account, nothing uploaded anywhere.

- Opens Maltego `.mtgl` / `.mtgx` files, GraphML and any CSV edge list
  (with a column picker). Graphs with tens of thousands of entities stay
  smooth, because they're drawn with WebGL.
- Crawls Bitcoin (Blockstream API, no key), Ethereum and nine other EVM
  networks with their ERC-20 tokens such as USDT and USDC (Etherscan API,
  free key), and Tron with TRX and USDT (TronGrid) from a seed address or
  transaction. Each address gets its own time
  window after it received the funds. Hubs, contracts and change outputs are
  detected so the crawl doesn't explode.
- **Theme**: the ⋯ menu's theme button switches between Auto (follows the system), Dark
  and Light, and the app remembers the choice.
- **Trace to…**: the shortest money trail between two entities, hop by hop,
  with amounts and dates, numbered on the graph (#1, #2…). You can copy it as
  text for a report.
  When every link is in one asset (WETH counts as ETH and WTRX as TRX), it
  shows the smallest link as the most that can have gone the whole way. An
  address that received one asset and sent another in the same transaction is
  marked as a possible swap, inferred from that rule alone.
  On a dated one-way path in one asset, **Shape** draws the trail as vectors:
  each hop's length is the most still on it (running minimum over the first
  hop), its angle 72° × log10(1 + hours since the first hop). It lists hops,
  total span, longest dwell, what is retained at the end and the median
  retention per hop; CoinJoin hops are dashed and left out of the median retention. Saved
  traces carry these numbers, with their formulas, into report 5-C.
  **Every route** greys out all but what connects the two ends in time order
  (an address reached only after its last link towards the end is left out),
  and lists the chokepoints: entities every such route found in the crawled
  graph passes through (each tested by searching again without it). A crawl
  that didn't expand an address could open another route, and the report
  (5-L) says so. In one real asset it also gives the most that can have gone
  from one end to the other by all those routes together: a max flow over the
  transactions in time order (each address waits for free, each transaction
  carries its own amount, undated ones count at any time). Like the per-path
  figure, it is an upper bound, not what moved. Esc clears it.
- **Value in BRL (PTAX)** on a traced path gives each USDT or USDC hop its
  value in reais: every transaction times the Banco Central's PTAX selling
  rate for its day in Brasília (the last bulletin before it on weekends and
  holidays). The BCB answer is kept as evidence in its own audited run, and
  saved traces carry the value into the report.
- **Focus** on an entity greys out everything that isn't upstream or
  downstream of it, by default only through links in time order, as Trace to
  follows them. Esc clears it.
- **Bitcoin amounts:** a transaction with several senders doesn't say who paid
  whom, so a link carries the smaller of all its sender put in and all its
  recipient got. That is an upper bound too. Graphs saved before v0.48.0 keep
  their old amounts, and say so when opened, beside each "At most" and in the
  report: import the crawl's CSV into a new tab to correct them.
- **Failed transactions** (reverted on an EVM network, or a TRX transfer that
  failed) moved no money. Crawls don't follow them and keep their rows in the
  CSV; the graph leaves them out and says how many. Graphs saved before
  v0.54.0 may count them, and say so in the same places.
- Link width follows the amount. You can hide dust below an amount and filter
  links by date.
- Bundles big fan-outs behind a "+N" count, and lets you pin entities so
  layouts leave them in place. It has eight layouts.
- **Compare** a newer crawl of the same case with the open graph (Import →
  Compare with it): new entities and transactions turn green, what the new
  crawl no longer has turns red, links that lost only some transactions turn
  orange, and the rest is dimmed.
- **SIMBA bank records**: open the EXTRATO, ORIGEM_DESTINO and TITULARES
  files (layout MI-001) together and each counterparty of a statement line
  becomes a dated BRL link between bank accounts, next to the crypto trail.
  Accounts are named by all their holders, with CPF/CNPJ masked in labels
  and in full only as a property. The case log records each file's SHA-256
  and how many rows were skipped and why. **Mask CPF/CNPJ** in the Export
  dialog masks them in every entity's value, label and properties of the
  exported files, and logs the SHA-256 of the unmasked version; free text
  and attachments are not reviewed.
- **Exchange replies**: import an exchange's answer to a court order (any
  CSV with transaction, address and optionally client columns; choose
  "Exchange reply" in the import dialog) over the case graph. Each
  transaction is marked **confirmed** (in the graph, touching that
  address), **address not on this tx's links in the graph** (which may only
  mean the crawl didn't follow that output) or **not in the graph**, which the report lists as an open lead (5-E). The report's 5-H
  lists them all; client CPF/CNPJ is masked except in its own property.
- **Seized assets**: on a state-held wallet, *Record a seizure* (asset,
  amount, date, block, incoming transaction, depositary). The report's
  "Inventário de ativos apreendidos" (5-I) lists each one, with the value in
  reais at that day's PTAX for USDT and USDC, and the address is watched so
  any movement alerts.
- **Quesitos**: in Export, write each of the court's numbered questions with
  your own answer and tick the saved traces and entities (findings,
  attachments) it rests on. The report's 5-J lists them with those entries'
  numbers and hashes, citing only records made before the answer. The tool
  never drafts an answer. To correct a quesito, enter its number again: the
  latest one replaces it in the report.
- **Victims converge**: add several victims' crawls together (Import → Add)
  and click *Victims converge*. Tick which seeds are victims (a seed may be
  a suspect), and it lists the addresses the most of them can reach in time
  order, with each victim's path one click away. Hubs and known services
  (exchanges, DeFi, mixers, per the tag library or OSINT flags) are left out
  unless you untick that; your own labels on an address don't count. The
  report's 5-K lists them. It counts paths, not money: a shared address may
  hold none of a given victim's funds.
- **Minimal layout**: the top bar holds the graph tabs, search, *⋯* and
  Import. *⋯* has Crawl, OSINT, Export, view only, offline, theme and help
  (it shows "View only" or "Offline" while either is on; Esc closes a menu).
  Icons on the left open one panel at a time (Filters, Layout and display,
  Case, Tags and Watch, Help); click the icon again or press Ctrl+B to fold
  it, and a "Filters · N" chip says how many filters are on while folded.
  Crawl, OSINT, Watch and Trace to… also sit on the selected entity. A pill
  at the bottom of the canvas adds entities, links and new graphs, traces,
  opens the layouts, fits, zooms and undoes. **Ctrl+K** opens a command
  bar that runs any of those actions or jumps to a matching entity.
- **Findings panel** (flag icon): the OSINT results on the graph, with a
  chip per flag and its count, a source filter, a text filter, "Only failed
  lookups", and "Grey out the rest on the graph". Click a row to select and
  centre that entity.
- **Tabs**: every graph you open (or *New graph*, or a finished crawl) gets
  its own tab, and *Add* merges into the open one. Tabs are kept between
  sessions; switching a tab starts its undo history afresh and clears a
  comparison, trace or focus left open on it. Closing a tab asks
  for a second click. A tab is one case and keeps its own case number; a crawl
  whose results aren't added to the open tab works, and is logged, in a new one.
- Build graphs by hand: add entities and links, label them and undo.
- Exports to CSV, JSON, GraphML or a PNG image of the current view.
- **Forensic audit trail**: every crawl and every step in the viewer is
  written to a hash-chained log, with the SHA-256 of every API response,
  input and output file. `graph-viewer verify` checks it all again later.
- **Timestamps**: logs are anchored in Bitcoin with OpenTimestamps and/or
  stamped by an RFC 3161 authority, such as an ICP-Brasil ACT.
- **Chain-of-custody report** in Portuguese, laid out along the stages of
  art. 158-B of the Brazilian Code of Criminal Procedure.
  Hubs that no label names are listed as "probable service, owner unknown",
  with the counts that made them hubs, and the viewer says the same on them.
  Open leads list where the crawl stopped short: addresses it failed to
  fetch, found but never expanded, or one hop past the depth limit.
- **View only** mode for reviewing a case without changing it, either as a
  switch or locked for a whole session with `graph-viewer --view-only FILE`.

## Install

Download `graph-viewer-<version>-linux-amd64.tar.gz` from
[Releases](https://github.com/CesarHPMP/graph-viewer/releases), then:

```bash
tar xzf graph-viewer-*-linux-amd64.tar.gz
cd graph-viewer-*-linux-amd64
./install.sh
```

This puts `graph-viewer` and `gv-crawl` in `~/.local/bin` and adds Graph
Viewer to your app menu. Run `./install.sh --uninstall` to remove them.

The app needs WebKitGTK 4.1, which most desktops already have. On
Debian/Ubuntu it's in the `libwebkit2gtk-4.1-0` package (Debian 12+, Ubuntu
22.04+). The colors need version 2.44 or newer, which current security
updates provide; check with `apt policy libwebkit2gtk-4.1-0`.

**Windows 10 or 11:** download `graph-viewer-<version>-windows-amd64.zip`,
unzip it and run `graph-viewer.exe`. The window uses Microsoft Edge WebView2,
which Windows 10 and 11 normally have; on Windows 10 LTSC or Windows Server
install the free [Evergreen WebView2 runtime](https://developer.microsoft.com/microsoft-edge/webview2/)
first. For crawls from a terminal (PowerShell or cmd) use
`gv-crawl.exe`, since the app has no console. Data goes in
`%USERPROFILE%\.graph-viewer`. Desktop alerts for watched addresses need
`notify-send`, so on Windows use ntfy or Telegram instead. The binaries are
not code-signed, so Windows SmartScreen may ask you to confirm the first run
(More info → Run anyway). Files the app keeps private on Linux (mode 0600,
such as the alert settings with a Telegram token) rely on Windows' own
permissions there: your user folder is closed to other accounts by default.

## Crawling

In the app, click **Run a crawler**, pick the chain, paste a seed address (or a
Bitcoin transaction hash) and press **Run crawler**. Results load straight
into the graph and are saved in `~/.graph-viewer/runs/`. **Stop** keeps what
was found so far, and **Continue the last crawl** picks up the addresses it was
still going to expand, including the one it was in the middle of. It doesn't
open hubs, contracts or change outputs, or go past the depth limit, which still
counts from the seed: for more hops, run a new crawl. Ticking it brings back
that crawl's options (network, tokens, dates, window, direction, hub threshold
and addresses never to expand). A crawl from a Bitcoin transaction leaves closed
any hub it paid; to open one, type its address as the seed. Each tab remembers its own last crawl, so Continue never
resumes another case's. Stopping and continuing gives the same graph as one
uninterrupted crawl.

The same crawlers also run in a terminal, through either the app binary or
the standalone `gv-crawl` (a static binary that runs on any Linux):

```bash
graph-viewer btc --seed bc1q... --depth 3 --max-addresses 150
graph-viewer eth --api-key "$ETHERSCAN_KEY" --seed 0x... --depth 3 --start-date 2024-02-15
graph-viewer eth --help
```

**Where a crawl starts:** at the seed's first receipt, or its first one on or
after `--start-date`. Each address is then followed from the first payment
that reached it until `--window-days` after the last one. With `--direction
backward` it is looked up from `--window-days` before the first payment it
made towards the seed until the last one. `--anchor-date` puts the seed's
window at one exact date instead. The log says how many of the seed's own
payments its window leaves out. A payment that reaches an address after it was
already expanded, from another at the same depth or deeper, doesn't widen its window.

The options and output CSVs (`*_graph.csv`, `*_nodes_out.csv`) are the same
as the original Python crawlers, plus a `last_received_at` column for each
address and, for Bitcoin, an `expanded` one. Anything written for those files, such as
resume runs, label CSVs or Maltego imports, keeps working. A few options are
new in the Go version:

- `--resume-unexpanded` (with `--resume-from-nodes/-edges`) continues from
  every address the earlier run found but didn't expand, not only its
  deepest level. A stopped run leaves a `*_nodes_out.csv.unfinished` file
  naming the address it was in the middle of, which this redoes in full.
  `--depth` still counts from the seed.
- `--api-base` (Bitcoin) picks the API: `blockstream` (default), `mempool`
  for mempool.space, or the URL of any Esplora server, such as your own.

### Tokens, internal transfers and other EVM networks

The Ethereum crawler can follow more than plain ETH transfers:

```bash
graph-viewer eth --api-key "$ETHERSCAN_KEY" --seed 0x... --tokens USDT USDC --internal
graph-viewer eth --api-key "$ETHERSCAN_KEY" --seed 0x... --network polygon --tokens USDT
```

- `--tokens` follows ERC-20 transfers: `USDT`, `USDC`, `DAI`, `WETH`, and the
  Brazilian real tokens `BRZ`, `BRLA` and `BRL1`, by symbol (each network's
  official contract only, as its issuer publishes it; mostly `--network polygon`), any contract address, or
  `all`. Anyone can deploy a token called "USDT", so symbols never match
  look-alikes; with `all` they are listed and marked
  `USDT (NOT the official contract)`. Tether lists no contract of its own on
  Base and Linea: there `USDT` is not followed by name (the log says so; give a
  contract address instead), and `all` marks it `USDT (contract not checked)`. `all` also brings in airdropped spam
  tokens, so naming the tokens you care about gives cleaner graphs.
- Zero or dust transfers (under 1 token, or 0.001 of the native coin) with an
  address whose first and last four characters match another counterparty's
  get `poisoning` = True in the edges CSV: the look-alike is planted in the victim's
  history to be copied by mistake ([Tsuchiya et al. 2025](https://www.usenix.org/conference/usenixsecurity25/presentation/tsuchiya)).
  It is a heuristic. The Tron crawler does the same (under 1 TRX or 1 token),
  and the app's "Hide fake tokens and possible poisoning" switch (on by
  default, with the number of such links beside it) hides links made only of
  such transfers.
- `--internal` follows value moved by contracts (internal transactions).
- `--network` picks the chain: `ethereum` (default), `polygon`, `arbitrum`,
  `linea`, `celo`, or a chain id. Since November 2025 Etherscan serves
  `bsc`, `base`, `optimism` and `avalanche` only on a paid plan; with a free
  key the crawl stops at once with a message saying so. Scroll and zkSync
  were dropped because Etherscan V2 no longer serves them at all (checked
  live on 2026-12-21: "Missing or unsupported chainid").
- `--source blockscout` reads OP (`optimism`) or Celo from Blockscout
  instead. Its answers use Etherscan's format; the crawl log and audit log
  name the endpoint used. Without a key its public explorers allow about
  10 calls per 12 minutes (checked live on 2026-12-21), too few for most
  crawls. A free key from [dev.blockscout.com](https://dev.blockscout.com),
  passed with `--api-key`, uses its Pro API at 5 calls a second and 100,000
  a day.

With any of these, each edge row gets six more columns: `network`,
`transfer_type` (normal, internal or token), `asset`, `amount` (in the
asset's own units), `token_contract` and `transfer_id` (identical transfers of one transaction end in
#2, #3…). `value_eth` is left
empty on token rows. Without them, the output is exactly the Python
crawler's. In the app these are under the Ethereum chain, with USDT, USDC
and internal transfers on by default.

### Swaps, bridges and mixers

`--identify-contracts` (Ethereum and Tron; on by default in the app) asks
Etherscan or TronGrid for the verified name of every contract the crawl
reached, following proxies to their implementation, and classifies it:

| Kind | Meaning | Examples of names |
| --- | --- | --- |
| SWAP | Funds were exchanged for another asset | UniversalRouter, AggregationRouterV6, SunswapV2Router02 |
| BRIDGE | Funds left for another chain: look for the matching deposit there by amount and time | L1StandardBridge, OptimismPortal, SpokePool |
| MIXER | Funds went into a mixer | TornadoCashETH |
| TOKEN | A token contract | TetherToken, FiatTokenV2_2 |

The nodes file gets `contract_name` and `contract_kind`, and the viewer shows
the kind in the entity's label. The kind comes from the contract's own name,
so it is a strong hint, not proof.

### Bitcoin OP_RETURN memos

When a crawled transaction carries data in an OP_RETURN output, the edges CSV
gets an `op_return` column (text when printable, else `0x` hex) and the link
panel shows it. THORChain memos are named by their prefix: `=:`, `=<:`,
`SWAP:` and `s:` (swap), `OUT:` (outbound) and `REFUND:`. Crawls with no OP_RETURN keep
the usual columns. Not every THORChain deposit has one: some use other ways
to pass the memo.

### Bitcoin analysis: CoinJoins, clusters, likely change

`--analyze` adds what commercial tracing tools are built on, using only the
transactions the crawl already fetched (no extra API calls, and the crawl
itself is unchanged):

- **CoinJoin flags.** A transaction with at least three outputs of exactly
  the same value, at least as many input addresses as those outputs (each
  participant pays in), and either at most one other output per participant
  (Whirlpool, JoinMarket) or 20 and more input addresses (Wasabi) is marked
  `coinjoin`. A batch payment of equal amounts from one wallet's few inputs
  is not. Its inputs are not clustered and its outputs can't be told
  apart, so treat the trail through it as broken. A later transaction that
  spends two or more CoinJoin outputs together is marked `postmix_merge`: a
  lead that the mixed coins came back to one wallet. It is found only when
  the CoinJoin itself is among the transactions the crawl fetched.
- **Clusters.** Addresses spent together as inputs of one transaction are
  grouped as possibly sharing an owner (the common-input-ownership
  heuristic). It is a lead, not proof of identity: tested against
  exchange-reported ownership, its precision over full clusters was as low as
  0.36 ([Müller et al. 2026](https://arxiv.org/abs/2607.07414)).
  Each node gets `cluster_id` (the cluster's smallest address) and
  `cluster_size`, and `<nodes>_clusters.csv` lists every member, including
  addresses outside the crawl. Each member also gets the transaction that
  joined it (`cluster_joined_by`, `joined_by`), so every membership can be
  checked. With `--lookup-labels`, a cluster whose members are labelled with
  different owners is reported, marked `cluster_owner_conflict`, and no
  owner is inferred for it. `merged_by` names, for every member but the
  cluster id, the transaction that merged its group into the cluster, so
  together they show why the whole cluster is linked.
- **Peel chains.** Three or more payments in a row that each spend one
  address into two outputs, the larger going on to be spent the same way,
  get a cluster id `peel:<first address>`. An address already in a
  common-input cluster keeps that cluster, so the heuristics are not stacked.
  A run of three or more payments into another chain joins it; a shorter
  one, such as a single deposit, does not.
  In the viewer, **Collapse clusters** (or
  **Collapse cluster** on an address) draws each cluster as one entity, so
  you see flows between clusters instead of addresses; expand it to get the
  addresses back.
- **Deposit clusters (EVM, from the tag library).** When the local checks
  find a deposit address that a TagPack names, the EVM addresses that paid
  it get `deposit_cluster` (`deposit:<address>`): an exchange gives each
  customer their own deposit address, so they may be one customer
  ([Victor 2020](https://doi.org/10.1007/978-3-030-51280-4_33)). Guessed
  deposits never count, the crawl's seed is left out, and these clusters
  stay apart from common-input ones. Anyone can pay a deposit address, the
  victim included, so confirm with the exchange. Payers whose earliest funder in the graph is the same untagged
  address get `common_first_funder`, a further lead.
- **Same key on EVM and Tron.** A spent P2PKH or P2WPKH input reveals its
  public key, and the same key gives an EVM and a Tron address. Those
  addresses get `same_key_evm`, and the viewer shows both with a **Crawl
  it** button. One private key controls all three, which is a lead, not
  proof that one person does.
- **Likely change.** In a two-output payment, the output whose script type
  matches the inputs', or whose partner is a round amount, is marked
  `likely_change` with the reason. When the two rules disagree, nothing is
  marked.

These are heuristics, as in every tracing tool: wallets that avoid address
reuse, PayJoin and similar can mislead them. In the app it is on by default
for Bitcoin; the viewer prefixes CoinJoin links with "CoinJoin" and lists the
cluster on each entity.

### Known owners (free)

`--lookup-labels` (Bitcoin, Ethereum mainnet, Tron) asks
[CryptoLabel](https://cryptolabel.io)'s free database who owns each address
the crawl found: exchanges, services, known scams. Nodes get `entity_name`,
`entity_category`, `entity_label` and `entity_source`, and the viewer shows
the owner in the entity's name. For Bitcoin, a few other members of each
hub's cluster are looked up too, and a name found for any member is given to
the whole cluster (marked "via cluster …").

This sends the addresses to cryptolabel.io, so it is off unless you ask for
it, and every lookup is in the audit log. Without a key it allows 1,000
lookups a day; a free account's key in `GV_CRYPTOLABEL_KEY` raises that.
`--lookup-limit` (default 200) caps the lookups per crawl. Coverage is far
smaller than the paid tools' databases.

### Tron

```bash
graph-viewer tron --seed T... --depth 3 --start-date 2024-02-15
graph-viewer tron --seed T... --tokens USDT USDC --api-key "$TRONGRID_KEY"
```

Follows TRX and TRC-20 transfers (USDT by default; `--tokens` takes `USDT`,
`USDC`, `USDD`, contract addresses, `all` or `none`; `--no-trx` skips TRX)
through the TronGrid API. It works like the other crawlers: a time window per
address, `--direction`, `--depth`, `--max-addresses` and hub detection. Only
transfers inside each address's window are listed. An address with more than
`--max-pages` pages of 200 transfers in its window (an exchange, say) is
treated as a hub. Token approvals are skipped, and failed TRX transfers are
listed but not followed. Its CSVs use the same columns as the extended
Ethereum crawl. A stopped or capped run can be continued with
`--resume-from-nodes` and `--resume-from-edges`: every address it found but
didn't expand is expanded, and the address it stopped in is read again from
its first page.

TronGrid allows very few calls without a key, and the crawler slows down
whenever it's refused. A free key from [trongrid.io](https://www.trongrid.io)
makes crawls much faster.

Etherscan's free tier allows about 3 calls a second, so the app waits 0.35 s
between Ethereum calls by default. Blockstream and mempool.space rate-limit
busy clients: the Bitcoin crawler then waits longer between calls, retries,
and speeds up again once the limits stop. If one service keeps refusing you,
switch to the other under **Bitcoin data source**.

If you tick **Remember the key**, your Etherscan or TronGrid key is stored
only in the app's local storage on your computer. It's never written to logs or result
files.

## Tag library

Who an address belongs to, according to whom, when and on what evidence. Tags
are kept as [GraphSense TagPacks](https://github.com/graphsense/graphsense-tagpacks)
(YAML) in `~/.graph-viewer/tags`, and matched **on your computer**: no address
is sent anywhere.

```bash
graph-viewer tags update             # GraphSense's public packs (MIT): ~500,000 tagged addresses
graph-viewer tags lookup 34xp4vRoCGJym3xR7yCVPFHoCNxv4Twseo
graph-viewer tags opensanctions      # crypto wallet lists, CC BY-NC 4.0: non-commercial use only
graph-viewer tags import colleague.yaml
graph-viewer tags list               # every pack with its SHA-256
```

- **In the app:** after every crawl or import the graph is checked on this
  computer against the tag library and the OFAC sanctions list the last OSINT
  run saved. Matching tags are added to the entities, a listed address gets
  `SANCTIONED` with the list's date and SHA-256, and every match goes into the
  case log. The **Tags** button downloads GraphSense's packs and imports tag
  files from colleagues.
- **OpenSanctions crypto lists (opt-in).** **Tags → Download OpenSanctions
  crypto lists** (or `graph-viewer tags opensanctions`) adds the wallets on
  Israel's NBCTF orders and the FBI's Lazarus Group list, as republished by
  [OpenSanctions](https://www.opensanctions.org), to the library. Each one is
  labelled "Listado por <publisher> em <order date> (<order number>)",
  with the order's end date if it ended, and goes into the report as a lead to
  confirm with the publisher. OpenSanctions licenses this data **CC BY-NC 4.0:
  non-commercial use only**, so it is never shipped with the app; you download
  it yourself, and the app says so before downloading. Wallets known only by
  an exchange account number can't be matched and are counted in the pack.
  Other official crypto lists, such as Japan's MoF and the UK's OFSI, aren't
  included yet.
- **BCB lists of virtual-asset providers.** On an entity with a `CNPJ`
  property, **More → BCB lists** checks every CNPJ in the graph, by its
  8-digit root, against the Banco Central's two public lists: institutions
  authorised to offer virtual-asset services (art. 22) and providers in the
  authorisation process (art. 88, with their phase). Both answers are kept as
  evidence in an audited run folder and the result goes into the report
  (section 5-M) with the time consulted. The lists carry no dates, so the
  report says the status is as of that time only. If either list can't be read
  the lookup is inconclusive, never "not listed".
  An entity's panel lists every tag for it with its pack, source, confidence
  and date.
- **Your own tags:** label entities, then **Save your labels as a tag file**
  with the title, your name, the evidence, a category, a confidence and any
  abuse type. Only labels you typed are ticked; tick a source's label yourself
  if you have checked it. The file is a normal TagPack, so a colleague can import it or
  you can contribute it to GraphSense.
- **Provenance:** downloads are pinned to a GraphSense commit, and
  `graph-viewer tags list` shows each file's SHA-256. Downloads, imports, saved
  tag files and tags added to a graph are written to the case log.
- **OSINT:** the library is an OSINT source (on by default, `--skip library`
  to turn it off). Matches add the flags ABUSE (scams, hacks, sanctions),
  MIXER, DEFI, EXCHANGE or NAMED, and `tag_*` columns. EXCHANGE follows the
  tag's category, or its name when it has none, and never an abuse tag or a
  name like "Upbit Hacker". When a source calls an address both an exchange
  and a crime, it gets LABEL_CONFLICT and every label instead of EXCHANGE.
  GraphSense's copy of Tether's USDT blacklist is of
  February 2023, so it adds BLACKLIST_TAG and the list's date, not ABUSE: the
  freeze and blacklist history checks tell the current state.

**Likely exchange deposit addresses.** When the graph has entities tagged as
an exchange (by the library or OSINT), the Tags dialog also finds addresses
whose every outgoing link goes to one exchange and that received funds from
outside it: these are probably that exchange's deposit addresses, which is
where a court order to the exchange gets results. They are marked as a guess
(`likely_deposit_of` and an `inference` note), not as a tag.

**Exchange contacts.** When the app writes a case report, it logs the graph's
transactions with exchanges and likely deposits, crawled or imported, whatever
the filters hide, and the report lists them in section 5-G with what to ask
each exchange for. `graph-viewer report` uses the last list the app logged.
A Bitcoin amount is never more than the address got, or put in, in that
transaction; a graph saved before this was kept shows none when the
transaction has several counterparties, until its CSV is imported again.

**Sanctions in the case report.** The app also checks the graph's entities,
on any network, against the saved OFAC list again before writing the report.
Section 5-N lists the matches with the list's date and SHA-256, or says that
none matched or that the check was not made. `graph-viewer report` on a case log
from an older version says "Não verificado" until the app writes its report.

Public tags are only as good as their source: each tag says where it came
from and when, so check it before relying on it.

## Watching addresses

Get an alert when a watched address sends or receives funds, for example so a
freezing request reaches an exchange before the money moves on.

```bash
graph-viewer watch add 34xp4vRoCGJym3xR7yCVPFHoCNxv4Twseo --note "suspect deposit"
graph-viewer watch notify --ntfy https://ntfy.sh/a-long-secret-topic
graph-viewer watch check --every 15m   # keep running; Ctrl+C to stop
```

- **In the app:** the **Watch** button on an entity, and the **Watch** dialog
  for the list, alerts and checking every 15 minutes, hourly or every 6 hours
  while the app is open.
- **Alerts:** desktop notifications, an [ntfy](https://ntfy.sh) topic (free
  phone alerts) or a Telegram bot. Use a topic name nobody can guess: alerts
  name the address. `graph-viewer watch test-alert` sends a test.
- **Evidence:** each check is an audited balance lookup in
  `~/.graph-viewer/runs/watch-*`, with the raw API answers, so a movement can be
  shown later. The first check of an address only records its state.
- **One case at a time:** each case (tab) watches its own addresses. The app
  checks each case's addresses in a run of their own and logs it, with the
  alerts sent, to that case only, so a case package never holds another case's
  addresses. An address two cases watch is checked once for each. Addresses
  watched before 0.47, or from the command line, belong to no case: they show
  in every tab and are checked and alerted, but logged to no case.
- **What counts as a movement:** a change in balance, USDT balance (Tron),
  USDT or USDC balance (Ethereum, one call each) or number of transactions
  (Bitcoin; sent transactions on Ethereum). Ethereum needs an Etherscan key
  (`--etherscan-key` or `GV_ETHERSCAN_KEY`); other ERC-20 tokens are not
  checked. A check whose stablecoin read fails reports an error and keeps the
  previous state, so it is never taken for an emptied address.
- **With the app closed:** run the `check --every` command in a terminal, or
  from a systemd user timer or cron.

## OSINT

`graph-viewer osint --nodes NODES.csv ...`, or the **OSINT** button (whole
graph) and the **OSINT** action on an entity, look up what is publicly known
about Bitcoin, Ethereum and Tron addresses:

| Source | What | Needs |
| --- | --- | --- |
| OFAC SDN list | Exact match against every "Digital Currency Address" on the US Treasury's sanctions list (downloaded once per run; `--ofac-file` to use a saved copy) | nothing |
| Balances | Current balance and activity: Esplora (Bitcoin), Etherscan (Ethereum: ETH, USDT and USDC; other EVM networks: their own coin only), TronGrid (Tron, TRX and USDT) | Etherscan key for Ethereum |
| Stablecoin freezes | Asks the USDT and USDC contracts on Ethereum and Tron whether their issuer froze the address (`isBlackListed`, `isBlacklisted`) and, if so, what it still holds. A snapshot: the read time is kept as `frozen_checked_at`. Flag: `FROZEN` | Etherscan key for Ethereum |
| Tron activator | Who created a Tron address, when its oldest incoming transaction is a TRX transfer and no TRC20 transfer came earlier (a TRC10 or TRC20 transfer can create an account too, and then nothing is named) (`tron_activator`, `tron_activated_at`, `tron_activation_tx`; a lead in the report). Hubs, tagged addresses and funders with 200 or more outgoing transactions are left out, since services activate countless accounts | none |
| USDT blacklist history | Fetches every `AddedBlackList`, `RemovedBlackList` and `DestroyedBlackFunds` event of USDT on Ethereum (Etherscan) and on Tron (TronGrid, 200 a page), once per run and only for a chain the run has addresses on (the address is not an indexed topic, so events can't be filtered by it), keeps them as evidence and matches them here: `usdt_blacklist_history` shows when Tether added or removed the address and what it destroyed, even if it is not frozen now. Flag: `BLACKLIST_HISTORY` | Etherscan key for Ethereum |
| EIP-7702 delegation | Reads the account's code (`eth_getCode`, already part of the balance check) for an EIP-7702 delegation and records `delegated_to` with its read time. With the Etherscan key it also asks, once per contract, whether the delegate's source is verified (`delegate_unverified`). `possible_sweeper` is set only when the tag library flags the delegate with abuse; smart wallets use delegation too, so the app never says "compromised". Flag: `DELEGATED` | Etherscan key |
| Etherscan name tags | Ethereum only. The public name tag shown on the address page (best effort: Etherscan often refuses automated page requests) | nothing |
| CryptoLabel | Known owners (exchanges, services) on Bitcoin, Ethereum and Tron | nothing (1,000 a day) |
| GitHub | The address in public code (`--github-token`; about 10 searches a minute) | token |
| Mentions | Where the address or transaction hash appears: BitcoinTalk (ninjastic.space archive) and Hacker News free (a checkbox in the app); Reddit with a free app (`--reddit-id`, `--reddit-secret`); the whole web with a Brave Search or Tavily key (`--web-search-key`, `--web-search`). `--txs EDGES.csv` adds a crawl's transaction hashes. Only a post or page whose returned text holds the address counts, and an excerpt is kept; the others are listed as possible mentions, not confirmed. Flag: `MENTIONED` | nothing for BitcoinTalk and Hacker News |
| Chainabuse | Scam reports (`--chainabuse-key`; the free key allows 10 calls a month, so `--chainabuse-limit` picks sanctioned and seed addresses first) | key |

Each address gets flags: `SANCTIONED`, `FROZEN`, `BLACKLIST_HISTORY`, `DELEGATED`, `SCAM_REPORTS`, `ABUSE`, `BLACKLIST_TAG`, `LABEL_CONFLICT`, `EXCHANGE`, `NAMED`,
`GITHUB_MENTIONS` and `HIGH_BALANCE` mark it as worth a look; `EMPTIED`,
`CONTRACT` and `HUB` are context. Results go to `osint.csv` (one row per
address, which the viewer adds to the entities as properties and a label such
as "OFAC SANCTIONED: …") and `osint.json`. In the app, findings can be undone
like any edit, and a search for a flag finds the entities that have it.

An EVM address is asked about on its own network. The app takes it from the
address's links (one that names no network counts as Ethereum), and in the terminal it comes from a `network` column in the
nodes file or from `--network`. Results name the network they were read from.
An address used on several networks is asked about on the one most of its links
are on, and the others are listed in `osint_unchecked`. So is all that can't be asked on a
network: Etherscan's free key doesn't cover BNB Smart Chain, Base, Optimism
and Avalanche, and stablecoin balances, freezes, the USDT blacklist, name tags
and CryptoLabel are asked only on Ethereum. Ethereum is never asked instead.

Running OSINT again replaces a source's results only when that source answers.
Otherwise the earlier ones stay, with their flags, and `osint_checked` shows
when each source last answered.

A source that fails, refuses or runs out of lookups never reads as "nothing
found". Each address lists the sources that answered (`osint_checked`) and
those that failed or were not asked (`osint_unchecked`), the Findings panel and
the report say how many addresses each source answered for, and an empty
`ofac_sanctioned` means the list was not checked. A site that refuses, or gives
no answer within 6 minutes of retries, is not asked again in that run.

Like a crawl, `--audit` records every lookup with its raw response, and the
app timestamps the run. The chain-of-custody report of an OSINT run, and of
every case it was added to, lists the notable findings (section 5-A). A run
whose files no longer match what the case log holds is named, not used. Every source except OFAC learns which addresses were looked
up.

This replaces `osint_addresses.py`. Two differences: that script's OFAC check
read `sdn_advanced.xml` looking for elements that file doesn't have, so it
never matched anything; and its Telegram source can't work, since a bot can't
read another bot's replies, so it is gone.

## Audit trail

Graph Viewer keeps a tamper-evident record of how a graph came to be, so a
result can be checked and explained later.

**Crawls.** Every crawl run from the app writes `audit.jsonl` into its run
folder (in the terminal, add `--audit FOLDER`). It records:

- the tool version, the options used (the API key shows as `***`), the
  computer and the start time;
- the SHA-256 of each input file (labels, the run being continued);
- every API request and its response: HTTP status, the server's own `Date`
  header, size and the SHA-256 of the raw body. The bodies themselves are
  kept, compressed, in `evidence/<sha256>.gz` (`--no-evidence` skips them);
- every line the crawler printed;
- the SHA-256 of each output CSV, and how the run ended.

**The viewer.** One tab is one case, and each case has its own log, in
`~/.graph-viewer/case-logs/<case>/`. Each app session that works on the case
adds a segment, `<session start>/audit.jsonl`, whose first entry names the
segment before it and that segment's final hash (and says when the app closed
without its closing entry). **Verify**, **Report** and the case package cover
every segment and check the links, so a case worked over several days stays one
chain. Logs from before 0.44 are not linked; add one to a package by hand. The
log holds files opened (with
their SHA-256), crawls started and loaded (with their audit log's final
hash), entities and links added, edited or deleted (before and after),
labels applied, paths traced, files exported (with the SHA-256 of what was
written) and logs verified. **Export** shows the case log and the last
crawl's audit log, with a **Verify** button for each.

**How it is protected.** Each line holds the SHA-256 of the line before it,
and its own hash covers that. Editing, removing, adding or reordering any
line breaks the chain from there on. Lines are written to disk one by one as
they happen. If a step can't be written, the app says so in a warning that stays
until you close it.

```bash
graph-viewer verify ~/.graph-viewer/runs/eth-2026-12-17T23-51-26
```

`verify` re-checks the chain, re-hashes every kept response, checks each
output file against its recorded hash and checks the log's timestamps (see
below). It exits with 0 only if everything matches (`--json` gives a
machine-readable report).

Someone able to rewrite the whole log could recompute the chain. Timestamps
close that gap: once the final hash is timestamped by someone else, the log
provably existed in that form at that time. Times inside the log come from
this computer's clock; each API response also carries the server's time.

## Timestamps

A timestamp covers a log's latest entry hash, which through the chain covers
every entry before it. Two kinds are supported, and you can use both:

- **OpenTimestamps** (free, no account): the hash is sent to the public
  OpenTimestamps calendars, which anchor it in a Bitcoin block within a few
  hours. Anyone can check the proof against the Bitcoin blockchain without
  trusting a third party. The `.ots` files are the standard format, so the
  official `ots` client and opentimestamps.org read them too. Crawls run
  from the app get one by default; offline mode skips it.
- **RFC 3161** from a timestamp authority (TSA) of your choice. In Brazil,
  timestamps from an ACT accredited by ICP-Brasil (MP 2.200-2/2001) carry
  full legal standing; give your ACT's URL. `freetsa` uses the free FreeTSA
  service, which is handy for trying it out but not accredited. If the
  authority needs a login, set `GV_TSA_USER` and `GV_TSA_PASSWORD`; they are
  never written to the log. A reply whose nonce differs from the request's is
  rejected. Verify checks the signature with the certificate in the reply and
  says whether a certificate *claims* ICP-Brasil; it does not check the chain
  up to the ICP-Brasil root, so confirm that with OpenSSL (`openssl ts
  -verify … -CAfile <chain>.pem`), which reads the standard `.tsr` files.

```bash
graph-viewer eth ... --audit case --ots --tsa https://your-act.example/tsa
graph-viewer stamp --ots --tsa freetsa case          # stamp an existing log
graph-viewer verify --online case                    # complete and check the proofs
```

Proofs are saved in the log's `timestamps/` folder, named after the hash
they cover. An OpenTimestamps proof starts out *pending*; `verify --online`
fetches the completed proof from the calendars (and saves it) and checks it
against the Bitcoin block header. Run it a few hours after the crawl. In the
app, the Export dialog has **Timestamp** and **Verify** buttons for each log,
and its **Timestamps and report settings** choose what new crawls get.

To check a proof without Graph Viewer:

```bash
ots verify -d <final hash> case/timestamps/<final hash>.ots
openssl ts -verify -in case/timestamps/<final hash>.tsr -digest <final hash> -CAfile <your ACT's chain>.pem
```

## Chain-of-custody report

```bash
graph-viewer report --case "IP 1234/2026" --examiner "Name" --org "Unit" case
```

writes `relatorio-cadeia-de-custodia.html` (and its SHA-256) next to the log:
a report in Portuguese to print or save as PDF. It covers identification,
the verification result, the ten stages of art. 158-B of the Código de
Processo Penal (Lei 13.964/2019) mapped to what the log records, the sources
queried, every file with its SHA-256, the timestamps, the full event log and
how to check it all independently, with references to ABNT NBR ISO/IEC
27037. Stages the software can't attest, such as transport, receipt and
disposal, are left blank for the examiner to fill in and sign. **Report** in
the app's Export dialog does the same for the case log or the last crawl.

The report is a summary of the log, which remains the record. It doesn't
replace the examiner's own report or legal advice on admissibility.

## Saved traces

After **Trace to…** finds a money trail, name it and press **Save trace**. The
trace (every hop with its label, amount, date and transaction hashes) is written
to the case log at that moment, so the chain-of-custody report lists it in a
section of its own, *Trilhas de fundos salvas pelo examinador*. Saved traces
are listed in the Export dialog (only the tab's own, read back from its case
log), where **Show** highlights one again and **×** withdraws it: that is a
logged step too, and the report keeps the trace, struck. Quesitos cite a trace
by its log entry's hash, so two traces with one name stay apart.
With `report --online`, and with **Report** in the app when online, every Bitcoin
hop is checked against a second server: mempool.space, or Blockstream if the
crawl used mempool.space. Both run the same Esplora software, so this catches
a wrong or missing transaction, not a shared bug. Up to 20 transactions per
hop are checked, and every answer is kept as evidence in an audit log of its
own under `segunda-fonte/` in the case log's folder.

## Other cases (off by default)

In the **Tags** dialog, **Add a case folder** puts another case's folder in a
cross-case index, and **Look up this graph** lists this graph's addresses that
a crawl's nodes CSV in those folders names (hubs left out). Nothing happens
until you add a folder, nothing leaves this computer, and every added or
removed folder and every lookup is recorded in the case log. Because of case
secrecy (segredo de justiça), add only cases you may cross-reference.

## Evidence attachments

**Attach evidence** on an entity keeps a file, such as an exchange's reply to
a court order, in the case log: its bytes are stored by SHA-256 next to the
log (as kept API answers are), `verify` checks them, case packages carry them
and the report lists them in section 5-F. Attachments can hold personal data,
so share them only as far as the case allows.

## Following bridges

On an Ethereum (or other EVM) address or transaction, **Follow bridge** asks
the public explorers of LayerZero (Stargate and other apps), Wormhole (Portal,
NTT), Across, Circle CCTP (USDC) and deBridge where the funds in its transactions crossed to another chain,
or came from. Each transfer found is added to the graph as a link to the
recipient on the other chain (or to the destination transaction when the
explorer does not name a recipient, or when it is the same address), with the
bridge, both chains, both transactions, amount, status and time. The lookups
run in their own audited run folder, with every answer kept as evidence.

```bash
graph-viewer bridge --audit FOLDER 0xTXHASH...
```

No key is needed. Circle's explorer gives the recipient but not the
destination transaction. The chains' own canonical bridges are not covered yet.

**THORChain** swaps are followed too, through THORNode's
`/thorchain/tx/status` on Liquify's public gateway (no key; its URL is named
in the audit log). THORNode only knows deposits, so for any other
transaction the app asks Midgard, THORChain's index on the same gateway,
which deposit paid it. Every transaction sent to Follow bridge, Ethereum ones
included, is therefore also sent to Liquify, a third party; offline mode
blocks it like the other explorers. Each outbound carries `OUT:<inbound hash>` (or `REFUND:`)
as its memo, which ties it to the inbound; refunds are their own status, and a
streaming swap can pay out several times. Before any outbound exists, the
inbound's memo only states where the swap should pay, and sometimes a separate
refund address. The cut paid to whoever arranged the swap is named "THORChain
affiliate fee"; it did not go to the customer. On a Bitcoin address,
Follow bridge asks about the transactions whose OP_RETURN is a THORChain memo.

Each link carries an evidence grade and the field that decided it:
**confirmada** when a shared identifier ties the source to a destination
transaction (LayerZero GUID, Wormhole emitter chain/emitter/sequence, Across
depositId, CCTP nonce and source domain, deBridge orderId, THORChain `OUT:`
memo) and the explorer says the transfer was delivered (a THORChain refund
reads **confirmada (reembolso à origem)**: the money went back, not across), **não confirmada** with the status when it shows a destination
transaction but not a delivered status, **indício** when
the source only states where the money should go, and **não resolvida**
otherwise. Amount and time are never used to match the two sides. The grade
is worked out from that field each time, so older lookups get one too. The
links appear in the report of the bridge's own run folder (section 5-L),
not in the case report.

## Offline mode

The **Online / Offline** item under *⋯* (or `--offline` on any command,
or `GV_OFFLINE=1`) stops the app from contacting anything but this computer
and the local network, so no address under investigation leaves the machine.
It is enforced for every request the program makes, not just by the buttons.

What still works offline:

- Bitcoin crawls from your own server: choose "Your own server" as the Bitcoin
  data source and give its address (an Esplora or mempool API on your network);
- OSINT with the tag library and the last downloaded copy of the OFAC list
  (kept in `~/.graph-viewer/cache/`; the log and the report give its date and
  SHA-256);
- everything in the viewer, reports, verification and case packages.

Ethereum and Tron crawls, other lookups, watch checks and timestamps need the
internet and say so.

## Facts, leads and the examiner's conclusions

The report keeps three things apart:

- **facts** anyone can check at the named source as of the time of the check
  (an exact OFAC list match, a balance), with that time;
- **leads**: third-party attributions (tag library, Etherscan, CryptoLabel),
  abuse reports and public mentions, which need confirming;
- **the examiner's conclusions**: in the entity panel, *Confirm or reject a
  finding* records the finding and what it is based on (for example an
  exchange's reply to a court order) in the case log, and the report lists
  them in a section of its own.

## Case packages

**Export → Finish case** does it all at once: it writes the chain-of-custody
report, then the case package, timestamped with the saved settings, and
records one "case finished" step in the case log. The package's own log lists
the SHA-256 of every file in it, the report and case log included, and is the
part that gets timestamped. The separate Verify, Timestamp, Report and Make
package buttons are under **Advanced**.

The package is one `.zip` to hand to a colleague or attach to the case, in
`~/.graph-viewer/case-packages/`:

- `case/graph.json` (the graph) and `case/view.png` (the view at that moment);
- the tab's case log with every session's segment, and every crawl, OSINT and
  watch run it refers to, each with its audit log, kept API responses and
  timestamps;
- the files you imported, if you add them with **Add imported files…** (SIMBA
  bank files included). The app keeps only each file's name and SHA-256, so
  you pick the originals again, and only those in the case log are accepted.
  `GRAPH-VIEWER-CASE.txt` names the ones left out;
- a package `audit.jsonl` listing the SHA-256 of every file, timestamped with
  the settings in the Export dialog.

To check one:

```bash
graph-viewer verify CASE.zip
```

To review one, read-only:

```bash
graph-viewer --view-only CASE.zip
```

The app unpacks it into `~/.graph-viewer/opened-cases/`, checks the package
log and every audit log inside, shows the result and opens the graph locked.
Changing any file in the package makes the check fail.

### Reviewer sign-off

A reviewer who opens a package with `--view-only` presses **Sign off…** on the
verification bar (or runs the command below), gives a name, role, verdict
(approved, approved with remarks, objections) and remarks. The review is
written to its own audit log under `reviews/`, recording the package's SHA-256,
its package-log hash and whether it verified, and is timestamped. The result
is a new `CASE_reviewed-TIME.zip`; the original is never changed. `verify`
lists every review, and a review copied into a different package fails.

```bash
graph-viewer review CASE.zip --reviewer "Name" --verdict remarks --remarks "..." --ots
```

Verification also fails if a file was added to a package that its package log
doesn't list.

## Reusing saved answers

Add `--reuse 24h` (or `1h`, `7d`, `any`) to a crawl or OSINT run, or pick
"Reuse saved answers" in the crawl dialog, to use answers saved by earlier
runs on this computer instead of asking the server again, with no rate-limit
wait. Only successful GET answers are saved, in `~/.graph-viewer/cache/api/`,
without API keys. Each reused answer is recorded in the audit log as reused,
with the time it was first fetched and the server's original date, and is kept
as evidence like any other; the report says how many answers were reused and
from when. A repeated 8-address Bitcoin crawl took 0.4 s instead of 12 s.

## View only

Choose **Editing** under *⋯* to switch to **View only**. The graph then
can't be changed: no adding, editing, labelling or deleting, no undo, no
crawls, and an imported file replaces the view instead of merging into it.
Searching, filters, layouts, **Trace to…**, verifying logs and exports all
still work. Switching on and off is recorded in the case log.

To hand a case to a reviewer, open it locked:

```bash
graph-viewer --view-only case.json
```

The app reads the file, records its SHA-256 in the case log and opens it.
The lock can't be lifted in that session, no other file can be opened, and
nothing is saved over the reviewer's own last session.

## Build from source

You need Go 1.24+, gcc, pkg-config, `libgtk-3-dev` and
`libwebkit2gtk-4.1-dev`.

```bash
go test ./...
go build -tags desktop,production,webkit2_41 -o graph-viewer .
./scripts/build-linux.sh v0.1.0   # release archive in dist/
```

For development, `wails dev -tags webkit2_41 -s` runs the app with live
reload ([Wails CLI](https://wails.io)). The page lives in `frontend/dist` as
plain HTML and JavaScript with no build step, and its libraries are bundled
in `frontend/dist/vendor`.

### Layout

| Path | What |
| --- | --- |
| `main.go`, `app.go` | Window, and the Go functions the page calls (crawl, save, open folder) |
| `frontend/dist/` | The viewer: `index.html`, `app.js` (graph, filters, trace, import/export, crawls), `tools.js` (OSINT, tags, watch list, traces, bridges), file readers, vendored libraries |
| `internal/eth`, `internal/btc`, `internal/tron` | The crawlers |
| `internal/audit`, `internal/job` | Audit log, verify, and running a crawl inside one |
| `internal/ots`, `internal/tsa` | OpenTimestamps proofs and RFC 3161 timestamps |
| `internal/report` | Chain-of-custody report (Portuguese) |
| `internal/labels` | Known-owner lookups (CryptoLabel) |
| `internal/osint` | OSINT on addresses (OFAC, balances, tags, GitHub, Chainabuse) |
| `internal/pycsv` | CSV and number formatting identical to Python's `csv` module |
| `internal/mockchain` | Made-up Bitcoin and Ethereum histories served over HTTP for tests |
| `internal/parity` | Checks the crawlers against the files in `testdata/golden/`, byte for byte |
| `cmd/gv-crawl` | Crawlers-only command line |

### Tests

`go test ./...` runs both crawlers over ten scenarios on the made-up chains.
These cover forward, backward and both directions, transaction seeds, resume,
labels, hubs, contracts, truncated histories and pagination. The CSVs and log
output must match `testdata/golden/` exactly. After a wanted change,
`GV_GOLDEN=write go test ./internal/parity` writes those files again: read
their diff before committing it.

## References

The research papers, data sources, libraries and standards the app relies on
are cited in full in [REFERENCES.md](REFERENCES.md).

## License

MIT. Bundled libraries are listed in
[THIRD_PARTY_NOTICES.txt](THIRD_PARTY_NOTICES.txt): graphology, sigma.js,
graphology-library and fflate (MIT), plus the Manrope font (OFL). The Go
modules built into the binary, Wails among them, are listed with their
licences in [GO_NOTICES.txt](GO_NOTICES.txt).
