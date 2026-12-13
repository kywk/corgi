import { useCallback, useRef, useState } from 'react';
import type { ReactNode } from 'react';
import { Button, Field } from '@agent-gateway/ui';
import { refKey } from './agent-resource-config';
import type { AgentResourceRef, ManualAgentSkill } from './agent-resource-config';
import { readResourceInventory, readResourceVersions } from './agent-resource-reads';
import type { ResourceKind, ResourceOption } from './agent-resource-reads';
import { AdminError } from '../api';
import type { AdminRequest, AdminScope } from '../api';
import { identifier, idHint, IdentifierList, ReadFeedback, TextAreaField, TextField, useAdminRead } from '../components';
import './agent-resource-config.css';

const maxEntries = 64;
const availableStatus: Record<ResourceOption['status'], string> = {
  published: '已發布', archived: '已封存', revoked: '已撤銷',
};

export function ResourceDisclosure({ label, children }: { label: string; children: ReactNode }) {
  const [activated, setActivated] = useState(false);
  return <details className="admin-details resource-config-disclosure"
    onToggle={event => { if (event.currentTarget.open) setActivated(true); }}
    onInvalid={event => { event.currentTarget.open = true; }}>
    <summary>{label}</summary>
    {activated ? <div className="ag-stack">{children}</div> : null}
  </details>;
}

export function ReferenceIdentity({ reference, option }: { reference: AgentResourceRef; option?: ResourceOption }) {
  return <>
    {option?.name || <code>{reference.resource_id}</code>} · 版本 {reference.revision}
    {option && option.status !== 'published' ? ` · ${availableStatus[option.status]}` : null}
  </>;
}

export function ReferenceValues({ value, options = [] }: { value: AgentResourceRef[]; options?: ResourceOption[] }) {
  const metadata = new Map(options.map(option => [refKey(option.ref), option]));
  return value.length ? <ol className="resource-config-list">{value.map((reference, index) =>
    <li key={`${refKey(reference)}-${index}`}><ReferenceIdentity reference={reference} option={metadata.get(refKey(reference))} /></li>)}</ol> : '無';
}

function OrderActions({ label, index, count, onMove, onRemove }: {
  label: string; index: number; count: number; onMove: (offset: number) => void; onRemove: () => void;
}) {
  return <div className="ag-actions">
    {count > 1 ? <>
      <Button compact aria-disabled={index === 0} aria-label={`上移 ${label}`}
        onClick={() => { if (index > 0) onMove(-1); }}>上移</Button>
      <Button compact aria-disabled={index === count - 1} aria-label={`下移 ${label}`}
        onClick={() => { if (index < count - 1) onMove(1); }}>下移</Button>
    </> : null}
    <Button compact aria-label={`移除 ${label}`} onClick={onRemove}>移除</Button>
  </div>;
}

function moveItem<T>(values: T[], index: number, offset: number) {
  const reordered = [...values];
  [reordered[index], reordered[index + offset]] = [reordered[index + offset], reordered[index]];
  return reordered;
}

type AddReference = (reference: AgentResourceRef, option?: ResourceOption) => void;

export function ReferenceField({ label, value, options = [], onChange, children }: {
  label: string; value: AgentResourceRef[]; options?: ResourceOption[]; onChange: (value: AgentResourceRef[]) => void;
  children: (add: AddReference) => ReactNode;
}) {
  const [selectedMetadata, setSelectedMetadata] = useState<Record<string, ResourceOption>>({});
  const metadata = new Map(options.map(option => [refKey(option.ref), option]));
  const seen = new Set<string>();
  function add(reference: AgentResourceRef, option?: ResourceOption) {
    const key = refKey(reference);
    if (value.length >= maxEntries || value.some(item => refKey(item) === key)) return;
    if (option) setSelectedMetadata(previous => ({ ...previous, [key]: option }));
    onChange([...value, reference]);
  }
  return <fieldset className="admin-policy-side ag-stack">
    <legend>{label}</legend>
    {value.length ? <ol className="resource-config-list">{value.map((reference, index) => {
      const key = refKey(reference);
      const rowKey = seen.has(key) ? `${key}-${index}` : key;
      seen.add(key);
      return <li key={rowKey} className="resource-config-item">
        <ReferenceIdentity reference={reference} option={metadata.get(key) ?? selectedMetadata[key]} />
        <OrderActions label={`${label} ${reference.resource_id} 版本 ${reference.revision}`} index={index} count={value.length}
          onMove={offset => onChange(moveItem(value, index, offset))} onRemove={() => onChange(value.filter((_, i) => i !== index))} />
      </li>;
    })}</ol> : <p className="ag-hint">尚無引用。</p>}
    {value.length < maxEntries ? children(add) : <p className="ag-hint">已達 64 筆引用上限。</p>}
  </fieldset>;
}

export function ReferenceOptionPicker({ label, options, value, onAdd }: {
  label: string; options: ResourceOption[]; value: AgentResourceRef[]; onAdd: AddReference;
}) {
  const [key, setKey] = useState('');
  const selected = new Set(value.map(refKey));
  const available = options.filter(option => option.status === 'published' && !selected.has(refKey(option.ref)));
  const choice = available.find(option => refKey(option.ref) === key);
  if (!available.length) return <p className="ag-hint">{label}目前沒有可加入的版本。</p>;
  return <div className="ag-stack resource-config-picker">
    <Field label={label}>{control => <select {...control} name={`${control.id}-version`} value={choice ? key : ''}
      onChange={event => setKey(event.currentTarget.value)}>
      <option value="">選擇固定版本</option>
      {available.map(({ ref, name }) => <option key={refKey(ref)} value={refKey(ref)}>
        {name}{available.some(other => other.name === name && other.ref.resource_id !== ref.resource_id) ? " · " + ref.resource_id : ""} · 版本 {ref.revision}
      </option>)}
    </select>}</Field>
    <Button compact disabled={!choice} aria-label={`加入 ${label}`} onClick={() => {
      if (choice) onAdd(choice.ref, choice);
      setKey('');
    }}>加入</Button>
  </div>;
}

export function useResourceInventory(request?: AdminRequest, scope?: Required<AdminScope>, enabled = true) {
  const read = useCallback((signal: AbortSignal) => readResourceInventory(request!, scope, signal), [request, scope]);
  return useAdminRead(read, undefined, Boolean(request && enabled));
}

export function InventoryReferencePicker({ request, scope, inventory, kind, label, value, onAdd, eligible }: {
  request: AdminRequest; scope?: Required<AdminScope>; inventory: ReturnType<typeof useResourceInventory>;
  kind: ResourceKind; label: string; value: AgentResourceRef[]; onAdd: AddReference;
  eligible?: AgentResourceRef[];
}) {
  const [id, setId] = useState('');
  const eligibleResources = eligible ? new Set(eligible.map(ref => ref.resource_id)) : undefined;
  const resources = inventory.data?.filter(resource => resource.kind === kind && resource.status === 'active' &&
    resource.latest_revision > 0 && (!eligibleResources || eligibleResources.has(resource.resource_id)));
  const selected = Boolean(resources?.some(resource => resource.resource_id === id));
  const read = useCallback((signal: AbortSignal) => readResourceVersions(request, scope, id, signal), [request, scope, id]);
  const versions = useAdminRead(read, undefined, selected && !inventory.error);
  const failure = inventory.failure;

  if (scope && failure instanceof AdminError && [403, 404].includes(failure.status)) {
    return <ProjectReferenceEntry label={label} value={value} onAdd={onAdd} />;
  }
  if (inventory.error || !resources) return <ReadFeedback resource={inventory} label={`${label}資源庫`} />;
  if (!resources.length) return <p className="ag-hint">{label}資源庫目前沒有可加入的已發布資源。</p>;
  const eligibleVersions = eligible ? new Set(eligible.map(refKey)) : undefined;
  const options = eligibleVersions ? versions.data?.filter(option => eligibleVersions.has(refKey(option.ref))) : versions.data;
  return <div className="ag-stack resource-config-picker">
    <Field label={`${label}資源`}>{control => <select {...control} name={`${control.id}-resource`} value={selected ? id : ''}
      onChange={event => setId(event.currentTarget.value)}>
      <option value="">從資源庫選擇</option>
      {resources.map(resource => <option key={resource.resource_id} value={resource.resource_id}>
        {resource.name}{resources.some(other => other.name === resource.name && other.resource_id !== resource.resource_id) ? " · " + resource.resource_id : ""}
      </option>)}
    </select>}</Field>
    <ReadFeedback resource={versions} label="已發布版本" />
    {options && !versions.error ? <ReferenceOptionPicker key={id} label={`${label}版本`}
      options={options} value={value} onAdd={onAdd} /> : null}
  </div>;
}

function ProjectReferenceEntry({ label, value, onAdd }: { label: string; value: AgentResourceRef[]; onAdd: AddReference }) {
  const [id, setId] = useState('');
  const [revision, setRevision] = useState('');
  const reference = { resource_id: id, revision: Number(revision) };
  const validId = new RegExp(`^${identifier.pattern}$`).test(id);
  const available = validId && /^[1-9][0-9]*$/.test(revision) && Number.isSafeInteger(reference.revision) &&
    !value.some(ref => refKey(ref) === refKey(reference));
  return <div className="ag-stack resource-config-picker">
    <p className="ag-hint">目前無法瀏覽 Project 資源庫。可填入已知的固定引用，再用 Gateway 預覽確認。</p>
    <TextField label={`${label} ID`} value={id} onChange={event => setId(event.currentTarget.value)} maxLength={128}
      autoCapitalize="none" spellCheck={false} />
    <TextField label={`${label}版號`} value={revision} inputMode="numeric" onChange={event => setRevision(event.currentTarget.value)} />
    <Button compact disabled={!available} aria-label={`加入 ${label}引用`} onClick={() => {
      onAdd(reference);
      setId('');
      setRevision('');
    }}>加入</Button>
  </div>;
}

export function ManualSkillValues({ value }: { value: ManualAgentSkill[] }) {
  return value.length ? <ol className="resource-config-list">{value.map(skill => <li key={skill.manual_id}>
    <details className="admin-details resource-config-disclosure">
      <summary>{skill.name}</summary>
      <p className="agent-inspector-instructions">{skill.text_body}</p>
      {skill.required_tools.length ? <div>必要工具 <IdentifierList values={skill.required_tools} /></div> : null}
    </details>
  </li>)}</ol> : '無';
}

export function ManualSkillsField({ value, onChange }: { value: ManualAgentSkill[]; onChange: (value: ManualAgentSkill[]) => void }) {
  const [keys, setKeys] = useState(() => value.map((_, index) => index));
  const [newKey, setNewKey] = useState<number>();
  const next = useRef(value.length);
  return <fieldset className="admin-policy-side ag-stack">
    <legend>手寫 Skill</legend>
    {value.length ? <ol className="resource-config-list">{value.map((skill, index) => <li key={keys[index]} className="resource-config-item">
      <ManualSkillFields skill={skill} position={index + 1} autoFocus={keys[index] === newKey} onChange={updated => onChange(
        value.map((item, i) => i === index ? updated : item),
      )} />
      <OrderActions label={`手寫 Skill ${index + 1}`} index={index} count={value.length}
        onMove={offset => { setKeys(moveItem(keys, index, offset)); onChange(moveItem(value, index, offset)); }}
        onRemove={() => { setKeys(keys.filter((_, i) => i !== index)); onChange(value.filter((_, i) => i !== index)); }} />
    </li>)}</ol> : null}
    <div><Button compact disabled={value.length >= maxEntries} onClick={() => {
      const key = next.current++;
      setKeys([...keys, key]);
      setNewKey(key);
      onChange([...value, { manual_id: '', name: '', text_body: '', required_tools: [] }]);
    }}>新增手寫 Skill</Button></div>
  </fieldset>;
}

function ManualSkillFields({ skill, position, autoFocus, onChange }: {
  skill: ManualAgentSkill; position: number; autoFocus: boolean; onChange: (skill: ManualAgentSkill) => void;
}) {
  const [tools, setTools] = useState(skill.required_tools.join('\n'));
  const [newSkill] = useState(!skill.manual_id);
  return <details className="admin-details resource-config-disclosure" open={newSkill}
    onInvalid={event => { event.currentTarget.open = true; }}>
    <summary>{skill.name || `手寫 Skill ${position}`}</summary>
    <div className="ag-stack">
      <TextField label="手寫 Skill ID" name="manual_id" required {...identifier} autoFocus={autoFocus} hint={idHint} value={skill.manual_id}
        onChange={event => onChange({ ...skill, manual_id: event.currentTarget.value })} />
      <TextField label="名稱" name="manual_name" required maxLength={256} value={skill.name}
        onChange={event => onChange({ ...skill, name: event.currentTarget.value })} />
      <TextAreaField label="正文" name="manual_text" required rows={4} maxLength={32768} hint="最多 32,768 個 UTF-8 位元組。" value={skill.text_body}
        onChange={event => onChange({ ...skill, text_body: event.currentTarget.value })} />
      <TextAreaField label="必要工具" name="manual_tools" rows={2} spellCheck={false} hint="每行一個工具 ID，也可用逗號分隔。" value={tools}
        onChange={event => {
          const text = event.currentTarget.value;
          setTools(text);
          onChange({ ...skill, required_tools: [...new Set(text.split(/[\s,]+/).filter(Boolean))] });
        }} />
    </div>
  </details>;
}
