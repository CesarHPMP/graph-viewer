# Graph Viewer

A fast desktop viewer for Maltego graphs and blockchain fund-flow crawls, with
Bitcoin and Ethereum crawlers built in. One binary for Linux, no Python, no
account, nothing uploaded anywhere.

- Opens Maltego `.mtgl` / `.mtgx` files, GraphML and any CSV edge list
  (with a column picker). Graphs with tens of thousands of entities stay
  smooth, because they're drawn with WebGL.
- Crawls Bitcoin (Blockstream API, no key) and Ethereum (Etherscan API,
  free key) from a seed address or transaction. Each address gets its own time
  window after it received the funds. Hubs, contracts and change outputs are
  detected so the crawl doesn't explode.
- **Trace to…**: the shortest money trail between two entities, hop by hop,
  with amounts and dates. You can copy it as text for a report.
- Link width follows the amount. You can hide dust below an amount and filter
  links by date.
- Bundles big fan-outs behind a "+N" count, and lets you pin entities so
  layouts leave them in place. It has eight layouts.
- Build graphs by hand: add entities and links, label them and undo.
- Exports to CSV, JSON, GraphML or a PNG image of the current view.
- **Forensic audit trail**: every crawl and every step in the viewer is
  written to a hash-chained log, with the SHA-256 of every API response,
  input and output file. `graph-viewer verify` checks it all again later.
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
22.04+).

## Crawling

In the app, click **Run a crawler**, pick the chain, paste a seed address (or a
Bitcoin transaction hash) and press **Run crawler**. Results load straight
into the graph and are saved in `~/.graph-viewer/runs/`. **Stop** keeps what
was found so far, and **Continue the last crawl** picks up every address it
found but didn't get to, including the one it was in the middle of. Stopping
and continuing gives the same graph as one uninterrupted crawl.

The same crawlers also run in a terminal, through either the app binary or
the standalone `gv-crawl` (a static binary that runs on any Linux):

```bash
graph-viewer btc --seed bc1q... --depth 3 --max-addresses 150
graph-viewer eth --api-key "$ETHERSCAN_KEY" --seed 0x... --depth 3 --start-date 2024-02-15
graph-viewer eth --help
```

The options and output CSVs (`*_graph.csv`, `*_nodes_out.csv`) are the same
as the original Python crawlers. Anything written for those files, such as
resume runs, label CSVs or Maltego imports, keeps working. A few options are
new in the Go version:

- `--resume-unexpanded` (with `--resume-from-nodes/-edges`) continues from
  every address the earlier run found but didn't expand, not only its
  deepest level. A stopped run leaves a `*_nodes_out.csv.unfinished` file
  naming the address it was in the middle of, which this redoes in full.
- `--api-base` (Bitcoin) picks the API: `blockstream` (default), `mempool`
  for mempool.space, or the URL of any Esplora server, such as your own.

Etherscan's free tier allows about 3 calls a second, so the app waits 0.35 s
between Ethereum calls by default. Blockstream and mempool.space rate-limit
busy clients: the Bitcoin crawler then waits longer between calls, retries,
and speeds up again once the limits stop. If one service keeps refusing you,
switch to the other under **Bitcoin data source**.

If you tick **Remember the key**, your Etherscan key is stored only in the
app's local storage on your computer. It's never written to logs or result
files.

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

**The viewer.** Each app session writes a case log to
`~/.graph-viewer/case-logs/<start time>/audit.jsonl`: files opened (with
their SHA-256), crawls started and loaded (with their audit log's final
hash), entities and links added, edited or deleted (before and after),
labels applied, paths traced, files exported (with the SHA-256 of what was
written) and logs verified. **Export** shows the case log and the last
crawl's audit log, with a **Verify** button for each.

**How it is protected.** Each line holds the SHA-256 of the line before it,
and its own hash covers that. Editing, removing, adding or reordering any
line breaks the chain from there on. Lines are written to disk one by one as
they happen.

```bash
graph-viewer verify ~/.graph-viewer/runs/eth-2026-12-17T23-51-26
```

`verify` re-checks the chain, re-hashes every kept response and checks each
output file against its recorded hash. It exits with 0 only if everything
matches (`--json` gives a machine-readable report).

Someone able to rewrite the whole log could recompute the chain, so note the
**final hash** shown at the end of each crawl and in the Export dialog in
your case file or report. It pins the log as it was then. Times come from
this computer's clock; each API response also carries the server's time.

## View only

Press **Editing** in the top bar to switch to **View only**. The graph then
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
| `frontend/dist/` | The viewer: `index.html`, `app.js`, file readers, vendored libraries |
| `internal/eth`, `internal/btc` | The crawlers |
| `internal/pycsv` | CSV and number formatting identical to Python's `csv` module |
| `internal/mockchain` | Made-up Bitcoin and Ethereum histories served over HTTP for tests |
| `internal/parity` | Checks the Go crawlers against the Python originals, byte for byte |
| `cmd/gv-crawl` | Crawlers-only command line |

### Tests

`go test ./...` runs both crawlers over ten scenarios on the made-up chains.
These cover forward, backward and both directions, transaction seeds, resume,
labels, hubs, contracts, truncated histories and pagination. The CSVs and log
output must match `testdata/golden/` exactly. Those golden files come from the
original Python crawlers (`scripts/parity.py`).

## License

MIT. Bundled libraries are listed in
[THIRD_PARTY_NOTICES.txt](THIRD_PARTY_NOTICES.txt): graphology, sigma.js,
graphology-library and fflate (MIT), plus the Manrope font (OFL).
