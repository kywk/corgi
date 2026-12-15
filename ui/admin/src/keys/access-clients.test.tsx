import assert from 'node:assert/strict';
import test from 'node:test';
import { renderToStaticMarkup } from 'react-dom/server';
import type { AdminRequest, Project } from '../api';
import { emptyManifest, purposes, readClients, saveClient, validGrant, validNamespace, withinCeiling } from './access-clients';
import { KeyForm } from './grants';

const project = { id: 'prj_019b4a2e-7c12-7000-8000-123456789abc', slug: 'sample', status: 'active' } as Project;
const grant = { projectId: project.id, actions: purposes.註冊, targets: [], enabled: true, createSubproject: false };
const other = { ...grant, projectId: 'another', targets: ['reader'], actions: ['invoke'] };
const identity = { accessClient: 'ac_sample', name: 'Sample', enabled: true, grants: [other, grant] };

test('CR50 replaces only this Project and submits the Workspace revision', async () => {
  const signal = new AbortController().signal;
  const edited = { ...grant, actions: ['registerSkill'] };
  const request: AdminRequest = async (path, init) => {
    if (init?.method === 'PUT') {
      assert.equal(path, '/workspaces/demo/access-clients/ac_sample');
      assert.deepEqual(JSON.parse(String(init.body)), { name: 'Sample', enabled: true, grants: [other, edited], revision: 3 });
      return Response.json({ ...identity, grants: [other, edited], revision: 4 }).json();
    }
    assert.equal(path, '/workspaces/demo/access-clients');
    assert.equal(init?.signal, signal);
    return Response.json({ items: [identity], revision: 3 }).json();
  };
  const { items, revision } = await readClients(request, 'demo', signal);
  assert.equal((await saveClient(request, 'demo', revision, items[0], edited)).revision, 4);
});

test('CR50 registration alone needs no target, bound Key cannot switch projects or widen rights', () => {
  assert.ok(validGrant(grant));
  assert.ok(!validGrant({ ...grant, actions: ['discover'] }));
  assert.ok(withinCeiling({ ...grant, actions: ['requestAgent'] }, grant));
  assert.ok(!withinCeiling({ ...other, targets: ['*'] }, other));
  assert.ok(!withinCeiling({ ...other, actions: ['read'] }, other));
  assert.ok(!withinCeiling({ ...grant, projectId: 'another' }, grant));
  const html = renderToStaticMarkup(<KeyForm bound={{ accessClient: identity.accessClient, grant }}
    projects={[project]} revision={2} onCancel={() => {}} onSave={async () => {}} />);
  assert.match(html, /ac_sample/);
  assert.match(html, /requestAgent、registerSkill、registerHarness/);
  assert.doesNotMatch(html, /搜尋專案|進階授權/);
});

test('CR50 blank template includes only explicit Manifest fields and a valid Namespace', () => {
  for (const ns of ['platform', 'system.demo', 'corgi', 'x..y', 'A', 'x--y']) assert.ok(!validNamespace(ns));
  const source = { ...project, token: 'excluded', background: 'excluded' };
  assert.deepEqual(JSON.parse(emptyManifest(source, 'ac_sample', 'sample.team-1')), {
    manifestVersion: '1.0', project: { id: project.id, slug: project.slug }, accessClient: 'ac_sample',
    namespace: 'sample.team-1', agents: [], skills: [], harnesses: [],
  });
});
