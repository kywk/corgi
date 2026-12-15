import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const root = JSON.parse(readFileSync(process.argv[2], 'utf8'));
assert(Array.isArray(root.steps) && root.steps.length > 0, 'steps');
const ids = new Set();
for (const { id, op, project, expect } of root.steps) {
  for (const [key, value] of Object.entries({ id, op, project, status: expect.status })) {
    assert(typeof value === 'string' && value.trim(), key);
  }
  assert(!ids.has(id), `duplicate id ${id}`);
  ids.add(id);
  const { visible, error, counts } = expect;
  assert(Array.isArray(visible) && visible.every(item => typeof item === 'string'), `${id}.visible`);
  assert(error === null || typeof error === 'string', `${id}.error`);
  for (const key of ['handshake', 'status', 'business', 'execution', 'admin']) {
    assert(Number.isInteger(counts[key]) && counts[key] >= 0, `${id}.counts.${key}`);
  }
}
process.stdout.write(JSON.stringify(root));
