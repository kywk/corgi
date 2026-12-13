import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import test from 'node:test';
import type { AdminRequest, AdminSession } from '../api';
import { canActOnKeyRequest, canOpenKeyRequests, claimKeyRequest, decideKeyRequest, readKeyRequests, submitKeyRequest } from './key-requests-api';
import type { KeyRequest } from './key-requests-api';

test('request client sends the frozen routes and keeps credential material out of request bodies', async () => {
  const fields = { name: 'Reports', owner_actor_id: 'actor-ldap-reporter', owning_team: 'reporting', description: 'Report summary' };
  const item: KeyRequest = { ...fields, id: 'request-sample', workspace_id: 'ws-notes', project_id: 'pr-notes', environment: 'prod',
    expires_at: null, replaces_lineage_id: null, status: 'pending', requested_by: 'actor-ldap-reporter',
    decided_by: null, decided_at: null, reason: null, request_expires_at: '2026-12-15T00:00:00Z', key_id: null };
  const value = randomUUID();
  const seen: [string, string | undefined, BodyInit | null | undefined][] = [];
  const request: AdminRequest = async (path, options) => {
    seen.push([path, options?.method, options?.body]);
    const result = path.endsWith('/issue') ? { key: { id: 'key-sample' }, token: value }
      : path.startsWith('/key-requests?') ? { requests: [item] } : item;
    return Response.json(result).json();
  };
  const scope = { workspace_id: item.workspace_id, project_id: item.project_id };
  assert.deepEqual(await readKeyRequests(request, scope, 'pending', new AbortController().signal), [item]);
  await submitKeyRequest(request, scope, fields);
  await decideKeyRequest(request, item, 'approve', 'Reviewed');
  await decideKeyRequest(request, item, 'reject', 'Requires clarification');
  assert.ok((await claimKeyRequest(request, item)).token === value);
  const project = '/workspaces/ws-notes/projects/pr-notes/key-requests';
  const path = `${project}/request-sample`;
  assert.deepEqual(seen.map(([route, method, body]) => [route, method, Boolean(body)]), [
    ['/key-requests?workspace_id=ws-notes&project_id=pr-notes&status=pending', undefined, false],
    [project, 'POST', true], [`${path}/approve`, 'POST', true], [`${path}/reject`, 'POST', true], [`${path}/issue`, 'POST', false],
  ]);
  assert.ok(seen.every(([, , body]) => !String(body ?? '').includes(value)));
});

test('request controls honor the action and scope for each Workspace', () => {
  const scope = { workspace_id: 'ws-notes', project_id: 'pr-notes' };
  const requester: AdminSession = {
    actor: { kind: 'human', id: 'pw01-manager', role: 'workspace manager' },
    workspaces: [{ id: 'ws-notes', project_ids: ['pr-notes'] }],
    assignments: [{ id: 'notes-issuer', role: 'workspace manager', scope: { workspace_id: 'ws-notes' }, revision: 1, actions: ['key.issue'] }],
  };
  assert.equal(canOpenKeyRequests(requester), true);
  assert.equal(canActOnKeyRequest(requester, 'key.issue', scope), true);
  assert.equal(canActOnKeyRequest(requester, 'key.approve', scope), false);
  const approver: AdminSession = {
    actor: { kind: 'human', id: 'pw01-admin', role: 'workspace admin' },
    workspaces: [{ id: 'ws-notes', project_ids: ['pr-notes'] }],
    assignments: [{ id: 'notes-admin', role: 'workspace admin', scope: { workspace_id: 'ws-notes' }, revision: 1, actions: ['key.issue', 'key.approve'] }],
  };
  assert.equal(canActOnKeyRequest(approver, 'key.approve', scope), true);
  assert.equal(canActOnKeyRequest(approver, 'key.approve', { ...scope, workspace_id: 'ws-records' }), false);
  assert.equal(canOpenKeyRequests({
    actor: { kind: 'human', id: 'pw01-audit', role: 'audit' },
    workspaces: [{ id: 'ws-notes', project_ids: ['pr-notes'] }],
    assignments: [{ id: 'audit-notes', role: 'audit', scope: { workspace_id: 'ws-notes' }, revision: 1, actions: ['audit.read'] }],
  }), false);
});
