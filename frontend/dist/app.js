{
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
let meta = { label: '', format: '', types: {} };
let typeColors = new Map(), typeInfo = new Map();
let hiddenTypes = new Set(), hiddenNodes = new Set();
let selected = null, selectedEdge = null, hovered = null, focusSet = null, activeDeg = 0, labelSet = null;
// linkShown: whether a single link passes the amount and date filters.
let linkShown = () => true;
// The crawlers mark tokens that copy an official name from another contract.
const isFake = (unit) => /NOT THE OFFICIAL/i.test(unit);
const minByUnit = new Map(); // unit -> the amount filter's minimum for links in it
let hiddenEdges = new Set(), parallel = new Map(), flow = { amt: false, lo: 0, hi: 0, t0: NaN, t1: NaN };
let pathNodes = null, pathEdges = null, pathFrom = null, pathEnds = [];
let bundles = new Map(), leavesOf = new Map(), expandedHubs = new Set(), forcedHubs = new Set();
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
    ? { dark, label: '#e9ecef', edge: '#8c9baa70', edgeHi: '#ffd84ae6', dim: '#2a313a', acc: '#ffd84a', edgeSel: '#ffd84a' }
    : { dark, label: '#101418', edge: '#5a697890', edgeHi: '#c48a00f2', dim: '#e3e6ea', acc: '#e0a100', edgeSel: '#c48a00' };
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
  };
}
const refresh = () => { readView(); if (renderer) renderer.refresh({ skipIndexation: true }); };
readView();
function busy(text) { const b = $('busy'); b.textContent = text || ''; b.classList.toggle('on', !!text); }
function toast(text) { const t = $('toast'); t.textContent = text; t.classList.add('on'); clearTimeout(toast.t); toast.t = setTimeout(() => t.classList.remove('on'), 2800); }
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
function fail(e) { console.error(e); busy(''); toast(e.message || String(e)); }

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
  // The side panel narrows the stage without a window resize; keep sigma's canvases
  // (including its invisible mouse layer) the size of the stage, or they cover the panel.
  new ResizeObserver(() => { if (renderer) { renderer.resize(); renderer.refresh(); } }).observe($('sigma'));
}

function tuneRenderer() {
  const big = graph.order > 15000 || graph.size > 30000;
  renderer.setSetting('defaultEdgeType', big ? 'line' : 'arrow');
  renderer.setSetting('labelDensity', big ? 0.35 : 0.8);
  renderer.setSetting('labelRenderedSizeThreshold', big ? 7 : graph.order < 400 ? 0 : 5);
  renderer.setSetting('hideEdgesOnMove', big);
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
function setViewOnly(on, locked) {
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
  if (was !== on && !locked) step('view only', { on });
}
let restoring = false;
function step(kind, data) { if (GV.native) GV.app.LogStep(kind, data || {}).catch(() => {}); }
async function sha256Hex(data) {
  try {
    const buf = typeof data === 'string' ? new TextEncoder().encode(data) : data;
    const h = await crypto.subtle.digest('SHA-256', buf);
    return [...new Uint8Array(h)].map((b) => b.toString(16).padStart(2, '0')).join('');
  } catch { return ''; }
}
const nodeLabel = (k) => (graph && graph.hasNode(k) ? graph.getNodeAttribute(k, 'd').label : k);

function merge(g, label, mode) {
  stopForce();
  ensureGraph();
  const replace = mode === 'replace' || graph.order === 0;
  if (replace) {
    graph.clear(); undoStack = []; $('undo').disabled = true; typeColors = new Map(); hiddenTypes = new Set();
    selected = selectedEdge = hovered = null; focusSet = null; pathNodes = pathEdges = null; pathFrom = null; expandedHubs = new Set(); forcedHubs = new Set(); closeDetails();
    meta = { label, format: g.format || '', types: { ...(g.types || {}) } };
  } else {
    meta.label = meta.label + ' + ' + label; Object.assign(meta.types, g.types || {});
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
    graph.addEdge(s, t, { label: link.label || '', size: 1, p: props, note: note ? note[1] : undefined, tx: link.tx });
  }
  const nl = applyLabels(g.labels || [], g.txLabels || []);
  step(restoring ? 'session restored' : 'graph loaded', {
    source: label || '', format: g.format || '', mode: replace ? 'replace' : 'add',
    entities_read: g.nodes.length, links_read: (g.edges || []).length, labels_applied: nl || 0,
    entities_now: graph.order, links_now: graph.size,
  });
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
  $('empty').style.display = graph.order ? 'none' : '';
  busy('');
  if (!replace) toast(`Added ${fmt(added.length)} new entities${nl ? `, labelled ${fmt(nl)}` : ''}`);
  else if (nl) toast(`Labelled ${fmt(nl)} entities or links`);
  scheduleSave();
}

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
function groupParallel() {
  const groups = new Map();
  graph.forEachEdge((e, a, s, t) => {
    const k = s + '\u0000' + t;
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
  graph.updateEachEdgeAttributes((e, a) => {
    const g = lead.get(e);
    a.pn = g && g.n ? g.n : 0; a.plabel = g && g.plabel ? g.plabel : undefined; a.pdup = g && g.dup ? g.dup : undefined;
    return a;
  }, { attributes: ['pn', 'plabel', 'pdup'] });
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
  graph.updateEachEdgeAttributes((e, a) => {
    const v = a.pdup ? NaN : amtOf(e, a);
    const [L0, L1] = range.get(a.unit) || [0, 0];
    a.w = v > 0 && L1 > L0 ? 0.7 + 5.3 * ((Math.log(v) - L0) / (L1 - L0)) : v > 0 ? 2 : 0;
    return a;
  }, { attributes: ['w'] });
}

// Amount and date carried by each link, read from its value and properties.
// Text like "1.5 BTC" or "200 USDC.e" (Maltego links); crawled links carry the number itself.
const AMT = /^\s*(-?\d+(?:\.\d+)?(?:e-?\d+)?)\s*([A-Za-z][\w.]{0,11})?\s*$/;
function parseAmt(v) {
  const m = String(v ?? '').replace(/,/g, '').match(AMT);
  return m ? parseFloat(m[1]) : NaN;
}
// The unit after an amount, such as ETH in "1.5 ETH"; '' when there is none.
function amtUnit(v) {
  const m = String(v ?? '').replace(/,/g, '').match(AMT);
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
  graph.updateEachEdgeAttributes((e, a) => {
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
    // Each transaction's own time, sorted, so a trace can pick the one that moved the money.
    const times = a.tx ? Object.values(a.tx.rows).map((x) => parseTime(x[2])).filter((t) => !isNaN(t)) : [];
    a.times = times.length ? times.sort((x, y) => x - y) : null;
    if (!isNaN(a.t0)) { t0 = Math.min(t0, a.t0); t1 = Math.max(t1, a.t1); }
    return a;
  }, { attributes: ['amt', 'unit', 't0', 't1', 'times'] });
  // Amounts with no unit (often Maltego links) in a graph with just one unit,
  // say BTC, are in that unit: one minimum and one width scale for both.
  const named = [...units].filter(Boolean);
  if (named.length === 1 && units.has('')) {
    graph.forEachEdge((e, a) => { if (a.amt > 0 && !a.unit) a.unit = named[0]; });
    units.delete('');
  }
  $('noFakeL').hidden = ![...units].some(isFake);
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
  const day = (t) => new Date(t).toISOString().slice(0, 10);
  $('dateFilter').hidden = isNaN(flow.t0);
  if (isNaN(flow.t0)) { $('dFrom').value = $('dTo').value = ''; }
  else {
    $('dFrom').min = $('dTo').min = day(flow.t0); $('dFrom').max = $('dTo').max = day(flow.t1);
    // A range kept from an earlier graph that misses this one entirely would
    // hide everything: start again from the full range.
    const f = Date.parse($('dFrom').value), t = Date.parse($('dTo').value) + 864e5;
    if (!hadDates || !$('dFrom').value || f > flow.t1 || t < flow.t0) { $('dFrom').value = day(flow.t0); $('dTo').value = day(flow.t1); }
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
  $('stats').innerHTML = graph && graph.order
    ? `<b>${esc(meta.label)}</b> · ${fmt(graph.order)} entities · ${fmt(graph.size)} links · ${types} type${types === 1 ? '' : 's'}`
    : 'Empty graph: add entities, import a CSV or run a crawler';
  $('legend').textContent = (meta.format || '') + (graph && hiddenNodes.size ? ` · showing ${fmt(graph.order - hiddenNodes.size)} of ${fmt(graph.order)} entities` : '');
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
  const r = { ...a };
  const bn = bundles.get(k);
  if (bn) { r.label = (a.label || '') + '  +' + fmt(bn); r.size = a.size + 2; }
  if (pathNodes) {
    if (pathNodes.has(k)) { r.forceLabel = true; r.zIndex = 2; r.highlighted = k === selected || k === hovered; if (k === pathEnds[0] || k === pathEnds[1]) r.color = T.acc; }
    else { r.color = T.dim; r.label = ''; r.zIndex = 0; }
    return r;
  }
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
  const [s, t] = graph.extremities(k);
  if (hiddenNodes.has(s) || hiddenNodes.has(t) || hiddenEdges.has(a.pdup || k)) return { ...a, hidden: true };
  const mode = view.mode;
  if (pathEdges) {
    if (pathEdges.has(k)) return { ...a, color: T.acc, size: 3.5, zIndex: 2, label: mode === 'off' ? '' : a.dlabel === 'link' ? '' : a.dlabel };
    if (graph.size > 3000 || a.pdup) return { ...a, hidden: true };
    return { ...a, color: T.dim, label: '' };
  }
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
  return { ...a, color: a.note ? T.edgeHi : T.edge, size: a.note ? 2 : a.size, label: mode === 'always' || (a.note && mode !== 'off') ? lab : '' };
}

function setFocus() {
  if (!renderer) return;
  const active = hovered || selected;
  activeDeg = active && graph.hasNode(active) ? graph.degree(active) : 0;
  if (!active || !graph.hasNode(active)) focusSet = null;
  else { focusSet = new Set(graph.neighbors(active)); focusSet.add(active); if (selected) focusSet.add(selected); }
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
  renderer.on('enterNode', ({ node }) => { if (dragging) return; hovered = node; $('sigma').style.cursor = 'pointer'; setFocus(); });
  renderer.on('leaveNode', () => { if (dragging) return; hovered = null; $('sigma').style.cursor = ''; setFocus(); });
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
  renderer.on('downNode', ({ node }) => { dragging = node; dragMoved = false; const a = graph.getNodeAttributes(node); dragging0 = [a.x, a.y]; });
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
function applyFilters() {
  if (!graph) return;
  const minDeg = +$('minDeg').value, notes = $('onlyNotes').checked, leaves = $('hideLeaves').checked;
  hiddenNodes = new Set(); hiddenEdges = new Set(); linkShown = () => true;
  const minOf = (a) => minByUnit.get(a.unit) || 0, anyMin = [...minByUnit.values()].some((v) => v > 0);
  const day0 = $('dateFilter').hidden ? NaN : Date.parse($('dFrom').value), day1 = $('dateFilter').hidden ? NaN : Date.parse($('dTo').value) + 864e5;
  const dayStart = (t) => Date.parse(new Date(t).toISOString().slice(0, 10));
  const dates = !isNaN(flow.t0) && ((!isNaN(day0) && day0 > dayStart(flow.t0)) || (!isNaN(day1) && day1 < dayStart(flow.t1) + 864e5));
  const noFake = $('noFake').checked;
  if (anyMin || dates || noFake) {
    const ok = (a) => !(noFake && isFake(a.unit)) && (isNaN(a.amt) || a.amt >= minOf(a)) && (!dates || isNaN(a.t0) || ((isNaN(day1) || a.t0 < day1) && (isNaN(day0) || a.t1 >= day0)));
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
  if (selected && hiddenNodes.has(selected)) { selected = null; closeDetails(); }
  setFocus(); stats();
}
['onlyNotes', 'hideLeaves', 'noFake', 'dFrom', 'dTo', 'bundleAuto'].forEach((id) => $(id).addEventListener('change', applyFilters));
let amtT = 0;
$('minAmt').addEventListener('input', () => {
  minByUnit.set($('amtUnit').value, parseFloat($('minAmt').value) || 0);
  clearTimeout(amtT); amtT = setTimeout(applyFilters, 250);
});
$('amtUnit').addEventListener('change', () => { $('minAmt').value = minByUnit.get($('amtUnit').value) || ''; });
$('dReset').onclick = () => { if (isNaN(flow.t0)) return; const day = (t) => new Date(t).toISOString().slice(0, 10); $('dFrom').value = day(flow.t0); $('dTo').value = day(flow.t1); applyFilters(); };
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
  if (fa2) { fa2.kill(); fa2 = null; scheduleSave(); }
  clearTimeout(stopForce.t);
  const b = document.querySelector('#layouts [data-l=force]'); if (b) b.textContent = 'Force';
}
function startForce(ms) {
  stopForce();
  if (!graph || graph.order < 2) return;
  const L = graphologyLibrary;
  const settings = L.layoutForceAtlas2.inferSettings(graph);
  settings.barnesHutOptimize = graph.order > 1500;
  settings.slowDown = graph.order > 20000 ? 4 : 2;
  fa2 = new L.FA2Layout(graph, { settings });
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
  $('empty').style.display = 'none';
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
function editNode(k, nd) {
  if (blocked('edit')) return;
  const old = JSON.parse(JSON.stringify(graph.getNodeAttribute(k, 'd')));
  graph.setNodeAttribute(k, 'd', nd);
  const before = {}, after = {};
  for (const f of ['label', 'type', 'notes']) if ((old[f] || '') !== (nd[f] || '')) { before[f] = old[f] || ''; after[f] = nd[f] || ''; }
  if (JSON.stringify(old.props) !== JSON.stringify(nd.props)) { before.props = old.props; after.props = nd.props; }
  if (Object.keys(after).length) step('edit entity', { entity: old.label, before, after });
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
function bfs(a, b, dir) {
  // Forward search never takes a link dated before the money reached u.
  // An entity is visited again when money reaches it earlier, since that
  // can open links the first, later arrival could not take. Among parallel
  // links the one giving the earliest arrival wins, so the path shows it.
  // On a link with several transactions, money moves on the first one
  // dated at or after it arrived.
  const leave = (x, t) => (x.times ? x.times.find((d) => d >= t) : x.t1 < t ? undefined : Math.max(t, x.t0 || -Infinity));
  const prev = new Map([[a, null]]), at = new Map([[a, -Infinity]]), q = [a];
  for (let i = 0; i < q.length; i++) {
    const u = q[i];
    const go = (v, e, t = -Infinity) => {
      if (hiddenNodes.has(v) || at.get(v) <= t) return;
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
  if (!prev.has(b)) return null;
  const nodes = [b], edges = [];
  for (let x = b; prev.get(x); x = prev.get(x)[0]) {
    const [u, e] = prev.get(x);
    nodes.push(u); edges.push([e, graph.source(e) === u, at.get(x)]);
  }
  return { nodes: nodes.reverse(), edges: edges.reverse() };
}
function tracePath(a, b) {
  let found = bfs(a, b, 'out'), how = 'forward';
  if (!found) { found = bfs(b, a, 'out'); how = 'backward'; }
  if (!found) { found = bfs(a, b, 'any'); how = 'mixed'; }
  if (!found) { toast('These two entities are not connected by the links shown'); return; }
  const { nodes, edges } = found;
  pathNodes = new Set(nodes); pathEdges = new Set(edges.map((x) => x[0]).filter(Boolean)); pathEnds = [nodes[0], nodes[nodes.length - 1]];
  selected = null; selectedEdge = null; hovered = null; focusSet = null; labelSet = null;
  refresh(); renderPath(nodes, edges, how); fitNodes(nodes);
  step('trace path', { from: nodeLabel(a), to: nodeLabel(b), direction: how, hops: nodes.length - 1, path: nodes.map(nodeLabel) });
}
function clearPath() { pathNodes = pathEdges = null; pathEnds = []; closeDetails(); setFocus(); }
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
  const steps = nodes.map((k, i) => {
    const a = graph.getNodeAttributes(k), n = a.d;
    let hop = '';
    if (i < edges.length) {
      const [e, fwd, moved] = edges[i], ea = e ? graph.getEdgeAttributes(e) : {};
      const lab = ea.dlabel && ea.dlabel !== 'link' ? ea.dlabel : '';
      // The date the money moved on this hop: its own transaction's, else the link's first.
      const t = isFinite(moved) ? moved : ea.t0;
      const when = !isNaN(t) && t !== undefined ? new Date(t).toISOString().slice(0, 10) : '';
      hop = `<div class="hop">${fwd ? '↓' : '↑ against the arrow'}${lab ? ' · ' + esc(lab) : ''}${when && !String(lab).includes(when) ? ' · ' + when : ''}</div>`;
    }
    const tag = n.notes ? `<span class="e tag">${esc(n.notes)}</span>` : '';
    return `<li><button class="nb" data-k="${esc(k)}"><span class="dot" style="background:${a.color}"></span>`
      + `<span class="l">${esc(a.label)}</span>${tag}</button>${hop}</li>`;
  }).join('');
  D.innerHTML = `
    <div class="dhead"><span class="pill">Path · ${fmt(hops)} ${hops === 1 ? 'hop' : 'hops'}</span><button class="x" id="closeD" aria-label="Close path">×</button></div>
    <p class="small">${note}</p>
    <ol class="path">${steps}</ol>
    <div class="acts"><button class="btn sm" id="pCopy">Copy as text</button><button class="btn sm" id="pClear">Clear path</button></div>
    <form class="quick" id="pSaveF"><input id="pName" placeholder="Name this trace, e.g. Victim to exchange" aria-label="Trace name"><button class="btn sm pri">Save trace</button></form>
    <p class="small" id="pSaved">Saved traces go into the case log and the chain-of-custody report.</p>`;
  D.classList.add('on'); D.scrollTop = 0;
  $('closeD').onclick = clearPath; $('pClear').onclick = clearPath;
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
  const b = $('newGraph');
  // The first click only arms the button, so a graph isn't cleared by accident.
  if (graph && graph.order && b.dataset.armed !== '1') {
    b.dataset.armed = '1'; b.textContent = 'Click again to clear';
    setTimeout(() => { b.dataset.armed = ''; b.textContent = 'New graph'; }, 3000);
    return;
  }
  b.dataset.armed = ''; b.textContent = 'New graph';
  merge({ nodes: [], edges: [], types: {}, format: '' }, 'New graph', 'replace');
  $('empty').style.display = 'none';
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
  graph.forEachOutEdge(k, (e, ea, s, t) => out.push([t, ea, e]));
  graph.forEachInEdge(k, (e, ea, s) => inc.push([s, ea, e]));
  const link = explorerLink(n), chain = chainOf(n.label);
  const props = n.props.filter((p) => p[1] !== n.label);
  D.innerHTML = `
    <div class="dhead"><span class="pill"><span class="dot" style="background:${ti.color}"></span>${esc(ti.name)}</span>
      <button class="x" id="closeD" aria-label="Close details">×</button></div>
    ${n.notes ? `<div class="note">${esc(n.notes)}</div>` : ''}
    <div class="val">${esc(n.label)}</div>
    <form class="quick edit" id="qNote"><input id="qNoteIn" value="${esc(n.notes)}"
      placeholder="Add a label, e.g. Exchange deposit" aria-label="Label"><button class="btn sm">${n.notes ? 'Update' : 'Add label'}</button></form>
    <div class="acts">
      <button class="btn sm edit" id="editV">Edit</button>
      <button class="btn sm" id="pathV" title="Find the shortest money trail to another entity">Trace to…</button>
      <button class="btn sm edit" id="linkV">Link to…</button>
      <button class="btn sm" id="copyV">Copy</button>
      <button class="btn sm" id="zoomV">Zoom to</button>
      <button class="btn sm" id="pinV" aria-pressed="${a.fixed ? 'true' : 'false'}" title="Pinned entities stay put when you run a layout">${a.fixed ? 'Unpin' : 'Pin'}</button>
      ${(leavesOf.get(k) || []).length >= 2 ? `<button class="btn sm" id="bundleV">${bundles.has(k)
        ? 'Show ' + fmt(bundles.get(k)) + ' bundled'
        : 'Bundle ' + fmt(leavesOf.get(k).length) + ' single-link'}</button>` : ''}
      ${chain ? `<button class="btn sm edit" id="crawlV">Crawl from here</button><button class="btn sm edit" id="osintV"
        title="Sanctions, owner, balance and public mentions of this address">OSINT</button>` : ''}
      ${GV.native && bridgeTxs(k).length ? `<button class="btn sm edit" id="bridgeV"
        title="Ask LayerZero, Wormhole, Across, Circle CCTP and deBridge where funds in these transactions crossed to another chain">Follow bridge</button>` : ''}
      ${chain && GV.native && !/^(0x)?[0-9a-f]{64}$/i.test(n.label) ? `<button class="btn sm" id="watchV" aria-pressed="${isWatched(n.label)}"
        title="Alert me when funds move at this address">${isWatched(n.label) ? 'Watching' : 'Watch'}</button>` : ''}
      ${link ? `<a class="btn sm" href="${esc(link[1])}" target="_blank" rel="noopener">${esc(link[0])} ↗</a>` : ''}
      <button class="btn sm danger edit" id="delV">Delete</button>
    </div>
    ${props.length ? `<h2>Properties</h2><dl>${props.map((p) => `<dt>${esc(p[0])}</dt><dd>${linkify(p[1])}</dd>`).join('')}</dl>` : ''}
    <div id="tagBox"></div>
    <details class="edit findbox"><summary>Confirm or reject a finding</summary>
      <p class="small">Guesses (likely deposits, owner labels, tags, mentions) stay leads in the report until you confirm them here, with what you based it on.</p>
      <form id="findF"><label>Finding <input id="findWhat" value="${esc((n.notes || '').replace(/\s*\(guess\)\s*/i, ' ').trim())}" placeholder="e.g. Binance deposit address of the suspect"></label>
      <label>Based on <input id="findWhy" placeholder="e.g. Binance reply to court order 123/2026"></label>
      <div class="row nw"><button class="btn sm pri" data-v="confirmed">Confirm</button><button class="btn sm" data-v="rejected">Reject</button></div></form>
    </details>
    ${n.bookmark >= 0 ? `<p class="small">Bookmarked in Maltego (colour ${n.bookmark})</p>` : ''}
    <h2>Incoming links · ${fmt(inc.length)}</h2>${inc.length ? neighborRows(inc) : '<p class="small">None</p>'}
    <h2>Outgoing links · ${fmt(out.length)}</h2>${out.length ? neighborRows(out) : '<p class="small">None</p>'}`;
  D.classList.add('on'); D.scrollTop = 0;
  tagBox(k);
  if ($('watchV')) $('watchV').onclick = () => toggleWatch(k);
  $('findF').querySelectorAll('button[data-v]').forEach((b) => { b.onclick = (ev) => { ev.preventDefault(); judgeFinding(k, b.dataset.v); }; });
  $('closeD').onclick = close;
  $('qNote').onsubmit = (ev) => { ev.preventDefault(); const v = $('qNoteIn').value.trim(); editNode(k, { ...n, notes: v }); toast(v ? 'Label saved' : 'Label removed'); };
  $('editV').onclick = () => renderDetails(k, true);
  $('linkV').onclick = () => startLinkMode(k);
  $('pathV').onclick = () => startPathMode(k);
  $('zoomV').onclick = () => goTo(k);
  $('pinV').onclick = () => { setPinned(k, !graph.getNodeAttribute(k, 'fixed')); renderDetails(k); };
  if ($('bundleV')) $('bundleV').onclick = () => {
    if (bundles.has(k)) { expandedHubs.add(k); forcedHubs.delete(k); }
    else { forcedHubs.add(k); expandedHubs.delete(k); }
    applyFilters();
    renderDetails(k);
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
    ${parallelList(e, s, t)}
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
function parallelList(e, s, t) {
  const list = graph.outEdges(s, t);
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
  hits = [...rank.keys()].sort((x, y) => rank.get(x) - rank.get(y) || graph.degree(y) - graph.degree(x)).slice(0, 60);
  cursor = hits.length ? 0 : -1;
  drawResults();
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
function openHelp() { if (!$('dHelp').open) $('dHelp').showModal(); try { localStorage.setItem('gv-help-seen', '1'); } catch {} }
$('helpBtn').onclick = openHelp;
$('helpClose').onclick = (ev) => { ev.preventDefault(); $('dHelp').close(); };
setTimeout(() => { let seen = '1'; try { seen = localStorage.getItem('gv-help-seen'); } catch {} if (!seen && !document.querySelector('dialog[open]')) openHelp(); }, 1200);

// ---------- keyboard ----------
addEventListener('keydown', (e) => {
  if (e.target.matches('input,textarea,select') || document.querySelector('dialog[open]')) return;
  if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'z') { e.preventDefault(); undo(); }
  else if (viewOnly && !(e.ctrlKey || e.metaKey || e.altKey) && /^(n|l|Delete)$/i.test(e.key)) { e.preventDefault(); blocked(); }
  else if (e.ctrlKey || e.metaKey || e.altKey) return;
  else if (e.key === '/') { e.preventDefault(); $('q').focus(); }
  else if (e.key === '?') { e.preventDefault(); openHelp(); }
  else if (e.key === 'Escape') {
    if (pathFrom) endPathMode();
    else if (pathNodes) clearPath();
    else if (linkFrom) endLinkMode();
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
  ['skip', 'Skip this file'],
];
let pending = []; // [{name, kind:'csv'|'graph', buf?, rows?, map?}]

async function readPicked(fileList, logged) {
  const td = new TextDecoder(), out = [];
  for (const f of fileList) {
    const buf = await f.arrayBuffer(), b = new Uint8Array(buf.slice(0, 4)), n = f.name.toLowerCase();
    if (!logged) step('file opened', { name: f.name, bytes: buf.byteLength, sha256: await sha256Hex(buf), modified: f.lastModified ? new Date(f.lastModified).toISOString() : '' });
    if ((b[0] === 0x50 && b[1] === 0x4b) || /\.(json|graphml|xml|mtgl|mtgx)$/.test(n)) out.push({ name: f.name, kind: 'graph', buf });
    else { const c = csvItem(f.name, td.decode(buf)); if (c) out.push(c); }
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
  const mode = graph && graph.order && $('modeAdd').checked && !viewOnly ? 'add' : 'replace';
  if (viewLocked && !startupImport) { $('dImport').close(); blocked(); return; }
  startupImport = false;
  $('dImport').close();
  const items = pending; pending = [];
  try {
    const graphs = items.filter((f) => f.kind === 'graph'), csvs = items.filter((f) => f.kind === 'csv' && f.map.kind !== 'skip');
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
  } catch (e) { fail(e); }
};
$('impFiles').onclick = (ev) => { ev.preventDefault(); $('file').click(); };
$('impPaste').onclick = (ev) => {
  ev.preventDefault();
  const t = $('pasteText').value.trim(); if (!t) { $('pasteText').focus(); return; }
  const c = csvItem('Pasted rows', t); if (c) { pending.push(c); sha256Hex(t).then((h) => step('rows pasted', { bytes: new TextEncoder().encode(t).length, sha256: h })); }
  $('pasteText').value = ''; showImport();
};
$('impCancel').onclick = (ev) => { ev.preventDefault(); pending = []; $('dImport').close(); };
$('open').onclick = () => { if (viewLocked) { blocked(); return; } pending = []; showImport(); };
$('open2').onclick = () => { if (viewLocked) { blocked(); return; } $('file').click(); };
$('file').onchange = () => { const files = $('file').files; openFiles([...files]); $('file').value = ''; };

let dragDepth = 0;
addEventListener('dragenter', (e) => { if ([...e.dataTransfer.types].includes('Files')) { dragDepth++; document.body.classList.add('dropping'); e.preventDefault(); } });
addEventListener('dragover', (e) => e.preventDefault());
addEventListener('dragleave', () => { if (--dragDepth <= 0) { dragDepth = 0; document.body.classList.remove('dropping'); } });
addEventListener('drop', (e) => { e.preventDefault(); dragDepth = 0; document.body.classList.remove('dropping'); openFiles(e.dataTransfer.files); });
$('toggleSide').onclick = () => $('side').classList.toggle('open');

// ---------- export ----------
function compactJson() {
  const idx = new Map(), n = [], e = [];
  const round = (v) => Math.round(v * 100) / 100;
  // A property keeps its key (the column it came from) when that differs from its name.
  const keep = (p) => (p[2] !== undefined && p[2] !== p[0] ? [p[0], p[1], p[2]] : [p[0], p[1]]);
  graph.forEachNode((k, a) => {
    idx.set(k, n.length);
    n.push([a.d.label, a.d.type, round(a.x), round(a.y), a.d.props.map(keep), a.d.notes, a.d.bookmark]);
  });
  graph.forEachEdge((k, a, s, t) => { const p = (a.p || []).map(keep); if (a.note) p.unshift(['Transaction label', a.note]); e.push([idx.get(s), idx.get(t), a.label, p, a.tx]); });
  return { format: 'Graph viewer workspace', types: meta.types, n, e };
}
const csvCell = (v) => { const s = String(v ?? ''); return /[",\n\r]/.test(s) ? '"' + s.replace(/"/g, '""') + '"' : s; };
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
    out.push(`<node id="${id}"><data key="label">${esc(a.d.label)}</data><data key="type">${esc(a.d.type)}</data>${note}`
      + `<data key="x">${a.x}</data><data key="y">${-a.y}</data></node>`);
  });
  graph.forEachEdge((k, a, s, t) => {
    const label = a.label ? `<data key="elabel">${esc(a.label)}</data>` : '';
    const note = a.note ? `<data key="enote">${esc(a.note)}</data>` : '';
    out.push(`<edge source="${idx.get(s)}" target="${idx.get(t)}">${label}${note}</edge>`);
  });
  out.push('</graph>', '</graphml>');
  return out.join('\n');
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
function snapshotPng() {
  renderer.refresh();
  const layers = [...$('sigma').querySelectorAll('canvas')].filter((c) => c.width && c.height);
  const W = layers[0].width, H = layers[0].height, out = document.createElement('canvas');
  out.width = W; out.height = H;
  const ctx = out.getContext('2d');
  ctx.fillStyle = getComputedStyle(document.body).backgroundColor; ctx.fillRect(0, 0, W, H);
  for (const c of layers) ctx.drawImage(c, 0, 0, W, H);
  ctx.font = `600 ${Math.round(12 * W / renderer.getDimensions().width)}px Manrope, system-ui, sans-serif`; ctx.fillStyle = T.label; ctx.globalAlpha = 0.7;
  ctx.fillText((meta.label || 'Graph') + ' · ' + new Date().toISOString().slice(0, 10), 12 * W / renderer.getDimensions().width, H - 12 * W / renderer.getDimensions().width);
  return new Promise((res, rej) => out.toBlob((b) => (b ? res(b) : rej(new Error('No image'))), 'image/png'));
}
let downloads = null;
$('exportBtn').onclick = () => {
  if (!graph || !graph.order) { toast('Nothing to export yet'); return; }
  const png = '<div class="exp"><div><b>Image of this view (.png)</b>'
    + '<p class="small">Exactly what is on screen now, with the selection, path and filters, for a report.</p></div>'
    + `<div class="row nw">${downloads ? '<button class="btn sm pri" id="pngDl">Download</button>' : ''}`
    + '<button class="btn sm" id="pngCp">Copy</button></div></div>';
  const exportRow = ([k, [, , t, d]]) => `<div class="exp"><div><b>${t}</b><p class="small">${d}</p></div>`
    + `<div class="row nw">${downloads ? `<button class="btn sm pri" data-dl="${k}">Download</button>` : ''}`
    + `<button class="btn sm" data-cp="${k}">Copy</button></div></div>`;
  $('expList').innerHTML = png + Object.entries(EXPORTS).map(exportRow).join('');
  const traces = savedTraces();
  if (traces.length) {
    const traceRow = (t, i) => {
      const n = traces.length - 1 - i, when = esc(t.saved_at.slice(0, 16).replace('T', ' '));
      return '<div class="row nw" style="justify-content:space-between;margin-top:4px">'
        + `<span>${esc(t.name)} <span class="small">· ${t.hops.length - 1} hops · ${when}</span></span>`
        + `<span class="row nw"><button class="btn sm" data-tr="${n}">Show</button>`
        + `<button class="btn sm" data-trx="${n}" aria-label="Forget this trace">×</button></span></div>`;
    };
    $('expList').innerHTML += '<div class="exp"><div><b>Saved traces</b>'
      + '<p class="small">Each is in the case log, so the report lists its hops, amounts, dates and transaction hashes.</p>'
      + traces.slice().reverse().map(traceRow).join('') + '</div></div>';
    $('expList').querySelectorAll('[data-tr]').forEach((b) => { b.onclick = () => showTrace(traces[+b.dataset.tr]); });
    $('expList').querySelectorAll('[data-trx]').forEach((b) => {
      b.onclick = () => {
        const t = traces[+b.dataset.trx];
        store.set('traces', JSON.stringify(savedTraces().filter((x) => x.name !== t.name)));
        b.closest('.row').parentElement.remove();
      };
    });
  }
  const get = (k) => { const d = EXPORTS[k][1](); return typeof d === 'string' ? d : JSON.stringify(d); };
  $('expList').querySelectorAll('[data-dl]').forEach((b) => (b.onclick = async () => {
    const base = (meta.label || 'graph').replace(/\(sample\)/g, '').replace(/[^\w.-]+/g, '_').replace(/_+/g, '_').replace(/^_|_$/g, '').slice(0, 40) || 'graph';
    try { await downloads.save({ filename: base + '_' + EXPORTS[b.dataset.dl][0], data: get(b.dataset.dl) }); b.textContent = 'Saved'; } catch (e) { b.textContent = 'Not saved'; }
  }));
  $('expList').querySelectorAll('[data-cp]').forEach((b) => (b.onclick = async () => {
    try {
      const t = get(b.dataset.cp);
      await navigator.clipboard.writeText(t);
      b.textContent = 'Copied';
      step('copied to clipboard', { what: EXPORTS[b.dataset.cp][0], bytes: new TextEncoder().encode(t).length, sha256: await sha256Hex(t) });
    } catch { b.textContent = 'Copy blocked'; }
  }));
  const base = () => (meta.label || 'graph').replace(/\(sample\)/g, '').replace(/[^\w.-]+/g, '_').replace(/_+/g, '_').replace(/^_|_$/g, '').slice(0, 40) || 'graph';
  if ($('pngDl')) $('pngDl').onclick = async (ev) => {
    const b = ev.currentTarget;
    try { await downloads.save({ filename: base() + '.png', data: await snapshotPng() }); b.textContent = 'Saved'; }
    catch (e) { b.textContent = 'Not saved'; }
  };
  $('pngCp').onclick = async (ev) => {
    const b = ev.currentTarget;
    try { await navigator.clipboard.write([new ClipboardItem({ 'image/png': snapshotPng() })]); b.textContent = 'Copied'; }
    catch { b.textContent = 'Copy blocked'; }
  };
  if (GV.native) showCaseLog();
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
async function idbSet(v) {
  const db = await idb();
  return new Promise((res, rej) => {
    const tx = db.transaction(STORE, 'readwrite');
    tx.objectStore(STORE).put(v, 'current');
    tx.oncomplete = res;
    tx.onerror = () => rej(tx.error);
  });
}
async function idbGet() {
  const db = await idb();
  return new Promise((res, rej) => {
    const r = db.transaction(STORE, 'readonly').objectStore(STORE).get('current');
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
    try { await idbSet({ label: meta.label, format: meta.format, saved: Date.now(), g: compactJson() }); $('saved').textContent = 'Saved'; } catch (e) { $('saved').textContent = ''; }
  }, 1500);
}
async function restore() {
  try {
    const w = await idbGet();
    if (w && w.g && w.g.n && w.g.n.length) {
      const g = R.readJson(w.g); g.format = w.format;
      restoring = true; try { merge(g, w.label, 'replace'); } finally { restoring = false; }
      stopForce(); setLayoutButton('');
      $('saved').textContent = 'Restored your last session';
      return true;
    }
  } catch (e) { console.warn(e); }
  return false;
}

// ---------- crawler ----------
let desktop = null, proc = null, lastRun = null;
const store = { get: (k, d) => { try { return localStorage.getItem('gv.' + k) ?? d; } catch { return d; } }, set: (k, v) => { try { localStorage.setItem('gv.' + k, v); } catch {} } };
function crawlArgs(dir) {
  const chain = $('cChain').value, A = [];
  const v = (id) => $(id).value.trim();
  if (chain === 'eth') A.push('--api-key', v('cKey') ? '__KEY__' : 'YOUR_ETHERSCAN_KEY');
  if (chain === 'tron' && v('cTronKey')) A.push('--api-key', '__KEY__');
  const resume = $('cResume').checked && lastRun && lastRun.chain === chain && chain !== 'tron';
  // Continuing picks up every address the last run found but didn't expand,
  // and "Max addresses" counts new ones (the crawler's cap includes the old ones).
  if (resume) A.push('--resume-from-nodes', lastRun.nodes, '--resume-from-edges', lastRun.edges, '--resume-unexpanded');
  else A.push('--seed', v('cSeed') || 'SEED_ADDRESS');
  const maxA = (+v('cMax') || 150) + (resume ? lastRun.count || 0 : 0);
  A.push('--depth', v('cDepth') || '3', '--max-addresses', String(maxA), '--window-days', v('cWin') || '270', '--direction', $('cDir').value);
  if (v('cStart')) A.push('--start-date', v('cStart'));
  if (v('cAnchor')) A.push('--anchor-date', v('cAnchor'));
  if (v('cHub')) A.push('--hub-fanout-threshold', v('cHub'));
  A.push('--rate-sleep', v('cSleep') || (chain === 'eth' ? '0.35' : chain === 'tron' ? (v('cTronKey') ? '0.15' : '0.4') : '0.5'));
  if (chain === 'eth') {
    if ($('cNet').value !== 'ethereum') A.push('--network', $('cNet').value);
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
  $('cTronRow').style.display = chain === 'tron' ? '' : 'none';
  $('cSrcRow').style.display = chain === 'btc' ? '' : 'none';
  $('cOwnRow').hidden = !(chain === 'btc' && $('cSrc').value === 'own');
  $('cAnalyzeRow').style.display = chain === 'btc' ? '' : 'none';
  $('cIdentRow').style.display = chain === 'btc' ? 'none' : '';
  $('cResumeRow').style.display = lastRun && lastRun.chain === chain && chain !== 'tron' ? '' : 'none';
  const args = crawlArgs(null).map((a) => (a === '__KEY__' ? (chain === 'tron' ? '"$TRONGRID_KEY"' : '"$ETHERSCAN_KEY"') : shq(a)));
  $('cCmd').textContent = 'graph-viewer ' + chain + ' ' + args.join(' ');
}
function openCrawler(chain, seed) {
  if (blocked('crawl')) return;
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
  $('cAddRow').style.display = graph && graph.order ? '' : 'none';
  updateCmd();
  $('dCrawl').showModal();
}
$('crawlBtn').onclick = () => { const v = selected ? graph.getNodeAttribute(selected, 'd').label : null; openCrawler(v ? chainOf(v) : null, v && chainOf(v) ? v : null); };
$('dCrawl').addEventListener('input', updateCmd);
$('dCrawl').addEventListener('change', updateCmd);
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
  const resume = $('cResume').checked && lastRun && lastRun.chain === chain && chain !== 'tron';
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
  const key = chain === 'tron' ? $('cTronKey').value.trim() : $('cKey').value.trim();
  if (chain === 'eth' && !key) { $('cKey').focus(); toast('The Ethereum crawler needs an Etherscan API key'); return; }
  if (chain === 'eth') store.set('ethKey', $('cRemember').checked ? key : '');
  if (chain === 'tron') store.set('tronKey', $('cTronRemember').checked ? key : '');
  store.set('evmNet', $('cNet').value);
  store.set('btcSrc', $('cSrc').value); store.set('btcOwn', $('cOwn').value.trim()); store.set('reuse', $('cReuse').value);
  store.set('btcAnalyze', $('cAnalyze').checked ? '1' : '0');
  store.set('lookupLabels', $('cLookup').checked ? '1' : '0');
  store.set('identContracts', $('cIdent').checked ? '1' : '0');
  $('cLog').textContent = '';
  const setRun = (on) => { $('cRun').textContent = on ? 'Stop' : 'Run crawler'; $('cRun').classList.toggle('danger', on); };
  try {
    const dir = await GV.app.NewRunDir(chain);
    if ($('cLabels').checked) await GV.app.WriteTextFile(dir + '/labels.csv', graph && graph.order ? labelsCsv() : 'address,label\n');
    const args = crawlArgs(dir);
    // Each link remembers its chain; Follow bridge uses it.
    const network = chain === 'eth' ? $('cNet').value : chain === 'tron' ? 'tron' : 'bitcoin';
    step('crawl started', { chain, run_folder: dir, args: args.map((a) => (a === '__KEY__' ? '***' : a)) });
    log('$ graph-viewer ' + chain + ' ' + args.map((a) => (a === '__KEY__' ? '***' : shq(a))).join(' ') + '\n\n');
    setRun(true); proc = true;
    crawlEnd = async (d) => {
      crawlEnd = null; proc = null; setRun(false);
      const edges = d.edges, nodes = d.nodes;
      log('\n' + (d.stopped ? 'Stopped.' : d.error ? 'Failed: ' + d.error : 'Finished.') + (d.have ? ' Loading the results…\n' : ' No output file was written.\n'));
      if (!d.have) return;
      lastRun = { chain, nodes, edges, dir, audit: d.audit || '' };
      store.set('lastRun', JSON.stringify(lastRun));
      const files = [];
      for (const f of [edges, nodes]) {
        let text = ''; try { text = await GV.app.ReadTextFile(f); } catch { continue; }
        const rows = R.parseCsv(text); if (rows.length) files.push({ name: f.split('/').pop(), rows, map: R.guessMapping(rows[0], f), network });
      }
      lastRun.count = files[1] ? files[1].rows.length - 1 : 0;
      store.set('lastRun', JSON.stringify(lastRun));
      const g = R.readCsvs(files);
      if (!g.nodes.length) { log('The crawl found no transactions in the time window.\n'); return; }
      step('crawl loaded', { chain, run_folder: dir, audit_log: dir + '/audit.jsonl', audit_final_hash: d.audit || '', stopped: !!d.stopped });
      merge(g, chain.toUpperCase() + ' crawl', $('cAdd').checked && graph && graph.order ? 'add' : 'replace');
      $('dCrawl').close();
    };
    await GV.app.StartCrawl(chain, args, key);
  } catch (e) { log('\n' + (e.message || e) + '\n'); setRun(false); proc = null; crawlEnd = null; }
}
$('cRun').onclick = (ev) => { ev.preventDefault(); if (proc) { GV.app.StopCrawl(); log('\nStopping, saving what was found so far…\n'); } else runCrawler(); };
$('cShow').onclick = async (ev) => {
  ev.preventDefault();
  GV.app.ShowInFolder(lastRun ? lastRun.edges : '').catch((e) => toast(e.message || e));
};
$('crawl2').onclick = () => openCrawler(null, null);
try { lastRun = JSON.parse(store.get('lastRun', 'null')); } catch {}

// Audit section of the Export dialog: this session's case log and the last
// crawl's audit log, each with its final hash and a check.
// Timestamp and report settings, kept between sessions.
function stampSettings() {
  return { ots: store.get('stampOts', '1') === '1', tsa: store.get('tsaUrl', ''), caseNo: store.get('caseNo', ''), examiner: store.get('examiner', ''), org: store.get('org', '') };
}

async function showCaseLog() {
  const box = document.createElement('div'); box.className = 'audit';
  $('expList').prepend(box);
  let info; try { info = await GV.app.CaseLog(); } catch (e) { box.textContent = 'Case log unavailable: ' + (e.message || e); return; }
  const ts = stampSettings();
  const row = (title, sub, path, hash, id) => `<div class="exp"><div style="min-width:0;flex:1"><b>${title}</b><p class="small">${sub}</p>
      <p class="small hash" title="Final hash: write it in your case notes; it pins the log as it is now">${esc(hash)}</p>
      <p class="small path">${esc(path)}</p><p class="small" id="${id}V"></p></div>
    <div class="row nw wrap"><button class="btn sm" id="${id}F" type="button">Show</button
      ><button class="btn sm" id="${id}C" type="button"
        title="Re-check the log, its kept responses, files and timestamps; completes pending OpenTimestamps proofs">Verify</button
      ><button class="btn sm" id="${id}T" type="button" title="Timestamp the log's latest entry (and so everything before it)">Timestamp</button
      ><button class="btn sm" id="${id}R" type="button"
        title="Chain-of-custody report in Portuguese (CPP art. 158-B), to print or save as PDF">Report</button></div></div>`;
  box.innerHTML = `<details class="stampcfg"><summary>Timestamps and report settings</summary>
      <label class="chk"><input type="checkbox" id="sOts" ${ts.ots ? 'checked' : ''}> OpenTimestamps (free, anchored in Bitcoin after a few hours)</label>
      <label>RFC 3161 timestamp authority <input id="sTsa" placeholder="your ICP-Brasil ACT's URL, or freetsa to test" value="${esc(ts.tsa)}"></label>
      <p class="small">In Brazil, timestamps from an ACT accredited by ICP-Brasil have full legal standing.
        FreeTSA is free but not accredited. If your ACT needs a login, start the app with GV_TSA_USER and
        GV_TSA_PASSWORD set. New crawls are timestamped automatically with these settings.</p>
      <label>Case number <input id="sCase" value="${esc(ts.caseNo)}"></label>
      <label>Examiner <input id="sExam" value="${esc(ts.examiner)}"></label>
      <label>Organisation <input id="sOrg" value="${esc(ts.org)}"></label>
    </details>`
    + row('Case log of this session',
      `${fmt(info.entries)} entries so far: files opened and exported with their SHA-256, crawls, edits and traced paths.`
        + ' Each step is hash-chained to the one before it.',
      info.path, info.head, 'cl')
    + (lastRun && lastRun.dir ? row('Audit log of the last crawl',
      'Every API call with the hash of its raw response (kept in evidence/), every line the crawler printed,'
        + ' the hash of each output file, and its timestamps.',
      lastRun.dir + '/audit.jsonl', lastRun.audit || '', 'al') : '')
    + `<div class="exp"><div style="min-width:0;flex:1"><b>Case package (.zip)</b>
      <p class="small">One file to hand to a colleague or attach to the case: this graph, a picture of the view,
        this session's case log and every crawl, OSINT and watch run it refers to, with their kept API responses
        and timestamps. A package log lists the SHA-256 of every file and is timestamped too. Opening it with
        <code>graph-viewer --view-only FILE.zip</code> checks everything and shows the graph locked;
        <code>graph-viewer verify FILE.zip</code> checks it in a terminal.</p><p class="small" id="pkV"></p></div>
      <div class="row nw"><button class="btn sm pri" id="pkMake">Make package</button
        ><button class="btn sm" id="pkShow" hidden>Show in folder</button></div></div>`;
  const save = () => {
    store.set('stampOts', $('sOts').checked ? '1' : '');
    store.set('tsaUrl', $('sTsa').value.trim());
    store.set('caseNo', $('sCase').value.trim());
    store.set('examiner', $('sExam').value.trim());
    store.set('org', $('sOrg').value.trim());
  };
  ['sOts', 'sTsa', 'sCase', 'sExam', 'sOrg'].forEach((k) => ($(k).onchange = save));
  const say = (id, cls, text) => { const o = $(id + 'V'); o.className = 'small ' + cls; o.textContent = text; };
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
      step('audit log verified', { path, ok: !bad, entries: r.entries, final_hash: r.head, timestamps: (r.timestamps || []).length });
    } catch (e) { say(id, 'bad', String(e.message || e)); }
  };
  const stamp = async (path, id) => {
    save(); const s = stampSettings();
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
      step('timestamp requested', { path, entry: r.seq, hash: r.hash, ots: r.ots_file || '', tsa: s.tsa, tsa_time: r.tsr_time || '' });
    } catch (e) { say(id, 'bad', String(e.message || e)); }
  };
  const report = async (path, id) => {
    save(); const s = stampSettings();
    say(id, '', 'Writing the report…');
    try {
      const r = await GV.app.MakeReport(path, { Number: s.caseNo, Examiner: s.examiner, Org: s.org, Notes: '' }, true);
      say(id, r.ok ? 'good' : 'bad', `Report written: ${r.path} (SHA-256 ${r.sha256.slice(0, 16)}…)` + (r.ok ? '' : ` — the log has ${r.problems} problem(s), listed in the report`));
      step('report written', { path: r.path, sha256: r.sha256, log: path });
    } catch (e) { say(id, 'bad', String(e.message || e)); }
  };
  $('pkMake').onclick = async () => {
    save(); const s = stampSettings();
    say('pk', '', 'Packaging' + (s.ots || s.tsa ? ' and timestamping' : '') + '…'); $('pkMake').disabled = true;
    try {
      let image = '';
      try { image = await GV.toB64(await snapshotPng()); } catch {}
      const r = await GV.app.MakePackage({
        name: s.caseNo || (meta.label || 'case'), graph: JSON.stringify(compactJson()), image, examiner: s.examiner,
        ots: s.ots && !offline, tsa: offline ? '' : s.tsa, runs: lastRun && lastRun.dir ? [lastRun.dir] : [],
      });
      let msg = `Written: ${r.path} · ${fmt(r.files)} files, ${r.folders.length} run folder(s) · SHA-256 ${r.sha256.slice(0, 16)}…`;
      if (r.stamped) msg += ' · timestamped';
      if (r.stamp_error) msg += ' · timestamp failed: ' + r.stamp_error;
      if (r.skipped && r.skipped.length) msg += ` · ${r.skipped.length} folder(s) no longer exist and were left out`;
      say('pk', r.stamp_error ? 'bad' : 'good', msg);
      $('pkShow').hidden = false; $('pkShow').onclick = () => GV.app.ShowInFolder(r.path);
    } catch (e) { say('pk', 'bad', String(e.message || e)); }
    $('pkMake').disabled = false;
  };
  const wire = (id, file, dir) => {
    $(id + 'F').onclick = () => GV.app.ShowInFolder(file);
    $(id + 'C').onclick = () => verify(dir, id);
    $(id + 'T').onclick = () => stamp(dir, id);
    $(id + 'R').onclick = () => report(dir, id);
  };
  wire('cl', info.path, info.path);
  if ($('alF')) wire('al', lastRun.dir + '/audit.jsonl', lastRun.dir);
}

$('viewBtn').onclick = () => setViewOnly(!viewOnly);
if (store.get('viewOnly', '') === '1') setViewOnly(true);

// Launched with --view-only and/or a file: lock, then open the file. The app
// has already read the file and logged its SHA-256.
// Returns true when it opened a file, so the last session isn't restored.
async function applyStartup() {
  let o; try { o = await GV.app.StartupOptions(); } catch { return false; }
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

// ---------- start ----------
$('undo').disabled = true;
setLayoutButton('');
initCapabilities().then((opened) => { if (!opened) restore(); });


// ---- OSINT ------------------------------------------------------------------
// Runs "graph-viewer osint" on the graph's addresses (or the chosen ones) and
// adds what it finds to the entities: flags and findings as properties, and a
// label such as "OFAC SANCTIONED: …" or the owner's name.
let osintKeys = null;
function osintTargets() {
  const ks = osintKeys || graph.nodes();
  // addresses, and transaction hashes (searched for mentions only)
  return ks.filter((k) => { if (!graph.hasNode(k)) return false; const v = graph.getNodeAttribute(k, 'd').label; return chainOf(v) || /^0x[0-9a-f]{64}$/i.test(v); });
}
function openOsint(keys) {
  if (blocked('run OSINT')) return;
  if (!graph || !graph.order) { toast('Open or crawl a graph first'); return; }
  if (!GV.native) { toast('OSINT runs in the desktop app'); return; }
  osintKeys = keys || null;
  const n = osintTargets().length;
  if (!keys) $('oScope').textContent = 'Looking up the ' + fmt(n) + ' Bitcoin, Ethereum and Tron addresses in this graph.';
  else if (n === 1) $('oScope').textContent = 'Looking up ' + graph.getNodeAttribute(keys[0], 'd').label + '.';
  else $('oScope').textContent = 'Looking up ' + fmt(n) + ' selected addresses.';
  for (const [id, k] of [['oEth', 'ethKey'], ['oTron', 'tronKey'], ['oGh', 'ghToken'], ['oCa', 'caKey']]) if (!$(id).value) $(id).value = store.get(k, '');
  $('oRemember').checked = !!(store.get('ghToken', '') || store.get('caKey', ''));
  $('osintBtn').disabled = false;
  $('dOsint').showModal();
}
$('osintBtn').onclick = () => openOsint(null);
$('oClose').onclick = (ev) => { ev.preventDefault(); $('dOsint').close(); };
$('oRun').onclick = async (ev) => {
  ev.preventDefault();
  if (proc) { GV.app.StopCrawl(); return; }
  const targets = osintTargets();
  if (!targets.length) { toast('No Bitcoin, Ethereum or Tron addresses to look up'); return; }
  const v = (id) => $(id).value.trim();
  if ($('oRemember').checked) { store.set('ghToken', v('oGh')); store.set('caKey', v('oCa')); if (v('oEth')) store.set('ethKey', v('oEth')); if (v('oTron')) store.set('tronKey', v('oTron')); }
  else { store.set('ghToken', ''); store.set('caKey', ''); }
  logTarget = 'oLog'; $('oLog').textContent = '';
  const setRun = (on) => { $('oRun').textContent = on ? 'Stop' : 'Run OSINT'; $('oRun').classList.toggle('danger', on); };
  try {
    const dir = await GV.app.NewRunDir('osint');
    const rows = ['address,role'];
    for (const k of targets) { const d = graph.getNodeAttribute(k, 'd'); rows.push(csvCell(d.label) + ',' + csvCell(d.type)); }
    await GV.app.WriteTextFile(dir + '/addresses.csv', rows.join('\n') + '\n');
    const A = ['--nodes', dir + '/addresses.csv', '--out', dir + '/osint.csv', '--limit', v('oLimit') || '300', '--chainabuse-limit', v('oCaLimit') || '5'];
    const keys = [];
    const key = (flag, val) => { if (val) { keys.push(val); A.push(flag, '__KEY' + (keys.length > 1 ? keys.length : '') + '__'); } };
    key('--etherscan-key', v('oEth')); key('--trongrid-key', v('oTron')); key('--github-token', v('oGh')); key('--chainabuse-key', v('oCa'));
    const skip = [];
    if (!$('oOfac').checked) skip.push('ofac');
    if (!$('oBal').checked) skip.push('balance');
    if (!$('oNames').checked) skip.push('cryptolabel', 'tags');
    if (!$('oLib').checked) skip.push('library');
    if (offline) { for (const x of ['balance', 'cryptolabel', 'tags', 'mentions', 'github', 'chainabuse']) if (!skip.includes(x)) skip.push(x); }
    if (skip.length) A.push('--skip', ...skip);
    if (store.get('btcSrc', 'blockstream') !== 'blockstream') A.push('--api-base', btcSource(store.get('btcSrc', 'blockstream')));
    if (store.get('reuse', '')) A.push('--reuse', store.get('reuse', ''));
    A.push('--audit', dir);
    const ts = stampSettings(); if (ts.ots && !offline) A.push('--ots'); if (ts.tsa && !offline) A.push('--tsa', ts.tsa);
    if (offline) log('Offline: only the tag library and the saved copy of the OFAC list are used.\n');
    const shown = A.map((a) => (/^__KEY\d*__$/.test(a) ? '***' : shq(a)));
    step('osint started', { run_folder: dir, addresses: targets.length, args: shown });
    log('$ graph-viewer osint ' + shown.join(' ') + '\n\n');
    setRun(true); proc = true;
    crawlEnd = async (d) => {
      crawlEnd = null; proc = null; setRun(false);
      log('\n' + (d.stopped ? 'Stopped.' : d.error ? 'Failed: ' + d.error : 'Finished.') + (d.have ? ' Adding the findings to the graph…\n' : ' No output file was written.\n'));
      logTarget = 'cLog';
      if (!d.have) return;
      let text = ''; try { text = await GV.app.ReadTextFile(d.edges); } catch (e) { log(String(e)); return; }
      const n = applyOsint(R.parseCsv(text));
      step('osint loaded', {
        run_folder: dir, audit_log: dir + '/audit.jsonl', audit_final_hash: d.audit || '', results_file: d.edges,
        entities_updated: n.updated, flagged: n.flagged, stopped: !!d.stopped,
      });
      toast(`OSINT: ${fmt(n.flagged)} flagged of ${fmt(n.updated)} looked up` + (n.sanctioned ? ` · ${fmt(n.sanctioned)} SANCTIONED` : ''));
      if (selected) renderDetails(selected);
    };
    await GV.app.StartCrawl('osint', A, keys.join('\n'));
  } catch (e) { log('\n' + (e.message || e) + '\n'); setRun(false); proc = null; crawlEnd = null; logTarget = 'cLog'; }
};
function applyOsint(rows) {
  if (rows.length < 2) return { updated: 0, flagged: 0, sanctioned: 0 };
  const H = rows[0], col = (h) => H.indexOf(h);
  const byValue = new Map();
  graph.forEachNode((k, a) => byValue.set(a.d.label.toLowerCase(), k));
  const keep = [
    'osint_flags', 'ofac_entity', 'ofac_programs', 'balance', 'balance_unit', 'usdt_balance', 'tx_count', 'is_contract',
    'etherscan_tag', 'owner_name', 'owner_category', 'owner_label', 'github_mentions', 'github_urls',
    'chainabuse_reports', 'chainabuse_categories', 'mentions', 'mention_sources', 'mention_links',
    'tag_label', 'tag_category', 'tag_abuse', 'tag_source', 'tag_pack', 'tag_confidence', 'tag_lastmod', 'osint_errors',
  ];
  let updated = 0, flagged = 0, sanctioned = 0;
  const before = [];
  for (let r = 1; r < rows.length; r++) {
    const row = rows[r], k = byValue.get(String(row[col('address')] || '').toLowerCase());
    if (!k) continue;
    const d = graph.getNodeAttribute(k, 'd');
    before.push([k, JSON.parse(JSON.stringify(d))]);
    updated++;
    const props = d.props.filter((p) => !keep.includes(p[2] || p[0]));
    for (const h of keep) {
      const v = row[col(h)];
      if (v === undefined || v === '' || v === 'False' || h === 'balance_unit') continue;
      props.push([h === 'balance' ? 'balance (' + (row[col('balance_unit')] || '') + ')' : h, v, h]);
    }
    d.props = props;
    const flags = row[col('osint_flags')] || '', label = row[col('label')] || '';
    if (/SANCTIONED|SCAM_REPORTS|ABUSE|MIXER|DEFI|MENTIONED|EXCHANGE|NAMED|GITHUB_MENTIONS|HIGH_BALANCE/.test(flags)) flagged++;
    if (/SANCTIONED/.test(flags)) { sanctioned++; if (!/OFAC/.test(d.notes || '')) d.notes = label + (d.notes ? ' · ' + d.notes : ''); }
    else if (label && !d.notes) d.notes = label;
  }
  searchIndex = null;
  pushUndo('OSINT findings', () => { for (const [k, d] of before) if (graph.hasNode(k)) graph.setNodeAttribute(k, 'd', d); searchIndex = null; });
  applyFilters(); refresh(); scheduleSave();
  return { updated, flagged, sanctioned };
}
// ---------- tag library ----------
// Who an address belongs to, from the local library of TagPacks. Matching
// happens in the desktop app; nothing is sent anywhere.
let tagMatches = new Map(), depositGuesses = new Map();
// The exchange an entity belongs to, from library tags or OSINT owner data.
function exchangeOf(k) {
  const d = graph.getNodeAttribute(k, 'd');
  const ts = tagMatches.get(d.label) || [];
  const t = ts.find((x) => /exchange/i.test(x.category));
  if (t) return (t.actor || t.label.split(/\s/)[0]).toLowerCase();
  const p = (key) => (d.props.find((x) => (x[2] || x[0]) === key) || [])[1] || '';
  if (/exchange/i.test(p('owner_category')) && p('owner_name')) return p('owner_name').toLowerCase();
  if (/exchange/i.test(p('tag_category'))) return p('tag_label').split(/\s/)[0].toLowerCase();
  return '';
}
// Likely deposit addresses: every outgoing link goes to one exchange, and
// funds came in from outside it. A rule of thumb, not proof.
function findDeposits() {
  const ex = new Map();
  graph.forEachNode((k) => { const e = exchangeOf(k); if (e) ex.set(k, e); });
  const out = new Map();
  if (!ex.size) return out;
  graph.forEachNode((k, a) => {
    if (ex.has(k) || !chainOf(a.d.label)) return;
    let target = null, ok = true, outs = 0, ins = 0;
    graph.forEachOutNeighbor(k, (t) => { outs++; const e = ex.get(t); if (!e || (target && e !== target)) ok = false; else target = e; });
    graph.forEachInNeighbor(k, (s2) => { if (!ex.has(s2)) ins++; });
    if (ok && outs && ins && target) out.set(k, target);
  });
  return out;
}
const tagCurrency = (v) => ({ eth: 'ETH', tron: 'TRX', btc: 'BTC' })[chainOf(v)] || '';
function tagLine(t) {
  const what = [t.category, t.abuse].filter(Boolean).join(', ');
  const meta = [t.pack, t.confidence, t.lastmod ? 'as of ' + t.lastmod : '', t.creator ? 'by ' + t.creator : ''].filter(Boolean).join(' · ');
  const kind = what ? ' <span class="small">(' + esc(what) + ')</span>' : '';
  const source = t.source ? `<div class="small">${linkify(t.source)}</div>` : '';
  return `<div class="tag${t.abuse || t.category === 'sanction' ? ' abuse' : ''}"><b>${esc(t.label || t.category)}</b>${kind}`
    + `<div class="small">${esc(meta)}</div>${source}</div>`;
}
async function tagBox(k) {
  const box = $('tagBox'); if (!box || !GV.native) return;
  const v = graph.getNodeAttribute(k, 'd').label;
  let m = {};
  try { m = await GV.app.TagsMatch([v]); } catch (e) { return; }
  const ts = m[v] || [];
  if (selected !== k || !ts.length) return;
  box.innerHTML = `<h2>Tag library · ${fmt(ts.length)}</h2>` + ts.slice(0, 8).map(tagLine).join('') + (ts.length > 8 ? `<p class="small">and ${fmt(ts.length - 8)} more</p>` : '');
}
function tagStatus(info) {
  const gs = info.graphsense; info.packs = info.packs || [];
  $('tStatus').textContent = info.addresses
    ? `${fmt(info.addresses)} tagged addresses in ${fmt(info.packs.length)} packs`
      + (gs ? `. GraphSense's tags are from commit ${gs.commit.slice(0, 12)}, downloaded ${gs.fetched.slice(0, 10)}.` : '.')
    : 'The library is empty. Download GraphSense\'s public tags (about 500,000 addresses, free and MIT licensed) or import a tag file.';
  const packRow = (p) => `<div>${esc(p.origin)} · ${esc(p.title)} · ${fmt(p.tags)} tags · <code>${esc(p.sha256.slice(0, 16))}</code></div>`;
  $('tPacks').innerHTML = info.packs.map(packRow).join('') + (info.errors || []).map((e) => `<div>⚠ ${esc(e)}</div>`).join('');
}
async function tagCheckGraph() {
  const vals = [];
  graph.forEachNode((k, a) => { if (chainOf(a.d.label)) vals.push(a.d.label); });
  let m = {};
  try { m = await GV.app.TagsMatch(vals); } catch (e) { $('tMatch').textContent = String(e.message || e); return; }
  tagMatches = new Map(Object.entries(m));
  const n = tagMatches.size;
  depositGuesses = findDeposits();
  let match = !vals.length ? 'This graph has no addresses.'
    : n ? `${fmt(n)} of ${fmt(vals.length)} addresses are in the library.`
    : `None of the ${fmt(vals.length)} addresses are in the library.`;
  if (depositGuesses.size === 1) match += ' One more looks like an exchange deposit address: everything it sends';
  else if (depositGuesses.size) match += ` ${fmt(depositGuesses.size)} more look like exchange deposit addresses: everything each sends`;
  if (depositGuesses.size) match += ' goes to one exchange. That is a guess, and is marked as one.';
  $('tMatch').textContent = match;
  $('tApply').disabled = !n && !depositGuesses.size;
}
function tagMineList() {
  const rows = [];
  graph.forEachNode((k, a) => { if (chainOf(a.d.label) && a.d.notes) rows.push([k, a.d]); });
  $('tMineScope').textContent = rows.length
    ? `Entities with a label (${fmt(rows.length)}). Untick any that are not your own finding.`
    : 'Give entities a label first (open an entity, type a label), then save them here.';
  $('tMine').style.display = rows.length ? '' : 'none';
  const mineRow = ([k, d]) => `<label><input type="checkbox" data-k="${esc(k)}" ${!selected || selected === k ? 'checked' : ''}>`
    + `<code>${esc(d.label)}</code><span>${esc(d.notes)}</span></label>`;
  $('tMine').innerHTML = rows.slice(0, 2000).map(mineRow).join('');
}
async function openTags() {
  if (!graph) return;
  if (!GV.native) { toast('The tag library is in the desktop app'); return; }
  $('tSaved').textContent = ''; $('tLog').style.display = 'none';
  if (!$('tCreator').value) $('tCreator').value = store.get('examiner', '');
  tagMineList();
  $('dTags').showModal();
  try { tagStatus(await GV.app.TagsStatus()); } catch (e) { $('tStatus').textContent = String(e.message || e); }
  if (graph.order) tagCheckGraph(); else $('tMatch').textContent = 'Open a graph to check it.';
}
$('tagsBtn').onclick = openTags;
$('tClose').onclick = (ev) => { ev.preventDefault(); $('dTags').close(); };
GV.on('tags-progress', (line) => { const l = $('tLog'); l.style.display = ''; l.textContent += line + '\n'; l.scrollTop = l.scrollHeight; });
$('tUpdate').onclick = async (ev) => {
  ev.preventDefault();
  if (offline) { toast('Offline: go online to download the tag library'); return; }
  const b = ev.currentTarget; b.disabled = true; b.textContent = 'Downloading…';
  $('tLog').style.display = ''; $('tLog').textContent = 'Downloading GraphSense\'s public TagPacks from GitHub…\n';
  try { tagStatus(await GV.app.TagsUpdate()); if (graph.order) await tagCheckGraph(); b.textContent = 'Downloaded'; }
  catch (e) { $('tLog').textContent += 'Failed: ' + (e.message || e) + '\n'; b.textContent = 'Download GraphSense\'s public tags'; }
  b.disabled = false;
};
$('tImport').onclick = (ev) => { ev.preventDefault(); $('tFile').click(); };
$('tFile').onchange = async () => {
  const files = [...$('tFile').files]; $('tFile').value = '';
  $('tLog').style.display = ''; $('tLog').textContent = '';
  for (const f of files) {
    try {
      const p = await GV.app.TagsImport(f.name, await f.text());
      $('tLog').textContent += `Imported ${f.name}: ${fmt(p.tags)} tags from "${p.title}" by ${p.creator || 'unknown'} (SHA-256 ${p.sha256})\n`;
    }
    catch (e) { $('tLog').textContent += `${f.name}: ${e.message || e}\n`; }
  }
  try { tagStatus(await GV.app.TagsStatus()); } catch (e) {}
  if (graph.order) tagCheckGraph();
};
$('tApply').onclick = (ev) => {
  ev.preventDefault();
  if (blocked('add tags')) return;
  const before = [];
  let n = 0;
  const byValue = new Map();
  graph.forEachNode((k, a) => byValue.set(a.d.label, k));
  for (const [v, ts] of tagMatches) {
    const k = byValue.get(v); if (!k) continue;
    const d = graph.getNodeAttribute(k, 'd');
    before.push([k, JSON.parse(JSON.stringify(d))]);
    const fields = ['label', 'category', 'abuse', 'source', 'pack', 'confidence', 'lastmod'];
    const keys = fields.map((f) => 'tag_' + f);
    const props = d.props.filter((p) => !keys.includes(p[2] || p[0]));
    for (const f of fields) {
      const v = ts.map((t) => t[f] || '').join('\n').trim();
      if (v) props.push(['tag_' + f, v, 'tag_' + f]);
    }
    d.props = props;
    if (!d.notes) d.notes = (ts[0].label || ts[0].category) + (ts[0].category && ts[0].label ? ' (' + ts[0].category + ')' : '');
    n++;
  }
  for (const [k, exn] of depositGuesses) {
    if (!graph.hasNode(k)) continue;
    const d = graph.getNodeAttribute(k, 'd');
    before.push([k, JSON.parse(JSON.stringify(d))]);
    d.props = d.props.filter((p) => !['likely_deposit_of', 'inference'].includes(p[2] || p[0]));
    const why = 'Guess: every outgoing link goes to ' + exn + ', which is tagged as an exchange.'
      + ' Confirm with the exchange before relying on it.';
    d.props.push(['likely_deposit_of', exn, 'likely_deposit_of'], ['inference', why, 'inference']);
    if (!d.notes) d.notes = 'Likely ' + exn + ' deposit (guess)';
    n++;
  }
  searchIndex = null;
  pushUndo('Tags from the library', () => { for (const [k, d] of before) if (graph.hasNode(k)) graph.setNodeAttribute(k, 'd', d); searchIndex = null; });
  applyFilters(); refresh(); scheduleSave();
  const deposits = [...depositGuesses].map(([k, e]) => [graph.hasNode(k) ? graph.getNodeAttribute(k, 'd').label : k, e]);
  step('tags applied', { entities: n, values: [...tagMatches.keys()].slice(0, 500), likely_deposits: deposits });
  toast(`Tags added to ${fmt(n)} entities`);
  if (selected) renderDetails(selected);
};
$('tSave').onclick = async (ev) => {
  ev.preventDefault();
  if (blocked('save tags')) return;
  const v = (id) => $(id).value.trim();
  if (!v('tTitle') || !v('tCreator') || !v('tSource')) { toast('Fill in the title, your name and the evidence'); return; }
  const rows = [...$('tMine').querySelectorAll('input:checked')].map((i) => graph.hasNode(i.dataset.k) && graph.getNodeAttribute(i.dataset.k, 'd')).filter(Boolean);
  if (!rows.length) { toast('Tick at least one entity'); return; }
  store.set('examiner', v('tCreator'));
  try {
    const w = await GV.app.TagsWrite({ title: v('tTitle'), creator: v('tCreator'), source: v('tSource'), confidence: v('tConf'), category: v('tCat'), abuse: v('tAbuse'), description: '' },
      rows.map((d) => ({ address: d.label, currency: tagCurrency(d.label), label: d.notes, category: v('tCat'), source: v('tSource'), context: '' })));
    $('tSaved').innerHTML = `Saved ${fmt(w.tags)} tags to <code>${esc(w.path)}</code> (SHA-256 <code>${esc(w.sha256)}</code>). <button class="btn sm" id="tCopy">Save a copy to share…</button>`;
    $('tCopy').onclick = async (e2) => {
      e2.preventDefault();
      try { await downloads.save({ filename: w.path.split('/').pop(), data: w.content }); e2.target.textContent = 'Saved'; }
      catch (e3) { e2.target.textContent = 'Not saved'; }
    };
    GV.app.TagsStatus().then(tagStatus).catch(() => {});
  } catch (e) { $('tSaved').textContent = 'Not saved: ' + (e.message || e); }
};
// ---------- watched addresses ----------
let watched = new Map(), watchTimer = null;
function watchLoaded(s) { watched = new Map((s.entries || []).map((e) => [e.address.toLowerCase(), e])); }
if (GV.native) GV.app.WatchList().then(watchLoaded).catch(() => {});
const isWatched = (v) => watched.has(String(v).toLowerCase());
function wLog(t) { const l = $('wLog'); l.style.display = ''; l.textContent += t + '\n'; l.scrollTop = l.scrollHeight; }
function watchRows() {
  const es = [...watched.values()];
  $('wList').innerHTML = es.length ? es.map((e) => {
    const l = e.last;
    let st = 'not checked yet';
    if (l) {
      st = `${l.amount} ${esc(l.unit)}` + (l.usdt ? ' · ' + l.usdt + ' USDT' : '') + (l.tx_count ? ' · ' + fmt(l.tx_count) + ' tx' : '')
        + ` · checked ${esc(l.checked.slice(0, 16).replace('T', ' '))} UTC`;
    }
    return `<label><code title="${esc(e.address)}">${esc(e.address)}</code>`
      + `<span>${esc(e.note || '')}<br><span class="small">${st}</span></span>`
      + `<button class="btn sm" data-unw="${esc(e.address)}">Stop</button></label>`;
  }).join('') : '<p class="small">No addresses are watched.</p>';
  $('wList').querySelectorAll('[data-unw]').forEach((b) => {
    b.onclick = async (ev) => {
      ev.preventDefault();
      watchLoaded(await GV.app.WatchRemove(b.dataset.unw));
      watchRows();
      if (selected) renderDetails(selected);
    };
  });
}
function watchNotifyFromForm() { return { desktop: $('wDesk').checked, ntfy: $('wNtfy').value.trim(), telegram_token: $('wTgTok').value.trim(), telegram_chat: $('wTgChat').value.trim() }; }
async function openWatch() {
  if (!GV.native) { toast('Watching runs in the desktop app'); return; }
  let s; try { s = await GV.app.WatchList(); } catch (e) { toast(String(e.message || e)); return; }
  watchLoaded(s); watchRows();
  const n = s.notify || {};
  $('wDesk').checked = !!n.desktop; $('wNtfy').value = n.ntfy || ''; $('wTgTok').value = n.telegram_token || ''; $('wTgChat').value = n.telegram_chat || '';
  $('wEvery').value = store.get('watchEvery', '0');
  if (!$('wEth').value) $('wEth').value = store.get('ethKey', '');
  $('dWatch').showModal();
}
async function watchCheck(auto) {
  if (!watched.size) { if (!auto) toast('No addresses are watched'); return; }
  if (offline) { if (!auto) toast('Offline: go online to check watched addresses'); return; }
  if (!auto) { $('wCheck').disabled = true; $('wCheck').textContent = 'Checking…'; }
  try {
    const r = await GV.app.WatchCheck($('wEth').value.trim() || store.get('ethKey', ''), store.get('tronKey', ''), btcSource(store.get('btcSrc', 'blockstream')));
    const msg = `${new Date().toLocaleTimeString()}: checked ${r.checked}, ${r.changes ? r.changes.length : 0} moved` + (r.baselines ? `, ${r.baselines} seen for the first time` : '');
    if (!auto || (r.changes || []).length) wLog(msg + '\n  evidence: ' + r.run_dir);
    for (const e of r.errors || []) wLog('  ' + e);
    for (const c of r.changes || []) wLog('  MOVED ' + c.address + (c.note ? ' (' + c.note + ')' : '') + ': ' + c.what);
    for (const a of r.alerts || []) wLog('  alert ' + a);
    if ((r.changes || []).length) toast(`Funds moved at ${r.changes.length} watched address(es)`);
    watchLoaded(await GV.app.WatchList()); if ($('dWatch').open) watchRows();
  } catch (e) { if (!auto) wLog('Check failed: ' + (e.message || e)); }
  if (!auto) { $('wCheck').disabled = false; $('wCheck').textContent = 'Check now'; }
}
function watchSchedule() {
  clearInterval(watchTimer); watchTimer = null;
  const m = +store.get('watchEvery', '0');
  if (m > 0 && GV.native) watchTimer = setInterval(() => watchCheck(true), m * 60000);
}
watchSchedule();
$('watchBtn').onclick = openWatch;
$('wClose').onclick = async (ev) => { ev.preventDefault(); try { await GV.app.WatchNotify(watchNotifyFromForm()); } catch (e) {} $('dWatch').close(); };
$('wEvery').onchange = () => { store.set('watchEvery', $('wEvery').value); watchSchedule(); };
$('wCheck').onclick = async (ev) => { ev.preventDefault(); try { await GV.app.WatchNotify(watchNotifyFromForm()); } catch (e) {} watchCheck(false); };
$('wTest').onclick = async (ev) => {
  ev.preventDefault();
  try {
    await GV.app.WatchNotify(watchNotifyFromForm());
    (await GV.app.WatchTestAlert()).forEach((l) => wLog('test alert ' + l));
  } catch (e) { wLog(String(e.message || e)); }
};
async function toggleWatch(k) {
  const d = graph.getNodeAttribute(k, 'd');
  try {
    watchLoaded(isWatched(d.label) ? await GV.app.WatchRemove(d.label) : await GV.app.WatchAdd(d.label, d.notes || ''));
    toast(isWatched(d.label) ? 'Watching ' + d.label + '. Open Watch to set alerts.' : 'Stopped watching');
  } catch (e) { toast(String(e.message || e)); }
  renderDetails(k);
}

// ---------- saved traces ----------
// A trace worth keeping: its hops, amounts, dates and transaction hashes go
// into the case log (and so into the report) and can be shown again later.
function traceRecord(name, nodes, edges, how) {
  const prop = (ea, key, name) => ((ea.p || []).find((x) => x[2] === key || x[0] === name) || [])[1] || '';
  return {
    name, direction: how, saved_at: new Date().toISOString(), graph: meta.label || '',
    hops: nodes.map((k, i) => {
      const d = graph.getNodeAttribute(k, 'd');
      const h = { value: d.label, label: d.notes || '', type: d.type };
      if (i < edges.length && edges[i][0]) {
        const ea = graph.getEdgeAttributes(edges[i][0]);
        h.link = {
          forward: !!edges[i][1],
          label: ea.dlabel && ea.dlabel !== 'link' ? ea.dlabel : '',
          date: !isNaN(ea.t0) && ea.t0 !== undefined ? new Date(ea.t0).toISOString().slice(0, 19) + 'Z' : '',
          // Every hash the link holds; the property lists only the first 25.
          tx_hashes: ea.tx ? Object.keys(ea.tx.rows).filter((h) => h[0] !== '\u0000').join('\n') : prop(ea, 'hashes', 'Transaction hashes'),
        };
      }
      return h;
    }),
  };
}
function savedTraces() { try { return JSON.parse(store.get('traces', '[]')); } catch { return []; } }
async function saveTrace(name, nodes, edges, how) {
  if (!name) { toast('Give the trace a name'); $('pName').focus(); return; }
  const t = traceRecord(name, nodes, edges, how);
  const all = savedTraces().filter((x) => x.name !== name);
  all.push(t); store.set('traces', JSON.stringify(all.slice(-50)));
  let hash = '';
  if (GV.native) { try { hash = await GV.app.LogStep('trace saved', t); } catch (e) {} }
  $('pSaved').textContent = `Saved "${name}" (${t.hops.length - 1} hops)`
    + (hash ? ` in the case log, entry ${hash.slice(0, 16)}…` : '')
    + '. Find it again under Saved traces in the Export dialog.';
}
function showTrace(t) {
  const byValue = new Map(); graph.forEachNode((k, a) => byValue.set(a.d.label, k));
  const ks = t.hops.map((h) => byValue.get(h.value));
  if (ks.some((k) => !k)) { toast('This graph does not have every address of that trace'); return; }
  $('dExport').close();
  tracePath(ks[0], ks[ks.length - 1]);
}

// A case package opened at start: say whether everything in it checked out.
function showPackageCheck(p) {
  const n = Object.keys(p.logs || {}).length;
  const box = document.createElement('div'); box.className = 'pkgbar ' + (p.ok ? 'good' : 'bad'); box.setAttribute('role', 'status');
  const s = (k) => (k === 1 ? '' : 's');
  const verdict = p.ok
    ? `<b>Case package verified.</b> All ${fmt(p.package.files_checked)} files match the package log,`
      + ` and ${n} audit log${s(n)} inside ${n === 1 ? 'is' : 'are'} intact.`
    : `<b>Case package FAILED verification</b> (${p.problems.length} problem${s(p.problems.length)}): ${esc(p.problems.slice(0, 3).join(' · '))}`;
  const review = (r) => `${esc(r.reviewer)} (${esc(verdictText(r.verdict))}${r.intact ? '' : ', PROBLEMS'})`;
  const reviews = (p.reviews || []).length ? ' Reviews: ' + p.reviews.map(review).join(', ') + '.' : ' Not reviewed yet.';
  box.innerHTML = verdict + ` Package SHA-256 <code>${esc(p.sha256.slice(0, 16))}…</code>, unpacked to <code>${esc(p.dir)}</code>.${reviews} `
    + '<button class="btn sm" id="pkgOpen">Show files</button><button class="btn sm pri" id="pkgSign">Sign off…</button>'
    + '<button class="x" id="pkgX" aria-label="Close">×</button>';
  document.body.appendChild(box);
  $('pkgOpen').onclick = () => GV.app.ShowInFolder(p.graph);
  $('pkgSign').onclick = () => openReview(p);
  $('pkgX').onclick = () => box.remove();
}

// The examiner confirms or rejects a finding on an entity. The verdict and
// its basis go into the case log, and the report lists them as conclusions.
function judgeFinding(k, verdict) {
  if (blocked('edit')) return;
  const what = $('findWhat').value.trim(), why = $('findWhy').value.trim();
  if (!what) { toast('Write the finding first'); $('findWhat').focus(); return; }
  if (!why) { toast('Say what it is based on'); $('findWhy').focus(); return; }
  const d = JSON.parse(JSON.stringify(graph.getNodeAttribute(k, 'd')));
  const date = new Date().toISOString().slice(0, 10);
  d.props = (d.props || []).concat([['Examiner finding', `${verdict === 'confirmed' ? 'Confirmed' : 'Rejected'}: ${what}. Basis: ${why} (${date})`]]);
  if (verdict === 'confirmed') d.notes = what;
  else if ((d.notes || '').replace(/\s*\(guess\)\s*/i, ' ').trim() === what) d.notes = '';
  editNode(k, d);
  step('finding ' + verdict, { entity: d.label, finding: what, basis: why });
  toast(verdict === 'confirmed' ? 'Finding confirmed and logged' : 'Finding rejected and logged');
  renderDetails(k);
}

// ---------- offline mode ----------
// While offline the app contacts only this computer and the local network;
// the Go side refuses everything else, whatever the page asks for.
let offline = false;
function btcSource(v) { return v === 'own' ? store.get('btcOwn', '') || 'blockstream' : v; }
function showOffline(on) {
  offline = on;
  document.body.classList.toggle('offline', on);
  const b = $('offBtn'); b.hidden = false;
  b.setAttribute('aria-pressed', on ? 'true' : 'false');
  b.textContent = on ? 'Offline' : 'Online';
  b.title = on
    ? 'Offline: only this computer and the local network are contacted (your own node, the tag library, the saved OFAC list). Click to go online.'
    : 'Online: crawls and lookups contact outside services. Click to go offline.';
}
async function initOffline() {
  if (!GV.native) return;
  let on = false; try { on = await GV.app.Offline(); } catch { return; }
  if (!on && store.get('offline', '') === '1') on = await GV.app.SetOffline(true);
  showOffline(on);
  $('offBtn').onclick = async () => {
    const v = await GV.app.SetOffline(!offline);
    store.set('offline', v ? '1' : '');
    showOffline(v);
    toast(v ? 'Offline: nothing leaves this computer except to your local network' : 'Online');
  };
}
initOffline();

// ---------- reviewer sign-off ----------
function verdictText(v) { return { approved: 'Approved', remarks: 'Approved with remarks', objections: 'Objections' }[v] || v; }
function openReview(p) {
  const earlier = (r) => `<div class="tag${r.verdict === 'objections' ? ' abuse' : ''}">`
    + esc(r.reviewer) + (r.role ? ', ' + esc(r.role) : '')
    + ` · ${esc(verdictText(r.verdict))} · ${esc((r.time || '').slice(0, 16).replace('T', ' '))} UTC`
    + (r.remarks ? ': ' + esc(r.remarks) : '') + (r.intact ? '' : ' · <b>log has problems</b>') + '</div>';
  $('rPrev').innerHTML = (p.reviews || []).length ? '<b>Earlier reviews</b>' + p.reviews.map(earlier).join('') : '';
  $('rName').value = store.get('reviewer', store.get('examiner', ''));
  $('rRole').value = store.get('reviewerRole', '');
  $('rOut').textContent = p.ok ? 'The package verified: every file matches.' : `The package did NOT verify (${p.problems.length} problem(s)). Your review will record that.`;
  $('rOut').className = 'small ' + (p.ok ? 'good' : 'bad');
  $('rShow').hidden = true; $('rSign').disabled = false;
  $('dReview').showModal();
}
$('rClose').onclick = (ev) => { ev.preventDefault(); $('dReview').close(); };
$('rSign').onclick = async (ev) => {
  ev.preventDefault();
  const name = $('rName').value.trim(), verdict = $('rVerdict').value, remarks = $('rRemarks').value.trim();
  if (!name) { $('rName').focus(); toast("Give the reviewer's name"); return; }
  if (verdict !== 'approved' && !remarks) { $('rRemarks').focus(); toast('Write the remarks or objections'); return; }
  store.set('reviewer', name); store.set('reviewerRole', $('rRole').value.trim());
  const ts = stampSettings();
  $('rSign').disabled = true; $('rOut').className = 'small'; $('rOut').textContent = 'Signing' + ((ts.ots || ts.tsa) && !offline ? ' and timestamping' : '') + '…';
  try {
    const r = await GV.app.SignOffPackage({ reviewer: name, role: $('rRole').value.trim(), verdict, remarks }, ts.ots && !offline, offline ? '' : ts.tsa);
    $('rOut').className = 'small ' + (r.stamp_error ? 'bad' : 'good');
    $('rOut').textContent = `Signed. Reviewed package: ${r.path} (SHA-256 ${r.sha256.slice(0, 16)}…)`
      + (r.stamped ? ', timestamped' : '') + (r.stamp_error ? '. Timestamp failed: ' + r.stamp_error : '')
      + '. Send this file on; the original is unchanged.';
    $('rShow').hidden = false; $('rShow').onclick = (e) => { e.preventDefault(); GV.app.ShowInFolder(r.path); };
  } catch (e) { $('rOut').className = 'small bad'; $('rOut').textContent = String(e.message || e); $('rSign').disabled = false; }
};

// ---------- following bridges ----------
// Transaction hashes on an entity: its own value if it is an EVM or Solana
// transaction, and those recorded on its links (at most 40).
// The transactions to follow from entity k, each with its chain when known:
// the link's own network, else the entity's. At most 40.
function bridgeTxs(k) {
  const out = new Map(), d = graph.getNodeAttribute(k, 'd'), v = d.label;
  const netOf = (props) => ((props || []).find((p) => /^(chain|network)$/i.test(p[0])) || [])[1] || '';
  const own = netOf(d.props) || (/^T[1-9A-HJ-NP-Za-km-z]{33}$/.test(v) ? 'tron' : '');
  // EVM and Solana hashes; Tron's are 64 hex digits without 0x (Bitcoin's look the same, so only on Tron).
  const ok = (h, net) => /^0x[0-9a-fA-F]{64}$/.test(h) || /^[1-9A-HJ-NP-Za-km-z]{80,90}$/.test(h) || (/^tron$/i.test(net) && /^[0-9a-fA-F]{64}$/.test(h));
  if (ok(v, own)) out.set(v, own);
  if (/^(bc1|[13])/.test(v)) return [];
  graph.forEachEdge(k, (e, a) => {
    const net = netOf(a.p) || own;
    const hashes = a.tx ? Object.keys(a.tx.rows) : (a.p || []).filter((p) => /hash/i.test(p[2] || p[0])).flatMap((p) => String(p[1]).split(/[\s,;]+/));
    for (const h of hashes) if (out.size < 40 && ok(h, net) && !out.has(h)) out.set(h, net);
  });
  return [...out].map(([tx, network]) => ({ tx, network: network.toLowerCase() }));
}
async function followBridge(k) {
  if (blocked('crawl')) return;
  if (offline) { toast('Offline: bridge explorers are online services'); return; }
  const txs = bridgeTxs(k);
  const b = $('bridgeV'); if (b) { b.disabled = true; b.textContent = `Asking about ${txs.length} transaction${txs.length === 1 ? '' : 's'}…`; }
  const ts = stampSettings();
  let r;
  try { r = await GV.app.BridgeLookup(txs, ts.ots, ts.tsa); } catch (e) { toast(String(e.message || e)); if (b) { b.disabled = false; b.textContent = 'Follow bridge'; } return; }
  const from = graph.getNodeAttribute(k, 'd').label;
  const nodes = [], edges = [], ids = new Map();
  const node = (label, type, props) => {
    const key = label.toLowerCase();
    if (!ids.has(key)) {
      ids.set(key, 'b' + ids.size);
      nodes.push({ id: ids.get(key), label, type, props: props || [] });
    }
    return ids.get(key);
  };
  let n = 0;
  for (const res of r.results) for (const h of res.hops) {
    n++;
    const src = h.direction === 'in' ? (h.to || from) : (h.from || from);
    let other = h.direction === 'in' ? (h.from || h.src_tx) : (h.to || h.dst_tx);
    // Same address on both chains (common with EVM wallets): show the other
    // chain's transaction instead of a loop.
    if (other && other.toLowerCase() === String(src).toLowerCase()) other = h.direction === 'in' ? h.src_tx : (h.dst_tx || '');
    if (!other) continue;
    const otherChain = h.direction === 'in' ? h.src_chain : h.dst_chain;
    const isTx = other === h.dst_tx || other === h.src_tx;
    const otherProps = [['Chain', otherChain], ['Reached through', h.bridge + (h.app ? ' (' + h.app + ')' : '')]];
    if (isTx && h.to) otherProps.push(['Recipient', h.to]);
    const o = node(other, isTx ? 'Transaction' : 'Address', otherProps);
    const s = node(src, 'Address');
    const props = [
      ['Bridge', h.bridge + (h.app ? ' · ' + h.app : '')], ['From chain', h.src_chain], ['To chain', h.dst_chain],
      ['Source transaction', h.src_tx], ['Destination transaction', h.dst_tx || 'not given'], ['Status', h.status || ''],
      ['Time', h.time || ''], ['Explorer', h.link || ''], ['Evidence', r.run_dir + '/audit.jsonl'],
    ];
    if (h.amount) props.push(['Amount', (h.amount + ' ' + (h.token || '')).trim()]);
    const lab = `${h.bridge} ${h.src_chain} → ${h.dst_chain}` + (h.amount ? ' · ' + h.amount + (h.token && h.token.length < 10 ? ' ' + h.token : '') : '');
    if (h.direction === 'in') edges.push({ s: o, t: s, label: lab, props }); else edges.push({ s, t: o, label: lab, props });
  }
  if (b) { b.disabled = false; b.textContent = 'Follow bridge'; }
  if (!n) { toast(`No cross-chain transfer found in ${txs.length} transaction${txs.length === 1 ? '' : 's'} (LayerZero, Wormhole, Across, Circle CCTP, deBridge)`); return; }
  merge({ nodes, edges, format: 'Bridge lookup' }, 'bridges', 'add');
  toast(`${n} cross-chain transfer${n === 1 ? '' : 's'} added. Evidence: ${r.run_dir}`);
}
}
