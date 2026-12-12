// From ui/ after npm ci: node scripts/operations-ac00.mjs
// Synthetic replay only. No browser session, deployment or Gateway is contacted.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'esbuild';
import data from '../../contracts/fixtures/operations-workbench/ac00.json' with { type: 'json' };
import rbac from '../../contracts/fixtures/project-workbench/rbac/workbench.json' with { type: 'json' };

// Bundle the same TS guards used by the console, as in admin/scripts/run-tests.mjs.
const bundle = await build({
  stdin: {
    contents: "export * from './workbench-access'; export * from './workbench-auth';",
    resolveDir: fileURLToPath(new URL('../admin/src/', import.meta.url)),
  },
  bundle: true, write: false, platform: 'node', format: 'esm', target: 'node22',
});
const { entryHref, pageAllowed, sessionKey, workbenchAction } =
  await import('data:text/javascript;base64,' + Buffer.from(bundle.outputFiles[0].contents).toString('base64'));

function session(id) {
  const assignments = data.assignments.filter(a => a.actor_id === id)
    .map(a => ({ ...a, revision: 1, actions: rbac.role_actions[a.role] }));
  assert.equal(assignments.length, 1);
  const workspaces = data.workspaces.filter(w => !assignments[0].scope.workspace_id ||
    assignments[0].scope.workspace_id === w.id);
  return { actor: { kind: 'human', id }, assignments, workspaces };
}

test('AC00 synthetic 權限與範圍', async t => {
  assert.equal(data.source, 'synthetic');
  assert.deepEqual(data.assignments.map(a => a.role).sort(), Object.keys(rbac.role_actions).sort());
  const [a, b] = data.workspaces;
  assert.equal(a.name, b.name);
  assert.notEqual(a.id, b.id);
  assert.deepEqual(a.project_ids, ['p', 'q']);
  assert.deepEqual(b.project_ids, ['p']);
  for (const w of data.workspaces) {
    assert.equal(entryHref('projects', { workspace_id: w.id, project_id: 'p' }),
      `#projects/p?workspace_id=${w.id}`);
  }
  for (const c of data.cases) {
    if (!c.actor) continue; // 401 is exercised by the Gateway.
    await t.test([c.actor, c.page, c.workspace, c.project, c.status].join(' '), () => {
      const user = session(c.actor);
      const scope = { workspace_id: c.workspace, project_id: c.project };
      assert.equal(workbenchAction(user, c.action, scope), c.status === 200);
      assert.equal(pageAllowed(c.page, user, scope, '', '', true), c.status === 200);
    });
  }
});

test('AC00 synthetic 撤銷指派後舊連結失效', () => {
  const user = session('pw01-admin');
  const scope = { workspace_id: 'ws-a', project_id: 'p' };
  const before = sessionKey(user);
  assert.ok(pageAllowed('overview', user, scope));
  user.assignments[0].revoked_at = '2026-01-03T00:00:00Z';
  assert.notEqual(sessionKey(user), before);
  assert.equal(pageAllowed('overview', user, scope), false);
});

test('AC00 synthetic 同名專案的任務與待覆核版本', () => {
  const statuses = (workspace, project) => data.tasks
    .filter(task => task.workspace_id === workspace && task.project_id === project)
    .map(task => task.status).sort();
  assert.deepEqual(statuses('ws-a', 'p'), ['failed', 'succeeded']);
  assert.deepEqual(statuses('ws-a', 'q'), []);
  assert.deepEqual(statuses('ws-b', 'p'), ['succeeded']);
  assert.equal(data.tasks.find(task => task.status === 'failed').reason_code, 'execution_failed');
  const { workspace_id, project_id, author, draft_version } = data.review;
  assert.deepEqual([workspace_id, project_id, draft_version], ['ws-a', 'p', 1]);
  assert.ok(workbenchAction(session(author), 'release.publish', { workspace_id, project_id }));
});

test('AC00 synthetic 同名模型、停用模型與斷線 Manager', () => {
  const [api, manager] = data.providers;
  assert.equal(api.kind, 'openai_compatible');
  assert.equal(manager.kind, 'mcp_manager');
  assert.notEqual(api.id, manager.id);
  assert.equal(manager.connection_state, 'disconnected');
  assert.ok(api.models.some(model => !model.enabled));
  assert.ok(api.models.some(model => model.enabled && manager.models.some(other =>
    other.enabled && other.model_id === model.model_id)));
});
