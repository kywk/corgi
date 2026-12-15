import { useState } from 'react';
import type { FormEvent } from 'react';
import { Button, Field, Notice, PageHeader } from '@agent-gateway/ui';
import { AdminError } from '../api';
import type { AdminClient, KeyLeakResult } from '../api';
import { Panel, useAdminAction } from '../components';
import './key-leak-report.css';

export function KeyLeakReportPage({ client }: { client: Pick<AdminClient, 'reportKeyLeak'> }) {
  const [result, setResult] = useState<KeyLeakResult>();
  const { busy, failure, run } = useAdminAction();

  function report(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy) return;
    const form = event.currentTarget;
    const fields = new FormData(form);
    const token = String(fields.get('token') ?? '');
    const source = String(fields.get('source') ?? '');
    form.reset();
    setResult(undefined);
    void run(async () => setResult(await client.reportKeyLeak(token, source)));
  }

  const denied = failure instanceof AdminError && (failure.status === 403 || failure.status === 404);
  return <div className="key-leak-report">
    <PageHeader title="外洩通報" />
    <Panel title="通報 Workspace API Key">
      <form method="post" autoComplete="off" className="ag-stack" onSubmit={report}>
        <Field label="疑似外洩的 Workspace API Key" hint="命中後會立即撤銷該 Key 並取消相關工作。" required>
          {control => <input {...control} type="password" name="token" autoComplete="off"
            autoCapitalize="none" autoCorrect="off" spellCheck={false} />}
        </Field>
        <Field label="通報來源" hint="填寫掃描工具或通報管道名稱。" required>
          {control => <input {...control} name="source" />}
        </Field>
        <div className="ag-actions">
          <Button type="submit" variant="primary" aria-disabled={busy}>{busy ? '通報中…' : '送出外洩通報'}</Button>
        </div>
        {failure ? <Notice message={denied ? '目前的授權範圍無法通報這支 Key。' : '無法確認通報結果。請重新填寫並送出。'} /> : null}
        <div role="status">
          {result?.matched ? <>
            <p className="admin-success">已撤銷 Key，並已啟動相關工作的取消流程。</p>
            <dl className="key-leak-identifiers">
              <dt>譜系 ID</dt><dd><code>{result.lineageId}</code></dd>
              <dt>Key ID</dt><dd><code>{result.keyId}</code></dd>
            </dl>
          </> : result ? <p>查無相符的 Workspace API Key。請確認貼上的憑證是否完整。</p> : null}
        </div>
      </form>
    </Panel>
  </div>;
}
