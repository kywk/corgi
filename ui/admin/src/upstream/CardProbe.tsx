import { useState } from 'react';
import type { Client } from '../api';
import { t } from '../i18n/upstream';
import { Badge, ErrorNotice } from '../components/feedback';
import { RawJson } from '../details';
import { join } from '../i18n/locale';
import { Labelled } from '../form-controls';
import { authConfig, type AgentPath, type AuthValues } from './auth-fields';
import type { ProbeUpstreamAgentResponse } from './helpers';

function ProbeResult({ result }: { result: ProbeUpstreamAgentResponse }) {
  return (
    <div className="probe-result">
      <Badge tone={result.valid ? 'good' : 'bad'}>{result.valid ? t('probe.ok') : t('probe.failed')}</Badge>
      {result.error && <p>{result.error}</p>}
      {result.interfaces.length > 0 && <p>{t('probe.interfaces', { names: join(result.interfaces) })}</p>}
      {result.extensions.length > 0 && <p>{t('probe.extensions', { names: join(result.extensions) })}</p>}
      {result.valid && <RawJson value={result.agentCard} title={t('probe.card')} />}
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
      <Labelled title={t('cardUrl')} help={t('cardUrl.help')}>
        <input
          type="url"
          value={cardUrl}
          placeholder="https://agent.example/.well-known/agent-card.json"
          onChange={(e) => onCardUrl(e.target.value)}
        />
      </Labelled>
      <button type="button" disabled={busy || !cardUrl.trim()} onClick={probe}>
        {busy ? t('probe.testing') : t('probe.test')}
      </button>
      <div aria-live="polite">
        {error !== undefined && <ErrorNotice error={error} />}
        {result && <ProbeResult result={result} />}
      </div>
    </div>
  );
}
