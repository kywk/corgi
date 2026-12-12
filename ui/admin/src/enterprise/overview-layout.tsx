import { Fragment, useState } from 'react';
import type { ReactNode } from 'react';
import { Button, SortableList } from '@agent-gateway/ui';
import type { AdminActor } from '../api';
import { useUnsavedChanges } from '../unsaved-changes';

const names = { trend: '任務使用趨勢', ranking: 'Agent 排行', costs: '成本來源與用量', budgets: '目前 Project 預算' };
type Block = keyof typeof names;
const defaults = Object.keys(names) as Block[];
type Layout = { order: Block[]; hidden: Block[] };
const initial: Layout = { order: defaults, hidden: [] };
const memory = new Map<string, Layout>();

function load(key: string): Layout {
  if (memory.has(key)) return memory.get(key)!;
  try {
    const value = JSON.parse(localStorage.getItem(key) ?? 'null');
    if (!Array.isArray(value?.order) || !Array.isArray(value.hidden)) return initial;
    const order = value.order.filter((id: unknown) => typeof id === 'string' && Object.hasOwn(names, id));
    return { order: [...new Set<Block>([...order, ...defaults])], hidden: defaults.filter(id => value.hidden.includes(id)) };
  } catch {
    return initial;
  }
}

export function OverviewLayout({ actor, blocks }: { actor: AdminActor; blocks: Record<Block, ReactNode> }) {
  const key = JSON.stringify(['overview', new URL('.', document.baseURI).href, actor.kind, actor.id]);
  const persist = actor.kind === 'human' && Boolean(actor.id);
  const [saved, setSaved] = useState(() => persist ? load(key) : memory.get(key) ?? initial);
  const [draft, setDraft] = useState(saved);
  const [message, setMessage] = useState('');
  const dirty = JSON.stringify(saved) !== JSON.stringify(draft);
  useUnsavedChanges(dirty);
  const available = draft.order.filter(id => blocks[id]);
  function save() {
    setSaved(draft);
    if (persist) {
      try {
        localStorage.setItem(key, JSON.stringify(draft));
        memory.delete(key);
        setMessage('已儲存個人版面。');
        return;
      } catch { /* Storage disabled. Keep the layout for this session. */ }
    }
    memory.set(key, draft);
    setMessage('版面僅保留在本次使用期間。');
  }
  return <>
    <details className="overview-filters">
      <summary>調整次要區塊{dirty ? '（尚未儲存）' : ''}</summary>
      <SortableList label="次要區塊順序" items={available.map(id => ({ id, label: names[id] }))}
        onChange={items => {
          const order = items.map(item => item.id);
          setDraft({ ...draft, order: draft.order.map(id => blocks[id] ? order.shift()! : id) });
        }} />
      <div className="overview-options">
        {available.map(id => <label key={id}><input type="checkbox" checked={!draft.hidden.includes(id)}
          onChange={event => setDraft({ ...draft, hidden: event.target.checked
            ? draft.hidden.filter(value => value !== id) : [...draft.hidden, id] })} />顯示{names[id]}</label>)}
      </div>
      <div className="ag-actions">
        <Button variant="primary" disabled={!dirty} onClick={save}>儲存版面</Button>
        <Button disabled={!dirty} onClick={() => setDraft(saved)}>取消變更</Button>
        <Button onClick={() => setDraft(initial)}>重設版面</Button>
        <span role="status">{dirty ? '預覽中，服務與待辦固定顯示。' : message}</span>
      </div>
    </details>
    {available.filter(id => !draft.hidden.includes(id)).map(id => <Fragment key={id}>{blocks[id]}</Fragment>)}
  </>;
}
