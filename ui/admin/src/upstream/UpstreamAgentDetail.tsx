import { useEffect, useState } from 'react';
import { message, type Client } from '../api';
import { AgentCredentialsTab } from './AgentCredentialsTab';
import { AgentRuntimeTab } from './AgentRuntimeTab';
import {
  authTypeLabels,
  modeLabels,
  roleLabels,
  statusLabels,
  type ProbeUpstreamAgentResponse,
  type UpstreamAgentDetail as DetailType,
  type UpstreamAgentSummary,
  type UpstreamAuthType,
} from './helpers';

type DetailTab = 'settings' | 'runtime' | 'credentials';

export function UpstreamAgentDetail({
  client,
  workspaceId,
  projectId,
  agentId,
  initialTab = 'settings',
  onClose,
  onUpdated,
  onRequestReview,
}: {
  client: Client;
  workspaceId: string;
  projectId: string;
  agentId: string;
  initialTab?: DetailTab;
  onClose: () => void;
  onUpdated: () => void;
  onRequestReview: (agent: UpstreamAgentSummary) => void;
}) {
  const [detail, setDetail] = useState<DetailType>();
  const [tab, setTab] = useState<DetailTab>(initialTab);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [busy, setBusy] = useState(false);

  const [name, setName] = useState('');
  const [endpoint, setEndpoint] = useState('');
  const [authType, setAuthType] = useState<UpstreamAuthType>('none');
  const [headerName, setHeaderName] = useState('');
  const [tokenUrl, setTokenUrl] = useState('');
  const [clientId, setClientId] = useState('');
  const [scopes, setScopes] = useState('');
  const [credential, setCredential] = useState('');
  const [clearCredential, setClearCredential] = useState(false);
  const [capacity, setCapacity] = useState(1);
  const [enabledChoice, setEnabledChoice] = useState<'keep' | 'true' | 'false' | 'null'>('keep');

  const [cardUrl, setCardUrl] = useState('');
  const [probing, setProbing] = useState(false);
  const [probeResult, setProbeResult] = useState<ProbeUpstreamAgentResponse | null>(null);

  useEffect(() => {
    const abort = new AbortController();
    setDetail(undefined);
    setError('');
    setNotice('');
    setProbeResult(null);
    client
      .call('getUpstreamAgent', { path: { workspaceId, projectId, agentId } }, abort.signal)
      .then((res) => {
        if (abort.signal.aborted) return;
        setDetail(res);
        setName(res.name);
        setEndpoint(res.endpoint);
        setAuthType(res.authType);
        setHeaderName(res.authConfig.headerName ?? '');
        setTokenUrl(res.authConfig.tokenUrl ?? '');
        setClientId(res.authConfig.clientId ?? '');
        setScopes((res.authConfig.scopes ?? []).join(', '));
        setCredential('');
        setClearCredential(false);
        setCapacity(res.capacity);
        setEnabledChoice(res.enabled ? 'true' : 'false');
        setCardUrl(
          res.endpoint ? res.endpoint.replace(/\/+$/, '') + '/.well-known/agent-card.json' : '',
        );
      })
      .catch((err) => {
        if (!abort.signal.aborted) setError(message(err));
      });
    return () => abort.abort();
  }, [client, workspaceId, projectId, agentId]);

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

  async function saveSettings(e: React.FormEvent) {
    e.preventDefault();
    if (!detail || busy) return;
    setBusy(true);
    setError('');
    setNotice('');
    try {
      const body: Parameters<typeof client.call<'updateUpstreamAgent'>>[1]['body'] = {
        name: name.trim(),
        endpoint: endpoint.trim(),
        authType,
        authConfig: buildAuthConfig(),
        capacity: Number(capacity) || 1,
        expectedRevision: detail.revision,
      };
      if (clearCredential) body.credential = null;
      else if (credential.trim()) body.credential = credential;
      if (enabledChoice === 'true') body.enabled = true;
      else if (enabledChoice === 'false') body.enabled = false;
      else if (enabledChoice === 'null') body.enabled = null;

      const updated = await client.call('updateUpstreamAgent', {
        path: { workspaceId, projectId, agentId },
        body,
      });
      setDetail(updated);
      setCredential('');
      setClearCredential(false);
      setNotice(`已更新設定（版本 v${updated.revision}）。`);
      onUpdated();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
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
    } catch (err) {
      setError(message(err));
    } finally {
      setProbing(false);
    }
  }

  return (
    <section className="detail-panel" aria-label="上游 Agent 詳情">
      <div className="detail-head">
        <div>
          <h2>{detail ? `${detail.name}（${detail.alias}）` : '載入上游 Agent…'}</h2>
          {detail && (
            <div className="badge-row">
              <span className={`badge badge-${detail.connectionMode}`}>
                {modeLabels[detail.connectionMode]}
              </span>
              <span className={`badge badge-${detail.role}`}>{roleLabels[detail.role]}</span>
              <span className={`badge badge-${detail.status}`}>{statusLabels[detail.status]}</span>
              <span>
                可用槽位：{detail.availableSlots} / {detail.capacity}
              </span>
              <span>版本：v{detail.revision}</span>
            </div>
          )}
        </div>
        <div className="inline-actions">
          {detail && (
            <button type="button" onClick={() => onRequestReview(detail)}>
              送交覆核
            </button>
          )}
          <button type="button" onClick={onClose}>
            關閉詳情
          </button>
        </div>
      </div>

      <div className="tabs" role="tablist" aria-label="Agent 管理分頁">
        <button type="button" role="tab" aria-selected={tab === 'settings'} onClick={() => setTab('settings')}>
          基本設定與探測
        </button>
        <button type="button" role="tab" aria-selected={tab === 'runtime'} onClick={() => setTab('runtime')}>
          即時工班與槽位
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === 'credentials'}
          onClick={() => setTab('credentials')}
        >
          憑證管理{detail?.connectionMode === 'outbound' ? '（Outbound）' : ''}
        </button>
      </div>

      {error && <p role="alert">{error}</p>}
      {notice && <p className="notice">{notice}</p>}

      {!detail ? (
        <p>載入中…</p>
      ) : tab === 'settings' ? (
        <div className="detail-grid">
          <form onSubmit={saveSettings}>
            <label>
              名稱 *
              <input value={name} required onChange={(e) => setName(e.target.value)} />
            </label>
            <label>
              上游端點網址{detail.connectionMode === 'direct' ? ' *' : '（選填）'}
              <input
                value={endpoint}
                required={detail.connectionMode === 'direct'}
                placeholder="https://agent.example/a2a"
                onChange={(e) => setEndpoint(e.target.value)}
              />
            </label>
            <label>
              認證方式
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
                <input
                  value={headerName}
                  placeholder="X-API-Key"
                  onChange={(e) => setHeaderName(e.target.value)}
                />
              </label>
            )}
            {authType === 'oauth2_client_credentials' && (
              <>
                <label>
                  Token 端點網址
                  <input
                    type="url"
                    value={tokenUrl}
                    placeholder="https://auth.example/oauth/token"
                    onChange={(e) => setTokenUrl(e.target.value)}
                  />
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
            <div className="field-group">
              <label>
                上游認證憑證（{detail.credentialConfigured ? '目前已設定，留白則保留' : '尚未設定'}）
                <input
                  type="password"
                  value={credential}
                  disabled={clearCredential}
                  placeholder={detail.credentialConfigured ? '輸入新憑證以覆蓋' : '輸入 Bearer / Key / Secret'}
                  onChange={(e) => setCredential(e.target.value)}
                />
              </label>
              <label className="clear-toggle">
                <input
                  type="checkbox"
                  checked={clearCredential}
                  onChange={(e) => setClearCredential(e.target.checked)}
                />
                清空已儲存憑證（送出 null）
              </label>
            </div>
            <label>
              並行容量（Capacity）
              <input
                type="number"
                min={1}
                value={capacity}
                onChange={(e) => setCapacity(Number(e.target.value))}
              />
            </label>
            <label>
              啟用狀態
              <select
                value={enabledChoice}
                onChange={(e) => setEnabledChoice(e.target.value as typeof enabledChoice)}
              >
                <option value="true">是（啟用）</option>
                <option value="false">否（停用）</option>
                <option value="null">清除設定（送出 null）</option>
              </select>
            </label>
            <button className="primary" disabled={busy}>
              {busy ? '儲存中…' : '儲存設定'}
            </button>
          </form>

          <div className="probe-panel">
            <h3>Direct AgentCard 即時探測</h3>
            <div className="probe-bar">
              <input
                type="url"
                aria-label="AgentCard URL"
                value={cardUrl}
                placeholder="https://agent.example/.well-known/agent-card.json"
                onChange={(e) => setCardUrl(e.target.value)}
              />
              <button type="button" disabled={probing || !cardUrl.trim()} onClick={runProbe}>
                {probing ? '探測中…' : '探測 AgentCard'}
              </button>
            </div>
            {probeResult && (
              <div className="probe-result">
                <div className="badge-row">
                  <span className={`badge badge-${probeResult.valid ? 'online' : 'offline'}`}>
                    {probeResult.valid ? '探測成功' : '探測失敗'}
                  </span>
                  {probeResult.endpoint && (
                    <button type="button" onClick={() => setEndpoint(probeResult.endpoint)}>
                      套用端點：{probeResult.endpoint}
                    </button>
                  )}
                </div>
                {probeResult.error && <p role="alert">{probeResult.error}</p>}
                {probeResult.interfaces.length > 0 && (
                  <p>支援介面：{probeResult.interfaces.join('、')}</p>
                )}
                {probeResult.extensions.length > 0 && (
                  <p>宣告擴充：{probeResult.extensions.join('、')}</p>
                )}
                <pre>{JSON.stringify(probeResult.agentCard, null, 2)}</pre>
              </div>
            )}
            <details>
              <summary>目前儲存的 AgentCard</summary>
              <pre>{JSON.stringify(detail.agentCard, null, 2)}</pre>
            </details>
          </div>
        </div>
      ) : tab === 'runtime' ? (
        <AgentRuntimeTab detail={detail} />
      ) : (
        <AgentCredentialsTab
          client={client}
          workspaceId={workspaceId}
          projectId={projectId}
          agent={detail}
        />
      )}
    </section>
  );
}
