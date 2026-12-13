import { useCallback, useState } from 'react';
import { Button, Field } from '@agent-gateway/ui';
import type { AdminRequest, WorkspaceAgentAssignment } from '../api';
import type { PublicationMount, PublicationMounts } from '../workbench/workbench-api';
import type { EffectiveResource } from '../agent-resource-policy/api';
import { readResourceVersions } from '../agent-resources/agent-resource-reads';
import type { InventoryResource } from '../agent-resources/agent-resource-reads';
import { identifier, ReadFeedback, TextAreaField, TextField, useAdminRead } from '../components';
import { mountId, restriction } from './agent-builder';
import type { Scope } from './agent-builder';
import { DropAction } from './agent-builder-drop';

export interface Library {
  request: AdminRequest;
  scope: Scope;
  local: InventoryResource[];
  platform: EffectiveResource[];
}

export function MountFields({ library, members, value, onChange }: {
  library: Library; members: WorkspaceAgentAssignment[]; value?: PublicationMounts;
  onChange: (mounts?: PublicationMounts) => void;
}) {
  const { request, scope, local, platform } = library;
  const { harness, skills = [] } = value ?? {};
  const [selected, setSelected] = useState('');
  const [revision, setRevision] = useState('');
  const project = local.find(item => item.resource_id === selected);
  const policy = platform.find(item => item.resource_id === selected);
  const resource = project ?? policy;
  const versions = useAdminRead(useCallback(signal =>
    readResourceVersions(request, scope, selected, signal), [request, scope, selected]), undefined, !!project);
  const published = !versions.loading && !versions.error && project ? versions.data?.filter(option =>
    option.ref.resource_id === selected && option.status === 'published') : undefined;
  const version = policy && !restriction(policy, members) ? policy.resource_revision :
    published?.find(option => String(option.ref.revision) === revision)?.ref.revision;
  const isHarness = resource?.kind === 'harness';
  const full = skills.length >= 64;
  const conflict = isHarness ? !!harness : full || skills.some(item => mountId(item) === selected);
  const choice = resource && version && !conflict ? `${resource.name} · ${selected} v${version}` : undefined;

  function update(next: PublicationMount | undefined, list: PublicationMount[]) {
    onChange(next || list.length ? { harness: next, skills: list.length ? list : undefined } : undefined);
  }
  function add(kind: 'harness' | 'skill', mount: PublicationMount) {
    if (kind === 'harness' && !harness) update(mount, skills);
    if (kind === 'skill' && !full) update(harness, [...skills, mount]);
  }
  function row(mount: PublicationMount, index: number) {
    const label = index < 0 ? 'Harness' : `Skill ${index + 1}`;
    const id = mountId(mount);
    const source = platform.find(item => item.resource_id === id);
    const origin = source ? '平台' : local.some(item => item.resource_id === id) ? '專案' : '共用';
    const problem = source && mount.ref && (restriction(source, members) ||
      (source.resource_revision !== mount.ref.revision && `政策指定 v${source.resource_revision}`));
    function replace(next?: PublicationMount) {
      if (index < 0) update(next, skills);
      else update(harness, next ? skills.map((item, i) => i === index ? next : item) : skills.filter((_, i) => i !== index));
    }
    const manual = mount.private;
    return <div key={index} className="ag-stack">
      <div className="builder-mount">
        <span>{label} · {mount.ref ? `${origin} · ${id} v${mount.ref.revision}` : '專屬內容'}</span>
        {problem && <strong>{problem}</strong>}
        <Button compact onClick={() => replace()}>移除 {label}</Button>
      </div>
      {manual && <>
        <div className="admin-filter-bar">
          <TextField label="專屬資源 ID" required {...identifier} value={manual.manual_id}
            onChange={event => replace({ private: { ...manual, manual_id: event.target.value } })} />
          <TextField label="專屬資源名稱" required maxLength={256} value={manual.name}
            onChange={event => replace({ private: { ...manual, name: event.target.value } })} />
        </div>
        <TextAreaField label="專屬資源本文" required rows={4} value={manual.text_body}
          onChange={event => replace({ private: { ...manual, text_body: event.target.value } })} />
        <TextField label="必要工具 ID" hint="以逗號分隔。掛載不會擴大工具權限。" value={manual.required_tools?.join(',') ?? ''}
          onChange={event => replace({ private: { ...manual, required_tools: event.target.value.split(',') } })} />
      </>}
    </div>;
  }
  return <section className="ag-stack" aria-label="Harness 與 Skill 掛載">
    {harness && row(harness, -1)}
    {skills.map(row)}
    <div className="admin-filter-bar">
      <Field label="掛載資源">{control => <select {...control} value={resource ? selected : ''}
        onChange={event => { setSelected(event.target.value); setRevision(''); }}>
        <option value="">選擇 Harness 或 Skill</option>
        <optgroup label="專案資源庫">{local.map(item => <option key={item.resource_id} value={item.resource_id}>
          {item.kind} · {item.name} · {item.resource_id}
        </option>)}</optgroup>
        <optgroup label="平台政策">{platform.map(item => {
          const reason = restriction(item, members);
          return <option key={item.resource_id} value={item.resource_id} disabled={!!reason}>
            {item.kind} · {item.name} · {item.resource_id} v{item.resource_revision} {reason}
          </option>;
        })}</optgroup>
      </select>}</Field>
      {project && <Field label="固定版本">{control => <select {...control} value={revision}
        onChange={event => setRevision(event.target.value)}>
        <option value="">{published?.length === 0 ? '無可用的已發布版本' : '選擇版本'}</option>
        {published?.map(item => <option key={item.ref.revision} value={item.ref.revision}>{item.name} v{item.ref.revision}</option>)}
      </select>}</Field>}
    </div>
    <ReadFeedback resource={versions} label="資源版本" />
    {resource && conflict && <p className="ag-hint">{isHarness ? '請先移除原 Harness。' : full ? '已達 64 個 Skill。' : '此 Skill 已掛載，請先移除原版本。'}</p>}
    <DropAction label="掛載固定版本" choice={choice} onApply={() => {
      if (choice && resource && version) add(resource.kind, { ref: { resource_id: selected, revision: version } });
    }} />
    <div className="ag-actions">{(['harness', 'skill'] as const).map(kind =>
      <Button key={kind} compact disabled={kind === 'harness' ? !!harness : full} onClick={() =>
        add(kind, { private: { manual_id: '', name: '', text_body: '', required_tools: [] } })}>
        加入專屬 {kind === 'harness' ? 'Harness' : 'Skill'}
      </Button>)}</div>
  </section>;
}
