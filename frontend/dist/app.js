const $ = (id) => document.getElementById(id);
// The dialogs are <form>s for their layout and Enter key only: a submit must
// never reload the page (a button without type="button" would otherwise do so).
document.addEventListener('submit', (ev) => ev.preventDefault(), true);
const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
const fmt = (n) => n.toLocaleString('en-US');
const R = MaltegoReader;

const PALETTE = ['#4e9cf5', '#f08c2e', '#3cc48a', '#e8618c', '#a07cf0', '#2fbfcf', '#c9b02a', '#8fbf3a', '#d65db1', '#8a9bb0', '#6f7cf2', '#d9822b'];
const ROLE_COLORS = { SEED: '#e5484d', PATH: '#f08c2e', HUB_TERMINAL: '#a07cf0', Address: '#4e9cf5' };
const TYPE_PRESETS = [
  'maltego.BTCAddress', 'maltego.BTCTransaction', 'maltego.ETHAddress', 'maltego.ETHTransaction',
  'Address', 'Transaction', 'Person', 'Exchange', 'Wallet', 'Email', 'Phone', 'Domain', 'Organization',
];

let graph = null, renderer = null, fa2 = null;
let meta = { label: '', format: '', types: {}, btcCapped: true, noFailed: true };
let typeColors = new Map(), typeInfo = new Map();
let hiddenTypes = new Set(), hiddenNodes = new Set();
let selected = null, selectedEdge = null, hovered = null, focusSet = null, activeDeg = 0, labelSet = null;
// linkShown: whether a single link passes the amount and date filters.
let linkShown = () => true;
// The crawlers mark tokens that copy an official name from another contract.
// A link of fake tokens, or one whose every transfer looks like address poisoning.
const isFake = (a) => /NOT THE OFFICIAL/i.test(a.unit) || !!(a.tx && a.tx.poison);
const day = (t) => new Date(t).toISOString().slice(0, 10);
const minByUnit = new Map(); // unit -> the amount filter's minimum for links in it
let filtersOn = 0, railOn = '', railLast = 'filters'; // active filters; the open side panel and the last one
let findFlag = '', findSet = null; // Findings panel: the chosen flag; entities left bright on the graph
let hiddenEdges = new Set(), parallel = new Map(), flow = { amt: false, lo: 0, hi: 0, t0: NaN, t1: NaN };
let pathNodes = null, pathEdges = null, pathFrom = null, pathEnds = [];
const pathLabels = new Map(); // trace link -> "#3 · 2024-02-15 UTC · 1.2 BTC"
let flowSet = null, flowTimed = true; // focus mode: { from, timed, nodes, edges } upstream and downstream of one entity
let bundles = new Map(), leavesOf = new Map(), expandedHubs = new Set(), forcedHubs = new Set();
let clusters = new Map(), wallets = new Map(), walletOf = new Map(), flippedClusters = new Set();
// Shown wherever a common-input cluster is: it is a lead, not an identity.
const CLUSTER_CAVEAT = 'Addresses spent together in one transaction may share an owner (common-input heuristic). '
  + 'Published precision is as low as 0.36 (Müller et al. 2026), so treat a cluster as a lead, not proof of identity.';
const PEEL_CAVEAT = 'A peel chain: payments in a row that each spend one address and pass the larger output on. '
  + 'The addresses may share an owner, but this is a heuristic, a lead and not proof of identity.';
const clusterId = (d) => (d.props.find((p) => p[0] === 'cluster_id') || [])[1] || '';
const nodeChange = new Map(), edgeChange = new Map(); // key -> 'new' | 'gone' | 'partial' (links), from the last Compare import
const CHANGE_COLORS = { new: '#3cc48a', gone: '#e5484d', partial: '#f08c2e' };
const homes = new Map(); // collapsed wallet address -> [wallet entity, dx, dy]: where it sits when expanded
const homeOf = (k) => { const [h, dx, dy] = homes.get(k), p = graph.getNodeAttributes(graph.hasNode(h) ? h : k); return [p.x + dx, p.y + dy]; };
let walletSig = '';
const BUNDLE_MIN = 15;
let searchIndex = null, hasSavedLayout = false;
let dragging = null, dragMoved = false, dragging0 = [0, 0], linkFrom = null;
let undoStack = [];
let nextId = 1;

// ---------- theme ----------
function theme() {
  const t = document.documentElement.dataset.theme;
  const dark = t ? t === 'dark' : matchMedia('(prefers-color-scheme: dark)').matches;
  return dark
    ? { dark, label: '#e9ecef', edge: '#8c9baa70', faint: '#23272b20', edgeHi: '#ffd84ae6', dim: '#2a313a', acc: '#ffd84a', edgeSel: '#ffd84a' }
    : { dark, label: '#101418', edge: '#5a697890', faint: '#0b0d0f20', edgeHi: '#c48a00f2', dim: '#e3e6ea', acc: '#e0a100', edgeSel: '#c48a00' };
}
let T = theme();
const onTheme = () => { T = theme(); if (renderer) { renderer.setSetting('labelColor', { color: T.label }); renderer.setSetting('edgeLabelColor', { color: T.label }); refresh(); } };
new MutationObserver(onTheme).observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] });
matchMedia('(prefers-color-scheme: dark)').addEventListener('change', onTheme);

// ---------- helpers ----------
const shorten = (s) => (s.length > 26 ? s.slice(0, 10) + '…' + s.slice(-6) : s);
const typeName = (t) => (meta.types[t] && meta.types[t].name) || String(t).replace(/^maltego\./, '').replace(/([a-z])([A-Z])/g, '$1 $2').replace(/_/g, ' ');
const display = (d) => (d.notes ? d.notes + ' · ' + shorten(d.label) : shorten(d.label));
// The drawing controls, read when they change rather than for every link on every frame.
let view = {};
function readView() {
  view = {
    labels: $('showLabels').checked, edges: $('showEdges').checked, mode: $('edgeLabelMode').value,
    width: $('widthAmt').checked && !$('widthAmtL').hidden,
    changes: $('changes').checked && (nodeChange.size > 0 || edgeChange.size > 0),
  };
}
const refresh = () => { readView(); if (renderer) renderer.refresh({ skipIndexation: true }); };
readView();
function busy(text) { const b = $('busy'); b.textContent = text || ''; b.classList.toggle('on', !!text); }
function toast(text, ms = 2800) { const t = $('toast'); t.textContent = text; t.classList.add('on'); clearTimeout(toast.t); toast.t = setTimeout(() => t.classList.remove('on'), ms); }
function colorFor(t) {
  if (!typeColors.has(t)) {
    const used = new Set(typeColors.values());
    typeColors.set(t, ROLE_COLORS[t] && !used.has(ROLE_COLORS[t]) ? ROLE_COLORS[t] : PALETTE.find((c) => !used.has(c)) || PALETTE[typeColors.size % PALETTE.length]);
  }
  return typeColors.get(t);
}
function uid() { let k; do { k = 'u' + Date.now().toString(36) + (nextId++).toString(36); } while (graph && graph.hasNode(k)); return k; }
const typeOptions = () => { $('entTypes').innerHTML = [...new Set([...typeInfo.keys(), ...TYPE_PRESETS])].map((t) => `<option value="${esc(t)}">`).join(''); };

// Property values with web addresses (OSINT mention links) become links.
const linkify = (v) => esc(v).replace(/https:\/\/[^\s<"]+/g, (u) => `<a href="${u}" target="_blank" rel="noopener">${u}</a>`);
function explorerLink(d) {
  const v = d.label;
  if (/^0x[0-9a-f]{40}$/i.test(v)) return ['Etherscan', 'https://etherscan.io/address/' + v];
  if (/^0x[0-9a-f]{64}$/i.test(v)) return ['Etherscan', 'https://etherscan.io/tx/' + v];
  if (/^[0-9a-f]{64}$/i.test(v)) return ['mempool.space', 'https://mempool.space/tx/' + v];
  if (/^(bc1|[13])[a-zA-HJ-NP-Z0-9]{25,62}$/.test(v)) return ['mempool.space', 'https://mempool.space/address/' + v];
  if (/^T[1-9A-HJ-NP-Za-km-z]{33}$/.test(v)) return ['Tronscan', 'https://tronscan.org/#/address/' + v];
  return null;
}
function chainOf(v) {
  if (/^0x[0-9a-f]{40}$/i.test(v)) return 'eth';
  if (/^T[1-9A-HJ-NP-Za-km-z]{33}$/.test(v)) return 'tron';
  if (/^(bc1|[13])[a-zA-HJ-NP-Z0-9]{25,62}$/.test(v) || /^[0-9a-f]{64}$/i.test(v)) return 'btc';
  return null;
}

// ---------- worker parsing (Maltego / GraphML / JSON) ----------
let worker = null;
function getWorker() { if (worker) return worker; try { worker = new Worker('worker.js'); } catch (e) { worker = null; } return worker; }
function parseFiles(files, label) {
  busy('Reading ' + label);
  return new Promise((resolve, reject) => {
    const w = getWorker();
    if (!w) return reject(new Error('Could not start the file reader.'));
    w.onmessage = (ev) => { const m = ev.data; if (m.type === 'progress') busy(m.text); else if (m.type === 'done') resolve(m.graph); else if (m.type === 'error') reject(new Error(m.text)); };
    w.onerror = (e) => { e.preventDefault(); worker = null; reject(new Error(e.message || 'Could not read the file.')); };
    w.postMessage({ files: files.map((f) => ({ name: f.name, buf: f.buf.slice(0) })) });
  });
}
function fail(e) { console.error(e); busy(''); toast(e.message || String(e)); logFileSteps(); } // files read before it failed: this case

// ---------- building / merging ----------
// Transactions already in the graph from s to t in this unit: how many times
// each key (a hash, or a hashless row's date and amount) occurs.
function txsInGraph(s, t, unit) {
  const have = new Map();
  for (const e of graph.outEdges(s, t)) {
    const tx = graph.getEdgeAttribute(e, 'tx');
    if (!tx || tx.unit !== unit) continue;
    for (const [k, x] of Object.entries(tx.rows)) have.set(k, (have.get(k) || 0) + x[0]);
  }
  return have;
}
function ensureGraph() {
  if (graph) return;
  graph = new graphology.MultiDirectedGraph();
  renderer = new Sigma(graph, $('sigma'), {
    defaultEdgeType: 'arrow',
    renderEdgeLabels: true,
    enableEdgeEvents: true,
    labelFont: 'Manrope, system-ui, sans-serif', labelSize: 12, labelWeight: '600',
    labelColor: { color: T.label }, edgeLabelColor: { color: T.label },
    edgeLabelFont: 'Manrope, system-ui, sans-serif', edgeLabelSize: 11, edgeLabelWeight: '600',
    labelDensity: 0.8, labelGridCellSize: 150, labelRenderedSizeThreshold: 5,
    zIndex: true, minCameraRatio: 0.003, maxCameraRatio: 30,
    nodeReducer, edgeReducer, defaultDrawNodeHover: drawHover,
  });
  bindRenderer();
  graph.on('nodeAttributesUpdated', ({ key }) => { if (wallets.has(key)) snapWallet(key); });
  graph.on('eachNodeAttributesUpdated', () => wallets.forEach((list, head) => snapWallet(head)));
  // The side panel narrows the stage without a window resize; keep sigma's canvases
  // (including its invisible mouse layer) the size of the stage, or they cover the panel.
  new ResizeObserver(() => { if (renderer) { renderer.resize(); renderer.refresh(); } }).observe($('sigma'));
}

// Big graphs: faint links, so overlaps shade by density rather than fill the
// stage (sigma blends premultiplied colours: a faint one needs dark channels), and no neighbourhood highlight on hover (each one redraws everything).
let big = false;
function tuneRenderer() {
  big = graph.order > 15000 || graph.size > 30000;
  renderer.setSetting('defaultEdgeType', big ? 'line' : 'arrow');
  renderer.setSetting('labelDensity', big ? 0.35 : 0.8);
  renderer.setSetting('labelRenderedSizeThreshold', big ? 7 : graph.order < 400 ? 0 : 5);
  renderer.setSetting('hideEdgesOnMove', big);
  // Zooming into a dense graph spreads entities apart instead of growing them
  // and their links into one smear.
  renderer.setSetting('zoomToSizeRatioFunction', big ? (r) => Math.max(1, Math.sqrt(r)) : Math.sqrt);
  renderer.setSetting('enableEdgeEvents', graph.size < 20000);
}

// g: {nodes, edges, labels?, txLabels?, types, format}; mode: 'replace' | 'add'
function load(g, label, mode = 'replace') {
  busy('Drawing ' + fmt(g.nodes.length) + ' entities');
  setTimeout(() => { try { merge(g, label, mode); } catch (e) { fail(e); } }, 20);
}

// Case log: in the desktop app every analyst step goes into a hash-chained
// audit log (see caselog.go). In a plain browser these do nothing.
// View only: nothing in the graph can be changed (no edits, labels, merges or
// crawls). Viewing, filters, layouts, tracing and exports still work. Started
// with --view-only, the lock holds for the whole session and other files
// can't be opened.
let viewOnly = false, viewLocked = false, startupImport = false;
function blocked(what) {
  if (!viewOnly) return false;
  toast(viewLocked ? 'View only: this session is locked against changes' : 'View only: switch to Editing to ' + (what || 'change the graph'));
  return true;
}
function setViewOnly(on, locked, later) {
  if (viewLocked && !on) return;
  const was = viewOnly;
  viewOnly = on; if (locked) viewLocked = true;
  document.body.classList.toggle('viewonly', on);
  document.body.classList.toggle('viewlocked', viewLocked);
  const b = $('viewBtn');
  b.setAttribute('aria-pressed', on ? 'true' : 'false');
  b.textContent = on ? (viewLocked ? 'View only · locked' : 'View only') : 'Editing';
  b.title = viewLocked ? 'Started with --view-only: changes are locked for this session' : on ? 'Nothing can be changed. Click to allow editing.' : 'Click to switch to view only';
  b.disabled = viewLocked;
  if (!locked) store.set('viewOnly', on ? '1' : '');
  if (on) { if (linkFrom) endLinkMode(); if ($('dCrawl').open && !proc) $('dCrawl').close(); }
  if (graph && selected && graph.hasNode(selected)) renderDetails(selected); else if (graph && selectedEdge && graph.hasEdge(selectedEdge)) renderEdgeDetails(selectedEdge);
  if (was !== on && !locked) (later ? fileSteps.push(['view only', { on }]) : step('view only', { on }));
}
let restoring = ''; // the case-log kind while a saved graph is put back
// Each step goes to the log of the case it belongs to: one tab is one case.
// A step logged after an await names the case it started in: another tab may be open by then.
// Resolves to whether the step was written: only then may a message say so.
function step(kind, data, id = caseId()) {
  if (!GV.native) return Promise.resolve(false);
  return GV.app.LogStep(id, kind, data || {}).then(() => true, () => false); // the app reports the error itself
}
// A step the case log did not take is missing from the report, so the warning stays until closed.
GV.on('caselog:error', (why) => {
  if (!$('logFail')) document.body.insertAdjacentHTML('beforeend', '<div class="pkgbar bad" id="logFail" role="alert"><span></span><button class="x" aria-label="Close">×</button></div>');
  $('logFail').firstChild.textContent = `NOT in the case log, so the report will lack it: ${why}. Fix the cause (a full disk?), then repeat the step.`;
  $('logFail').lastChild.onclick = () => $('logFail').remove();
});
// Steps about files read for an import wait for it, so they go to the case the files load into.
let fileSteps = [];
const logFileSteps = () => fileSteps.splice(0).forEach(([k, d]) => step(k, d));
async function sha256Hex(data) {
  try {
    const buf = typeof data === 'string' ? new TextEncoder().encode(data) : data;
    const h = await crypto.subtle.digest('SHA-256', buf);
    return [...new Uint8Array(h)].map((b) => b.toString(16).padStart(2, '0')).join('');
  } catch { return ''; }
}
// The entity shown as label: reopening a tab renumbers its nodes.
const nodeNamed = (label) => graph.findNode((k) => nodeLabel(k) === label);
const nodeLabel = (k) => (graph && graph.hasNode(k) ? graph.getNodeAttribute(k, 'd').label : k);

// Before v0.48.0 a Bitcoin link carried its whole output, whatever its sender
// put in. A graph is marked btcCapped once all its Bitcoin amounts are capped.
const btcCapped = (g) => !!g.btcCapped || !g.edges.some((e) => /\d BTC\b/.test(e.label));
const OLD_BTC = 'Bitcoin amounts here may be wrong: this graph was saved before v0.48.0, comes from a file that does not say, or has transactions whose rows are incomplete. Importing the whole crawl CSV into a new tab usually corrects them.';
// Before v0.54.0 failed EVM and Tron transactions counted as payments. A graph
// is marked noFailed once they are left out. Tokens never had the problem.
const noFailed = (g) => !!g.noFailed || !g.edges.some((e) => /\d (ETH|BNB|POL|AVAX|CELO|TRX|native)\b/.test(e.label));
const OLD_FAILED = 'Ethereum and Tron amounts here may count failed transactions, which moved no money: this graph was saved before v0.54.0, or comes from a file that does not say. Import the crawl CSV into a new tab to correct them.';
const oldAmounts = () => [!meta.btcCapped && OLD_BTC, !meta.noFailed && OLD_FAILED].filter(Boolean);
const oldAmountsNote = () => oldAmounts().map((text) => `<p class="small"><b>${text}</b></p>`).join('');

function merge(g, label, mode) {
  stopForce();
  ensureGraph();
  const replace = mode === 'replace' || graph.order === 0;
  if (replace && graph.order && !restoring) { leaveTab(); tabIdx = tabs.push({ id: tabId() }) - 1; } // a new graph opens in a new tab
  if (replace) {
    graph.clear(); undoStack = []; $('undo').disabled = true; typeColors = new Map(); hiddenTypes = new Set();
    selected = selectedEdge = hovered = null; focusSet = null; flowSet = null; ptaxBRL.clear(); pathNodes = pathEdges = null; pathFrom = null; expandedHubs = new Set(); forcedHubs = new Set(); flippedClusters = new Set(); homes.clear(); walletOf.clear(); wallets.clear(); closeDetails();
    nodeChange.clear(); edgeChange.clear();
    meta = { label, format: g.format || '', types: { ...(g.types || {}) }, btcCapped: btcCapped(g), noFailed: noFailed(g) };
    flow.t0 = NaN; // a new graph starts with its own full date range
  } else {
    if (mode === 'compare') { nodeChange.clear(); edgeChange.clear(); }
    meta.label = meta.label + ' + ' + label; Object.assign(meta.types, g.types || {});
    meta.btcCapped &&= btcCapped(g); meta.noFailed &&= noFailed(g);
    if (g.format && !meta.format.includes(g.format)) meta.format += ' + ' + g.format;
  }
  // index existing entities by value so the same address merges into one entity
  const byValue = new Map();
  graph.forEachNode((k, a) => byValue.set(a.d.label.toLowerCase(), k));
  const idMap = new Map(), added = [];
  const saved = replace && g.nodes.length > 0 && g.nodes.every((n) => n.x !== undefined && n.y !== undefined && n.x !== null && !isNaN(n.x));
  for (const n of g.nodes) {
    const key = String(n.label).toLowerCase();
    const ex = byValue.get(key);
    if (ex) {
      idMap.set(n.id, ex);
      const d = graph.getNodeAttribute(ex, 'd');
      if (!d.notes && n.notes) d.notes = n.notes;
      if ((d.type === 'Address' || d.type === 'node') && n.type !== 'Address') d.type = n.type;
      const have = new Set(d.props.map((p) => p[0] + '\u0000' + p[1]));
      for (const p of n.props || []) if (!have.has(p[0] + '\u0000' + p[1])) d.props.push(p);
      continue;
    }
    let id = String(n.id); if (graph.hasNode(id)) id = uid();
    idMap.set(n.id, id); byValue.set(key, id);
    const d = { label: String(n.label), type: n.type || 'Address', props: n.props || [], notes: n.notes || '', bookmark: n.bookmark ?? -1 };
    graph.addNode(id, { x: saved ? n.x : 0, y: saved ? n.y : 0, mx: saved ? n.x : undefined, my: saved ? n.y : undefined, size: 3, d });
    added.push(id);
  }
  if (mode === 'compare') { markGone(g, idMap); added.forEach((k) => nodeChange.set(k, 'new')); }
  const seen = new Set();
  // Same pair, text and details means the same link; repeated payments differ in hash or date.
  const linkKey = (s, t, label, props) => [s, t, label, JSON.stringify(props)].join('\u0000');
  if (!replace) graph.forEachEdge((e, a, s, t) => seen.add(linkKey(s, t, a.label, a.p || [])));
  for (const e of g.edges) {
    const s = idMap.get(e.s), t = idMap.get(e.t);
    if (s === undefined || t === undefined) continue;
    // Overlapping crawls share transactions: add only the ones not in the graph
    // yet, as a link of their own, so totals don't count them twice and the
    // existing links (and any label typed on them) stay as they are.
    let link = e;
    if (!replace && e.tx) {
      // A hash in the graph covers all of its rows; a hashless row is dropped
      // only as many times as the graph already has it.
      const have = txsInGraph(s, t, e.tx.unit), drop = new Map();
      for (const k of Object.keys(e.tx.rows)) if (have.has(k)) drop.set(k, k[0] === '\u0000' ? have.get(k) : Infinity);
      const rows = Object.entries(e.tx.rows);
      if (rows.every(([k, x]) => (drop.get(k) || 0) >= x[0])) continue;
      if (drop.size) link = R.withoutTxs(e, drop);
    }
    const props = (link.props || []).filter((p) => p[0] !== 'Transaction label');
    const k = linkKey(s, t, link.label || '', props);
    if (!replace && !link.tx && seen.has(k)) continue; // links with tx were compared above
    seen.add(k);
    const note = (link.props || []).find((p) => p[0] === 'Transaction label');
    const added = graph.addEdge(s, t, { label: link.label || '', size: 1, p: props, note: note ? note[1] : undefined, tx: link.tx });
    if (mode === 'compare') edgeChange.set(added, 'new');
  }
  const nl = applyLabels(g.labels || [], g.txLabels || []);
  renderTabs();
  logFileSteps();
  step(restoring || 'graph loaded', {
    source: label || '', format: g.format || '', mode: replace ? 'replace' : mode,
    entities_read: g.nodes.length, links_read: (g.edges || []).length, labels_applied: nl || 0,
    entities_now: graph.order, links_now: graph.size, failed_transactions_left_out: g.failed || 0,
  });
  if (!restoring || unchecked.has(caseId())) localChecks();
  hasSavedLayout = false;
  graph.forEachNode((k, a) => { if (a.mx !== undefined) hasSavedLayout = true; });
  if (replace) {
    let wide = false;
    if (saved) {
      let x0 = Infinity, x1 = -Infinity, y0 = Infinity, y1 = -Infinity;
      graph.forEachNode((k, a) => { x0 = Math.min(x0, a.x); x1 = Math.max(x1, a.x); y0 = Math.min(y0, a.y); y1 = Math.max(y1, a.y); });
      const w = x1 - x0 + 1, h = y1 - y0 + 1; wide = (w / h > 3.5 || h / w > 3.5) && /mtgl|Maltego/.test(g.format || '');
    }
    restyle();
    if (!saved || wide) { seedPositions(); startForce(Math.min(20000, 2500 + graph.order * 1.5)); }
    else setLayoutButton(/Maltego/.test(g.format || '') ? 'maltego' : '');
    renderer.getCamera().setState({ x: 0.5, y: 0.5, ratio: 1, angle: 0 });
  } else {
    restyle();
    placeNear(added);
    if (added.length) startForce(Math.min(8000, 1500 + graph.order));
  }
  $('empty').hidden = !!graph.order;
  busy('');
  if (mode === 'compare' && !replace) toast(changeSummary());
  else if (!replace) toast(`Added ${fmt(added.length)} new entities${nl ? `, labelled ${fmt(nl)}` : ''}`);
  else if (nl) toast(`Labelled ${fmt(nl)} entities or links`);
  if (g.failed) toast(`Left out ${fmt(g.failed)} failed transaction(s), which moved no money. Their rows stay in the CSV.`, 6000);
  if (oldAmounts().length) toast(oldAmounts().join(' '), 10000);
  scheduleSave();
}

// Compare: mark what the graph has that the new crawl doesn't, matching
// entities by value and links by transaction (as merging does).
function markGone(g, idMap) {
  const values = new Set(g.nodes.map((n) => String(n.label).toLowerCase()));
  graph.forEachNode((k, a) => { if (!values.has(a.d.label.toLowerCase())) nodeChange.set(k, 'gone'); });
  const txs = new Set(), links = new Set();
  for (const e of g.edges) {
    const s = idMap.get(e.s), t = idMap.get(e.t);
    if (e.tx) for (const row of Object.keys(e.tx.rows)) txs.add([s, t, e.tx.unit, row].join('\u0000'));
    else links.add([s, t, e.label || ''].join('\u0000'));
  }
  graph.forEachEdge((e, a, s, t) => {
    if (!a.tx) { if (!links.has([s, t, a.label].join('\u0000'))) edgeChange.set(e, 'gone'); return; }
    const rows = Object.keys(a.tx.rows), kept = rows.filter((row) => txs.has([s, t, a.tx.unit, row].join('\u0000'))).length;
    if (kept < rows.length) edgeChange.set(e, kept ? 'partial' : 'gone'); // partial: lost some of its transactions
  });
}
function changeSummary() {
  const count = (m, v) => [...m.values()].filter((x) => x === v).length;
  return `New: ${fmt(count(nodeChange, 'new'))} entities, ${fmt(count(edgeChange, 'new'))} links · not in the new crawl: `
    + `${fmt(count(nodeChange, 'gone'))} entities, ${fmt(count(edgeChange, 'gone'))} links · partly missing: ${fmt(count(edgeChange, 'partial'))} links`;
}
// While changes are highlighted: new in green, gone in red, partly gone in orange, the rest dimmed.
function changeColor(change) { return view.changes ? CHANGE_COLORS[change] || T.dim : ''; }

// labels: [[value,label,cat]] applied to entities; txLabels: [[hash,label]] to transaction entities and links
function applyLabels(labels, txLabels) {
  if (!labels.length && !txLabels.length) return 0;
  const byValue = new Map(); graph.forEachNode((k, a) => byValue.set(a.d.label.toLowerCase(), k));
  let n = 0;
  for (const [v, l, c] of labels) {
    const k = byValue.get(v.toLowerCase()); if (!k) continue;
    const d = graph.getNodeAttribute(k, 'd');
    d.notes = l; n++;
    if (c && !d.props.some((p) => p[0] === 'Category')) d.props.unshift(['Category', c, 'category']);
  }
  if (txLabels.length) {
    const tx = new Map(txLabels.map(([h, l]) => [h.toLowerCase(), l]));
    graph.forEachNode((k, a) => { const l = tx.get(a.d.label.toLowerCase()); if (l) { a.d.notes = l; n++; } });
    graph.forEachEdge((e, a) => {
      for (const p of a.p || []) for (const h of String(p[1]).split('\n')) {
        const l = tx.get(h.trim().toLowerCase());
        if (l) { a.note = l; n++; return; }
      }
    });
  }
  return n;
}

// Several links between the same two entities (in the same direction) would draw
// on top of each other, with their labels stacked into an unreadable smudge.
// Draw them as one thicker line labelled with the count and, for amounts, the total.
// Updates every link's attributes. Naming zIndex makes sigma index links it
// hasn't drawn yet (new or hidden ones) instead of failing with "can't be repaint".
const updateLinks = (fn, attributes) => graph.updateEachEdgeAttributes(fn, { attributes: [...attributes, 'zIndex'] });
function groupParallel() {
  const groups = new Map();
  graph.forEachEdge((e, a, s, t) => {
    const k = (walletOf.get(s) || s) + '\u0000' + (walletOf.get(t) || t); // a wallet's addresses share links
    const g = groups.get(k);
    if (g) g.push(e); else groups.set(k, [e]);
  });
  const lead = new Map();
  parallel = new Map();
  for (const list of groups.values()) {
    if (list.length < 2) continue;
    parallel.set(list[0], list);
    let sum = 0, numeric = true, notes = 0;
    for (const e of list) {
      const a = graph.getEdgeAttributes(e), v = String(a.label || '').replace(/,/g, '').trim();
      if (a.note) notes++;
      if (/^-?\d+(\.\d+)?$/.test(v)) sum += parseFloat(v); else numeric = false;
    }
    const total = numeric ? ' · total ' + (+sum.toFixed(8)).toString() : '';
    lead.set(list[0], { n: list.length, plabel: fmt(list.length) + ' links' + total + (notes ? ' · ' + fmt(notes) + ' labelled' : '') });
    for (let i = 1; i < list.length; i++) lead.set(list[i], { dup: list[0] });
  }
  updateLinks((e, a) => {
    const g = lead.get(e);
    a.pn = g && g.n ? g.n : 0; a.plabel = g && g.plabel ? g.plabel : undefined; a.pdup = g && g.dup ? g.dup : undefined;
    return a;
  }, ['pn', 'plabel', 'pdup']);
  // link width from the amount it carries (summed for grouped links), on a log
  // scale within its unit: 10,000 USDT and 5 ETH are not compared.
  // A bundle of parallel links counts the sum of its amounts in the lead's unit.
  const amtOf = (e, a) => {
    const list = parallel.get(e);
    if (!list) return a.amt;
    let v = 0, any = false;
    for (const x of list) {
      const b = graph.getEdgeAttributes(x);
      if (b.amt > 0 && b.unit === a.unit) { v += b.amt; any = true; }
    }
    return any ? v : NaN;
  };
  const range = new Map(); // unit -> [log of the smallest, log of the largest]
  graph.forEachEdge((e, a) => {
    const v = a.pdup ? NaN : amtOf(e, a);
    if (!(v > 0)) return;
    const r = range.get(a.unit) || [Infinity, -Infinity];
    range.set(a.unit, [Math.min(r[0], Math.log(v)), Math.max(r[1], Math.log(v))]);
  });
  updateLinks((e, a) => {
    const v = a.pdup ? NaN : amtOf(e, a);
    const [L0, L1] = range.get(a.unit) || [0, 0];
    a.w = v > 0 && L1 > L0 ? 0.7 + 5.3 * ((Math.log(v) - L0) / (L1 - L0)) : v > 0 ? 2 : 0;
    return a;
  }, ['w']);
}

// Amount and date carried by each link, read from its value and properties.
// Text like "1.5 BTC" or "200 USDC.e" (Maltego links); crawled links carry the number itself.
// The number may group thousands and use either decimal mark: "1,234.5", "1.234,5", "1,5".
const AMT = /^\s*(-?(?:\d{1,3}(?:[.,]\d{3})+|\d+)(?:[.,]\d+)?(?:e-?\d+)?)\s*(\d*[A-Za-z][\w.]{0,11})?\s*$/;
function parseAmt(v) {
  const m = String(v ?? '').match(AMT);
  return m ? R.parseNumber(m[1]) : NaN;
}
// The unit after an amount, such as ETH in "1.5 ETH"; '' when there is none.
function amtUnit(v) {
  const m = String(v ?? '').match(AMT);
  return m && m[2] ? m[2].toUpperCase() : '';
}
function parseTime(v) {
  const s = String(v ?? '').trim();
  if (/^\d{10}$/.test(s)) return +s * 1000;
  if (/^\d{13}$/.test(s)) return +s;
  if (!/^\d{4}-\d{2}-\d{2}/.test(s)) return NaN;
  const t = Date.parse(s.replace(' UTC', 'Z').replace(/^(\d{4}-\d{2}-\d{2}) (\d)/, '$1T$2'));
  return isNaN(t) ? Date.parse(s.slice(0, 10)) : t;
}
function measureFlow() {
  let amt = false, t0 = Infinity, t1 = -Infinity;
  const units = new Set();
  updateLinks((e, a) => {
    // The exact total when the link has one; the label may be rounded.
    if (a.tx && a.tx.hasV) {
      // A crawled link: its transactions hold the exact amounts, and the unit is any token name.
      a.amt = Object.values(a.tx.rows).reduce((sum, x) => sum + x[1], 0);
      a.unit = a.tx.unit.trim().toUpperCase();
    } else {
      const tv = (a.p || []).find((p) => /^(total )?value|amount$/i.test(p[0]));
      const src = tv && !isNaN(parseAmt(tv[1])) ? tv[1] : a.label;
      a.amt = parseAmt(src); a.unit = amtUnit(src);
    }
    if (a.amt > 0) { amt = true; units.add(a.unit); }
    let lo = Infinity, hi = -Infinity;
    for (const p of a.p || []) {
      if (!/date|time|seen|block time/i.test(p[0])) continue;
      const t = parseTime(p[1]); if (!isNaN(t)) { lo = Math.min(lo, t); hi = Math.max(hi, t); }
    }
    if (lo === Infinity) { const t = parseTime(a.label); if (!isNaN(t)) lo = hi = t; } // Maltego links often carry the date as their text
    a.t0 = lo === Infinity ? NaN : lo; a.t1 = hi === -Infinity ? NaN : hi;
    // The known times money moved, sorted, so a trace can pick the one that carried it:
    // each transaction's own, or the two ends of a Maltego link's date range.
    const all = a.tx ? Object.values(a.tx.rows).map((x) => parseTime(x[2])) : [a.t0, a.t1];
    const times = all.filter((t) => !isNaN(t));
    a.times = times.length ? times.sort((x, y) => x - y) : null;
    a.undated = times.length < all.length; // some transaction has no date
    a.dayOnly = !!a.tx && times.length > 0 && Object.values(a.tx.rows).every((x) => /^\d{4}-\d{2}-\d{2}$/.test(String(x[2]).trim()));
    if (!isNaN(a.t0)) { t0 = Math.min(t0, a.t0); t1 = Math.max(t1, a.t1); }
    return a;
  }, ['amt', 'unit', 't0', 't1', 'times', 'undated', 'dayOnly']);
  // Amounts with no unit (often Maltego links) in a graph with just one unit,
  // say BTC, are in that unit: one minimum and one width scale for both.
  const named = [...units].filter(Boolean);
  if (named.length === 1 && units.has('')) {
    graph.forEachEdge((e, a) => { if (a.amt > 0 && !a.unit) a.unit = named[0]; });
    units.delete('');
  }
  const fakes = graph.filterEdges((e, a) => isFake(a)).length;
  $('noFakeL').hidden = !fakes; $('noFakeN').textContent = fmt(fakes);
  const hadDates = !isNaN(flow.t0);
  flow = { amt, t0: t0 === Infinity ? NaN : t0, t1: t1 === -Infinity ? NaN : t1 };
  $('amtFilter').hidden = !amt; $('widthAmtL').hidden = !amt;
  // One minimum per unit: a dust limit in USDT must not hide ETH links.
  const sel = $('amtUnit'), keep = sel.value;
  sel.innerHTML = [...units].sort().map((u) => `<option value="${esc(u)}">${esc(u || 'no unit')}</option>`).join('');
  sel.hidden = units.size < 2;
  if (units.has(keep)) sel.value = keep;
  for (const u of minByUnit.keys()) if (!units.has(u)) minByUnit.delete(u);
  $('minAmt').value = minByUnit.get(sel.value) || '';
  stopPlay(); // a changed graph has its own range
  $('dateFilter').hidden = isNaN(flow.t0);
  if (isNaN(flow.t0)) { $('dFrom').value = $('dTo').value = ''; }
  else {
    $('dFrom').min = $('dTo').min = day(flow.t0); $('dFrom').max = $('dTo').max = day(flow.t1);
    // A range kept from an earlier graph that misses this one entirely would
    // hide everything: start again from the full range.
    const f = Date.parse($('dFrom').value), t = Date.parse($('dTo').value) + 864e5;
    if (!hadDates || !$('dFrom').value || f > flow.t1 || t < flow.t0) { $('dFrom').value = day(flow.t0); $('dTo').value = day(flow.t1); $('dSlide').value = 100; }
  }
}

function restyle() {
  if (renderer) renderer.refresh(); // index entities added since the last frame before partial updates
  const counts = new Map();
  graph.forEachNode((k, a) => counts.set(a.d.type, (counts.get(a.d.type) || 0) + 1));
  const sorted = [...counts.entries()].sort((a, b) => b[1] - a[1]);
  sorted.forEach(([t]) => colorFor(t));
  typeInfo = new Map(sorted.map(([t, c]) => [t, { color: colorFor(t), count: c, name: typeName(t) }]));
  const N = graph.order, f = N > 20000 ? 0.7 : 1.1;
  graph.updateEachNodeAttributes((k, a) => {
    a.color = colorFor(a.d.type);
    a.label = display(a.d);
    a.size = Math.min(22, (N < 300 ? 5 : 2.6) + Math.sqrt(graph.degree(k)) * f);
    return a;
  }, { attributes: ['color', 'label', 'size'] });
  graph.updateEachEdgeAttributes((e, a) => { a.dlabel = a.note ? a.note + (a.label && a.label !== 'link' ? ' · ' + a.label : '') : a.label; return a; }, { attributes: ['dlabel'] });
  measureFlow();
  groupParallel();
  searchIndex = null;
  tuneRenderer();
  renderTypes();
  applyFilters(); pinsChanged();
  if (selected && graph.hasNode(selected)) renderDetails(selected);
  else if (selectedEdge && graph.hasEdge(selectedEdge)) renderEdgeDetails(selectedEdge);
}

function stats() {
  const types = typeInfo.size;
  const shown = graph ? graph.order - hiddenNodes.size - walletOf.size + wallets.size : 0; // a wallet counts once
  $('stats').innerHTML = graph && graph.order
    ? `${shown < graph.order ? `drawing ${fmt(shown)} of ` : ''}${fmt(graph.order)} entities · ${fmt(graph.size)} links · ${types} type${types === 1 ? '' : 's'}`
    : 'Empty graph: add entities, import a CSV or run a crawler';
  $('stats').title = meta.format || '';
}

// ---------- positions ----------
function graphRadius() { return Math.sqrt(Math.max(graph.order, 1)) * 20; }
function seedPositions() {
  const Rr = graphRadius();
  const keys = graph.nodes().sort((a, b) => graph.degree(b) - graph.degree(a));
  const pos = new Map();
  const nHubs = Math.max(1, keys.filter((k) => graph.degree(k) >= 3).length);
  for (const k of keys) {
    let anchor = null;
    if (graph.degree(k) < 3 || pos.size > nHubs) graph.forEachNeighbor(k, (nb) => { if (!anchor && pos.has(nb)) anchor = nb; });
    let x, y;
    if (anchor) { const p = pos.get(anchor), a = Math.random() * 6.283, r = Rr * (0.02 + Math.random() * 0.05); x = p[0] + Math.cos(a) * r; y = p[1] + Math.sin(a) * r; }
    else { const a = Math.random() * 6.283, r = Rr * Math.sqrt(Math.random()); x = Math.cos(a) * r; y = Math.sin(a) * r; }
    pos.set(k, [x, y]);
  }
  graph.updateEachNodeAttributes((k, a) => { const p = pos.get(k); a.x = p[0]; a.y = p[1]; return a; }, { attributes: ['x', 'y'] });
}
function placeNear(keys) {
  if (!keys.length) return;
  const set = new Set(keys);
  let cx = 0, cy = 0, c = 0, span = 1;
  graph.forEachNode((k, a) => { if (!set.has(k)) { cx += a.x; cy += a.y; c++; } });
  if (c) { cx /= c; cy /= c; graph.forEachNode((k, a) => { if (!set.has(k)) span = Math.max(span, Math.abs(a.x - cx), Math.abs(a.y - cy)); }); }
  const placed = new Set();
  for (let pass = 0; pass < 3; pass++) for (const k of keys) {
    if (placed.has(k)) continue;
    let anchor = null; graph.forEachNeighbor(k, (nb) => { if (!anchor && (!set.has(nb) || placed.has(nb))) anchor = nb; });
    const a = Math.random() * 6.283;
    if (anchor) { const p = graph.getNodeAttributes(anchor); graph.mergeNodeAttributes(k, { x: p.x + Math.cos(a) * span * 0.06, y: p.y + Math.sin(a) * span * 0.06 }); placed.add(k); }
    else if (pass === 2) { const r = span * 0.4 * Math.sqrt(Math.random()); graph.mergeNodeAttributes(k, { x: cx + Math.cos(a) * r, y: cy + Math.sin(a) * r }); placed.add(k); }
  }
}
// A collapsed wallet's addresses sit on its entity, so their links start there.
function snapWallet(head) {
  if (!graph.hasNode(head)) return; // deleted since the filters ran
  const { x, y } = graph.getNodeAttributes(head);
  for (const k of wallets.get(head)) if (k !== head && graph.hasNode(k)) graph.mergeNodeAttributes(k, { x, y });
}
function snapWallets() {
  for (const [k, head] of walletOf) {
    if (k === head || homes.has(k)) continue;
    const a = graph.getNodeAttributes(k), h = graph.getNodeAttributes(head);
    homes.set(k, [head, a.x - h.x, a.y - h.y]);
  }
  for (const k of [...homes.keys()]) {
    if (walletOf.has(k) && walletOf.get(k) !== k) continue;
    if (graph.hasNode(k)) { const [x, y] = homeOf(k); graph.mergeNodeAttributes(k, { x, y }); }
    homes.delete(k);
  }
  wallets.forEach((list, head) => snapWallet(head));
}
function viewCenter() {
  const { width, height } = renderer.getDimensions();
  return renderer.viewportToGraph({ x: width / 2, y: height / 2 });
}

// ---------- hover label ----------
function drawHover(ctx, d, st) {
  const size = st.labelSize;
  ctx.font = `${st.labelWeight} ${size}px ${st.labelFont}`;
  const label = d.label || '';
  const w = label ? ctx.measureText(label).width + 14 : 0, h = size + 10;
  ctx.fillStyle = T.dark ? '#1e252d' : '#ffffff';
  ctx.shadowColor = 'rgba(0,0,0,0.35)'; ctx.shadowBlur = 10;
  ctx.beginPath();
  if (label) ctx.roundRect(d.x + d.size + 4, d.y - h / 2, w, h, 5);
  ctx.arc(d.x, d.y, d.size + 3, 0, Math.PI * 2);
  ctx.fill(); ctx.shadowBlur = 0;
  ctx.fillStyle = d.color; ctx.beginPath(); ctx.arc(d.x, d.y, d.size, 0, Math.PI * 2); ctx.fill();
  if (label) { ctx.fillStyle = T.label; ctx.fillText(label, d.x + d.size + 11, d.y + size / 3); }
}

// ---------- reducers ----------
function nodeReducer(k, a) {
  if (hiddenNodes.has(k)) return { ...a, hidden: true };
  const w = walletOf.get(k);
  if (w && w !== k) return { ...a, size: 0.1, label: '', zIndex: -1 };
  if (w) a = { ...a, label: (a.label || '') + ' · cluster of ' + fmt(wallets.get(k).length), size: a.size + 4 };
  const cc = changeColor(nodeChange.get(k));
  if (cc) a = { ...a, color: cc };
  const r = { ...a };
  const bn = bundles.get(k);
  if (bn) { r.label = (a.label || '') + '  +' + fmt(bn); r.size = a.size + 2; }
  if (pathNodes) {
    if (pathNodes.has(k)) { r.forceLabel = true; r.zIndex = 2; r.highlighted = k === selected || k === hovered; if (k === pathEnds[0] || k === pathEnds[1]) r.color = T.acc; }
    else { r.color = T.dim; r.label = ''; r.zIndex = 0; }
    return r;
  }
  if ((flowSet && !flowSet.nodes.has(k)) || (findSet && !findSet.has(k))) { r.color = T.dim; r.label = ''; r.zIndex = 0; return r; }
  if (!view.labels) r.label = '';
  if (k === linkFrom) { r.highlighted = true; r.forceLabel = true; r.color = T.acc; r.label = a.label; return r; }
  if (!focusSet && labelSet && r.label) { if (labelSet.has(k)) r.forceLabel = true; else r.label = ''; }
  if (focusSet) {
    if (k === selected || k === hovered) { r.highlighted = true; r.forceLabel = true; r.zIndex = 2; if (k === selected) r.color = T.acc; r.label = a.label; }
    else if (focusSet.has(k)) { r.zIndex = 1; if (labelSet) { if (labelSet.has(k)) r.forceLabel = true; else r.label = ''; } }
    else { r.color = T.dim; r.label = ''; r.zIndex = 0; }
  }
  return r;
}
function edgeReducer(k, a) {
  const [s0, t0] = graph.extremities(k);
  if (hiddenNodes.has(s0) || hiddenNodes.has(t0) || hiddenEdges.has(a.pdup || k)) return { ...a, hidden: true };
  const s = walletOf.get(s0) || s0, t = walletOf.get(t0) || t0;
  if (s === t && walletOf.has(s0)) return { ...a, hidden: true }; // inside one wallet
  let cc = '';
  if (view.changes) {
    const group = (parallel.get(k) || [k]).map((e) => edgeChange.get(e));
    cc = changeColor(group.includes('new') ? 'new' : group.every((c) => c === 'gone') ? 'gone' : group.some(Boolean) ? 'partial' : '');
  }
  const mode = view.mode;
  if (pathEdges) {
    if (pathEdges.has(k)) return { ...a, color: T.acc, size: 3.5, zIndex: 2, label: mode === 'off' ? '' : pathLabels.get(k) };
    if (graph.size > 3000 || a.pdup) return { ...a, hidden: true };
    return { ...a, color: T.dim, label: '' };
  }
  if (flowSet && !flowSet.edges.has(k)) return { ...a, color: T.dim, label: '' };
  if (findSet && !findSet.has(graph.source(k)) && !findSet.has(graph.target(k))) return { ...a, color: T.dim, label: '' };
  if (k === selectedEdge) return { ...a, color: T.edgeSel, size: 3, zIndex: 2, label: a.dlabel === 'link' ? '' : a.dlabel };
  if (a.pdup) return { ...a, hidden: true };
  const lab = a.pn ? a.plabel : a.dlabel === 'link' ? '' : a.dlabel;
  if (a.pn) a = { ...a, size: Math.min(6, 1 + Math.log2(a.pn)) };
  if (a.w && view.width) a = { ...a, size: a.w };
  const active = hovered || selected;
  if (active) {
    if (s === active || t === active) {
      const wide = a.pn || (a.w && view.width);
      const size = wide ? a.size + 0.6 : activeDeg > 60 ? 0.8 : 1.6;
      const showLabel = mode !== 'off' && (activeDeg <= 40 || a.pn);
      return { ...a, color: T.edgeHi, size, zIndex: 1, label: showLabel ? lab : '' };
    }
    if (!view.edges || graph.size > 3000) return { ...a, hidden: true };
    return { ...a, color: T.dim, label: '' };
  }
  if (!view.edges) return { ...a, hidden: true };
  return { ...a, color: cc || (a.note ? T.edgeHi : big ? T.faint : T.edge), size: a.note ? 2 : a.size, label: mode === 'always' || (a.note && mode !== 'off') ? lab : '' };
}

function setFocus() {
  if (!renderer) return;
  const active = hovered || selected;
  activeDeg = active && graph.hasNode(active) ? graph.degree(active) : 0;
  if (!active || !graph.hasNode(active)) focusSet = null;
  else {
    focusSet = new Set([active]);
    for (const m of wallets.get(active) || [active]) for (const n of graph.neighbors(m)) focusSet.add(walletOf.get(n) || n);
    if (selected) focusSet.add(selected);
  }
  pickFocusLabels();
  refresh();
}

// Label the neighbours of the focused entity only where the label has room:
// neighbours packed in a tight ring would otherwise print on top of each other.
function pickFocusLabels() {
  labelSet = null;
  if (!renderer || !graph || !$('showLabels').checked || pathNodes) return;
  const active = hovered || selected;
  if (!focusSet || !active) { pickGlobalLabels(); return; }
  if (focusSet.size > 400) return;
  const boxes = [], set = new Set();
  const fits = (b) => boxes.every((o) => b.x1 < o.x0 || b.x0 > o.x1 || b.y1 < o.y0 || b.y0 > o.y1);
  const boxFor = (k, pad) => {
    const a = graph.getNodeAttributes(k), p = renderer.graphToViewport(a), r = renderer.scaleSize(a.size) + 2;
    const w = String(a.label || '').length * 7 + pad;
    return { x0: p.x - r, x1: p.x + r + 4 + w, y0: p.y - 10, y1: p.y + 10 };
  };
  for (const k of [selected, hovered]) if (k && graph.hasNode(k)) boxes.push(boxFor(k, 16));
  const rest = [...focusSet].filter((k) => k !== selected && k !== hovered && !hiddenNodes.has(k) && graph.hasNode(k));
  const ties = (k) => { let n = 0; for (const f of [selected, hovered]) if (f && f !== k && graph.hasNode(f)) n += graph.edges(f, k).length + graph.edges(k, f).length; return n; };
  const w = new Map(rest.map((k) => [k, ties(k)]));
  rest.sort((x, y) => w.get(y) - w.get(x) || graph.degree(y) - graph.degree(x));
  for (const k of rest) { const b = boxFor(k, 4); if (fits(b)) { boxes.push(b); set.add(k); } }
  labelSet = set;
}
// With nothing focused, label the biggest entities on screen whose labels don't
// collide (sigma's own grid lets long hashes from neighbouring cells overlap).
function pickGlobalLabels() {
  if (graph.order > 20000) return;
  const { width, height } = renderer.getDimensions(), boxes = [], set = new Set(), cand = [];
  const fits = (b) => boxes.every((o) => b.x1 < o.x0 || b.x0 > o.x1 || b.y1 < o.y0 || b.y0 > o.y1);
  graph.forEachNode((k, a) => {
    if (hiddenNodes.has(k) || !a.label) return;
    const p = renderer.graphToViewport(a);
    if (p.x < -50 || p.y < -20 || p.x > width + 10 || p.y > height + 20) return;
    cand.push([k, a, p]);
  });
  cand.sort((x, y) => y[1].size - x[1].size || graph.degree(y[0]) - graph.degree(x[0]));
  for (const [k, a, p] of cand) {
    const r = renderer.scaleSize(a.size) + 2, w = String(a.label).length * 7 + 4;
    const b = { x0: p.x - r, x1: p.x + r + 4 + w, y0: p.y - 10, y1: p.y + 10 };
    if (fits(b)) { boxes.push(b); set.add(k); if (set.size >= 250) break; }
  }
  labelSet = set;
}
// Re-pick labels shortly after the view changes (pan, zoom, force layout ticks).
// Only refresh when the picked set changes, so this settles instead of looping.
let labelTimer = 0;
const setKey = () => (labelSet ? [...labelSet].join('|') : '');
function relabelSoon() {
  if (labelTimer) return;
  labelTimer = setTimeout(() => {
    labelTimer = 0;
    const before = setKey();
    pickFocusLabels();
    if (setKey() !== before) refresh();
  }, focusSet ? 30 : 180);
}

function bindRenderer() {
  renderer.on('afterRender', relabelSoon);
  renderer.on('enterNode', ({ node }) => { if (dragging) return; $('sigma').style.cursor = 'pointer'; if (!big) { hovered = node; setFocus(); } });
  renderer.on('leaveNode', () => { if (dragging) return; $('sigma').style.cursor = ''; if (!big) { hovered = null; setFocus(); } });
  renderer.on('enterEdge', () => { $('sigma').style.cursor = 'pointer'; });
  renderer.on('leaveEdge', () => { $('sigma').style.cursor = ''; });
  renderer.on('clickNode', ({ node }) => {
    if (dragMoved) return;
    if (pathFrom) { const from = pathFrom; endPathMode(); if (from !== node) tracePath(from, node); return; }
    if (linkFrom === '__pick') { startLinkMode(node); return; }
    if (linkFrom) { const from = linkFrom; endLinkMode(); if (from !== node) askLink(from, node); return; }
    select(node, false);
  });
  renderer.on('clickEdge', ({ edge }) => { if (!linkFrom) selectEdge(edge); });
  // A click on empty space leaves the current mode, or else clears the selection.
  renderer.on('clickStage', () => {
    if (dragMoved) return;
    if (pathFrom) { endPathMode(); return; }
    if (linkFrom) { endLinkMode(); return; }
    if (pathNodes) { clearPath(); return; }
    selected = null; selectedEdge = null;
    closeDetails(); setFocus();
  });
  renderer.on('doubleClickNode', ({ node, preventSigmaDefault }) => { preventSigmaDefault(); select(node, true); });
  // The running layout works on its own copy, so it pauses while an entity is
  // dragged and starts again around it, now pinned.
  let resume = false;
  renderer.on('downNode', ({ node }) => { dragging = node; dragMoved = false; const a = graph.getNodeAttributes(node); dragging0 = [a.x, a.y]; resume = !!fa2; stopForce(); });
  renderer.getMouseCaptor().on('mousemovebody', (e) => {
    if (!dragging) return;
    dragMoved = true;
    const p = renderer.viewportToGraph(e);
    graph.mergeNodeAttributes(dragging, { x: p.x, y: p.y });
    e.preventSigmaDefault(); e.original.preventDefault(); e.original.stopPropagation();
  });
  renderer.getMouseCaptor().on('mouseup', () => {
    if (dragging && dragMoved) {
      // A dragged entity stays pinned where it was dropped.
      const k = dragging, [x, y] = dragging0, was = !!graph.getNodeAttribute(k, 'fixed');
      graph.setNodeAttribute(k, 'fixed', true);
      pushUndo('Move entity', () => graph.hasNode(k) && graph.mergeNodeAttributes(k, { x, y, fixed: was }));
      pinsChanged(); scheduleSave();
      if (k === selected) renderDetails(k);
    }
    if (dragging && resume) startForce();
    dragging = null; setTimeout(() => (dragMoved = false), 0);
  });
}

// ---------- filters ----------
function renderTypes() {
  const keys = [...typeInfo.keys()];
  const typeRow = (t, idx) => {
    const i = typeInfo.get(t);
    return `<label title="${esc(t)}"><input type="checkbox" data-t="${idx}" ${hiddenTypes.has(t) ? '' : 'checked'}>`
      + `<span class="dot" style="background:${i.color}"></span><span class="nm">${esc(i.name)}</span>`
      + `<span class="n">${fmt(i.count)}</span></label>`;
  };
  $('types').innerHTML = keys.length ? keys.map(typeRow).join('') : '<p class="small">No entities yet.</p>';
  $('types').querySelectorAll('input').forEach((el) => el.addEventListener('change', () => {
    const t = keys[+el.dataset.t];
    el.checked ? hiddenTypes.delete(t) : hiddenTypes.add(t);
    applyFilters();
  }));
  let maxDeg = 0; graph.forEachNode((k) => { maxDeg = Math.max(maxDeg, graph.degree(k)); });
  $('minDeg').max = String(Math.max(5, Math.min(50, maxDeg)));
}
function applyFilters(again) {
  if (!graph) return;
  const minDeg = +$('minDeg').value, notes = $('onlyNotes').checked, leaves = $('hideLeaves').checked;
  hiddenNodes = new Set(); hiddenEdges = new Set(); linkShown = () => true;
  const minOf = (a) => minByUnit.get(a.unit) || 0, anyMin = [...minByUnit.values()].some((v) => v > 0);
  const day0 = $('dateFilter').hidden ? NaN : Date.parse($('dFrom').value), day1 = $('dateFilter').hidden ? NaN : Date.parse($('dTo').value) + 864e5;
  const dayStart = (t) => Date.parse(day(t));
  const dates = !isNaN(flow.t0) && ((!isNaN(day0) && day0 > dayStart(flow.t0)) || (!isNaN(day1) && day1 < dayStart(flow.t1) + 864e5));
  const noFake = $('noFake').checked;
  filtersOn = [hiddenTypes.size, notes, leaves, minDeg, anyMin, dates, noFake && !$('noFakeL').hidden, $('walletAll').checked].filter(Boolean).length;
  if (anyMin || dates || noFake) {
    const ok = (a) => !(noFake && isFake(a)) && (isNaN(a.amt) || a.amt >= minOf(a)) && (!dates || isNaN(a.t0) || ((isNaN(day1) || a.t0 < day1) && (isNaN(day0) || a.t1 >= day0)));
    linkShown = ok;
    graph.forEachEdge((e, a) => { if (a.pdup) return; const list = parallel.get(e) || [e]; if (!list.some((x) => ok(graph.getEdgeAttributes(x)))) hiddenEdges.add(e); });
    // Hide entities left with no visible link (never the selected one).
    graph.forEachNode((k) => {
      if (k === selected || graph.degree(k) === 0) return;
      let vis = false;
      graph.forEachEdge(k, (e, a) => { if (!vis && !hiddenEdges.has(a.pdup || e)) vis = true; });
      if (!vis) hiddenNodes.add(k);
    });
  }
  graph.forEachNode((k, a) => {
    const d = graph.degree(k);
    if (hiddenTypes.has(a.d.type) || d < minDeg || (leaves && d <= 1) || (notes && !a.d.notes)) hiddenNodes.add(k);
  });
  // Bundle fan-outs: hide the single-link entities around a hub behind a "+N" count.
  bundles = new Map(); leavesOf = new Map();
  graph.forEachNode((k) => { const nb = graph.neighbors(k); if (nb.length === 1) { const h = nb[0]; if (!leavesOf.has(h)) leavesOf.set(h, []); leavesOf.get(h).push(k); } });
  for (const [h, list] of leavesOf) {
    if (graph.neighbors(h).length < 2) continue;
    const on = forcedHubs.has(h) || ($('bundleAuto').checked && list.length >= BUNDLE_MIN && !expandedHubs.has(h));
    if (!on) continue;
    let n = 0;
    for (const k of list) if (k !== selected && !(pathNodes && pathNodes.has(k)) && !hiddenNodes.has(k)) { hiddenNodes.add(k); n++; }
    if (n) bundles.set(h, n);
  }
  // Wallets: draw the shown addresses of a common-input cluster as one entity.
  clusters = new Map(); wallets = new Map(); walletOf = new Map();
  graph.forEachNode((k, a) => { const c = clusterId(a.d); if (c) (clusters.get(c) || clusters.set(c, []).get(c)).push(k); });
  $('changesL').hidden = !nodeChange.size && !edgeChange.size;
  $('walletAllL').hidden = ![...clusters.values()].some((list) => list.length > 1);
  for (const [c, list] of clusters) {
    const shown = list.filter((k) => !hiddenNodes.has(k));
    if (shown.length < 2 || $('walletAll').checked === flippedClusters.has(c)) continue;
    const head = shown.find((k) => nodeLabel(k) === c) || shown[0];
    wallets.set(head, shown);
    for (const k of shown) walletOf.set(k, head);
  }
  snapWallets();
  // Wallets changed: group their links per outside peer, then filter those groups.
  const sig = [...wallets.keys()].join() + walletOf.size;
  if (sig !== walletSig && again !== true) { walletSig = sig; groupParallel(); applyFilters(true); return; }
  if (selected && hiddenNodes.has(selected)) { selected = null; closeDetails(); }
  if (flowSet) flowSet = graph.hasNode(flowSet.from) && !flowSet.to ? flowFrom(flowSet.from, flowSet.timed) : null; // follow the filters; Every route is pressed again
  setFocus(); stats(); filterChip(); renderFindings();
}
['onlyNotes', 'hideLeaves', 'noFake', 'dFrom', 'dTo', 'bundleAuto', 'changes'].forEach((id) => $(id).addEventListener('change', applyFilters));
$('walletAll').addEventListener('change', () => { flippedClusters.clear(); applyFilters(); });
let amtT = 0;
$('minAmt').addEventListener('input', () => {
  minByUnit.set($('amtUnit').value, parseFloat($('minAmt').value) || 0);
  clearTimeout(amtT); amtT = setTimeout(applyFilters, 250);
});
$('amtUnit').addEventListener('change', () => { $('minAmt').value = minByUnit.get($('amtUnit').value) || ''; });
$('dReset').onclick = () => { if (isNaN(flow.t0)) return; stopPlay(); $('dFrom').value = day(flow.t0); slideTo(100); };

// Timeline: the slider moves the end date across the graph's range; Play walks
// it from the first date to the last, so links appear in the order money moved.
let playing = null;
function slideTo(v) {
  $('dSlide').value = v;
  $('dTo').value = day(flow.t0 + ((flow.t1 - flow.t0) * v) / 100);
  applyFilters();
}
function stopPlay() { clearTimeout(playing); playing = null; $('dPlay').textContent = '▶ Play'; }
$('dSlide').oninput = () => { stopPlay(); slideTo(+$('dSlide').value); };
$('dPlay').onclick = () => {
  if (playing) { stopPlay(); return; }
  let v = +$('dSlide').value < 100 ? +$('dSlide').value : 0;
  $('dPlay').textContent = '❚❚ Pause';
  // Each step waits for the previous one's filtering, so big graphs don't pile up.
  const tick = () => {
    slideTo(v++);
    if (v > 100) stopPlay(); else playing = setTimeout(tick, 150);
  };
  playing = setTimeout(tick, 0);
};
$('widthAmt').addEventListener('change', refresh);
let degT = 0;
$('minDeg').addEventListener('input', () => {
  $('minDegL').textContent = 'Minimum links: ' + $('minDeg').value;
  clearTimeout(degT); degT = setTimeout(applyFilters, 150);
});
['showLabels', 'showEdges', 'edgeLabelMode'].forEach((id) => $(id).addEventListener('change', refresh));
$('allT').onclick = () => { if (!graph) return; hiddenTypes.clear(); renderTypes(); applyFilters(); };
$('noneT').onclick = () => { if (!graph) return; hiddenTypes = new Set(typeInfo.keys()); renderTypes(); applyFilters(); };

// ---------- layouts ----------
function setLayoutButton(name) {
  document.querySelectorAll('#layouts button').forEach((b) => b.setAttribute('aria-pressed', String(b.dataset.l === name)));
  $('layoutMaltego').disabled = !hasSavedLayout;
}
function stopForce() {
  if (fa2) { fa2.kill(); fa2.copyOut(); fa2 = null; scheduleSave(); }
  clearTimeout(stopForce.t);
  const b = document.querySelector('#layouts [data-l=force]'); if (b) b.textContent = 'Force';
}
function startForce(ms) {
  stopForce();
  if (!graph || graph.order < 2) return;
  const L = graphologyLibrary;
  // Lay out only what is drawn: thousands of hidden bundled leaves would push
  // the rest into an even disc of long, overlapping links. A hidden leaf keeps
  // its offset from its hub, so the bundle opens around it.
  const sub = L.operators.subgraph(graph, (k) => !hiddenNodes.has(k));
  const off = new Map();
  for (const [h, list] of leavesOf) for (const k of list) {
    const a = graph.getNodeAttributes(k), b = graph.getNodeAttributes(h);
    if (!sub.hasNode(k) && sub.hasNode(h)) off.set(k, [h, a.x - b.x, a.y - b.y]);
  }
  // On a big graph, copy positions out a few times a second: redrawing it on
  // every iteration would hold the layout back and freeze the window.
  let copying = 0;
  const copyOut = () => { copying = 0; graph.updateEachNodeAttributes((k, a) => {
    const o = off.get(k), p = o ? sub.getNodeAttributes(o[0]) : sub.hasNode(k) && sub.getNodeAttributes(k);
    if (p) { a.x = p.x + (o ? o[1] : 0); a.y = p.y + (o ? o[2] : 0); }
    return a;
  }, { attributes: ['x', 'y'] }); };
  sub.on('eachNodeAttributesUpdated', () => { copying = copying || setTimeout(copyOut, big ? 250 : 16); });
  const settings = L.layoutForceAtlas2.inferSettings(sub);
  settings.barnesHutOptimize = sub.order > 1500;
  settings.slowDown = sub.order > 20000 ? 4 : 2;
  fa2 = new L.FA2Layout(sub, { settings });
  fa2.copyOut = copyOut;
  fa2.start();
  setLayoutButton('force');
  document.querySelector('#layouts [data-l=force]').textContent = 'Stop';
  if (ms) stopForce.t = setTimeout(stopForce, ms);
}

// pinned entities: dragged by hand, left in place by every layout
function pinCount() { let n = 0; graph && graph.forEachNode((k, a) => { if (a.fixed) n++; }); return n; }
function pinsChanged() { const n = pinCount(); $('unpinAll').hidden = !n; $('unpinAll').textContent = n === 1 ? 'Unpin 1 entity' : `Unpin ${fmt(n)} entities`; }
function setPinned(k, on) {
  const was = !!graph.getNodeAttribute(k, 'fixed');
  graph.setNodeAttribute(k, 'fixed', on);
  pushUndo(on ? 'Pin' : 'Unpin', () => graph.hasNode(k) && graph.setNodeAttribute(k, 'fixed', was));
  pinsChanged();
}
$('unpinAll').onclick = () => {
  const was = [];
  graph.forEachNode((k, a) => { if (a.fixed) was.push(k); });
  graph.updateEachNodeAttributes((k, a) => { a.fixed = false; return a; }, { attributes: ['fixed'] });
  pushUndo('Unpin all', () => {
    for (const k of was) if (graph.hasNode(k)) graph.setNodeAttribute(k, 'fixed', true);
  });
  pinsChanged();
  if (selected) renderDetails(selected);
};

// animate to target positions (Map key -> [x,y])
function moveTo(target, name) {
  stopForce();
  for (const k of [...target.keys()]) if (graph.hasNode(k) && graph.getNodeAttribute(k, 'fixed')) target.delete(k);
  const before = new Map(); graph.forEachNode((k, a) => before.set(k, [a.x, a.y]));
  pushUndo('Layout', () => { stopForce(); graph.updateEachNodeAttributes((k, a) => { const p = before.get(k); if (p) { a.x = p[0]; a.y = p[1]; } return a; }, { attributes: ['x', 'y'] }); });
  setLayoutButton(name);
  const fit = () => setTimeout(() => renderer.getCamera().animatedReset({ duration: 300 }), 20);
  if (graph.order > 15000 || matchMedia('(prefers-reduced-motion: reduce)').matches) {
    graph.updateEachNodeAttributes((k, a) => { const p = target.get(k); if (p) { a.x = p[0]; a.y = p[1]; } return a; }, { attributes: ['x', 'y'] });
    fit(); scheduleSave(); return;
  }
  const t0 = performance.now(), dur = 450;
  const step = (now) => {
    const t = Math.min(1, (now - t0) / dur), e = t < 0.5 ? 2 * t * t : 1 - (-2 * t + 2) ** 2 / 2;
    graph.updateEachNodeAttributes((k, a) => {
      const p = target.get(k), q0 = before.get(k);
      if (p && q0) {
        a.x = q0[0] + (p[0] - q0[0]) * e;
        a.y = q0[1] + (p[1] - q0[1]) * e;
      }
      return a;
    }, { attributes: ['x', 'y'] });
    if (t < 1) requestAnimationFrame(step); else { fit(); scheduleSave(); }
  };
  requestAnimationFrame(step);
}

// Most common type first, then by name; within a type, most links first.
const byTypeThenDegree = (a, b) => {
  const ta = graph.getNodeAttribute(a, 'd').type, tb = graph.getNodeAttribute(b, 'd').type;
  if (ta === tb) return graph.degree(b) - graph.degree(a);
  return (typeInfo.get(tb)?.count || 0) - (typeInfo.get(ta)?.count || 0) || (ta < tb ? -1 : 1);
};

function rootsFor() {
  if (selected && graph.hasNode(selected)) return [selected];
  const seeds = graph.filterNodes((k, a) => a.d.type === 'SEED');
  if (seeds.length) return seeds;
  const src = graph.filterNodes((k) => graph.inDegree(k) === 0 && graph.outDegree(k) > 0);
  if (src.length && src.length < graph.order / 3) return src;
  return [graph.nodes().sort((a, b) => graph.degree(b) - graph.degree(a))[0]];
}

// layers by distance from roots (following link direction first), long layers wrapped into columns
function layoutHierarchy() {
  const depth = new Map();
  const bfs = (starts, dirOnly) => {
    const qq = [];
    for (const s of starts) { if (!depth.has(s)) depth.set(s, 0); qq.push(s); }
    for (let i = 0; i < qq.length; i++) {
      const k = qq[i], d = depth.get(k);
      const next = dirOnly ? graph.outNeighbors(k) : graph.neighbors(k);
      for (const nb of next) if (!depth.has(nb)) { depth.set(nb, d + 1); qq.push(nb); }
    }
  };
  bfs(rootsFor(), true);
  bfs([...depth.keys()], false);
  for (const k of graph.nodes()) if (!depth.has(k)) { bfs([k], true); bfs([k], false); }
  const layers = [];
  for (const [k, d] of depth) (layers[d] ||= []).push(k);
  const maxCol = Math.max(30, Math.round(Math.sqrt(graph.order) * 2.5));
  const gapY = 30, gapX = 260, sub = 70;
  const pos = new Map(); let x = 0;
  layers.forEach((layer, li) => {
    if (!layer) return;
    if (li > 0) {
      // Barycentre: the average height of each entity's neighbours in earlier layers.
      const bc = new Map(layer.map((k) => {
        let s = 0, c = 0;
        graph.forEachNeighbor(k, (nb) => {
          const p = pos.get(nb);
          if (p && depth.get(nb) < li) { s += p[1]; c++; }
        });
        return [k, c ? s / c : 0];
      }));
      layer.sort((a, b) => bc.get(b) - bc.get(a));
    } else layer.sort(byTypeThenDegree);
    const cols = Math.ceil(layer.length / maxCol), per = Math.ceil(layer.length / cols);
    layer.forEach((k, i) => { const c = Math.floor(i / per), r = i % per; pos.set(k, [x + c * sub, -(r - (per - 1) / 2) * gapY]); });
    x += (cols - 1) * sub + gapX;
  });
  moveTo(pos, 'hierarchy');
}

function layoutRadial() {
  const roots = rootsFor(), depth = new Map(), parent = new Map(), qq = [];
  roots.forEach((r) => { depth.set(r, 0); qq.push(r); });
  for (let i = 0; i < qq.length; i++) { const k = qq[i]; for (const nb of graph.neighbors(k)) if (!depth.has(nb)) { depth.set(nb, depth.get(k) + 1); parent.set(nb, k); qq.push(nb); } }
  const rest = graph.nodes().filter((k) => !depth.has(k));
  const rings = []; for (const [k, d] of depth) (rings[d] ||= []).push(k);
  const pos = new Map(), angle = new Map();
  const step = 140; let lastR = 0;
  rings.forEach((ring, d) => {
    if (d === 0) { ring.forEach((k, i) => { const a = (i / ring.length) * 6.283; angle.set(k, a); pos.set(k, ring.length === 1 ? [0, 0] : [Math.cos(a) * 40, Math.sin(a) * 40]); }); return; }
    ring.sort((a, b) => angle.get(parent.get(a)) - angle.get(parent.get(b)));
    const r = Math.max(lastR + step, (ring.length * 14) / 6.283); lastR = r;
    ring.forEach((k, i) => { const a = (i / ring.length) * 6.283; angle.set(k, a); pos.set(k, [Math.cos(a) * r, Math.sin(a) * r]); });
  });
  const outer = lastR + step;
  rest.forEach((k, i) => { const a = (i / Math.max(1, rest.length)) * 6.283, r = outer + (i % 5) * 18; pos.set(k, [Math.cos(a) * r, Math.sin(a) * r]); });
  moveTo(pos, 'radial');
}

function layoutCircle() {
  const keys = graph.nodes().sort(byTypeThenDegree), n = keys.length, r = Math.max(200, (n * 12) / 6.283);
  moveTo(new Map(keys.map((k, i) => [k, [Math.cos((i / n) * 6.283) * r, Math.sin((i / n) * 6.283) * r]])), 'circle');
}

function layoutByType() {
  const groups = new Map();
  graph.forEachNode((k, a) => { if (!groups.has(a.d.type)) groups.set(a.d.type, []); groups.get(a.d.type).push(k); });
  const list = [...groups.values()].sort((a, b) => b.length - a.length);
  const pos = new Map(), sp = 11;
  const cols = Math.ceil(Math.sqrt(list.length)); let x = 0, y = 0, rowH = 0;
  list.forEach((g, gi) => {
    if (gi && gi % cols === 0) { x = 0; y -= rowH * 2 + 120; rowH = 0; }
    const r = Math.sqrt(g.length) * sp + 30, cx = x + r, cy = y - r;
    g.sort((a, b) => graph.degree(b) - graph.degree(a));
    g.forEach((k, i) => { const a = i * 2.39996, d = Math.sqrt(i) * sp; pos.set(k, [cx + Math.cos(a) * d, cy + Math.sin(a) * d]); });
    x += r * 2 + 120; rowH = Math.max(rowH, r);
  });
  moveTo(pos, 'type');
}

function layoutGrid() {
  const keys = graph.nodes().sort(byTypeThenDegree), c = Math.ceil(Math.sqrt(keys.length * 1.6)), g = 40;
  moveTo(new Map(keys.map((k, i) => [k, [(i % c) * g, -Math.floor(i / c) * g]])), 'grid');
}

function layoutSpread() {
  if (graph.order > 20000) { toast('Spread works on graphs up to 20,000 entities'); return; }
  busy('Spreading overlapping entities');
  setTimeout(() => {
    const L = graphologyLibrary;
    const p = L.layoutNoverlap(graph, { maxIterations: 80, settings: { margin: 3, ratio: 1.3 } });
    busy('');
    moveTo(new Map(Object.entries(p).map(([k, v]) => [k, [v.x, v.y]])), 'spread');
  }, 20);
}

function layoutMaltego() {
  if (!hasSavedLayout) return;
  const pos = new Map(); graph.forEachNode((k, a) => { if (a.mx !== undefined) pos.set(k, [a.mx, a.my]); });
  moveTo(pos, 'maltego');
}

const LAYOUTS = {
  force: () => (fa2 ? stopForce() : startForce(0)), maltego: layoutMaltego, hierarchy: layoutHierarchy,
  radial: layoutRadial, circle: layoutCircle, type: layoutByType, grid: layoutGrid, spread: layoutSpread,
};
document.querySelectorAll('#layouts button').forEach((b) => (b.onclick = () => { if (graph && graph.order) LAYOUTS[b.dataset.l](); }));

// ---------- camera ----------
$('fit').onclick = () => renderer && renderer.getCamera().animatedReset({ duration: 300 });
$('zin').onclick = () => renderer && renderer.getCamera().animatedZoom({ duration: 200 });
$('zout').onclick = () => renderer && renderer.getCamera().animatedUnzoom({ duration: 200 });
function goTo(k) {
  const p = renderer.getNodeDisplayData(k); if (!p) return;
  const cam = renderer.getCamera();
  cam.animate({ x: p.x, y: p.y, ratio: Math.min(cam.ratio, graph.order > 5000 ? 0.12 : 0.3) }, { duration: 450 });
}

// ---------- undo ----------
function pushUndo(name, fn) { undoStack.push({ name, fn }); if (undoStack.length > 100) undoStack.shift(); $('undo').disabled = false; $('undo').title = 'Undo ' + name.toLowerCase() + ' (Ctrl+Z)'; }
function undo() {
  if (undoStack.length && blocked('undo')) return;
  const u = undoStack.pop(); if (!u) return;
  u.fn(); restyle(); toast('Undid ' + u.name.toLowerCase());
  if (u.name !== 'Move entity' && u.name !== 'Layout') step('undo', { what: u.name });
  $('undo').disabled = !undoStack.length; scheduleSave();
}
$('undo').onclick = undo;

// ---------- editing ----------
function addEntity({ type, value, notes }) {
  if (blocked('add entities')) return null;
  ensureGraph(); stopForce();
  value = value.trim(); if (!value) return null;
  const ex = graph.findNode((k, a) => a.d.label.toLowerCase() === value.toLowerCase());
  if (ex) { toast('That entity is already in the graph'); select(ex, true); return ex; }
  const c = graph.order ? viewCenter() : { x: 0, y: 0 };
  const k = uid(), jitter = () => (Math.random() - 0.5) * graphRadius() * 0.05;
  graph.addNode(k, { x: c.x + jitter(), y: c.y + jitter(), size: 4, d: { label: value, type: type || 'Address', props: [], notes: notes || '', bookmark: -1 } });
  if (!meta.label) meta.label = 'New graph';
  pushUndo('Add entity', () => graph.hasNode(k) && graph.dropNode(k));
  step('add entity', { value, type: type || 'Address', notes: notes || '' });
  $('empty').hidden = true;
  restyle(); select(k, false); scheduleSave();
  return k;
}
function addLink(s, t, label, props = []) {
  if (blocked('add links')) return null;
  stopForce();
  const e = graph.addEdge(s, t, { label: label || '', size: 1, p: props });
  pushUndo('Add link', () => graph.hasEdge(e) && graph.dropEdge(e));
  step('add link', { from: nodeLabel(s), to: nodeLabel(t), label: label || '' });
  restyle(); scheduleSave();
  return e;
}
function deleteNode(k) {
  if (blocked('delete')) return;
  stopForce();
  const a = { ...graph.getNodeAttributes(k) }, edges = [];
  graph.forEachEdge(k, (e, ea, s, t) => edges.push([e, s, t, { ...ea }]));
  step('delete entity', { value: a.d.label, type: a.d.type, links: edges.length });
  graph.dropNode(k);
  pushUndo('Delete entity', () => {
    if (graph.hasNode(k)) return;
    graph.addNode(k, a);
    for (const [e, s, t, ea] of edges) {
      if (graph.hasNode(s) && graph.hasNode(t) && !graph.hasEdge(e)) graph.addEdgeWithKey(e, s, t, ea);
    }
  });
  selected = null; closeDetails(); restyle(); scheduleSave();
}
function deleteEdge(e) {
  if (blocked('delete')) return;
  const [s, t] = graph.extremities(e), a = { ...graph.getEdgeAttributes(e) };
  step('delete link', { from: nodeLabel(s), to: nodeLabel(t), label: a.label || '' });
  graph.dropEdge(e);
  pushUndo('Delete link', () => { if (!graph.hasEdge(e) && graph.hasNode(s) && graph.hasNode(t)) graph.addEdgeWithKey(e, s, t, a); });
  selectedEdge = null; closeDetails(); restyle(); scheduleSave();
}
// by names what edited it, when the examiner did not type it.
function editNode(k, nd, by) {
  if (blocked('edit')) return;
  const old = JSON.parse(JSON.stringify(graph.getNodeAttribute(k, 'd')));
  graph.setNodeAttribute(k, 'd', nd);
  const before = {}, after = {};
  for (const f of ['label', 'type', 'notes']) if ((old[f] || '') !== (nd[f] || '')) { before[f] = old[f] || ''; after[f] = nd[f] || ''; }
  if (JSON.stringify(old.props) !== JSON.stringify(nd.props)) { before.props = old.props; after.props = nd.props; }
  if (Object.keys(after).length) step('edit entity', { entity: old.label, before, after, by });
  pushUndo('Edit entity', () => graph.hasNode(k) && graph.setNodeAttribute(k, 'd', old));
  restyle(); scheduleSave();
}
function editEdge(e, label, note, props) {
  if (blocked('edit')) return;
  const old = { label: graph.getEdgeAttribute(e, 'label'), note: graph.getEdgeAttribute(e, 'note'), p: graph.getEdgeAttribute(e, 'p') };
  graph.mergeEdgeAttributes(e, { label, note: note || undefined, p: props });
  {
    const [s, t] = graph.extremities(e);
    step('edit link', {
      from: nodeLabel(s), to: nodeLabel(t),
      before: { label: old.label || '', note: old.note || '', props: old.p || [] },
      after: { label: label || '', note: note || '', props: props || [] },
    });
  }
  pushUndo('Edit link', () => graph.hasEdge(e) && graph.mergeEdgeAttributes(e, old));
  restyle(); scheduleSave();
}

function startLinkMode(from) {
  linkFrom = from; $('modeBar').classList.add('on');
  $('modeText').textContent = from === '__pick' ? 'Click the entity the link starts from' : 'Now click the entity to link to (Esc cancels)';
  refresh();
}
function endLinkMode() { linkFrom = null; $('modeBar').classList.remove('on'); refresh(); }
$('modeCancel').onclick = () => (pathFrom ? endPathMode() : endLinkMode());

// ---------- follow the money: shortest path between two entities ----------
function startPathMode(from) {
  endLinkMode(); pathFrom = from; $('modeBar').classList.add('on');
  $('modeText').textContent = 'Click or search the entity to trace the money to (Esc cancels)';
}
function endPathMode() { pathFrom = null; $('modeBar').classList.remove('on'); }
// Shortest route from a to b over the links shown, as { nodes, edges: [[link, forward]] }.
// On a link with several transactions, money that reached its sender at t
// moves on the first one dated at or after t, else on an undated one, which
// could be any time. arrive is the same backwards: the last one by t.
// When money moved on link x, given it reached (leave) or left (arrive) the entity at t.
// Date-only links (bank statements) hold Brasília days at midnight UTC, so they
// are compared by day: a same-day bank line fits either side of a crypto transfer.
const byDay = (x, t) => (x.dayOnly && isFinite(t) ? Date.parse(brazilDay(t)) : t);
const leave = (x, t) => {
  const from = byDay(x, t), d = x.times && x.times.find((d) => d >= from);
  return d !== undefined ? Math.max(d, t) : !x.times || x.undated ? t : undefined;
};
const arrive = (x, t) => {
  const to = byDay(x, t), d = x.times && x.times.findLast((d) => d <= to);
  return d !== undefined ? Math.min(x.dayOnly ? d + 864e5 - 1 : d, t) : !x.times || x.undated ? t : undefined;
};
function bfs(a, b, dir) {
  const r = reach(a, dir);
  return r.prev.has(b) ? pathTo(r, b) : null;
}
// Everything reachable from a, each with the link it was reached by.
function reach(a, dir, skip) {
  // Forward search never takes a link dated before the money reached u.
  // An entity is visited again when money reaches it earlier, since that
  // can open links the first, later arrival could not take. Among parallel
  // links the one giving the earliest arrival wins, so the path shows it.
  const prev = new Map([[a, null]]), at = new Map([[a, -Infinity]]), q = [a];
  for (let i = 0; i < q.length; i++) {
    const u = q[i];
    const go = (v, e, t = -Infinity) => {
      if (hiddenNodes.has(v) || skip?.has(v) || at.get(v) <= t) return;
      prev.set(v, [u, e]); at.set(v, t); q.push(v);
    };
    const each = dir === 'out' ? graph.forEachOutEdge : graph.forEachEdge;
    each.call(graph, u, (e, x, s, t) => {
      if (!linkShown(x)) return;
      const v = s === u ? t : s;
      if (dir !== 'out') go(v, e);
      else { const t = leave(x, at.get(u)); if (t !== undefined) go(v, e, t); }
    });
  }
  return { prev, at };
}
function pathTo({ prev, at }, b) {
  const nodes = [b], edges = [];
  for (let x = b; prev.get(x); x = prev.get(x)[0]) {
    const [u, e] = prev.get(x);
    nodes.push(u); edges.push([e, graph.source(e) === u, at.get(x)]);
  }
  return { nodes: nodes.reverse(), edges: edges.reverse() };
}
// Wrapped coins are the same asset as the coin: wrapping is one to one.
const asset = (unit) => ({ WETH: 'ETH', WTRX: 'TRX' })[unit] || unit;
// The most that can have gone the whole way along a path: its smallest link,
// when every link has an amount in one asset. A mixed route is not a flow,
// and a fake token can carry a real coin's symbol.
function bottleneck(edges, how) {
  if (how === 'mixed') return null;
  const as = edges.map(([e]) => (e ? graph.getEdgeAttributes(e) : {}));
  if (!as.length || as.some((a) => isFake(a) || !(a.amt > 0) || !a.unit || asset(a.unit) !== asset(as[0].unit))) return null;
  const i = as.reduce((m, a, j) => (a.amt < as[m].amt ? j : m), 0);
  return { amount: as[i].amt, unit: asset(as[i].unit), hop: i + 1 };
}
// Inferred swaps along a path: an address that received one asset and sent
// another in the same transaction. A lead, not proof of what was exchanged.
// On a mixed route a link may run against its arrow, so nothing is inferred.
function swaps(edges, how) {
  const out = [];
  if (how === 'mixed') return out;
  for (let i = 1; i < edges.length; i++) {
    const [a, b] = [edges[i - 1][0], edges[i][0]].map((e) => (e ? graph.getEdgeAttributes(e) : {}));
    if (!a.tx || !b.tx || !a.unit || !b.unit || asset(a.unit) === asset(b.unit)) continue;
    const tx = Object.keys(a.tx.rows).find((h) => h[0] !== '\u0000' && h in b.tx.rows);
    if (tx) out.push({ hop: i, in: a.unit, out: b.unit, tx });
  }
  return out;
}
// A path's shape: each hop a vector whose length is the most that can still
// be on the trail (the running minimum of hop amounts over the first) and
// whose angle grows with the log of the hours since the first hop. Only for
// dated one-way paths in one real asset. CoinJoin hops count in the minimum,
// as in the bottleneck, but not in the median retention.
function shape(edges, how) {
  if (!bottleneck(edges, how)) return null;
  const hs = edges.map(([e, , moved]) => {
    const a = graph.getEdgeAttributes(e);
    return { amt: a.amt, t: a.times ? moved : a.t0, mixed: (a.p || []).some((p) => p[2] === 'coinjoin' || p[2] === 'postmix') };
  });
  if (hs.some((h) => !isFinite(h.t)) || hs[0].mixed) return null;
  let low = hs[0].amt, prev = low, dwell = 0, dwellHop = 1;
  const kept = [];
  hs.forEach((h, i) => {
    h.hours = (h.t - hs[0].t) / 36e5;
    h.deg = 72 * Math.log10(1 + Math.max(0, h.hours));
    if (i && h.t - hs[i - 1].t > dwell) { dwell = h.t - hs[i - 1].t; dwellHop = i + 1; }
    if (!h.mixed) { if (i) kept.push(Math.min(1, h.amt / prev)); prev = h.amt; }
    low = Math.min(low, h.amt);
    h.len = low / hs[0].amt;
  });
  kept.sort((a, b) => a - b);
  const median = kept.length ? (kept[(kept.length - 1) >> 1] + kept[kept.length >> 1]) / 2 : null;
  return { hs, metrics: { hops: hs.length, span_h: hs[hs.length - 1].hours, dwell_h: dwell / 36e5, dwell_hop: dwellHop, retained: hs[hs.length - 1].len, median_retention: median } };
}
const hrs = (h) => (h < 48 ? `${h.toFixed(1)} h` : `${(h / 24).toFixed(1)} days`);
function shapeSVG(s) {
  let x = 0, y = 0;
  const pts = [[0, 0]], segs = s.hs.map((h, i) => {
    const r = Math.min(h.deg, 360) * Math.PI / 180, x0 = x, y0 = y;
    x += h.len * Math.cos(r); y -= h.len * Math.sin(r); pts.push([x, y]);
    return `<line x1="${x0}" y1="${y0}" x2="${x}" y2="${y}" stroke="currentColor" stroke-width="0.02"${h.mixed ? ' stroke-dasharray="0.05 0.04"' : ''}><title>#${i + 1} · at most ${(h.len * 100).toFixed(1)}% · ${h.deg.toFixed(0)}° · ${hrs(h.hours)}</title></line>`
      + `<text x="${(x0 + x) / 2 + 0.09 * Math.sin(r)}" y="${(y0 + y) / 2 + 0.09 * Math.cos(r) + 0.04}" font-size="0.11" fill="currentColor">#${i + 1}</text>`; // beside the hop's middle
  });
  const xs = pts.map((p) => p[0]), ys = pts.map((p) => p[1]), m = 0.15;
  const box = [Math.min(...xs) - m, Math.min(...ys) - m, Math.max(...xs) - Math.min(...xs) + 2 * m, Math.max(...ys) - Math.min(...ys) + 2 * m];
  const dot = ([cx, cy], fill) => `<circle cx="${cx}" cy="${cy}" r="0.04" fill="${fill}" stroke="currentColor" stroke-width="0.02"/>`;
  return `<h2>Trail shape · ● start · ○ end</h2><svg viewBox="${box.join(' ')}" width="100%" style="max-height:160px" role="img" aria-label="Trail shape">${segs.join('')}${dot(pts[0], 'currentColor')}${dot(pts[pts.length - 1], 'none')}</svg>`
    + `<ol class="small">${s.hs.map((h) => `<li>at most ${(h.len * 100).toFixed(1)}% · ${h.deg.toFixed(0)}° · ${hrs(h.hours)} after the first hop${h.mixed ? ' · CoinJoin, left out of the median retention' : ''}</li>`).join('')}</ol>`
    + `<table class="small"><tr><td>Hops</td><td>${s.metrics.hops}</td></tr><tr><td>Total span</td><td>${hrs(s.metrics.span_h)}</td></tr>`
    + `<tr><td>Longest dwell</td><td>${hrs(s.metrics.dwell_h)}, before link #${s.metrics.dwell_hop}</td></tr>`
    + `<tr><td>Retained at end</td><td>at most ${(s.metrics.retained * 100).toFixed(1)}%</td></tr><tr><td>Median per-hop retention</td><td>${s.metrics.median_retention === null ? '—' : (s.metrics.median_retention * 100).toFixed(1) + '%'}</td></tr></table>`;
}
function tracePath(a, b) {
  let found = bfs(a, b, 'out'), how = 'forward';
  if (!found) { found = bfs(b, a, 'out'); how = 'backward'; }
  if (!found) { found = bfs(a, b, 'any'); how = 'mixed'; }
  if (!found) { toast('These two entities are not connected by the links shown'); return; }
  const { nodes, edges } = found;
  ptaxBRL.clear();
  pathNodes = new Set(nodes); pathEdges = new Set(edges.map((x) => x[0]).filter(Boolean)); pathEnds = [nodes[0], nodes[nodes.length - 1]];
  selected = null; selectedEdge = null; hovered = null; focusSet = null; labelSet = null;
  refresh(); renderPath(nodes, edges, how); fitNodes(nodes);
  step('trace path', { from: nodeLabel(a), to: nodeLabel(b), direction: how, hops: nodes.length - 1, path: nodes.map(nodeLabel), links_hidden_by_filters: linksHidden() });
}
// Focus mode: everything the money of k could have come from or gone to,
// following links with the arrow; in time order, by Trace to's rules.
function flowFrom(k, timed) {
  const start = wallets.get(k) || [k]; // a collapsed cluster starts from all its members
  const nodes = new Set([k, ...start]), edges = new Set(), times = [];
  for (const out of [true, false]) {
    const at = new Map(start.map((m) => [m, out ? -Infinity : Infinity])), q = [...start];
    times.push(at); // earliest arrival downstream, latest departure upstream
    for (let i = 0; i < q.length; i++) {
      const u = q[i];
      (out ? graph.forEachOutEdge : graph.forEachInEdge).call(graph, u, (e, x, s, t) => {
        const v = out ? t : s;
        if (!linkShown(x) || hiddenNodes.has(v)) return;
        const tm = !timed ? at.get(u) : out ? leave(x, at.get(u)) : arrive(x, at.get(u));
        if (tm === undefined) return;
        nodes.add(v).add(walletOf.get(v) || v); edges.add(e).add(x.pdup || e);
        if (out ? at.get(v) <= tm : at.get(v) >= tm) return; // reached as early (or late) before
        at.set(v, tm); q.push(v);
      });
    }
  }
  return { from: k, timed, nodes, edges, times };
}
// Only what connects a to b: every link that money which left a can take and
// still go on to b, both in time order by Trace to's rules. An entity reached
// from a only after its last link towards b is left out.
function connects(a, b) {
  const [fromA] = flowFrom(a, true).times, [, toB] = flowFrom(b, true).times;
  const nodes = new Set(), edges = new Set(), links = new Set();
  for (const [u, t] of fromA) {
    graph.forEachOutEdge(u, (e, x, s, v) => {
      const m = toB.has(v) && linkShown(x) && !hiddenNodes.has(v) ? leave(x, t) : undefined;
      if (m === undefined || m > toB.get(v)) return;
      nodes.add(u).add(v).add(walletOf.get(u) || u).add(walletOf.get(v) || v); edges.add(e).add(x.pdup || e); links.add(e);
    });
  }
  return { from: a, to: b, timed: true, nodes, edges, links };
}
// The most that can have gone from a to b over every route at once: max flow
// on a time-expanded network. Each address has a copy per time money moved
// there, money waits at an address for free, and each transaction carries
// its own amount. Undated transactions may happen at any time and bank lines
// any time that Brasília day, which only raises the bound. One real asset
// only, as for the per-path bound.
function maxFlow(a, b, links) {
  const as = [...links].map((e) => graph.getEdgeAttributes(e));
  if (!as.length || as.some((x) => isFake(x) || !(x.amt > 0) || !x.unit || asset(x.unit) !== asset(as[0].unit))) return null;
  const arcs = [], times = new Map();
  let undated = 0;
  const at = (k, t) => { (times.get(k) || times.set(k, new Set([-Infinity, Infinity])).get(k)).add(t); return k + '@' + t; };
  for (const e of links) {
    const x = graph.getEdgeAttributes(e);
    for (const [, v, d] of x.tx ? Object.values(x.tx.rows) : [[, x.amt, x.t0]]) {
      if (!(+v > 0)) return null; // a transaction with no amount would count as zero
      const m = typeof d === 'number' ? d : parseTime(d), day = 864e5;
      if (isNaN(m)) undated++;
      const [out, into] = isNaN(m) ? [Infinity, -Infinity] : x.dayOnly ? [m + day + 3 * 36e5 - 1, m] : [m, m];
      arcs.push([at(graph.source(e), out), at(graph.target(e), into), +v]);
    }
  }
  for (const [k, ts] of times) {
    const l = [...ts].sort((p, q) => p - q);
    for (let i = 1; i < l.length; i++) arcs.push([k + '@' + l[i - 1], k + '@' + l[i], Infinity]);
  }
  for (const m of wallets.get(a) || [a]) arcs.push(['source', m + '@-Infinity', Infinity]);
  for (const m of wallets.get(b) || [b]) arcs.push([m + '@Infinity', 'sink', Infinity]);
  const amount = maxFlowValue(arcs, 'source', 'sink');
  return isFinite(amount) ? { amount, unit: asset(as[0].unit), undated } : null; // not finite: the two ends share a wallet
}
// Edmonds–Karp: shortest augmenting paths until none is left.
function maxFlowValue(arcs, S, T) {
  const to = [], cap = [], adj = new Map();
  for (const [u, v, w] of arcs) {
    for (const [p, q, c] of [[u, v, w], [v, u, 0]]) { (adj.get(p) || adj.set(p, []).get(p)).push(to.length); to.push(q); cap.push(c); }
  }
  for (let flow = 0; ;) {
    const via = new Map([[S, -1]]), q = [S];
    for (let i = 0; i < q.length && !via.has(T); i++) {
      for (const j of adj.get(q[i]) || []) if (cap[j] > 1e-12 && !via.has(to[j])) { via.set(to[j], j); q.push(to[j]); }
    }
    if (!via.has(T)) return flow;
    let f = Infinity;
    for (let v = T; v !== S; v = to[via.get(v) ^ 1]) f = Math.min(f, cap[via.get(v)]);
    if (f === Infinity) return f;
    for (let v = T; v !== S; v = to[via.get(v) ^ 1]) { cap[via.get(v)] -= f; cap[via.get(v) ^ 1] += f; }
    flow += f;
  }
}
// Chokepoints of that subgraph: entities without which b is no longer reached
// from a in time order (Trace to searched again, skipping one). A collapsed
// wallet counts as one. null when there are too many to test.
function chokepoints(a, b, c) {
  const ids = new Set([...c.nodes].map((k) => walletOf.get(k) || k));
  ids.delete(walletOf.get(a) || a); ids.delete(walletOf.get(b) || b);
  if (ids.size > 500) return null;
  // Every time-ordered route from a to b is in the subgraph, so the search stays in it.
  const without = (x) => ({ has: (k) => k === x || walletOf.get(k) === x || !c.nodes.has(k) });
  return [...ids].filter((x) => !reach(a, 'out', without(x)).prev.has(b));
}
const linksHidden = () => graph.filterEdges((e, x, s, t) => !linkShown(x) || hiddenNodes.has(s) || hiddenNodes.has(t)).length;
// The routes view on the Trace to panel: grey out what doesn't connect the
// two ends, and list the chokepoints. Esc or Clear path ends it.
function showRoutes(a, b) {
  flowSet = connects(a, b); refresh();
  const ch = chokepoints(a, b, flowSet), mf = maxFlow(a, b, flowSet.links), hid = [linksHidden(), hiddenNodes.size], name = (k) => `<span title="${esc(nodeLabel(k))}">${esc(shorten(nodeLabel(k)))}</span>`;
  step('routes between', { from: nodeLabel(a), to: nodeLabel(b), entities: flowSet.nodes.size, links: flowSet.edges.size,
    chokepoints: ch ? ch.map(nodeLabel) : 'subgraph too big', links_hidden_by_filters: hid[0], entities_hidden_by_filters: hid[1],
    ...(mf && { max_flow: { amount: mf.amount, unit: mf.unit, undated_transactions: mf.undated } }), btc_capped: meta.btcCapped, no_failed: meta.noFailed });
  $('pRoutes').innerHTML = `<p class="small"><b>Showing only what connects ${name(a)} to ${name(b)}</b> in time order: ${fmt(flowSet.nodes.size)} entities, ${fmt(flowSet.edges.size)} links. Esc clears it.</p>`
    + (mf ? `<p class="small"><b>At most ${R.roundUp(mf.amount)} ${esc(mf.unit)}</b> can have gone from one end to the other over the transactions in the crawled graph, by all these routes together. That is an upper bound, not what moved.`
      + (mf.undated ? ` ${fmt(mf.undated)} undated transaction(s) were allowed at any time.` : '') + '</p>' + oldAmountsNote() : '')
    + (!ch ? '<p class="small">Too many entities to test for chokepoints (over 500).</p>'
      : ch.length ? `<p class="small">Every time-ordered route found in the crawled graph from ${name(a)} to ${name(b)} passes through:</p>`
        + ch.map((k) => `<div class="row nw small" style="justify-content:space-between;align-items:center">${name(k)}${GV.native ? `<span><button class="btn sm" data-watch="${esc(k)}">Watch</button></span>` : ''}</div>`).join('')
      : '<p class="small">No single entity lies on every route.</p>')
    + '<p class="small">An address the crawl did not expand could open another route.</p>'
    + (hid[0] || hid[1] ? `<p class="small"><b>${fmt(hid[0])} links and ${fmt(hid[1])} entities hidden by filters were left out</b>: the real bound can be higher, and routes may exist that avoid the entities listed.</p>` : '');
  $('pRoutes').querySelectorAll('[data-watch]').forEach((w) => { w.onclick = () => toggleWatch(w.dataset.watch); });
}
function setFlow(k) {
  flowSet = k ? flowFrom(k, flowTimed) : null;
  if (flowSet) step('focus', { entity: nodeLabel(k), in_time_order: flowTimed, entities: flowSet.nodes.size });
  refresh();
}
function clearPath() { pathNodes = pathEdges = null; pathEnds = []; if (flowSet?.to) flowSet = null; closeDetails(); setFocus(); }
function fitNodes(list) {
  let x0 = Infinity, x1 = -Infinity, y0 = Infinity, y1 = -Infinity;
  for (const k of list) { const d = renderer.getNodeDisplayData(k); if (!d) continue; x0 = Math.min(x0, d.x); x1 = Math.max(x1, d.x); y0 = Math.min(y0, d.y); y1 = Math.max(y1, d.y); }
  if (x0 === Infinity) return;
  const { width, height } = renderer.getDimensions(), aspect = Math.max(width, height) / Math.min(width, height);
  const ratio = Math.min(1.2, Math.max(0.02, Math.max(x1 - x0, (y1 - y0)) * 1.35 * (width > height ? 1 : aspect)));
  renderer.getCamera().animate({ x: (x0 + x1) / 2, y: (y0 + y1) / 2, ratio }, { duration: 450 });
}
function renderPath(nodes, edges, how) {
  const D = $('details'), hops = nodes.length - 1;
  if (flowSet?.to) { flowSet = null; refresh(); } // its panel is redrawn
  pathLabels.clear();
  const notes = {
    forward: 'Money flows along every link.',
    backward: 'No forward route, so this is the route the money took the other way, from the second entity back to the first.',
    mixed: 'No route follows the money in one direction, so some links are walked against their arrow.',
  };
  const undated = edges.filter(([e]) => isNaN(graph.getEdgeAttribute(e, 't0'))).length;
  let note = notes[how];
  if (how === 'mixed' && edges.every(([, fwd]) => fwd)) {
    note = 'No route follows the money in time order, so this one ignores the link dates.';
  } else if (how !== 'mixed') {
    if (!undated) note += ' No link is dated before the one that brought the money in.';
    else if (undated === edges.length) note += ' No link on this route has a date, so their order in time was not checked.';
    else note += ` ${undated} of the ${edges.length} links have no date; only the dated ones were checked against when the money arrived.`;
  }
  const neck = bottleneck(edges, how), swapped = swaps(edges, how), shaped = shape(edges, how);
  const steps = nodes.map((k, i) => {
    const a = graph.getNodeAttributes(k), n = a.d;
    let hop = '';
    if (i < edges.length) {
      const [e, fwd, moved] = edges[i], ea = e ? graph.getEdgeAttributes(e) : {};
      const lab = ea.dlabel && ea.dlabel !== 'link' ? ea.dlabel : '';
      // The date the money moved on this hop: its own transaction's, else the link's first.
      const t = ea.times ? moved : ea.t0;
      const undatedTx = ea.times && !ea.dayOnly && isFinite(moved) && !ea.times.includes(moved);
      const when = undatedTx ? 'an undated transaction' : !isFinite(t) ? '' : ea.dayOnly ? brazilDay(t) : day(t);
      const date = when && !String(lab).includes(when) ? (undatedTx ? 'undated' : when + (ea.dayOnly ? ' (Brasília)' : ' UTC')) : '';
      pathLabels.set(e, [`#${i + 1}`, lab, date].filter(Boolean).join(' · ')); // the amount first: a long label is cut at its end
      const b = ptaxBRL.get(e);
      const brl = b ? ` · ≈ ${b.brl}${b.missing ? ` (${b.missing} undated not valued)` : ''}` : '';
      hop = `<div class="hop">${fwd ? '↓' : '↑ against the arrow'}${lab ? ' · ' + esc(lab) : ''}${when && !String(lab).includes(when) ? ' · ' + when : ''}${esc(brl)}</div>`;
    }
    const tag = n.notes ? `<span class="e tag">${esc(n.notes)}</span>` : '';
    return `<li><button class="nb" data-k="${esc(k)}"><span class="dot" style="background:${a.color}"></span>`
      + `<span class="l">${esc(a.label)}</span>${tag}</button>${hop}</li>`;
  }).join('');
  D.innerHTML = `
    <div class="dhead"><span class="pill">Path · ${fmt(hops)} ${hops === 1 ? 'hop' : 'hops'}</span><button class="x" id="closeD" aria-label="Close path">×</button></div>
    <p class="small">${note}</p>
    ${neck ? `<p class="small"><b>At most ${R.roundUp(neck.amount)} ${esc(neck.unit)}</b> can have gone the whole way: link #${neck.hop} carries no more. That is an upper bound, not what moved.</p>` : ''}${oldAmountsNote()}
    ${swapped.map((s) => `<p class="small"><b>Possible swap</b> after link #${s.hop}: ${esc(s.in)} came in and ${esc(s.out)} went out in the same transaction ${esc(s.tx)}. Inferred from that rule alone; the rate and the amounts exchanged are not known.</p>`).join('')}
    <ol class="path">${steps}</ol>
    <div id="pShapeBox" hidden>${shaped ? shapeSVG(shaped) : ''}</div>
    <div class="acts"><button class="btn sm" id="pCopy">Copy as text</button><button class="btn sm" id="pClear">Clear path</button>${shaped ? '<button class="btn sm" id="pShape" title="The trail as vectors: length is the most still on it, angle the time since the first hop">Shape</button>' : ''}${GV.native && edges.some(([e]) => e && isUSD(graph.getEdgeAttributes(e)))
      ? '<button class="btn sm" id="pBRL" title="USDT and USDC hops in reais at the BCB PTAX rate of each transaction\'s day">Value in BRL (PTAX)</button>' : ''}${how !== 'mixed'
      ? '<button class="btn sm" id="pAll" title="Every time-ordered route between the two ends, and the entities all of them pass through">Every route</button>' : ''}</div>
    <div id="pRoutes"></div>
    <form class="quick" id="pSaveF"><input id="pName" placeholder="Name this trace, e.g. Victim to exchange" aria-label="Trace name"><button class="btn sm pri">Save trace</button></form>
    <p class="small" id="pSaved">Saved traces go into the case log and the chain-of-custody report.</p>`;
  D.classList.add('on'); D.scrollTop = 0;
  $('closeD').onclick = clearPath; $('pClear').onclick = clearPath;
  if ($('pAll')) $('pAll').onclick = () => showRoutes(nodes[0], nodes[nodes.length - 1]); // where the money starts, either way
  if ($('pShape')) $('pShape').onclick = () => { $('pShapeBox').hidden = !$('pShapeBox').hidden; };
  if ($('pBRL')) $('pBRL').onclick = async () => { $('pBRL').disabled = true; await valueInBRL(edges); if (edges.every(([e]) => !e || graph.hasEdge(e))) renderPath(nodes, edges, how); };
  $('pSaveF').onsubmit = (ev) => { ev.preventDefault(); saveTrace($('pName').value.trim(), nodes, edges, how); };
  $('pCopy').onclick = async (ev) => {
    const lines = nodes.map((k, i) => {
      const d = graph.getNodeAttribute(k, 'd');
      let t = (i + 1) + '. ' + d.label + (d.notes ? ' (' + d.notes + ')' : '');
      if (i < edges.length && edges[i][0]) {
        const ea = graph.getEdgeAttributes(edges[i][0]);
        const l = ea.dlabel;
        if (l && l !== 'link') t += '\n   ' + (edges[i][1] ? '-> ' : '<- ') + l;
      }
      return t;
    });
    try { await navigator.clipboard.writeText(lines.join('\n')); ev.target.textContent = 'Copied'; } catch { ev.target.textContent = 'Copy blocked'; }
  };
  D.querySelectorAll('.nb').forEach((b) => {
    b.onclick = () => goTo(b.dataset.k);
    b.onmouseenter = () => { hovered = b.dataset.k; refresh(); };
    b.onmouseleave = () => { hovered = null; refresh(); };
  });
}

function askLink(s, t) {
  const d = $('dLink');
  $('linkFromTo').textContent = shorten(graph.getNodeAttribute(s, 'd').label) + '  →  ' + shorten(graph.getNodeAttribute(t, 'd').label);
  $('linkLabel').value = ''; $('linkNote').value = '';
  d.showModal(); $('linkNote').focus();
  $('linkSave').onclick = (ev) => {
    ev.preventDefault();
    const e = addLink(s, t, $('linkLabel').value.trim());
    const n = $('linkNote').value.trim();
    if (n) { graph.setEdgeAttribute(e, 'note', n); restyle(); }
    d.close();
    selectEdge(e);
  };
}
$('linkCancel').onclick = (ev) => { ev.preventDefault(); $('dLink').close(); };

$('addEnt').onclick = () => {
  if (blocked('add entities')) return;
  $('entValue').value = ''; $('entNote').value = '';
  typeOptions();
  if (!$('entType').value) $('entType').value = 'Address';
  $('entLinkRow').style.display = selected ? '' : 'none';
  $('entLink').checked = !!selected;
  $('dEntity').showModal(); $('entValue').focus();
};
$('entSave').onclick = (ev) => {
  ev.preventDefault();
  if (!$('entValue').value.trim()) { $('entValue').focus(); return; }
  const linkTo = selected;
  const k = addEntity({ type: $('entType').value.trim() || 'Address', value: $('entValue').value, notes: $('entNote').value.trim() });
  $('dEntity').close();
  if (k && $('entLink').checked && linkTo && linkTo !== k && graph.hasNode(linkTo)) { addLink(linkTo, k, ''); select(k, false); }
};
$('entCancel').onclick = (ev) => { ev.preventDefault(); $('dEntity').close(); };
$('addLink').onclick = () => {
  if (blocked('add links')) return;
  if (!graph || graph.order < 2) { toast('Add at least two entities first'); return; }
  startLinkMode(selected || '__pick');
};
$('newGraph').onclick = () => {
  if (blocked('start a new graph')) return;
  merge({ nodes: [], edges: [], types: {}, format: '' }, 'New graph', 'replace');
  $('empty').hidden = true;
  setTimeout(() => $('addEnt').click(), 60);
};

// ---------- selection & details ----------
function select(k, zoom) {
  if (!graph.hasNode(k)) return;
  if (pathFrom) { const f = pathFrom; endPathMode(); if (f !== k) { tracePath(f, k); return; } }
  pathNodes = pathEdges = null; pathEnds = [];
  if (hiddenNodes.has(k)) { selected = k; hiddenTypes.delete(graph.getNodeAttribute(k, 'd').type); renderTypes(); applyFilters(); }
  selected = k; selectedEdge = null; hovered = null;
  setFocus(); renderDetails(k);
  if (zoom) goTo(k);
}
function selectEdge(e) {
  pathNodes = pathEdges = null; pathEnds = [];
  selectedEdge = e; selected = null; hovered = null;
  setFocus(); renderEdgeDetails(e);
}
function closeDetails() { $('details').classList.remove('on'); $('details').innerHTML = ''; }

function neighborRows(list) {
  return list.slice(0, 300).map(([nk, ea, e]) => {
    const a = graph.getNodeAttributes(nk), tip = (ea.p || []).map((p) => p[0] + ': ' + p[1]).join('\n');
    const lab = ea.dlabel === 'link' ? '' : ea.dlabel;
    return `<div class="nbr"><button class="nb" data-k="${esc(nk)}" title="${esc(tip)}">`
      + `<span class="dot" style="background:${a.color}"></span><span class="l">${esc(a.label)}</span>`
      + `<span class="e${ea.note ? ' tag' : ''}">${esc(lab)}</span></button>`
      + `<button class="ib" data-e="${esc(e)}" aria-label="Open link" title="Open link to label it">✎</button></div>`;
  }).join('') + (list.length > 300 ? `<p class="small">and ${fmt(list.length - 300)} more</p>` : '');
}

function propsEditor(props) {
  const row = (p) => `<div class="pr"><input value="${esc(p[0])}" aria-label="Property name">`
    + `<textarea rows="1" aria-label="Property value">${esc(p[1])}</textarea>`
    + '<button class="ib edit" data-pdel aria-label="Remove property">×</button></div>';
  return `<div class="pe">${props.map(row).join('')}</div><button class="btn sm" data-padd>+ Property</button>`;
}
function readProps(root) {
  const out = [];
  root.querySelectorAll('.pr').forEach((r) => { const k = r.querySelector('input').value.trim(), v = r.querySelector('textarea').value; if (k || v) out.push([k || 'Property', v, k]); });
  return out;
}
function wireProps(root) {
  root.querySelector('[data-padd]').onclick = () => {
    const div = document.createElement('div');
    div.className = 'pr';
    div.innerHTML = '<input placeholder="Name" aria-label="Property name">'
      + '<textarea rows="1" placeholder="Value" aria-label="Property value"></textarea>'
      + '<button class="ib" aria-label="Remove property">×</button>';
    div.querySelector('button').onclick = () => div.remove();
    root.querySelector('.pe').appendChild(div);
    div.querySelector('input').focus();
  };
  root.querySelectorAll('[data-pdel]').forEach((b) => (b.onclick = () => b.closest('.pr').remove()));
}

function renderDetails(k, editing) {
  const a = graph.getNodeAttributes(k), n = a.d, ti = typeInfo.get(n.type) || { color: a.color, name: typeName(n.type) };
  const D = $('details');
  const close = () => { selected = null; closeDetails(); setFocus(); };
  if (editing) {
    D.innerHTML = `
      <div class="dhead"><b>Edit entity</b><button class="x" id="closeD" aria-label="Close details">×</button></div>
      <label class="fl">Value<input id="eVal" value="${esc(n.label)}"></label>
      <label class="fl">Type<input id="eType" list="entTypes" value="${esc(n.type)}"></label>
      <label class="fl">Label<input id="eNote" value="${esc(n.notes)}" placeholder="e.g. Binance hot wallet"></label>
      <h2>Properties</h2>${propsEditor(n.props)}
      <div class="acts"><button class="btn pri" id="eSave">Save</button><button class="btn" id="eCancel">Cancel</button></div>`;
    typeOptions(); wireProps(D);
    $('eCancel').onclick = () => renderDetails(k);
    $('eSave').onclick = () => {
      editNode(k, {
        ...n,
        label: $('eVal').value.trim() || n.label,
        type: $('eType').value.trim() || n.type,
        notes: $('eNote').value.trim(),
        props: readProps(D),
      });
      renderDetails(k);
      toast('Entity saved');
    };
    $('closeD').onclick = close;
    D.classList.add('on'); $('eNote').focus();
    return;
  }
  const out = [], inc = [];
  for (const m of wallets.get(k) || [k]) { // a wallet lists its addresses' links to the outside
    graph.forEachOutEdge(m, (e, ea, s, t) => { if (walletOf.get(t) !== k) out.push([t, ea, e]); });
    graph.forEachInEdge(m, (e, ea, s) => { if (walletOf.get(s) !== k) inc.push([s, ea, e]); });
  }
  const link = explorerLink(n), chain = chainOf(n.label);
  const props = n.props.filter((p) => p[1] !== n.label);
  const cluster = clusters.get(clusterId(n)) || [];
  D.innerHTML = `
    <div class="dhead"><span class="pill"><span class="dot" style="background:${ti.color}"></span>${esc(ti.name)}</span>
      <button class="x" id="closeD" aria-label="Close details">×</button></div>
    ${n.notes ? `<div class="note">${esc(n.notes)}</div>` : ''}
    ${n.type === 'HUB_TERMINAL' && !n.notes ? `<p class="small">Probable service, owner unknown: the crawler stopped here because it has many counterparties`
      + ` (${esc(props.filter((p) => /^(hub_reason|distinct_senders|distinct_recipients)$/.test(p[0])).map((p) => p[0].replace(/_/g, ' ') + ' ' + p[1]).join(', '))}).`
      + ' Funds reaching it should not be attributed to the suspect without other evidence.</p>' : ''}
    ${nodeChange.has(k) ? `<p class="small">${nodeChange.get(k) === 'new' ? 'New in the compared crawl' : 'Not in the compared crawl'}</p>` : ''}
    <div class="val" title="${esc(n.label)}">${esc(n.label)}</div>
    <form class="quick edit" id="qNote"><input id="qNoteIn" value="${esc(n.notes)}"
      placeholder="Add a label, e.g. Exchange deposit" aria-label="Label"><button class="btn sm">${n.notes ? 'Update' : 'Add label'}</button></form>
    <div class="acts">
      <button class="btn sm" id="pathV" title="Find the shortest money trail to another entity">Trace to…</button>
      <button class="btn sm" id="flowV" aria-pressed="${flowSet?.from === k}" title="Grey out everything that isn't upstream or downstream of this entity">${flowSet?.from === k ? 'Clear focus' : 'Focus'}</button>
      <button class="btn sm" id="copyV">Copy</button>
      <details class="menu"><summary class="btn sm">More</summary><div class="pop">
      <label class="check small" title="Only links in time order, as Trace to follows them"><input type="checkbox" id="flowTime" ${flowTimed ? 'checked' : ''}> in time order</label>
      ${chain ? `<button class="btn sm edit" id="crawlV">Crawl from here</button><button class="btn sm edit" id="osintV"
        title="Sanctions, owner, balance and public mentions of this address">OSINT</button>` : ''}
      ${GV.native && bridgeTxs(k).length ? `<button class="btn sm edit" id="bridgeV"
        title="Ask LayerZero, Wormhole, Across, Circle CCTP, deBridge and THORChain where funds in these transactions crossed to another chain">Follow bridge</button>` : ''}
      ${chain && GV.native && !/^(0x)?[0-9a-f]{64}$/i.test(n.label) ? `<button class="btn sm" id="watchV" aria-pressed="${isWatched(n.label)}"
        title="Alert me when funds move at this address">${isWatched(n.label) ? 'Watching' : 'Watch'}</button>` : ''}
      ${GV.native && cnpjOf(n) ? '<button class="btn sm" id="bcbV" title="This entity\'s CNPJ in the Banco Central\'s lists of virtual-asset providers (Res. BCB 520), kept as evidence for the report">BCB lists</button>' : ''}
      <button class="btn sm" id="zoomV">Zoom to</button>
      <button class="btn sm edit" id="editV">Edit</button>
      <button class="btn sm edit" id="linkV">Link to…</button>
      <button class="btn sm" id="pinV" aria-pressed="${a.fixed ? 'true' : 'false'}" title="Pinned entities stay put when you run a layout">${a.fixed ? 'Unpin' : 'Pin'}</button>
      ${(leavesOf.get(k) || []).length >= 2 ? `<button class="btn sm" id="bundleV">${bundles.has(k)
        ? 'Show ' + fmt(bundles.get(k)) + ' bundled'
        : 'Bundle ' + fmt(leavesOf.get(k).length) + ' single-link'}</button>` : ''}
      ${cluster.length > 1 ? `<button class="btn sm" id="walletV" title="${clusterId(n).startsWith('peel:') ? PEEL_CAVEAT : CLUSTER_CAVEAT}">${walletOf.has(k)
        ? 'Expand cluster · ' + fmt(wallets.get(walletOf.get(k)).length) : 'Collapse cluster · ' + fmt(cluster.length)} addresses</button>` : ''}
      ${link ? `<a class="btn sm" href="${esc(link[1])}" target="_blank" rel="noopener">${esc(link[0])} ↗</a>` : ''}
      </div></details>
    </div>
    ${props.length ? `<h2>Properties</h2><dl>${props.map((p) => `<dt>${esc(p[0])}</dt><dd>${linkify(p[1])}</dd>`).join('')}</dl>` : ''}
    <div id="tagBox"></div><div id="mirrorBox"></div>
    <details class="edit findbox"><summary>Confirm or reject a finding</summary>
      <p class="small">Guesses (likely deposits, owner labels, tags, mentions) stay leads in the report until you confirm them here, with what you based it on.</p>
      <form id="findF"><label>Finding <input id="findWhat" value="${esc((n.notes || '').replace(/\s*\(guess\)\s*/i, ' ').trim())}" placeholder="e.g. Binance deposit address of the suspect"></label>
      <label>Based on <input id="findWhy" placeholder="e.g. Binance reply to court order 123/2026"></label>
      <div class="row nw"><button class="btn sm pri" data-v="confirmed">Confirm</button><button class="btn sm" data-v="rejected">Reject</button></div></form>
    </details>
    ${GV.native ? `<details class="edit findbox"><summary>Attach evidence</summary>
      <p class="small">A file such as an exchange's reply is kept in the case log by its SHA-256, goes into case packages and is listed in the report. <b>Attachments can hold personal data</b> (names, ID numbers, home addresses): share them only as far as the case allows.</p>
      <button class="btn sm" id="attachV">Choose file…</button></details>
    <details class="edit findbox"><summary>Record a seizure</summary>
      <p class="small">For a state-held wallet: the report lists it in the inventory of seized assets, and the address is watched so any movement alerts.</p>
      <form id="seizeF" class="grid2"><label>Asset <input name="asset" placeholder="USDT"></label><label>Amount <input name="amount" placeholder="1500.00"></label>
      <label>Date <input name="date" type="date"></label><label>Block <input name="block"></label>
      <label>Transaction into this wallet <input name="txid"></label><label>Depositary <input name="depositary" placeholder="who holds the keys"></label>
      <button class="btn sm pri">Record</button></form></details>` : ''}
    ${n.bookmark >= 0 ? `<p class="small">Bookmarked in Maltego (colour ${n.bookmark})</p>` : ''}
    <h2>Incoming links · ${fmt(inc.length)}</h2>${inc.length ? neighborRows(inc) : '<p class="small">None</p>'}
    <h2>Outgoing links · ${fmt(out.length)}</h2>${out.length ? neighborRows(out) : '<p class="small">None</p>'}
    <div class="acts dz edit"><button class="btn sm danger" id="delV">Delete entity</button></div>`;
  D.classList.add('on'); D.scrollTop = 0;
  tagBox(k); mirrorBox(k, n.label);
  if ($('watchV')) $('watchV').onclick = () => toggleWatch(k);
  if ($('bcbV')) $('bcbV').onclick = () => bcbLists(n);
  if ($('seizeF')) $('seizeF').onsubmit = (ev) => { ev.preventDefault(); recordSeizure(k, Object.fromEntries(new FormData(ev.target))); };
  $('findF').querySelectorAll('button[data-v]').forEach((b) => { b.onclick = (ev) => { ev.preventDefault(); judgeFinding(k, b.dataset.v); }; });
  if ($('attachV')) $('attachV').onclick = async () => {
    if (blocked('attach evidence')) return;
    const cid = caseId();
    try {
      const r = await GV.app.AttachEvidence(cid, n.label);
      if (!r || !await readyFor(cid)) return;
      const node = nodeNamed(n.label);
      if (!node) return;
      graph.getNodeAttribute(node, 'd').props.push(['attachment', `${r.name} · SHA-256 ${r.sha256}`, 'attachment']);
      scheduleSave(); toast('Attached ' + r.name);
      if (selected === node) renderDetails(node);
    } catch (e) { toast(String(e.message || e)); }
  };
  $('closeD').onclick = close;
  $('qNote').onsubmit = (ev) => { ev.preventDefault(); const v = $('qNoteIn').value.trim(); editNode(k, { ...n, notes: v }); toast(v ? 'Label saved' : 'Label removed'); };
  $('editV').onclick = () => renderDetails(k, true);
  $('linkV').onclick = () => startLinkMode(k);
  $('pathV').onclick = () => startPathMode(k);
  $('flowV').onclick = () => { setFlow(flowSet?.from === k ? null : k); renderDetails(k); };
  $('flowTime').onchange = () => { flowTimed = $('flowTime').checked; if (flowSet?.from === k) setFlow(k); };
  $('zoomV').onclick = () => goTo(k);
  $('pinV').onclick = () => { setPinned(k, !graph.getNodeAttribute(k, 'fixed')); renderDetails(k); };
  if ($('bundleV')) $('bundleV').onclick = () => {
    if (bundles.has(k)) { expandedHubs.add(k); forcedHubs.delete(k); }
    else { forcedHubs.add(k); expandedHubs.delete(k); }
    applyFilters();
    renderDetails(k);
  };
  if ($('walletV')) $('walletV').onclick = () => {
    const c = clusterId(n);
    if (flippedClusters.has(c)) flippedClusters.delete(c); else flippedClusters.add(c);
    applyFilters();
    select(walletOf.get(k) || k);
  };
  if (chain) { $('crawlV').onclick = () => openCrawler(chain, n.label); $('osintV').onclick = () => openOsint([k]); }
  if ($('bridgeV')) $('bridgeV').onclick = () => followBridge(k);
  $('copyV').onclick = async (ev) => {
    try { await navigator.clipboard.writeText(n.label); ev.target.textContent = 'Copied'; }
    catch { ev.target.textContent = 'Blocked'; }
    setTimeout(() => (ev.target.textContent = 'Copy'), 1400);
  };
  $('delV').onclick = (ev) => { if (ev.target.dataset.armed) deleteNode(k); else { ev.target.dataset.armed = '1'; ev.target.textContent = 'Click to confirm'; } };
  D.querySelectorAll('.nb').forEach((b) => {
    b.onclick = () => select(b.dataset.k, true);
    b.onmouseenter = () => { hovered = b.dataset.k; setFocus(); };
    b.onmouseleave = () => { hovered = null; setFocus(); };
  });
  D.querySelectorAll('[data-e]').forEach((b) => (b.onclick = () => selectEdge(b.dataset.e)));
}

function renderEdgeDetails(e) {
  const [s, t] = graph.extremities(e), a = graph.getEdgeAttributes(e), sa = graph.getNodeAttributes(s), ta = graph.getNodeAttributes(t);
  const D = $('details');
  D.innerHTML = `
    <div class="dhead"><span class="pill">Link</span><button class="x" id="closeD" aria-label="Close details">×</button></div>
    <div class="ends"><button class="nb" data-k="${esc(s)}"><span class="dot" style="background:${sa.color}"></span><span class="l">${esc(sa.label)}</span></button
      ><div class="arrow">↓</div><button class="nb" data-k="${esc(t)}"><span class="dot" style="background:${ta.color}"></span><span class="l">${esc(ta.label)}</span></button></div>
    ${parallelList(e)}
    ${edgeChange.has(e) ? `<p class="small">${{ new: 'New in the compared crawl', gone: 'Not in the compared crawl', partial: 'Some of its transactions are not in the compared crawl' }[edgeChange.get(e)]}</p>` : ''}
    <label class="fl">Transaction label<input id="lNote" value="${esc(a.note || '')}" placeholder="e.g. Ransom payment, peel chain hop"></label>
    <label class="fl">Value or link text<input id="lLab" value="${esc(a.label || '')}"></label>
    <h2>Properties</h2>${propsEditor(a.p || [])}
    <div class="acts edit"><button class="btn pri" id="lSave">Save</button><button class="btn sm danger" id="lDel">Delete link</button></div>`;
  wireProps(D);
  if (viewOnly) D.querySelectorAll('input,textarea,select,[data-pdel]').forEach((i) => { i.disabled = true; });
  D.classList.add('on'); D.scrollTop = 0;
  $('closeD').onclick = () => { selectedEdge = null; closeDetails(); setFocus(); };
  $('lNote').onkeydown = (ev) => { if (ev.key === 'Enter') $('lSave').click(); };
  $('lSave').onclick = () => { editEdge(e, $('lLab').value.trim(), $('lNote').value.trim(), readProps(D)); toast('Link saved'); };
  $('lDel').onclick = (ev) => { if (ev.target.dataset.armed) deleteEdge(e); else { ev.target.dataset.armed = '1'; ev.target.textContent = 'Click to confirm'; } };
  D.querySelectorAll('.nb').forEach((b) => (b.onclick = () => select(b.dataset.k, true)));
  D.querySelectorAll('[data-pe]').forEach((b) => (b.onclick = () => selectEdge(b.dataset.pe)));
}

// The other links drawn on the same line as this one, so each can be opened.
function parallelList(e) {
  const list = parallel.get(graph.getEdgeAttribute(e, 'pdup') || e) || [e];
  if (list.length < 2) return '';
  const rows = list.slice(0, 300).map((x, i) => {
    const a = graph.getEdgeAttributes(x), lab = a.dlabel && a.dlabel !== 'link' ? a.dlabel : 'Link ' + (i + 1);
    return `<button class="nb${x === e ? ' cur' : ''}" data-pe="${esc(x)}"${x === e ? ' aria-current="true"' : ''}><span class="l">${esc(lab)}</span></button>`;
  }).join('');
  const more = list.length > 300 ? `<p class="small">and ${fmt(list.length - 300)} more</p>` : '';
  return `<p class="small">One of ${fmt(list.length)} links between these two entities, drawn as one line.</p>`
    + `<div class="plist">${rows}</div>${more}`;
}

// ---------- search ----------
let hits = [], cursor = -1, searchT = 0;
function runSearch() {
  const qs = $('q').value.trim().toLowerCase();
  if (!qs || !graph) { hideResults(); return; }
  hits = findEntities(qs);
  cursor = hits.length ? 0 : -1;
  drawResults();
}
function findEntities(qs) {
  if (!searchIndex) {
    searchIndex = [];
    graph.forEachNode((k, a) => {
      const all = a.d.label + ' ' + a.d.notes + ' ' + a.d.type + ' ' + a.d.props.map((p) => p[1]).join(' ');
      searchIndex.push([k, all.toLowerCase(), [a.d.label.toLowerCase(), a.d.notes.toLowerCase()]]);
    });
  }
  // Best matches first: the exact value or label, then ones that start with
  // the search, then the rest; busier entities first within each group.
  const terms = qs.split(/\s+/), rank = new Map();
  for (const [k, s, names] of searchIndex) {
    if (!graph.hasNode(k) || !terms.every((t) => s.includes(t))) continue;
    const r = names.includes(qs) ? 0 : names.some((n) => n.startsWith(qs)) ? 1 : 2;
    if (qs.length > 1 || r < 2) rank.set(k, r); // one letter matches almost everything: starts-with only

  }
  return [...rank.keys()].sort((x, y) => rank.get(x) - rank.get(y) || graph.degree(y) - graph.degree(x)).slice(0, 60);
}
function drawResults() {
  const r = $('results');
  const option = (k, i) => {
    const a = graph.getNodeAttributes(k);
    const name = a.d.notes ? a.d.notes + ' · ' + a.d.label : a.d.label;
    return `<button role="option" data-k="${esc(k)}" aria-selected="${i === cursor}">`
      + `<span class="dot" style="background:${a.color}"></span><span class="l">${esc(name)}</span>`
      + `<span class="t">${fmt(graph.degree(k))} links</span></button>`;
  };
  r.innerHTML = hits.length ? hits.map(option).join('') : '<p>No matching entities</p>';
  r.classList.add('on');
  r.querySelectorAll('button').forEach((b) => (b.onmousedown = (e) => { e.preventDefault(); pick(b.dataset.k); }));
}
function hideResults() { $('results').classList.remove('on'); hits = []; cursor = -1; }
function pick(k) { hideResults(); $('q').blur(); select(k, true); }
$('q').addEventListener('input', () => { clearTimeout(searchT); searchT = setTimeout(runSearch, 90); });
$('q').addEventListener('focus', () => { if ($('q').value.trim()) runSearch(); });
$('q').addEventListener('blur', () => setTimeout(hideResults, 120));
$('q').addEventListener('keydown', (e) => {
  if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
    e.preventDefault();
    if (!hits.length) return;
    cursor = (cursor + (e.key === 'ArrowDown' ? 1 : -1) + hits.length) % hits.length;
    drawResults();
    $('results').querySelector('[aria-selected=true]')?.scrollIntoView({ block: 'nearest' });
  }
  else if (e.key === 'Enter') { if (hits[cursor] !== undefined) pick(hits[cursor]); }
  else if (e.key === 'Escape') { $('q').value = ''; hideResults(); $('q').blur(); }
});

// ---------- help ----------
function openHelp() { if (!$('dHelp').open) $('dHelp').showModal(); store.set('help-seen', '1'); }
$('helpBtn').onclick = openHelp;
$('helpClose').onclick = (ev) => { ev.preventDefault(); $('dHelp').close(); };
setTimeout(() => { if (!store.get('help-seen') && !document.querySelector('dialog[open]')) openHelp(); }, 1200);

// ---------- keyboard ----------
addEventListener('keydown', (e) => {
  if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k' && !document.querySelector('dialog[open]')) { e.preventDefault(); openCmd(); return; }
  if (e.target.matches('input,textarea,select') || document.querySelector('dialog[open]')) return;
  if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'z') { e.preventDefault(); undo(); }
  else if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'b') { e.preventDefault(); showPanel(railOn || railLast); }
  else if (viewOnly && !(e.ctrlKey || e.metaKey || e.altKey) && /^(n|l|Delete)$/i.test(e.key)) { e.preventDefault(); blocked(); }
  else if (e.ctrlKey || e.metaKey || e.altKey) return;
  else if (e.key === '/') { e.preventDefault(); $('q').focus(); }
  else if (e.key === '?') { e.preventDefault(); openHelp(); }
  else if (e.key === 'Escape') {
    if (pathFrom) endPathMode();
    else if (flowSet?.to) { flowSet = null; $('pRoutes').textContent = ''; refresh(); }
    else if (pathNodes) clearPath();
    else if (linkFrom) endLinkMode();
    else if (flowSet) setFlow(null);
    else if (findSet) { $('fDim').checked = false; findSet = null; refresh(); }
    else { selected = null; selectedEdge = null; closeDetails(); setFocus(); }
  }
  else if (e.key === 'Delete' && selectedEdge) deleteEdge(selectedEdge);
  else if ((e.key === 'f' || e.key === 'F') && renderer) renderer.getCamera().animatedReset({ duration: 300 });
  else if (e.key === 'n' || e.key === 'N') { e.preventDefault(); $('addEnt').click(); }
  else if (e.key === 'l' || e.key === 'L') $('addLink').click();
});

// ---------- import dialog ----------
const KINDS = [
  ['links', 'Links between entities (from → to)'],
  ['entities', 'Entities (one per row)'],
  ['labels', 'Labels for entities (value → label)'],
  ['txlabels', 'Labels for transactions (hash → label)'],
  ['exreply', 'Exchange reply to a court order (transaction → address, client)'],
  ['skip', 'Skip this file'],
];
let pending = []; // [{name, kind:'csv'|'graph', buf?, rows?, map?}]

// Where this session's graphs came from, so the cross-case index skips them.
const loadedFrom = { folders: [], hashes: [] };
async function readPicked(fileList, logged) {
  const td = new TextDecoder(), out = [], simba = {}, simbaLog = [];
  for (const f of fileList) {
    const buf = await f.arrayBuffer(), b = new Uint8Array(buf.slice(0, 4)), n = f.name.toLowerCase();
    const sha256 = await sha256Hex(buf);
    loadedFrom.hashes.push(sha256);
    if (!logged) fileSteps.push(['file opened', { name: f.name, bytes: buf.byteLength, sha256, modified: f.lastModified ? new Date(f.lastModified).toISOString() : '' }]);
    const [, prefix, part] = f.name.match(/^(.*)_(extrato|origem_destino|titulares)\.txt$/i) || [];
    if (part) { // SIMBA bank files, grouped by request and bank; older bank systems write Latin-1
      let text; try { text = new TextDecoder('utf-8', { fatal: true }).decode(buf); } catch { text = new TextDecoder('windows-1252').decode(buf); }
      (simba[prefix] ||= {})[part.toUpperCase()] = text;
      simbaLog.push({ name: f.name, sha256 }); continue;
    }
    if ((b[0] === 0x50 && b[1] === 0x4b) || /\.(json|graphml|xml|mtgl|mtgx)$/.test(n)) out.push({ name: f.name, kind: 'graph', buf });
    else { const c = csvItem(f.name, td.decode(buf)); if (c) out.push(c); }
  }
  for (const [prefix, files] of Object.entries(simba)) {
    if (!files.EXTRATO || !files.ORIGEM_DESTINO) throw new Error(`SIMBA bank records ${prefix} need both the EXTRATO and the ORIGEM_DESTINO file`);
    const { links, entities, skipped } = R.readSimba(files);
    const map = { ...R.guessMapping(links[0]), fromType: 'Conta bancária', toType: 'Conta bancária' };
    out.push({ name: `SIMBA ${prefix}: lançamentos`, kind: 'csv', rows: links, map },
      { name: `SIMBA ${prefix}: contas e titulares`, kind: 'csv', rows: entities, map: { ...R.guessMapping(entities[0]), kind: 'entities', typeText: 'Conta bancária' } });
    fileSteps.push(['simba records read', { files: simbaLog.filter((x) => x.name.startsWith(prefix + '_')), transfers: links.length - 1, accounts: entities.length - 1, skipped_rows: skipped }]);
  }
  return out;
}
function csvItem(name, text) {
  const first = text.split('\n')[0];
  const delim = (first.match(/;/g) || []).length > (first.match(/,/g) || []).length ? ';' : first.includes('\t') && !first.includes(',') ? '\t' : ',';
  let rows = R.parseCsv(text, delim);
  if (!rows.length) return null;
  // a pasted list without a header row: treat as value[,label]
  const looksValue = (c) => /^(0x[0-9a-f]{6,}|[13][a-z0-9]{20,}|bc1[a-z0-9]{10,}|[0-9a-f]{64})$/i.test(c.trim());
  if (looksValue(rows[0][0]) || rows[0].every((c) => !/^[a-z_ ]+$/i.test(c.trim()))) {
    const extra = rows[0].slice(2).map((_, i) => 'column ' + (i + 3));
    rows = [rows[0].length > 1 ? ['value', 'label', ...extra] : ['value'], ...rows];
  }
  // Semicolon files (the Brazilian format) write amounts like 1.234,56.
  return { name, kind: 'csv', rows, map: R.guessMapping(rows[0], name), decimalComma: delim === ';' };
}
async function openFiles(fileList) {
  const files = [...fileList]; if (!files.length) return;
  if (viewLocked && !startupImport) { blocked(); return; }
  busy('Reading ' + files.map((f) => f.name).join(', '));
  try {
    const items = await readPicked(files);
    busy('');
    // a lone Maltego file opens straight away when nothing is loaded yet
    if (items.length === 1 && items[0].kind === 'graph' && !(graph && graph.order) && !$('dImport').open) {
      const g = await parseFiles([{ name: items[0].name, buf: items[0].buf }], items[0].name); load(g, items[0].name, 'replace'); return;
    }
    pending = $('dImport').open ? [...pending, ...items] : items;
    showImport();
  } catch (e) { fail(e); }
}

function colSelect(f, key, header, optional) {
  const none = optional ? '<option value="-1">(none)</option>' : '';
  const opts = header.map((h, i) => `<option value="${i}" ${f.map[key] === i ? 'selected' : ''}>${esc(h || 'column ' + (i + 1))}</option>`);
  return `<select data-map="${key}">${none}${opts.join('')}</select>`;
}
function mappingFields(f) {
  const h = f.rows[0], m = f.map;
  const row = (label, html) => `<label class="fl">${label}${html}</label>`;
  if (m.kind === 'links') {
    return row('From', colSelect(f, 'from', h)) + row('To', colSelect(f, 'to', h))
      + row('Value on the link', colSelect(f, 'value', h, true))
      + row('Transaction hash', colSelect(f, 'hash', h, true))
      + row('Date', colSelect(f, 'time', h, true))
      + row('Type of new entities', `<input data-text="fromType" list="entTypes" value="${esc(m.fromType)}">`);
  }
  if (m.kind === 'entities') {
    return row('Value (address, hash, name…)', colSelect(f, 'id', h))
      + row('Type column', colSelect(f, 'type', h, true))
      + row('Label column', colSelect(f, 'label', h, true))
      + row('Type when there is no type column', `<input data-text="typeText" list="entTypes" value="${esc(m.typeText)}">`);
  }
  if (m.kind === 'labels') return row('Value (address)', colSelect(f, 'id', h)) + row('Label', colSelect(f, 'label', h)) + row('Category', colSelect(f, 'cat', h, true));
  if (m.kind === 'txlabels') return row('Transaction hash', colSelect(f, 'hash', h)) + row('Label', colSelect(f, 'label', h));
  if (m.kind === 'exreply') return row('Transaction hash', colSelect(f, 'hash', h)) + row('Address', colSelect(f, 'id', h)) + row('Client (name, CPF/CNPJ)', colSelect(f, 'label', h, true));
  return '';
}
function previewTable(rows) {
  const r = rows.slice(0, 5);
  const cell = (c) => `<td>${esc(String(c).length > 24 ? String(c).slice(0, 22) + '…' : c)}</td>`;
  const head = r[0].map((c) => `<th>${esc(c)}</th>`).join('');
  const body = r.slice(1).map((x) => `<tr>${x.map(cell).join('')}</tr>`).join('');
  return `<div class="scroll prev"><table><thead><tr>${head}</tr></thead><tbody>${body}</tbody></table></div>`;
}
function showImport() {
  typeOptions();
  $('impList').innerHTML = pending.length ? pending.map((f, i) => f.kind === 'graph'
    ? `<div class="imp"><div class="imph"><b>${esc(f.name)}</b><button class="ib" data-rm="${i}" aria-label="Remove file">×</button></div>`
      + '<p class="small">Maltego, GraphML or workspace file. It is read as is.</p></div>'
    : `<div class="imp" data-i="${i}"><div class="imph"><b>${esc(f.name)}</b><span class="small">${fmt(f.rows.length - 1)} rows</span
        ><button class="ib" data-rm="${i}" aria-label="Remove file">×</button></div>
        <label class="fl">These rows are<select data-kind>${KINDS.map(([k, l]) => `<option value="${k}" ${f.map.kind === k ? 'selected' : ''}>${l}</option>`).join('')}</select></label>
        <div class="grid2">${mappingFields(f)}</div>${previewTable(f.rows)}</div>`).join('') : '';
  $('impList').querySelectorAll('.imp[data-i]').forEach((el) => {
    const f = pending[+el.dataset.i];
    el.querySelector('[data-kind]').onchange = (ev) => {
      f.map.kind = ev.target.value;
      if (f.map.kind === 'txlabels' && f.map.hash < 0) f.map.hash = f.map.id;
      if (f.map.label < 0 && /labels/.test(f.map.kind)) f.map.label = Math.min(1, f.rows[0].length - 1);
      if (f.map.kind === 'links' && (f.map.from < 0 || f.map.to < 0)) { f.map.from = 0; f.map.to = Math.min(1, f.rows[0].length - 1); }
      showImport();
    };
    el.querySelectorAll('[data-map]').forEach((s) => (s.onchange = () => (f.map[s.dataset.map] = +s.value)));
    el.querySelectorAll('[data-text]').forEach((s) => (s.oninput = () => { f.map[s.dataset.text] = s.value; if (s.dataset.text === 'fromType') f.map.toType = s.value; }));
  });
  $('impList').querySelectorAll('[data-rm]').forEach((b) => (b.onclick = (ev) => { ev.preventDefault(); pending.splice(+b.dataset.rm, 1); showImport(); }));
  const has = graph && graph.order > 0;
  $('impMode').style.display = has && !viewOnly ? '' : 'none';
  if (has) { const onlyLabels = pending.length && pending.every((f) => f.kind === 'csv' && /labels/.test(f.map.kind)); if (onlyLabels) $('modeAdd').checked = true; }
  $('impGo').disabled = !pending.length;
  $('impEmpty').style.display = pending.length ? 'none' : '';
  if (!$('dImport').open) $('dImport').showModal();
}
$('impGo').onclick = async (ev) => {
  ev.preventDefault();
  const keep = graph && graph.order && !viewOnly;
  const mode = !keep || $('modeReplace').checked ? 'replace' : $('modeCompare').checked ? 'compare' : 'add';
  if (viewLocked && !startupImport) { $('dImport').close(); blocked(); return; }
  startupImport = false;
  $('dImport').close();
  const items = pending; pending = [];
  try {
    const graphs = items.filter((f) => f.kind === 'graph'), csvs = items.filter((f) => f.kind === 'csv' && !/^(skip|exreply)$/.test(f.map.kind));
    const replies = items.filter((f) => f.kind === 'csv' && f.map.kind === 'exreply');
    let m = mode;
    for (const f of graphs) { const g = await parseFiles([{ name: f.name, buf: f.buf }], f.name); busy(''); merge(g, f.name, m); m = 'add'; }
    if (csvs.length) {
      busy('Reading CSV rows');
      await new Promise((r) => setTimeout(r, 20));
      const g = R.readCsvs(csvs);
      const onlyLabels = !g.nodes.length;
      if (onlyLabels && blocked('add labels')) { busy(''); return; }
      if (onlyLabels) {
        if (!graph || !graph.order) { busy(''); toast('Load a graph first, then add labels to it'); return; }
        const n = applyLabels(g.labels, g.txLabels); busy('');
        step('labels applied', { files: csvs.map((f) => f.name), matched: n });
        restyle(); scheduleSave();
        toast(n ? `Labelled ${fmt(n)} entities or links` : 'No entity or transaction in the graph matched these labels');
      } else merge(g, csvs.map((f) => f.name).join(' + '), m);
    }
    replies.forEach(checkExchangeReply);
  } catch (e) { fail(e); }
  logFileSteps(); // labels only: no graph loaded
};
$('impFiles').onclick = (ev) => { ev.preventDefault(); $('file').click(); };
$('impPaste').onclick = (ev) => {
  ev.preventDefault();
  const t = $('pasteText').value.trim(); if (!t) { $('pasteText').focus(); return; }
  const c = csvItem('Pasted rows', t); if (c) { pending.push(c); sha256Hex(t).then((h) => fileSteps.push(['rows pasted', { bytes: new TextEncoder().encode(t).length, sha256: h }])); }
  $('pasteText').value = ''; showImport();
};
$('impCancel').onclick = (ev) => { ev.preventDefault(); pending = []; $('dImport').close(); logFileSteps(); };
$('open').onclick = () => { if (viewLocked) { blocked(); return; } pending = []; showImport(); };
$('open2').onclick = () => { if (viewLocked) { blocked(); return; } $('file').click(); };
$('file').onchange = () => { const files = $('file').files; openFiles([...files]); $('file').value = ''; };

let dragDepth = 0;
addEventListener('dragenter', (e) => { if ([...e.dataTransfer.types].includes('Files')) { dragDepth++; document.body.classList.add('dropping'); e.preventDefault(); } });
addEventListener('dragover', (e) => e.preventDefault());
addEventListener('dragleave', () => { if (--dragDepth <= 0) { dragDepth = 0; document.body.classList.remove('dropping'); } });
addEventListener('drop', (e) => { e.preventDefault(); dragDepth = 0; document.body.classList.remove('dropping'); openFiles(e.dataTransfer.files); });

// ---------- rail: one side panel at a time ----------
// An icon opens its panel, the same icon or Ctrl+B folds it.
function showPanel(p) {
  if (railOn === 'findings') { // leaving Findings: don't keep the graph greyed out with no visible cause
    $('fDim').checked = false;
    findSet = null;
    refresh();
  }
  railOn = p === railOn ? '' : p;
  if (railOn) railLast = railOn;
  $('side').hidden = !railOn;
  document.querySelectorAll('#rail [data-p], #side>[data-p]').forEach((el) => el.classList.toggle('on', el.dataset.p === railOn));
  filterChip(); renderFindings();
}
$('rail').onclick = (ev) => {
  const b = ev.target.closest('button'); if (!b) return;
  if (b.dataset.p === 'help') openHelp(); else showPanel(b.dataset.p);
};
// Buttons that stand in for another one, or open a panel.
document.addEventListener('click', (ev) => {
  const t = ev.target.closest('[data-click]'); if (!t) return;
  const [a, b] = t.dataset.click.split(':');
  if (a === 'rail') showPanel(b); else $(a).click();
});
// With the filters folded away, a chip says how many are on.
function filterChip() {
  $('filterChip').hidden = !filtersOn || railOn === 'filters';
  $('filterChip').textContent = `Filters · ${filtersOn}`;
}
$('filterChip').onclick = () => showPanel('filters');

// ---------- command bar (Ctrl+K) ----------
// Every visible button of the menus, rail and tools, plus matching entities.
let cmdItems = [], cmdCur = 0;
const cmdName = (b) => (b.textContent.trim() || b.getAttribute('aria-label') || b.title).replace(/…$/, '');
function openCmd() { $('cmdQ').value = ''; drawCmd(); $('dCmd').showModal(); }
function drawCmd() {
  const q = $('cmdQ').value.trim().toLowerCase();
  const btns = [...document.querySelectorAll('header .pop button, #rail button, .tools button, #side>[data-p] .col button, #side>[data-p]>button')]
    .filter((b) => !b.disabled && !b.closest('[hidden]') && cmdName(b).toLowerCase().includes(q))
    .filter((b, i, all) => all.findIndex((x) => cmdName(x) === cmdName(b)) === i); // the same action from two places once
  const ents = q && graph ? findEntities(q).slice(0, 8) : [];
  cmdItems = [...btns.map((b) => [cmdName(b), () => b.click(), '']),
    ...ents.map((k) => [nodeLabel(k), () => select(k, true), fmt(graph.degree(k)) + ' links'])];
  cmdCur = Math.min(cmdCur, Math.max(0, cmdItems.length - 1));
  $('cmdList').innerHTML = cmdItems.map(([l, , t], i) => `<button class="nb" role="option" data-i="${i}" aria-selected="${i === cmdCur}"><span class="l">${esc(l)}</span><span class="e">${esc(t)}</span></button>`).join('') || '<p class="small">Nothing matches</p>';
}
function runCmd(i) { const c = cmdItems[i]; $('dCmd').close(); if (c) c[1](); }
$('cmdQ').oninput = () => { cmdCur = 0; drawCmd(); };
$('cmdQ').onkeydown = (e) => {
  if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
    e.preventDefault();
    cmdCur = (cmdCur + (e.key === 'ArrowDown' ? 1 : -1) + cmdItems.length) % Math.max(1, cmdItems.length);
    drawCmd(); $('cmdList').querySelector('[aria-selected=true]')?.scrollIntoView({ block: 'nearest' });
  } else if (e.key === 'Enter') { e.preventDefault(); runCmd(cmdCur); }
};
$('cmdList').onclick = (e) => { const b = e.target.closest('[data-i]'); if (b) runCmd(+b.dataset.i); };
$('cmdList').onmousemove = (e) => { const b = e.target.closest('[data-i]'); if (b && +b.dataset.i !== cmdCur) { cmdCur = +b.dataset.i; drawCmd(); } }; // one highlight, mouse or keys
$('dCmd').onclick = (e) => { if (e.target === $('dCmd')) $('dCmd').close(); }; // click outside

// ---------- findings: OSINT results, filtered ----------
const findSource = { ofac_entity: 'OFAC', tag_label: 'Tags', chainabuse_reports: 'Chainabuse', github_mentions: 'GitHub', mention_links: 'Mentions',
  bitcointalk_links: 'Mentions', hackernews_links: 'Mentions', reddit_links: 'Mentions', web_links: 'Mentions',
  etherscan_tag: 'Etherscan', owner_name: 'Owner', frozen: 'Frozen lists', usdt_blacklist_history: 'Frozen lists', delegated_to: 'Delegation' };
function findings() {
  const out = [];
  graph.forEachNode((k, a) => {
    const p = new Map(a.d.props.map((x) => [x[2] || x[0], x[1]]));
    const flags = (p.get('osint_flags') || '').split(/\s+/).filter(Boolean), errors = p.get('osint_errors') || '';
    const sources = [...new Set([...p.keys()].map((x) => findSource[x]).filter(Boolean))];
    if (flags.length || errors) out.push({ k, a, flags, errors, sources });
  });
  return out;
}
// When each source last answered for an entity: "ofac 2026-12-22T10:00:00Z", one per line.
const osintChecked = (props) => new Map(((props.find((p) => (p[2] || p[0]) === 'osint_checked') || [])[1] || '').split('\n').filter(Boolean)
  .map((l) => [l.slice(0, l.lastIndexOf(' ')), l.slice(l.lastIndexOf(' ') + 1)]));
// How many addresses each OSINT source answered for, where some got no
// answer: "cryptolabel: 120 of 300 answered (HTTP 429: …)".
function unanswered() {
  const sources = new Map();
  graph.forEachNode((k, a) => {
    const p = new Map(a.d.props.map((x) => [x[2] || x[0], x[1]])), errors = (p.get('osint_errors') || '').split('; ');
    const missing = (p.get('osint_unchecked') || '').split(', ').filter(Boolean);
    for (const s of new Set([...osintChecked(a.d.props).keys(), ...missing])) {
      const c = sources.get(s) || [0, 0, ''];
      c[missing.includes(s) ? 1 : 0]++; c[2] = c[2] || (errors.find((e) => e.startsWith(s + ': ')) || '').slice(s.length + 2);
      sources.set(s, c);
    }
  });
  return [...sources].filter(([, c]) => c[1]).map(([s, [yes, no, why]]) => `${s}: ${fmt(yes)} of ${fmt(yes + no)} answered${why ? ` (${why})` : ''}`);
}
function renderFindings() {
  if (railOn !== 'findings' && !findSet) return;
  const all = graph ? findings() : [], src = $('fSrc').value, q = $('fText').value.trim().toLowerCase();
  const counts = new Map();
  all.forEach((f) => f.flags.forEach((x) => counts.set(x, (counts.get(x) || 0) + 1)));
  if (!counts.has(findFlag)) findFlag = '';
  $('fChips').innerHTML = [...counts].sort((x, y) => y[1] - x[1])
    .map(([f, n]) => `<button class="btn sm${f === findFlag ? ' pri' : ''}" data-f="${esc(f)}" aria-pressed="${f === findFlag}">${esc(f)} · ${fmt(n)}</button>`).join('');
  $('fSrc').innerHTML = '<option value="">All sources</option>'
    + [...new Set(all.flatMap((f) => f.sources))].sort().map((s) => `<option${s === src ? ' selected' : ''}>${esc(s)}</option>`).join('');
  const shown = all.filter((f) => (!findFlag || f.flags.includes(findFlag)) && (!src || f.sources.includes(src)) && (!$('fErr').checked || f.errors)
    && (!q || [f.a.d.label, f.a.d.notes, ...f.flags, f.errors].join(' ').toLowerCase().includes(q)));
  findSet = $('fDim').checked ? new Set(shown.map((f) => f.k)) : null;
  const gaps = graph ? unanswered() : [];
  $('fGaps').innerHTML = gaps.length ? `<summary><h2>Not fully checked: ${fmt(gaps.length)}</h2></summary>No answer doesn't mean nothing was found.<ul>${gaps.map((g) => `<li>${esc(g)}</li>`).join('')}</ul>` : '';
  $('fGaps').hidden = !gaps.length;
  $('fList').innerHTML = !all.length ? '<p class="small">No OSINT results yet: run OSINT from ⋯ or on an entity.</p>'
    : shown.slice(0, 300).map((f) => `<button class="nb" data-k="${esc(f.k)}"><span class="dot" style="background:${f.a.color}"></span>`
      + `<span class="l">${esc(f.a.d.label)}</span><span class="e">${esc(f.flags.join(' ') || 'lookup failed')}</span></button>`).join('')
      + (shown.length > 300 ? `<p class="small">and ${fmt(shown.length - 300)} more</p>` : '') + (shown.length ? '' : '<p class="small">None match</p>');
}
$('fChips').onclick = (e) => { const b = e.target.closest('[data-f]'); if (!b) return; findFlag = findFlag === b.dataset.f ? '' : b.dataset.f; renderFindings(); refresh(); };
['fSrc', 'fText', 'fErr', 'fDim'].forEach((id) => ($(id).oninput = () => { renderFindings(); refresh(); }));
$('fList').onclick = (e) => { const b = e.target.closest('[data-k]'); if (b && graph.hasNode(b.dataset.k)) select(b.dataset.k, true); };
$('traceTool').onclick = () => (selected && $('pathV') ? $('pathV').click() : toast('Select an entity first, then Trace'));

// ---------- export ----------
function compactJson() {
  const idx = new Map(), n = [], e = [];
  const round = (v) => Math.round(v * 100) / 100;
  // A property keeps its key (the column it came from) when that differs from its name.
  const keep = (p) => (p[2] !== undefined && p[2] !== p[0] ? [p[0], p[1], p[2]] : [p[0], p[1]]);
  graph.forEachNode((k, a) => {
    idx.set(k, n.length);
    const [x, y] = homes.has(k) ? homeOf(k) : [a.x, a.y];
    n.push([a.d.label, a.d.type, round(x), round(y), a.d.props.map(keep), a.d.notes, a.d.bookmark]);
  });
  graph.forEachEdge((k, a, s, t) => { const p = (a.p || []).map(keep); if (a.note) p.unshift(['Transaction label', a.note]); e.push([idx.get(s), idx.get(t), a.label, p, a.tx]); });
  return { format: 'Graph viewer workspace', types: meta.types, btcCapped: meta.btcCapped, noFailed: meta.noFailed, n, e };
}
// A leading quote keeps spreadsheets from running text as a formula.
const csvCell = (v) => {
  let s = String(v ?? '');
  if (/^[=+\-@]/.test(s) && isNaN(Number(s))) s = "'" + s;
  return /[",\n\r]/.test(s) ? '"' + s.replace(/"/g, '""') + '"' : s;
};
function entitiesCsv() {
  const keys = new Set(); graph.forEachNode((k, a) => a.d.props.forEach((p) => { if (keys.size < 60) keys.add(p[0]); }));
  const cols = [...keys];
  const lines = [['value', 'type', 'label', 'links', ...cols].map(csvCell).join(',')];
  graph.forEachNode((k, a) => {
    const pm = new Map(a.d.props.map((p) => [p[0], p[1]]));
    const cells = [a.d.label, a.d.type, a.d.notes, graph.degree(k), ...cols.map((c) => pm.get(c) ?? '')];
    lines.push(cells.map(csvCell).join(','));
  });
  return lines.join('\n');
}
function linksCsv() {
  const keys = new Set(); graph.forEachEdge((k, a) => (a.p || []).forEach((p) => { if (keys.size < 30) keys.add(p[0]); }));
  const cols = [...keys];
  const lines = [['from', 'to', 'from_type', 'to_type', 'value', 'transaction_label', ...cols].map(csvCell).join(',')];
  graph.forEachEdge((k, a, s, t, sa, ta) => {
    const pm = new Map((a.p || []).map((p) => [p[0], p[1]]));
    const cells = [sa.d.label, ta.d.label, sa.d.type, ta.d.type, a.label, a.note || '', ...cols.map((c) => pm.get(c) ?? '')];
    lines.push(cells.map(csvCell).join(','));
  });
  return lines.join('\n');
}
function labelsCsv() {
  const lines = ['address,label'];
  graph.forEachNode((k, a) => { if (a.d.notes) lines.push([a.d.label, a.d.notes].map(csvCell).join(',')); });
  return lines.join('\n');
}
function graphml() {
  const out = ['<?xml version="1.0" encoding="UTF-8"?>', '<graphml xmlns="http://graphml.graphdrawing.org/xmlns">',
    '<key id="label" for="node" attr.name="label" attr.type="string"/>',
    '<key id="type" for="node" attr.name="type" attr.type="string"/>',
    '<key id="note" for="node" attr.name="note" attr.type="string"/>',
    '<key id="x" for="node" attr.name="x" attr.type="double"/>', '<key id="y" for="node" attr.name="y" attr.type="double"/>',
    '<key id="elabel" for="edge" attr.name="label" attr.type="string"/>', '<key id="enote" for="edge" attr.name="note" attr.type="string"/>', '<graph id="G" edgedefault="directed">'];
  const idx = new Map(); let i = 0;
  graph.forEachNode((k, a) => {
    const id = 'n' + i++;
    idx.set(k, id);
    const note = a.d.notes ? `<data key="note">${esc(a.d.notes)}</data>` : '';
    const [x, y] = homes.has(k) ? homeOf(k) : [a.x, a.y];
    out.push(`<node id="${id}"><data key="label">${esc(a.d.label)}</data><data key="type">${esc(a.d.type)}</data>${note}`
      + `<data key="x">${x}</data><data key="y">${-y}</data></node>`);
  });
  graph.forEachEdge((k, a, s, t) => {
    const label = a.label ? `<data key="elabel">${esc(a.label)}</data>` : '';
    const note = a.note ? `<data key="enote">${esc(a.note)}</data>` : '';
    out.push(`<edge source="${idx.get(s)}" target="${idx.get(t)}">${label}${note}</edge>`);
  });
  out.push('</graph>', '</graphml>');
  return out.join('\n');
}
// Runs fn with CPF/CNPJ masked in every entity's value, label and properties
// (bare 9 to 14 digit numbers, as banks drop leading zeros, only in properties
// named CPF or CNPJ), then puts them back.
function withMaskedIds(fn) {
  const fmtd = /\b\d{3}\.\d{3}\.\d{3}-\d{2}\b|\b\d{2}\.\d{3}\.\d{3}\/\d{4}-\d{2}\b/g;
  const mask = (s, bare) => {
    const t = String(s).replace(fmtd, (m) => R.maskDoc(m, m.length === 14 ? '1' : '2'));
    return bare ? t.replace(/\b\d{9,14}\b/g, (m) => R.maskDoc(m)) : t;
  };
  const kept = new Map();
  graph.forEachNode((k, a) => {
    kept.set(k, a.d);
    a.d = { ...a.d, label: mask(a.d.label), notes: mask(a.d.notes), props: a.d.props.map(([n, v, id]) => [n, mask(v, /cpf|cnpj/i.test(n)), id]) };
  });
  try { return fn(); } finally { graph.forEachNode((k, a) => { a.d = kept.get(k); }); }
}
const EXPORTS = {
  json: ['graph.json', compactJson, 'Workspace (.json)', 'Everything, with your labels and positions. Open it here again later.'],
  ents: ['entities.csv', entitiesCsv, 'Entities (.csv)', 'One row per entity with type, label and properties.'],
  links: ['links.csv', linksCsv, 'Links (.csv)', 'One row per link with value and transaction label.'],
  labels: ['labels.csv', labelsCsv, 'Labels (.csv)', 'address,label, the format your crawlers take with --label-csv.'],
  graphml: ['graph.graphml', graphml, 'GraphML', 'For Gephi, yEd and other graph tools.'],
};
// Picture of the view as it is on screen: every sigma layer drawn onto one canvas.
// The WebGL layers are read right after a synchronous render, before the browser clears them.
// Always light, whatever the theme on screen: the images go into printed reports.
function snapshotPng() {
  const root = document.documentElement, was = root.dataset.theme;
  root.dataset.theme = 'light'; onTheme();
  try { return lightPng(); } finally {
    if (was) root.dataset.theme = was; else delete root.dataset.theme;
    onTheme();
  }
}
function lightPng() {
  renderer.refresh();
  const layers = [...$('sigma').querySelectorAll('canvas')].filter((c) => c.width && c.height);
  const W = layers[0].width, H = layers[0].height, out = document.createElement('canvas');
  out.width = W; out.height = H;
  const ctx = out.getContext('2d');
  ctx.fillStyle = '#ffffff'; ctx.fillRect(0, 0, W, H);
  for (const c of layers) ctx.drawImage(c, 0, 0, W, H);
  ctx.font = `600 ${Math.round(12 * W / renderer.getDimensions().width)}px Manrope, system-ui, sans-serif`; ctx.fillStyle = T.label; ctx.globalAlpha = 0.7;
  ctx.fillText((meta.label || 'Graph') + ' · ' + new Date().toISOString().slice(0, 10), 12 * W / renderer.getDimensions().width, H - 12 * W / renderer.getDimensions().width);
  return new Promise((res, rej) => out.toBlob((b) => (b ? res(b) : rej(new Error('No image'))), 'image/png'));
}
let downloads = null;
$('exportBtn').onclick = () => {
  if (!graph || !graph.order) { toast('Nothing to export yet'); return; }
  const cid = caseId();
  const png = '<div class="exp"><div><b>Image of this view (.png)</b>'
    + '<p class="small">Exactly what is on screen now, with the selection, path and filters, for a report.</p></div>'
    + `<div class="row nw">${downloads ? '<button class="btn sm pri" id="pngDl">Download</button>' : ''}`
    + '<button class="btn sm" id="pngCp">Copy</button></div></div>';
  const exportRow = ([k, [, , t, d]]) => `<div class="exp"><div><b>${t}</b><p class="small">${d}</p></div>`
    + `<div class="row nw">${downloads ? `<button class="btn sm pri" data-dl="${k}">Download</button>` : ''}`
    + `<button class="btn sm" data-cp="${k}">Copy</button></div></div>`;
  $('expList').innerHTML = png + Object.entries(EXPORTS).map(exportRow).join('');
  const text = (k) => { const d = EXPORTS[k][1](); return typeof d === 'string' ? d : JSON.stringify(d); };
  const get = (k) => {
    if (!$('expMask').checked) return text(k);
    const original = text(k), masked = withMaskedIds(() => text(k));
    sha256Hex(original).then((h) => step('masked export', { what: EXPORTS[k][0], unmasked_sha256: h, note: 'CPF/CNPJ mascarados nos campos de identificação; texto livre e anexos não revisados' }, cid));
    return masked;
  };
  $('expList').querySelectorAll('[data-dl]').forEach((b) => (b.onclick = async () => {
    const base = (meta.label || 'graph').replace(/\(sample\)/g, '').replace(/[^\w.-]+/g, '_').replace(/_+/g, '_').replace(/^_|_$/g, '').slice(0, 40) || 'graph';
    try { await downloads.save({ caseId: cid, filename: base + '_' + EXPORTS[b.dataset.dl][0], data: get(b.dataset.dl) }); b.textContent = 'Saved'; } catch (e) { b.textContent = 'Not saved'; }
  }));
  $('expList').querySelectorAll('[data-cp]').forEach((b) => (b.onclick = async () => {
    try {
      const t = get(b.dataset.cp);
      await navigator.clipboard.writeText(t);
      b.textContent = 'Copied';
      step('copied to clipboard', { what: EXPORTS[b.dataset.cp][0], bytes: new TextEncoder().encode(t).length, sha256: await sha256Hex(t) }, cid);
    } catch { b.textContent = 'Copy blocked'; }
  }));
  const base = () => (meta.label || 'graph').replace(/\(sample\)/g, '').replace(/[^\w.-]+/g, '_').replace(/_+/g, '_').replace(/^_|_$/g, '').slice(0, 40) || 'graph';
  if ($('pngDl')) $('pngDl').onclick = async (ev) => {
    const b = ev.currentTarget;
    // The UTC time in the name tells views apart; the saved file's SHA-256 goes into the case log.
    const stamp = new Date().toISOString().slice(0, 19).replace(/:/g, '-') + 'Z';
    try { await downloads.save({ caseId: cid, filename: base() + '_' + stamp + '.png', data: await snapshotPng() }); b.textContent = 'Saved'; }
    catch (e) { b.textContent = 'Not saved'; }
  };
  $('pngCp').onclick = async (ev) => {
    const b = ev.currentTarget;
    const png = snapshotPng();
    try {
      await navigator.clipboard.write([new ClipboardItem({ 'image/png': png })]); b.textContent = 'Copied';
      const data = await (await png).arrayBuffer();
      step('copied to clipboard', { what: 'image of the view (.png)', bytes: data.byteLength, sha256: await sha256Hex(data) }, cid);
    }
    catch { b.textContent = 'Copy blocked'; }
  };
  if (GV.native) { showCaseLog(); quesitoForm(); showSavedTraces(); }
  $('dExport').showModal();
};
$('expClose').onclick = (ev) => { ev.preventDefault(); $('dExport').close(); };

// ---------- autosave (this browser only) ----------
const DBN = 'graph-viewer', STORE = 'ws';
function idb() {
  return new Promise((res, rej) => {
    const r = indexedDB.open(DBN, 1);
    r.onupgradeneeded = () => r.result.createObjectStore(STORE);
    r.onsuccess = () => res(r.result);
    r.onerror = () => rej(r.error);
  });
}
// Keys: 'current' holds the list of tabs; 'tab:<id>' holds each tab's graph.
async function idbSet(v, key = 'current') {
  const db = await idb();
  return new Promise((res, rej) => {
    const tx = db.transaction(STORE, 'readwrite');
    if (v === undefined) tx.objectStore(STORE).delete(key); else tx.objectStore(STORE).put(v, key);
    tx.oncomplete = res;
    tx.onerror = () => rej(tx.error);
  });
}
async function idbGet(key = 'current') {
  const db = await idb();
  return new Promise((res, rej) => {
    const r = db.transaction(STORE, 'readonly').objectStore(STORE).get(key);
    r.onsuccess = () => res(r.result);
    r.onerror = () => rej(r.error);
  });
}
let saveT = 0;
function scheduleSave() {
  if (viewLocked) return;
  clearTimeout(saveT);
  saveT = setTimeout(async () => {
    if (!graph) return;
    if (fa2) { scheduleSave(); return; }
    try { // only the open tab can have changed; the others were saved when left
      await idbSet(tabSnapshot(), 'tab:' + tabs[tabIdx].id);
      await idbSet({ ids: tabs.map((t) => t.id), active: tabIdx, saved: Date.now() });
      $('saved').textContent = 'Saved';
    } catch (e) { $('saved').textContent = ''; }
  }, 1500);
}
async function restore() {
  try {
    const w = await idbGet();
    const all = w && w.ids ? await Promise.all(w.ids.map((id) => idbGet('tab:' + id)))
      : ((w && w.tabs) || [w]).map((t) => ({ ...t, id: tabId() })); // older versions kept every tab, or one graph, in 'current'
    const saved = all.filter((t) => t && t.g && t.g.n && t.g.n.length);
    if (!(w && w.ids) && !viewLocked) saved.forEach((t) => idbSet(t, 'tab:' + t.id).catch(() => {})); // moved to their own keys
    if (saved.length) {
      tabs = saved; tabIdx = Math.min(w.active || 0, saved.length - 1);
      showTab(tabs[tabIdx], 'session restored');
      $('saved').textContent = 'Restored your last session';
      return true;
    }
  } catch (e) { console.warn(e); }
  return false;
}

// Menus close when one of their items is chosen, or on a click elsewhere.
document.addEventListener('click', (ev) => {
  document.querySelectorAll('details.menu[open]').forEach((m) => { if (!m.contains(ev.target) || ev.target.closest('.pop button')) m.open = false; });
});
document.addEventListener('keydown', (ev) => { if (ev.key === 'Escape') document.querySelectorAll('details.menu[open]').forEach((m) => { m.open = false; }); });

// ---------- tabs: one graph each ----------
// The open tab's graph is the live one; the others wait as saved snapshots.
const tabId = () => 't' + Date.now().toString(36) + Math.random().toString(36).slice(2, 6);
let tabs = [{ id: tabId() }], tabIdx = 0;
const caseId = () => tabs[tabIdx].id; // a tab's id is its case's id
const tabSnapshot = () => ({ id: tabs[tabIdx].id, label: meta.label, format: meta.format, g: compactJson() });
// Keep the tab being left, in memory and on disk. Its comparison marks, trace
// and focus aren't part of the graph, so say they're gone.
function leaveTab() {
  tabs[tabIdx] = tabSnapshot();
  if (!viewLocked) idbSet(tabs[tabIdx], 'tab:' + tabs[tabIdx].id).catch(() => {});
  if (nodeChange.size || edgeChange.size || pathNodes || focusSet || flowSet) toast('The comparison, trace or focus on the tab you left was cleared');
}
function showTab(t, kind) {
  const g = t && t.g ? R.readJson(t.g) : { nodes: [], edges: [], types: {} };
  g.format = (t && t.format) || '';
  restoring = kind; try { merge(g, (t && t.label) || 'New graph', 'replace'); } finally { restoring = ''; }
  stopForce(); setLayoutButton('');
  $('empty').hidden = !!graph.order;
}
function switchTab(i) {
  if (i === tabIdx) return;
  leaveTab(); tabIdx = i;
  showTab(tabs[i], 'tab switched'); scheduleSave();
}
// Resolves when a slow step's results can go into the graph: once the tab of
// the case it started in is open, with no file loading and no dialog in use.
// False if that tab was closed.
const resultsWaiting = new Set(); // their cases, marked on the tabs
async function readyFor(id) {
  if (caseId() !== id) toast('Finished in another tab: the results are added when you open it');
  resultsWaiting.add(id); renderTabs();
  while (caseId() !== id || $('busy').classList.contains('on') || document.querySelector('dialog[open]:not(#dOsint)')) {
    if (!tabs.some((t) => t.id === id)) { toast('Its tab was closed, so this was not added to the graph. It is in the case log and the runs folder.'); break; }
    await new Promise((r) => setTimeout(r, 200));
  }
  resultsWaiting.delete(id); renderTabs();
  return caseId() === id;
}
function closeTab(i) {
  idbSet(undefined, 'tab:' + tabs[i].id).catch(() => {});
  delete runs[tabs[i].id]; store.set('runs', JSON.stringify(runs)); // its log stays on disk
  delete caseNos[tabs[i].id]; store.set('caseNos', JSON.stringify(caseNos));
  if (tabs.length === 1) { tabs = [{ id: tabId() }]; showTab(null, 'tab closed'); scheduleSave(); return; }
  tabs.splice(i, 1);
  if (i < tabIdx) tabIdx--;
  else if (i === tabIdx) { tabIdx = Math.min(i, tabs.length - 1); showTab(tabs[tabIdx], 'tab closed'); }
  renderTabs(); scheduleSave();
}
function renderTabs() {
  $('tabs').innerHTML = tabs.map((t, i) => {
    const label = (resultsWaiting.has(t.id) ? '● results waiting: ' : '') + ((i === tabIdx ? meta.label : t.label) || 'New graph');
    return `<span class="tab${i === tabIdx ? ' on' : ''}"><button class="btn sm${i === tabIdx ? ' pri' : ''}" data-tab="${i}" title="${esc(label)}">${esc(label.slice(0, 32))}</button><button class="btn sm" data-close="${i}" title="Close this tab">×</button></span>`;
  }).join('');
}
$('tabs').onclick = (ev) => {
  const b = ev.target.closest('button'); if (!b) return;
  if ($('busy').classList.contains('on')) { toast('Wait for the file to finish loading'); return; } // it loads into the open tab
  if (b.dataset.tab) switchTab(+b.dataset.tab);
  else if (b.dataset.close && b.dataset.armed) closeTab(+b.dataset.close);
  else if (b.dataset.close) { b.dataset.armed = '1'; b.textContent = 'Close?'; setTimeout(() => { b.dataset.armed = ''; b.textContent = '×'; }, 3000); }
};

// ---------- crawler ----------
let desktop = null, proc = null;
const store = { get: (k, d) => { try { return localStorage.getItem('gv.' + k) ?? d; } catch { return d; } }, set: (k, v) => { try { localStorage.setItem('gv.' + k, v); } catch {} } };
// The last crawl loaded into each case, for Continue, and each case's number.
let runs = {}; try { runs = JSON.parse(store.get('runs', '{}')); } catch {}
let caseNos = {}; try { caseNos = JSON.parse(store.get('caseNos', '{}')); } catch {}
const lastRun = () => runs[caseId()];
// Theme: the system's, or dark or light as picked; the choice is remembered.
function setTheme(t) {
  if (t) document.documentElement.dataset.theme = t; else delete document.documentElement.dataset.theme;
  store.set('theme', t);
  $('themeBtn').textContent = 'Theme: ' + ({ dark: 'Dark', light: 'Light' }[t] || 'Auto');
  $('themeBtn').title = `Theme: ${t || 'follows the system'}. Click to switch.`;
}
setTheme(store.get('theme', ''));
$('themeBtn').onclick = () => setTheme({ '': 'dark', dark: 'light' }[store.get('theme', '')] || '');
// Optimism and Celo can also be read from Blockscout, with no Etherscan key.
const blockscoutOn = () => $('cChain').value === 'eth' && ['optimism', 'celo'].includes($('cNet').value) && $('cEvmSrc').value === 'blockscout';
const crawlKey = () => {
  const chain = $('cChain').value; // Bitcoin takes no key
  return chain === 'btc' ? '' : (chain === 'tron' ? $('cTronKey') : blockscoutOn() ? $('cBsKey') : $('cKey')).value.trim();
};
function crawlArgs(dir) {
  const chain = $('cChain').value, A = [];
  const v = (id) => $(id).value.trim();
  if (chain === 'eth' && !blockscoutOn()) A.push('--api-key', v('cKey') ? '__KEY__' : 'YOUR_ETHERSCAN_KEY');
  else if (crawlKey()) A.push('--api-key', '__KEY__');
  const resume = $('cResume').checked && lastRun()?.chain === chain;
  // Continuing picks up every address the last run found but didn't expand,
  // and "Max addresses" counts new ones (the crawler's cap includes the old ones).
  if (resume) A.push('--resume-from-nodes', lastRun().nodes, '--resume-from-edges', lastRun().edges);
  if (resume && chain !== 'tron') A.push('--resume-unexpanded'); // Tron always continues every unexpanded address
  else A.push('--seed', v('cSeed') || 'SEED_ADDRESS');
  const maxA = (+v('cMax') || 150) + (resume ? lastRun().count || 0 : 0);
  A.push('--depth', v('cDepth') || '3', '--max-addresses', String(maxA), '--window-days', v('cWin') || '270', '--direction', $('cDir').value);
  if (v('cStart')) A.push('--start-date', v('cStart'));
  if (v('cAnchor')) A.push('--anchor-date', v('cAnchor'));
  if (v('cHub')) A.push('--hub-fanout-threshold', v('cHub'));
  A.push('--rate-sleep', v('cSleep') || (chain === 'eth' ? '0.35' : chain === 'tron' ? (v('cTronKey') ? '0.15' : '0.4') : '0.5'));
  if (chain === 'eth') {
    if ($('cNet').value !== 'ethereum') A.push('--network', $('cNet').value);
    if (blockscoutOn()) A.push('--source', 'blockscout');
    const t = v('cEvmTok').split(/[\s,]+/).filter(Boolean); if (t.length) A.push('--tokens', ...t);
    if ($('cInternal').checked) A.push('--internal');
  }
  if (chain === 'tron') {
    const t = v('cTronTok').split(/[\s,]+/).filter(Boolean); A.push('--tokens', ...(t.length ? t : ['none']));
    if (!$('cTrx').checked) A.push('--no-trx');
  }
  if (chain === 'btc' && $('cSrc').value !== 'blockstream') A.push('--api-base', btcSource($('cSrc').value));
  if (chain === 'btc' && $('cAnalyze').checked) A.push('--analyze');
  if ($('cLookup').checked) A.push('--lookup-labels');
  if (chain !== 'btc' && $('cIdent').checked) A.push('--identify-contracts');
  const ex = v('cExclude').split(/[\s,]+/).filter(Boolean); if (ex.length) A.push('--exclude', ...ex);
  if ($('cReuse').value) A.push('--reuse', $('cReuse').value);
  const pre = dir ? dir + '/' : '';
  A.push('--out', pre + chain + '_graph.csv', '--nodes-out', pre + chain + '_nodes_out.csv');
  if ($('cLabels').checked) A.push('--label-csv', pre + 'labels.csv');
  if (dir) {
    A.push('--audit', dir);
    const ts = stampSettings();
    if (ts.ots && !offline) A.push('--ots');
    if (ts.tsa && !offline) A.push('--tsa', ts.tsa);
  }
  return A;
}
const shq = (s) => (/^[\w./:@=~-]+$/.test(s) ? s : "'" + s.replace(/'/g, "'\\''") + "'");
function updateCmd() {
  const chain = $('cChain').value;
  $('cKeyRow').style.display = chain === 'eth' ? '' : 'none';
  $('cEvmSrcL').style.display = ['optimism', 'celo'].includes($('cNet').value) ? '' : 'none';
  for (const el of [$('cKeyL'), $('cRemember').parentNode]) el.style.display = blockscoutOn() ? 'none' : '';
  $('cBsKeyL').style.display = blockscoutOn() ? '' : 'none';
  $('cTronRow').style.display = chain === 'tron' ? '' : 'none';
  $('cSrcRow').style.display = chain === 'btc' ? '' : 'none';
  $('cOwnRow').hidden = !(chain === 'btc' && $('cSrc').value === 'own');
  $('cAnalyzeRow').style.display = chain === 'btc' ? '' : 'none';
  $('cIdentRow').style.display = chain === 'btc' ? 'none' : '';
  $('cResumeRow').style.display = lastRun()?.chain === chain ? '' : 'none';
  const resume = $('cResume').checked && lastRun()?.chain === chain; // the same case, so the same tab
  $('cAddRow').style.display = graph && graph.order && !resume ? '' : 'none';
  $('cLabelsRow').style.display = resume || $('cAdd').checked ? '' : 'none'; // a new tab has no labels to pass
  const args = crawlArgs(null).map((a) => (a === '__KEY__' ? (chain === 'tron' ? '"$TRONGRID_KEY"' : blockscoutOn() ? '"$BLOCKSCOUT_KEY"' : '"$ETHERSCAN_KEY"') : shq(a)));
  $('cCmd').textContent = 'graph-viewer ' + chain + ' ' + args.join(' ');
}
// Continue starts from the options of the crawl it continues, as its case log has
// them: with others it would not give the same graph. The depth can't change: what
// was expanded at the old limit is not expanded again.
async function resumeOptions() {
  const cid = caseId(), run = lastRun();
  $('cDepth').disabled = false;
  if (!$('cResume').checked || run?.chain !== $('cChain').value) return;
  const started = (await GV.app.CaseSteps(cid, ['crawl started']).catch(() => [])) || [];
  const args = started.find((e) => e.data.run_folder === run.dir)?.data.args;
  if (caseId() !== cid) return;
  if (!args) { toast("The case log doesn't have the last crawl's options. Check the network, tokens, depth and More options before continuing."); return; }
  const boxes = { cDepth: '--depth', cWin: '--window-days', cDir: '--direction', cStart: '--start-date', cAnchor: '--anchor-date', cHub: '--hub-fanout-threshold', cExclude: '--exclude' };
  if (run.chain === 'eth') Object.assign(boxes, { cNet: '--network', cEvmSrc: '--source', cEvmTok: '--tokens' });
  if (run.chain === 'tron') boxes.cTronTok = '--tokens';
  const leftOut = { cNet: 'ethereum', cEvmSrc: 'etherscan' }; // crawlArgs leaves these options out; the other boxes were empty
  for (const [id, option] of Object.entries(boxes)) {
    const values = args.slice(args.indexOf(option) + 1), end = values.findIndex((a) => a.startsWith('--'));
    $(id).value = args.includes(option) ? values.slice(0, end < 0 ? undefined : end).join(' ') : leftOut[id] || '';
  }
  if (run.chain === 'eth') $('cInternal').checked = args.includes('--internal');
  if (run.chain === 'tron') $('cTrx').checked = !args.includes('--no-trx');
  $('cDepth').disabled = true;
  updateCmd();
}
let panelCase = null; // the case the crawl panel was filled in for
function openCrawler(chain, seed) {
  if (blocked('crawl')) return;
  if (panelCase !== caseId()) { // another case's dates, exclusions and limits don't belong here
    const kept = ['cChain', 'cKey', 'cBsKey', 'cTronKey'].map((id) => [id, $(id).value]);
    $('dCrawl').querySelector('form').reset();
    for (const [id, value] of kept) $(id).value = value;
    panelCase = caseId();
  }
  if (chain) $('cChain').value = chain;
  if (seed) $('cSeed').value = seed;
  if (!$('cKey').value) $('cKey').value = store.get('ethKey', '');
  if (!$('cTronKey').value) $('cTronKey').value = store.get('tronKey', '');
  $('cNet').value = store.get('evmNet', 'ethereum');
  $('cSrc').value = store.get('btcSrc', 'blockstream'); $('cOwn').value = store.get('btcOwn', ''); $('cReuse').value = store.get('reuse', '');
  $('cSrc').onchange = () => { $('cOwnRow').hidden = $('cSrc').value !== 'own'; };
  $('cAnalyze').checked = store.get('btcAnalyze', '1') === '1';
  $('cLookup').checked = store.get('lookupLabels', '0') === '1';
  $('cIdent').checked = store.get('identContracts', '1') === '1';
  $('cRemember').checked = !!store.get('ethKey', '');
  $('cTronRemember').checked = !!store.get('tronKey', '');
  updateCmd(); resumeOptions();
  $('dCrawl').showModal();
}
$('crawlBtn').onclick = () => { const v = selected ? graph.getNodeAttribute(selected, 'd').label : null; openCrawler(v ? chainOf(v) : null, v && chainOf(v) ? v : null); };
$('dCrawl').addEventListener('input', updateCmd);
$('dCrawl').addEventListener('change', updateCmd);
['cResume', 'cChain'].forEach((id) => $(id).addEventListener('change', resumeOptions));
$('cCopy').onclick = async (ev) => {
  ev.preventDefault();
  try { await navigator.clipboard.writeText($('cCmd').textContent); ev.target.textContent = 'Copied'; }
  catch { ev.target.textContent = 'Copy blocked'; }
};
$('cCopyLabels').onclick = async (ev) => {
  ev.preventDefault();
  if (!graph) return;
  try { await navigator.clipboard.writeText(labelsCsv()); ev.target.textContent = 'Copied labels.csv'; }
  catch { ev.target.textContent = 'Copy blocked'; }
};
$('cClose').onclick = (ev) => { ev.preventDefault(); $('dCrawl').close(); };
let logTarget = 'cLog';
function log(t) { const l = $(logTarget); l.style.display = ''; l.textContent += t; if (l.textContent.length > 60000) l.textContent = l.textContent.slice(-50000); l.scrollTop = l.scrollHeight; }

// The crawlers are built into the app (Go). StartCrawl runs one in the
// background, streams its output as "crawl:log" events and ends with "crawl:done".
let crawlEnd = null;
if (GV.native) {
  // Events can arrive out of order, so chunks carry a number and "done" says
  // how many there were; the end waits until all of them are shown.
  let got = 0, pending = new Map(), doneMsg = null;
  const drain = () => {
    while (pending.has(got + 1)) { log(pending.get(got + 1)); pending.delete(++got); }
    if (doneMsg && got >= doneMsg.logs) { const d = doneMsg; doneMsg = null; got = 0; pending = new Map(); if (crawlEnd) crawlEnd(d); }
  };
  GV.on('crawl:log', (c) => { pending.set(c.seq, c.text); drain(); });
  GV.on('crawl:done', (d) => {
    doneMsg = d; drain();
    setTimeout(() => { if (doneMsg === d) { for (const k of [...pending.keys()].sort((a, b) => a - b)) log(pending.get(k)); got = d.logs; pending = new Map(); drain(); } }, 2000);
  });
}
async function runCrawler() {
  const chain = $('cChain').value;
  const resume = $('cResume').checked && lastRun()?.chain === chain;
  const seed = $('cSeed').value.trim();
  if (!seed && !resume) { $('cSeed').focus(); toast('Enter a seed address or transaction'); return; }
  if (chain === 'btc' && $('cSrc').value === 'own' && !$('cOwn').value.trim()) { $('cOwn').focus(); toast("Enter your server's address"); return; }
  if (offline && !(chain === 'btc' && $('cSrc').value === 'own')) {
    toast(chain === 'btc'
      ? 'Offline: choose "Your own server" as the Bitcoin data source, or go online'
      : 'Offline: Etherscan and TronGrid are online services. Go online to crawl ' + (chain === 'eth' ? 'Ethereum' : 'Tron'));
    return;
  }
  if (!resume) {
    const seeds = {
      eth: [/^0x[0-9a-fA-F]{40}$/, 'That is not an EVM address (0x followed by 40 hex characters)'],
      tron: [/^T[1-9A-HJ-NP-Za-km-z]{33}$/, 'That is not a Tron address (T followed by 33 characters)'],
      btc: [/^([13][1-9A-HJ-NP-Za-km-z]{25,34}|(bc1|tb1)[02-9ac-hj-np-z]{8,87}|[0-9a-fA-F]{64})$/, 'That is not a Bitcoin address or transaction hash'],
    };
    const [pattern, problem] = seeds[chain] || seeds.btc;
    if (!pattern.test(seed)) { $('cSeed').focus(); toast(problem); return; }
  }
  for (const id of ['cStart', 'cAnchor']) if ($(id).value.trim() && !/^\d{4}-\d{2}-\d{2}$/.test($(id).value.trim())) { $(id).focus(); toast('Write dates as YYYY-MM-DD'); return; }
  const key = crawlKey();
  if (chain === 'eth' && !key && !blockscoutOn()) { $('cKey').focus(); toast('The Ethereum crawler needs an Etherscan API key'); return; }
  if (chain === 'eth' && !blockscoutOn()) store.set('ethKey', $('cRemember').checked ? key : '');
  if (chain === 'tron') store.set('tronKey', $('cTronRemember').checked ? key : '');
  store.set('evmNet', $('cNet').value);
  store.set('btcSrc', $('cSrc').value); store.set('btcOwn', $('cOwn').value.trim()); store.set('reuse', $('cReuse').value);
  store.set('btcAnalyze', $('cAnalyze').checked ? '1' : '0');
  store.set('lookupLabels', $('cLookup').checked ? '1' : '0');
  store.set('identContracts', $('cIdent').checked ? '1' : '0');
  $('cLog').textContent = '';
  // A crawl for a tab of its own opens it now, so that its log, labels and results never touch this case.
  if (!resume && !$('cAdd').checked && graph && graph.order) merge({ nodes: [], edges: [] }, 'New graph', 'replace');
  const cid = panelCase = caseId();
  const setRun = (on) => { $('cRun').textContent = on ? 'Stop' : 'Run crawler'; $('cRun').classList.toggle('danger', on); };
  try {
    const dir = await GV.app.NewRunDir(chain);
    if ($('cLabels').checked) await GV.app.WriteTextFile(dir + '/labels.csv', graph && graph.order ? labelsCsv() : 'address,label\n');
    const args = crawlArgs(dir);
    // Each link remembers its chain; Follow bridge uses it.
    const network = chain === 'eth' ? $('cNet').value : chain === 'tron' ? 'tron' : 'bitcoin';
    step('crawl started', { chain, run_folder: dir, args: args.map((a) => (a === '__KEY__' ? '***' : a)) }, cid);
    log('$ graph-viewer ' + chain + ' ' + args.map((a) => (a === '__KEY__' ? '***' : shq(a))).join(' ') + '\n\n');
    setRun(true); proc = true;
    crawlEnd = async (d) => {
      crawlEnd = null; proc = null; setRun(false);
      const edges = d.edges, nodes = d.nodes;
      log('\n' + (d.stopped ? 'Stopped.' : d.error ? 'Failed: ' + d.error : 'Finished.') + (d.have ? ' Loading the results…\n' : ' No output file was written.\n'));
      const end = { chain, run_folder: dir, audit_log: dir + '/audit.jsonl', audit_final_hash: d.audit || '', stopped: !!d.stopped, error: d.error || '' };
      const notLoaded = (why) => step('crawl ended', { ...end, not_loaded: why }, cid);
      if (!d.have) { notLoaded('no output'); return; }
      const run = { chain, nodes, edges, dir, audit: d.audit || '' };
      const files = [];
      for (const f of [edges, nodes]) {
        let text = ''; try { text = await GV.app.ReadTextFile(f); } catch { continue; }
        const rows = R.parseCsv(text); if (rows.length) files.push({ name: f.split('/').pop(), rows, map: R.guessMapping(rows[0], f), network });
      }
      run.count = files[1] ? files[1].rows.length - 1 : 0;
      const g = R.readCsvs(files);
      if (!g.nodes.length) { log('The crawl found no transactions in the time window.\n'); notLoaded('no transactions'); return; }
      $('dCrawl').close();
      if (!await readyFor(cid)) { notLoaded('tab closed'); return; }
      loadedFrom.folders.push(dir);
      fileSteps.push(['crawl loaded', end]);
      merge(g, chain.toUpperCase() + ' crawl', 'add');
      runs[caseId()] = run; store.set('runs', JSON.stringify(runs));
      if (d.error) toast(`The crawl failed before the end: ${d.error}. What it found is loaded; tick "Continue the last crawl" to go on.`, 15000);
    };
    await GV.app.StartCrawl(chain, args, key);
  } catch (e) { log('\n' + (e.message || e) + '\n'); setRun(false); proc = null; crawlEnd = null; }
}
$('cRun').onclick = (ev) => { ev.preventDefault(); if (proc) { GV.app.StopCrawl(); log('\nStopping, saving what was found so far…\n'); } else runCrawler(); };
$('cShow').onclick = async (ev) => {
  ev.preventDefault();
  GV.app.ShowInFolder(lastRun()?.edges || '').catch((e) => toast(e.message || e));
};
$('crawl2').onclick = () => openCrawler(null, null);

// Audit section of the Export dialog: this session's case log and the last
// crawl's audit log, each with its final hash and a check.
// Timestamp and report settings, kept between sessions. The case number is the tab's own.
function stampSettings(id = caseId()) {
  return { ots: store.get('stampOts', '1') === '1', tsa: store.get('tsaUrl', ''), caseNo: caseNos[id] || '', examiner: store.get('examiner', ''), org: store.get('org', '') };
}

async function showCaseLog() {
  const cid = caseId();
  const box = document.createElement('div'); box.className = 'audit';
  $('expList').prepend(box);
  // Only this box's fields: the dialog may be open again, on another tab, when an answer comes.
  const own = (id) => box.querySelector('#' + id);
  const run = lastRun();
  let info; try { info = await GV.app.CaseLog(cid); } catch (e) { box.textContent = 'Case log unavailable: ' + (e.message || e); return; }
  const ts = stampSettings(cid);
  const row = (title, sub, path, hash, id) => `<div class="exp"><div style="min-width:0;flex:1"><b>${title}</b><p class="small">${sub}</p>
      <p class="small hash" title="Final hash: write it in your case notes; it pins the log as it is now">${esc(hash)}</p>
      <p class="small path">${esc(path)}</p><p class="small" id="${id}V"></p></div>
    <div class="row nw wrap"><button class="btn sm" id="${id}F" type="button">Show</button
      ><button class="btn sm" id="${id}C" type="button"
        title="Re-check the log, its kept responses, files and timestamps; completes pending OpenTimestamps proofs">Verify</button
      ><button class="btn sm" id="${id}T" type="button" title="Timestamp the log's latest entry (and so everything before it)">Timestamp</button
      ><button class="btn sm" id="${id}R" type="button"
        title="Chain-of-custody report in Portuguese (CPP art. 158-B), to print or save as PDF">Report</button></div></div>`;
  box.innerHTML = `<div class="exp"><div style="min-width:0;flex:1"><b>Finish case</b>
      <p class="small">Writes the chain-of-custody report, then the case package (this graph, its case log and
        the runs it refers to), timestamped with the settings below. One step in the case log.
        The mask above doesn't apply: CPF/CNPJ go in full.</p>
      <p class="small" id="fiFiles"></p><p class="small" id="fiV"></p></div>
      <div class="row nw"><button class="btn sm" id="fiAdd" type="button" title="Pick the files you imported: those whose SHA-256 is in the case log go into the package">Add imported files…</button
        ><input type="file" id="fiPick" multiple hidden><button class="btn sm pri" id="fiGo" type="button">Finish case</button></div></div>
    <details class="stampcfg"><summary>Timestamps and report settings</summary>
      <label class="chk"><input type="checkbox" id="sOts" ${ts.ots ? 'checked' : ''}> OpenTimestamps (free, anchored in Bitcoin after a few hours)</label>
      <label>RFC 3161 timestamp authority <input id="sTsa" placeholder="your ICP-Brasil ACT's URL, or freetsa to test" value="${esc(ts.tsa)}"></label>
      <p class="small">In Brazil, timestamps from an ACT accredited by ICP-Brasil have full legal standing.
        FreeTSA is free but not accredited. If your ACT needs a login, start the app with GV_TSA_USER and
        GV_TSA_PASSWORD set. New crawls are timestamped automatically with these settings.</p>
      <label>Case number <input id="sCase" value="${esc(ts.caseNo)}"></label>
      <label>Examiner <input id="sExam" value="${esc(ts.examiner)}"></label>
      <label>Organisation <input id="sOrg" value="${esc(ts.org)}"></label>
    </details>`
    + '<details class="stampcfg"><summary>Advanced: each step on its own</summary>'
    + row('Case log of this tab',
      `${fmt(info.entries)} entries this session: files opened and exported with their SHA-256, crawls, edits and traced paths.`
        + ' Each step is hash-chained to the one before it, and each session to the last. Verify and Report cover every session.',
      info.path, info.head, 'cl')
    + (run ? row('Audit log of the last crawl',
      'Every API call with the hash of its raw response (kept in evidence/), every line the crawler printed,'
        + ' the hash of each output file, and its timestamps.',
      run.dir + '/audit.jsonl', run.audit || '', 'al') : '')
    + `<div class="exp"><div style="min-width:0;flex:1"><b>Case package (.zip)</b>
      <p class="small">One file to hand to a colleague or attach to the case: this graph, a picture of the view,
        this tab's case log from every session and every crawl, OSINT and watch run it refers to, with their kept API responses
        and timestamps. A package log lists the SHA-256 of every file and is timestamped too. Opening it with
        <code>graph-viewer --view-only FILE.zip</code> checks everything and shows the graph locked;
        <code>graph-viewer verify FILE.zip</code> checks it in a terminal.</p><p class="small" id="pkV"></p></div>
      <div class="row nw"><button class="btn sm" id="pkMake">Make package</button
        ><button class="btn sm" id="pkShow" hidden>Show in folder</button></div></div></details>`;
  const save = () => {
    store.set('stampOts', own('sOts').checked ? '1' : '');
    store.set('tsaUrl', own('sTsa').value.trim());
    caseNos[cid] = own('sCase').value.trim(); store.set('caseNos', JSON.stringify(caseNos));
    store.set('examiner', own('sExam').value.trim());
    store.set('org', own('sOrg').value.trim());
  };
  ['sOts', 'sTsa', 'sCase', 'sExam', 'sOrg'].forEach((k) => (own(k).onchange = save));
  const say = (id, cls, text) => { const o = own(id + 'V'); o.className = 'small ' + cls; o.textContent = text; };
  const verify = async (path, id) => {
    say(id, '', 'Checking (and completing pending timestamps)…');
    try {
      const r = await GV.app.VerifyLog(path, !offline);
      const bad = r.problems && r.problems.length;
      const tss = (r.timestamps || []).map((t) => `${t.kind}: ${t.problem || t.status}`).join(' · ');
      const result = bad
        ? `FAILED: ${r.problems.length} problem(s). ${r.problems.slice(0, 3).map((p) => 'Line ' + p.line + ': ' + p.what).join(' · ')}`
        : `Intact: ${fmt(r.entries)} entries, ${fmt(r.evidence_checked)} kept responses and ${fmt(r.files_checked)} files re-hashed.`
          + ` Final hash ${r.head.slice(0, 16)}…`;
      say(id, bad ? 'bad' : 'good', result + (tss ? ' Timestamps: ' + tss : ' No timestamps yet.'));
      step('audit log verified', { path, ok: !bad, entries: r.entries, final_hash: r.head, timestamps: (r.timestamps || []).length }, cid);
    } catch (e) { say(id, 'bad', String(e.message || e)); }
  };
  const stamp = async (path, id) => {
    save(); const s = stampSettings(cid);
    if (offline) { say(id, 'bad', 'Offline: timestamps need the internet. Go online, then press Timestamp.'); return; }
    if (!s.ots && !s.tsa) { say(id, 'bad', 'Choose OpenTimestamps or a timestamp authority in the settings above.'); return; }
    say(id, '', 'Getting timestamps…');
    try {
      const r = await GV.app.StampLog(path, s.ots, s.tsa);
      const parts = [];
      if (r.ots_file) parts.push(`OpenTimestamps sent to ${r.calendars} calendars (complete in a few hours; press Verify then)`);
      if (r.ots_error) parts.push('OpenTimestamps failed: ' + r.ots_error);
      if (r.tsr_file) parts.push(`RFC 3161 timestamp ${r.tsr_time} from ${r.tsa}`);
      if (r.tsa_error) parts.push('RFC 3161 failed: ' + r.tsa_error);
      say(id, r.ots_error || r.tsa_error ? 'bad' : 'good', `Entry ${r.seq} (${r.hash.slice(0, 16)}…) timestamped. ` + parts.join(' · '));
      step('timestamp requested', { path, entry: r.seq, hash: r.hash, ots: r.ots_file || '', tsa: s.tsa, tsa_time: r.tsr_time || '' }, cid);
    } catch (e) { say(id, 'bad', String(e.message || e)); }
  };
  // The case report's exchange and sanctions sections come from the graph as it is at the click.
  const makeReport = async (path) => {
    const s = stampSettings(cid);
    if (path === info.case && graph) {
      const contacts = exchangeContacts(), sanctioned = await sanctionsCheck();
      await GV.app.LogStep(cid, 'exchange contacts', contacts);
      await GV.app.LogStep(cid, 'sanctions check', sanctioned);
    }
    return GV.app.MakeReport(path, { Number: s.caseNo, Examiner: s.examiner, Org: s.org, Notes: '' }, !offline);
  };
  const report = async (path, id) => {
    save();
    say(id, '', 'Writing the report…');
    try {
      const r = await makeReport(path);
      say(id, r.ok ? 'good' : 'bad', `Report written: ${r.path} (SHA-256 ${r.sha256.slice(0, 16)}…)` + (r.ok ? '' : ` — the log has ${r.problems} problem(s), listed in the report`));
      step('report written', { path: r.path, sha256: r.sha256, log: path }, cid);
    } catch (e) { say(id, 'bad', String(e.message || e)); }
  };
  // Only a file's name and SHA-256 are kept on import, so the originals are
  // picked again here; those the case log holds go into the package.
  const opened = new Map(((await GV.app.CaseSteps(cid, ['file opened']).catch(() => [])) || []).filter((e) => e.data.sha256).map((e) => [e.data.sha256, e.data.name]));
  const originals = new Map(); // SHA-256 -> base64
  const showOriginals = (wrong) => {
    const missing = [...opened].filter(([h]) => !originals.has(h)).map(([, name]) => name);
    own('fiFiles').textContent = `Imported files in the package: ${originals.size} of ${opened.size}.`
      + (missing.length ? ' Not included: ' + missing.join(', ') + '.' : '')
      + (wrong.length ? ' Not a file of this case: ' + wrong.join(', ') + '.' : '');
  };
  // One at a time: a package made while files are read would miss them.
  const busy = (on) => ['fiAdd', 'fiGo', 'pkMake'].forEach((id) => { own(id).disabled = on; });
  own('fiAdd').hidden = !opened.size;
  if (opened.size) showOriginals([]);
  own('fiAdd').onclick = () => own('fiPick').click();
  own('fiPick').onchange = async () => {
    const wrong = [];
    busy(true); say('fi', '', 'Reading the files…');
    try {
      for (const f of own('fiPick').files) {
        const buf = await f.arrayBuffer(), sha256 = await sha256Hex(buf);
        if (opened.has(sha256)) originals.set(sha256, await GV.toB64(new Uint8Array(buf))); else wrong.push(f.name);
      }
      say('fi', '', '');
    } catch (e) { say('fi', 'bad', 'A file could not be read: ' + (e.message || e)); }
    own('fiPick').value = ''; // so the same file can be picked again
    showOriginals(wrong);
    busy(false);
  };
  // The graph and its picture as they are at the click, before anything is awaited.
  const view = () => ({ name: meta.label, graph: JSON.stringify(compactJson()), image: (async () => GV.toB64(await snapshotPng()))().catch(() => '') });
  const pack = async (id, v) => {
    const s = stampSettings(cid);
    say(id, '', 'Packaging' + (s.ots || s.tsa ? ' and timestamping' : '') + '…');
    try {
      const r = await GV.app.MakePackage({
        name: s.caseNo || v.name || 'case', graph: v.graph, image: await v.image, examiner: s.examiner,
        ots: s.ots && !offline, tsa: offline ? '' : s.tsa, case: cid, files: [...originals.values()],
      });
      let msg = `Written: ${r.path} · ${fmt(r.files)} files, ${r.folders.length} run folder(s) · SHA-256 ${r.sha256.slice(0, 16)}…`;
      if (r.stamped) msg += ' · timestamped';
      if (r.stamp_error) msg += ' · timestamp failed: ' + r.stamp_error;
      if (r.skipped && r.skipped.length) msg += ` · ${r.skipped.length} folder(s) no longer exist and were left out`;
      say(id, r.stamp_error ? 'bad' : 'good', msg);
      own('pkShow').hidden = false; own('pkShow').onclick = () => GV.app.ShowInFolder(r.path);
    } catch (e) { say(id, 'bad', String(e.message || e)); }
  };
  own('pkMake').onclick = async () => { save(); busy(true); await pack('pk', view()); busy(false); };
  // The package's own log is timestamped and lists the SHA-256 of every file
  // in it, the report and the case log included, so one timestamp covers all.
  // A log with problems stops after the report; a second click packages it anyway.
  own('fiGo').onclick = async () => {
    const b = own('fiGo'), anyway = b.dataset.armed, v = view();
    save(); const s = stampSettings(cid);
    busy(true); b.dataset.armed = ''; say('fi', '', 'Writing the report…');
    try {
      const r = await makeReport(info.case);
      if (r.problems && !anyway) {
        say('fi', 'bad', `O registro tem ${r.problems} problemas: veja o relatório. Clique de novo para empacotar assim mesmo.`);
        b.dataset.armed = '1';
      } else {
        const logged = await step('case finished', { report: r.path, report_sha256: r.sha256, log_problems: r.problems || 0,
          timestamps: offline ? [] : [s.ots && 'OpenTimestamps', s.tsa].filter(Boolean) }, cid);
        if (logged) await pack('fi', v);
        else say('fi', 'bad', 'Not packaged: the case log did not take the "case finished" step. The report is at ' + r.path);
      }
    } catch (e) { say('fi', 'bad', String(e.message || e)); }
    busy(false);
  };
  const wire = (id, file, dir) => {
    own(id + 'F').onclick = () => GV.app.ShowInFolder(file);
    own(id + 'C').onclick = () => verify(dir, id);
    own(id + 'T').onclick = () => stamp(file, id); // the open segment
    own(id + 'R').onclick = () => report(dir, id);
  };
  wire('cl', info.path, info.case);
  if (run) wire('al', run.dir + '/audit.jsonl', run.dir);
}

$('viewBtn').onclick = () => setViewOnly(!viewOnly);
// Remembered: logged once the last session is back, since restored tabs replace the first one.
if (store.get('viewOnly', '') === '1') setViewOnly(true, false, true);

// Launched with --view-only and/or a file: lock, then open the file. The app
// has already read the file and logged its SHA-256.
// Returns true when it opened a file, so the last session isn't restored.
async function applyStartup() {
  let o; try { o = await GV.app.StartupOptions(caseId()); } catch { return false; }
  if (o.viewOnly) setViewOnly(true, true);
  if (o.error) { toast('Could not open the file: ' + o.error); return false; }
  if (o.package) showPackageCheck(o.package);
  if (!o.file) return false;
  const bin = atob(o.file.data), buf = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) buf[i] = bin.charCodeAt(i);
  startupImport = true;
  try {
    const items = await readPicked([new File([buf], o.file.name)], true);
    if (items.length === 1 && items[0].kind === 'graph') {
      const g = await parseFiles([{ name: items[0].name, buf: items[0].buf }], items[0].name);
      merge(g, items[0].name, 'replace');
      startupImport = false;
    }
    else { pending = items; showImport(); }
  } catch (e) { startupImport = false; fail(e); }
  return true;
}

async function initCapabilities() {
  if (!GV.native) return false;
  const opened = applyStartup();
  downloads = { save: GV.save };
  GV.app.RunsDir().then((d) => { $('cRunsDir').textContent = d; }).catch(() => {});
  return opened;
}
