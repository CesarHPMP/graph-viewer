/* Maltego graph reader.
 * .mtgl (Maltego 4.x "graph" files) are zip archives holding Lucene 5.x indexes:
 *   Graphs/GraphN/{Structure,Data,Layout}{Entities,Links}/
 * Every document carries a __key that joins the indexes. This file implements just
 * enough of Lucene's on-disk format (segments_N, .si, compound .cfs/.cfe, .fnm,
 * compressed stored fields .fdt and live docs .liv) to read the stored fields.
 * Also reads .mtgx (zipped GraphML) and plain .graphml.
 * Exposes self.MaltegoReader = { readMtgl(files), readGraphml(text), readZip(files) }.
 */
(function (root) {
  'use strict';
  const td = new TextDecoder();

  class In {
    constructor(buf, pos = 0, end = buf.length) { this.b = buf; this.p = pos; this.end = end; }
    byte() { if (this.p >= this.end) throw new Error('EOF'); return this.b[this.p++]; }
    bytes(n) { const s = this.b.subarray(this.p, this.p + n); this.p += n; return s; }
    int() { const b = this.b, p = this.p; this.p += 4; return ((b[p] << 24) | (b[p + 1] << 16) | (b[p + 2] << 8) | b[p + 3]) >>> 0; }
    long() { const hi = this.int(), lo = this.int(); return hi * 4294967296 + lo; } // fine for small longs (gens, offsets)
    signedLong() { const hi = this.int() | 0, lo = this.int(); return hi * 4294967296 + lo; }
    vint() { let b = this.byte(), v = b & 0x7f, s = 7; while (b & 0x80) { b = this.byte(); v += (b & 0x7f) * 2 ** s; s += 7; } return v; }
    vbig() { let b = this.byte(), v = BigInt(b & 0x7f), s = 7n; while (b & 0x80) { b = this.byte(); v |= BigInt(b & 0x7f) << s; s += 7n; } return v; }
    string() { const n = this.vint(); return td.decode(this.bytes(n)); }
    strMap() { const n = this.vint(), m = {}; for (let i = 0; i < n; i++) { const k = this.string(); m[k] = this.string(); } return m; }
    strSet() { const n = this.vint(), s = []; for (let i = 0; i < n; i++) s.push(this.string()); return s; }
    header() { // CodecUtil index header
      const magic = this.int(); if (magic !== 0x3fd76c17) throw new Error('bad codec header');
      const codec = this.string(); const version = this.int();
      return { codec, version };
    }
    indexHeader() { const h = this.header(); this.p += 16; const n = this.byte(); h.suffix = td.decode(this.bytes(n)); return h; }
  }

  // LZ4 block decompression into dest starting at dOff; stops once dOff >= limit.
  function lz4(inp, limit, dest, dOff) {
    do {
      const token = inp.byte();
      let lit = token >>> 4;
      if (lit) {
        if (lit === 15) { let l; while ((l = inp.byte()) === 255) lit += 255; lit += l; }
        dest.set(inp.bytes(lit), dOff); dOff += lit;
      }
      if (dOff >= limit) break;
      const off = inp.byte() | (inp.byte() << 8);
      let ml = token & 15;
      if (ml === 15) { let l; while ((l = inp.byte()) === 255) ml += 255; ml += l; }
      ml += 4;
      let s = dOff - off;
      if (off >= ml) { dest.copyWithin(dOff, s, s + ml); dOff += ml; }
      else { for (let e = dOff + ml; dOff < e;) dest[dOff++] = dest[s++]; }
    } while (dOff < limit);
    return dOff;
  }

  // PackedInts PACKED format, big-endian bit order, ceil(n*bpv/8) bytes.
  function packed(inp, n, bpv) {
    const out = new Array(n), nbytes = Math.ceil(n * bpv / 8), bytes = inp.bytes(nbytes);
    let bit = 0;
    for (let i = 0; i < n; i++) {
      let v = 0;
      for (let k = 0; k < bpv; k++, bit++) v = v * 2 + ((bytes[bit >> 3] >> (7 - (bit & 7))) & 1);
      out[i] = v;
    }
    return out;
  }

  const b36 = g => g.toString(36);

  // Read one Lucene index directory. dir: { name -> Uint8Array }. Returns array of docs (live only),
  // each doc an array of [fieldName, value] pairs (values as strings / numbers).
  function readIndex(dir, inflateRaw) {
    const segFiles = Object.keys(dir).filter(n => /^segments_[0-9a-z]+$/.test(n));
    if (!segFiles.length) return [];
    segFiles.sort((a, b) => parseInt(b.slice(9), 36) - parseInt(a.slice(9), 36));
    const si = new In(dir[segFiles[0]]);
    si.indexHeader();
    si.vint(); si.vint(); si.vint();
    si.long(); si.int();
    const numSeg = si.int();
    if (numSeg > 0) { si.vint(); si.vint(); si.vint(); }
    const segs = [];
    for (let i = 0; i < numSeg; i++) {
      const name = si.string();
      if (si.byte() === 1) si.p += 16;
      si.string(); // codec
      const delGen = si.signedLong(); si.int(); si.signedLong(); si.signedLong();
      si.strSet();
      const ndv = si.int(); for (let k = 0; k < ndv; k++) { si.int(); si.strSet(); }
      segs.push({ name, delGen });
    }
    const docs = [];
    for (const seg of segs) readSegment(dir, seg, docs, inflateRaw);
    return docs;
  }

  function readSegment(dir, seg, docs, inflateRaw) {
    const s = new In(dir[seg.name + '.si']);
    s.indexHeader();
    s.int(); s.int(); s.int();
    const maxDoc = s.int();
    const compound = s.byte() === 1;
    s.strMap(); s.strSet();
    const attrs = s.strMap();
    const deflate = /BEST_COMPRESSION/.test(attrs['Lucene50StoredFieldsFormat.mode'] || '');

    let files = {};
    if (compound) {
      const e = new In(dir[seg.name + '.cfe']); e.indexHeader();
      const data = dir[seg.name + '.cfs'];
      const n = e.vint();
      for (let i = 0; i < n; i++) { const id = e.string(); const off = e.long(), len = e.long(); files[id] = data.subarray(off, off + len); }
    } else {
      for (const k in dir) if (k.startsWith(seg.name + '.') || k.startsWith(seg.name + '_')) files[k.slice(seg.name.length)] = dir[k];
    }
    // field infos
    const fnmKey = Object.keys(files).find(k => k.endsWith('.fnm'));
    const f = new In(files[fnmKey]); f.indexHeader();
    const nf = f.vint(), fieldNames = [];
    for (let i = 0; i < nf; i++) { const name = f.string(); const num = f.vint(); f.byte(); f.byte(); f.byte(); f.long(); f.strMap(); fieldNames[num] = name; }

    // live docs
    let live = null;
    if (seg.delGen > 0) {
      const lv = dir[seg.name + '_' + b36(seg.delGen) + '.liv'];
      if (lv) {
        const l = new In(lv); l.indexHeader();
        const words = Math.ceil(maxDoc / 64); live = new Uint8Array(words * 64);
        // each long is big-endian; bit i of word w => doc w*64+i
        for (let w = 0; w < words; w++) { const hi = l.int(), lo = l.int(); for (let k = 0; k < 32; k++) { live[w * 64 + k] = (lo >>> k) & 1; live[w * 64 + 32 + k] = (hi >>> k) & 1; } }
      }
    }

    const fdt = new In(files['.fdt'] || files[Object.keys(files).find(k => k.endsWith('.fdt'))]);
    fdt.indexHeader();
    const chunkSize = fdt.vint(); fdt.vint();
    let doc = 0, buf = new Uint8Array(chunkSize * 2 + 64);
    while (doc < maxDoc) {
      const docBase = fdt.vint(), token = fdt.vint(), chunkDocs = token >>> 1, sliced = token & 1;
      if (docBase !== doc) throw new Error('stored fields out of sync');
      let nsf, offs = new Array(chunkDocs + 1); offs[0] = 0;
      if (chunkDocs === 1) { nsf = [fdt.vint()]; offs[1] = fdt.vint(); }
      else {
        const bs = fdt.vint();
        if (bs === 0) { const v = fdt.vint(); nsf = new Array(chunkDocs).fill(v); } else nsf = packed(fdt, chunkDocs, bs);
        const bl = fdt.vint();
        if (bl === 0) { const v = fdt.vint(); for (let i = 0; i < chunkDocs; i++) offs[i + 1] = (i + 1) * v; }
        else { const lens = packed(fdt, chunkDocs, bl); for (let i = 0; i < chunkDocs; i++) offs[i + 1] = offs[i] + lens[i]; }
      }
      const total = offs[chunkDocs];
      if (buf.length < total + 64) buf = new Uint8Array(total + 64);
      if (total > 0) {
        if (deflate) {
          let got = 0;
          const step = sliced ? chunkSize : total;
          while (got < total) {
            const len = fdt.vint(); const out = inflateRaw(fdt.bytes(len));
            buf.set(out, got); got += Math.min(step, total - got);
          }
        } else if (sliced) {
          for (let got = 0; got < total;) { const n = Math.min(chunkSize, total - got); const tmp = new Uint8Array(n + 64); lz4(fdt, n, tmp, 0); buf.set(tmp.subarray(0, n), got); got += n; }
        } else lz4(fdt, total, buf, 0);
      }
      for (let i = 0; i < chunkDocs; i++, doc++) {
        if (live && !live[doc]) continue;
        const d = new In(buf, offs[i], offs[i + 1]), fields = [];
        for (let k = 0; k < nsf[i]; k++) {
          const info = d.vint(), num = Math.floor(info / 8), type = info & 7;
          let v;
          if (type === 0) v = d.string();
          else if (type === 1) v = d.bytes(d.vint()).slice();
          else if (type === 2) { const z = d.vint(); v = (z % 2) ? -(z + 1) / 2 : z / 2; }
          else if (type === 4) {
            const h = d.byte(); let bits = BigInt(h & 31); if (h & 32) bits |= d.vbig() << 5n;
            let l = (bits >> 1n) ^ -(bits & 1n); const m = h & 0xc0;
            if (m) l *= m === 0x40 ? 1000n : m === 0x80 ? 3600000n : 86400000n;
            v = l.toString();
          }
          else if (type === 3) { // zfloat
            const b = d.byte();
            if (b === 0xff) v = new DataView(d.bytes(4).slice().buffer).getFloat32(0);
            else if (b & 0x80) v = (b & 0x7f) - 1;
            else { const r = d.bytes(3); v = new DataView(new Uint8Array([b, r[0], r[1], r[2]]).buffer).getFloat32(0); }
          } else if (type === 5) { // zdouble
            const b = d.byte();
            if (b === 0xff) v = new DataView(d.bytes(8).slice().buffer).getFloat64(0);
            else if (b === 0xfe) v = new DataView(d.bytes(4).slice().buffer).getFloat32(0);
            else if (b & 0x80) v = (b & 0x7f) - 1;
            else { const r = d.bytes(7); const a = new Uint8Array(8); a[0] = b; a.set(r, 1); v = new DataView(a.buffer).getFloat64(0); }
          } else throw new Error('unsupported stored field type ' + type);
          fields.push([fieldNames[num], v]);
        }
        docs.push(fields);
      }
    }
  }

  const clean = n => n.replace(/\[[a-z:]+\]/g, '');
  // turn "properties[map]|transform?version[map]|value:string[string]" into nested path
  function docToObj(fields) {
    const o = {};
    for (const [name, v] of fields) {
      const k = clean(name);
      if (k in o) { if (!Array.isArray(o[k])) o[k] = [o[k]]; o[k].push(v); } else o[k] = v;
    }
    return o;
  }

  function props(o) {
    // collect properties|<name>|value:<type>, displayName, hidden
    const p = {};
    for (const k in o) {
      const m = /^properties\|([^|]+)\|(.+)$/.exec(k);
      if (!m) continue;
      const name = m[1].replace(/[^\w.:-]/g, '.');
      const e = p[name] || (p[name] = {});
      if (m[2].startsWith('value')) e.value = o[k], e.type = m[2].slice(6);
      else e[m[2]] = o[k];
    }
    const out = [];
    for (const name in p) {
      const e = p[name];
      if (e.value === undefined || e.hidden === 't') continue;
      let v = e.value;
      if (e.type === 'datetime' && /^-?\d+$/.test(String(v))) v = new Date(+v).toISOString().replace('T', ' ').slice(0, 19) + ' UTC';
      if (e.type === 'boolean') v = v === 't' ? 'true' : v === 'f' ? 'false' : v;
      out.push([e.displayName || name, Array.isArray(v) ? v.join(', ') : String(v), name]);
    }
    return out;
  }

  // Build { nodes:[{id,label,type,x,y,props,notes,bookmark}], edges:[{s,t,label,props}], types:{id:{name,category}} }
  function readMtgl(files, inflateRaw, progress) {
    const graphs = {};
    for (const path in files) {
      const m = /^Graphs\/([^/]+)\/([^/]+)\/([^/]+)$/.exec(path);
      if (!m) continue;
      ((graphs[m[1]] ||= {})[m[2]] ||= {})[m[3]] = files[path];
    }
    const gname = Object.keys(graphs).sort()[0];
    if (!gname) throw new Error('No graph found inside this file.');
    const G = graphs[gname];
    const step = (s) => progress && progress(s);
    step('Reading entity structure'); const sE = readIndex(G.StructureEntities || {}, inflateRaw).map(docToObj);
    step('Reading entity data'); const dE = readIndex(G.DataEntities || {}, inflateRaw).map(docToObj);
    step('Reading layout'); const lE = readIndex(G.LayoutEntities || {}, inflateRaw).map(docToObj);
    step('Reading links'); const sL = readIndex(G.StructureLinks || {}, inflateRaw).map(docToObj);
    const dL = readIndex(G.DataLinks || {}, inflateRaw).map(docToObj);

    const data = new Map(dE.map(d => [d.__key, d]));
    const lay = new Map(lE.map(d => [d.__key, d]));
    const nodes = [], seen = new Set();
    for (const s of sE) {
      const k = s.__key; if (seen.has(k)) continue; seen.add(k);
      const d = data.get(k) || {}, l = lay.get(k);
      nodes.push({
        id: k,
        label: d.displayValueStr || d.valueStr || k,
        type: d.type || 'unknown',
        x: l ? +l.x : undefined, y: l ? -l.y : undefined,
        props: props(d),
        notes: d['notes|value'] || '',
        bookmark: d.bookmark !== undefined && +d.bookmark >= 0 ? +d.bookmark : -1,
        weight: d.weight !== undefined ? +d.weight : undefined,
      });
    }
    const ldata = new Map(dL.map(d => [d.__key, d]));
    const edges = [];
    for (const s of sL) {
      if (!seen.has(s.source) || !seen.has(s.target)) continue;
      const d = ldata.get(s.__key) || {};
      edges.push({ s: s.source, t: s.target, label: d.displayValueStr || '', props: props(d) });
    }
    // entity type display names
    const types = {};
    for (const path in files) {
      const m = /^Entities\/(.+)\.entity$/.exec(path);
      if (!m) continue;
      const x = td.decode(files[path]);
      const dn = /displayName="([^"]*)"/.exec(x), cat = /category="([^"]*)"/.exec(x);
      types[m[1]] = { name: dn ? decodeXml(dn[1]) : m[1], category: cat ? decodeXml(cat[1]) : '' };
    }
    return { nodes, edges, types, format: 'Maltego graph (.mtgl)' };
  }

  function decodeXml(s) { return s.replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&quot;/g, '"').replace(/&apos;/g, "'").replace(/&amp;/g, '&'); }

  // GraphML (Maltego .mtgx export, or any GraphML). Uses regex scanning so it works in workers.
  function readGraphml(text) {
    const nodes = [], edges = [], types = {};
    const keys = {};
    for (const m of text.matchAll(/<key\b([^>]*)>/g)) {
      const id = /\bid="([^"]*)"/.exec(m[1]), nm = /attr\.name="([^"]*)"/.exec(m[1]);
      if (id) keys[id[1]] = nm ? nm[1] : id[1];
    }
    const nodeRe = /<node\b([^>]*?)(?:\/>|>([\s\S]*?)<\/node>)/g;
    for (const m of text.matchAll(nodeRe)) {
      const id = decodeXml(/\bid="([^"]*)"/.exec(m[1])[1]);
      const body = m[2] || '';
      const ent = /<mtg:MaltegoEntity\b[^>]*type="([^"]*)"/.exec(body);
      const n = { id, label: id, type: ent ? ent[1] : 'node', props: [], notes: '', bookmark: -1 };
      if (ent) {
        let main = null;
        for (const f of body.matchAll(/<mtg:Property\b([^>]*)>[\s\S]*?<mtg:Value>([\s\S]*?)<\/mtg:Value>/g)) {
          const name = /name="([^"]*)"/.exec(f[1]), dn = /displayName="([^"]*)"/.exec(f[1]), hidden = /hidden="true"/.test(f[1]);
          const v = decodeXml(f[2].replace(/^<!\[CDATA\[|\]\]>$/g, ''));
          if (!main) main = v;
          if (!hidden) n.props.push([dn ? decodeXml(dn[1]) : name[1], v, name ? name[1] : '']);
        }
        const dv = /<mtg:DisplayInformation>[\s\S]*?<mtg:DisplayElement[^>]*name="Notes#"[^>]*>(?:<!\[CDATA\[)?([\s\S]*?)(?:\]\]>)?<\/mtg:DisplayElement>/.exec(body);
        if (dv) n.notes = decodeXml(dv[1]);
        const bm = /<mtg:BookmarkInfo[^>]*>/.exec(body);
        n.label = main || id;
        const pos = /<y:Geometry[^>]*?\bx="([-\d.]+)"[^>]*?\by="([-\d.]+)"/.exec(body);
        if (pos) { n.x = +pos[1]; n.y = -pos[2]; }
      } else {
        for (const d of body.matchAll(/<data\b[^>]*key="([^"]*)"[^>]*>([\s\S]*?)<\/data>/g)) {
          const k = keys[d[1]] || d[1], v = decodeXml(d[2].replace(/<[^>]+>/g, '').trim());
          if (!v) continue;
          if (/^(label|name)$/i.test(k)) n.label = v; else if (/^type$/i.test(k)) n.type = v;
          else if (k === 'x') n.x = +v; else if (k === 'y') n.y = -v;
          else n.props.push([k, v, k]);
        }
      }
      nodes.push(n);
    }
    for (const m of text.matchAll(/<edge\b([^>]*?)(?:\/>|>([\s\S]*?)<\/edge>)/g)) {
      const s = /\bsource="([^"]*)"/.exec(m[1]), t = /\btarget="([^"]*)"/.exec(m[1]);
      if (!s || !t) continue;
      const body = m[2] || '', e = { s: decodeXml(s[1]), t: decodeXml(t[1]), label: '', props: [] };
      for (const f of body.matchAll(/<mtg:Property\b([^>]*)>[\s\S]*?<mtg:Value>([\s\S]*?)<\/mtg:Value>/g)) {
        const name = /name="([^"]*)"/.exec(f[1]), dn = /displayName="([^"]*)"/.exec(f[1]);
        const v = decodeXml(f[2].replace(/^<!\[CDATA\[|\]\]>$/g, ''));
        if (/hidden="true"/.test(f[1])) continue;
        if (name && name[1] === 'maltego.link.manual.type' || (name && /label/.test(name[1]) && !e.label)) e.label = v;
        e.props.push([dn ? decodeXml(dn[1]) : name[1], v, name ? name[1] : '']);
      }
      edges.push(e);
    }
    return { nodes, edges, types, format: 'GraphML' };
  }

  function readZip(files, inflateRaw, progress) {
    const names = Object.keys(files);
    if (names.some(n => /^Graphs\/[^/]+\/StructureEntities\//.test(n))) return readMtgl(files, inflateRaw, progress);
    const gml = names.find(n => /\.graphml$/i.test(n));
    if (gml) {
      const r = readGraphml(td.decode(files[gml]));
      for (const n of names) {
        const m = /^Entities\/(.+)\.entity$/.exec(n);
        if (!m) continue;
        const dn = /displayName="([^"]*)"/.exec(td.decode(files[n]));
        r.types[m[1]] = { name: dn ? decodeXml(dn[1]) : m[1] };
      }
      r.format = 'Maltego export (.mtgx)';
      return r;
    }
    throw new Error('This archive has no Maltego graph in it.');
  }


  // ---------- CSV (crawler exports and generic edge lists) ----------
  function parseCsv(text, delim = ',') {
    const rows = []; let row = [], f = '', q = false, i = 0; const n = text.length;
    if (text.charCodeAt(0) === 0xfeff) i = 1;
    for (; i < n; i++) {
      const c = text[i];
      if (q) { if (c === '"') { if (text[i + 1] === '"') { f += '"'; i++; } else q = false; } else f += c; }
      else if (c === '"') q = true;
      else if (c === delim) { row.push(f); f = ''; }
      else if (c === '\n' || c === '\r') { if (c === '\r' && text[i + 1] === '\n') i++; row.push(f); f = ''; if (row.length > 1 || row[0] !== '') rows.push(row); row = []; }
      else f += c;
    }
    if (f !== '' || row.length) { row.push(f); rows.push(row); }
    return rows;
  }

  const lc = s => String(s || '').trim().toLowerCase();
  const pick = (H, names) => { for (const n of names) { const i = H.indexOf(n); if (i >= 0) return i; } return -1; };

  // Guess what a CSV holds and which columns matter. Returns a mapping the import dialog can edit.
  function guessMapping(header, name) {
    const H = header.map(lc);
    const from = pick(H, ['from', 'source', 'src', 'from_address', 'sender', 'input', 'origem']);
    const to = pick(H, ['to', 'target', 'dst', 'to_address', 'recipient', 'receiver', 'output', 'destino']);
    const id = pick(H, ['address', 'endereco', 'endereço', 'wallet', 'carteira', 'id', 'node', 'name', 'entity', 'value', 'tx_hash', 'hash', 'txid']);
    const label = pick(H, ['label', 'tag', 'name_tag', 'note', 'notes', 'nome', 'client', 'cliente', 'titular']);
    const m = {
      kind: 'links', from, to, id, label,
      value: pick(H, ['to_value_btc', 'value_eth', 'value_btc', 'value', 'amount', 'weight', 'valor']),
      hash: pick(H, ['tx_hash', 'hash', 'txid', 'transaction', 'tx']),
      time: pick(H, ['datetime_utc', 'date', 'datetime', 'time', 'timestamp', 'data']),
      type: pick(H, ['role', 'type', 'entity_type', 'kind']),
      cat: pick(H, ['category', 'categoria']),
      asset: pick(H, ['asset', 'token_symbol', 'currency', 'moeda']),
      fromType: 'Address', toType: 'Address', typeText: 'Address',
    };
    // Crawls that follow tokens carry the amount in its own asset's units.
    if (m.asset >= 0 && H.indexOf('amount') >= 0) m.value = H.indexOf('amount');
    if (from >= 0 && to >= 0) m.kind = 'links';
    else if (label >= 0 && H.length <= 4 && (/hash|tx/.test(H[id] || '') || /tx/i.test(name || ''))) { m.kind = 'txlabels'; m.hash = id; }
    else if (id >= 0 && label >= 0 && H.length <= 4) m.kind = 'labels';
    else if (id >= 0) m.kind = 'entities';
    else { m.from = 0; m.to = Math.min(1, H.length - 1); }
    if (m.id < 0) m.id = 0;
    return m;
  }

  // Bank records sent through SIMBA (layout MI-001): TAB-separated files,
  // dates as DDMMAAAA, amounts with two implied decimals. EXTRATO has the
  // statement lines, ORIGEM_DESTINO each line's counterparties and TITULARES
  // the account holders. Returns a links table and an entities table for
  // readCsvs, with CPF/CNPJ masked in labels and kept in full as properties.
  // Without the person type (1 = CPF, 2 = CNPJ), a 14-digit number starting with
  // 000 is a CPF padded with zeros unless its CNPJ check digits hold.
  const cnpjOk = (d) => [12, 13].every((n) => {
    const w = [6, 5, 4, 3, 2, 9, 8, 7, 6, 5, 4, 3, 2].slice(13 - n);
    const r = w.reduce((s, x, i) => s + x * +d[i], 0) % 11;
    return +d[n] === (r < 2 ? 0 : 11 - r);
  });
  const maskDoc = (doc, pessoa) => {
    const d = String(doc || '').replace(/\D/g, '');
    if (!+d) return '';
    const cpf = pessoa === '1' || pessoa === '2' ? pessoa === '1' : d.length <= 11 || (d.startsWith('000') && !cnpjOk(d.padStart(14, '0')));
    // MI-001 numbers drop leading zeros, so a CPF can be shorter than 11 digits.
    if (cpf) { const c = d.padStart(11, '0').slice(-11); return `***.${c.slice(3, 6)}.${c.slice(6, 9)}-**`; }
    const c = d.padStart(14, '0');
    return `**.${c.slice(2, 5)}.${c.slice(5, 8)}/****-**`;
  };
  function readSimba(texts) {
    const table = (t) => (t ? parseCsv(t, '\t') : []).filter((r) => r.length > 1 && /^\d/.test(r[0].trim())); // drops a header row
    const skipped = {}, skip = (why) => { skipped[why] = (skipped[why] || 0) + 1; };
    const acct = (b, a, c) => `${+b}/${+a}/${String(c).trim()}`;
    const holders = new Map();
    for (const r of table(texts.TITULARES)) {
      const k = acct(r[0], r[1], r[2]), list = holders.get(k) || [];
      list.push([r[8] || '', r[7], r[6]]); holders.set(k, list);
    }
    const people = (list) => list.map(([name, doc, p]) => `${name.trim()} (${maskDoc(doc, p) || 'sem CPF/CNPJ'})`).join('; ');
    const entities = [['value', 'label', 'Titulares (CPF/CNPJ completo)']], seen = new Map();
    const entity = (k, label, full) => {
      const hs = holders.get(k), row = seen.get(k); // an account in TITULARES is named by its holders, whichever side it shows up on
      if (!row) seen.set(k, entities[entities.push([k, hs ? people(hs) : label, hs ? hs.map(([n, d]) => `${n.trim()} ${d}`).join('; ') : full]) - 1]);
      else if (!hs && !row[1].split(' · também informado como ').includes(label)) { row[1] += ' · também informado como ' + label; row[2] += '; ' + full; }
      return k;
    };
    const lines = new Map();
    for (const r of table(texts.EXTRATO)) lines.set(r[0].trim(), r);
    const links = [['from', 'to', 'tx_hash', 'datetime_utc', 'amount', 'asset']];
    for (const o of table(texts.ORIGEM_DESTINO)) {
      const x = lines.get((o[1] || '').trim());
      if (!x) { skip('sem lançamento no EXTRATO'); continue; }
      const nat = (x[10] || '').trim().toUpperCase(), date = (x[5] || '').trim(), cents = (o[2] || '').trim();
      if (!/^[CD]$/.test(nat)) { skip('natureza não é C nem D'); continue; }
      if (!/^\d{8}$/.test(date) || !/^\d+$/.test(cents)) { skip('data ou valor inválido'); continue; }
      const own = entity(acct(x[1], x[2], x[3]), 'titular não informado', '');
      const noAcct = !/[1-8]/.test(o[6] || ''); // non-account payers: the layout fills with 9s (some banks with 0s)
      const other = { name: (o[10] || '').trim(), doc: o[9], p: (o[8] || '').trim() };
      const masked = maskDoc(other.doc, other.p);
      const label = `${other.name || 'nome não informado'} (${masked || 'sem CPF/CNPJ'})`;
      const them = entity(noAcct ? `sem conta · ${label}` : acct(o[4], o[5], o[6]), label, `${other.name} ${other.doc || ''}`.trim());
      const [from, to] = nat === 'C' ? [them, own] : [own, them];
      const day = `${date.slice(4)}-${date.slice(2, 4)}-${date.slice(0, 2)}`;
      const doc = (o[3] || '').trim(); // the bank's document number need not be unique, the OD key is
      links.push([from, to, `OD ${o[0].trim()}${doc ? ' · doc ' + doc : ''}`, day, (+cents / 100).toFixed(2), 'BRL']);
    }
    return { links, entities, skipped };
  }

  const short = s => s.length > 22 ? s.slice(0, 8) + '…' + s.slice(-6) : s;
  function fmtNum(v) {
    if (!isFinite(v)) return '';
    const a = Math.abs(v);
    if (a === 0) return '0';
    if (a >= 1000) return v.toLocaleString('en-US', { maximumFractionDigits: 0 });
    return (a >= 1 ? +v.toFixed(4) : +v.toPrecision(4)).toString();
  }

  // "1,234.5" or, with decimalComma, "1.234,56": drop the thousands separator.
  // Four significant digits, never fewer than the whole part, rounded up: for upper bounds.
  const roundUp = (x) => x.toLocaleString('en-US', { maximumSignificantDigits: Math.min(21, Math.max(4, String(Math.trunc(x)).length)), roundingMode: 'ceil' });

  function parseNumber(v, decimalComma) {
    const s = String(v ?? '').trim();
    // A comma is a decimal mark in semicolon files, and anywhere it can't be a
    // thousands separator ("0,5", "12,34"); "1,234" stays one thousand two hundred.
    const thousands = /^-?[1-9]\d{0,2}(,\d{3})+(\.\d+)?$/.test(s);
    const decimal = decimalComma ? s.includes(',') : /^-?(\d+|\d{1,3}(\.\d{3})+),\d+$/.test(s) && !thousands;
    // Two or more dots can only group thousands: "1.234.567".
    const dotGroups = /^-?\d{1,3}(\.\d{3}){2,}$/.test(s);
    const n = decimal || dotGroups ? s.replace(/\./g, '').replace(',', '.') : s.replace(/,/g, '');
    return parseFloat(n) || 0;
  }

  // The Bitcoin crawler writes a row per input and output of a transaction, each
  // with that input's and that output's whole amount. What can have gone from
  // one address to another is the smaller of all the sender put in and all the
  // recipient got. The fee on every row tells how many outputs there are, which
  // equal amounts and repeated rows alone can't. Returns [tx, from, to] joined
  // by \u0000 -> [amount, all the sender put in, all the recipient got], without
  // the transactions whose rows don't add up.
  function bitcoinAmounts(rows, H, decimalComma) {
    const [tx, from, to, input, output, fee, node] = ['tx_hash', 'from', 'to', 'from_value_btc', 'to_value_btc', 'fee_btc', 'node_address'].map((h) => H.indexOf(h));
    const amounts = new Map(), txs = new Map();
    if (Math.min(tx, from, to, input, output, fee, node) < 0) return amounts;
    const sat = (v) => Math.round(parseNumber(v, decimalComma) * 1e8);
    // Each address the crawl expanded repeats the transaction: read it once.
    rows.forEach((row, r) => {
      const t = txs.get(row[tx]) || { node: row[node], next: r, rows: [] };
      txs.set(row[tx], t);
      if (t.node === row[node] && t.next === r) { t.rows.push(row); t.next++; }
    });
    for (const [hash, t] of txs) {
      const spent = new Map(), got = new Map(), n = t.rows.length;
      let allSpent = 0, allGot = 0;
      for (const row of t.rows) {
        const a = sat(row[input]), b = sat(row[output]);
        spent.set(row[from], (spent.get(row[from]) || 0) + a); allSpent += a;
        got.set(row[to], (got.get(row[to]) || 0) + b); allGot += b;
      }
      let outputs = 1;
      while (outputs <= n && (n % outputs || Math.abs(allSpent / outputs - allGot * outputs / n - sat(t.rows[0][fee])) >= 0.5)) outputs++;
      if (outputs > n) continue;
      for (const row of t.rows) {
        const put = spent.get(row[from]) / outputs / 1e8, received = got.get(row[to]) * outputs / n / 1e8;
        amounts.set([hash, row[from], row[to]].join('\u0000'), [Math.min(put, received), put, received]);
      }
    }
    return amounts;
  }

  // Whether an EVM or Tron crawl's row is a transaction that failed and moved no
  // money. failedTx in report.go is the same rule.
  function failedTx(row, H) {
    const cell = (h) => row[H.indexOf(h)] || '';
    return cell('is_error') === '1' || (cell('transfer_type') === 'trx' && !['', 'SUCCESS'].includes(cell('status')));
  }

  // files: [{name, text, rows?, map?, decimalComma?}] -> { nodes, edges, labels:[[value,label,cat]], txLabels:[[hash,label]] }
  function readCsvs(files) {
    const nodes = new Map(), edges = new Map(), labels = [], txLabels = [], extra = [], failed = new Set(), moved = new Set();
    let btcCapped = true;
    const node = (id, type) => { let n = nodes.get(id); if (!n) { n = { id, label: id, type: type || 'Address', props: [], notes: '', bookmark: -1 }; nodes.set(id, n); } return n; };
    for (const file of files) {
      const rows = file.rows || parseCsv(file.text); if (rows.length < 1) continue;
      const header = rows[0], H = header.map(lc), m = file.map || guessMapping(header, file.name);
      if (m.kind === 'skip') continue;
      if (m.kind === 'labels') {
        for (let r = 1; r < rows.length; r++) {
          const v = (rows[r][m.id] || '').trim();
          if (v && rows[r][m.label]) labels.push([v, rows[r][m.label], m.cat >= 0 ? rows[r][m.cat] || '' : '']);
        }
        continue;
      }
      if (m.kind === 'txlabels') { for (let r = 1; r < rows.length; r++) { const v = (rows[r][m.hash] || '').trim(); if (v && rows[r][m.label]) txLabels.push([v, rows[r][m.label]]); } continue; }
      if (m.kind === 'entities') { extra.push({ rows, m, header }); continue; }
      const vcol = m.value >= 0 ? m.value : undefined, hcol = m.hash >= 0 ? m.hash : undefined, tcol = m.time >= 0 ? m.time : undefined;
      const unit = vcol === undefined ? '' : /btc/.test(H[vcol]) ? ' BTC' : /eth/.test(H[vcol]) ? ' ETH' : '';
      const fl = H.indexOf('from_label'), tl = H.indexOf('to_label'), fc = H.indexOf('from_cluster'), tc = H.indexOf('to_cluster');
      const acol = m.asset >= 0 ? m.asset : -1, idcol = H.indexOf('transfer_id'), ncol = H.indexOf('network');
      const opcol = H.indexOf('op_return'), pmcol = H.indexOf('postmix_merge'), pocol = H.indexOf('poisoning'), cjcol = H.indexOf('coinjoin'), chcol = H.indexOf('likely_change'), chwhy = H.indexOf('likely_change_reason');
      const btc = H[vcol] === 'to_value_btc' ? bitcoinAmounts(rows, H, file.decimalComma) : null;
      for (let r = 1; r < rows.length; r++) {
        const row = rows[r], s = (row[m.from] || '').trim(), t = (row[m.to] || '').trim();
        if (!s || !t) continue;
        if (failedTx(row, H)) { failed.add(row[m.hash]); continue; }
        moved.add(row[m.hash]);
        const a = node(s, m.fromType), b = node(t, m.toType);
        if (fl >= 0 && row[fl] && !a.csvLabel) a.csvLabel = row[fl];
        if (tl >= 0 && row[tl] && !b.csvLabel) b.csvLabel = row[tl];
        if (fc >= 0 && row[fc]) a.cluster = row[fc];
        if (tc >= 0 && row[tc]) b.cluster = row[tc];
        const asset = acol >= 0 ? (row[acol] || '').trim() : '';
        const network = (ncol >= 0 && row[ncol]) || file.network || '';
        const k = [s, t, asset, network].join('\u0000');
        let e = edges.get(k);
        if (!e) { e = { s, t, network, n: 0, v: 0, tx: new Map(), marks: {}, seen: new Set(), first: '', last: '' }; edges.set(k, e); }
        const uid = idcol >= 0 && row[idcol] ? row[idcol] : hcol !== undefined ? row[hcol] : '';
        if (uid) { if (e.seen.has(uid)) continue; e.seen.add(uid); }
        const capped = btc?.get([uid, s, t].join('\u0000'));
        if (btc && !capped) btcCapped = false; // the whole output, which can be more than the sender put in
        const [v, ...ends] = capped ?? [vcol !== undefined ? parseNumber(row[vcol], file.decimalComma) : 0];
        const d = tcol !== undefined ? row[tcol] || '' : '';
        const cj = cjcol >= 0 && /^true$/i.test(row[cjcol] || '') ? 1 : 0;
        const mark = {};
        if (opcol >= 0 && row[opcol]) mark.memo = row[opcol];
        if (pmcol >= 0 && /^true$/i.test(row[pmcol] || '')) mark.postmix = true;
        if (pocol >= 0 && /^true$/i.test(row[pocol] || '')) mark.poisoned = 1;
        addTx(e, hcol !== undefined ? row[hcol] : '', [1, v, d, cj, ...ends], mark);
        e.unit = asset ? ' ' + asset : unit; e.hasV = vcol !== undefined;
        if (chcol >= 0 && /^true$/i.test(row[chcol] || '')) e.change = row[chwhy] || 'yes';
      }
    }
    for (const { rows, m, header } of extra) {
      for (let r = 1; r < rows.length; r++) {
        const id = (rows[r][m.id] || '').trim(); if (!id) continue;
        const n = node(id, m.typeText);
        if (m.type >= 0 && rows[r][m.type]) n.type = rows[r][m.type];
        if (m.label >= 0 && rows[r][m.label]) n.csvLabel = rows[r][m.label];
        // --lookup-labels: show the known owner as the entity's name.
        const H = header.map(lc), en = H.indexOf('entity_name'), el = H.indexOf('entity_label'), ec = H.indexOf('entity_category');
        const owner = (en >= 0 && rows[r][en]) || (el >= 0 && rows[r][el]) || '';
        // (the entity keeps its address as its value; the owner is its label)
        const conflict = en >= 0 && el >= 0 && ownerConflict(rows[r][en] || '', ec >= 0 ? rows[r][ec] : '', rows[r][el] || '');
        if (conflict && !n.csvLabel) n.csvLabel = 'conflicting labels: ' + conflict;
        if (owner && !n.csvLabel) n.csvLabel = owner + (el >= 0 && rows[r][el] && rows[r][el] !== owner ? ' (' + rows[r][el] + ')' : '');
        // --identify-contracts: name swaps, bridges and mixers.
        const ck = H.indexOf('contract_kind'), cn = H.indexOf('contract_name');
        const kind = ck >= 0 ? rows[r][ck] : '';
        if (kind && kind !== 'CONTRACT' && kind !== 'TOKEN') n.csvLabel = (n.csvLabel ? n.csvLabel + ' · ' : '') + kind + ': ' + (rows[r][cn] || '');
        header.forEach((h, i) => { if (i !== m.id && i !== m.label && rows[r][i] !== '' && rows[r][i] !== undefined) n.props.push([h, rows[r][i], h]); });
      }
    }
    for (const n of nodes.values()) {
      if (n.csvLabel) { n.notes = n.csvLabel; }
      // --analyze: the edges name each address's common-input cluster.
      if (n.cluster && !n.props.some((p) => p[0] === 'cluster_id')) n.props.push(['cluster_id', n.cluster, 'cluster_id']);
      delete n.csvLabel; delete n.cluster;
    }
    return { nodes: [...nodes.values()], edges: [...edges.values()].map(linkOut), labels, txLabels, types: {}, format: 'CSV', btcCapped, noFailed: true, failed: [...failed].filter((h) => !moved.has(h)).length };
  }

  // Adds one transaction [count, value, date, coinjoin] to a link being built. In
  // Bitcoin, what its sender put in and its recipient got in all follow, if known.
  // A row without a hash is keyed by its date and amount (starting with \u0000),
  // so it still counts and the same row in another crawl is still recognised.
  // mark is what the crawl said of it: { memo, postmix, poisoned (how many) }.
  function addTx(e, hash, [n, v, d, cj, ...ends], mark) {
    const key = hash || '\u0000' + d + '\u0000' + v;
    const x = e.tx.get(key) || [0, 0, '', 0];
    e.tx.set(key, [x[0] + n, x[1] + v, x[2] && x[2] < d ? x[2] : d || x[2], x[3] + cj, ...ends]);
    if (Object.keys(mark).length) {
      const before = e.marks[key] || {};
      e.marks[key] = { ...before, ...mark, poisoned: (before.poisoned || 0) + (mark.poisoned || 0) };
    }
    e.n += n; e.v += v; e.coinjoin = (e.coinjoin || 0) + cj;
    if (d && (!e.first || d < e.first)) e.first = d;
    if (d && (!e.last || d > e.last)) e.last = d;
  }

  // THORChain memo kinds, by prefix: =: =<: SWAP: s: (swap), OUT:, REFUND:.
  function thorMemo(m) {
    const k = /^(=<?|swap|s|out|refund):/i.exec(m);
    return k && ({ '=': 'swap', '=<': 'swap', swap: 'swap', s: 'swap', out: 'outbound', refund: 'refund' })[k[1].toLowerCase()];
  }

  // A link as the graph stores it. tx keeps each transaction, so a later
  // crawl of the same pair can leave out the ones already in the graph.
  function linkOut(e) {
    const hashes = [...e.tx.keys()].filter((h) => h[0] !== '\u0000');
    const marks = Object.values(e.marks), poisoned = marks.reduce((sum, m) => sum + (m.poisoned || 0), 0);
    const memos = new Set(marks.map((m) => m.memo).filter(Boolean));
    const props = [['Transactions', String(e.n), 'count']];
    if (e.network) props.push(['Network', e.network, 'network']);
    if (e.hasV) props.push(['Total value', fmtNum(e.v) + e.unit, 'value']);
    if (e.first) props.push(['First seen', e.first, 'first'], ['Last seen', e.last, 'last']);
    if (e.coinjoin) props.push(['CoinJoin', `${e.coinjoin} of these look like CoinJoin mixing: the sender can't be tied to a specific output`, 'coinjoin']);
    if (marks.some((m) => m.postmix)) props.push(['Post-mix merge', 'Spends two or more CoinJoin outputs together: a lead that the mixed coins came back to one wallet, not proof', 'postmix']);
    if (poisoned) props.push(['Possible address poisoning', `${poisoned} of these are zero or dust transfers with a look-alike of another counterparty (a heuristic)`, 'poisoning']);
    if (memos.size) props.push(['OP_RETURN', [...memos].map((m) => (thorMemo(m) ? `${m} (THORChain ${thorMemo(m)} memo)` : m)).join('\n'), 'op_return']);
    if (e.change) props.push(['Likely change', `Probably change back to the sender (${String(e.change).replace(/_/g, ' ').replace('+', ' and ')})`, 'change']);
    if (hashes.length) props.push(['Transaction hashes', hashes.slice(0, 25).join('\n') + (hashes.length > 25 ? `\n… ${hashes.length - 25} more` : ''), 'hashes']);
    const lbl = e.hasV ? fmtNum(e.v) + e.unit : e.n > 1 ? e.n + ' tx' : '';
    const tx = { unit: e.unit, hasV: e.hasV, change: e.change, poison: poisoned === e.n, rows: Object.fromEntries(e.tx), marks: marks.length ? e.marks : undefined };
    return { s: e.s, t: e.t, label: (e.coinjoin ? 'CoinJoin · ' : '') + lbl, props, tx };
  }

  // The same link less some transactions: drop maps a key to how many of its
  // occurrences to remove (a hashless row can occur more than once).
  function withoutTxs(link, drop) {
    const { unit, hasV, change, rows, marks = {} } = link.tx;
    const network = ((link.props || []).find((p) => p[2] === 'network') || [])[1] || '';
    const e = { s: link.s, t: link.t, network, n: 0, v: 0, tx: new Map(), marks: {}, first: '', last: '', unit, hasV, change };
    for (const [h, [n, v, d, cj, ...ends]] of Object.entries(rows)) {
      const left = n - Math.min(n, drop.get(h) || 0);
      const mark = { ...marks[h] };
      if (mark.poisoned) mark.poisoned = Math.min(mark.poisoned, left);
      if (left) addTx(e, h, [left, (v * left) / n, d, Math.min(cj, left), ...ends], mark);
    }
    return linkOut(e);
  }

  // compact JSON written by this app's sample builder, or a plain {nodes, edges} JSON
  function readJson(obj) {
    if (obj.n && obj.e) {
      const nodes = obj.n.map((a, i) => ({ id: String(i), label: a[0], type: a[1], x: a[2] ?? undefined, y: a[3] ?? undefined, props: a[4] || [], notes: a[5] || '', bookmark: a[6] ?? -1 })).map(correctConflict);
      const edges = obj.e.map(a => ({ s: String(a[0]), t: String(a[1]), label: a[2] || '', props: a[3] || [], tx: a[4] || undefined }));
      return { nodes, edges, types: obj.types || {}, format: obj.format || 'JSON', btcCapped: obj.btcCapped, noFailed: obj.noFailed };
    }
    const nodes = (obj.nodes || []).map(n => ({
      id: String(n.id ?? n.key), label: String(n.label ?? n.id ?? n.key), type: n.type || 'node', x: n.x, y: n.y,
      props: Object.entries(n.attributes || n.props || {}).map(([k, v]) => [k, String(v), k]), notes: '', bookmark: -1,
    }));
    const edges = (obj.edges || obj.links || []).map(e => ({ s: String(e.source), t: String(e.target), label: e.label || '', props: [] }));
    return { nodes, edges, types: {}, format: 'JSON' };
  }

  // Whether a source attributes an address to an exchange: by the category it
  // gives, or by the name when it gives none. A hack, scam or phishing site is
  // often named after the exchange it hit or copied. isExchange in osint.go is
  // the same rule; testdata/exchange-names.json checks both.
  const EXCHANGE = /binance|coinbase|kraken|okx|okex|huobi|htx|bitfinex|bybit|kucoin|gate\.io|bitstamp|gemini|poloniex|bittrex|mercado bitcoin|foxbit|novadax|bitso|crypto\.com|upbit|bithumb|mexc/i;
  const ATTACK = /hack|phish|scam|fake|exploit|compromised|heist|theft|stolen/i;
  const isExchange = (category, name) => (category ? /exchange/i.test(category) : EXCHANGE.test(name) && !ATTACK.test(name));

  // CryptoLabel's answer when it calls an address both an exchange and a crime:
  // such an address is reported as neither. '' otherwise. OwnerConflict in
  // osint.go is the same rule; testdata/owner-conflicts.json checks both.
  const CRIME = /crime|blackmail|extortion|ransom|scam|fraud|phish|hack|theft|heist|stolen|exploit|darknet|launder|terror|ponzi|abuse|malware/i;
  function ownerConflict(name, category, label) {
    if (!CRIME.test(label)) return '';
    if (!isExchange(category, name) && !isExchange(category, name + ' ' + label)) return '';
    return name ? `${name} (${category || 'name only'}) / ${label}` : label;
  }
  const propValue = (props, key) => (props.find((p) => (p[2] || p[0]) === key) || [])[1] || '';
  const conflictOf = (props, of = 'owner') => ownerConflict(...['name', 'category', 'label'].map((f) => propValue(props, `${of}_${f}`)));

  // Who the sources say an entity is, from its properties: [name, exchange, source]
  // for each library tag, the CryptoLabel owner and the Etherscan tag, exchange
  // being '' when it is none. A blacklist and a source that contradicts itself
  // name nobody, and an abuse tag no exchange.
  function attributions(props) {
    const value = (key) => propValue(props, key);
    const exchange = (category, label) => (isExchange(category, label) ? label.split(/:?\s/)[0] : ''); // "Binance: Hot Wallet 14" -> "Binance"
    const [labels, categories, abuse, packs, sources] = ['tag_label', 'tag_category', 'tag_abuse', 'tag_pack', 'tag_source'].map((k) => value(k).split('\n'));
    const tags = (labels.length > categories.length ? labels : categories)
      .map((_, i) => ({ label: labels[i] || '', category: categories[i] || '', abuse: abuse[i], pack: packs[i], source: sources[i] })).filter((t) => t.category !== 'black_list');
    const owner = conflictOf(props) ? '' : value('owner_name') || value('owner_label'), page = value('etherscan_tag');
    return [
      ...tags.map((t) => [t.label || t.category, t.abuse ? '' : exchange(t.category, t.label), tagSource(t)]),
      [owner, isExchange(value('owner_category'), owner + ' ' + value('owner_label')) ? owner : '', 'CryptoLabel'],
      [page, exchange('', page), 'Etherscan'],
    ].filter(([name]) => name);
  }
  const tagSource = (t) => ['TagPack', t.pack, t.source].filter(Boolean).join(' ');
  function nameFlags(props) {
    const names = attributions(props), flags = conflictOf(props) ? ['LABEL_CONFLICT'] : [];
    if (names.length) flags.push(names.some(([, exchange]) => exchange) ? 'EXCHANGE' : 'NAMED');
    return flags;
  }
  // Whether a part of a label is a name as the app writes it: alone, or with one
  // of its details in brackets. Anything else is the examiner's own text.
  const wroteName = (s, name, details) => s === name || details.some((x) => s === `${name} (${x})`);
  const NAME_FLAGS = ['LABEL_CONFLICT', 'EXCHANGE', 'NAMED'];
  // Graphs saved by v0.53.0 and earlier may name and flag as an exchange an address
  // whose source contradicts itself: corrects both on the entity.
  function correctConflict(n) {
    for (const of of ['owner', 'entity']) {
      const conflict = conflictOf(n.props, of), name = propValue(n.props, of + '_name') || propValue(n.props, of + '_label');
      const details = [propValue(n.props, of + '_category'), propValue(n.props, of + '_label')];
      if (conflict) n.notes = n.notes.split(' · ').map((s) => (wroteName(s, name, details) ? 'conflicting labels: ' + conflict : s)).join(' · ');
    }
    const flags = n.props.find((p) => (p[2] || p[0]) === 'osint_flags');
    if (flags && conflictOf(n.props)) flags[1] = [...flags[1].split(' ').filter((f) => f && !NAME_FLAGS.includes(f)), ...nameFlags(n.props)].join(' ');
    return n;
  }

  // An entity's label after its findings change from was to now, without what an
  // earlier lookup wrote there (see Summary in osint.go) and no longer holds.
  const NOTE_FLAGS = [[/^OFAC SANCTIONED: /, 'SANCTIONED'], [/^FROZEN: /, 'FROZEN'], [/^USDT blacklist: /, 'BLACKLIST_HISTORY'],
    [/^(EIP-7702|possible sweeper): /, 'DELEGATED'], [/^\d+ scam report\(s\)$/, 'SCAM_REPORTS'], [/^mentioned: /, 'MENTIONED']];
  function currentNotes(notes, was, now) {
    const gone = (list) => { const left = list(now); return list(was).filter((x) => !left.includes(x)); };
    const flags = gone((props) => propValue(props, 'osint_flags').split(' '));
    const names = gone((props) => [...attributions(props).map(([name]) => name), 'conflicting labels: ' + conflictOf(props)]);
    const categories = [...propValue(was, 'tag_category').split('\n'), propValue(was, 'owner_category')];
    const stale = (s) => NOTE_FLAGS.some(([re, f]) => re.test(s) && flags.includes(f)) || names.some((n) => wroteName(s.replace(/ \+\d+ more$/, ''), n, categories));
    return (notes || '').split(' · ').filter((s) => !stale(s)).join(' · ');
  }

  root.MaltegoReader = { isExchange, ownerConflict, attributions, nameFlags, NAME_FLAGS, tagSource, correctConflict, currentNotes, readMtgl, readGraphml, readZip, readIndex, readCsvs, readJson, readSimba, maskDoc, parseCsv, parseNumber, roundUp, withoutTxs, guessMapping };
})(typeof self !== 'undefined' ? self : globalThis);
