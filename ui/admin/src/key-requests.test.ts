import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import test from 'node:test';
import type { AdminRequest, AdminSession } from './api';
import { canActOnKeyRequest, canOpenKeyRequests, claimKeyRequest, decideKeyRequest, readKeyRequests, submitKeyRequest } from './key-requests-api';
import type { KeyRequest } from './key-requests-api';

test('request client sends the frozen routes and keeps credential material out of request bodies', async () => {
  const fields = { name: 'Reports', workspace_ids: ['reports'], owner_actor_id: 'oidc:reporter', owning_team: 'reporting', description: 'Report summary' };
  const item: KeyRequest = { ...fields, id: 'request-sample', project_id: 'sample-project', environment: 'prod',
    expires_at: null, replaces_lineage_id: null, status: 'pending', requested_by: 'oidc:reporter',
    decided_by: null, decided_at: null, reason: null, request_expires_at: '2026-12-15T00:00:00Z', key_id: null };
  const value = randomUUID();
  const seen: [string, string | undefined, BodyInit | null | undefined][] = [];
  const request: AdminRequest = async (path, options) => {
    seen.push([path, options?.method, options?.body]);
    const result = path.endsWith('/issue') ? { key: { id: 'key-sample' }, token: value }
      : path.startsWith('/key-requests?') ? { requests: [item] } : item;
    return Response.json(result).json();
  };
  const scope = { project_id: item.project_id, workspace_id: 'reports' };
  assert.deepEqual(await readKeyRequests(request, scope, 'pending', new AbortController().signal), [item]);
  await submitKeyRequest(request, item.project_id, fields);
  await decideKeyRequest(request, item, 'approve', 'Reviewed');
  await decideKeyRequest(request, item, 'reject', 'Requires clarification');
  assert.ok((await claimKeyRequest(request, item)).token === value);
  const project = '/projects/sample-project/key-requests';
  const path = `${project}/request-sample`;
  assert.deepEqual(seen.map(([route, method, body]) => [route, method, Boolean(body)]), [
    ['/key-requests?project_id=sample-project&workspace_id=reports&status=pending', undefined, false],
    [project, 'POST', true], [`${path}/approve`, 'POST', true], [`${path}/reject`, 'POST', true], [`${path}/issue`, 'POST', false],
  ]);
  assert.ok(seen.every(([, , body]) => !String(body ?? '').includes(value)));
});

test('request controls honor the action and mapping for each Workspace', () => {
  const scope = { project_id: 'sample-project', workspace_id: 'reports' };
  const requester: AdminSession = { role: 'project_admin', grants: [{ role: 'project_admin', scope }] };
  assert.equal(canOpenKeyRequests(requester), true);
  assert.equal(canActOnKeyRequest(requester, 'key.issue', scope), true);
  assert.equal(canActOnKeyRequest(requester, 'key.approve', scope), false);
  const approver: AdminSession = { role: 'project_admin', workbench: {
    workspaces: [{ id: 'reporting', project_ids: ['reports-app'], legacy_scopes: [{ project_id: 'reports-app', legacy_scope: scope }] }],
    assignments: [{ id: 'reporting-admin', role: 'workspace admin', scope: { workspace_id: 'reporting' }, revision: 1, actions: ['key.issue', 'key.approve'] }],
  } };
  assert.equal(canActOnKeyRequest(approver, 'key.approve', scope), true);
  assert.equal(canActOnKeyRequest(approver, 'key.approve', { ...scope, workspace_id: 'private' }), false);
  assert.equal(canActOnKeyRequest(approver, 'key.approve', { ...scope, project_id: 'other-project' }), false);
  assert.equal(canOpenKeyRequests({ role: 'auditor', grants: [{ role: 'auditor', scope }] }), false);
});
