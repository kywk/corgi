import test from 'node:test';
import assert from 'node:assert/strict';
import { ApiError, message, type Client } from './api';
import { formatMicros, formatRelative, term, toneOf } from './format';
import { createResources } from './resources';
import { formatRoute, pageLink, parseRoute } from './router';

const problem = (status: number) => new ApiError({ title: '', status, type: 'about:blank' } as never);
const clientOf = (execute: (...args: unknown[]) => Promise<unknown>) => ({ execute }) as unknown as Client;

test('routes round-trip scope, search and the open item', () => {
  const route = { page: 'keys', workspaceId: 'ws 1', projectId: 'all', query: '測試 & 值', filter: 'status=offline&role=worker', item: 'k/1' };
  assert.deepEqual(parseRoute(formatRoute(route)), route);
  assert.equal(pageLink('agents', route), '#agents?ws=ws+1&project=all');
  assert.equal(parseRoute('').page, '');
});

test('concurrent readers share one request and keep data when a refresh fails', async () => {
  let calls = 0;
  let fail = false;
  const resources = createResources(
    clientOf(async () => {
      calls++;
      if (fail) throw Error('network');
      return { calls };
    }),
  );
  const entry = resources.entry('listWorkspaces', {});
  await Promise.all([entry.reload(), entry.reload()]);
  assert.equal(calls, 1);
  assert.equal(resources.entry('listWorkspaces', {}), entry);
  fail = true;
  await entry.reload();
  assert.deepEqual(entry.snapshot.data, { calls: 1 });
  assert.match(String(entry.snapshot.error), /network/);
});

test('losing access drops cached data', async () => {
  let status = 0;
  const resources = createResources(
    clientOf(async () => {
      if (status) throw problem(status);
      return ['secret'];
    }),
  );
  const entry = resources.entry('listWorkspaces', {});
  await entry.reload();
  status = 403;
  await entry.reload();
  assert.equal(entry.snapshot.data, undefined);
});

test('a write replaces reads that started before it, and sign-out ignores late responses', async () => {
  const pending: ((value: unknown) => void)[] = [];
  const resources = createResources(clientOf(() => new Promise((done) => pending.push(done))));
  const entry = resources.entry('listWorkspaces', {});
  entry.subscribe(() => {});
  const before = entry.reload();
  resources.invalidate();
  const after = entry.reload();
  pending[1]('new');
  await after;
  pending[0]('old');
  await before;
  assert.equal(entry.snapshot.data, 'new');

  const late = entry.reload();
  resources.clear();
  pending[2]('previous user');
  await late;
  assert.equal(entry.snapshot.data, 'new');
  assert.notEqual(resources.entry('listWorkspaces', {}), entry);
});

test('values are shown in plain words', () => {
  assert.equal(term('outbound'), '外連');
  assert.equal(toneOf('online'), 'good');
  assert.equal(term('not-a-known-value'), 'not-a-known-value');
  assert.match(formatMicros(1_500_000, 'TWD'), /1\.5/);
  assert.match(formatRelative(new Date(Date.now() - 3_600_000 * 2).toISOString()), /2 小時前/);
  assert.doesNotMatch(message(problem(503)), /503$/);
});
