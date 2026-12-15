import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { readFileSync } from 'node:fs';
import test from 'node:test';

const root = new URL('../../../integration/testdata/consumer-registration/', import.meta.url);
const read = file => readFileSync(new URL(file, root), 'utf8');
const load = file => JSON.parse(read(file));
const cases = load('cases.json');
const checks = load('checks.json');
const sha = text => createHash('sha256').update(text).digest('hex');
const utf8 = (a, b) => Buffer.compare(Buffer.from(a), Buffer.from(b));
const sets = new Set(['agents', 'resources', 'requiredSkills', 'optionalSkills', 'requiredTools', 'requiredCapabilities', 'skills', 'members']);

function canonical(value, key = '', schema = false) {
  schema ||= key === 'inputSchema' || key === 'outputSchema' || key === 'parameters';
  if (value === null && !schema) throw new RangeError('null');
  if (typeof value === 'number' &&
      (Math.abs(value) > Number.MAX_SAFE_INTEGER || Number(value.toFixed(6)) !== value)) {
    throw new RangeError('number');
  }
  if (Array.isArray(value)) {
    const items = value.map(v => canonical(v, '', schema));
    if (!schema && sets.has(key)) items.sort(utf8);
    return '[' + items.join(',') + ']';
  }
  if (value && typeof value === 'object') {
    return '{' + Object.keys(value).sort(utf8).map(k =>
      JSON.stringify(k) + ':' + canonical(value[k], k, schema)).join(',') + '}';
  }
  return JSON.stringify(value);
}

function verify(input, expected, id) {
  const actual = canonical(input);
  assert.equal(actual, expected.canonical, id);
  assert.equal('sha256:' + sha(actual), expected.hash, id);
}

test('CR01 text, resource and binding', () => {
  assert.equal(cases.normalization, 'cr-json-1');
  const texts = load('hash.json');
  assert.equal(texts.length, 5);
  for (const row of texts) {
    assert.equal(Buffer.byteLength(row.text), row.utf8Bytes);
    assert.equal(sha(row.text), row.sha256);
  }
  assert.equal(cases.vectors.length, 14);
  for (const row of cases.vectors) verify(row.input, row, row.id);
});

test('CR01 manifest projection and local content', () => {
  for (const file of ['first.json', 'export.json', 'development.json']) {
    const m = load(file);
    const agents = m.agents.map(a => ({required: true, ...a}));
    const resources = (m.skills ?? []).map(({name, content}) => ({
      name: m.namespace + '.' + name, kind: 'skill', contentHash: 'sha256:' + sha(canonical({content}))
    }));
    if (file === 'export.json') assert.equal(resources.length, 0);
    verify({manifestVersion: m.manifestVersion, project: m.project, agents, resources}, cases.manifests[file], file);
  }
  assert.deepEqual(load('development.json'), {...load('export.json'), namespace: 'erp',
    skills: [{name: 'check', content: read('skills/check.md')}]});
});

test('CR01 source selection and export scope', () => {
  assert.equal(checks.sources.length, 6);
  assert.equal(checks.scope.length, 4);
  assert.equal(checks.fields.length, 22);
  for (const c of checks.sources) {
    const result = c.source === 'manifest' ? {} : {...c.visible};
    let error;
    if (c.source !== 'manifest' && !c.allowDiscover) error = 'forbidden';
    else if (c.source !== 'discover') {
      for (const [name, revision] of Object.entries(c.declared)) {
        if (name in result && result[name] !== revision) error = 'conflict';
        result[name] = revision;
      }
    }
    assert.deepEqual(error ?? result, c.expect);
  }
  const m = load('development.json');
  for (const c of checks.scope) {
    const allowed = c.project === m.project.slug && m.skills.every(s => c.exportable.includes(s.name));
    assert.equal(c.client !== m.accessClient ? 'access_client_mismatch' : allowed ? 'ok' : 'forbidden', c.expect);
  }
});

function valid(field, value) {
  switch (field) {
    case 'version': return /^\^?(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)$/.test(value);
    case 'revision': return Number.isSafeInteger(value) && value > 0;
    case 'contentHash': return /^sha256:[a-f0-9]{64}$/.test(value);
    case 'file': return /^skills\/[a-z-]+\.md$/.test(value);
    case 'content': case 'number': case 'outputSchema':
      try { canonical({[field]: value}); return true; }
      catch (e) { if (e instanceof RangeError) return false; throw e; }
    default: return false;
  }
}

test('CR01 field constraints and inclusive limits', () => {
  for (const c of checks.fields) assert.equal(valid(c.field, c.value), c.valid, c.field);
  const limits = {agents: 100, skills: 200, harnesses: 50, contentBytes: 32*1024,
    manifestBytes: 2*1024*1024, pendingRevisions: 5, pendingItems: 500};
  for (const [key, max] of Object.entries(limits)) assert.deepEqual(checks.limits[key], [max, max+1]);
});

test('CR01 competing labels use behavior hashes', () => {
  const c = load('competition.json');
  const labels = new Map();
  for (const item of c.submissions) {
    const input = cases.vectors.find(v => v.id === item.vector).input;
    if (!labels.has(item.version)) labels.set(item.version, new Set());
    labels.get(item.version).add(sha(canonical(input)));
  }
  assert.equal(new Set([...labels.values()].flatMap(set => [...set])).size, c.uniqueRevisions);
  assert.deepEqual([...labels.keys()].filter(k => labels.get(k).size > 1).sort(), c.ambiguousVersions);
});
