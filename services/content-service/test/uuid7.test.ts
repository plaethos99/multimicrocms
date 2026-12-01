import assert from 'node:assert/strict';
import { test } from 'node:test';
import { uuidv7 } from '../src/platform/uuid7';

test('uuidv7 has version 7 and RFC variant', () => {
  const id = uuidv7();
  assert.match(id, /^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);
});

test('uuidv7 sorts by creation time', () => {
  const a = uuidv7(1_700_000_000_000);
  const b = uuidv7(1_700_000_000_001);
  assert.ok(a < b);
});

test('uuidv7 encodes the timestamp in the first 48 bits', () => {
  const ms = 1_732_924_800_000;
  const hex = uuidv7(ms).replace(/-/g, '').slice(0, 12);
  assert.equal(parseInt(hex, 16), ms);
});
