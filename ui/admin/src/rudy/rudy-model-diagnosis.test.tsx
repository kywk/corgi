import assert from 'node:assert/strict';
import test from 'node:test';
import { renderToStaticMarkup } from 'react-dom/server';
import type { AdminRequest } from '../api';
import { checkTurn, FixedGuide, pageReference, RudyChatReceipt } from './rudy-chat';
import type { RudyChatTurn } from './rudy-chat-api';
import { Rudy } from './rudy-context';
import type { Diagnosis } from './rudy-model-diagnosis';
import { readDiagnosis, readTaskEvidence } from './rudy-model-diagnosis-evidence';

const scope = { workspace_id: 'north', project_id: 'shared' };
const elsewhere = { ...scope, workspace_id: 'south' };
const checked = '2026-10-01T10:00:00Z';
const task = { task_id: 'job', status: 'failed', policy_version: 1, updated_at: '2026-09-30T10:00:00Z',
  reason_code: 'model_budget_exhausted' };
const diagnosis: Diagnosis = {
  scope, checked_at: checked, task, status: 'blocked', blockers: ['workspace_grant_revoked'],
  actions: ['workspace_provider_grants', 'https://example.invalid'],
  model: { provider_id: 'primary', model_id: 'org/name', provider_version: 3, provider_enabled: true,
    provider_available: true, sync_status: 'succeeded', model_present: true, model_enabled: true, workspace_grant: 'revoked' },
};
const turn: RudyChatTurn = {
  scope, work_id: 'work', conversation_id: 'private', settings_version: 1, status: 'guidance',
  question: '為何失敗？', references: { page: 'tasks', diagnosis }, attempts: [],
  started_at: checked, finished_at: checked, usage: { pool: 'platform_support', input_tokens: null, output_tokens: null,
    accounted_tokens: 0, hard_limit_tokens: 0, status: 'not_sent' },
};
const signal = new AbortController().signal;

test('任務診斷只投影授權範圍內的原因與時間，拒絕其他任務及延遲回傳的同名專案', async () => {
  const request: AdminRequest = async <T,>(path: string, options?: RequestInit) => {
    assert.equal(path, '/tasks/job/diagnostics?workspace_id=north&limit=1&project_id=shared');
    assert.equal(options?.signal, signal);
    return { task: { ...task, ...scope, user_id: 'private' }, queue: { reason_code: 'no_eligible_node', observed_at: checked } } as T;
  };
  assert.deepEqual(await readTaskEvidence(request, 'north', 'shared', 'job', signal),
    { id: 'job', workspace: 'north', project: 'shared', status: 'failed', reason: 'no_eligible_node', time: checked });
  for (const other of [elsewhere, { project_id: 'other' }, { task_id: 'other' }]) {
    const late: AdminRequest = async <T,>() => ({ task: { ...scope, ...task, ...other } }) as T;
    await assert.rejects(readTaskEvidence(late, 'north', 'shared', 'job', signal), { status: 404 });
  }
});

test('模型查詢編碼完整配對，拒絕同名模型、錯誤 Attempt 與跨範圍診斷', async () => {
  const query = { provider_id: 'primary', model_id: 'org/name' };
  const request: AdminRequest = async <T,>(path: string, options?: RequestInit) => {
    assert.equal(path, '/workspaces/north/rudy/model-diagnosis?project_id=shared&provider_id=primary&model_id=org%2Fname');
    assert.equal(options?.signal, signal);
    return { ...diagnosis, task: undefined } as T;
  };
  assert.equal((await readDiagnosis(request, 'north', 'shared', query, signal)).model, diagnosis.model);
  const response: AdminRequest = async <T,>() => diagnosis as T;
  const model: AdminRequest = async <T,>() => ({ ...diagnosis, task: undefined }) as T;
  await assert.rejects(readDiagnosis(model, 'north', 'shared', { ...query, provider_id: 'secondary' }, signal), { status: 404 });
  const job = { task_id: 'job' };
  assert.equal(await readDiagnosis(response, 'north', undefined, job, signal), diagnosis);
  await assert.rejects(readDiagnosis(response, 'north', 'shared', { ...job, attempt_id: 'other' }, signal), { status: 404 });
  await assert.rejects(readDiagnosis(response, 'south', 'shared', job, signal), { status: 404 });
});

test('跨頁只取當頁引用，撤權或換 Workspace 不沿用舊來源、對話與診斷', () => {
  const source = { scope, taskId: 'job', attemptId: 'try', reasonCode: 'policy_revoked' };
  assert.deepEqual(pageReference('tasks', scope, source, true), { page: 'tasks', task_id: 'job', attempt_id: 'try' });
  assert.deepEqual(pageReference('tasks', scope, source, false), { page: 'tasks' });
  assert.deepEqual(pageReference('providers', elsewhere, source, true), { page: 'providers' });
  checkTurn(turn, scope, 'private');
  assert.throws(() => checkTurn(turn, elsewhere, 'private'), { status: 404 });
  assert.throws(() => checkTurn(turn, scope, 'other'), { status: 404 });
  assert.throws(() => checkTurn({ ...turn, scope: elsewhere }, elsewhere, 'private'), { status: 404 });
});

test('離線仍可核對舊頁面、歷史任務與檢查時間，連結只採已授權入口', () => {
  const render = (ids: string[]) => renderToStaticMarkup(<Rudy.Provider value={{
    links: ids.map(id => ({ id, label: id === 'tasks' ? '任務明細' : id, href: '#' + id })),
    preview: false, expanded: true, close() {}, open() {}, register: () => () => {},
  }}><RudyChatReceipt turn={turn} /><FixedGuide task /></Rudy.Provider>);
  const reader = render(['tasks']);
  for (const value of ['任務明細', task.updated_at, checked, 'model_budget_exhausted', 'primary / org/name',
    '使用權已撤回', '固定排錯導引', '交給管理者', '#tasks/job?workspace_id=north&amp;project_id=shared']) {
    assert.ok(reader.includes(value), value);
  }
  assert.doesNotMatch(reader, /#providers|#rudy|example.invalid/);
  const operator = render(['providers', 'rudy']);
  assert.match(operator, /#providers\?workspace_id=north&amp;project_id=shared/);
  assert.match(operator, /href="#rudy"/);
  assert.doesNotMatch(operator, /#tasks|example.invalid/);
});
