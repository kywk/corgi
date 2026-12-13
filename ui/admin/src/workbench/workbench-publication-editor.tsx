import { flushSync } from "react-dom";
import { useCallback, useId, useRef, useState } from 'react';
import { Button, Field, SortableList } from '@agent-gateway/ui';
import { adminResources } from '../api';
import type { AdminRequest, WorkspaceAgentAssignment } from '../api';
import { AdminForm, field, identifier, ReadFeedback, TextField, useAdminRead } from '../components';
import { projectHref } from '../routes';
import { providerAPI } from './workbench-api';
import type { PublicationGroup, PublicationSettings } from './workbench-api';
import { readResourceInventory } from '../agent-resources/agent-resource-reads';
import { mountId, normalizeSettings, platformResources, publicationIssue } from '../agent-builder/agent-builder';
import type { Scope } from '../agent-builder/agent-builder';
import { matchesPin, modelLabel, pinAssignment, publicationAssignments } from '../publication/publication-assignments';
import { configureContracts, ContractFields, initialContracts } from '../publication/publication-contracts';
import { useUnsavedChanges } from '../unsaved-changes';
import { DropAction } from '../agent-builder/agent-builder-drop';
import { MountFields } from '../agent-builder/agent-builder-mounts';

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
  const [baseline] = useState(initial);
  const [saved, setSaved] = useState(false);
  const [agents, setAgents] = useState(initial.agents);
  const [formal, setFormal] = useState(!!initial.aliases?.length);
  const [originalInputs] = useState(() => initialContracts(initial));
  const [inputs, update] = useState(originalInputs);
  const [dirty, setDirty] = useState(false);
  const remote = Object.values(agents).some(pin => pin.remote_revision);
  const useAliases = formal || remote;
  const contractProps = { inputs, update };
  const [direct, setDirect] = useState(initial.direct_agent_ids);
  const [originalGroups] = useState(() => Object.entries(initial.groups).map(([id, value]) => ({ key: id, id, value })));
  const [groups, setGroups] = useState(originalGroups);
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
  const available = assignments.error || assignments.loading ? [] :
    publicationAssignments(scope, assignments.data ?? [], models.error || models.loading ? [] : models.data ?? []);
  const choice = available.find(item => item.agent_id === selected);
  const entries = Object.entries(agents);
  const pinned = entries.flatMap(([id, pin]) => available.filter(item => item.agent_id === id && matchesPin(pin, item)));
  const settings = { direct_agent_ids: direct, agents, groups: Object.fromEntries(groups.map(group => [group.id.trim(), group.value])) };
  const candidate = configureContracts(settings, inputs, useAliases);
  useUnsavedChanges(!saved && (dirty || agents !== baseline.agents || direct !== baseline.direct_agent_ids ||
    groups !== originalGroups || formal !== !!baseline.aliases?.length || inputs !== originalInputs));
  const issue = Object.keys(settings.groups).length !== groups.length ? 'Group ID 不可重複。' :
    publicationIssue(settings, library.platform, pinned) || (typeof candidate === 'string' ? candidate : undefined);
  const canAdd = choice && !Object.hasOwn(agents, selected) && entries.length < 64;

  function bind(item: WorkspaceAgentAssignment, previous?: string) {
    const id = item.agent_id;
    if (id !== previous && Object.hasOwn(agents, id)) return;
    const pin = pinAssignment(item);
    if (!previous) {
      setAgents({ ...agents, [id]: pin });
    } else {
      if (!window.confirm(`將 ${previous} 替換為 ${modelLabel(item)}？直呼與 Group 成員會一起更新。換成遠端時會移除此 Agent 及其所屬 Group 的本機掛載，請重新確認契約。`)) return;
      const rename = (member: string) => member === previous ? id : member;
      setAgents(Object.fromEntries(entries.map(([name, value]) => [rename(name), name === previous
        ? { ...pin, resources: pin.remote_revision ? undefined : value.resources } : value])));
      setDirect(direct.map(rename));
      setGroups(groups.map(group => ({ ...group, value: { ...group.value, agent_ids: group.value.agent_ids.map(rename),
        resources: pin.remote_revision && group.value.agent_ids.includes(previous) ? undefined : group.value.resources } })));
    }
    if (pin.remote_revision) setFormal(true);
    setSelected('');
  }

  return <AdminForm title="發布草稿設定" submit="儲存草稿" disabled={disabled || !!issue} onCancel={() => { setSaved(true); onCancel(); }}
    onConflictReload={onConflict} onSave={async data => {
      if (typeof candidate === 'string') return;
      await onSave(normalizeSettings(candidate), field(data, 'reason'));
      // Release the navigation guard before WebKit delivers the pending hashchange.
      flushSync(() => setSaved(true));
    }}>
    <div className="admin-filter-bar">
      <TextField label="異動原因代碼" name="reason" defaultValue={reason} onChange={() => setDirty(true)} required {...identifier} />
      <Button onClick={() => { if (window.confirm('捨棄這次未儲存的修改，復原草稿？')) reset(); }}>復原草稿</Button>
    </div>
    <label className="admin-check"><input type="checkbox" checked={useAliases} disabled={remote}
      onChange={event => setFormal(event.target.checked)} />使用正式別名發布 A2A 與 MCP</label>
    {useAliases && <p className="ag-hint">遠端成員必須使用正式別名。別名以小寫英數開頭，可含小寫英數、底線與連字號。工具名稱可用英數、句點、底線與連字號。已發布的別名不可換名，停用後仍保留。變更契約內容請提高版本。</p>}
    {!useAliases && !!initial.aliases?.length && <p role="alert">發布後將停用全部正式別名，並移除草稿中的契約。</p>}
    <section className="ag-stack" aria-label="Agent 版本">
      <h4>專案 Agent · {entries.length}／64</h4>
      <p className="ag-hint">受管 Agent 固定公司模型，遠端 Agent 固定核准版本。兩者可加入同一 Group。</p>
      <ReadFeedback resource={assignments} label="專案分配" />
      <ReadFeedback resource={models} label="可用模型" />
      <ReadFeedback resource={inventory} label="專案資源庫" />
      <ReadFeedback resource={platform} label="平台資源政策" />
      {assignments.data && models.data && !available.length && <p>沒有符合版本與授權條件的專案 Agent。</p>}
      {inventory.data && platform.data && !library.local.length && !library.platform.length &&
        <p className="ag-hint">目前沒有已發布的共用資源，可建立專屬內容。</p>}
      <a href={projectHref(scope, 'agents')}>查看專案 Agent 分配</a>
      <p className="ag-hint">要停用直呼，請取消「發布為直呼目標」。若未加入任何 Group，請從草稿移除該 Agent。覆核並發布後才生效。</p>
      <Field label="已分配的 Agent 與模型">{control => <select {...control} className="ag-input admin-native-select" value={choice ? selected : ''}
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
          <p>{current ? modelLabel(current) : `${pin.remote_revision ? "遠端" : "公司"} v${pin.remote_revision ?? pin.company_revision}／分配 v${pin.assignment_revision} · 無法從目前可用分配確認此版本，請預檢。`}</p>
          {replace && <DropAction sourceId={modelSource} targetOnly={!!canAdd} label={choice.agent_id === id ? '更新固定版本' : '替換 Agent 與模型'}
            choice={modelLabel(choice)} onApply={() => bind(choice, id)} />}
          <label className="admin-check"><input type="checkbox" checked={direct.includes(id)}
            onChange={event => setDirect(event.target.checked ? [...direct, id] : direct.filter(item => item !== id))} />發布為直呼目標</label>
          {useAliases && <>
            <ContractFields {...contractProps} name={id} capability={current?.agent.capability} remote={!!pin.remote_revision} />
            {direct.includes(id) && <ContractFields {...contractProps} name={id} target={{ type: 'agent', id }} />}
          </>}
          {!pin.remote_revision && <MountFields library={library} members={current ? [current] : []} value={pin.resources}
            onChange={resources => setAgents({ ...agents, [id]: { ...pin, resources } })} />}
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
        const hasRemote = value.agent_ids.some(member => agents[member]?.remote_revision);
        const change = (patch: Partial<PublicationGroup>) => setGroups(groups.map(group =>
          group.key === key ? { ...group, value: { ...value, ...patch } } : group));
        return <fieldset key={key} className="workbench-fieldset ag-stack">
          <legend>Group · {id || index + 1}</legend>
          <div className="admin-filter-bar">
            <TextField label="Group ID" required {...identifier} value={id} onChange={event =>
              setGroups(groups.map(group => group.key === key ? { ...group, id: event.target.value } : group))} />
            <Field label="調度策略">{control => <select {...control} className="ag-input admin-native-select" value={value.strategy} onChange={event =>
              change({ strategy: event.target.value === 'ordered' ? 'ordered' : 'round_robin' })}>
              <option value="ordered">依序備援</option><option value="round_robin">輪流分流</option>
            </select>}</Field>
            <Field label="Group 調用狀態">{control => <select {...control} className="ag-input admin-native-select" value={value.disabled ? 'disabled' : 'enabled'}
              onChange={event => change({ disabled: event.target.value === 'disabled' || undefined })}>
              <option value="enabled">啟用</option><option value="disabled">停用</option>
            </select>}</Field>
          </div>
          {useAliases && <label className="admin-check"><input type="checkbox" checked={!!value.allow_failover}
            onChange={event => change({ allow_failover: event.target.checked })} />允許改派其他成員（結果未知時僅對帳）</label>}
          <Members ids={value.agent_ids} pinned={pinned} onChange={agent_ids => {
            if (agent_ids.some(member => agents[member]?.remote_revision) && (value.resources?.harness || value.resources?.skills?.length)) {
              if (!window.confirm('加入遠端成員需移除這個 Group 的所有掛載，確定繼續？')) return;
              change({ agent_ids, resources: undefined });
            } else change({ agent_ids });
          }} />
          {useAliases && <ContractFields {...contractProps} name={id} target={{ type: 'group', id: id.trim() }} />}
          {hasRemote ? <p className="ag-hint">含遠端成員的 Group 不可掛載本機資源。</p> :
          <MountFields library={library} members={members.length === value.agent_ids.length ? members : []}
            value={value.resources} onChange={resources => change({ resources })} />}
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
    <Field label="Group 成員">{control => <select {...control} className="ag-input admin-native-select" value={choice ? selected : ''}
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
