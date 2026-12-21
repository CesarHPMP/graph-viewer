// Unit tests for the page's pure helpers: node --test frontend/test/
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';

createRequire(import.meta.url)('../dist/readers.js');
const R = globalThis.MaltegoReader;

test('roundUp keeps four significant digits and rounds up (an upper bound)', () => {
  assert.equal(R.roundUp(2.46502860710987), '2.466'); // was shown as 2.46502860710987
  assert.equal(R.roundUp(1234567.891), '1,234,568');
  assert.equal(R.roundUp(0.000012345), '0.00001235');
  assert.equal(R.roundUp(15), '15');
});
