import { useEffect, useRef, useState } from 'react';
import { message, type Client } from '../api';
import {
  authTypeLabels,
  type ProbeUpstreamAgentResponse,
  type UpstreamAgentDetail,
  type UpstreamAgentRole,
  type UpstreamAuthType,
  type UpstreamConnectionMode,
} from './helpers';

export function CreateUpstreamModal({
  client,
  workspaceId,
  projectId,
  onClose,
  onCreated,
}: {
  client: Client;
  workspaceId: string;
  projectId: string;
  onClose: () => void;
  onCreated: (created: UpstreamAgentDetail) => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [busy, setBusy] = useState(false);
  const [probing, setProbing] = useState(false);
  const [error, setError] = useState('');

  const [connectionMode, setConnectionMode] = useState<UpstreamConnectionMode>('direct');
  const [role, setRole] = useState<UpstreamAgentRole>('worker');
  const [alias, setAlias] = useState('');
  const [name, setName] = useState('');
  const [cardUrl, setCardUrl] = useState('');
  const [endpoint, setEndpoint] = useState('');
  const [authType, setAuthType] = useState<UpstreamAuthType>('none');
  const [headerName, setHeaderName] = useState('');
  const [tokenUrl, setTokenUrl] = useState('');
  const [clientId, setClientId] = useState('');
  const [scopes, setScopes] = useState('');
  const [credential, setCredential] = useState('');
  const [capacity, setCapacity] = useState(1);
  const [enabled, setEnabled] = useState(true);
  const [probeResult, setProbeResult] = useState<ProbeUpstreamAgentResponse | null>(null);

  useEffect(() => {
    dialog.current?.showModal();
  }, []);

  function buildAuthConfig() {
    const cfg: { headerName?: string; tokenUrl?: string; clientId?: string; scopes?: string[] } = {};
    if (authType === 'api_key_header' && headerName.trim()) cfg.headerName = headerName.trim();
    if (authType === 'oauth2_client_credentials') {
      if (tokenUrl.trim()) cfg.tokenUrl = tokenUrl.trim();
      if (clientId.trim()) cfg.clientId = clientId.trim();
      const scopeList = scopes
        .split(/[,\s]+/)
        .map((s) => s.trim())
        .filter(Boolean);
      if (scopeList.length) cfg.scopes = scopeList;
    }
    return cfg;
  }

  async function runProbe() {
    if (!cardUrl.trim() || probing) return;
    setProbing(true);
    setError('');
    try {
      const res = await client.call('probeUpstreamAgentCard', {
        path: { workspaceId, projectId },
        body: {
          cardUrl: cardUrl.trim(),
          authType,
          authConfig: buildAuthConfig(),
          credential: credential.trim() || undefined,
        },
      });
      setProbeResult(res);
      if (res.valid && res.endpoint && !endpoint.trim()) setEndpoint(res.endpoint);
      const cardName = typeof res.agentCard?.name === 'string' ? res.agentCard.name : '';
      if (res.valid && cardName && !name.trim()) setName(cardName);
    } catch (err) {
      setError(message(err));
    } finally {
      setProbing(false);
    }
  }

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    if (busy) return;
    setBusy(true);
    setError('');
    try {
      const created = await client.call('createUpstreamAgent', {
        path: { workspaceId, projectId },
        body: {
          alias: alias.trim(),
          name: name.trim(),
          connectionMode,
          role,
          endpoint: endpoint.trim() || undefined,
          cardUrl: connectionMode === 'direct' && cardUrl.trim() ? cardUrl.trim() : undefined,
          authType: connectionMode === 'direct' ? authType : 'none',
          authConfig: connectionMode === 'direct' ? buildAuthConfig() : undefined,
          credential: connectionMode === 'direct' && credential.trim() ? credential : undefined,
          capacity: Number(capacity) || 1,
          enabled,
        },
      });
      onCreated(created);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <dialog
      ref={dialog}
      onCancel={(e) => (busy ? e.preventDefault() : onClose())}
      aria-label="新增上游 Agent"
    >
      <h2>新增上游 Agent</h2>
      <form onSubmit={submit}>
        <label>
          連線模式 *
          <select
            value={connectionMode}
            onChange={(e) => setConnectionMode(e.target.value as UpstreamConnectionMode)}
          >
            <option value="direct">直連 Direct（Gateway 主動連入 A2A Endpoint）</option>
            <option value="outbound">外連 Outbound（Agent 持 Token 反向連入 Gateway）</option>
          </select>
        </label>
        <label>
          角色 *
          <select value={role} onChange={(e) => setRole(e.target.value as UpstreamAgentRole)}>
            <option value="worker">工班 Worker</option>
            <option value="manager">工頭 Manager</option>
          </select>
        </label>
        <label>
          發布別名 *
          <input value={alias} required placeholder="summary-worker" onChange={(e) => setAlias(e.target.value)} />
        </label>
        <label>
          顯示名稱 *
          <input value={name} required placeholder="文件摘要專員" onChange={(e) => setName(e.target.value)} />
        </label>

        {connectionMode === 'direct' && (
          <>
            <div className="probe-bar">
              <label>
                AgentCard 網址（自動探測端點）
                <input
                  type="url"
                  value={cardUrl}
                  placeholder="https://agent.example/.well-known/agent-card.json"
                  onChange={(e) => setCardUrl(e.target.value)}
                />
              </label>
              <button type="button" disabled={probing || !cardUrl.trim()} onClick={runProbe}>
                {probing ? '探測中…' : '探測 Card'}
              </button>
            </div>
            {probeResult && (
              <div className="probe-result">
                <span className={`badge badge-${probeResult.valid ? 'online' : 'offline'}`}>
                  {probeResult.valid ? '探測成功' : '探測失敗'}
                </span>
                {probeResult.error && <p role="alert">{probeResult.error}</p>}
                {probeResult.interfaces.length > 0 && (
                  <p>介面：{probeResult.interfaces.join('、')}</p>
                )}
              </div>
            )}
            <label>
              A2A 端點網址（未填 Card 網址時必填）
              <input
                type="url"
                value={endpoint}
                required={!cardUrl.trim()}
                placeholder="https://agent.example/a2a"
                onChange={(e) => setEndpoint(e.target.value)}
              />
            </label>
            <label>
              上游認證方式
              <select value={authType} onChange={(e) => setAuthType(e.target.value as UpstreamAuthType)}>
                {Object.entries(authTypeLabels).map(([k, text]) => (
                  <option key={k} value={k}>
                    {text}
                  </option>
                ))}
              </select>
            </label>
            {authType === 'api_key_header' && (
              <label>
                標頭名稱
                <input value={headerName} placeholder="X-API-Key" onChange={(e) => setHeaderName(e.target.value)} />
              </label>
            )}
            {authType === 'oauth2_client_credentials' && (
              <>
                <label>
                  Token 端點網址
                  <input type="url" value={tokenUrl} onChange={(e) => setTokenUrl(e.target.value)} />
                </label>
                <label>
                  Client ID
                  <input value={clientId} onChange={(e) => setClientId(e.target.value)} />
                </label>
                <label>
                  Scopes（以逗號分隔）
                  <input value={scopes} onChange={(e) => setScopes(e.target.value)} />
                </label>
              </>
            )}
            {authType !== 'none' && (
              <label>
                認證憑證（Bearer Token / API Key / Client Secret）
                <input type="password" value={credential} onChange={(e) => setCredential(e.target.value)} />
              </label>
            )}
          </>
        )}

        <label>
          並行容量（Capacity）
          <input type="number" min={1} value={capacity} onChange={(e) => setCapacity(Number(e.target.value))} />
        </label>
        <label className="clear-toggle">
          <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
          建立後保持啟用（仍須送交雙人覆核方可對外發布）
        </label>

        {error && <p role="alert">{error}</p>}
        <footer>
          <button type="button" disabled={busy} onClick={onClose}>
            取消
          </button>
          <button className="primary" disabled={busy}>
            {busy ? '建立中…' : '建立上游 Agent'}
          </button>
        </footer>
      </form>
    </dialog>
  );
}
