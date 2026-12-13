import { useLayoutEffect, useRef, useState } from 'react';
import { Button, Field, SortableList } from '@agent-gateway/ui';
import { connected, gaps, identifier, insert, remove, sequence, title } from './workflow-designer-model';
import type { Catalog, Graph, Step } from './workflow-designer-model';

export function GraphEditor({ graph, catalog, change }: {
  graph: Graph; catalog?: Catalog; change: (graph: Graph) => void;
}) {
  const [list, setList] = useState(false);
  const [drag, setDrag] = useState<number>();
  const [over, setOver] = useState<number>();
  const [message, setMessage] = useState('');
  const [position, setPosition] = useState<number>();
  const focus = useRef<string>('');
  const panel = useRef<HTMLDivElement>(null);
  const nodes = graph.nodes;
  const last = nodes.length - 1;
  const at = Math.min(position ?? last, last);
  const targets = catalog?.targets ?? [];
  const full = nodes.length >= 64;
  useLayoutEffect(() => {
    if (focus.current) panel.current?.querySelectorAll<HTMLElement>('[data-step]').forEach(element => {
      if (element.dataset.step === focus.current) element.focus();
    });
    focus.current = '';
  }, [graph]);

  function update(next: Graph, index: number, action: string) {
    focus.current = next.nodes[index].id;
    setMessage(action + '，目前位於第 ' + (index + 1) + ' 個節點。');
    change(next);
  }

  function add(source: number, index: number) {
    if (full) return;
    update(insert(graph, index, targets[source], catalog?.publication_revision), index, '已插入節點');
    setPosition(undefined);
  }

  function cancel() {
    setDrag(undefined);
    setOver(undefined);
  }

  function edit(node: Step, patch: Partial<Step>) {
    change({ ...graph, nodes: nodes.map(n => n === node ? { ...n, ...patch } : n) });
  }

  return <div ref={panel} className="wd-editor" onKeyDown={e => {
    if (e.key === 'Escape') cancel();
  }}>
    <div className="wd-row">
      <Button aria-pressed={!list} onClick={() => setList(false)}>單線畫布</Button>
      <Button aria-pressed={list} onClick={() => setList(true)}>清單</Button>
      <span>{nodes.length} / 64 個節點</span>
    </div>
    <div className="wd-columns">
      <section>
        <h3>插入節點</h3>
        <Field label="插入位置">{props => <select {...props} value={at} onChange={e => setPosition(Number(e.target.value))}>
          {nodes.slice(1).map((node, i) => <option key={node.id} value={i + 1}>{node.id} 之前</option>)}
        </select>}</Field>
        <p>{full ? '已達節點上限。' : '按下加入，或拖到兩個節點之間。Esc 取消。'}</p>
        {catalog && <p>專案發布清冊 v{catalog.publication_revision}</p>}
        {!targets.length && <p>{catalog ? '尚無已發布目標。' : '無法選取目標，請確認演練權限。'}</p>}
        <div className="wd-palette">
          {[...targets, undefined].map((target, i) => <Button key={i} disabled={full} draggable={!full}
            onClick={() => add(i, at)}
            onDragStart={e => {
              e.dataTransfer.setData('text/plain', target?.id ?? 'approval');
              e.dataTransfer.effectAllowed = 'copy';
              setDrag(i);
            }} onDragEnd={cancel}>
            ＋ {target ? target.type + ' · ' + target.id : '人工覆核'}
          </Button>)}
        </div>
      </section>
      <div className={list ? 'wd-list' : 'wd-canvas'}>
        {list && <SortableList label="中間節點順序"
          items={nodes.slice(1, last).map(n => ({ id: n.id, label: n.id + ' · ' + title(n) }))}
          onChange={items => change(sequence(graph, [nodes[0], ...items.map(item => nodes.find(n => n.id === item.id)!), nodes[last]], gaps(graph)))}/>}
        <div role="status">{drag !== undefined ? over ? '放開將插入 ' + nodes[over].id + ' 之前。' : '請放在連線處，起終點外無法插入。' : message}</div>
        {nodes.map((node, i) => {
          const link = i > 0 && connected(graph, i - 1);
          const active = targets.findIndex(t => t.type === node.target?.type && t.id === node.target.id &&
            node.publication_revision === catalog?.publication_revision);
          return <div key={node.id}>
            {i > 0 && <div className="wd-link" data-over={over === i} data-connected={link}
              onDragOver={e => {
                if (drag === undefined) return;
                e.preventDefault();
                setOver(i);
              }} onDragLeave={() => setOver(undefined)}
              onDrop={e => {
                if (drag === undefined) return;
                e.preventDefault();
                add(drag, i);
                cancel();
              }}>
              <Button variant="quiet" aria-label={(link ? '斷開 ' : '連接 ') + nodes[i-1].id + ' 與 ' + node.id}
                onClick={() => {
                  const links = gaps(graph);
                  links[i-1] = !link;
                  change(sequence(graph, nodes, links));
                  setMessage(link ? '連線已移除，可儲存草稿。' : '已重新連接。');
                }}>{drag !== undefined ? '放在這裡插入' : link ? '↓ 斷開連線' : '斷線 · 按此接通'}</Button>
            </div>}
            <section className="wd-node" data-step={node.id} tabIndex={-1}>
              <h3>{i + 1}. {title(node)} <code>{node.id}</code></h3>
              <div>{node.input ?? '宿主輸入'} → {node.output ?? '完成'}</div>
              {i > 0 && i < last && <>
                <div className="wd-fields">
                  {node.kind === 'approval' ? <Field label="覆核者 ID" required>{props =>
                    <input {...props} value={node.approver_id ?? ''} pattern={identifier.source} placeholder="manager"
                      onChange={e => edit(node, { approver_id: e.target.value })}/>}</Field>
                    : <Field label={'發布目標 v' + node.publication_revision}>{props =>
                      <select {...props} disabled={!targets.length} value={active} onChange={e => {
                        const { type, id } = targets[Number(e.target.value)];
                        edit(node, { target: { type, id }, publication_revision: catalog?.publication_revision });
                      }}>
                        {active < 0 && <option disabled value={-1}>請重新選取目標</option>}
                        {targets.map((t, index) => <option key={index} value={index}>{t.type} · {t.id}</option>)}
                      </select>}</Field>}
                  <Field label="逾時（秒）" required>{props => <input {...props} type="number" min={1} max={86400}
                    value={Number.isNaN(node.timeout_seconds) ? '' : node.timeout_seconds}
                    onChange={e => edit(node, { timeout_seconds: e.target.valueAsNumber })}/>}</Field>
                </div>
                <div className="wd-row">
                  {!list && [-1, 1].map(delta => <Button key={delta} disabled={i + delta <= 0 || i + delta >= last}
                    onClick={() => {
                      const next = nodes.slice();
                      next.splice(i, 1);
                      next.splice(i + delta, 0, node);
                      update(sequence(graph, next, gaps(graph)), i + delta, '已移動 ' + node.id);
                    }}>{delta < 0 ? '往前' : '往後'}</Button>)}
                  <Button variant="danger-outline" onClick={() => update(remove(graph, i), i, '已移除 ' + node.id)}>移除</Button>
                </div>
              </>}
            </section>
          </div>;
        })}
      </div>
    </div>
  </div>;
}
