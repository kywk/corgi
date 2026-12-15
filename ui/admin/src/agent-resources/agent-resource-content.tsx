import { Notice, StatusBadge } from '@agent-gateway/ui';
import type { AdminActor } from '../api';
import { DateTime, IdentifierList, ReadFeedback, useAdminRead } from '../components';
import { downloadPackageAttachment } from './agent-resource-package-api';
import type { PackageDownload } from './agent-resource-package-api';
import type { ResourcePackage } from './agent-resource-package';
import { PackageAttachmentDownload } from './agent-resource-package-attachments';
import { describeResourceError, resourceFieldLabel, resourceFields } from './agent-resources-api';
import type { ResourceReview, ResourceSettings } from './agent-resources-api';
import './agent-resource-package.css';

export type ResourceRead<T> = ReturnType<typeof useAdminRead<T>>;

export function ResourceReadFeedback<T>({ read, label }: { read: ResourceRead<T>; label: string }) {
  return <ReadFeedback label={label}
    resource={{ ...read, error: read.failure ? describeResourceError(read.failure) : undefined }} />;
}

export function ResourceActor({ actor }: { actor: AdminActor }) {
  return <><code>{actor.id}</code>{actor.kind === 'human' ? null
    : <span className="ag-hint"> · {actor.kind === 'consumer' ? 'Workspace API Key' : '系統憑證'}</span>}</>;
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

export function PackageContent({ manifest, download }: { manifest: ResourcePackage; download?: PackageDownload }) {
  return <>
    <dl className="resource-facts resource-package-facts">
      <div><dt>宿主類型</dt><dd><code>{manifest.host_type}</code></dd></div>
      <div><dt>套件版本</dt><dd><code>{manifest.version}</code></dd></div>
      <div><dt>入口檔案</dt><dd><code>{manifest.entrypoint}</code></dd></div>
      <div className="resource-digest"><dt>套件 SHA-256</dt><dd><code>{manifest.sha256}</code></dd></div>
    </dl>
    <ul className="resource-package-files" role="list" aria-label="套件附件">
      {(manifest.attachments ?? []).map(attachment => <li className="resource-package-file-action" key={attachment.path}>
        <div>
          <code>{attachment.path}</code>
          <small>{attachment.size_bytes.toLocaleString('zh-TW')} 位元組 · SHA-256</small>
          <code>{attachment.sha256}</code>
        </div>
        {download ? <PackageAttachmentDownload attachment={attachment} download={download} /> : null}
      </li>)}
    </ul>
  </>;
}

function FieldValue({ field, settings }: { field: typeof resourceFields[number]; settings: ResourceSettings }) {
  if (field === 'package') return settings.package
    ? <PackageContent manifest={settings.package} download={settings[downloadPackageAttachment]} />
    : <span className="ag-hint">無套件</span>;
  if (field === 'required_tools') return <IdentifierList values={settings.required_tools} />;
  if (field === 'slug') return <code>{settings.slug}</code>;
  if (field === 'text_body') {
    return <pre className="resource-text">{settings.text_body}</pre>;
  }
  return settings[field] ? <span className="resource-preserve">{settings[field]}</span> : <span className="ag-hint">未填寫</span>;
}

export function ResourceContent({ settings, base, baseLabel, nextLabel }: {
  settings: ResourceSettings;
  base?: ResourceSettings;
  baseLabel?: string;
  nextLabel?: string;
}) {
  const fields = resourceFields.filter(field => field !== 'package' || settings.package || base?.package);
  if (!base) return <dl className="resource-content-fields">
    {settings.description && <div><dt>用途說明</dt><dd className="resource-preserve">{settings.description}</dd></div>}
    <div><dt>本文</dt><dd><FieldValue field="text_body" settings={settings} /></dd></div>
    {settings.required_tools.length > 0 && <div><dt>必要工具</dt><dd><FieldValue field="required_tools" settings={settings} /></dd></div>}
    {settings.package && <div><dt>Skill 套件</dt><dd><FieldValue field="package" settings={settings} /></dd></div>}
  </dl>;
  const changes = fields.filter(field => {
    if (field === 'package') return settings.package?.sha256 !== base.package?.sha256;
    if (field === 'required_tools') return settings.required_tools.length !== base.required_tools.length ||
      settings.required_tools.some((tool, index) => tool !== base.required_tools[index]);
    return settings[field] !== base[field];
  });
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
