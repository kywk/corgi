import assert from 'node:assert/strict';
import test from 'node:test';
import type { AdminRequest, AdminSession } from '../api';
import { rudyChatAPI } from './rudy-chat-api';
import { rudyDiagnosisAction, rudyDialogAllowed, rudyScopeAllowed } from './rudy-context';
import { rudyHistoryAPI } from './rudy-history-api';
import { rudySandboxAPI, sandboxModelValue } from './rudy-sandbox-api';
import type { WorkbenchAssignment } from '../workbench/workbench-auth';

const project = { workspace_id: 'notes', project_id: 'shared' };
const otherProject = { workspace_id: 'records', project_id: 'shared' };

test('Rudy 關閉失去作用範圍或頁面授權的對話框', () => {
  const assignment = (id: string): WorkbenchAssignment => ({
    id, role: 'business manager', scope: { workspace_id: id }, revision: 1, actions: [rudyDiagnosisAction],
  });
  const session: AdminSession = {
    actor: { kind: 'human', id: 'reader', role: 'business manager' },
    assignments: [assignment(project.workspace_id), assignment(otherProject.workspace_id)],
    workspaces: [project, otherProject].map(scope => ({ id: scope.workspace_id, project_ids: [scope.project_id] })),
  };
  const canDiagnose = (scope: Parameters<typeof rudyScopeAllowed>[1]) => rudyScopeAllowed(session, scope);

  assert.equal(rudyDialogAllowed(true, project, canDiagnose), true);
  assert.equal(rudyDialogAllowed(false, project, canDiagnose), false);

  session.workspaces[0].project_ids = [];
  assert.equal(rudyDialogAllowed(true, project, canDiagnose), false);
  assert.equal(rudyDialogAllowed(true, { workspace_id: project.workspace_id }, canDiagnose), true);
  assert.equal(rudyDialogAllowed(true, otherProject, canDiagnose), true);

  session.assignments = session.assignments.slice(1);
  assert.equal(rudyDialogAllowed(true, { workspace_id: project.workspace_id }, canDiagnose), false);
  assert.equal(rudyDialogAllowed(true, otherProject, canDiagnose), true);

  const globalGrant = { ...assignment('platform'), scope: {} };
  session.assignments.push(globalGrant);
  assert.equal(rudyDialogAllowed(true, {}, canDiagnose), true);
  session.assignments.pop();
  assert.equal(rudyDialogAllowed(true, {}, canDiagnose), false);
  assert.equal(rudyDialogAllowed(true, undefined, canDiagnose), true);
});

function recordRequests() {
  const calls: { path: string; method?: string; body?: unknown }[] = [];
  const request: AdminRequest = async <T>(path: string, options?: RequestInit) => {
    calls.push({ path, method: options?.method, body: options?.body ? JSON.parse(String(options.body)) : undefined });
    return {} as T;
  };
  return { calls, request };
}

test('Project 私人對話與交接請求沿用完整範圍', async () => {
  const { calls, request } = recordRequests();
  const history = rudyHistoryAPI(request, project.workspace_id, project.project_id);
  const chat = rudyChatAPI(request);
  const signal = new AbortController().signal;
  const id = 'conversation-1';
  await history.create({ kind: 'task', project_id: project.project_id, work_id: 'task-1' }, signal);
  await history.list('previous-page', signal);
  await history.get(id, signal);
  await history.evidence(id, signal);
  await history.preview(id);
  await history.share(id, 'preview');
  await history.handoff('handoff-1', signal);
  await history.remove(id);
  await chat.read(project, id, signal);
  await chat.ask({ scope: project, conversation_id: id, context: {}, question: '如何驗證？', hard_limit_tokens: 100 }, 'question-1', signal);
  await rudyHistoryAPI(request, 'records').create();

  assert.deepEqual(calls.map(call => call.path), [
    '/workspaces/notes/rudy/conversations?project_id=shared',
    '/workspaces/notes/rudy/conversations?project_id=shared&before=previous-page',
    '/workspaces/notes/rudy/conversations/conversation-1?project_id=shared',
    '/workspaces/notes/rudy/conversations/conversation-1/evidence?project_id=shared',
    '/workspaces/notes/rudy/conversations/conversation-1/handoff-preview?project_id=shared',
    '/workspaces/notes/rudy/conversations/conversation-1/handoffs?project_id=shared',
    '/workspaces/notes/rudy/handoffs/handoff-1?project_id=shared',
    '/workspaces/notes/rudy/conversations/conversation-1?project_id=shared',
    '/rudy/chat?workspace_id=notes&project_id=shared&conversation_id=conversation-1',
    '/rudy/chat/turns',
    '/workspaces/records/rudy/conversations',
  ]);
  assert.deepEqual(calls[9].body, {
    scope: project, conversation_id: id, context: {}, question: '如何驗證？', hard_limit_tokens: 100,
  });
});

test('試跑區分不同 Provider 的同名模型並提交合成資料與完整模型配對', async () => {
  const { calls, request } = recordRequests();
  const sandbox = rudySandboxAPI(request, project, 'harness-1');
  const north = { provider_id: 'north', model_id: 'summary' };
  const south = { provider_id: 'south', model_id: 'summary' };
  assert.notEqual(sandboxModelValue(north), sandboxModelValue(south));

  const settings = { draft_version: 2, cost_cap_micros: '200000', model_requests_per_case: 2, cases: [] };
  await sandbox.prepare({ ...settings, ...north, worker_id: 'sandbox-a' }, 'manual');
  await sandbox.prepare(settings, 'automatic');
  await sandbox.savePlan(1, { ...settings, ...south, worker_id: 'sandbox-a' });

  const path = '/workspaces/notes/projects/shared/agent-resources/harness-1/sandbox';
  assert.deepEqual(calls, [
    { path: `${path}/runs`, method: 'POST', body: {
      ...settings, ...north, worker_id: 'sandbox-a', input_kind: 'synthetic', idempotency_key: 'manual',
    } },
    { path: `${path}/runs`, method: 'POST', body: { ...settings, input_kind: 'synthetic', idempotency_key: 'automatic' } },
    { path: `${path}/evidence`, method: 'PUT', body: {
      expected_plan_version: 1, settings: { ...settings, ...south, worker_id: 'sandbox-a', input_kind: 'synthetic' },
    } },
  ]);
});
