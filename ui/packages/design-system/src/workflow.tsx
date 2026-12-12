import type { ReactNode } from 'react';
import { Button, StatusBadge } from './primitives.js';
import type { BadgeTone } from './primitives.js';

export function Status({ label, tone, detail }: {
  label: string; tone?: BadgeTone; detail?: ReactNode;
}) {
  return <span className="ag-status" role="status" aria-atomic="true">
    <StatusBadge tone={tone}>{label}</StatusBadge>
    {detail}
  </span>;
}

export interface Step {
  id: string;
  label: string;
  complete: boolean;
  blockedReason?: string;
  onSelect?: () => void;
}

export function Stepper({ steps, current, label = '操作步驟' }: {
  steps: readonly Step[]; current: string; label?: string;
}) {
  const next = steps.find(step => !step.complete && !step.blockedReason && step.onSelect);
  return <div className="ag-stepper">
    <div role="status">已完成 {steps.filter(step => step.complete).length} / {steps.length}
      {next && <span>，下一步「{next.label}」</span>}
    </div>
    <ol aria-label={label}>
      {steps.map((step, index) => {
        const title = `${index + 1}. ${step.label}`;
        return <li key={step.id} aria-current={step.id === current ? 'step' : undefined}>
          {step.onSelect && !step.blockedReason
            ? <Button onClick={step.onSelect}>{title}</Button>
            : <strong>{title}</strong>}
          <span className="ag-hint">{step.blockedReason ? `受阻，${step.blockedReason}`
            : step.complete ? '已完成' : step.id === current ? '進行中' : '待處理'}</span>
        </li>;
      })}
    </ol>
  </div>;
}

export interface Change {
  id: string;
  label: string;
  before: string | number;
  after: string | number;
}

export function ChangeSummary({ target, scope, changes, impact, review }: {
  target: string; scope: string; changes: readonly Change[]; impact: ReactNode; review?: ReactNode;
}) {
  return <section className="ag-changes" aria-label="變更摘要">
    <strong>{target}（{scope}）</strong>
    {changes.length ? <>
      <span>共 {changes.length} 項變更</span>
      <dl>{changes.map(change => <div key={change.id}>
        <dt>{change.label}</dt>
        <dd><span className="ag-hint">變更前</span> {change.before}</dd>
        <dd><span className="ag-hint">變更後</span> <strong>{change.after}</strong></dd>
      </div>)}</dl>
      <div>影響　{impact}</div>
      <div>待覆核　{review ?? '無'}</div>
    </> : <span>沒有變更</span>}
  </section>;
}
