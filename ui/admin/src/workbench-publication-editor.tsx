import { useRef, useState } from 'react';
import { Button, Field } from '@agent-gateway/ui';
import { AdminError } from './api';
import { AdminForm, field, identifier, TextAreaField, TextField } from './components';
import type { PublicationAgent, PublicationGroup, PublicationMount, PublicationMounts, PublicationSettings } from './workbench-api';

const positiveInteger = { type: 'number', min: 1, max: Number.MAX_SAFE_INTEGER, step: 1 } as const;
const list = (value: string) => value.split(/[\s,]+/).filter(Boolean);

export const emptyPublication: PublicationSettings = { direct_agent_ids: [], groups: {}, agents: {} };

export function PublicationEditor({ initial, reason, disabled, onSave, onCancel, onConflict }: {
  initial: PublicationSettings; reason?: string; disabled?: boolean;
  onSave: (settings: PublicationSettings, reason: string) => Promise<void>; onCancel: () => void; onConflict: () => void;
}) {
  const nextKey = useRef(0);
  const [agents, setAgents] = useState<{ key: string; id: string; value?: PublicationAgent; direct: boolean }[]>(() =>
    Object.entries(initial.agents).map(([id, value], index) => ({
    key: `agent-${index}`, id, value, direct: initial.direct_agent_ids.includes(id),
  })));
  const [groups, setGroups] = useState<{ key: string; id: string; value?: PublicationGroup }[]>(() =>
    Object.entries(initial.groups).map(([id, value], index) => ({
    key: `group-${index}`, id, value,
  })));
  return <AdminForm title="發布草稿設定" submit="儲存草稿" disabled={disabled} onCancel={onCancel}
    onConflictReload={onConflict} onSave={async data => {
      const directIds: string[] = [];
      const agentEntries = agents.map(({ key }): [string, PublicationAgent] => {
        const id = field(data, `${key}.id`);
        if (data.has(`${key}.direct`)) directIds.push(id);
        return [id, {
          company_revision: Number(field(data, `${key}.company`)),
          assignment_revision: Number(field(data, `${key}.assignment`)),
          resources: readMounts(data, key),
        }];
      });
      const groupEntries = groups.map(({ key }): [string, PublicationGroup] => [
        field(data, `${key}.id`), {
          strategy: field(data, `${key}.strategy`) === 'round_robin' ? 'round_robin' : 'ordered',
          agent_ids: list(field(data, `${key}.members`)),
          disabled: field(data, `${key}.status`) === 'disabled' || undefined,
          resources: readMounts(data, key),
        },
      ]);

      const used = new Set([...directIds, ...groupEntries.flatMap(([, group]) => group.agent_ids)]);
      const pinned = Object.fromEntries(agentEntries);
      const duplicates = Object.keys(pinned).length !== agents.length || new Set(groupEntries.map(([id]) => id)).size !== groups.length;
      if (duplicates) throw new AdminError(400, 'publication_duplicate');
      if (groupEntries.some(([, group]) => !group.agent_ids.length || new Set(group.agent_ids).size !== group.agent_ids.length) ||
        used.size !== agents.length || [...used].some(id => !Object.hasOwn(pinned, id))) {
        throw new AdminError(400, 'publication_members');
      }
      await onSave({ direct_agent_ids: directIds, groups: Object.fromEntries(groupEntries), agents: pinned }, field(data, 'reason'));
    }}>
    <TextField label="異動原因代碼" name="reason" defaultValue={reason} required {...identifier} />
    <section className="ag-stack" aria-label="Agent 版本">
      {agents.map(({ key, id, value, direct }, index) => <fieldset key={key} className="workbench-fieldset ag-stack">
        <legend>{id ? `Agent · ${id}` : '新增 Agent 版本'}</legend>
        <div className="admin-filter-bar">
          <TextField label="Agent ID" name={`${key}.id`} defaultValue={id} required {...identifier} />
          <TextField label="公司版本" name={`${key}.company`} defaultValue={value?.company_revision} required {...positiveInteger} />
          <TextField label="專案分配版本" name={`${key}.assignment`} defaultValue={value?.assignment_revision} required {...positiveInteger} />
        </div>
        <label className="admin-check"><input type="checkbox" name={`${key}.direct`} defaultChecked={direct} />發布為直呼目標</label>
        <MountFields prefix={key} initial={value?.resources} />
        <div><Button compact aria-label={`從草稿移除 Agent ${id || index + 1}`}
          onClick={() => setAgents(current => current.filter(agent => agent.key !== key))}>移除 Agent</Button></div>
      </fieldset>)}
      <div><Button compact disabled={agents.length >= 64} onClick={() => {
        const key = `new-agent-${nextKey.current++}`;
        setAgents(current => [...current, { key, id: '', direct: false }]);
      }}>加入 Agent 版本</Button></div>
    </section>
    <section className="ag-stack" aria-label="Group">
      {groups.map(({ key, id, value }, index) => <fieldset key={key} className="workbench-fieldset ag-stack">
        <legend>{id ? `Group · ${id}` : '新增 Group'}</legend>
        <div className="admin-filter-bar">
          <TextField label="Group ID" name={`${key}.id`} defaultValue={id} required {...identifier} />
          <Field label="調度策略" required>{control => <select {...control} name={`${key}.strategy`} defaultValue={value?.strategy ?? 'ordered'}>
            <option value="ordered">依序備援</option><option value="round_robin">輪流分流</option>
          </select>}</Field>
          <Field label="Group 調用狀態">{control => <select {...control} name={`${key}.status`}
            defaultValue={value?.disabled ? 'disabled' : 'enabled'}>
            <option value="enabled">啟用</option><option value="disabled">停用</option>
          </select>}</Field>
        </div>
        <p className="ag-hint">調用狀態在發布後生效。停用會保留成員、調度策略與資源掛載。</p>
        <TextAreaField label="有序成員 Agent ID" name={`${key}.members`} required rows={3} defaultValue={value?.agent_ids.join('\n')}
          hint="每行輸入一個上方已釘選版本的 Agent ID。由上到下決定出場順序。" />
        <MountFields prefix={key} initial={value?.resources} />
        <div><Button compact aria-label={`從草稿移除 Group ${id || index + 1}`}
          onClick={() => setGroups(current => current.filter(group => group.key !== key))}>移除 Group</Button></div>
      </fieldset>)}
      <div><Button compact disabled={groups.length >= 64} onClick={() => {
        const key = `new-group-${nextKey.current++}`;
        setGroups(current => [...current, { key, id: '' }]);
      }}>加入 Group</Button></div>
    </section>
  </AdminForm>;
}

function readMount(data: FormData, prefix: string): PublicationMount | undefined {
  const source = field(data, `${prefix}.source`);
  if (source === 'ref') {
    return { ref: { resource_id: field(data, `${prefix}.id`), revision: Number(field(data, `${prefix}.revision`)) } };
  }
  if (source === 'private') {
    return { private: {
      manual_id: field(data, `${prefix}.id`), name: field(data, `${prefix}.name`),
      text_body: field(data, `${prefix}.body`), required_tools: list(field(data, `${prefix}.tools`)),
    } };
  }
}

function readMounts(data: FormData, prefix: string): PublicationMounts | undefined {
  const harness = readMount(data, `${prefix}.harness`);
  const skills = data.getAll(`${prefix}.skill`).flatMap(key => {
    const mount = readMount(data, String(key));
    return mount ? [mount] : [];
  });
  return harness || skills.length ? { harness, skills: skills.length ? skills : undefined } : undefined;
}

function MountFields({ prefix, initial }: { prefix: string; initial?: PublicationMounts }) {
  const nextKey = useRef(0);
  const [skills, setSkills] = useState(() => (initial?.skills ?? []).map((mount, index) => ({
    mount: mount as PublicationMount | undefined, key: `${prefix}.skill-${index}`,
  })));
  return <details className="admin-details">
    <summary>Harness 與 Skill 掛載</summary>
    <div className="ag-stack">
      <MountFieldsRow prefix={`${prefix}.harness`} label="Harness" initial={initial?.harness} optional />
      {skills.map(({ key, mount }, index) => <fieldset className="workbench-fieldset ag-stack" key={key}>
        <legend>Skill {index + 1}</legend>
        <input type="hidden" name={`${prefix}.skill`} value={key} />
        <MountFieldsRow prefix={key} label="Skill" initial={mount} />
        <div><Button compact onClick={() => setSkills(current => current.filter(skill => skill.key !== key))}>移除 Skill</Button></div>
      </fieldset>)}
      <div><Button compact disabled={skills.length >= 64} onClick={() => {
        const key = `${prefix}.new-skill-${nextKey.current++}`;
        setSkills(current => [...current, { key, mount: undefined }]);
      }}>加入 Skill</Button></div>
    </div>
  </details>;
}

function MountFieldsRow({ prefix, label, initial, optional }: {
  prefix: string; label: string; initial?: PublicationMount; optional?: boolean;
}) {
  const [source, setSource] = useState(initial?.private ? 'private' : initial?.ref || !optional ? 'ref' : '');
  return <>
    <div className="admin-filter-bar">
      <Field label={`${label} 來源`}>{control => <select {...control} name={`${prefix}.source`} value={source}
        onChange={event => setSource(event.currentTarget.value)}>
        {optional ? <option value="">沿用既有設定</option> : null}
        <option value="ref">共用資源版本</option><option value="private">專屬內容</option>
      </select>}</Field>
      {source ? <TextField key={source} label={source === 'ref' ? '資源 ID' : '專屬資源 ID'}
        name={`${prefix}.id`} required {...identifier}
        defaultValue={source === 'ref' ? initial?.ref?.resource_id : initial?.private?.manual_id} /> : null}
      {source === 'ref' ? <TextField label="資源版本" name={`${prefix}.revision`}
        defaultValue={initial?.ref?.revision} required {...positiveInteger} /> : null}
    </div>
    {source === 'private' ? <>
      <TextField label="專屬資源名稱" name={`${prefix}.name`} defaultValue={initial?.private?.name} required maxLength={256} />
      <TextAreaField label="專屬資源本文" name={`${prefix}.body`} defaultValue={initial?.private?.text_body} required rows={5} />
      <TextField label="必要工具 ID" name={`${prefix}.tools`} defaultValue={initial?.private?.required_tools?.join(', ')}
        hint="以空白或逗號分隔。" />
    </> : null}
  </>;
}
