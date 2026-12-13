import { useEffect, useId, useRef, useState } from 'react';
import { Button, Field, Notice } from '@agent-gateway/ui';
import { buildResourcePackage, PackageFileError } from './agent-resource-package';
import type { PackageFileRow } from './agent-resource-package';
import { selectedPackageFiles } from './agent-resource-package-api';
import { readPackageHeader, ResourcePackageEditor } from './agent-resource-package-editor';
import { field, idHint, identifier, isIdentifier, TextAreaField, TextField, useAdminAction } from '../components';
import { describeResourceError, resourceKindLabel, resourceNeedsReload } from './agent-resources-api';
import type { ResourceEdit, ResourceKind, ResourceSettings } from './agent-resources-api';

const utf8 = new TextEncoder();
const invalidText = /[\u0000\uD800-\uDFFF]/u;
export const byteSize = (value: string) => utf8.encode(value).length;

export function useResourceOperationKey() {
  const last = useRef<{ payload: string; key: string }>(undefined);
  return (body: unknown) => {
    const payload = JSON.stringify(body);
    if (last.current?.payload === payload) return last.current.key;
    // getRandomValues also works on HTTP deployments running the token console.
    const bytes = crypto.getRandomValues(new Uint8Array(16));
    const key = Array.from(bytes, byte => byte.toString(16).padStart(2, '0')).join('');
    last.current = { payload, key };
    return key;
  };
}

function reportInvalid(form: HTMLFormElement, name: string, message: string) {
  const control = form.elements.namedItem(name);
  if (control instanceof HTMLInputElement || control instanceof HTMLTextAreaElement || control instanceof HTMLSelectElement) {
    control.setCustomValidity(message);
    control.setAttribute('aria-invalid', 'true');
    control.reportValidity();
  }
}

function readSettings(form: HTMLFormElement, existing?: ResourceSettings): ResourceSettings | undefined {
  // FormData converts unpaired surrogates to U+FFFD. Check actual input values before encoding.
  const value = (key: string) => {
    const control = form.elements.namedItem(key);
    return control instanceof HTMLInputElement || control instanceof HTMLTextAreaElement ? control.value : '';
  };
  const slug = value('slug');
  const inputName = value('name');
  const name = existing && inputName === existing.name.replace(/[\r\n]/g, '') ? existing.name : inputName;
  const readText = (key: 'description' | 'text_body') => {
    const input = value(key);
    const original = existing?.[key];
    // The textarea normalizes CR and CRLF on read. Preserve saved bytes when the field is unchanged.
    return original !== undefined && input === original.replace(/\r\n?/g, '\n') ? original : input;
  };
  const description = readText('description');
  const text_body = readText('text_body');
  const required_tools = value('required_tools').split(/[\s,]+/).filter(Boolean);

  if (!/[^\p{White_Space}]/u.test(name) || invalidText.test(name) || byteSize(name) > 256) {
    reportInvalid(form, 'name', '請輸入 1 至 256 個 UTF-8 位元組的名稱，至少包含一個非空白字元。');
  } else if (invalidText.test(description) || byteSize(description) > 2048) {
    reportInvalid(form, 'description', '用途上限為 2,048 個 UTF-8 位元組，請移除無效字元。');
  } else if (!text_body || invalidText.test(text_body) || byteSize(text_body) > 32768) {
    reportInvalid(form, 'text_body', '請輸入 1 至 32,768 個 UTF-8 位元組的正文，並移除無效字元。');
  } else if (required_tools.length > 64 || new Set(required_tools).size !== required_tools.length ||
    required_tools.some(tool => !isIdentifier(tool))) {
    reportInvalid(form, 'required_tools', '請輸入最多 64 個有效且不重複的工具 ID。');
  } else {
    return { slug, name, description, content_format: 'text/plain', text_body, required_tools };
  }
}

export function ResourceReasonField() {
  return <TextField label="變更原因代碼" name="change_reason_code" hint={idHint} required {...identifier} autoCorrect="off" />;
}

export function ResourceEditor({ settings, kind: existingKind, initialField, title, locked, onSave, onCancel, onReload }: {
  settings?: ResourceSettings;
  kind?: ResourceKind;
  initialField?: string;
  title: string;
  locked: boolean;
  onSave: (edit: ResourceEdit, kind: ResourceKind) => Promise<void>;
  onCancel: () => void;
  onReload?: () => void;
}) {
  const titleId = useId();
  const formRef = useRef<HTMLFormElement>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  const [kind, setKind] = useState(existingKind ?? 'harness');
  const [packageRows, setPackageRows] = useState<PackageFileRow[]>(() =>
    settings?.package?.attachments.map((attachment, key) => ({ ...attachment, key })) ?? []);
  const { busy, failure, reset, run } = useAdminAction();
  const needsReload = resourceNeedsReload(failure);
  useEffect(() => {
    const control = initialField && formRef.current?.elements.namedItem(initialField);
    if (control instanceof HTMLElement) control.focus();
    else heading.current?.focus();
  }, [initialField]);
  return <form ref={formRef} method="post" aria-labelledby={titleId} className="ag-stack"
    onInput={event => {
      const control = event.target;
      if (control instanceof HTMLInputElement || control instanceof HTMLTextAreaElement || control instanceof HTMLSelectElement) {
        if (control.validity.customError) {
          control.setCustomValidity('');
          control.removeAttribute('aria-invalid');
        }
      }
      if (failure && !needsReload) reset();
    }}
    onSubmit={event => {
      event.preventDefault();
      if (locked || busy || needsReload && onReload) return;
      const form = event.currentTarget;
      const data = new FormData(form);
      const values = readSettings(form, settings);
      if (!values) return;
      const header = kind === 'skill' && data.has('package') ? readPackageHeader(data, packageRows) : undefined;
      if (header && 'message' in header) {
        reportInvalid(form, header.field, header.message);
        return;
      }
      const edit: ResourceEdit = { settings: values, change_reason_code: field(data, 'change_reason_code') };
      void run(async () => {
        if (header) {
          const { manifest, files } = await buildResourcePackage(header, packageRows, values.text_body, values.required_tools);
          edit.settings.package = manifest;
          edit[selectedPackageFiles] = files;
        }
        await onSave(edit, kind);
      });
    }}>
    <h3 id={titleId} ref={heading} tabIndex={-1}>{title}</h3>
    {failure ? <Notice message={failure instanceof PackageFileError ? failure.message : needsReload && onReload
      ? describeResourceError(failure) + ' 重新載入會捨棄尚未儲存的變更。'
      : describeResourceError(failure)} retry={needsReload ? onReload : undefined} retryLabel="重新載入草稿" /> : null}
    <fieldset className="ag-stack admin-fields" disabled={busy} aria-labelledby={titleId}>
      {!settings ? <Field label="資源類型" required>{control => <select {...control} name="kind" value={kind}
        onChange={event => setKind(event.currentTarget.value === 'skill' ? 'skill' : 'harness')}>
        <option value="harness">{resourceKindLabel.harness}</option>
        <option value="skill">{resourceKindLabel.skill}</option>
      </select>}</Field> : null}
      <div className="resource-editor-fields">
        <TextField label="名稱" name="name" defaultValue={settings?.name} required />
        <TextField label="Slug" name="slug" defaultValue={settings?.slug} required maxLength={128}
          pattern="[a-z0-9][a-z0-9\-]{0,127}" hint="以小寫英文字母或數字開頭，可含連字號。"
          autoCapitalize="none" autoCorrect="off" spellCheck={false} />
      </div>
      <TextAreaField label="用途" name="description" rows={2} defaultValue={settings?.description} />
      <TextAreaField label="純文字正文" name="text_body" rows={8} defaultValue={settings?.text_body}
        hint="最多 32,768 個 UTF-8 位元組。保留空白與換行。" spellCheck={false} required />
      <TextAreaField label="必要工具" name="required_tools" rows={2} defaultValue={settings?.required_tools.join('\n')}
        hint="每行填一個工具 ID，也可用逗號分隔。" spellCheck={false} autoCapitalize="none" autoCorrect="off" />
      {!settings || existingKind === 'skill' ? <ResourcePackageEditor manifest={settings?.package} rows={packageRows}
        setRows={setPackageRows} hidden={kind !== 'skill'} /> : null}
      <ResourceReasonField />
      <div className="ag-actions">
        <Button type="submit" variant="primary" disabled={locked || Boolean(needsReload && onReload)}>
          {busy ? '儲存中…' : settings ? '儲存草稿' : '建立資源與草稿'}
        </Button>
        <Button onClick={onCancel}>取消</Button>
      </div>
    </fieldset>
  </form>;
}
