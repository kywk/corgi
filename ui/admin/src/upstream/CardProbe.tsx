import { useState } from 'react';
import type { Client } from '../api';
import { Badge, ErrorNotice } from '../components/feedback';
import { RawJson } from '../details';
import { Labelled } from '../form-controls';
import { authConfig, type AgentPath, type AuthValues } from './auth-fields';
import type { ProbeUpstreamAgentResponse } from './helpers';

function ProbeResult({ result }: { result: ProbeUpstreamAgentResponse }) {
  return (
    <div className="probe-result">
      <Badge tone={result.valid ? 'good' : 'bad'}>{result.valid ? '連線成功' : '連線失敗'}</Badge>
      {result.error && <p>{result.error}</p>}
      {result.interfaces.length > 0 && <p>支援介面：{result.interfaces.join('、')}</p>}
      {result.extensions.length > 0 && <p>擴充功能：{result.extensions.join('、')}</p>}
      {result.valid && <RawJson value={result.agentCard} title="Agent Card 內容" />}
    </div>
  );
}

/** 向上游讀取 AgentCard，確認網址與認證可用後再儲存。 */
export function CardProbe({
  client,
  path,
  auth,
  credential,
  cardUrl,
  onCardUrl,
  onResult,
}: {
  client: Client;
  path: AgentPath;
  auth: AuthValues;
  credential: string;
  cardUrl: string;
  onCardUrl: (value: string) => void;
  onResult: (result: ProbeUpstreamAgentResponse) => void;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const [result, setResult] = useState<ProbeUpstreamAgentResponse>();

  async function probe() {
    setBusy(true);
    setError(undefined);
    setResult(undefined);
    try {
      const body = { cardUrl: cardUrl.trim(), authType: auth.authType, authConfig: authConfig(auth), credential: credential.trim() || undefined };
      const found = await client.call('probeUpstreamAgentCard', { path, body });
      setResult(found);
      onResult(found);
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="probe">
      <Labelled title="Agent Card 網址" help="測試連線會讀取這份 Card，並帶入端點網址。">
        <input
          type="url"
          value={cardUrl}
          placeholder="https://agent.example/.well-known/agent-card.json"
          onChange={(e) => onCardUrl(e.target.value)}
        />
      </Labelled>
      <button type="button" disabled={busy || !cardUrl.trim()} onClick={probe}>
        {busy ? '測試中…' : '測試連線'}
      </button>
      <div aria-live="polite">
        {error !== undefined && <ErrorNotice error={error} />}
        {result && <ProbeResult result={result} />}
      </div>
    </div>
  );
}
