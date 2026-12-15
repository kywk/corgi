import assert from 'node:assert/strict';
import { Corgi, ManifestError } from '@whippet/corgi-sdk';
import { serialize as canonical, sha256 as sha, digest } from '../dist/esm/manifest/json.js';
import { fileURLToPath } from 'node:url';
import { readFileSync } from 'node:fs';
import test from 'node:test';

const root = new URL('../../../integration/testdata/consumer-registration/', import.meta.url);
const read = file => readFileSync(new URL(file, root), 'utf8');
const load = file => JSON.parse(read(file));
const cases = load('cases.json');
const checks = load('checks.json');
function verify(input, expected, id) {
  const actual = canonical(input);
  assert.equal(actual, expected.canonical, id);
  assert.equal(digest(input), expected.hash, id);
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
    const expected = cases.manifests[file];
    for (const input of [fileURLToPath(new URL(file, root)), load(file)]) {
      const m = Corgi.validate(input);
      assert.equal(m.canonical, expected.canonical);
      assert.equal(m.manifestHash, expected.hash);
      if (file === 'export.json')
        assert.equal(m.agents[0].requirementHash, cases.vectors.find(v => v.id === 'requirement').hash);
    }
  }
  assert.equal(Corgi.validate(fileURLToPath(new URL('first.yaml', root))).canonical,
    cases.manifests['first.json'].canonical);
  const local = { ...load('export.json'), namespace: 'erp', skills: [{name:'check',file:'skills/check.md'}] };
  assert.equal(Corgi.validate({manifest: local, resourceRoot: fileURLToPath(root)}).manifestHash,
    cases.manifests['development.json'].hash);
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
  const doc = {manifestVersion:'1.0', project:'demo', namespace:'erp'};
  const agent = {name:'demo'};
  doc.agents = [agent];
  if (field === 'revision' || field === 'version')
    agent.requiredSkills = [{name:'erp.check', [field]:value}];
  else if (field === 'number') agent.inputSchema = {default:value};
  else if (field === 'content' || field === 'file') doc.skills = [{name:'check',[field]:value}];
  else if (field !== 'contentHash') agent[field] = value;
  try {
    if (field === 'contentHash')
      Corgi.validate(load('development.json')).register([{kind:'skill',name:'erp.check',contentHash:value}]);
    else Corgi.validate({manifest:doc, resourceRoot:fileURLToPath(root)});
    return true;
  } catch (e) {
    if (e instanceof ManifestError) return false;
    throw e;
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
    const manifest = Corgi.validate({manifestVersion:'1.0', project:'demo', namespace:'erp',
      skills:[{name:'check', version:item.version, ...input}]});
    labels.get(item.version).add(manifest.resources[0].contentHash);
  }
  assert.equal(new Set([...labels.values()].flatMap(set => [...set])).size, c.uniqueRevisions);
  assert.deepEqual([...labels.keys()].filter(k => labels.get(k).size > 1).sort(), c.ambiguousVersions);
});
