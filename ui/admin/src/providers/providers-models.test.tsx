import assert from 'node:assert/strict';
import test from 'node:test';
import { renderToStaticMarkup } from 'react-dom/server';
import { providerOperations } from './providers-api';
import { ProviderModels } from './providers-models';
import type { Provider } from '../workbench/workbench-api';

function render(id: string, canPreview: boolean, eligible?: Set<string>) {
  const provider: Provider = {
    id, name: '同名服務', available: false, enabled: true, credential_configured: false,
    kind: 'mcp_manager', endpoint: '', version: 1, sync_status: 'failed',
  };
  const operations = providerOperations(async () => { throw new Error('不應自動送出請求'); });
  return renderToStaticMarkup(<ProviderModels provider={provider} operations={operations} workspace="w" eligible={eligible}
    models={[{ model_id: 'summary-v1', enabled: false, present: true }]} canPreview={canPreview}
    writable={false} busy={false} refresh={() => {}} editHref="#edit" evidence="1" />);
}

test('同名模型顯示來源，保留停用設定，無讀權不推測團隊可選狀態', () => {
  const html = render('atlas', false);
  assert.match(html, /atlas \/ summary-v1/);
  assert.match(html, /模型可選狀態未知/);
  assert.match(html, /全域設定">停用/);
  assert.doesNotMatch(html, /type="checkbox"|確認啟用|確認停用/);
  const other = render('boreal', true, new Set());
  assert.match(other, /boreal \/ summary-v1/);
  assert.match(other, /不可選/);
  assert.match(other, /type="checkbox"/);
  assert.doesNotMatch(other, /實測通過/);
});
