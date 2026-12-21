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

    // Export lists every format with its description: it needs the wide dialog.
    $('exportBtn').click(); await wait(200);
    check('export dialog wide', rect($('dExport')).width >= 700, rect($('dExport')).width);
    check('export mask is a checkbox, not a stretched box', rect($('expMask')).width < 40, rect($('expMask')).width);
    $('dExport').close();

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
