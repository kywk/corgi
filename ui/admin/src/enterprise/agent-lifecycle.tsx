import type { ReactNode } from 'react';
import { Button, StatusBadge } from '@agent-gateway/ui';
import type { AgentLifecycleSettings } from '../api';
import { DateTime, Panel } from '../components';
import { releaseAffectedWorkspaces, releaseReadinessLabel } from './model';
import type { AgentLifecycleFixture, ReleaseDraft } from './model';
import './agent-lifecycle.css';

export type AgentLifecycleSource = { kind: 'fixture'; data?: AgentLifecycleFixture } | { kind: 'live'; read: LifecycleRead };

export const lifecycleFieldLabels: Readonly<Record<string, string>> = {
  'lifecycle.owner_actor_id': '責任人',
  'lifecycle.purpose': '用途',
};

type LifecycleRead =
  | { state: 'ready'; data: Partial<AgentLifecycleSettings>; revision?: number }
  | { state: 'loading' | 'unavailable' | 'denied' }
  | { state: 'failed'; retry: () => void };

type DisableImpactProps = {
  draft?: ReleaseDraft;
  currentRevision?: number;
  impactRead?: 'loading' | 'failed' | 'preflight-failed';
  recheck?: boolean;
};

export function AgentLifecycle({ source, evaluation, ...impact }: { source: AgentLifecycleSource; evaluation?: ReactNode } & DisableImpactProps) {
  const fixture = source.kind === 'fixture' ? source.data : undefined;

  return <Panel title="Agent 生命週期" actions={source.kind === 'fixture' ? <StatusBadge dot={false}>示範資料</StatusBadge> : undefined}>
    <div className="agent-lifecycle ag-stack">
      <section>
        <h3>責任人與用途</h3>
        {source.kind === 'live' ? <LifecycleReadout read={source.read} /> : fixture
          ? <LifecycleValues data={{ owner_actor_id: fixture.owner, purpose: fixture.purpose }} />
          : <p className="ag-hint">尚無示範資料。</p>}
      </section>
      <section>
        <h3>停用影響</h3>
        <DisableImpact {...impact} />
      </section>
      <section>
        <h3>測試案例與版本試跑</h3>
        {source.kind === 'live' ? evaluation ?? <p className="ag-hint">返回 Agent 設定即可查閱測試案例與試跑。</p>
          : fixture?.evaluation ? <EvaluationComparison evaluation={fixture.evaluation} />
          : <p className="ag-hint">此 Agent 尚無示範試跑結果。</p>}
      </section>
    </div>
  </Panel>;
}

function LifecycleReadout({ read }: { read: LifecycleRead }) {
  switch (read.state) {
    case 'ready': return <>
      {read.revision ? <p className="ag-hint">生效版本 {read.revision}</p> : null}
      <LifecycleValues data={read.data} />
    </>;
    case 'loading': return <p className="ag-hint" role="status">正在讀取責任人與用途…</p>;
    case 'denied': return <p className="ag-hint">目前身分無權讀取責任人與用途。</p>;
    case 'unavailable': return <p className="ag-hint">Gateway 尚未提供責任人與用途。</p>;
    case 'failed': return <div className="ag-stack">
      <p role="alert">無法讀取責任人與用途。</p>
      <div><Button compact onClick={read.retry}>重試讀取責任人與用途</Button></div>
    </div>;
  }
}

export function LifecycleValues({ data }: { data: Partial<AgentLifecycleSettings> }) {
  const { owner_actor_id: owner, purpose } = data;
  return <dl className="enterprise-values">
    <div><dt>責任人</dt><dd>{owner != null ? <code>{owner}</code> : owner === null ? '未設定' : '未回報'}</dd></div>
    <div><dt>用途</dt><dd className="agent-lifecycle-purpose">{purpose === undefined ? '未回報' : purpose ?? '未設定'}</dd></div>
  </dl>;
}

function DisableImpact({ draft, currentRevision, impactRead, recheck }: DisableImpactProps) {
  if (impactRead === 'failed') return <p className="ag-hint">無法讀取停用影響。請重試草稿或發布歷程的讀取。</p>;
  if (impactRead === 'preflight-failed') return <p className="ag-hint">停用預檢未完成。請確認發布狀態後重新執行預檢差異。</p>;
  if (impactRead === 'loading') return <p className="ag-hint">正在讀取草稿與發布版本…</p>;

  const proof = draft?.preflight;
  if (!draft || draft.state === 'published' || !proof ||
      !proof.changes?.some(change => change.field === 'enabled' && change.before === true && change.after === false)) {
    return <p className="ag-hint">請在停用草稿執行「預檢差異」，以查看受影響的 Workspace。</p>;
  }
  if (currentRevision == null) return <p className="ag-hint">目前生效版本未知，無法確認停用預檢是否仍適用。</p>;
  if (proof.base_revision !== currentRevision) {
    return <p className="ag-hint">草稿基準已過期。更新基準後，請重新執行預檢差異。</p>;
  }
  if (recheck || proof.draft_id !== draft.draft_id || proof.draft_version !== draft.draft_version || proof.base_revision !== draft.base_revision) {
    return <p className="ag-hint">停用預檢已過期。請重新執行預檢差異。</p>;
  }

  const affected = releaseAffectedWorkspaces(proof.affected_workspaces);
  const checks = new Map(proof.workspace_checks?.map(check => [`${check.project_id}/${check.workspace_id}`, check] as const));

  return <>
    <p className="ag-hint">發布預檢 · 基準版本 {proof.base_revision} · 草稿第 {proof.draft_version} 版
      {proof.at ? <> · <DateTime value={proof.at} /></> : null}
    </p>
    {affected === undefined ? <p>預檢未完整回報受影響的 Workspace，影響範圍未知。</p>
      : affected.length === 0 ? <p>本次預檢未列出受影響的 Workspace。</p>
      : <>
        <p>本次預檢列出 <strong>{affected.length}</strong> 個受影響的 Workspace。</p>
        <details className="admin-details">
          <summary>檢視受影響的 Workspace</summary>
          <ul className="enterprise-events">{affected.map(scope => {
            const key = `${scope.project_id}/${scope.workspace_id}` as const;
            const check = checks.get(key);
            const reasons = [check?.before?.reason_code && `目前 ${releaseReadinessLabel(check.before.reason_code)}`,
              check?.after?.reason_code && `停用後 ${releaseReadinessLabel(check.after.reason_code)}`].filter(Boolean);
            return <li key={key}>
              <code>{key}</code>
              {reasons.length ? <p>{reasons.join(' · ')}</p>
                : <p className="ag-hint">此 Workspace 未回報檢查結果。</p>}
            </li>;
          })}</ul>
        </details>
      </>}
  </>;
}

function EvaluationComparison({ evaluation }: { evaluation: NonNullable<AgentLifecycleFixture['evaluation']> }) {
  return <>
    <p className="ag-hint">唯讀樣稿 · 以相同案例比較兩個版本</p>
    <ul className="agent-lifecycle-cases enterprise-events">{evaluation.cases.map(test => <li key={test.id}>
      <h4>{test.title}</h4>
      <p className="ag-hint">{test.expectation}</p>
      <dl className="agent-lifecycle-comparison enterprise-values">
        {([['基準版本', evaluation.baselineRevision, test.baseline], ['比較版本', evaluation.candidateRevision, test.candidate]] as const)
          .map(([label, revision, result]) => <div key={label}>
            <dt>{label} {revision}</dt>
            <dd><StatusBadge tone={result.passed ? 'success' : 'danger'}>{result.passed ? '通過' : '未通過'}</StatusBadge></dd>
            <dd>{result.summary}</dd>
          </div>)}
      </dl>
    </li>)}</ul>
    <div><strong>預估影響</strong><p>{evaluation.estimatedImpact}</p></div>
  </>;
}
