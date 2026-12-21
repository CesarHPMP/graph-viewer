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
    check('address on one line', getComputedStyle(document.querySelector('#details .val')).whiteSpace === 'nowrap');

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
