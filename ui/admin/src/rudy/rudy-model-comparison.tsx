import { useState } from 'react';
import { Field, StatusBadge } from '@agent-gateway/ui';
import { Panel } from '../components';
import { adminHref } from '../routes';
import type { RudyGatewayDraft, RudyVerification } from './rudy-gateway-api';

export function RudyModelComparison({ draft, records, selectedModel }: {
  draft: RudyGatewayDraft; records: RudyVerification[]; selectedModel?: string;
}) {
  const models = [...new Set([...draft.models, ...records.map(work => work.model_id)])];
  const [selection, setSelection] = useState('');
  if (!models.length) return null;
  const model = selectedModel || (models.includes(selection) ? selection : models[0]);
  return <Panel title="模型版本比較">
    <div className="ag-stack">
      {!selectedModel ? <Field label="比較模型">{control => <select {...control} value={model}
        onChange={event => setSelection(event.currentTarget.value)}>
        {models.map(id => <option value={id} key={id}>{id}</option>)}
      </select>}</Field> : null}
      <ModelEvidence key={model} draft={draft} records={records.filter(work => work.model_id === model)} />
    </div>
  </Panel>;
}

function ModelEvidence({ draft, records }: { draft: RudyGatewayDraft; records: RudyVerification[] }) {
  const [baselineID, setBaselineID] = useState('');
  const candidate = records.find(work => work.connection_version === draft.connection_version && work.provider_id === draft.provider_id);
  const history = records.filter(work => work.id !== candidate?.id);
  const baseline = history.find(work => work.id === baselineID) ??
    history.find(work => work.connection_version !== draft.connection_version) ?? history[0];
  return <>
    {history.length > 1 ? <Field label="比較基準紀錄">{control => <select {...control} value={baseline?.id ?? ''}
      onChange={event => setBaselineID(event.currentTarget.value)}>
      {history.map(work => <option value={work.id} key={work.id}>連線 v{work.connection_version} · {work.id}</option>)}
    </select>}</Field> : null}
    <div className="rudy-fields">
      <ModelVersion title="基準實測" work={baseline} />
      <ModelVersion title={`目前連線 v${draft.connection_version}`} work={candidate} />
    </div>
    {baseline && baseline.connection_version !== draft.connection_version ? <p className="ag-hint">
      端點、Provider 或憑證已變更。請選擇需要確認的模型重新實測。
    </p> : null}
  </>;
}

function ModelVersion({ title, work }: { title: string; work?: RudyVerification }) {
  return <section>
    <h3>{title}</h3>
    <StatusBadge tone={work?.status === 'succeeded' ? 'success' : work?.status === 'failed' ? 'danger' : 'neutral'}>
      {work?.status === 'succeeded' ? '通過' : work?.status === 'failed' ? '失敗' : work?.status === 'running' ? '待確認' : '尚未驗證'}
    </StatusBadge>
    {work ? <dl className="rudy-facts">
      <div><dt>草稿／連線版本</dt><dd>v{work.draft_version} ／ v{work.connection_version}</dd></div>
      <div><dt>模型</dt><dd><code>{work.provider_id} / {work.model_id}</code></dd></div>
      <div><dt>用量</dt><dd>{work.usage_status === 'measured' ? `${work.input_tokens} 輸入／${work.output_tokens} 輸出 Token`
        : work.usage_status === 'not_sent' ? '未送出' : '待確認'}</dd></div>
      <div><dt>實測工作</dt><dd><a href={adminHref('rudy', { id: work.id })}>{work.id}</a></dd></div>
    </dl> : null}
  </section>;
}
