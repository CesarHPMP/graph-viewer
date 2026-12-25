// Rendered regression checks, run in the real window by GV_SELFTEST=1
// (see app.go). Each check is a past bug; it must fail before its fix.
// The page's own globals (graph, renderer, load, R…) are used as they are.
(function () {
  const wait = (ms) => new Promise((r) => setTimeout(r, ms));
  const rect = (el) => el.getBoundingClientRect();
  const failures = [];
  const check = (name, ok, got) => { if (!ok) failures.push(name + (got === undefined ? '' : ': ' + got)); };
  const csv = (text, name) => {
    const rows = R.parseCsv(text);
    load(R.readCsvs([{ name, rows, map: R.guessMapping(rows[0], name) }]), name, 'replace');
  };

  async function run() {
    // Offline remembered from the last session is logged at start, before any
    // other step: the page is loaded again to see one.
    if (!sessionStorage.getItem('reloaded')) {
      sessionStorage.setItem('reloaded', '1'); store.set('offline', '1'); location.reload();
      return new Promise(() => {});
    }
    const offlineSteps = async () => ((await GV.app.CaseSteps(caseId(), ['offline mode'])) || []).map((e) => e.data.on).slice(-2).join();
    const atStart = await offlineSteps();
    $('offBtn').click(); await wait(300);
    check('remembered offline logged at start', /true$/.test(atStart) && (await offlineSteps()) === 'true,false', `${atStart} then ${await offlineSteps()}`);

    document.querySelectorAll('dialog[open]').forEach((d) => d.close());
    $('newGraph').click(); await wait(200);
    document.querySelectorAll('dialog[open]').forEach((d) => d.close());
    $('empty').hidden = false;

    // Empty state: both buttons the same size; no tool pill without a graph.
    const a = rect($('open2')), b = rect($('crawl2'));
    check('empty-state buttons equal', a.height === b.height && a.width === b.width, `${a.width}x${a.height} vs ${b.width}x${b.height}`);
    check('tool pill hidden while empty', getComputedStyle(document.querySelector('.tools')).display === 'none');

    // Upper bounds round up to four significant digits.
    check('roundUp', R.roundUp(2.46502860710987) === '2.466', R.roundUp(2.46502860710987));

    // A dated three-hop path.
    const A = (c) => '0x' + c.repeat(40);
    csv('from,to,value_eth,timestamp\n'
      + `${A('1')},${A('2')},2.46502860710987,2024-01-01T00:00:00Z\n`
      + `${A('2')},${A('3')},2.4,2024-01-01T05:00:00Z\n`
      + `${A('3')},${A('4')},3,2024-01-03T00:00:00Z\n`, 'selftest.csv');
    await wait(800);
    const key = (v) => graph.nodes().find((k) => graph.getNodeAttribute(k, 'd').label === v);

    // The address in the inspector stays on one line.
    select(key(A('2')));
    const val = document.querySelector('#details .val');
    check('address on one line, not cut', getComputedStyle(val).whiteSpace === 'nowrap' && val.scrollWidth <= val.clientWidth && val.title === A('2'), `${val.scrollWidth} > ${val.clientWidth}`);
    // Watching is per case: another tab's watched address isn't this tab's.
    const keepWatch = watchAll;
    watchAll = [{ address: 'Xa', case: caseId() }, { address: 'Yb', case: 'other' }, { address: 'Zc' }];
    check('watch is per case', isWatched('xa') && !isWatched('Yb') && isWatched('Zc'));
    watchAll = keepWatch;
    // BCB lists is offered only for an entity with a CNPJ.
    const props3 = graph.getNodeAttribute(key(A('3')), 'd').props;
    props3.push(['CNPJ', '12.345.678/0001-90']); select(key(A('3')));
    const withCnpj = !!$('bcbV'); props3.pop(); select(key(A('2')));
    check('BCB lists only with a CNPJ', withCnpj && !$('bcbV'));
    // The inspector's everyday actions fit one row; the rest are behind More.
    const tops = [...document.querySelectorAll('#details .acts:not(.dz) > .btn, #details .acts > .menu')].map((b) => rect(b).top);
    check('inspector actions on one row', new Set(tops).size === 1, tops.join());
    // Ctrl+K: the mouse moves the one highlight, it doesn't add a second.
    openCmd(); $('cmdList').children[3].dispatchEvent(new MouseEvent('mousemove', { bubbles: true }));
    check('command bar one highlight', $('cmdList').querySelectorAll('[aria-selected=true]').length === 1 && cmdCur === 3);
    $('dCmd').close();
    // Hidden entities: the stats line says how many are drawn of the total.
    $('minDeg').value = 2; applyFilters();
    check('stats drawn of total', /drawing 2 of 4 entities/.test($('stats').textContent), $('stats').textContent);
    $('minDeg').value = 0; applyFilters();
    // Circle is a circle, centred on the stage.
    document.querySelector('#layouts [data-l=circle]').click(); await wait(900);
    const vp = graph.nodes().map((k) => renderer.framedGraphToViewport(renderer.getNodeDisplayData(k)));
    const w = Math.max(...vp.map((p) => p.x)) - Math.min(...vp.map((p) => p.x)), h = Math.max(...vp.map((p) => p.y)) - Math.min(...vp.map((p) => p.y));
    check('circle is round', Math.abs(w - h) < 0.1 * w, `${Math.round(w)}x${Math.round(h)}`);

    // Fit keeps every entity clear of the tool pill, even a tall graph.
    stopForce();
    graph.nodes().forEach((k, i) => graph.mergeNodeAttributes(k, { x: 0, y: i * 100 }));
    $('fit').click(); await wait(600);
    const pill = rect(document.querySelector('.tools')).top - rect($('sigma')).top;
    const lowest = Math.max(...graph.nodes().map((k) => renderer.framedGraphToViewport(renderer.getNodeDisplayData(k)).y));
    check('fit clears the tool pill', lowest < pill, `lowest entity at ${Math.round(lowest)}, pill at ${Math.round(pill)}`);

    // Trace labels put the amount before the date, so it isn't cut off.
    tracePath(key(A('1')), key(A('4'))); await wait(300);
    const first = [...pathLabels.values()][0] || '';
    check('trace label amount first', /^#1 · 2\.465/.test(first), first);

    // Shape: one precision for every percentage; no hop label on a junction.
    const svg = shapeSVG(shape([...pathEdges].map((e) => [e, true, graph.getEdgeAttributes(e).t0]), 'forward'));
    const text = svg.replace(/<[^>]*>/g, ' '); // what is read, not attributes such as width="100%"
    check('shape marks start and end', (svg.match(/<circle/g) || []).length === 2);
    check('shape percentages one precision', !/[^.\d]\d+%/.test(text), (text.match(/[^.\d]\d+%/) || [])[0]);
    // Drawn: no line may cross a hop label's box.
    const box = document.createElement('div');
    box.innerHTML = svg; document.body.appendChild(box);
    const hit = [...box.querySelectorAll('svg text')].find((t) => {
      const b = t.getBBox();
      return [...box.querySelectorAll('svg line')].some((l) => {
        const [x1, y1, x2, y2] = ['x1', 'y1', 'x2', 'y2'].map((a) => +l.getAttribute(a));
        for (let i = 0; i <= 50; i++) {
          const x = x1 + (x2 - x1) * i / 50, y = y1 + (y2 - y1) * i / 50;
          if (x > b.x && x < b.x + b.width && y > b.y && y < b.y + b.height) return true;
        }
        return false;
      });
    });
    box.remove();
    check('shape labels clear of the lines', !hit, hit && hit.textContent);
    clearPath();

    // One tab is one case: its saved traces come from its own log, none from
    // another tab's; two with one name both stay; Continue is per case.
    const home = tabIdx;
    tracePath(key(A('1')), key(A('4'))); await wait(300);
    const same = 'same ' + Date.now();
    for (const i of [1, 2]) { $('pName').value = same; $('pSaveF').requestSubmit(); await wait(300); }
    const mine = await savedTraces();
    check('same-name traces both kept', mine.filter((t) => t.name === same).length === 2, mine.length);
    runs[caseId()] = { chain: 'eth', nodes: 'n', edges: 'e', dir: '/x' };
    clearPath();
    csv(`from,to\n${A('5')},${A('6')}\n`, 'other-case.csv'); await wait(300);
    check('another tab has none of its traces', home !== tabIdx && (await savedTraces()).length === 0);
    check('Continue is per case', !lastRun());
    switchTab(home); await wait(300);
    await GV.app.LogStep(caseId(), 'trace withdrawn', { trace: mine[0].hash });
    check('a withdrawn trace is no longer offered', (await savedTraces()).length === mine.length - 1);
    delete runs[caseId()];

    // A remembered view only waits for the first graph shown (restored tabs
    // replace the first one); a failed import's file steps stay in this case.
    const views = async (id) => ((await GV.app.CaseSteps(id, ['view only'])) || []).length;
    const t0 = caseId(), v0 = await views(t0);
    setViewOnly(true, false, true); await wait(100);
    const early = await views(t0);
    csv(`from,to\n${A('7')},${A('8')}\n`, 'after-view-only.csv'); await wait(300);
    check('remembered view only logged with the first graph shown', early === v0 && t0 !== caseId() && (await views(caseId())) === 1, `${early - v0}`);
    setViewOnly(false);
    fileSteps.push(['file opened', { name: 'broken.csv' }]); fail(new Error('selftest: import failed'));
    check('a failed import leaves no file step waiting', !fileSteps.length);

    // A slow step belongs to the case it started in, even if another tab is
    // opened before it ends: its results, its log entry and its package.
    const App = window.go.main.App, real = { ...App };
    const open = async (n) => { csv(`from,to\n${A(n)},${A('9')}\n`, n + '.csv'); await wait(300); return caseId(); };
    const go = async (id) => { switchTab(tabs.findIndex((t) => t.id === id)); await wait(500); };
    // Runs start() in a new tab, opens another before the stubbed call answers.
    const slow = async (name, answer, start) => {
      let args, reply;
      App[name] = (...a) => { args = a; return new Promise((r) => { reply = () => r(answer); }); };
      const from = await open('a'); start(); await wait(300);
      const to = await open('b'); if (reply) reply(); await wait(500);
      App[name] = real[name];
      return { args: args || [], from, to };
    };
    const kinds = async (id, k) => ((await GV.app.CaseSteps(id, [k])) || []).length;
    const hop = { direction: 'out', from: A('a'), to: A('c'), src_tx: 's', dst_tx: 'd', src_chain: 'x', dst_chain: 'y', bridge: 'T', amount: '1', token: 'E', refund_to: 'R1' };
    let s = await slow('BridgeLookup', { results: [{ hops: [hop] }], run_dir: '/r' }, () => followBridge(key(A('a'))));
    check('results wait for their tab', caseId() === s.to && !key(A('c')) && /results waiting/.test($('tabs').textContent), $('tabs').textContent);
    await go(s.from);
    check('bridge results go to the case that asked', s.args[0] === s.from && !!key(A('c')) && !/results waiting/.test($('tabs').textContent), s.args[0]);
    check('a bridge link names its refund address', graph.edges().some((e) => (graph.getEdgeAttribute(e, 'p') || []).some((p) => p[0] === 'Refund address' && p[1] === 'R1')));
    s = await slow('BridgeLookup', { results: [{ hops: [], errors: ['thorchain: down'] }], run_dir: '/r' }, () => followBridge(key(A('a'))));
    await go(s.from);
    check('a failed bridge lookup is not a plain "not found"', /1 lookup failed.*thorchain: down/.test($('toast').textContent), $('toast').textContent);
    s = await slow('PTAX', { rates: [] }, () => recordSeizure(key(A('a')), { asset: 'USDT', amount: '5', date: '2024-01-02' }));
    check('seizure stays in its case', (await kinds(s.from, 'asset seized')) === 1 && (await kinds(s.to, 'asset seized')) === 0);
    await go(s.from);
    check('seizure is noted on its entity', graph.getNodeAttribute(key(A('a')), 'd').props.some((p) => p[0] === 'Seizure'));
    await GV.app.WatchRemove(s.from, A('a'));
    let reply;
    App.PTAX = () => new Promise((r) => { reply = () => r({ rates: [] }); });
    s.from = await open('a'); recordSeizure(key(A('a')), { asset: 'USDT', amount: '5', date: '2024-01-02' }); await wait(100);
    closeTab(tabIdx); reply(); await wait(500);
    App.PTAX = real.PTAX;
    check('seizure logged though its tab was closed', (await kinds(s.from, 'asset seized')) === 1);
    await GV.app.WatchRemove(s.from, A('a'));
    // An attachment is noted on its own entity, a toggled watch redraws only its
    // own tab, and going offline is logged where it was clicked.
    const panel = (id) => { select(key(A('a'))); $(id).click(); };
    s = await slow('AttachEvidence', { name: 'r.pdf', sha256: 'f1' }, () => panel('attachV'));
    const wrongTab = JSON.stringify(compactJson()).includes('r.pdf');
    await go(s.from);
    check('an attachment is noted in its own tab', !wrongTab && graph.getNodeAttribute(key(A('a')), 'd').props.some((p) => p[0] === 'attachment'), wrongTab);
    s = { from: await open('a'), to: await open('b') }; await go(s.from); // reopened tabs number their nodes alike
    let watched;
    App.WatchAdd = () => new Promise((r) => { watched = () => r({ entries: [] }); });
    panel('watchV'); await go(s.to); watched(); await wait(200);
    App.WatchAdd = real.WatchAdd;
    check('a watch toggled in another tab opens no details here', !$('details').classList.contains('on'), $('details').textContent.slice(0, 80));
    s = await slow('SetOffline', false, () => $('offBtn').click());
    check('going offline is logged in the case it was clicked in', (await kinds(s.from, 'offline mode')) === 1 && (await kinds(s.to, 'offline mode')) === 0);
    // Local checks cut short by another tab run when their own is shown again.
    const waiting = [];
    App.LocalMatch = (vals) => new Promise((r) => waiting.push(() => r({ tags: vals.includes(A('a')) ? { [A('9')]: [{ label: 'T', category: 'x' }] } : {}, sanctions: {} })));
    const answerAll = async () => { waiting.splice(0).forEach((f) => f()); await wait(300); };
    s = { from: await open('a'), to: await open('b') }; await answerAll();
    const leaked = await kinds(s.to, 'tags applied');
    switchTab(tabs.findIndex((t) => t.id === s.from)); await wait(100); await answerAll();
    App.LocalMatch = real.LocalMatch;
    check('tag checks stay in their case', !leaked && (await kinds(s.from, 'tags applied')) === 1, leaked);
    let pkg;
    App.MakePackage = (r) => { pkg = r; return Promise.reject(new Error('selftest')); };
    s = await slow('MakeReport', { path: '/r', sha256: 'x' }, async () => { $('exportBtn').click(); await wait(200); $('sCase').value = 'IP 1/2026'; $('fiGo').click(); });
    App.MakePackage = real.MakePackage;
    check('finish case packages the case it was clicked in', pkg && pkg.case === s.from && pkg.graph.includes(A('a')) && !pkg.graph.includes(A('b'))
      && (await kinds(s.from, 'case finished')) === 1 && (await kinds(s.to, 'case finished')) === 0, pkg && pkg.case);
    // Each tab has its own case number: in its report, its package and the next session.
    const numberIn = async (id) => { document.querySelectorAll('dialog[open]').forEach((d) => d.close()); await go(id); $('exportBtn').click(); await wait(300); return $('sCase').value; };
    const numbers = [s.args[1].Number, pkg.name, JSON.parse(store.get('caseNos', '{}'))[s.from], await numberIn(s.to), await numberIn(s.from)].join();
    check('a case number stays in its tab', numbers === 'IP 1/2026,IP 1/2026,IP 1/2026,,IP 1/2026', numbers);
    document.querySelectorAll('dialog[open]').forEach((d) => d.close());
    // The package copies the case log, so its last step is written first; without it there is no package.
    let stepped = false, tooEarly = false;
    s.from = await open('a');
    App.MakeReport = async () => ({ path: '/r', sha256: 'x' });
    App.LogStep = async (id, kind, data) => { if (kind === 'case finished') { await wait(200); stepped = true; } return real.LogStep(id, kind, data); };
    App.MakePackage = () => { tooEarly = !stepped; return Promise.reject(new Error('selftest')); };
    $('exportBtn').click(); await wait(300); $('fiGo').click(); await wait(800);
    check('the last step is in the log before it is packaged', stepped && !tooEarly);
    let packaged = false;
    App.LogStep = (id, kind, data) => (kind === 'case finished' ? Promise.reject(new Error('disk full')) : real.LogStep(id, kind, data));
    App.MakePackage = () => { packaged = true; return Promise.reject(new Error('selftest')); };
    $('fiGo').click(); await wait(500);
    check('no package without its last step', !packaged && /Not packaged/.test($('fiV').textContent), $('fiV').textContent);
    App.LogStep = real.LogStep; App.MakeReport = real.MakeReport; App.MakePackage = real.MakePackage;
    $('dExport').close();
    // Export opened on one tab, closed, then opened on another before the first
    // answers came: its buttons work on the second case only.
    const late = [];
    for (const name of ['CaseLog', 'CaseSteps']) App[name] = (...a) => new Promise((r) => late.push(() => r(real[name](...a))));
    s.from = await open('a'); $('exportBtn').click(); $('dExport').close();
    App.CaseLog = real.CaseLog; App.CaseSteps = real.CaseSteps;
    s.to = await open('b'); $('exportBtn').click(); await wait(400);
    late.forEach((f) => f()); await wait(400);
    const forms = document.querySelectorAll('#qF').length;
    pkg = null; App.MakePackage = (r) => { pkg = r; return Promise.reject(new Error('selftest')); };
    $('pkMake').click(); await wait(300); App.MakePackage = real.MakePackage;
    check('a late Export box leaves the open one alone', pkg && pkg.case === s.to && forms === 1, `${pkg && pkg.case} for ${s.to}, ${forms} quesito forms`);
    $('dExport').close();
    // Imported files are picked again for the package: only the case's own go in.
    s.from = await open('a');
    await GV.app.LogStep(s.from, 'file opened', { name: 'mine.csv', sha256: await sha256Hex(new TextEncoder().encode('mine')) });
    $('exportBtn').click(); await wait(400);
    const pick = () => { // a new list each time: the page empties the one it was given
      const d = new DataTransfer();
      ['mine', 'other'].forEach((n) => d.items.add(new File([n], n + '.csv')));
      $('fiPick').files = d.files; return $('fiPick').onchange();
    };
    pkg = null; App.MakePackage = (r) => { pkg = r; return Promise.reject(new Error('selftest')); };
    const readFile = File.prototype.arrayBuffer;
    File.prototype.arrayBuffer = () => Promise.reject(new Error('selftest'));
    await pick().catch(() => {});
    File.prototype.arrayBuffer = readFile;
    check('an unreadable file is reported and the buttons come back', /could not be read/.test($('fiV').textContent) && !$('fiGo').disabled && !$('pkMake').disabled);
    const reading = pick();
    $('pkMake').click(); await reading; await wait(500);
    check('no package is made while files are read', !pkg, pkg && pkg.files.length + ' files');
    $('pkMake').click(); await wait(500);
    App.MakePackage = real.MakePackage;
    check('only imported files of the case are packaged', pkg && pkg.files.join() === btoa('mine') && /Not a file of this case: other\.csv/.test($('fiFiles').textContent),
      `${pkg && pkg.files} ${$('fiFiles').textContent}`);
    document.querySelectorAll('dialog[open]').forEach((d) => d.close());
    // An imported graph's exchange transactions are logged before its report is written.
    $('newGraph').click(); await wait(200);
    csv('from,to,value_eth,timestamp,tx_hash\n'
      + `${A('1')},${A('e')},2,2024-01-01T10:00:00Z,0xin\n${A('2')},${A('e')},3,2024-01-01T10:00:00Z,0xin\n`
      + `${A('e')},${A('3')},1,2024-01-02,0xout\n${A('1')},${A('2')},9,2024-01-03,0xelse\n`, 'exchange.csv'); await wait(300);
    graph.getNodeAttribute(key(A('e')), 'd').props.push(['tag_label', 'binance 1', 'tag_label'], ['tag_category', 'exchange', 'tag_category']);
    hiddenNodes.add(key(A('1'))); applyFilters();
    let atReport;
    App.MakeReport = async () => { atReport = await GV.app.CaseSteps(caseId(), ['exchange contacts']); throw new Error('selftest'); };
    $('exportBtn').click(); await wait(400); $('clR').click(); await wait(400);
    App.MakeReport = real.MakeReport; hiddenNodes.clear(); applyFilters();
    const contacts = ((atReport || [])[0] || { data: { rows: [] } }).data.rows
      .map((r) => [r.exchange, r.address === A('e'), r.received, r.others, r.tx, r.date, r.amount, r.unit].join());
    check('exchange contacts are in the case log when the report is written',
      contacts.join(' ') === 'binance,true,true,2,0xin,2024-01-01T10:00:00.000Z,5,ETH binance,true,false,1,0xout,2024-01-02,1,ETH binance (provável depósito),false,true,1,0xelse,2024-01-03,9,ETH', contacts.join(' '));
    document.querySelectorAll('dialog[open]').forEach((d) => d.close());
    // The graph is checked against the saved OFAC list again for its report: an
    // entity that already carries the match logs nothing on import.
    App.MakeReport = () => Promise.reject(new Error('selftest'));
    const sanctionsStep = async (answer) => {
      App.LocalMatch = answer;
      $('exportBtn').click(); await wait(400); $('clR').click(); await wait(400);
      document.querySelectorAll('dialog[open]').forEach((d) => d.close());
      return (((await GV.app.CaseSteps(caseId(), ['sanctions check'])) || []).pop() || { data: {} }).data;
    };
    const ltc = 'LSelftestListedLitecoinAddress1234';
    const match = async (vals) => ({ sanctions: vals.includes(ltc) ? { [ltc]: [{ name: 'BAD', programs: ['X'], sdn_uid: '1' }] } : {}, sanctions_as_of: '2026-12-20T00:00:00Z', sanctions_sha256: 'f0' });
    App.LocalMatch = match;
    load(R.readCsvs([{ name: 'ltc.csv', text: `from,to\n${A('1')},${ltc}\n` }]), 'ltc.csv', 'add'); await wait(300);
    check('a listed address of any network is marked on import', graph.getNodeAttribute(key(ltc), 'd').props.some((p) => p[0] === 'osint_flags' && p[1] === 'SANCTIONED'));
    const listed = await sanctionsStep(match);
    check('sanctions matches are in the case log when the report is written',
      listed.entities === 5 && listed.addresses === 5 && listed.listed[ltc] && listed.listed[ltc][0].name === 'BAD' && listed.list_saved === '2026-12-20T00:00:00Z' && listed.list_sha256 === 'f0' && !listed.error, JSON.stringify(listed));
    const failed = await sanctionsStep(() => Promise.reject(new Error('no list')));
    check('a failed sanctions check is logged as failed', /no list/.test(failed.error), JSON.stringify(failed));
    App.LocalMatch = real.LocalMatch; App.MakeReport = real.MakeReport;
    // Several senders of one Bitcoin transaction: the exchange got the output, not
    // the sum of what each can have sent. An older graph doesn't hold that total.
    csv('tx_hash,from,to,from_value_btc,to_value_btc,fee_btc,node_address\n' + ['s1', 's2', 's3'].map((x) => `t1,${x},ex,10,5,25,ex\n`).join('')
      + ['u1', 'u2'].map((x, i) => `t2,ex,${x},4,${i + 1},1,ex\n`).join(''), 'btc.csv'); await wait(300);
    graph.getNodeAttribute(key('ex'), 'd').props.push(['tag_label', 'binance 1', 'tag_label'], ['tag_category', 'exchange', 'tag_category']);
    const amounts = () => exchangeContacts().rows.map((r) => [r.tx, r.received, r.others, r.amount].join()).sort().join(' ');
    check('an exchange got no more than the Bitcoin output', amounts() === 't1,true,3,5 t2,false,2,3', amounts());
    graph.forEachEdge((e, x) => Object.values(x.tx.rows).forEach((row) => row.splice(4)));
    check('an older Bitcoin graph claims no total', amounts() === 't1,true,3, t2,false,2,', amounts());
    // A crawl that ends while another tab is open is added to its own case.
    App.StartCrawl = () => Promise.resolve();
    App.ReadTextFile = (f) => Promise.resolve(f === 'e' ? `from,to\n${A('a')},${A('d')}\n` : '');
    s.from = await open('a');
    openCrawler('btc', '1A1zP1eP5QGefi2DMPTfTL5SLmv7DivfNa'); $('cAdd').checked = true; runCrawler(); await wait(300);
    s.to = await open('b'); crawlEnd({ have: true, edges: 'e', nodes: 'n' }); await wait(500);
    check('a crawl leaves the open tab alone', caseId() === s.to && !key(A('d')));
    await go(s.from);
    check('crawl loads into the case it started in', !!key(A('d')) && !!key(A('d')) && (await kinds(s.from, 'crawl loaded')) === 1 && (await kinds(s.to, 'crawl loaded')) === 0);
    // One for a tab of its own opens it at once: its log, labels and results
    // are that case's, and this case's labels stay here. Only Continue can't leave its case.
    const texts = [];
    App.WriteTextFile = (path, text) => { texts.push(text); return Promise.resolve(); };
    const startedHere = await kinds(s.from, 'crawl started');
    graph.getNodeAttribute(key(A('a')), 'd').notes = 'suspect of this case';
    $('cResume').checked = false;
    openCrawler('btc', '1A1zP1eP5QGefi2DMPTfTL5SLmv7DivfNa'); $('cAdd').checked = false; $('cAdd').dispatchEvent(new Event('change', { bubbles: true }));
    check('no labels offered to a crawl with its own tab', rect($('cLabelsRow')).height === 0 && rect($('cAddRow')).height > 0);
    runCrawler(); await wait(300); $('dCrawl').close();
    const own = caseId();
    $('addEnt').click(); $('entValue').value = 'typed';
    crawlEnd({ have: true, edges: 'e', nodes: 'n' }); await wait(500);
    check('a crawl waits for the dialog in use', !key(A('d')) && $('dEntity').open && $('entValue').value === 'typed');
    $('dEntity').close(); await wait(500);
    check('the crawl is loaded once the dialog closes', own !== s.from && caseId() === own && !!key(A('d')));
    check('a crawl with its own tab leaves nothing in the case it was started from', (await kinds(s.from, 'crawl started')) === startedHere && (await kinds(own, 'crawl started')) === 1
      && (await kinds(own, 'crawl loaded')) === 1 && !texts.join().includes('suspect'), texts.join());
    openCrawler('btc'); $('cResume').checked = true; $('cAdd').checked = false; const count = tabs.length;
    runCrawler(); await wait(300);
    crawlEnd({ stopped: true }); $('dCrawl').close();
    // Continue brings back the options of the crawl it continues, also after a
    // restart, when the boxes are at their defaults again.
    // The boxes hold another case's options here, which must not stay.
    for (const [chain, sources] of [['btc', []], ['tron', ['--tokens', 'USDT', 'USDC', '--no-trx']], ['eth', ['--network', 'polygon', '--tokens', 'all']]]) {
      const options = ['--start-date', '2024-01-02', '--hub-fanout-threshold', '200', '--rate-sleep', '0.5', ...sources];
      await GV.app.LogStep(own, 'crawl started', { chain, run_folder: '/deep-' + chain, args: ['--depth', '6', '--max-addresses', '150', '--window-days', '90', '--direction', 'backward', ...options, '--exclude', 'Xa', 'Yb', '--out', 'f'] });
      const kept = runs[own]; runs[own] = { chain, nodes: 'n', edges: 'e', dir: '/deep-' + chain };
      $('cResume').checked = false; $('cDepth').value = 3; $('cWin').value = 270; $('cDir').value = 'forward';
      openCrawler(chain); $('cSleep').value = 0.5; $('cAnchor').value = '2025-01-01'; $('cHub').value = 7; $('cExclude').value = 'other'; $('cNet').value = 'linea'; $('cInternal').checked = true;
      $('cResume').click(); await wait(300);
      check(`Continue keeps the depth of the ${chain} crawl`, /--depth 6 .*--window-days 90 --direction backward/.test($('cCmd').textContent), $('cCmd').textContent);
      check(`Continue keeps the other options of the ${chain} crawl`, $('cCmd').textContent.includes(` --direction backward ${options.join(' ')} `) && / --exclude Xa Yb --out /.test($('cCmd').textContent) && !/--internal|--anchor-date/.test($('cCmd').textContent), $('cCmd').textContent);
      check(`Continue can't change the depth of the ${chain} crawl`, $('cDepth').disabled);
      $('dCrawl').close(); runs[own] = kept;
    }
    const last = runs[own]; runs[own] = { chain: 'btc', nodes: 'n', edges: 'e', dir: '/not-logged' }; $('cResume').checked = false;
    openCrawler('btc'); $('cResume').click(); await wait(300);
    check("Continue says when it can't bring the options back", /doesn't have the last crawl's options/.test($('toast').textContent) && !$('cDepth').disabled, $('toast').textContent);
    $('dCrawl').close(); $('cChain').value = 'eth'; runs[own] = last;
    // Another case starts from the defaults, but with the same key and chain.
    $('cKey').value = 'typed-key';
    await go(s.from); openCrawler();
    check("a case's crawl options stay in its tab", !/--start-date|--hub|--exclude|--no-trx/.test($('cCmd').textContent) && $('cDepth').value === '3' && !$('cDepth').disabled && $('cEvmTok').value === 'USDT USDC' && $('cKey').value === 'typed-key' && $('cChain').value === 'eth', $('cCmd').textContent);
    $('dCrawl').close(); await go(own); $('cKey').value = '';
    $('cDepth').value = 3; $('cWin').value = 270; $('cDir').value = 'forward';
    openCrawler('btc'); $('cResume').checked = true; runCrawler(); await wait(300);
    check('Continue stays in its case', tabs.length === count && caseId() === own && (await kinds(own, 'crawl started')) === 6);
    crawlEnd({ stopped: true }); $('dCrawl').close(); $('cResume').checked = false; $('cAdd').checked = true;
    // A crawl that failed halfway loads what it found and says it is not complete.
    openCrawler('btc', '1A1zP1eP5QGefi2DMPTfTL5SLmv7DivfNa'); runCrawler(); await wait(300);
    crawlEnd({ have: true, edges: 'e', nodes: 'n', error: 'daily limit used up' }); await wait(500);
    check('a failed crawl says so once loaded', !!key(A('d')) && /failed before the end: daily limit used up/.test($('toast').textContent), $('toast').textContent);
    const loaded = await GV.app.CaseSteps(caseId(), ['crawl loaded']);
    check('and in the case log', loaded.at(-1).data.error === 'daily limit used up');
    // A crawl that loads nothing says why in the case log.
    for (const [why, d, text] of [['no output', { error: 'bad key' }, ''], ['no transactions', { have: true, edges: 'e', nodes: 'n' }, 'from,to\n']]) {
      App.ReadTextFile = () => Promise.resolve(text);
      openCrawler('btc', '1A1zP1eP5QGefi2DMPTfTL5SLmv7DivfNa'); runCrawler(); await wait(300);
      crawlEnd(d); await wait(300); $('dCrawl').close();
      const ended = (await GV.app.CaseSteps(caseId(), ['crawl ended']) || []).at(-1)?.data || {};
      check(`a crawl with ${why} is in the case log`, ended.not_loaded === why && ended.error === (d.error || ''), JSON.stringify(ended));
    }
    Object.assign(App, real);

    // Every route: only links in time order towards B (X is reached after its
    // link to B; N's bypass is too late, so M is a chokepoint only in time);
    // a same-day bank line counts; undated parallel routes are both kept.
    csv('from,to,value_eth,timestamp,tx_hash\n'
      + 'A,X,1,2024-01-10T00:00:00Z,h1\nX,B,1,2024-01-05T00:00:00Z,h2\nA,M,1,2024-01-01T00:00:00Z,h3\nM,B,1,2024-01-02T15:00:00Z,h4\n'
      + 'A,N,1,2024-01-05T00:00:00Z,h5\nN,B,1,2024-01-03T00:00:00Z,h6\nM,D,1,2024-01-01T12:00:00Z,h7\nD,B,1,2024-01-01,h8\n', 'routes.csv'); await wait(300);
    const lab = (set) => [...set].map(nodeLabel).sort().join();
    let c = connects(key('A'), key('B'));
    check('every route in time order', lab(c.nodes) === 'A,B,D,M', lab(c.nodes));
    check('chokepoint made by time order', lab(chokepoints(key('A'), key('B'), c)) === 'M', lab(chokepoints(key('A'), key('B'), c)));
    csv('from,to\nA,Y\nY,B\nA,Z\nZ,B\n', 'diamond.csv'); await wait(300);
    c = connects(key('A'), key('B'));
    check('parallel undated routes kept, no chokepoint', lab(c.nodes) === 'A,B,Y,Z' && !chokepoints(key('A'), key('B'), c).length, lab(c.nodes));
    // All routes at once: parallel routes add up; a second link dated before
    // the first carries nothing; of a link's two transactions only the later counts.
    const flowOf = () => maxFlow(key('A'), key('B'), new Set(graph.edges())).amount;
    csv('from,to,value_eth\nA,Y,2\nY,B,2\nA,Z,3\nZ,B,3\n', 'flow-parallel.csv'); await wait(300);
    check('max flow adds parallel routes', flowOf() === 5, flowOf());
    csv('from,to,value_eth,timestamp,tx_hash\nA,P,5,2024-01-02T00:00:00Z,f1\nP,B,5,2024-01-01T00:00:00Z,f2\n', 'flow-order.csv'); await wait(300);
    check('max flow keeps time order', flowOf() === 0, flowOf());
    csv('from,to,value_eth,timestamp,tx_hash\nA,M,5,2024-01-02T00:00:00Z,g1\nM,B,4,2024-01-01T00:00:00Z,g2\nM,B,3,2024-01-03T00:00:00Z,g3\n', 'flow-multi.csv'); await wait(300);
    check('max flow uses each transaction by its time', flowOf() === 3, flowOf());
    csv('from,to,value_eth,timestamp,tx_hash\nA,M,5,2024-01-02T00:00:00Z,k1\nM,B,4,2024-01-03T00:00:00Z,k2\nM,B,,2024-01-04T00:00:00Z,k3\n', 'flow-noamount.csv'); await wait(300);
    check('max flow refused when a transaction has no amount', maxFlow(key('A'), key('B'), new Set(graph.edges())) === null);
    // A graph saved before v0.48.0 says its Bitcoin amounts may be wrong, on
    // opening and beside "At most", also after a new crawl is added to it.
    const btcCsv = (tx) => `from,to,value_btc,tx_hash\nA,B,2,${tx}\n`;
    csv(btcCsv('b1'), 'btc-new.csv'); await wait(300);
    const now = compactJson();
    check('new Bitcoin amounts are marked', now.btcCapped === true && $('toast').textContent !== OLD_BTC);
    const { btcCapped: _, ...old } = now;
    load(R.readJson(old), 'old.json', 'replace'); await wait(300);
    check('old Bitcoin amounts said on opening', $('toast').textContent === OLD_BTC);
    load(R.readCsvs([{ name: 'add.csv', text: btcCsv('b2') }]), 'add.csv', 'add'); await wait(300);
    check('adding a crawl leaves the graph unmarked', graph.size === 2 && !R.readJson(compactJson()).btcCapped);
    tracePath(key('A'), key('B')); await wait(200); $('pAll').click(); await wait(200);
    const said = $('details').textContent.split(OLD_BTC).length - 1;
    check('old Bitcoin amounts said beside each At most', said === 2, said);
    check('a saved trace says so too', traceRecord('t', [], [], 'forward').btc_capped === false);
    clearPath();
    // Failed transactions are left out, and a graph saved when they counted says so.
    csv('from,to,value_eth,tx_hash,is_error\nA,B,5,r1,1\nA,B,1,r2,0\nA,C,7,r3,1\n', 'failed.csv'); await wait(300);
    const fresh = compactJson();
    check('failed transactions left out of the graph', graph.size === 1 && graph.getEdgeAttribute(graph.edges()[0], 'label') === '1 ETH' && /Left out 2 failed/.test($('toast').textContent), $('toast').textContent);
    const { noFailed: _f, ...before } = fresh;
    load(R.readJson(fresh), 'fresh.json', 'replace'); await wait(300);
    check('a graph without failed transactions is not warned about', $('toast').textContent !== OLD_FAILED && meta.noFailed);
    load(R.readJson(before), 'before.json', 'replace'); await wait(300);
    check('old amounts with failed transactions said on opening', $('toast').textContent === OLD_FAILED);
    tracePath(key('A'), key('B')); await wait(200); $('pAll').click(); await wait(200);
    check('and beside each At most', $('details').textContent.split(OLD_FAILED).length - 1 === 2);
    check('and in a saved trace', traceRecord('t', [], [], 'forward').no_failed === false);
    clearPath();
    csv('from,to,value_eth\nA,Y,2\nY,B,2\nA,Z,0.001\nZ,B,0.001\n', 'flow-dust.csv'); await wait(300);
    $('minAmt').value = '1'; $('minAmt').dispatchEvent(new Event('input')); await wait(300);
    tracePath(key('A'), key('B')); await wait(200); $('pAll').click(); await wait(200);
    check('routes view says what filters left out', /2 links and 1 entities hidden by filters were left out/.test($('pRoutes').textContent), $('pRoutes').textContent.slice(-200));
    clearPath(); $('minAmt').value = ''; $('minAmt').dispatchEvent(new Event('input')); await wait(200);
    csv('from,to\nA,Y\nY,B\nA,Z\nZ,B\n', 'diamond.csv'); await wait(300);
    tracePath(key('A'), key('B')); await wait(200); $('pAll').click(); await wait(200);
    check('routes view says it is on', flowSet?.to && /Esc clears it/.test($('pRoutes').textContent));
    document.body.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    check('routes view cleared by Esc', !flowSet && pathNodes);
    clearPath();

    // Export lists every format with its description: it needs the wide dialog.
    $('exportBtn').click(); await wait(200);
    check('export dialog wide', rect($('dExport')).width >= 700, rect($('dExport')).width);
    check('export mask is a checkbox, not a stretched box', rect($('expMask')).width < 40, rect($('expMask')).width);
    $('dExport').close();

    // OSINT: a source that did not answer is named, with how far it got.
    csv(`from,to\n${A('a')},${A('b')}\n`, 'osint.csv'); await wait(300);
    const osint = (header, ...rows) => applyOsint(R.parseCsv([header, ...rows].join('\n')));
    osint('address,osint_checked,osint_unchecked,osint_errors', `${A('a')},cryptolabel 2026-12-20T00:00:00Z,ofac,ofac: HTTP 500`, `${A('b')},,"ofac, cryptolabel",cryptolabel: HTTP 429: Daily limit`);
    showPanel('findings');
    check('findings name what was not checked', !$('fGaps').hidden && /ofac: 0 of 2 answered \(HTTP 500\)/.test($('fGaps').textContent)
      && /cryptolabel: 1 of 2 answered \(HTTP 429: Daily limit\)/.test($('fGaps').textContent), $('fGaps').textContent);
    showPanel('');
    // A second run where a source did not answer keeps what it found before,
    // with its date and flag; a source that answered replaces its results.
    const propsOf = (v) => new Map(graph.getNodeAttribute(key(v), 'd').props.map((p) => [p[2] || p[0], p[1]]));
    const cols = 'address,osint_flags,ofac_entity,bitcointalk_mentions,bitcointalk_links,owner_name,osint_checked,osint_unchecked';
    const day = (d, ...sources) => `"${sources.map((x) => `${x} 2026-12-${d}T00:00:00Z`).join('\n')}"`;
    osint(cols, `${A('a')},SANCTIONED MENTIONED NAMED,BAD (SDN 1),3,https://bitcointalk.org/x,Someone,${day(20, 'ofac', 'bitcointalk', 'cryptolabel')},`);
    osint(cols, `${A('a')},,,,,,${day(21, 'hackernews', 'cryptolabel')},bitcointalk`);
    const p2 = propsOf(A('a'));
    select(key(A('a')));
    check('property names stay in their column', [...document.querySelectorAll('#details dt')].every((d) => d.scrollWidth <= d.clientWidth));
    check('a failed or skipped source keeps earlier findings', p2.get('osint_flags') === 'SANCTIONED MENTIONED' && p2.get('ofac_entity') === 'BAD (SDN 1)' && p2.get('bitcointalk_links')
      && /ofac 2026-12-20/.test(p2.get('osint_checked')) && p2.get('osint_unchecked') === 'bitcointalk', JSON.stringify([...p2]));
    check('a source that answered replaces its findings', !p2.has('owner_name') && /cryptolabel 2026-12-21/.test(p2.get('osint_checked')));
    osint(cols, `${A('a')},,,0,,,${day(22, 'ofac', 'bitcointalk')},`);
    const p3 = propsOf(A('a'));
    check('clean answers clear earlier findings', !p3.has('osint_flags') && !p3.has('ofac_entity') && !p3.has('bitcointalk_links') && !p3.has('osint_unchecked'), JSON.stringify([...p3]));
    // The label an earlier answer wrote goes with it; the rest of the label stays.
    const noteOf = (v) => graph.getNodeAttribute(key(v), 'd').notes;
    const labelled = 'address,label,osint_flags,ofac_entity,owner_name,osint_checked';
    graph.getNodeAttribute(key(A('b')), 'd').notes = 'my note';
    osint(labelled, `${A('a')},Someone,NAMED,,Someone,${day(22, 'ofac', 'cryptolabel')}`, `${A('b')},OFAC SANCTIONED: BAD,SANCTIONED,BAD (SDN 1),,${day(22, 'ofac')}`);
    const written0 = [noteOf(A('a')), noteOf(A('b'))].join();
    osint(labelled, `${A('a')},,,,,${day(23, 'ofac', 'cryptolabel')}`, `${A('b')},,,,,${day(23, 'cryptolabel')}`);
    check('a clean answer clears its label, a missing one does not', written0 === 'Someone,OFAC SANCTIONED: BAD · my note' && noteOf(A('a')) === '' && noteOf(A('b')) === 'OFAC SANCTIONED: BAD · my note', written0 + ' then ' + [noteOf(A('a')), noteOf(A('b'))]);
    // The same when the saved OFAC list is updated, but not for an older list.
    const wasSanctions = sanctions;
    sanctions = { found: new Map(), asOf: '2026-12-21T00:00:00Z', sha256: 'older' }; applyChecks();
    const kept0 = noteOf(A('b'));
    sanctions = { found: new Map(), asOf: '2026-12-23T00:00:00Z', sha256: 'newer' }; applyChecks();
    check('an address a newer OFAC list leaves out is not sanctioned', /^OFAC/.test(kept0) && noteOf(A('b')) === 'my note' && !propsOf(A('b')).has('ofac_entity') && !propsOf(A('b')).has('osint_flags'), kept0 + ' then ' + noteOf(A('b')) + JSON.stringify([...propsOf(A('b'))]));
    // A list saved earlier on the day OSINT found the address says nothing newer.
    osint(labelled, `${A('b')},OFAC SANCTIONED: BAD,SANCTIONED,BAD (SDN 1),,ofac 2026-12-24T15:00:00Z`);
    const listAt = (time) => { sanctions = { found: new Map(), asOf: `2026-12-24T${time}Z`, sha256: time }; applyChecks(); return propsOf(A('b')).has('ofac_entity'); };
    const sameDay = [listAt('09:00:00'), listAt('16:00:00')].join();
    check('the OFAC list is compared by its time', sameDay === 'true,false', sameDay);
    sanctions = wasSanctions; graph.getNodeAttribute(key(A('b')), 'd').notes = '';
    // EXCHANGE goes when the source that said it answers with nothing, and an
    // OSINT label joins the local check's note of an old blacklist.
    graph.getNodeAttribute(key(A('a')), 'd').notes = 'USDT_blacklisted (black_list)';
    const names = 'address,label,osint_flags,owner_name,owner_category,etherscan_tag,osint_checked';
    osint(names, `${A('a')},USDT_blacklisted (black_list) · Binance,EXCHANGE,Binance,Exchange,Some Fund,${day(23, 'cryptolabel', 'etherscan tags')}`);
    check('EXCHANGE from the source that names one', propsOf(A('a')).get('osint_flags') === 'EXCHANGE' && exchangeOf(key(A('a'))) === 'binance'
      && / · Binance$/.test(graph.getNodeAttribute(key(A('a')), 'd').notes), graph.getNodeAttribute(key(A('a')), 'd').notes);
    osint(names, `${A('a')},,,,,,${day(24, 'cryptolabel')}`);
    check('EXCHANGE goes with its evidence', propsOf(A('a')).get('osint_flags') === 'NAMED' && exchangeOf(key(A('a'))) === '', propsOf(A('a')).get('osint_flags'));
    // One source that says both exchange and crime names neither: no EXCHANGE
    // flag, nothing to ask an exchange for, never a service to leave out.
    csv(`from,to,value_eth,timestamp,tx_hash\n${A('a')},${A('b')},1,2024-01-01T00:00:00Z,0x1\n`, 'conflict.csv'); await wait(300);
    graph.getNodeAttribute(key(A('a')), 'd').notes = 'Binance'; // an earlier version's label
    osint('address,label,osint_flags,owner_name,owner_category,owner_label,osint_checked', `${A('a')},x,LABEL_CONFLICT,Binance,Exchange,Blackmail (Crime),${day(20, 'cryptolabel')}`);
    const both = 'conflicting labels: Binance (Exchange) / Blackmail (Crime)', shownAs = graph.getNodeAttribute(key(A('a')), 'd').notes;
    check('an exchange also labelled a crime is a conflict', propsOf(A('a')).get('osint_flags') === 'LABEL_CONFLICT' && shownAs === both
      && !exchangeContacts().rows.length && !serviceTag(key(A('a'))), shownAs + ' ' + JSON.stringify(exchangeContacts().rows));
    osint('address,label,osint_flags,owner_name,owner_category,owner_label,osint_checked', `${A('b')},Kraken,EXCHANGE,Kraken,Exchange,Exchange Cold Wallet,${day(20, 'cryptolabel')}`);
    check('an exchange contact names its source', exchangeContacts().rows.map((r) => r.exchange + r.source).join() === 'krakenCryptoLabel', JSON.stringify(exchangeContacts().rows));
    // Only labels the examiner typed are offered as theirs.
    const c1 = addEntity({ value: A('c'), type: 'Address', notes: 'my finding' }), typed = JSON.parse(JSON.stringify(graph.getNodeAttribute(key(A('a')), 'd')));
    const ticked = async () => { closeDetails(); selected = null; await openTags(); const t = [...$('tMine').querySelectorAll('input')].map((i) => +i.checked + ' ' + i.closest('label').querySelector('span').textContent); $('dTags').close(); return t.sort().join(); };
    await wait(200);
    const mineBefore = await ticked();
    check('labels from sources are not ticked as yours', mineBefore === `0 Kraken,0 ${both},1 my finding`, mineBefore);
    editNode(key(A('a')), { ...typed, notes: 'extortion wallet' }); editNode(key(A('b')), { ...graph.getNodeAttribute(key(A('b')), 'd'), notes: 'A. (masked)' }, 'exchange reply'); await wait(200);
    const mineAfter = await ticked();
    check('a label you typed over a source is yours', !!c1 && mineAfter === '0 A. (masked),1 extortion wallet,1 my finding', mineAfter);
    // The printed report: at the width of an A4 page every table fits, with whole hashes.
    await GV.app.LogStep(caseId(), 'file opened', { name: 'n'.repeat(300), sha256: 'a'.repeat(64) });
    const written = await GV.app.MakeReport((await GV.app.CaseLog(caseId())).case, { Number: '', Examiner: '', Org: '', Notes: '' }, false);
    const sheet = document.createElement('iframe'); sheet.style.cssText = 'position:fixed;left:0;top:0;width:700px;height:900px';
    sheet.srcdoc = await GV.app.ReadTextFile(written.path); document.body.appendChild(sheet); await wait(500);
    const pageDoc = sheet.contentDocument, wide = [...pageDoc.querySelectorAll('table')].map((t) => Math.round(rect(t).right)), earlier = (await GV.app.CaseSteps(caseId(), ['edit entity'])).pop().hash;
    check('the report fits the printed page', wide.length > 3 && Math.max(...wide) <= 700, wide.join());
    check('the report prints whole entry hashes', [...pageDoc.querySelectorAll('td.hash')].some((td) => td.textContent === earlier));
    sheet.remove();
    // A step the case log refuses is said so, and stays said.
    App.LogStep = () => { window.runtime.EventsEmit('caselog:error', 'quesito (disk full)'); return Promise.reject(new Error('disk full')); };
    document.querySelectorAll('dialog[open]').forEach((d) => d.close());
    $('exportBtn').click(); await wait(400);
    Object.assign($('qF').question, { value: 'Q' }); $('qF').answer.value = 'typed'; $('qF').requestSubmit(); await wait(300);
    check('a quesito not logged is not called logged', /NOT logged/.test($('toast').textContent) && $('qF').answer.value === 'typed', $('toast').textContent);
    $('dExport').close(); select(key(A('a')));
    $('findWhat').value = 'x'; $('findWhy').value = 'y'; await judgeFinding(key(A('a')), 'confirmed');
    check('a finding not logged is not called logged', /NOT in the case log/.test($('toast').textContent), $('toast').textContent);
    await recordSeizure(key(A('a')), { asset: 'ETH', amount: '5', date: '2024-01-02' });
    check('a seizure not logged is not called recorded', /NOT recorded/.test($('toast').textContent) && !propsOf(A('a')).has('Seizure'), $('toast').textContent);
    App.LogStep = real.LogStep;
    check('the warning stays until closed', /quesito \(disk full\)/.test($('logFail')?.textContent));
    $('logFail').lastChild.click();
    check('and can be closed', !$('logFail'));
    await GV.app.WatchRemove(caseId(), A('a'));
    // OSINT names the mention sites, and unticking them leaves them out.
    openOsint(null); $('oMent').checked = false;
    let sent = [];
    App.StartCrawl = (kind, args) => { sent = args; return Promise.resolve(); };
    $('oRun').click(); await wait(500);
    App.StartCrawl = real.StartCrawl; crawlEnd({ stopped: true }); $('oMent').checked = true;
    check('mentions can be left out', /BitcoinTalk.*Hacker News/.test($('dOsint').textContent) && sent.includes('mentions'), sent.join(' '));
    $('dOsint').close();
    // Each address goes with its links' networks, and what is only true on one
    // network says which; an earlier answer about Ethereum stays, named.
    csv(`from,to,hash,network\n${A('a')},${A('b')},h1,polygon\n${A('c')},${A('a')},h2,polygon\n${A('a')},${A('c')},h3,\n${A('b')},${A('c')},h4,\n`, 'networks.csv'); await wait(300);
    let list = '';
    App.StartCrawl = () => Promise.resolve(); App.WriteTextFile = (path, text) => { list = text; return Promise.resolve(); };
    openOsint(null); $('oRun').click(); await wait(500);
    App.StartCrawl = real.StartCrawl; App.WriteTextFile = real.WriteTextFile; crawlEnd({ stopped: true }); $('dOsint').close();
    check('OSINT gets the networks of each address', list.includes(`${A('a')},Address,polygon;ethereum\n`) && list.includes(`${A('b')},Address,polygon;ethereum\n`), list);
    osint('address,chain,frozen,balance,balance_unit,osint_flags,osint_checked', `${A('a')},eth,USDT 5.00,1,ETH,FROZEN,${day(20, 'freeze', 'balance')}`);
    osint('address,chain,network,balance,balance_unit,delegated_to,is_contract,is_contract_network,osint_checked,osint_unchecked', `${A('a')},eth,polygon,2,POL,${A('d')},True,polygon,${day(21, 'balance', 'contract code')},"network arbitrum, freeze"`);
    const p4 = graph.getNodeAttribute(key(A('a')), 'd').props.map((p) => p[0] + '=' + p[1]);
    check('balances and freezes name their network', p4.includes('balance (POL) on polygon=2') && p4.includes('frozen on ethereum=USDT 5.00') && p4.includes('osint_flags=FROZEN')
      && p4.includes(`delegated_to on polygon=${A('d')}`) && p4.includes('is_contract=True') && p4.includes('is_contract_network=polygon')
      && !p4.some((p) => p.startsWith('balance (ETH)')), p4.join(' | '));

    // Findings: grey-out ends when the panel closes or on Esc.
    showPanel('findings'); $('fDim').checked = true; $('fDim').oninput();
    showPanel('filters');
    check('findings dimming cleared on leaving', findSet === null && !$('fDim').checked);
    showPanel('findings'); $('fDim').checked = true; $('fDim').oninput();
    document.body.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    check('findings dimming cleared by Esc', findSet === null);
    showPanel('');
    return failures;
  }
  window.gvSelfTest = run;
})();
