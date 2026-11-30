import { StatusBadge } from '@agent-gateway/ui';
import { DateTime, Panel } from '../components';
import { releaseAffectedWorkspaces, releaseReadinessLabel } from './model';
import type { AgentLifecycleFixture, ReleaseDraft } from './model';
import './agent-lifecycle.css';

export type AgentLifecycleSource = { kind: 'live' } | { kind: 'fixture'; data?: AgentLifecycleFixture };

type DisableImpactProps = {
  draft?: ReleaseDraft;
  currentRevision?: number;
  impactRead?: 'loading' | 'failed' | 'preflight-failed';
  recheck?: boolean;
};

export function AgentLifecycle({ source, ...impact }: { source: AgentLifecycleSource } & DisableImpactProps) {
  const fixture = source.kind === 'fixture' ? source.data : undefined;
  const missing = source.kind === 'live' ? '尚未提供' : fixture ? '未設定' : '尚無示範資料';

  return <Panel title="Agent 生命週期" actions={source.kind === 'fixture' ? <StatusBadge dot={false}>示範資料</StatusBadge> : undefined}>
    <div className="agent-lifecycle ag-stack">
      <div>
        <dl className="enterprise-values">
          <div><dt>責任人</dt><dd>{fixture?.owner ?? missing}</dd></div>
          <div><dt>用途</dt><dd>{fixture?.purpose ?? missing}</dd></div>
        </dl>
        {source.kind === 'live' ? <p className="ag-hint">責任人與用途仍待接入身分資料與異動稽核。</p> : null}
      </div>
      <section>
        <h3>停用影響</h3>
        <DisableImpact {...impact} />
      </section>
      <section>
        <h3>測試案例與版本試跑</h3>
        {fixture?.evaluation ? <EvaluationComparison evaluation={fixture.evaluation} /> : <p className="ag-hint">
          {source.kind === 'live' ? '尚未提供。正式管理台尚未開放試跑與結果比較。' : '此 Agent 尚無示範試跑結果。'}
        </p>}
      </section>
    </div>
  </Panel>;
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
