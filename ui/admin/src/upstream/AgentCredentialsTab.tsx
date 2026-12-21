import { useEffect, useState } from 'react';
import { message, type Client } from '../api';
import {
  buildA2AProxySnippet,
  buildMcpConfigSnippet,
  buildSkillSnippet,
  copyToClipboard,
  credentialState,
  gatewayPublicUrl,
  type IssuedUpstreamAgentCredential,
  type UpstreamAgentCredential,
  type UpstreamAgentDetail,
} from './helpers';

const stateLabels: Record<'active' | 'revoked' | 'expired', string> = {
  active: '有效',
  revoked: '已撤銷',
  expired: '已過期',
};

function CopyButton({ text, label = '複製' }: { text: string; label?: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <button
      type="button"
      onClick={async () => {
        if (await copyToClipboard(text)) {
          setCopied(true);
          setTimeout(() => setCopied(false), 2000);
        }
      }}
    >
      {copied ? '已複製' : label}
    </button>
  );
}

export function AgentCredentialsTab({
  client,
  workspaceId,
  projectId,
  agent,
}: {
  client: Client;
  workspaceId: string;
  projectId: string;
  agent: UpstreamAgentDetail;
}) {
  const [items, setItems] = useState<UpstreamAgentCredential[]>();
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [version, setVersion] = useState(0);
  const [preset, setPreset] = useState<'default' | '30d' | '90d' | 'custom'>('default');
  const [customExpiresAt, setCustomExpiresAt] = useState('');
  const [issued, setIssued] = useState<IssuedUpstreamAgentCredential | null>(null);
  const [snippetMode, setSnippetMode] = useState<'mcp' | 'a2a-proxy' | 'skill'>('mcp');

  useEffect(() => {
    const abort = new AbortController();
    setError('');
    client
      .call(
        'listUpstreamAgentCredentials',
        { path: { workspaceId, projectId, agentId: agent.id } },
        abort.signal,
      )
      .then((res) => {
        if (!abort.signal.aborted) setItems(res.items);
      })
      .catch((err) => {
        if (!abort.signal.aborted) setError(message(err));
      });
    return () => abort.abort();
  }, [client, workspaceId, projectId, agent.id, version]);

  function resolveExpiresAt(): string | undefined {
    if (preset === 'default') return undefined;
    if (preset === 'custom') return customExpiresAt.trim() || undefined;
    const days = preset === '30d' ? 30 : 90;
    return new Date(Date.now() + days * 24 * 60 * 60 * 1000).toISOString();
  }

  async function issue() {
    setBusy(true);
    setError('');
    try {
      const expiresAt = resolveExpiresAt();
      const res = await client.call('issueUpstreamAgentCredential', {
        path: { workspaceId, projectId, agentId: agent.id },
        body: expiresAt ? { expiresAt } : {},
      });
      setIssued(res);
      setVersion((v) => v + 1);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }

  async function rotate(credentialId: string) {
    setBusy(true);
    setError('');
    try {
      const res = await client.call('rotateUpstreamAgentCredential', {
        path: { workspaceId, projectId, agentId: agent.id, credentialId },
        body: {},
      });
      setIssued(res);
      setVersion((v) => v + 1);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }

  async function revoke(credentialId: string) {
    setBusy(true);
    setError('');
    try {
      await client.call('revokeUpstreamAgentCredential', {
        path: { workspaceId, projectId, agentId: agent.id, credentialId },
      });
      setVersion((v) => v + 1);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }

  const gatewayUrl = gatewayPublicUrl();
  const activeSnippet =
    snippetMode === 'mcp'
      ? buildMcpConfigSnippet({ gatewayUrl, role: agent.role, name: agent.name, token: issued?.token })
      : snippetMode === 'a2a-proxy'
        ? buildA2AProxySnippet({ gatewayUrl, role: agent.role, name: agent.name, token: issued?.token })
        : buildSkillSnippet(agent.role);

  return (
    <div className="credentials-tab">
      {agent.connectionMode !== 'outbound' && (
        <p className="hint-box">
          此 Agent 目前為直連模式（Direct）。僅外連模式（Outbound）需使用 Agent Token 連入 Gateway。
        </p>
      )}
      {error && <p role="alert">{error}</p>}

      {issued && (
        <div className="token-card" role="status">
          <div className="token-card-head">
            <strong>一次性 Agent Token（憑證 ID：{issued.credential.credentialId}）</strong>
            <div className="inline-actions">
              <CopyButton text={issued.token} label="複製 Token" />
              <button type="button" onClick={() => setIssued(null)}>
                隱藏 Token
              </button>
            </div>
          </div>
          <p>此明文 Token 僅顯示這一次，離開或重新整理後將無法再次檢視，請立即妥善保存。</p>
          <pre className="token-value">{issued.token}</pre>
        </div>
      )}

      <div className="issue-bar">
        <label>
          到期期限
          <select value={preset} onChange={(e) => setPreset(e.target.value as typeof preset)}>
            <option value="default">預設（365 天）</option>
            <option value="30d">30 天</option>
            <option value="90d">90 天</option>
            <option value="custom">自訂 ISO 時間</option>
          </select>
        </label>
        {preset === 'custom' && (
          <label>
            自訂到期時間
            <input
              value={customExpiresAt}
              placeholder="2027-01-01T00:00:00Z"
              onChange={(e) => setCustomExpiresAt(e.target.value)}
            />
          </label>
        )}
        <button type="button" className="primary" disabled={busy} onClick={issue}>
          {busy ? '處理中…' : '核發新憑證'}
        </button>
      </div>

      {items === undefined ? (
        <p>載入憑證清單中…</p>
      ) : !items.length ? (
        <p className="empty">尚未核發任何憑證</p>
      ) : (
        <div className="table">
          <table>
            <thead>
              <tr>
                <th>憑證 ID</th>
                <th>狀態</th>
                <th>建立時間</th>
                <th>到期時間</th>
                <th>撤銷時間</th>
                <th>操作</th>
              </tr>
            </thead>
            <tbody>
              {items.map((cred) => {
                const state = credentialState(cred);
                return (
                  <tr key={cred.credentialId}>
                    <td>
                      <code>{cred.credentialId}</code>
                    </td>
                    <td>
                      <span className={`badge badge-${state === 'active' ? 'online' : 'offline'}`}>
                        {stateLabels[state]}
                      </span>
                    </td>
                    <td>{cred.createdAt}</td>
                    <td>{cred.expiresAt}</td>
                    <td>{cred.revokedAt ?? '—'}</td>
                    <td>
                      {state === 'active' && (
                        <>
                          <button type="button" disabled={busy} onClick={() => rotate(cred.credentialId)}>
                            輪替
                          </button>
                          <button
                            type="button"
                            className="danger"
                            disabled={busy}
                            onClick={() => revoke(cred.credentialId)}
                          >
                            撤銷
                          </button>
                        </>
                      )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}

      <div className="snippet-card">
        <div className="snippet-head">
          <h3>接入設定片段（Corgi Bridge / Skill）</h3>
          <div className="tabs" role="tablist" aria-label="設定片段類型">
            <button
              type="button"
              role="tab"
              aria-selected={snippetMode === 'mcp'}
              onClick={() => setSnippetMode('mcp')}
            >
              corgi-bridge mcp
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={snippetMode === 'a2a-proxy'}
              onClick={() => setSnippetMode('a2a-proxy')}
            >
              corgi-bridge a2a-proxy
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={snippetMode === 'skill'}
              onClick={() => setSnippetMode('skill')}
            >
              SKILL.md
            </button>
          </div>
          <CopyButton text={activeSnippet} label="複製設定" />
        </div>
        <pre>{activeSnippet}</pre>
      </div>
    </div>
  );
}
