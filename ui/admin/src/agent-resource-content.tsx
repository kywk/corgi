import { Notice, StatusBadge } from '@agent-gateway/ui';
import type { AdminActor } from './api';
import { DateTime, IdentifierList, ReadFeedback, useAdminRead } from './components';
import { describeResourceError, resourceFieldLabel, resourceFields } from './agent-resources-api';
import type { ResourceReview, ResourceSettings } from './agent-resources-api';

export type ResourceRead<T> = ReturnType<typeof useAdminRead<T>>;

export function ResourceReadFeedback<T>({ read, label }: { read: ResourceRead<T>; label: string }) {
  return <ReadFeedback label={label}
    resource={{ ...read, error: read.failure ? describeResourceError(read.failure) : undefined }} />;
}

export function ResourceActor({ actor }: { actor: AdminActor }) {
  return <><code>{actor.id}</code>{actor.kind === 'human' ? null
    : <span className="ag-hint"> · {actor.kind === 'consumer' ? 'Project Key' : '系統憑證'}</span>}</>;
}

export function ReviewRecord({ review }: { review: ResourceReview }) {
  return <div>
    <dt>覆核</dt>
    <dd className="resource-review-record">
      <StatusBadge tone={review.decision === 'approved' ? 'success' : 'danger'}>
        {review.decision === 'approved' ? '已核准' : '已駁回'}
      </StatusBadge>
      <span><ResourceActor actor={review.actor} /> · <DateTime value={review.at} /></span>
      <span className="ag-hint">
        授權範圍 {review.scope.project_id ? <code>{review.scope.project_id}</code> : '全域'}
        {review.scope.workspace_id ? <>／<code>{review.scope.workspace_id}</code></> : null}
        {' · '}原因 <code>{review.change_reason_code}</code>
      </span>
    </dd>
  </div>;
}

function FieldValue({ field, settings }: { field: typeof resourceFields[number]; settings: ResourceSettings }) {
  if (field === 'required_tools') return <IdentifierList values={settings.required_tools} />;
  if (field === 'slug') return <code>{settings.slug}</code>;
  if (field === 'text_body') {
    const body = <pre className="resource-text">{settings.text_body}</pre>;
    return settings.text_body.length > 512 || settings.text_body.split('\n', 9).length > 8
      ? <details className="admin-details resource-body-disclosure"><summary>檢視正文</summary>{body}</details> : body;
  }
  return settings[field] ? <span className="resource-preserve">{settings[field]}</span> : <span className="ag-hint">未填寫</span>;
}

export function ResourceContent({ settings, base, baseLabel, nextLabel }: {
  settings: ResourceSettings;
  base?: ResourceSettings;
  baseLabel?: string;
  nextLabel?: string;
}) {
  if (!base) return <dl className="resource-content-fields">
    {resourceFields.map(field => <div key={field}>
      <dt>{resourceFieldLabel(field)}</dt><dd><FieldValue field={field} settings={settings} /></dd>
    </div>)}
  </dl>;
  const changes = resourceFields.filter(field => field === 'required_tools'
    ? settings.required_tools.length !== base.required_tools.length || settings.required_tools.some((tool, index) => tool !== base.required_tools[index])
    : settings[field] !== base[field]);
  if (!changes.length) return <p className="ag-hint">這兩版的資源設定相同。</p>;
  return <dl className="resource-content-fields">
    {changes.map(field => <div key={field}>
      <dt>{resourceFieldLabel(field)}</dt>
      <dd className="resource-comparison">
        <div><strong>{baseLabel}</strong><FieldValue field={field} settings={base} /></div>
        <div><strong>{nextLabel}</strong><FieldValue field={field} settings={settings} /></div>
      </dd>
    </div>)}
  </dl>;
}

export function ResourceFailure({ failure, retry, retryLabel }: {
  failure: unknown; retry?: () => void; retryLabel?: string;
}) {
  return failure ? <Notice message={describeResourceError(failure)} retry={retry} retryLabel={retryLabel} /> : null;
}
