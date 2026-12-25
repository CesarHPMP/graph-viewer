// Tool panels of the viewer: OSINT, tag library, watched addresses, saved
// traces, offline mode, reviewer sign-off and following bridges. Loaded after
// app.js, whose top-level names it shares; it also starts the app.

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
// The networks of an EVM address's links, most used first and joined by ";". A
// bridge link names the chain at each end; one that names none is Ethereum's.
function linkNetworks(k) {
  if (chainOf(nodeLabel(k)) !== 'eth') return '';
  const uses = new Map();
  graph.forEachEdge(k, (e, a, s) => {
    const names = ['network', s === k ? 'From chain' : 'To chain'];
    const name = String(((a.p || []).find((p) => names.includes(p[2] || p[0])) || [])[1] || 'ethereum').toLowerCase().replace(/[,;]/g, ' ');
    uses.set(name, (uses.get(name) || 0) + 1);
  });
  return [...uses].sort((x, y) => y[1] - x[1]).map(([name]) => name).join(';');
}
$('oRun').onclick = async (ev) => {
  ev.preventDefault();
  if (proc) { GV.app.StopCrawl(); return; }
  const cid = caseId(), targets = osintTargets();
  if (!targets.length) { toast('No Bitcoin, Ethereum or Tron addresses to look up'); return; }
  const v = (id) => $(id).value.trim();
  if ($('oRemember').checked) { store.set('ghToken', v('oGh')); store.set('caKey', v('oCa')); if (v('oEth')) store.set('ethKey', v('oEth')); if (v('oTron')) store.set('tronKey', v('oTron')); }
  else { store.set('ghToken', ''); store.set('caKey', ''); }
  logTarget = 'oLog'; $('oLog').textContent = '';
  const setRun = (on) => { $('oRun').textContent = on ? 'Stop' : 'Run OSINT'; $('oRun').classList.toggle('danger', on); };
  try {
    const dir = await GV.app.NewRunDir('osint');
    const rows = ['address,role,network'];
    for (const k of targets) { const d = graph.getNodeAttribute(k, 'd'); rows.push([d.label, d.type, linkNetworks(k)].map(csvCell).join(',')); }
    await GV.app.WriteTextFile(dir + '/addresses.csv', rows.join('\n') + '\n');
    const A = ['--nodes', dir + '/addresses.csv', '--out', dir + '/osint.csv', '--limit', v('oLimit') || '300', '--chainabuse-limit', v('oCaLimit') || '5'];
    const keys = [];
    const key = (flag, val) => { if (val) { keys.push(val); A.push(flag, '__KEY' + (keys.length > 1 ? keys.length : '') + '__'); } };
    key('--etherscan-key', v('oEth')); key('--trongrid-key', v('oTron')); key('--github-token', v('oGh')); key('--chainabuse-key', v('oCa'));
    const skip = [];
    if (!$('oOfac').checked) skip.push('ofac');
    if (!$('oBal').checked) skip.push('balance');
    if (!$('oNames').checked) skip.push('cryptolabel', 'tags');
    if (!$('oMent').checked) skip.push('mentions');
    if (!$('oLib').checked) skip.push('library');
    if (offline) { for (const x of ['balance', 'cryptolabel', 'tags', 'mentions', 'github', 'chainabuse']) if (!skip.includes(x)) skip.push(x); }
    if (skip.length) A.push('--skip', ...skip);
    if (store.get('btcSrc', 'blockstream') !== 'blockstream') A.push('--api-base', btcSource(store.get('btcSrc', 'blockstream')));
    if (store.get('reuse', '')) A.push('--reuse', store.get('reuse', ''));
    A.push('--audit', dir);
    const ts = stampSettings(); if (ts.ots && !offline) A.push('--ots'); if (ts.tsa && !offline) A.push('--tsa', ts.tsa);
    if (offline) log('Offline: only the tag library and the saved copy of the OFAC list are used.\n');
    const shown = A.map((a) => (/^__KEY\d*__$/.test(a) ? '***' : shq(a)));
    step('osint started', { run_folder: dir, addresses: targets.length, args: shown }, cid);
    log('$ graph-viewer osint ' + shown.join(' ') + '\n\n');
    setRun(true); proc = true;
    crawlEnd = async (d) => {
      crawlEnd = null; proc = null; setRun(false);
      log('\n' + (d.stopped ? 'Stopped.' : d.error ? 'Failed: ' + d.error : 'Finished.') + (d.have ? ' Adding the findings to the graph…\n' : ' No output file was written.\n'));
      logTarget = 'cLog';
      if (!d.have) return;
      let text = ''; try { text = await GV.app.ReadTextFile(d.edges); } catch (e) { log(String(e)); return; }
      if (!await readyFor(cid)) return;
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
// Each OSINT source, the columns it fills and the flags they can raise, but for
// R.NAME_FLAGS, which follow from the names left after a merge. The
// last one is how versions before v0.48.0 wrote all mentions together.
const OSINT_SOURCES = {
  ofac: [['ofac_entity', 'ofac_programs', 'sanctions_list'], ['SANCTIONED']],
  freeze: [['frozen', 'frozen_checked_at'], ['FROZEN']],
  'blacklist history': [['usdt_blacklist_history'], ['BLACKLIST_HISTORY']],
  activator: [['tron_activator', 'tron_activated_at', 'tron_activation_tx'], []],
  'contract code': [['delegated_to', 'delegated_checked_at', 'delegate_unverified', 'possible_sweeper', 'is_contract', 'is_contract_network'], ['DELEGATED', 'CONTRACT']],
  balance: [['balance', 'tx_count'], ['HIGH_BALANCE', 'EMPTIED']],
  'stablecoin balance': [['usdt_balance', 'usdc_balance'], ['HIGH_BALANCE']],
  'etherscan tags': [['etherscan_tag'], []],
  cryptolabel: [['owner_name', 'owner_category', 'owner_label'], []],
  github: [['github_mentions', 'github_urls'], ['GITHUB_MENTIONS']],
  chainabuse: [['chainabuse_reports', 'chainabuse_categories'], ['SCAM_REPORTS']],
  bitcointalk: [['bitcointalk_mentions', 'bitcointalk_links'], ['MENTIONED']],
  hackernews: [['hackernews_mentions', 'hackernews_links'], ['MENTIONED']],
  reddit: [['reddit_mentions', 'reddit_links'], ['MENTIONED']],
  web: [['web_mentions', 'web_links'], ['MENTIONED']],
  library: [['tag_label', 'tag_category', 'tag_abuse', 'tag_source', 'tag_pack', 'tag_confidence', 'tag_lastmod'], ['ABUSE', 'BLACKLIST_TAG', 'MIXER', 'DEFI']],
  'earlier mentions': [['mentions', 'mention_sources', 'mention_links'], ['MENTIONED']],
};
// What only holds on the network it was read from, so its name says which.
// is_contract keeps its name, which other tools read, and has a column for it.
const ON_NETWORK = ['freeze', 'blacklist history', 'contract code', 'balance', 'stablecoin balance'].flatMap((s) => OSINT_SOURCES[s][0]).filter((h) => !h.startsWith('is_contract'));
// An entity's OSINT properties after a run. found reads a column of the run's
// row. A source's results are replaced only where it answered or found
// something; the rest stay, with their flags and the date they were found.
function mergeOsint(props, found) {
  const old = new Map(props.map((p) => [p[2] || p[0], p])), was = (h) => (old.get(h) || [])[1] || '';
  const answered = osintChecked([['osint_checked', found('osint_checked')]]), dates = new Map([...osintChecked(props), ...answered]);
  const flags = new Set(found('osint_flags').split(' ')), results = [];
  const answers = (source) => (source === 'earlier mentions' ? answered.has('bitcointalk') && answered.has('hackernews') : answered.has(source));
  for (const [source, [cols, raises]] of Object.entries(OSINT_SOURCES)) {
    if (answers(source) || cols.some(found)) {
      const on = (h) => (ON_NETWORK.includes(h) && found('network') ? ' on ' + found('network') : '');
      for (const h of cols) if (found(h)) results.push([(h === 'balance' ? `balance (${found('balance_unit')})` : h) + on(h), found(h), h]);
      continue;
    }
    const kept = cols.filter((h) => old.has(h));
    if (!kept.length) continue;
    // Earlier versions asked only Ethereum, and didn't say so.
    const unnamed = (p) => found('network') && ON_NETWORK.includes(p[2]) && !p[0].includes(' on ');
    results.push(...kept.map((h) => old.get(h)).map((p) => (unnamed(p) ? [p[0] + ' on ethereum', p[1], p[2]] : p)));
    if (!dates.has(source)) dates.set(source, 'unknown'); // found before dates were kept
    // A count of 0, or links alone (possible mentions), raises no flag.
    if (kept.some((h) => !h.endsWith('_links') && +was(h) !== 0)) was('osint_flags').split(' ').filter((f) => raises.includes(f)).forEach((f) => flags.add(f));
  }
  R.NAME_FLAGS.forEach((f) => flags.delete(f));
  R.nameFlags(results).forEach((f) => flags.add(f));
  const missing = new Set([was('osint_unchecked').replace(/network [^,]*/g, ''), found('osint_unchecked')].join(', ').split(', ').filter((s) => s && !answered.has(s)));
  const summary = [['osint_flags', [...flags].join(' ').trim()], ['osint_checked', [...dates].map((d) => d.join(' ')).join('\n')],
    ['osint_unchecked', [...missing].join(', ')], ['osint_errors', found('osint_errors')]];
  const mine = new Set([...summary.map(([h]) => h), ...Object.values(OSINT_SOURCES).flatMap(([cols]) => cols)]);
  return [...props.filter((p) => !mine.has(p[2] || p[0])), ...summary.filter(([, v]) => v).map(([h, v]) => [h, v, h]), ...results];
}
function applyOsint(rows) {
  if (rows.length < 2) return { updated: 0, flagged: 0, sanctioned: 0 };
  const H = rows[0], col = (h) => H.indexOf(h);
  const byValue = new Map();
  graph.forEachNode((k, a) => byValue.set(a.d.label.toLowerCase(), k));
  let updated = 0, flagged = 0, sanctioned = 0;
  const before = [];
  for (let r = 1; r < rows.length; r++) {
    const row = rows[r], k = byValue.get(String(row[col('address')] || '').toLowerCase());
    if (!k) continue;
    const d = graph.getNodeAttribute(k, 'd');
    before.push([k, JSON.parse(JSON.stringify(d))]);
    updated++;
    d.props = mergeOsint(d.props, (h) => String(row[col(h)] ?? '').replace(/^'(?=[=+\-@])/, '').replace(/^False$/, '')); // see SafeCell
    d.notes = R.currentNotes(d.notes, before[before.length - 1][1].props, d.props);
    const flags = row[col('osint_flags')] || '', label = row[col('label')] || '';
    if (/SANCTIONED|FROZEN|BLACKLIST_HISTORY|DELEGATED|SCAM_REPORTS|ABUSE|BLACKLIST_TAG|MIXER|DEFI|MENTIONED|LABEL_CONFLICT|EXCHANGE|NAMED|GITHUB_MENTIONS|HIGH_BALANCE/.test(flags)) flagged++;
    if (/SANCTIONED/.test(flags)) { sanctioned++; if (!/OFAC/.test(d.notes || '')) d.notes = label + (d.notes ? ' · ' + d.notes : ''); }
    else if (label && (!d.notes || /\(black_list\)$/.test(d.notes))) d.notes = label; // the local check's note of a blacklist names nobody
    R.correctConflict(d); // a label from an earlier run
  }
  searchIndex = null;
  pushUndo('OSINT findings', () => { for (const [k, d] of before) if (graph.hasNode(k)) graph.setNodeAttribute(k, 'd', d); searchIndex = null; });
  applyFilters(); refresh(); scheduleSave();
  return { updated, flagged, sanctioned };
}
// ---------- tag library ----------
// Who an address belongs to, from the local library of TagPacks. Matching
// happens in the desktop app; nothing is sent anywhere.
let tagMatches = new Map(), depositGuesses = new Map(), depositClusters = new Map(), sanctions = { found: new Map() };
// The exchange an entity belongs to and who says so, from library tags or OSINT names.
function exchangeNamed(k) {
  const d = graph.getNodeAttribute(k, 'd');
  const ts = tagMatches.get(d.label) || [];
  const t = ts.find((x) => !x.abuse && R.isExchange(x.category, x.label));
  if (t) return [(t.actor || t.label.split(/:?\s/)[0]).toLowerCase(), R.tagSource(t)];
  const [, exchange, source] = R.attributions(d.props).find(([, x]) => x) || ['', '', ''];
  return [exchange.toLowerCase(), source];
}
const exchangeOf = (k) => exchangeNamed(k)[0];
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
// The transactions between an exchange's entity, or a likely deposit, and any
// other, for the report's section 5-G: one row per transaction, address and
// direction. Links the filters hide count too; fake tokens and poisoning don't.
function exchangeContacts() {
  const who = new Map(), guesses = findDeposits(), found = new Map(), most = 500;
  graph.forEachNode((k) => { const e = exchangeOf(k); if (e) who.set(k, e); });
  for (const [k, e] of guesses) who.set(k, e + ' (provável depósito)');
  graph.forEachEdge((e, a, s, t) => {
    if (s === t || isFake(a)) return;
    const hashes = (a.p || []).find((p) => p[2] === 'hashes' || p[0] === 'Transaction hashes');
    const txs = a.tx ? Object.entries(a.tx.rows) : [[hashes ? hashes[1] : '\u0000', [1, a.amt, a.t0]]];
    const valued = a.tx ? a.tx.hasV : a.amt >= 0;
    for (const [k, other] of [[s, t], [t, s]]) {
      if (!who.has(k) || (guesses.has(k) && k === s)) continue; // a likely deposit pays only its exchange, which has the row
      for (const [hash, [, amount, date, , put, got]] of txs) {
        const known = hash[0] !== '\u0000', id = [k, k === t, known ? hash : e + hash, a.unit].join('\u0000');
        const row = found.get(id) || { exchange: who.get(k), source: exchangeNamed(k)[1], address: nodeLabel(k), received: k === t, other: nodeLabel(other), others: 0, tx: known ? hash : '', date: '', amount: null, unit: a.unit };
        const at = parseTime(date);
        if (!isNaN(at)) row.date = new Date(at).toISOString().replace('T00:00:00.000Z', ''); // midnight is a date without a time
        if (valued) row.amount = +(row.amount + amount).toPrecision(15);
        row.total ??= k === t ? got : put;
        row.others++;
        found.set(id, row);
      }
    }
  });
  // A Bitcoin transaction's links can add up to more than went through the
  // address. Without its total (older graphs), no amount is claimed.
  for (const row of found.values()) {
    if (row.unit === 'BTC' && row.others > 1) row.amount = row.total === undefined ? null : Math.min(row.amount, row.total);
    delete row.total;
  }
  const guess = (r) => r.exchange.endsWith(')');
  const rows = [...found.values()].sort((x, y) => guess(x) - guess(y) || x.date.localeCompare(y.date));
  return { rows: rows.slice(0, most), more: Math.max(0, rows.length - most), btc_capped: meta.btcCapped, no_failed: meta.noFailed };
}
// Deposit clusters (Victor, 2020): an exchange gives each customer a deposit
// address of their own, so the EVM addresses that pay one are likely one
// customer. Anyone can pay one, though, the victim included, so this is a
// lead; the crawl's seed is left out. Only deposits a TagPack names, never guessed ones, and kept apart
// from common-input clusters (deposit_cluster, not cluster_id). Each member
// maps to the deposits it paid and its earliest funder in this graph.
function findDepositClusters() {
  const byValue = new Map(), out = new Map();
  graph.forEachNode((k, a) => byValue.set(a.d.label, k));
  const contract = (d) => d.props.some((p) => (p[0] === 'is_contract' && /^true$/i.test(p[1])) || (p[0] === 'contract_kind' && p[1]));
  for (const [v, ts] of tagMatches) {
    if (chainOf(v) !== 'eth' || !byValue.has(v) || !ts.some((t) => /\bdeposit\b/i.test(t.label))) continue;
    graph.forEachInNeighbor(byValue.get(v), (s, a) => {
      if (chainOf(a.d.label) !== 'eth' || a.d.type === 'SEED' || tagMatches.has(a.d.label) || contract(a.d)) return;
      const m = out.get(s) || { deposits: [], funder: '' };
      m.deposits.push(v); out.set(s, m);
    });
  }
  for (const [s, m] of out) {
    let first = Infinity;
    graph.forEachInEdge(s, (e, ea, src) => { if (ea.t0 < first) { first = ea.t0; m.funder = graph.getNodeAttribute(src, 'd').label; } });
  }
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
  try { m = (await GV.app.LocalMatch([v])).tags; } catch (e) { return; }
  const ts = m[v] || [];
  if (selected !== k || !ts.length) return;
  box.innerHTML = `<h2>Tag library · ${fmt(ts.length)}</h2>` + ts.slice(0, 8).map(tagLine).join('') + (ts.length > 8 ? `<p class="small">and ${fmt(ts.length - 8)} more</p>` : '');
}
// An EVM and a Tron address with the same 20 bytes are one private key.
// A contract has no private key, so it gets no mirror.
// Addresses the same private key controls on other chains: EVM and Tron
// share keys outright, and a spent Bitcoin input reveals its key (same_key_evm).
async function mirrorBox(k, v) {
  const prop = (key) => (graph.getNodeAttribute(k, 'd').props.find((p) => p[0] === key) || [])[1];
  if (/^true$/i.test(prop('is_contract')) || prop('contract_kind') || !GV.native) return;
  const evm = { eth: v, btc: prop('same_key_evm') }[chainOf(v)];
  const same = (a) => GV.app.SameKey(a).catch(() => '');
  let mirrors = [];
  if (evm) mirrors = [['eth', evm], ['tron', await same(evm)]];
  else if (chainOf(v) === 'tron') mirrors = [['eth', await same(v)]];
  const shown = mirrors.filter(([, m]) => m && m !== v);
  if (selected !== k || !shown.length || !$('mirrorBox')) return;
  $('mirrorBox').innerHTML = shown.map(([to, m], i) => `<h2>Same key on ${to === 'tron' ? 'Tron' : 'EVM networks'}</h2><div class="val lead">${esc(m)}</div>`
    + `<button class="btn sm edit" data-mirror="${i}">Crawl it</button>`).join('')
    + '<p class="small">If this is a wallet and not a contract, the same private key controls these addresses. That is a lead, not proof that the same person does.</p>';
  $('mirrorBox').querySelectorAll('[data-mirror]').forEach((b) => {
    const [to, m] = shown[b.dataset.mirror];
    b.onclick = () => { step('same-key mirror', { of: v, address: m }); openCrawler(to, m); };
  });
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
// Every entity's label, whatever its network: local matches are exact.
const graphLabels = () => graph.mapNodes((k, a) => a.d.label);
// The graph's entities on the saved OFAC list, for the case report. A check
// that failed says so, never that nothing is listed.
const addressForm = /^(?!(0x)?[0-9a-f]{64}$)[0-9a-z:]{25,}$/i; // of any network, but not a transaction hash
async function sanctionsCheck() {
  const vals = graphLabels();
  const m = await GV.app.LocalMatch(vals).catch((e) => ({ error: String(e.message || e) }));
  return { entities: vals.length, addresses: vals.filter((v) => addressForm.test(v)).length, listed: m.sanctions || {}, list_saved: m.sanctions_as_of || '', list_sha256: m.sanctions_sha256 || '', error: m.error || '' };
}
// True once this graph was checked; false if it failed or another tab opened meanwhile.
async function tagCheckGraph() {
  const vals = graphLabels(), cid = caseId();
  let m = {};
  try { m = await GV.app.LocalMatch(vals); } catch (e) { $('tMatch').textContent = String(e.message || e); return false; }
  if (caseId() !== cid) return false;
  tagMatches = new Map(Object.entries(m.tags || {}));
  sanctions = { found: new Map(Object.entries(m.sanctions || {})), asOf: m.sanctions_as_of, sha256: m.sanctions_sha256 };
  const n = tagMatches.size;
  depositGuesses = findDeposits();
  depositClusters = findDepositClusters();
  let match = n ? `${fmt(n)} of ${fmt(vals.length)} entities are in the library.`
    : `None of the ${fmt(vals.length)} entities are in the library.`;
  if (depositGuesses.size === 1) match += ' One more looks like an exchange deposit address: everything it sends';
  else if (depositGuesses.size) match += ` ${fmt(depositGuesses.size)} more look like exchange deposit addresses: everything each sends`;
  if (depositGuesses.size) match += ' goes to one exchange. That is a guess, and is marked as one.';
  if (depositClusters.size) match += ` ${fmt(depositClusters.size)} addresses paid a deposit address a tag names, so each may be that exchange customer. Anyone can pay a deposit address, the victim or someone paying for something included: confirm with the exchange.`;
  match += !sanctions.asOf ? ' No sanctions list is saved yet: an OSINT run with OFAC on saves one.'
    : ` ${fmt(sanctions.found.size)} on the OFAC list saved ${sanctions.asOf.slice(0, 10)}${sdnOld()}.`;
  $('tMatch').textContent = match;
  return true;
}
// The local checks run after every crawl or import: the tag library and the
// saved sanctions list, matched on this computer, each match logged.
const unchecked = new Set(); // cases left before their checks ended: checked when shown again
async function localChecks() {
  if (!GV.native || viewOnly || !graph.order) return;
  const cid = caseId();
  unchecked.add(cid);
  if (!await tagCheckGraph()) return;
  unchecked.delete(cid);
  applyChecks();
}
// Labels typed by the examiner, as the case log has them: "entity label".
async function typedLabels() {
  const es = (await GV.app.CaseSteps(caseId(), ['add entity', 'edit entity']).catch(() => [])) || [];
  return new Set(es.filter((e) => !e.data.by).map(({ data: d }) => (d.after ? [d.after.label || d.entity, d.after.notes] : [d.value, d.notes]).join('\n')));
}
async function tagMineList() {
  const rows = [], typed = await typedLabels();
  graph.forEachNode((k, a) => { if (chainOf(a.d.label) && a.d.notes) rows.push([k, a.d]); });
  $('tMineScope').textContent = rows.length
    ? `Entities with a label (${fmt(rows.length)}). Only labels you typed are ticked: tick another only if it is your own finding.`
    : 'Give entities a label first (open an entity, type a label), then save them here.';
  $('tMine').style.display = rows.length ? '' : 'none';
  const mineRow = ([k, d]) => `<label><input type="checkbox" data-k="${esc(k)}" ${typed.has(d.label + '\n' + d.notes) && (!selected || selected === k) ? 'checked' : ''}>`
    + `<code>${esc(d.label)}</code><span>${esc(d.notes)}</span></label>`;
  $('tMine').innerHTML = rows.slice(0, 2000).map(mineRow).join('');
}
async function openTags() {
  if (!graph) return;
  if (!GV.native) { toast('The tag library is in the desktop app'); return; }
  $('tSaved').textContent = ''; $('tLog').style.display = 'none';
  if (!$('tCreator').value) $('tCreator').value = store.get('examiner', '');
  await tagMineList();
  $('dTags').showModal();
  try { tagStatus(await GV.app.TagsStatus()); } catch (e) { $('tStatus').textContent = String(e.message || e); }
  if (graph.order) tagCheckGraph(); else $('tMatch').textContent = 'Open a graph to check it.';
  $('xResult').textContent = '';
  crossFolders(await GV.app.CrossCaseFolders().catch(() => []));
}
$('tagsBtn').onclick = openTags;
// ---------- cross-case index ----------
function crossFolders(fs) {
  fs = fs || [];
  $('xFolders').innerHTML = fs.map((f, i) => `<div><code>${esc(f)}</code> <button class="btn sm" data-x="${i}">Remove</button></div>`).join('');
  $('xFolders').querySelectorAll('[data-x]').forEach((b) => {
    b.onclick = async (ev) => { ev.preventDefault(); crossFolders(await GV.app.CrossCaseRemove(caseId(), fs[b.dataset.x])); };
  });
  $('xLook').disabled = !fs.length;
}
$('xAdd').onclick = async (ev) => { ev.preventDefault(); try { crossFolders(await GV.app.CrossCaseAdd(caseId())); } catch (e) { toast(String(e.message || e)); } };
$('xLook').onclick = async (ev) => {
  ev.preventDefault();
  const vals = graphLabels().filter(chainOf);
  $('xResult').textContent = `Searching ${fmt($('xFolders').children.length)} folders…`;
  const hits = Object.entries(await GV.app.CrossCaseLookup(caseId(), vals, loadedFrom.folders, loadedFrom.hashes));
  $('xResult').innerHTML = !hits.length ? 'None of this graph\'s addresses are in those cases.'
    : hits.slice(0, 200).map(([v, hs]) => `<div><code>${esc(v)}</code> in ${hs.map((h) => esc(h.file)).join(', ')}</div>`).join('');
};
$('tClose').onclick = (ev) => { ev.preventDefault(); $('dTags').close(); };
GV.on('tags-progress', (line) => { const l = $('tLog'); l.style.display = ''; l.textContent += line + '\n'; l.scrollTop = l.scrollHeight; });
$('tUpdate').onclick = async (ev) => {
  ev.preventDefault();
  if (offline) { toast('Offline: go online to download the tag library'); return; }
  const b = ev.currentTarget; b.disabled = true; b.textContent = 'Downloading…';
  $('tLog').style.display = ''; $('tLog').textContent = 'Downloading GraphSense\'s public TagPacks from GitHub…\n';
  try { tagStatus(await GV.app.TagsUpdate(caseId())); await localChecks(); b.textContent = 'Downloaded'; }
  catch (e) { $('tLog').textContent += 'Failed: ' + (e.message || e) + '\n'; b.textContent = 'Download GraphSense\'s public tags'; }
  b.disabled = false;
};
// OpenSanctions' licence allows non-commercial use only: the user is told
// before downloading, and the lists are never bundled.
$('tOS').onclick = async (ev) => {
  ev.preventDefault();
  if (offline) { toast('Offline: go online to download the lists'); return; }
  const b = ev.currentTarget;
  if (!b.dataset.armed) {
    b.dataset.armed = '1'; b.textContent = 'Non-commercial use only: download?';
    $('tLog').style.display = ''; $('tLog').textContent = 'OpenSanctions data is licensed CC BY-NC 4.0: non-commercial use only (opensanctions.org/licensing). A listed address is a lead to confirm with the publisher.\n';
    return;
  }
  b.dataset.armed = ''; b.disabled = true; b.textContent = 'Downloading…';
  try { tagStatus(await GV.app.TagsOpenSanctions(caseId())); await localChecks(); b.textContent = 'Downloaded'; $('tLog').textContent += 'Done.\n'; }
  catch (e) { $('tLog').textContent += 'Failed: ' + (e.message || e) + '\n'; b.textContent = 'Download OpenSanctions crypto lists'; }
  b.disabled = false;
};
$('tImport').onclick = (ev) => { ev.preventDefault(); $('tFile').click(); };
$('tFile').onchange = async () => {
  const cid = caseId(), files = [...$('tFile').files]; $('tFile').value = '';
  $('tLog').style.display = ''; $('tLog').textContent = '';
  for (const f of files) {
    try {
      const p = await GV.app.TagsImport(cid, f.name, await f.text());
      $('tLog').textContent += `Imported ${f.name}: ${fmt(p.tags)} tags from "${p.title}" by ${p.creator || 'unknown'} (SHA-256 ${p.sha256})\n`;
    }
    catch (e) { $('tLog').textContent += `${f.name}: ${e.message || e}\n`; }
  }
  try { tagStatus(await GV.app.TagsStatus()); } catch (e) {}
  localChecks();
};
const sdnOld = () => (Date.now() - Date.parse(sanctions.asOf) > 30 * 864e5 ? ' (lista com mais de 30 dias: rode o OSINT para atualizar)' : '');
function applyChecks() {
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
      const v = ts.map((t) => t[f] || '').join('\n'); // a line per tag, so the columns stay in step
      if (v.trim()) props.push(['tag_' + f, v, 'tag_' + f]);
    }
    d.props = props;
    if (!d.notes) d.notes = (ts[0].label || ts[0].category) + (ts[0].category && ts[0].label ? ' (' + ts[0].category + ')' : '');
    n++;
  }
  // An address a newer list no longer has isn't sanctioned any more. A renamed
  // entity can't be matched, so it keeps what was found.
  const delisted = [];
  graph.forEachNode((k, { d }) => {
    const value = (h) => (d.props.find((p) => (p[2] || p[0]) === h) || [])[1] || '';
    const list = value('sanctions_list'), since = (list.match(/ as saved (\S+)/) || [])[1] || osintChecked(d.props).get('ofac');
    if (!value('ofac_entity') || sanctions.found.has(d.label) || !/^[\w:]{24,}$/.test(d.label)) return;
    if (!since || !sanctions.asOf || sanctions.asOf < since || list.includes(sanctions.sha256)) return;
    const was = JSON.parse(JSON.stringify(d));
    before.push([k, was]);
    d.props = d.props.filter((p) => !OSINT_SOURCES.ofac[0].includes(p[2] || p[0]))
      .map((p) => ((p[2] || p[0]) === 'osint_flags' ? [p[0], p[1].split(' ').filter((f) => f !== 'SANCTIONED').join(' '), p[2]] : p)).filter((p) => p[1]);
    d.notes = R.currentNotes(d.notes, was.props, d.props);
    delisted.push(d.label);
  });
  // A listing is a fact about the list, as of the day it was saved.
  for (const [v, ss] of sanctions.found) {
    const k = byValue.get(v); if (!k) continue;
    const d = graph.getNodeAttribute(k, 'd');
    before.push([k, JSON.parse(JSON.stringify(d))]);
    const flags = ((d.props.find((p) => (p[2] || p[0]) === 'osint_flags') || [])[1] || '').split(' ').filter((f) => f && f !== 'SANCTIONED');
    d.props = d.props.filter((p) => !['osint_flags', 'ofac_entity', 'ofac_programs', 'sanctions_list'].includes(p[2] || p[0]));
    d.props.push(['osint_flags', ['SANCTIONED', ...flags].join(' '), 'osint_flags'], ['ofac_entity', ss.map((s) => s.name).join('; '), 'ofac_entity'],
      ['ofac_programs', [...new Set(ss.flatMap((s) => s.programs || []))].join(' '), 'ofac_programs'],
      ['sanctions_list', `Listed on OFAC's SDN list as saved ${sanctions.asOf.slice(0, 10)} (SHA-256 ${sanctions.sha256})` + sdnOld(), 'sanctions_list']);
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
  const funded = new Map(); // earliest funder -> members, for the common-funder lead
  // A tagged funder (an exchange's hot wallet, say) funds everyone, so it is no lead.
  for (const m of depositClusters.values()) if (m.funder && !tagMatches.has(m.funder)) funded.set(m.funder, (funded.get(m.funder) || 0) + 1);
  for (const [k, m] of depositClusters) {
    const d = graph.getNodeAttribute(k, 'd');
    before.push([k, JSON.parse(JSON.stringify(d))]);
    d.props = d.props.filter((p) => !['deposit_cluster', 'deposit_cluster_note', 'common_first_funder'].includes(p[2] || p[0]));
    d.props.push(['deposit_cluster', m.deposits.map((v) => 'deposit:' + v).join('\n'), 'deposit_cluster'],
      ['deposit_cluster_note', 'Paid a deposit address a tag names, so may be that exchange customer. Anyone can pay one, the victim included: confirm with the exchange.', 'deposit_cluster_note']);
    if (funded.get(m.funder) > 1) d.props.push(['common_first_funder', m.funder + ' (earliest funder in this graph, shared with other deposit payers: a lead)', 'common_first_funder']);
    n++;
  }
  // Count only entities the checks changed, so a re-import logs nothing new.
  const sig = (d) => JSON.stringify([d.notes, d.props.map(String).sort()]);
  const first = new Map(before.slice().reverse());
  n = [...first].filter(([k, d]) => graph.hasNode(k) && sig(d) !== sig(graph.getNodeAttribute(k, 'd'))).length;
  if (!n) { if (sdnOld()) toast('Local checks: nothing new' + sdnOld()); return; }
  searchIndex = null;
  pushUndo('Tags from the library', () => { for (const [k, d] of before.reverse()) if (graph.hasNode(k)) graph.setNodeAttribute(k, 'd', d); searchIndex = null; });
  applyFilters(); refresh(); scheduleSave();
  const deposits = [...depositGuesses].map(([k, e]) => [graph.hasNode(k) ? graph.getNodeAttribute(k, 'd').label : k, e]);
  const exchanges = [];
  graph.forEachNode((k, a) => { const e = exchangeOf(k); if (e) exchanges.push([a.d.label, e]); });
  step('tags applied', { automatic: true, entities: n, values: [...tagMatches.keys()].slice(0, 500), more_values: Math.max(0, tagMatches.size - 500),
    sanctioned: [...sanctions.found].slice(0, 500).map(([v, ss]) => [v, ss.map((s) => s.name)]), no_longer_sanctioned: delisted, sanctions_list_saved: sanctions.asOf || '', sanctions_list_sha256: sanctions.sha256 || '',
    likely_deposits: deposits, exchanges: exchanges.slice(0, 500) });
  if (depositClusters.size) step('deposit clusters', { members: [...depositClusters].slice(0, 500).map(([k, m]) => [graph.getNodeAttribute(k, 'd').label, m.deposits, m.funder]) });
  toast(`Local checks: ${fmt(n)} entities tagged` + (sanctions.found.size ? ` · ${fmt(sanctions.found.size)} SANCTIONED` : '') + sdnOld());
  if (selected) renderDetails(selected);
}
$('tSave').onclick = async (ev) => {
  ev.preventDefault();
  if (blocked('save tags')) return;
  const v = (id) => $(id).value.trim();
  if (!v('tTitle') || !v('tCreator') || !v('tSource')) { toast('Fill in the title, your name and the evidence'); return; }
  const rows = [...$('tMine').querySelectorAll('input:checked')].map((i) => graph.hasNode(i.dataset.k) && graph.getNodeAttribute(i.dataset.k, 'd')).filter(Boolean);
  if (!rows.length) { toast('Tick at least one entity'); return; }
  store.set('examiner', v('tCreator'));
  try {
    const w = await GV.app.TagsWrite(caseId(), { title: v('tTitle'), creator: v('tCreator'), source: v('tSource'), confidence: v('tConf'), category: v('tCat'), abuse: v('tAbuse'), description: '' },
      rows.map((d) => ({ address: d.label, currency: tagCurrency(d.label), label: d.notes, category: v('tCat'), source: v('tSource'), context: '' })));
    $('tSaved').innerHTML = `Saved ${fmt(w.tags)} tags to <code>${esc(w.path)}</code> (SHA-256 <code>${esc(w.sha256)}</code>). <button class="btn sm" id="tCopy">Save a copy to share…</button>`;
    $('tCopy').onclick = async (e2) => {
      e2.preventDefault();
      try { await downloads.save({ caseId: caseId(), filename: w.path.split('/').pop(), data: w.content }); e2.target.textContent = 'Saved'; }
      catch (e3) { e2.target.textContent = 'Not saved'; }
    };
    GV.app.TagsStatus().then(tagStatus).catch(() => {});
  } catch (e) { $('tSaved').textContent = 'Not saved: ' + (e.message || e); }
};
// ---------- watched addresses ----------
let watchAll = [], watchTimer = null;
function watchLoaded(s) { watchAll = s.entries || []; }
if (GV.native) GV.app.WatchList().then(watchLoaded).catch(() => {});
const watchMine = () => watchAll.filter((e) => !e.case || e.case === caseId()); // this tab's case, and entries from before cases
const isWatched = (v) => watchMine().some((e) => e.address.toLowerCase() === String(v).toLowerCase());
function wLog(t) { const l = $('wLog'); l.style.display = ''; l.textContent += t + '\n'; l.scrollTop = l.scrollHeight; }
function watchRows() {
  const es = watchMine();
  $('wList').innerHTML = es.length ? es.map((e) => {
    const l = e.last;
    let st = 'not checked yet';
    if (l) {
      st = `${l.amount} ${esc(l.unit)}` + (l.usdt ? ' · ' + l.usdt + ' USDT' : '') + (l.usdc ? ' · ' + l.usdc + ' USDC' : '') + (l.tx_count ? ' · ' + fmt(l.tx_count) + ' tx' : '')
        + ` · checked ${esc(l.checked.slice(0, 16).replace('T', ' '))} UTC`;
    }
    return `<label><code title="${esc(e.address)}">${esc(e.address)}</code>`
      + `<span>${esc(e.note || '')}<br><span class="small">${st}</span></span>`
      + `<button class="btn sm" data-unw="${esc(e.address)}">Stop</button></label>`;
  }).join('') : '<p class="small">No addresses are watched.</p>';
  $('wList').querySelectorAll('[data-unw]').forEach((b) => {
    b.onclick = async (ev) => {
      ev.preventDefault();
      watchLoaded(await GV.app.WatchRemove(caseId(), b.dataset.unw));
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
  if (!watchAll.length) { if (!auto) toast('No addresses are watched'); return; }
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
  const d = graph.getNodeAttribute(k, 'd'), cid = caseId();
  try {
    watchLoaded(isWatched(d.label) ? await GV.app.WatchRemove(cid, d.label) : await GV.app.WatchAdd(cid, d.label, d.notes || ''));
    toast(isWatched(d.label) ? 'Watching ' + d.label + '. Open Watch to set alerts.' : 'Stopped watching');
  } catch (e) { toast(String(e.message || e)); }
  if (caseId() === cid && graph.hasNode(k)) renderDetails(k);
}

// ---------- saved traces ----------
// A trace worth keeping: its hops, amounts, dates and transaction hashes go
// into the case log (and so into the report) and can be shown again later.
// Value in reais at the time: each USDT or USDC transaction of a link times
// the BCB PTAX selling rate of its day in Brasília (the last bulletin before
// it on weekends and holidays). The PTAX answer is kept as evidence.
const ptaxBRL = new Map(); // link -> { brl: "R$ 1.234,56", ptax: "4,9710 (bulletin 2024-02-15 15:48:58)…", missing }
const brazilDay = (ms) => new Date(ms).toLocaleDateString('en-CA', { timeZone: 'America/Sao_Paulo' });
const isUSD = (ea) => ea.tx && /^(USDT|USDC)$/.test(ea.unit);
async function valueInBRL(edges) {
  const links = edges.map(([e]) => e).filter((e) => e && isUSD(graph.getEdgeAttributes(e)));
  const rowsOf = (e) => Object.values(graph.getEdgeAttribute(e, 'tx').rows);
  const days = [...new Set(links.flatMap((e) => rowsOf(e).map((x) => parseTime(x[2])).filter((t) => !isNaN(t)).map(brazilDay)))];
  if (!days.length) { toast('No dated USDT or USDC transaction on this path'); return; }
  if (offline) { toast('Offline: PTAX is an online service of the Banco Central'); return; }
  let r;
  try { r = await GV.app.PTAX(caseId(), days); } catch (e) { toast('PTAX lookup failed: ' + (e.message || e)); return; }
  if (!links.every((e) => graph.hasEdge(e))) return; // another tab was opened
  const rate = new Map(r.rates.map((x) => [x.day, x]));
  for (const e of links) {
    let brl = 0, missing = 0; const used = new Set();
    for (const [, v, d] of rowsOf(e)) {
      const x = rate.get(brazilDay(parseTime(d)));
      if (x) { brl += v * x.sell; used.add(`${x.sell.toFixed(4).replace('.', ',')} (boletim ${x.bulletin.slice(0, 19)})`); } else missing++;
    }
    ptaxBRL.set(e, { brl: brl.toLocaleString('pt-BR', { style: 'currency', currency: 'BRL' }), ptax: [...used].join('; '), missing });
  }
}
function traceRecord(name, nodes, edges, how) {
  const prop = (ea, key, name) => ((ea.p || []).find((x) => x[2] === key || x[0] === name) || [])[1] || '';
  return {
    name, direction: how, saved_at: new Date().toISOString(), graph: meta.label || '', btc_capped: meta.btcCapped, no_failed: meta.noFailed, bottleneck: bottleneck(edges, how), swaps: swaps(edges, how), shape: shape(edges, how)?.metrics,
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
        const b = ptaxBRL.get(edges[i][0]);
        if (b) Object.assign(h.link, { brl: b.brl, ptax: b.ptax, brl_missing: String(b.missing) });
      }
      return h;
    }),
  };
}
// Saved traces are the case log's own "trace saved" entries, less the
// withdrawn ones: nothing to keep in step, no cap, and none from other cases.
async function savedTraces() {
  const es = (await GV.app.CaseSteps(caseId(), ['trace saved', 'trace withdrawn'])) || [];
  const gone = new Set(es.map((e) => e.kind === 'trace withdrawn' && e.data.trace));
  return es.filter((e) => e.kind === 'trace saved' && !gone.has(e.hash)).map((e) => ({ ...e.data, hash: e.hash }));
}
async function saveTrace(name, nodes, edges, how) {
  if (!name) { toast('Give the trace a name'); $('pName').focus(); return; }
  if (!GV.native) { toast('Saving a trace needs the desktop app: it goes into the case log'); return; }
  const t = traceRecord(name, nodes, edges, how);
  let hash;
  try { hash = await GV.app.LogStep(caseId(), 'trace saved', t); } catch (e) { $('pSaved').textContent = 'Not saved: ' + (e.message || e); return; }
  $('pSaved').textContent = `Saved "${name}" (${t.hops.length - 1} hops) in the case log, entry ${hash.slice(0, 16)}…`
    + ' Find it again under Saved traces in the Export dialog.';
}
// Saved traces in the Export dialog. Withdrawing one is a logged step: the
// report keeps the trace, struck, as the log does.
async function showSavedTraces() {
  const opening = $('expList').firstElementChild;
  let traces;
  try { traces = await savedTraces(); } catch (e) { toast('Saved traces unavailable: ' + (e.message || e)); return; }
  if (!traces.length || !opening.isConnected) return;
  const box = document.createElement('div'); box.className = 'exp';
  box.innerHTML = '<div style="flex:1"><b>Saved traces</b><p class="small">Each is in the case log, so the report lists its hops, amounts, dates and transaction hashes.</p>'
    + traces.map((t, i) => '<div class="row nw" style="justify-content:space-between;margin-top:4px">'
      + `<span>${esc(t.name)} <span class="small">· ${t.hops.length - 1} hops · ${esc(t.saved_at.slice(0, 16).replace('T', ' '))}</span></span>`
      + `<span class="row nw"><button class="btn sm" data-tr="${i}">Show</button>`
      + `<button class="btn sm" data-trx="${i}" title="Withdraw: logged, and the report shows it struck">×</button></span></div>`).reverse().join('') + '</div>';
  $('expList').append(box);
  box.querySelectorAll('[data-tr]').forEach((b) => { b.onclick = () => showTrace(traces[+b.dataset.tr]); });
  box.querySelectorAll('[data-trx]').forEach((b) => {
    b.onclick = async () => {
      const t = traces[+b.dataset.trx];
      try { await GV.app.LogStep(caseId(), 'trace withdrawn', { trace: t.hash, name: t.name }); } catch (e) { toast('Not withdrawn: ' + (e.message || e)); return; }
      b.closest('.row').parentElement.remove();
    };
  });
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
async function judgeFinding(k, verdict) {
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
  renderDetails(k);
  const logged = await step('finding ' + verdict, { entity: d.label, finding: what, basis: why });
  toast(`Finding ${verdict}` + (logged ? ' and logged' : ', but NOT in the case log'));
}

// An exchange's answer to a court order: each transaction it reports is
// confirmed (in the graph, touching the address it names), contradicting (in
// the graph, but not touching that address, which may only mean the crawl
// missed that output) or not in the graph, which the
// report lists as an open lead. Client CPF/CNPJ is masked in labels.
// Each transaction in the graph -> the values (lower case) of the entities
// its links touch. Hashes are matched without case or a 0x prefix.
const normTx = (h) => String(h || '').trim().toLowerCase().replace(/^0x/, '');
function txEnds() {
  const ends = new Map();
  graph.forEachEdge((e, a, s, t) => {
    for (const h of Object.keys((a.tx && a.tx.rows) || {})) {
      const set = ends.get(normTx(h)) || new Set();
      set.add(nodeLabel(s).toLowerCase()); set.add(nodeLabel(t).toLowerCase()); ends.set(normTx(h), set);
    }
  });
  return ends;
}
function checkExchangeReply(f) {
  if (!graph || !graph.order) { toast('Load the case graph first, then the exchange reply'); return; }
  const ends = txEnds();
  const byValue = new Map(); graph.forEachNode((k, a) => byValue.set(a.d.label.toLowerCase(), k));
  const fmtd = /\b\d{3}\.\d{3}\.\d{3}-\d{2}\b|\b\d{2}\.\d{3}\.\d{3}\/\d{4}-\d{2}\b/g; // as in withMaskedIds
  const words = { confirmed: 'confirmed', other_address: "address not on this tx's links in the graph", not_in_graph: 'not in the graph (open lead)' };
  const rows = [], count = { confirmed: 0, other_address: 0, not_in_graph: 0 };
  for (const r of f.rows.slice(1)) {
    const tx = (r[f.map.hash] || '').trim(), addr = (r[f.map.id] || '').trim();
    if (!tx || !addr) continue;
    const touched = ends.get(normTx(tx));
    const status = !touched ? 'not_in_graph' : touched.has(addr.toLowerCase()) ? 'confirmed' : 'other_address';
    const client = f.map.label >= 0 ? (r[f.map.label] || '').trim() : '';
    const masked = client.replace(fmtd, (m) => R.maskDoc(m, m.length === 14 ? '1' : '2')).replace(/\b\d{9,14}\b/g, (m) => R.maskDoc(m));
    count[status]++; rows.push([tx, addr, status, masked]);
    const k = byValue.get(addr.toLowerCase());
    if (!k) continue;
    const d = JSON.parse(JSON.stringify(graph.getNodeAttribute(k, 'd')));
    const add = (p) => { if (!d.props.some((x) => x[0] === p[0] && x[1] === p[1])) d.props.push(p); }; // a re-import adds nothing twice
    add(['Exchange reply', `${words[status]}: tx ${tx}${masked ? ' · client ' + masked : ''} (${f.name})`]);
    if (client) add(['Exchange client (CPF/CNPJ completo)', client]);
    if (status === 'confirmed' && masked && !d.notes) d.notes = masked;
    editNode(k, d, 'exchange reply');
  }
  step('exchange reply', { file: f.name, ...count, rows });
  toast(`Exchange reply: ${fmt(count.confirmed)} confirmed, ${fmt(count.other_address)} on another address, ${fmt(count.not_in_graph)} not in the graph`);
}

// A seizure into a state-held wallet: logged for the report's inventory, with
// the BRL value at the PTAX rate of its day for USDT and USDC, and the
// address watched so any movement alerts.
async function recordSeizure(k, s) {
  if (blocked('record a seizure')) return;
  const amount = R.parseNumber(s.amount, s.amount.includes(',')); // 1.500,00 and 1500.00 alike
  if (/^\d{1,3}\.\d{3}$/.test(s.amount.trim())) { toast('Ambiguous amount: write 1500 or 1,5'); return; }
  if (!s.asset || !(amount > 0) || !s.date) { toast('Give the asset, the amount and the date'); return; }
  const cid = caseId(), d = graph.getNodeAttribute(k, 'd'), rec = { address: d.label, ...s, amount, asset: s.asset.trim().toUpperCase() };
  let watched = isWatched(d.label), watchNote = ' and the address is watched';
  const touched = s.txid && txEnds().get(normTx(s.txid)); // catches a mistyped transaction
  if (s.txid) rec.txid_in_graph = !touched ? 'not in the graph' : touched.has(d.label.toLowerCase()) ? 'touches this address' : 'in the graph, not touching this address';
  if (/^(USDT|USDC)$/.test(rec.asset) && !offline) {
    try {
      const x = (await GV.app.PTAX(cid, [s.date])).rates[0];
      if (x) Object.assign(rec, { brl: (amount * x.sell).toLocaleString('pt-BR', { style: 'currency', currency: 'BRL' }), ptax: `${x.sell.toFixed(4).replace('.', ',')} (boletim ${x.bulletin.slice(0, 19)})` });
    } catch (e) { toast('PTAX lookup failed; recorded without the BRL value'); }
  }
  if (!watched) { try { watchLoaded(await GV.app.WatchAdd(cid, d.label, d.notes || 'apreensão')); watched = true; } catch (e) { watchNote = `, but it can't be watched: ${e.message || e}`; } }
  if (!await step('asset seized', { ...rec, watched }, cid)) { toast('Seizure NOT recorded: it is not in the case log'); return; }
  toast('Seizure recorded' + watchNote);
  if (!await readyFor(cid)) return;
  const node = nodeNamed(d.label);
  if (!node) return;
  const nd = JSON.parse(JSON.stringify(graph.getNodeAttribute(node, 'd')));
  nd.props.push(['Seizure', `${rec.amount} ${rec.asset} on ${rec.date}${rec.brl ? ' (' + rec.brl + ')' : ''}, depositary ${rec.depositary || 'not given'}`]);
  editNode(node, nd);
}

// Quesitos: the court's numbered questions, each with the examiner's own
// answer and the saved traces and entities (their findings and attachments)
// it rests on. Logged, so the report can list them with those entries'
// hashes. Writing the same number again replaces that quesito.
async function quesitoForm() {
  const ents = [];
  graph.forEachNode((k, a) => { if (a.d.props.some((p) => p[0] === 'attachment' || p[0] === 'Examiner finding')) ents.push(a.d.label); });
  const opening = $('expList').firstElementChild, traces = await savedTraces().catch(() => []);
  if (!opening.isConnected) return; // the dialog was opened again, maybe on another tab
  // A trace is cited by its log entry's hash: two traces can share a name.
  const opts = [...traces.map((t) => ['trace', `${t.name} (${t.saved_at.slice(0, 16).replace('T', ' ')})`, t.hash]), ...ents.map((v) => ['entity', v])];
  const box = document.createElement('div'); box.className = 'exp';
  box.innerHTML = `<div style="flex:1"><b>Quesitos</b><p class="small">The court's questions with your own answers, for the report. Link the saved traces and entities (with their findings and attachments) each answer rests on.</p>
    <form id="qF" class="grid2"><label>Number <input name="number" type="number" min="1" value="1"></label><label>Question <input name="question"></label>
    <label style="grid-column:1/-1">Your answer <textarea name="answer" rows="3"></textarea></label>
    <div style="grid-column:1/-1">${opts.length ? opts.map(([t, v], i) => `<label class="small"><input type="checkbox" data-q="${i}"> ${t === 'trace' ? 'Trace' : 'Entity'}: ${esc(v)}</label>`).join('<br>') : '<p class="small">Save a trace, or confirm a finding or attach evidence on an entity, to link it here.</p>'}</div>
    <button class="btn sm pri">Add to the report</button></form></div>`;
  $('expList').append(box);
  $('qF').onsubmit = async (ev) => {
    ev.preventDefault();
    const f = Object.fromEntries(new FormData(ev.target)), picked = [...box.querySelectorAll('[data-q]:checked')].map((c) => opts[+c.dataset.q]);
    if (!(+f.number >= 1) || !f.question.trim() || !f.answer.trim()) { toast('Give the number, the question and your answer'); return; }
    const form = ev.target;
    const logged = await step('quesito', { number: +f.number, question: f.question.trim(), answer: f.answer.trim(),
      traces: picked.filter((p) => p[0] === 'trace').map((p) => p[2]), entities: picked.filter((p) => p[0] === 'entity').map((p) => p[1]) });
    if (!logged) { toast(`Quesito ${f.number} NOT logged: your text is still here`); return; }
    toast(`Quesito ${f.number} logged for the report`);
    form.number.value = +f.number + 1; form.question.value = ''; form.answer.value = '';
  };
}

// Multi-victim convergence: with several crawls added together, how many of
// the seeds the examiner marks as victims can reach each address, following
// the money in time order. It counts paths, not money: a shared address may
// hold none of a given victim's funds.
// Only real service signals: a hub, a tag-library match or an OSINT service
// flag. Notes alone don't count: they also hold names, OSINT summaries and
// the examiner's own labels for suspects and mules.
function serviceTag(k) {
  const d = graph.getNodeAttribute(k, 'd');
  const flag = (d.props.find((p) => p[2] === 'osint_flags') || [])[1] || '';
  // A listed or abuse-tagged wallet is a lead, never a service or hub to leave out.
  const ts = tagMatches.get(d.label) || [];
  if (/ABUSE|SANCTIONED|BLACKLIST|LABEL_CONFLICT/.test(flag) || ts.some((t) => t.abuse || /^(sanction|black_list)$/.test(t.category))) return '';
  if (/HUB/.test(d.type)) return 'hub';
  const service = ts.some((t) => /^(exchange|defi|mixing_service|coinjoin|payment_processor|gambling|wallet_service|bridge|market|miner|faucet)/.test(t.category || ''));
  if (service || /EXCHANGE|DEFI|MIXER|NAMED/.test(flag)) return d.notes || 'service';
  return '';
}
$('convBtn').onclick = () => {
  const seeds = graph.filterNodes((k, a) => a.d.type === 'SEED'), D = $('details');
  if (seeds.length < 2) { toast("Add at least two crawls together (Import → Add to this graph) first"); return; }
  D.innerHTML = `<h2>Which seeds are victims?</h2><p class="small">A seed is any crawl start, so it may be a suspect. Tick the victims.</p>
    <form id="convF">${seeds.map((s) => `<label class="small"><input type="checkbox" value="${esc(s)}" checked> ${esc(nodeLabel(s))}</label>`).join('<br>')}
    <p><label class="small"><input type="checkbox" id="convSkip" checked> Leave out hubs and known services (exchanges, DeFi, mixers from the tag library or OSINT)</label></p>
    <button class="btn sm pri">Find where they converge</button></form>`;
  D.classList.add('on');
  $('convF').onsubmit = (ev) => { ev.preventDefault(); converge([...ev.target.querySelectorAll('input[value]:checked')].map((c) => c.value), $('convSkip').checked); };
};
function converge(victims, skipServices) {
  if (victims.length < 2) { toast('Tick at least two victims'); return; }
  const reached = new Map(victims.map((s) => [s, reach(s, 'out')])), hits = new Map();
  for (const [s, r] of reached) for (const k of r.prev.keys()) if (k !== s) hits.set(k, [...(hits.get(k) || []), s]);
  const all = [...hits].filter(([k, v]) => v.length > 1 && !victims.includes(k) && !(skipServices && serviceTag(k)))
    .sort((a, b) => b[1].length - a[1].length), top = all.slice(0, 20), more = all.length - top.length;
  step('convergence', { victims: victims.map(nodeLabel), note: 'counts paths, not money', services_left_out: skipServices, more,
    top: top.map(([k, v]) => ({ address: nodeLabel(k), tag: serviceTag(k), victims: v.length, paths: v.map((s) => pathTo(reached.get(s), k).nodes.map(nodeLabel)) })) });
  const D = $('details');
  D.innerHTML = `<h2>Where ${fmt(victims.length)} victims converge</h2>
    <p class="small">Addresses the most victims can reach, following links in time order${skipServices ? ', hubs and known services left out' : ''}. <b>This counts paths, not money</b>: an address can be reachable from a victim without holding any of that victim's funds. Click a victim to trace its path.</p>
    ${top.length ? `<table class="small">${top.map(([k, v]) => `<tr><td class="hash">${esc(nodeLabel(k))}${serviceTag(k) ? ` <span class="small">(${esc(serviceTag(k))})</span>` : ''}</td><td>${v.length} of ${victims.length}</td>
      <td>${v.map((s) => `<button class="btn sm" data-s="${esc(s)}" data-k="${esc(k)}">${esc(nodeLabel(s).slice(0, 10))}…</button>`).join(' ')}</td></tr>`).join('')}</table>` : '<p>No address is reachable from more than one victim.</p>'}
    ${more ? `<p class="small">And ${fmt(more)} more addresses reached by 2 or more.</p>` : ''}`;
  D.querySelectorAll('[data-s]').forEach((b) => { b.onclick = () => tracePath(b.dataset.s, b.dataset.k); });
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
  const wanted = store.get('offline', '') === '1';
  if (wanted) fileSteps.push(['offline mode', { on: true }]); // logged once the last session is back, like view only
  let on = false; try { on = await GV.app.Offline(); } catch { return; }
  if (!on && wanted) on = await GV.app.SetOffline(true);
  showOffline(on);
  $('offBtn').onclick = async () => {
    const cid = caseId(), v = await GV.app.SetOffline(!offline);
    store.set('offline', v ? '1' : '');
    step('offline mode', { on: v }, cid);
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
    const r = await GV.app.SignOffPackage(caseId(), { reviewer: name, role: $('rRole').value.trim(), verdict, remarks }, ts.ots && !offline, offline ? '' : ts.tsa);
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
  // Bitcoin: only the transactions of links that carry a THORChain memo.
  if (/^(bc1|[13])/.test(v)) {
    graph.forEachEdge(k, (e, a) => {
      if (a.tx && (a.p || []).some((p) => p[2] === 'op_return' && /THORChain/.test(p[1]))) {
        for (const h of Object.keys(a.tx.rows)) if (out.size < 40 && /^[0-9a-f]{64}$/i.test(h)) out.set(h, 'bitcoin');
      }
    });
    return [...out].map(([tx, network]) => ({ tx, network }));
  }
  graph.forEachEdge(k, (e, a) => {
    const net = netOf(a.p) || own;
    const hashes = a.tx ? Object.keys(a.tx.rows) : (a.p || []).filter((p) => /hash/i.test(p[2] || p[0])).flatMap((p) => String(p[1]).split(/[\s,;]+/));
    for (const h of hashes) if (out.size < 40 && ok(h, net) && !out.has(h)) out.set(h, net);
  });
  return [...out].map(([tx, network]) => ({ tx, network: network.toLowerCase() }));
}
// What a transaction already in the graph sent from an address, as [amount, unit]:
// LayerZero names the source transaction but not the amount.
function amountInGraph(hash, sender) {
  const want = (x) => String(x || '').toLowerCase().replace(/^0x/, '');
  let sum = 0, unit = '';
  graph.forEachEdge((e, a, s) => {
    if (!a.tx || (sender && want(nodeLabel(s)) !== want(sender))) return;
    for (const [key, x] of Object.entries(a.tx.rows)) if (want(key) === want(hash)) { sum += x[1]; unit = a.tx.unit; }
  });
  return sum > 0 ? [sum, unit] : null;
}
async function followBridge(k) {
  if (blocked('crawl')) return;
  if (offline) { toast('Offline: bridge explorers are online services'); return; }
  const cid = caseId(), txs = bridgeTxs(k), from = graph.getNodeAttribute(k, 'd').label;
  const b = $('bridgeV'); if (b) { b.disabled = true; b.textContent = `Asking about ${txs.length} transaction${txs.length === 1 ? '' : 's'}…`; }
  const ts = stampSettings();
  let r;
  try { r = await GV.app.BridgeLookup(cid, txs, ts.ots, ts.tsa); } catch (e) { toast(String(e.message || e)); if (b) { b.disabled = false; b.textContent = 'Follow bridge'; } return; }
  if (!await readyFor(cid)) return;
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
    const known = !h.amount && amountInGraph(h.src_tx, h.from);
    if (known) [h.amount, h.token] = known;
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
      ['Evidence grade', h.evidence || ''], ['Matched by', h.matched_by || 'no shared identifier'],
    ];
    if (h.amount) props.push(['Amount', (h.amount + ' ' + (h.token || '')).trim()]);
    if (h.refund_to) props.push(['Refund address', h.refund_to]);
    if (known) props.push(['Amount from', 'the source transaction already in this graph; the bridge explorer gave none']);
    const lab = `${h.bridge} ${h.src_chain} → ${h.dst_chain}` + (h.amount ? ' · ' + h.amount + (h.token && h.token.length < 10 ? ' ' + h.token : '') : '');
    if (h.direction === 'in') edges.push({ s: o, t: s, label: lab, props }); else edges.push({ s, t: o, label: lab, props });
  }
  if (b) { b.disabled = false; b.textContent = 'Follow bridge'; }
  const errors = r.results.flatMap((res) => res.errors || []);
  const failed = errors.length ? ` ${errors.length} lookup${errors.length === 1 ? '' : 's'} failed, so this may be incomplete: ${errors[0]}` : '';
  if (!n) { toast(`No cross-chain transfer found in ${txs.length} transaction${txs.length === 1 ? '' : 's'} (LayerZero, Wormhole, Across, Circle CCTP, deBridge, THORChain).${failed}`, failed ? 8000 : undefined); return; }
  merge({ nodes, edges, format: 'Bridge lookup' }, 'bridges', 'add');
  toast(`${n} cross-chain transfer${n === 1 ? '' : 's'} added. Evidence: ${r.run_dir}.${failed}`, failed ? 8000 : undefined);
}

// ---------- start ----------
$('undo').disabled = true;
setLayoutButton('');
initCapabilities().then(async (opened) => { if (!opened) await restore(); logFileSteps(); });

// ---------- Banco Central lists of virtual-asset providers ----------
// The examiner puts an exchange's CNPJ on its entity as a property; every
// such CNPJ in the graph is looked up at once, by its 8-digit root only.
const cnpjOf = (n) => (n.props.find((p) => /^cnpj$/i.test(p[0])) || [])[1] || '';
async function bcbLists(n) {
  if (offline) { toast('Offline: the BCB lists are an online service'); return; }
  const all = []; graph.forEachNode((k, a) => { if (cnpjOf(a.d)) all.push(cnpjOf(a.d)); });
  const r = await GV.app.BCBLists(caseId(), all);
  const mine = r.results && r.results[r.roots[cnpjOf(n)]];
  toast(r.inconclusive ? 'BCB lists: inconclusive (' + r.error + ')'
    : !mine ? 'BCB lists: that CNPJ is not 8 or 14 digits'
      : mine.length ? 'BCB lists: ' + mine.map((x) => `${x.list}: ${x.title}, ${[x.kind, x.phase].filter(Boolean).join(', ')}`).join('; ')
        : 'BCB lists: in neither list (art. 22 or art. 88)');
}