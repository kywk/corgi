import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import test from 'node:test';
import { renderToStaticMarkup } from 'react-dom/server';
import { adminResources } from './api';
import type { AdminSession } from './api';
import { KeyLeakReportPage } from './key-leak-report';
import { canReportKeyLeak } from './workbench-access';

test('leak report form uses a required masked input and a live result', () => {
  const html = renderToStaticMarkup(<KeyLeakReportPage client={{ reportKeyLeak: async () => ({ matched: false }) }} />);
  assert.match(html, /<form(?=[^>]*method="post")(?=[^>]*autocomplete="off")/i);
  assert.match(html, /<label[^>]*>疑似外洩的 Project Key/);
  assert.match(html, /<input(?=[^>]*required="")(?=[^>]*type="password")(?=[^>]*autocomplete="off")/i);
  assert.match(html, /<label[^>]*>通報來源/);
  assert.match(html, /<div role="status">/);
});

test('leak report posts the candidate in the body and returns the result', async () => {
  const candidate = randomUUID();
  const client = adminResources(async (path, options, read) => {
    assert.equal(path, '/security/leaked-tokens');
    assert.equal(options?.method, 'POST');
    const body = JSON.parse(String(options?.body));
    assert.ok(body.token === candidate);
    assert.equal(body.source, 'synthetic-scan');
    const response = Response.json({ matched: false });
    return read ? read(response) : response.json();
  });
  assert.deepEqual(await client.reportKeyLeak(candidate, 'synthetic-scan'), { matched: false });
});

test('leak report entry requires a platform grant or an effective workbench action', () => {
  assert.equal(canReportKeyLeak({ role: 'platform_admin', grants: [{ role: 'platform_admin', scope: {} }] }), true);
  const session: AdminSession = { role: 'auditor', grants: [{ role: 'auditor', scope: {} }] };
  assert.equal(canReportKeyLeak(session), false);
  assert.equal(canReportKeyLeak({ ...session, grants: [{
    role: 'auditor', scope: { project_id: 'sample-project' }, permissions: ['key.leak.report'],
  }] }), true);
  const assignment = {
    id: 'fixture-assignment', role: 'audit' as const, scope: { workspace_id: 'fixture-workspace' },
    revision: 1, actions: ['audit.read', 'key.leak.report'],
  };
  assert.equal(canReportKeyLeak({ ...session, workbench: { workspaces: [], assignments: [assignment] } }), true);
  assert.equal(canReportKeyLeak({ ...session, workbench: { workspaces: [], assignments: [
    { ...assignment, revoked_at: '2026-12-08T00:00:00Z' },
  ] } }), false);
});
