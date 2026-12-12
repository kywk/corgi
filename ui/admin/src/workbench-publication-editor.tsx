import { useCallback, useId, useRef, useState } from 'react';
import { Button, Field, SortableList } from '@agent-gateway/ui';
import { adminResources } from './api';
import type { AdminRequest, WorkspaceAgentAssignment } from './api';
import { AdminForm, field, identifier, ReadFeedback, TextField, useAdminRead } from './components';
import { projectHref } from './routes';
import { providerAPI } from './workbench-api';
import type { PublicationAgent, PublicationGroup, PublicationSettings } from './workbench-api';
import { readResourceInventory } from './agent-resource-reads';
import { availableAssignments, matchesPin, modelLabel, mountId, normalizeSettings, platformResources, publicationIssue } from './agent-builder';
import type { Scope } from './agent-builder';
import { DropAction } from './agent-builder-drop';
import { MountFields } from './agent-builder-mounts';

export const emptyPublication: PublicationSettings = { direct_agent_ids: [], groups: {}, agents: {} };

interface EditorProps {
  request: AdminRequest; scope: Scope; initial: PublicationSettings; reason?: string; disabled?: boolean;
  onSave: (settings: PublicationSettings, reason: string) => Promise<void>; onCancel: () => void; onConflict: () => void;
}

export function PublicationEditor(props: EditorProps) {
  const [generation, setGeneration] = useState(0);
  return <Builder key={generation} {...props} reset={() => setGeneration(generation + 1)} />;
}

function Builder({ request, scope, initial, reason, disabled, onSave, onCancel, onConflict, reset }: EditorProps & { reset: () => void }) {
  const modelSource = useId();
  const nextKey = useRef(0);
  const [agents, setAgents] = useState(initial.agents);
  const [direct, setDirect] = useState(initial.direct_agent_ids);
  const [groups, setGroups] = useState(() => Object.entries(initial.groups).map(([id, value]) => ({ key: id, id, value })));
  const [selected, setSelected] = useState('');
  const { workspace_id, project_id } = scope;
  const assignments = useAdminRead(useCallback(signal =>
    adminResources(request).workspaceAgents(workspace_id, project_id, signal), [request, workspace_id, project_id]));
  const models = useAdminRead(useCallback(signal =>
    providerAPI(request).eligibleModels(workspace_id, signal), [request, workspace_id]));
  const inventory = useAdminRead(useCallback(signal => readResourceInventory(request, scope, signal), [request, scope]));
  const platform = useAdminRead(useCallback(signal => platformResources(request, scope, signal), [request, scope]));
  const library = {
    request, scope,
    local: inventory.error || inventory.loading ? [] : inventory.data?.filter(item => item.status === 'active' && item.latest_revision > 0) ?? [],
    platform: platform.error || platform.loading ? [] : platform.data ?? [],
  };
  const available = assignments.error || models.error || assignments.loading || models.loading
    ? [] : availableAssignments(scope, assignments.data ?? [], models.data ?? []);
  const choice = available.find(item => item.agent_id === selected);
  const entries = Object.entries(agents);
  const pinned = entries.flatMap(([id, pin]) => available.filter(item => item.agent_id === id && matchesPin(pin, item)));
  const settings = { direct_agent_ids: direct, agents, groups: Object.fromEntries(groups.map(group => [group.id.trim(), group.value])) };
  const issue = Object.keys(settings.groups).length !== groups.length ? 'Group ID 不可重複。' : publicationIssue(settings, library.platform, pinned);
  const canAdd = choice && !Object.hasOwn(agents, selected) && entries.length < 64;

  function bind(item: WorkspaceAgentAssignment, previous?: string) {
    const id = item.agent_id;
    if (id !== previous && Object.hasOwn(agents, id)) return;
    const pin: PublicationAgent = { company_revision: item.agent.revision!, assignment_revision: item.revision! };
    if (!previous) {
      setAgents({ ...agents, [id]: pin });
    } else {
      if (!window.confirm(`將 ${previous} 替換為 ${modelLabel(item)}？直呼、Group 成員與草稿掛載會一起移到新版本。若要保留兩個模型，請取消並加入另一個 Agent 組成 Group。`)) return;
      const rename = (member: string) => member === previous ? id : member;
      setAgents(Object.fromEntries(entries.map(([name, value]) => [rename(name), name === previous ? { ...value, ...pin } : value])));
      setDirect(direct.map(rename));
      setGroups(groups.map(group => ({ ...group, value: { ...group.value, agent_ids: group.value.agent_ids.map(rename) } })));
    }
    setSelected('');
  }

  return <AdminForm title="發布草稿設定" submit="儲存草稿" disabled={disabled || !!issue} onCancel={onCancel}
    onConflictReload={onConflict} onSave={async data => {
      await onSave(normalizeSettings(settings), field(data, 'reason'));
    }}>
    <div className="admin-filter-bar">
      <TextField label="異動原因代碼" name="reason" defaultValue={reason} required {...identifier} />
      <Button compact onClick={() => { if (window.confirm('捨棄這次未儲存的修改，復原草稿？')) reset(); }}>復原草稿</Button>
    </div>
    <section className="ag-stack" aria-label="Agent 版本">
      <h4>專案 Agent · {entries.length}／64</h4>
      <p className="ag-hint">每個版本固定一組 Provider／Model。需要備援或輪流分流時，請加入多個 Agent 並建立 Group。</p>
      <ReadFeedback resource={assignments} label="專案分配" />
      <ReadFeedback resource={models} label="可用模型" />
      <ReadFeedback resource={inventory} label="專案資源庫" />
      <ReadFeedback resource={platform} label="平台資源政策" />
      {assignments.data && models.data && !available.length && <p>沒有同時符合公司版本、專案分配與模型授權的 Agent。</p>}
      {inventory.data && platform.data && !library.local.length && !library.platform.length &&
        <p className="ag-hint">目前沒有已發布的共用資源，可建立專屬內容。</p>}
      <a href={projectHref(scope, 'agents')}>查看專案 Agent 分配</a>
      <Field label="已分配的 Agent 與模型">{control => <select {...control} value={choice ? selected : ''}
        onChange={event => setSelected(event.target.value)}>
        <option value="">選擇公司與專案分配版本</option>
        {available.map(item => <option key={item.agent_id} value={item.agent_id}>{modelLabel(item)}</option>)}
      </select>}</Field>
      <DropAction sourceId={modelSource} label="加入 Agent 版本" choice={canAdd ? modelLabel(choice) : undefined}
        onApply={() => { if (canAdd) bind(choice); }} />
      {choice && !canAdd && Object.hasOwn(agents, selected) && matchesPin(agents[selected], choice) &&
        <p role="status">此 Agent 版本已在草稿中，可加入下方 Group。</p>}
      {entries.map(([id, pin]) => {
        const current = pinned.find(item => item.agent_id === id);
        const replace = choice && (choice.agent_id === id ? !matchesPin(pin, choice) : !Object.hasOwn(agents, selected));
        const referenced = groups.some(group => group.value.agent_ids.includes(id));
        return <fieldset key={id} className="workbench-fieldset ag-stack">
          <legend>Agent · {id}</legend>
          <p>{current ? modelLabel(current) : `公司 v${pin.company_revision}／分配 v${pin.assignment_revision} · 無法從目前可用分配確認此版本，請預檢。`}</p>
          {replace && <DropAction sourceId={modelSource} targetOnly={!!canAdd} label={choice.agent_id === id ? '更新固定版本' : '替換 Agent 與模型'}
            choice={modelLabel(choice)} onApply={() => bind(choice, id)} />}
          <label className="admin-check"><input type="checkbox" checked={direct.includes(id)}
            onChange={event => setDirect(event.target.checked ? [...direct, id] : direct.filter(item => item !== id))} />發布為直呼目標</label>
          <MountFields library={library} members={current ? [current] : []} value={pin.resources}
            onChange={resources => setAgents({ ...agents, [id]: { ...pin, resources } })} />
          <div><Button compact disabled={referenced} aria-label={`從草稿移除 Agent ${id}`} onClick={() => {
            setAgents(Object.fromEntries(entries.filter(([name]) => name !== id)));
            setDirect(direct.filter(item => item !== id));
          }}>移除 Agent</Button>{referenced && <span className="ag-hint"> 請先從 Group 移除成員。</span>}</div>
        </fieldset>;
      })}
    </section>
    <section className="ag-stack" aria-label="Group">
      <h4>Group · {groups.length}</h4>
      <p className="ag-hint">停用會保留成員、策略與掛載，發布後才停止調用。</p>
      <p className="ag-hint">直呼只套用 Agent 掛載。經 Group 調用時，Agent 的 Harness 與同 ID Skill 優先。平台強制政策優先於兩者。</p>
      {groups.map(({ key, id, value }, index) => {
        const members = pinned.filter(item => value.agent_ids.includes(item.agent_id));
        const change = (patch: Partial<PublicationGroup>) => setGroups(groups.map(group =>
          group.key === key ? { ...group, value: { ...value, ...patch } } : group));
        return <fieldset key={key} className="workbench-fieldset ag-stack">
          <legend>Group · {id || index + 1}</legend>
          <div className="admin-filter-bar">
            <TextField label="Group ID" required {...identifier} value={id} onChange={event =>
              setGroups(groups.map(group => group.key === key ? { ...group, id: event.target.value } : group))} />
            <Field label="調度策略">{control => <select {...control} value={value.strategy} onChange={event =>
              change({ strategy: event.target.value === 'ordered' ? 'ordered' : 'round_robin' })}>
              <option value="ordered">依序備援</option><option value="round_robin">輪流分流</option>
            </select>}</Field>
            <Field label="Group 調用狀態">{control => <select {...control} value={value.disabled ? 'disabled' : 'enabled'}
              onChange={event => change({ disabled: event.target.value === 'disabled' || undefined })}>
              <option value="enabled">啟用</option><option value="disabled">停用</option>
            </select>}</Field>
          </div>
          <Members ids={value.agent_ids} pinned={pinned} onChange={agent_ids => change({ agent_ids })} />
          <MountFields library={library} members={members.length === value.agent_ids.length ? members : []}
            value={value.resources} onChange={resources => change({ resources })} />
          {value.agent_ids.map(member => {
            const own = agents[member]?.resources;
            const overridden = [own?.harness && value.resources?.harness ? 'Harness' : '',
              ...(own?.skills ?? []).filter(skill => value.resources?.skills?.some(other => mountId(other) === mountId(skill))).map(mountId)].filter(Boolean);
            return overridden.length ? <p key={member}>{member} 覆寫 Group 的 {overridden.join('、')}</p> : null;
          })}
          <div><Button compact aria-label={`從草稿移除 Group ${id || index + 1}`}
            onClick={() => setGroups(groups.filter(group => group.key !== key))}>移除 Group</Button></div>
        </fieldset>;
      })}
      <div><Button compact disabled={groups.length >= 64} onClick={() =>
        setGroups([...groups, { key: `new/${nextKey.current++}`, id: '', value: { strategy: 'ordered', agent_ids: [] } }])}>加入 Group</Button></div>
    </section>
    <p role="status">{issue || '草稿尚未生效。儲存後請執行預檢，發布後再解析有效資源與演練選路。'}</p>
  </AdminForm>;
}

function Members({ ids, pinned, onChange }: {
  ids: string[]; pinned: WorkspaceAgentAssignment[]; onChange: (ids: string[]) => void;
}) {
  const [selected, setSelected] = useState('');
  const available = pinned.filter(item => !ids.includes(item.agent_id));
  const choice = available.find(item => item.agent_id === selected);
  return <>
    <Field label="Group 成員">{control => <select {...control} value={choice ? selected : ''}
      onChange={event => setSelected(event.target.value)}>
      <option value="">{available.length ? '選擇草稿內的 Agent' : '沒有其他可加入的 Agent'}</option>
      {available.map(item => <option key={item.agent_id} value={item.agent_id}>{modelLabel(item)}</option>)}
    </select>}</Field>
    <DropAction label="加入成員" choice={choice && modelLabel(choice)} onApply={() => {
      if (choice) onChange([...ids, choice.agent_id]);
      setSelected('');
    }} />
    <SortableList label="Group 成員順序" items={ids.map(id => ({ id, label: id }))}
      onChange={items => onChange(items.map(item => item.id))} />
    <div className="ag-actions">{ids.map(id => <Button key={id} compact
      onClick={() => onChange(ids.filter(item => item !== id))}>移除成員 {id}</Button>)}</div>
  </>;
}
