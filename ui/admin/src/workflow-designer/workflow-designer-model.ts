import type { PublicationTarget } from '../workbench/workbench-api';

export type Catalog = { publication_revision: number; targets: PublicationTarget[]; can_run?: boolean };
export type Step = {
  id: string;
  kind: 'start' | 'target' | 'approval' | 'end';
  target?: PublicationTarget;
  publication_revision?: number;
  approver_id?: string;
  timeout_seconds?: number;
  input?: string;
  output?: string;
  x?: number;
  y?: number;
};
export type Graph = {
  model_request_limit: number;
  nodes: Step[];
  edges: { from: string; to: string }[];
};
export type Check = { valid: boolean; order: string[]; model_requests: number };
export type Definition = {
  workspace_id: string;
  project_id: string;
  definition_id: string;
  revision: number;
  graph: Graph;
  updated_by: string;
  published_version: number;
  trial?: Check;
  approved_by?: string;
};

export const identifier = /^[a-zA-Z0-9][a-zA-Z0-9._:\-]{0,127}$/;
export const initialGraph: Graph = {
  model_request_limit: 10,
  nodes: [{ id: 'start', kind: 'start', output: 'json' }, { id: 'end', kind: 'end', input: 'result_ref' }],
  edges: [],
};

export function title(step: Step) {
  switch (step.kind) {
    case 'start': return '起點';
    case 'end': return '終點';
    case 'approval': return '人工覆核 · ' + (step.approver_id || '未指定');
    case 'target': return step.target?.type + ' · ' + step.target?.id;
  }
}

// Follow edges within each fragment. Keep disconnected fragments in draft order.
export function ordered(graph: Graph) {
  const byId = new Map(graph.nodes.map(node => [node.id, node]));
  const next = new Map(graph.edges.map(edge => [edge.from, edge.to]));
  const incoming = new Set(graph.edges.map(edge => edge.to));
  if (byId.size !== graph.nodes.length || next.size !== graph.edges.length ||
      incoming.size !== graph.edges.length || graph.edges.some(e => !byId.has(e.from) || !byId.has(e.to))) return;
  const fragments: Step[][] = [];
  for (const head of graph.nodes.filter(node => !incoming.has(node.id))) {
    const fragment: Step[] = [];
    let current: Step | undefined = head;
    while (current && byId.delete(current.id)) {
      fragment.push(current);
      current = byId.get(next.get(current.id) ?? '');
    }
    fragments.push(fragment);
  }
  if (byId.size) return; // cycle
  const first = fragments.find(f => f[0].kind === 'start');
  const last = fragments.find(f => f.at(-1)?.kind === 'end');
  if (!first || !last || (first === last && fragments.length > 1)) return;
  const start = first[0];
  const end = last[last.length - 1];
  const sorted = first === last ? first : [
    ...first, ...fragments.filter(f => f !== first && f !== last).flat(), ...last,
  ];
  const middle = sorted.filter(n => n.kind === 'target' || n.kind === 'approval');
  if (middle.length + 2 !== sorted.length) return;
  return [start, ...middle, end];
}

export function connected(graph: Graph, index: number) {
  return graph.edges.some(e => e.from === graph.nodes[index].id && e.to === graph.nodes[index + 1].id);
}

// A break belongs to a gap, so reordering cannot silently join disconnected steps.
export function sequence(graph: Graph, nodes: Step[], gaps: boolean[]) {
  let input = 'json';
  const mapped = nodes.map(node => {
    if (node.kind === 'start' || node.kind === 'end') return node;
    const output = node.kind === 'target' ? 'result_ref' : input;
    const result = { ...node, input, output };
    input = output;
    return result;
  });
  return {
    ...graph, nodes: mapped,
    edges: nodes.slice(1).flatMap((node, i) => gaps[i] ? [{ from: nodes[i].id, to: node.id }] : []),
  };
}

export function gaps(graph: Graph) {
  return graph.nodes.slice(1).map((_, i) => connected(graph, i));
}

export function insert(graph: Graph, at: number, target?: PublicationTarget, revision?: number) {
  const kind = target ? 'target' : 'approval';
  let i = 1;
  while (graph.nodes.some(n => n.id === kind + i)) i++;
  const step: Step = target
    ? { id: kind + i, kind, target: { type: target.type, id: target.id }, publication_revision: revision, timeout_seconds: 300 }
    : { id: kind + i, kind, approver_id: '', timeout_seconds: 600 };
  const nodes = graph.nodes.slice();
  nodes.splice(at, 0, step);
  const links = gaps(graph);
  links.splice(at - 1, 1, true, graph.nodes.length === 2 || links[at - 1]);
  return sequence(graph, nodes, links);
}

export function remove(graph: Graph, index: number) {
  const links = gaps(graph);
  links.splice(index - 1, 2, links[index - 1] && links[index] && graph.nodes.length > 3);
  return sequence(graph, graph.nodes.filter((_, i) => i !== index), links);
}

export function draftProblem(id: string, graph: Graph) {
  if (!identifier.test(id)) return '流程 ID 請以英數開頭，限 128 字元，例如 handoff-1。';
  if (!Number.isSafeInteger(graph.model_request_limit) || graph.model_request_limit < 0) return '模型請求上限請填非負整數。';
  if (graph.nodes.length > 64 || !ordered(graph)) return '請保留唯一起終點，移除循環或分支，最多 64 個節點。';
  for (const n of graph.nodes) {
    if (!identifier.test(n.id)) return '節點 ID 格式有誤。';
    if (n.kind === 'start' || n.kind === 'end') continue;
    if (!n.timeout_seconds || !Number.isInteger(n.timeout_seconds) || n.timeout_seconds < 1 || n.timeout_seconds > 86400)
      return n.id + ' 請填入 1 到 86400 秒的整數。';
    if (n.kind === 'approval' && !identifier.test(n.approver_id ?? '')) return n.id + ' 請指定覆核者 ID，例如 manager。';
  }
}

export function releaseProblem(graph: Graph, catalog?: Catalog, check?: Check) {
  const nodes = ordered(graph);
  if (!nodes || graph.edges.length !== nodes.length - 1) return '請接通所有節點，禁止分支或循環。';
  if (!nodes.some(n => n.kind === 'target')) return '至少加入一個已發布目標。';
  let input = 'json';
  for (const n of nodes) {
    if (n.kind !== 'start' && n.input !== input) return n.id + ' 輸入型別不符。';
    if (n.kind === 'target') {
      if (!n.target || !['agent', 'group'].includes(n.target.type) || !identifier.test(n.target.id) ||
          !n.publication_revision || !Number.isSafeInteger(n.publication_revision) || n.publication_revision < 1)
        return n.id + ' 請選取已發布目標。';
      if (catalog && (catalog.publication_revision !== n.publication_revision ||
        !catalog.targets.some(t => t.type === n.target?.type && t.id === n.target.id)))
        return n.id + ' 不在目前專案的發布清冊或版本已變更，請重新選取。';
      input = 'result_ref';
    }
    if (n.kind !== 'end' && n.output !== input) return n.id + ' 輸出型別不符。';
  }
  if (check && (!check.valid || check.model_requests > graph.model_request_limit)) return '驗證未通過或模型請求超額。';
}

export function differences(before: Graph, after: Graph) {
  function rows(graph: Graph) {
    const values = new Map<string, string | number>([['模型請求上限', graph.model_request_limit]]);
    graph.nodes.forEach((n, index) => {
      const next = graph.edges.find(e => e.from === n.id)?.to;
      const detail = [index + 1, title(n), n.publication_revision && 'v' + n.publication_revision,
        n.timeout_seconds !== undefined && String(n.timeout_seconds) + ' 秒', n.input, n.output, next && '→ ' + next];
      values.set(n.id, detail.filter(Boolean).join(' · '));
    });
    return values;
  }
  const source = rows(before);
  const target = rows(after);
  return [...new Set([...source.keys(), ...target.keys()])].filter(key => source.get(key) !== target.get(key))
    .map(id => ({ id, label: id, before: source.get(id) ?? '無', after: target.get(id) ?? '移除' }));
}
