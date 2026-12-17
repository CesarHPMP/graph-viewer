/* Parses dropped files off the main thread. */
importScripts('vendor/fflate.min.js', 'readers.js');

const td = new TextDecoder();
const say = (text) => postMessage({ type: 'progress', text });

onmessage = (ev) => {
  try {
    const t0 = performance.now();
    const files = ev.data.files; // [{name, buf}]
    let graph = null;
    const csvs = [];
    for (const f of files) {
      const b = new Uint8Array(f.buf);
      const name = f.name.toLowerCase();
      if (b[0] === 0x50 && b[1] === 0x4b) {
        say(`Unpacking ${f.name}`);
        const zip = fflate.unzipSync(b);
        graph = MaltegoReader.readZip(zip, (x) => fflate.inflateSync(x), say);
      } else if (name.endsWith('.json')) {
        say(`Reading ${f.name}`);
        graph = MaltegoReader.readJson(JSON.parse(td.decode(b)));
      } else if (/\.(graphml|xml)$/.test(name)) {
        say(`Reading ${f.name}`);
        graph = MaltegoReader.readGraphml(td.decode(b));
      } else {
        csvs.push({ name: f.name, text: td.decode(b) });
      }
    }
    if (csvs.length) {
      say('Reading CSV rows');
      graph = MaltegoReader.readCsvs(csvs);
    }
    if (!graph) throw new Error('Nothing to read in these files.');
    graph.ms = Math.round(performance.now() - t0);
    postMessage({ type: 'done', graph });
  } catch (e) {
    postMessage({ type: 'error', text: e.message || String(e) });
  }
};
