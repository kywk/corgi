import { useEffect, useState } from 'react';
import { Notice, StatusBadge } from '@agent-gateway/ui';
import { AdminForm, DateTime, field, OneTimeToken, Panel, TextField } from './components';
import { connectionLabels, readAttemptTrace, readConnection, readPools, transportLabels } from './outbound-sessions';
import type { AttemptTrace, ConnectionFields, IssuedCredential, WorkerPool } from './outbound-sessions';

/** 節點／Provider 共用的連線摘要。舊 Gateway 無欄位時顯示「未提供」。 */
export function ConnectionSummary({ source }: { source: ConnectionFields }) {
  const view = readConnection(source);
  if (!view.supported) return <span className="ag-hint" data-testid="connection-unsupported">連線資訊未提供</span>;
  return <div className="admin-connection">
    {view.state ? <StatusBadge tone={view.state === 'connected' ? 'success' : 'neutral'}>{connectionLabels[view.state]}</StatusBadge> : null}
    <dl className="admin-connection-facts">
      <div><dt>傳輸</dt><dd>{view.transport ? transportLabels[view.transport] ?? view.transport : '—'}</dd></div>
      <div><dt>最後連線</dt><dd><DateTime value={view.lastSeenAt} /></dd></div>
      <div><dt>Epoch</dt><dd>{view.epoch ?? '—'}</dd></div>
    </dl>
  </div>;
}

/** Manager 節點各 Worker 群組的使用中／上限。 */
export function WorkerPools({ pools }: { pools?: WorkerPool[] | null }) {
  const usage = readPools(pools);
  if (!usage.length) return null;
  return <details className="admin-details">
    <summary>Worker 群組（{usage.length}）</summary>
    <ul className="admin-pools">{usage.map(pool => <li key={pool.pool_id}>
      <code>{pool.pool_id}</code>
      {pool.model ? <span className="admin-subline">{pool.model}</span> : null}
      <span className="admin-seat-count">
        {pool.busyKnown ? <><strong>{pool.used}</strong>／{pool.capacity}</> : <>上限 {pool.capacity}</>}
        {pool.full ? <> <StatusBadge tone="active">已滿</StatusBadge></> : null}
      </span>
    </li>)}</ul>
  </details>;
}

/** attempt 詳情：Worker 群組、編號與模型。 */
export function AttemptWorker({ attempt }: { attempt?: AttemptTrace | null }) {
  const trace = readAttemptTrace(attempt);
  if (!trace) return null;
  return <dl className="workbench-facts" aria-label="Attempt 執行 Worker">
    <div><dt>Worker 群組</dt><dd>{trace.pool ? <code>{trace.pool}</code> : '—'}</dd></div>
    <div><dt>Worker 編號</dt><dd>{trace.slot ?? '—'}</dd></div>
    {trace.model ? <div><dt>Worker 模型</dt><dd><code>{trace.model}</code></dd></div> : null}
  </dl>;
}

export interface CredentialAPI {
  issue: (providerId: string) => Promise<IssuedCredential>;
  rotate: (providerId: string, credentialId: string, overlapSeconds: number) => Promise<IssuedCredential>;
  revoke: (providerId: string, credentialId: string) => Promise<void>;
}

export const maxOverlapSeconds = 604800;

/**
 * outbound Provider 的憑證核發／輪替／撤銷。
 * token 只存在於這個元件的 state，關閉、切換 Provider 或卸載後即清除；不寫入任何儲存體或網址。
 */
export function ProviderCredentials({ api, providerId }: { api: CredentialAPI; providerId: string }) {
  const [issued, setIssued] = useState<IssuedCredential>();
  const [known, setKnown] = useState<string[]>([]);
  const [message, setMessage] = useState('');
  const [error, setError] = useState('');
  useEffect(() => () => setIssued(undefined), [providerId]);
  const remember = (credential: IssuedCredential) => setKnown(ids => ids.includes(credential.credential_id) ? ids : [...ids, credential.credential_id]);
  return <Panel title="Outbound 憑證">
    <div className="ag-stack">
      <p className="ag-hint">推論供應服務以憑證向 Gateway 開 session。憑證只在核發或輪替的當下顯示一次，之後無法再查閱。</p>
      {error ? <Notice message={error} /> : null}
      {message ? <p className="admin-success" role="status">{message}</p> : null}
      {issued ? <OneTimeToken key={issued.credential_id} title={`憑證 ${issued.credential_id}`} token={issued.token}
        onDismiss={() => setIssued(undefined)} /> : null}
      {issued?.previous_expires_at ? <p className="ag-hint">舊憑證保留到 <DateTime value={issued.previous_expires_at} />。</p> : null}
      <AdminForm title="核發憑證" submit="核發 bearer 憑證" onSave={async () => {
        setError(''); setMessage('');
        const credential = await api.issue(providerId);
        remember(credential);
        setIssued(credential);
      }}>
        <p className="ag-hint">憑證類型：bearer（mTLS 為保留值，尚未開放）。</p>
      </AdminForm>
      <AdminForm title="輪替憑證" submit="輪替" onSave={async (data, form) => {
        setError(''); setMessage('');
        const overlap = Number(field(data, 'overlap_seconds') || 3600);
        const credential = await api.rotate(providerId, field(data, 'credential_id').trim(), overlap);
        remember(credential);
        setIssued(credential);
        form.reset();
      }}>
        <CredentialIdField known={known} listId={`${providerId}-rotate-ids`} />
        <TextField label="舊憑證重疊期限（秒）" name="overlap_seconds" type="number" inputMode="numeric"
          min={0} max={maxOverlapSeconds} step={1} defaultValue={3600} hint="0 至 604800，舊憑證在此期限後失效。" />
      </AdminForm>
      <AdminForm title="撤銷憑證" submit="確認撤銷" danger onSave={async (data, form) => {
        setError('');
        const id = field(data, 'credential_id').trim();
        await api.revoke(providerId, id);
        setIssued(current => current?.credential_id === id ? undefined : current);
        setMessage(`已撤銷憑證 ${id}，使用中的 session 會被中斷。`);
        form.reset();
      }}>
        <CredentialIdField known={known} listId={`${providerId}-revoke-ids`} />
        <p className="ag-hint">撤銷後，使用該憑證的 session 會收到 4001／401 並中斷。</p>
      </AdminForm>
    </div>
  </Panel>;
}

function CredentialIdField({ known, listId }: { known: string[]; listId: string }) {
  return <>
    <TextField label="憑證 ID" name="credential_id" required list={listId} autoComplete="off" spellCheck={false}
      hint="核發或輪替時回應的 credential_id。" />
    <datalist id={listId}>{known.map(id => <option key={id} value={id} />)}</datalist>
  </>;
}

