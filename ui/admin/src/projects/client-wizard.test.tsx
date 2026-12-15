import assert from 'node:assert/strict';
import test from 'node:test';
import { renderToStaticMarkup } from 'react-dom/server';
import { adminResources, type AdminSession, type Project } from '../api';
import { ClientWizard } from './client-wizard';

test('CR50 wizard requires Workspace issuance authority and scopes the review link independently', () => {
  const project = { workspace_id: 'sample', id: 'demo' } as Project;
  const client = adminResources(async () => { throw new Error('No request before choosing a mode'); });
  function render(actions: string[], project_id?: string) {
    const session: AdminSession = {
      actor: { kind: 'human', id: 'admin' }, workspaces: [{ id: 'sample', project_ids: ['demo'] }],
      assignments: [{ id: 'a', role: 'workspace admin', scope: { workspace_id: 'sample', project_id }, actions, revision: 1 }],
    };
    return renderToStaticMarkup(<ClientWizard session={session} project={project} client={client} />);
  }
  const html = render(['key.issue', 'registration.read']);
  assert.match(html, /使用已配置的 Agent/);
  assert.match(html, /允許提交需求/);
  assert.match(html, /#registrations\?workspace_id=sample&amp;project_id=demo/);
  assert.doesNotMatch(render(['key.issue']), /註冊審核中心/);
  assert.doesNotMatch(render(['key.issue', 'registration.read'], 'demo'), /接入精靈/);
  assert.equal(render(['registration.read'], 'elsewhere'), '');
});
