// Unit tests for the page's pure helpers: node --test frontend/test/
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { readFileSync } from 'node:fs';

createRequire(import.meta.url)('../dist/readers.js');
const R = globalThis.MaltegoReader;

test('roundUp keeps four significant digits and rounds up (an upper bound)', () => {
  assert.equal(R.roundUp(2.46502860710987), '2.466'); // was shown as 2.46502860710987
  assert.equal(R.roundUp(1234567.891), '1,234,568');
  assert.equal(R.roundUp(0.000012345), '0.00001235');
  assert.equal(R.roundUp(15), '15');
});

test('a link\'s total value is rounded like its label', () => {
  const rows = R.parseCsv('from,to,value_eth\n0x' + '1'.repeat(40) + ',0x' + '2'.repeat(40) + ',2.46502860710987\n');
  const [e] = R.readCsvs([{ name: 'a.csv', rows, map: R.guessMapping(rows[0], 'a.csv') }]).edges;
  assert.equal(e.props.find((p) => p[0] === 'Total value')[1], e.label); // was 2.46502860710987 ETH
});

// A Bitcoin crawl's rows for one transaction: one per input and output, each
// with their whole amounts, repeated for every address expanded.
const btcRows = (tx, inputs, outputs, expanded = ['n1']) => {
  const total = (ps) => ps.reduce((sum, p) => sum + p[1], 0);
  const fee = +(total(inputs) - total(outputs)).toFixed(8);
  return expanded.flatMap((node) => inputs.flatMap(([from, a]) => outputs.map(([to, b]) => [tx, from, to, a, b, fee, node].join())));
};
const btcAmount = (rows, from, to) => {
  const table = R.parseCsv('tx_hash,from,to,from_value_btc,to_value_btc,fee_btc,node_address\n' + rows.join('\n'));
  return +R.readCsvs([{ name: 'btc.csv', rows: table }]).edges.find((e) => e.s === from && e.t === to).label.replace(' BTC', '');
};

test('a Bitcoin link carries at most what its sender put in, all inputs added up', () => {
  const rows = btcRows('t1', [['A', 0.01], ['A', 0.02], ['B', 17]], [['X', 17.02]], ['A', 'X']);
  assert.equal(btcAmount(rows, 'A', 'X'), 0.03); // was 17.02; the first input alone is 0.01
  assert.equal(btcAmount(rows, 'B', 'X'), 17);
});

test('a Bitcoin link adds up every output to its recipient', () => {
  const rows = btcRows('t1', [['A', 5]], [['X', 1], ['X', 2], ['A', 1.9]]);
  assert.equal(btcAmount(rows, 'A', 'X'), 3); // was 1
});

test('equal inputs and equal outputs are told apart by the fee', () => {
  assert.equal(btcAmount(btcRows('t1', [['A', 0.5], ['A', 0.5]], [['X', 0.1], ['A', 0.89]]), 'A', 'X'), 0.1);
  assert.equal(btcAmount(btcRows('t1', [['A', 1]], [['X', 0.4], ['X', 0.4]]), 'A', 'X'), 0.8); // was 0.4
  assert.equal(btcAmount(btcRows('t1', [['A', 0.3], ['A', 0.3], ['B', 1]], [['X', 1.5]]), 'A', 'X'), 0.6); // was 1.5
});

test('Bitcoin rows that do not add up keep the amount of the output', () => {
  const whole = btcRows('t1', [['A', 1], ['B', 1]], [['X', 1.9]]);
  assert.equal(btcAmount(whole.slice(1), 'B', 'X'), 1.9);
  // That can be more than the sender put in, so the graph is not marked as capped.
  const capped = (rows) => R.readCsvs([{ name: 'btc.csv', rows: R.parseCsv('tx_hash,from,to,from_value_btc,to_value_btc,fee_btc,node_address\n' + rows.join('\n')) }]).btcCapped;
  assert.deepEqual([capped(whole), capped(whole.slice(1))], [true, false]);
});

// The same cases as TestIsExchange in internal/osint.
test('an exchange is told by the category, or by a name that is not of an attack', () => {
  for (const [category, name, want] of JSON.parse(readFileSync(new URL('../../testdata/exchange-names.json', import.meta.url)))) {
    assert.equal(R.isExchange(category, name), want, `${category} / ${name}`);
  }
});

test('attributions: every source, without blacklists, and no exchange from an abuse tag', () => {
  const props = [['tag_label', 'binance hack\nUSDT_blacklisted as of 2023-02-22\nkraken wallet 2'], ['tag_category', '\nblack_list\nexchange'], ['tag_abuse', 'service_hack\n\n'], ['tag_pack', '\n\nP'], ['tag_source', '\n\nhttps://t'],
    ['owner_name', 'Mercado Bitcoin'], ['owner_category', 'Exchange'], ['etherscan_tag', 'Binance: Hot Wallet 14']];
  assert.deepEqual(R.attributions(props), [['binance hack', '', 'TagPack'], ['kraken wallet 2', 'kraken', 'TagPack P https://t'], ['Mercado Bitcoin', 'Mercado Bitcoin', 'CryptoLabel'], ['Binance: Hot Wallet 14', 'Binance', 'Etherscan']]);
  assert.deepEqual(R.attributions([['tag_category', 'black_list']]), []);
});

// The same cases as TestOwnerConflict in internal/osint.
test('an owner labelled both an exchange and a crime is a conflict', () => {
  for (const [name, category, label, want] of JSON.parse(readFileSync(new URL('../../testdata/owner-conflicts.json', import.meta.url)))) {
    assert.equal(!!R.ownerConflict(name, category, label), want, `${name} / ${category} / ${label}`);
  }
});

const owner = (label) => [['owner_name', 'Binance', 'owner_name'], ['owner_category', 'Exchange', 'owner_category'], ['owner_label', label, 'owner_label']];

test('a source that contradicts itself names no exchange; another source still can', () => {
  assert.deepEqual(R.attributions(owner('Blackmail')), []);
  assert.deepEqual(R.nameFlags(owner('Blackmail')), ['LABEL_CONFLICT']);
  assert.deepEqual(R.nameFlags([...owner('Blackmail'), ['etherscan_tag', 'Binance 14']]), ['LABEL_CONFLICT', 'EXCHANGE']);
  assert.deepEqual(R.nameFlags(owner('Exchange Cold Wallet')), ['EXCHANGE']);
});

test('a graph saved with the exchange name and flag opens with the conflict', () => {
  const open = (label, notes) => R.readJson({ n: [['bc1a', 'Address', 0, 0, [...owner(label), ['osint_flags', 'EXCHANGE MENTIONED', 'osint_flags']], notes]], e: [] }).nodes[0];
  const flags = (n) => n.props.find((p) => p[0] === 'osint_flags')[1];
  const bad = open('Blackmail', 'Binance · mentioned: bitcointalk 3');
  assert.equal(flags(bad), 'MENTIONED LABEL_CONFLICT');
  assert.equal(bad.notes, 'conflicting labels: Binance (Exchange) / Blackmail · mentioned: bitcointalk 3');
  assert.equal(open('Blackmail', 'my own label').notes, 'my own label');
  const both = 'Binance Hot Wallet (Centralized Exchange), Blackmail (Crime)';
  const nameless = R.readJson({ n: [['bc1a', 'Address', 0, 0, [['owner_label', both], ['osint_flags', 'EXCHANGE']], both]], e: [] }).nodes[0];
  assert.deepEqual([flags(nameless), nameless.notes], ['LABEL_CONFLICT', 'conflicting labels: ' + both]);
  const good = open('Exchange Cold Wallet', 'Binance');
  assert.deepEqual([flags(good), good.notes], ['EXCHANGE MENTIONED', 'Binance']);
});

test('a label the examiner added to stays when the source behind the name changes', () => {
  const typed = 'Binance (confirmado pelo ofício 12/2026)', was = [...owner('Exchange Cold Wallet'), ['tag_label', 'kraken 2'], ['tag_category', 'exchange']];
  for (const [notes, want] of [[typed, typed], ['Binance · my note', 'my note'], ['kraken 2 (exchange) +1 more', ''], ['kraken 2 (exchange) da vítima', 'kraken 2 (exchange) da vítima']]) {
    assert.equal(R.currentNotes(notes, was, []), want);
  }
  const saved = (notes) => R.readJson({ n: [['bc1a', 'Address', 0, 0, owner('Blackmail'), notes]], e: [] }).nodes[0].notes;
  assert.deepEqual([saved(typed), saved('Binance (Blackmail)')], [typed, 'conflicting labels: Binance (Exchange) / Blackmail']);
});

test('a crawl CSV names the conflict, not the exchange', () => {
  const rows = R.parseCsv('address,role,entity_name,entity_category,entity_label\nbc1a,PATH,Binance,Exchange,Blackmail\nbc1b,PATH,Kraken,Exchange,Exchange Cold Wallet\n');
  const { nodes } = R.readCsvs([{ name: 'n.csv', rows, map: R.guessMapping(rows[0], 'n.csv') }]);
  assert.deepEqual(nodes.map((n) => n.notes), ['conflicting labels: Binance (Exchange) / Blackmail', 'Kraken (Exchange Cold Wallet)']);
});

test('failed transactions are left out of links, amounts and counts', () => {
  const read = (text) => R.readCsvs([{ name: 'crawl.csv', text }]);
  const eth = read('tx_hash,datetime_utc,from,to,value_eth,is_error\n0x1,2026-01-01,A,B,5,1\n0x2,2026-01-02,A,B,1,0\n0x3,2026-01-03,A,C,7,1\n0x3,2026-01-03,A,C,7,1\n');
  assert.deepEqual(eth.edges.map((e) => [e.t, e.label, e.props.find((p) => p[2] === 'first')[1]]), [['B', '1 ETH', '2026-01-02']]); // was 6 ETH since 2026-01-01, and 7 ETH to C
  assert.equal(eth.failed, 2);
  const tron = read('tx_hash,from,to,transfer_type,asset,amount,status\nt1,A,B,trx,TRX,5,OUT_OF_ENERGY\nt2,A,B,trx,TRX,1,SUCCESS\nt3,A,B,token,USDT,2,Transfer\n');
  assert.deepEqual(tron.edges.map((e) => e.label), ['1 TRX', '2 USDT']); // was 6 TRX
  assert.equal(tron.failed, 1);
  // An inner call that failed, in a transaction whose token transfer went through.
  const inner = read('tx_hash,from,to,transfer_type,asset,amount,is_error\n0x1,A,B,internal,ETH,5,1\n0x1,A,B,token,USDT,2,\n');
  assert.deepEqual([inner.edges.map((e) => e.label), inner.failed], [['2 USDT'], 0]);
});

test('identical transfers of one transaction count each, once per transfer', () => {
  const head = 'tx_hash,from,to,transfer_type,asset,amount,transfer_id\n', row = (id) => `t1,A,B,token,USDT,100,${id}\n`;
  const { edges } = R.readCsvs([{ name: 'crawl.csv', text: head + row('x') + row('x#2') + row('x') + row('x#2') }]); // read from A and from B
  assert.deepEqual([edges[0].label, edges[0].tx.rows.t1[0]], ['200 USDT', 2]);
});

test('a link less some transactions keeps what the crawl said of the others, and only that', () => {
  const props = (e) => Object.fromEntries(e.props.map((p) => [p[2], p[1]]));
  const btc = R.readCsvs([{ name: 'crawl.csv', text: 'tx_hash,from,to,value_btc,op_return,postmix_merge\nt1,A,B,1,hello,False\nt2,A,B,1,=:ETH.ETH:0x1,True\nt3,A,B,1,,False\n' }]).edges[0];
  const later = props(R.withoutTxs(btc, new Map([['t1', Infinity]])));
  assert.match(later.op_return, /^=:ETH.ETH:0x1 \(THORChain swap memo\)$/);
  assert.ok(later.postmix);
  const limit = R.readCsvs([{ name: 'crawl.csv', text: 'tx_hash,from,to,value_btc,op_return\nt1,A,B,1,=<:b:bc1x:9\n' }]).edges[0];
  assert.match(props(limit).op_return, /THORChain swap memo/); // Follow bridge looks for these words
  const plain = props(R.withoutTxs(btc, new Map([['t1', Infinity], ['t2', Infinity]])));
  assert.ok(!plain.op_return && !plain.postmix);
  const row = (id) => `${id.slice(0, 2)},A,B,token,USDT,0,${id},True\n`;
  const fake = R.readCsvs([{ name: 'crawl.csv', text: 'tx_hash,from,to,transfer_type,asset,amount,transfer_id,poisoning\n' + row('h1') + row('h2') + row('h2#2') }]).edges[0];
  assert.ok(fake.tx.poison && /^3 of these/.test(props(fake).poisoning));
  const saved = JSON.parse(JSON.stringify(fake)); // as an open graph is saved and added to another
  const rest = R.withoutTxs(saved, new Map([['h1', Infinity]]));
  assert.ok(rest.tx.poison && /^2 of these/.test(props(rest).poisoning));
});
