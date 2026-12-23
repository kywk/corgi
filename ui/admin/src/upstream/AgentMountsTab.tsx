import { useState } from 'react';
import { message, type Client } from '../api';
import { Time } from '../cells';
import { Badge, ErrorNotice, toast } from '../components/feedback';
import { Labelled } from '../form-controls';
import { term } from '../format';
import { useResource } from '../resources';
import type { AgentPath } from './auth-fields';
import type { AgentMount, AgentResource, AgentResourceVersion, MountResource, UpstreamAgentDetail } from './helpers';

export const maxMounts = 16;

/** 編輯中的一筆掛載。名稱與最新版本取自資源清單或既有掛載。 */
interface Item extends MountResource {
  kind: string;
  name: string;
  latestRevision: number;
}
const itemOf = ({ resourceId, revision, kind, name, latestRevision }: AgentMount): Item => ({ resourceId, revision, kind, name, latestRevision });

export const moved = <T,>(items: T[], from: number, to: number): T[] => items.toSpliced(from, 1).toSpliced(to, 0, items[from]);

function VersionSelect({ item, path, onChange }: { item: Item; path: AgentPath; onChange: (revision: number) => void }) {
  const { data } = useResource<{ versions: AgentResourceVersion[] }>('listProjectAgentResourceVersions', { ...path, resourceId: item.resourceId });
  const usable = data?.versions.filter((version) => version.status === 'published').map((version) => version.revision) ?? [];
  // 目前的版本可能已撤銷或尚未載入，保留選項才不會在儲存時被換掉。
  const options = usable.includes(item.revision) ? usable : [item.revision, ...usable];
  return (
    <select aria-label={`${item.name}的版本`} value={item.revision} onChange={(e) => onChange(Number(e.target.value))}>
      {options.map((revision) => (
        <option key={revision} value={revision}>
          第 {revision} 版{revision === item.latestRevision ? '（最新）' : ''}
        </option>
      ))}
    </select>
  );
}

/** 已儲存的版本才有交付與載入紀錄。 */
function LoadStatus({ mount }: { mount: AgentMount | undefined }) {
  if (!mount) return <small>尚未儲存</small>;
  return (
    <>
      {mount.status === 'revoked' && <Badge value="revoked" />}
      {mount.archived && <Badge value="archived" />}
      <small>
        最近交付 <Time value={mount.lastAssignedAt} ago />，最近確認載入 <Time value={mount.lastConfirmedAt} ago />
      </small>
    </>
  );
}

function MountRow({ item, index, count, saved, path, onVersion, onMove, onRemove }: {
  item: Item;
  index: number;
  count: number;
  saved: AgentMount | undefined;
  path: AgentPath;
  onVersion: (revision: number) => void;
  onMove: (to: number) => void;
  onRemove: () => void;
}) {
  return (
    <li>
      <div className="mount-name">
        <strong>{item.name}</strong> <Badge tone="info">{term(item.kind)}</Badge>
        <LoadStatus mount={saved} />
      </div>
      <VersionSelect item={item} path={path} onChange={onVersion} />
      <div className="mount-actions">
        <button type="button" className="quiet" aria-label={`上移${item.name}`} disabled={!index} onClick={() => onMove(index - 1)}>
          上移
        </button>
        <button type="button" className="quiet" aria-label={`下移${item.name}`} disabled={index === count - 1} onClick={() => onMove(index + 1)}>
          下移
        </button>
        <button type="button" className="quiet" aria-label={`移除${item.name}`} onClick={onRemove}>
          移除
        </button>
      </div>
    </li>
  );
}

function AddMount({ items, path, onAdd }: { items: Item[]; path: AgentPath; onAdd: (item: Item) => void }) {
  const [picked, setPicked] = useState('');
  const { data, error, reload } = useResource<{ resources: AgentResource[] }>('listProjectAgentResources', { ...path, status: 'active', limit: 200 });
  const free = data?.resources.filter((r) => r.latestRevision > 0 && !items.some((item) => item.resourceId === r.resourceId)) ?? [];
  const chosen = free.find((resource) => resource.resourceId === picked);
  if (error !== undefined) return <ErrorNotice error={error} retry={reload} />;
  if (items.length >= maxMounts) return <p className="faint">最多掛載 {maxMounts} 項。</p>;
  if (data && !free.length) return <p className="faint">沒有其他可以掛載的項目。先在「技能與 Harness」頁新增並發布。</p>;
  function add() {
    if (!chosen) return;
    onAdd({ resourceId: chosen.resourceId, revision: chosen.latestRevision, kind: chosen.kind, name: chosen.name, latestRevision: chosen.latestRevision });
    setPicked('');
  }
  return (
    <div className="mount-add">
      <Labelled title="加入技能或 Harness">
        <select value={chosen ? picked : ''} onChange={(e) => setPicked(e.target.value)}>
          <option value="">請選擇</option>
          {free.map((resource) => (
            <option key={resource.resourceId} value={resource.resourceId}>
              {resource.name}（{term(resource.kind)}）
            </option>
          ))}
        </select>
      </Labelled>
      <button type="button" disabled={!chosen} onClick={add}>
        加入
      </button>
    </div>
  );
}

interface TabProps {
  client: Client;
  path: AgentPath;
  detail: UpstreamAgentDetail;
  onSaved: () => void;
  onDirty: (dirty: boolean) => void;
}

function useMounts({ client, path, detail, onSaved, onDirty }: TabProps) {
  const [items, setItems] = useState(() => detail.resources.map(itemOf));
  const [state, setState] = useState({ busy: false, dirty: false, error: '', notice: '' });
  function change(next: Item[], notice: string) {
    setItems(next);
    setState((now) => ({ ...now, dirty: true, error: '', notice }));
    onDirty(true);
  }
  async function save() {
    if (state.busy) return;
    setState((now) => ({ ...now, busy: true, error: '' }));
    const resources = items.map(({ resourceId, revision }) => ({ resourceId, revision }));
    try {
      await client.call('updateUpstreamAgent', { path: { ...path, agentId: detail.id }, body: { expectedRevision: detail.revision, resources } });
      onDirty(false);
      toast('已儲存，送交覆核並核准後才會生效');
      onSaved();
      setState((now) => ({ ...now, busy: false, dirty: false }));
    } catch (err) {
      setState((now) => ({ ...now, busy: false, error: message(err) }));
    }
  }
  return { items, change, save, ...state };
}

/** 編輯這個 Agent 掛載的技能與 Harness。順序就是送給 Agent 的順序。 */
export function AgentMountsTab(props: TabProps) {
  const { path, detail } = props;
  const { items, change, save, busy, dirty, error, notice } = useMounts(props);
  const saved = (item: Item) => detail.resources.find((mount) => mount.resourceId === item.resourceId && mount.revision === item.revision);
  return (
    <div className="mounts">
      <p className="lead">
        Gateway 派工時會把這些版本的全文依序交給 Agent。變更會產生新版本，核准前用戶端仍使用原本的版本。
        {detail.connectionMode === 'direct' && '直連 Agent 的 Agent Card 必須宣告支援掛載。'}
      </p>
      {items.length > 0 ? (
        <ol>
          {items.map((item, index) => (
            <MountRow
              key={item.resourceId}
              {...{ item, index, path }}
              count={items.length}
              saved={saved(item)}
              onVersion={(revision) => change(items.with(index, { ...item, revision }), `${item.name}改用第 ${revision} 版`)}
              onMove={(to) => change(moved(items, index, to), `${item.name}移到第 ${to + 1} 項`)}
              onRemove={() => change(items.toSpliced(index, 1), `已移除${item.name}`)}
            />
          ))}
        </ol>
      ) : (
        <p className="faint">還沒有掛載任何技能或 Harness。</p>
      )}
      <AddMount items={items} path={path} onAdd={(item) => change([...items, item], `已加入${item.name}`)} />
      <p role="status" className="visually-hidden">
        {notice}
      </p>
      {error && <ErrorNotice error={error} />}
      <button type="button" className="primary" disabled={busy || !dirty} onClick={save}>
        {busy ? '儲存中…' : '儲存掛載'}
      </button>
    </div>
  );
}
