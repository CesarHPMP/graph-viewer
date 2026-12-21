// The crawl panel's command line, built by app.js's crawlArgs, run here
// against stand-in form fields.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const src = readFileSync(new URL('../dist/app.js', import.meta.url), 'utf8');
const code = src.slice(src.indexOf('// Optimism and Celo can also'), src.indexOf('\nconst shq'));
const panel = (fields) => {
  const $ = (id) => ({ value: '', checked: false, ...fields[id] });
  return new Function('$', 'lastRun', `${code}; return { crawlArgs, crawlKey, blockscoutOn };`)($, null);
};

test('Blockscout on Optimism: --source blockscout, and the Etherscan key is not needed or sent', () => {
  const p = panel({ cChain: { value: 'eth' }, cNet: { value: 'optimism' }, cEvmSrc: { value: 'blockscout' }, cKey: { value: 'etherscan-key' }, cSeed: { value: '0x1' }, cDir: { value: 'forward' } });
  const args = p.crawlArgs(null);
  assert.deepEqual(args.slice(args.indexOf('--network'), args.indexOf('--network') + 4), ['--network', 'optimism', '--source', 'blockscout']);
  assert.ok(!args.includes('--api-key') && p.crawlKey() === '' && p.blockscoutOn());
});

test('Blockscout with a free key sends that key, not the Etherscan one', () => {
  const p = panel({ cChain: { value: 'eth' }, cNet: { value: 'celo' }, cEvmSrc: { value: 'blockscout' }, cKey: { value: 'etherscan-key' }, cBsKey: { value: 'proapi_x' }, cDir: { value: 'forward' } });
  assert.ok(p.crawlArgs(null).includes('--api-key'));
  assert.equal(p.crawlKey(), 'proapi_x');
});

test('Blockscout chosen but a network it does not serve: Etherscan, with its key', () => {
  const p = panel({ cChain: { value: 'eth' }, cNet: { value: 'polygon' }, cEvmSrc: { value: 'blockscout' }, cKey: { value: 'etherscan-key' }, cDir: { value: 'forward' } });
  const args = p.crawlArgs(null);
  assert.ok(!args.includes('--source') && args.includes('--api-key'));
  assert.equal(p.crawlKey(), 'etherscan-key');
});

test('btc with remembered Etherscan key sends no --api-key', () => {
  const p = panel({ cChain: { value: 'btc' }, cKey: { value: 'etherscan-key' }, cSrc: { value: 'blockstream' }, cDir: { value: 'forward' } });
  assert.ok(!p.crawlArgs(null).includes('--api-key'));
  assert.equal(p.crawlKey(), '');
});
