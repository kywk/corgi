import { useState } from 'react';
import { outcomes } from './format';
import { presets } from './period';
import type { Query, Scope } from './types';
export const groups: Query = {
  agent: '上游 Agent',
  target: '發布目標',
  group: '代理群組',
  agentVersion: 'Agent 版本',
  skillVersion: 'Skill 版本',
  harnessVersion: 'Harness 版本',
};
const filters: Query = {
  groupId: '群組',
  type: '類型',
  sourceProjectId: '發布來源專案',
  target: '發布目標',
  agentId: '上游 Agent',
  agentVersion: 'Agent 版本',
  skillVersion: 'Skill 版本',
  harnessVersion: 'Harness 版本',
};
export function reportScope(usage: boolean, scope: Scope, values: Query) {
  // 明確選擇只對當時的工作區與專案有效。
  const sourceOption = usage && scope.workspaceId && scope.projectId
    ? JSON.stringify([scope.workspaceId, scope.projectId])
    : '';
  const shared = !!sourceOption && values.usageScope === sourceOption;
  const filters: Query = { ...values, ...scope };
  if (shared) {
    filters.sourceProjectId = scope.projectId;
    delete filters.projectId;
  }
  return { sourceOption, shared, filters };
}

type Props = {
  values: Query;
  apply: (v: Query) => void;
  mode: string;
  zone: string;
  sourceOption: string;
  shared: boolean;
};
export function Filters({ values, apply, mode, zone, sourceOption, shared: applied }: Props) {
  const [shared, setShared] = useState(applied);
  const [period, setPeriod] = useState(values.period || 'recent');
  const [attempt, setAttempt] = useState(values.unit === 'attempt');
  const history = mode === 'task-history',
    live = mode === 'monitor-live',
    overview = mode === 'overview';
  const fields = history ? { taskId: '任務 ID', attemptId: '嘗試 ID', reason: '原因', ...filters } : filters;
  const choices = (items: Query) =>
    Object.entries(items).map(([key, name]) => (
      <option value={key} key={key}>
        {name}
      </option>
    ));
  return (
    <form
      className="mon-line mon-query"
      onSubmit={(event) => {
        event.preventDefault();
        const form = new FormData(event.currentTarget);
        const next: Query = {};
        for (const [key, value] of form) if (String(value).trim()) next[key] = String(value).trim();
        apply(next);
      }}
    >
      {sourceOption && (
        <label>
          分析範圍
          <select name="usageScope" value={shared ? sourceOption : ''} onChange={(e) => setShared(!!e.target.value)}>
            <option value="">本案</option>
            <option value={sourceOption}>同發布來源的已授權專案</option>
          </select>
        </label>
      )}
      {mode === 'agent-performance' && (
        <label>
          比較對象
          <select name="groupBy" defaultValue={values.groupBy}>
            {choices(groups)}
          </select>
        </label>
      )}
      {!live && (
        <>
          <label>
            期間（{zone}）
            <select name="period" value={period} onChange={(e) => setPeriod(e.target.value)}>
              {choices(presets)}
            </select>
          </label>
          {period === 'custom' && (
            <>
              <label>
                起日
                <input
                  required
                  type="date"
                  name="start"
                  defaultValue={values.start}
                  onChange={(e) => {
                    const end = e.target.form!.elements.namedItem('end') as HTMLInputElement;
                    end.min = e.target.value;
                  }}
                />
              </label>
              <label>
                迄日（含）
                <input required type="date" name="end" min={values.start} defaultValue={values.end} />
              </label>
            </>
          )}
          {!history && (
            <>
              <label>
                粒度
                <select name="granularity" defaultValue={values.granularity || 'hour'}>
                  {choices({ minute: '分鐘', hour: '小時', day: '每日' })}
                </select>
              </label>
              <label className="mon-check">
                <input name="compare" type="checkbox" value="yes" defaultChecked={values.compare === 'yes'} />
                比較前期
              </label>
            </>
          )}
        </>
      )}
      {history && (
        <>
          <label>
            單位
            <select
              name="unit"
              value={attempt ? 'attempt' : 'task'}
              onChange={(e) => setAttempt(e.target.value === 'attempt')}
            >
              {choices({ task: '任務', attempt: '嘗試' })}
            </select>
          </label>
          <label>
            時間依據
            <select name="timeBasis" key={String(attempt)} defaultValue={values.timeBasis}>
              {choices(
                attempt ? { dispatchedAt: '派工', endedAt: '嘗試結束' } : { acceptedAt: '受理', completedAt: '完成' },
              )}
            </select>
          </label>
          <label>
            結果
            <select name="outcome" defaultValue={values.outcome}>
              {choices({ '': '全部', ...outcomes })}
            </select>
          </label>
        </>
      )}
      {!overview && (
        <details open={Object.keys(fields).some((k) => values[k])}>
          <summary>篩選條件</summary>
          <div className="mon-line">
            {Object.entries(fields).filter(([key]) => !shared || key !== 'sourceProjectId').map(([name, title]) => (
              <label key={name}>
                {title}
                <input type="search" name={name} defaultValue={values[name]} />
              </label>
            ))}
          </div>
        </details>
      )}
      <button className="primary">套用查詢</button>
      <button type="button" onClick={() => apply({})}>
        清除條件
      </button>
    </form>
  );
}
