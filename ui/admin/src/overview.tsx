import { pages } from './pages';

export function DataEndpoints({ projectId, alias }: { projectId: string; alias?: string }) {
  const base = (import.meta.env.VITE_GATEWAY_PUBLIC_URL || location.origin).replace(/\/+$/, '');
  const project = base + '/v1/projects/' + encodeURIComponent(projectId);
  return (
    <dl className="endpoints">
      {alias && (
        <>
          <dt>Data Plane · A2A Agent Card URL</dt>
          <dd>{project}/agents/{encodeURIComponent(alias)}/.well-known/agent-card.json</dd>
        </>
      )}
      <dt>MCP URL</dt>
      <dd>{project}/mcp</dd>
    </dl>
  );
}

export function Overview({ projectId }: { projectId: string }) {
  return (
    <main>
      <h1>Gateway v2 總覽</h1>
      <div className="planes">
        <section>
          <h2>Control Plane · 管理</h2>
          <p>在工作區設定專案與授權。子專案繼承母專案的 Agent 需求與 Skill 清單。</p>
          <p>發布或變更啟停狀態時，由另一位管理者覆核。</p>
          <a href="#子專案">子專案繼承</a>
          <a href="#雙人覆核">雙人覆核</a>
        </section>
        <section>
          <h2>Data Plane · 呼叫</h2>
          <p>在發布目標查看 A2A Agent Card URL。MCP URL 由同一專案共用。實際可用目標以消費端探索結果為準。</p>
          {projectId ? <DataEndpoints projectId={projectId} /> : <p>選擇專案後顯示 MCP URL。</p>}
          {pages.filter((p) => p.target && p.target !== 'project').map((p) => (
            <a key={p.title} href={'#' + encodeURIComponent(p.title)}>{p.title}</a>
          ))}
        </section>
        <section>
          <h2>監控與事件</h2>
          <p>查看上游 Agent 心跳與槽位容量，或追查事件投遞結果。</p>
          <a href="#上游 Agent">上游 Agent 狀態</a>
          <a href="#事件訂閱">Event Subscriptions</a>
        </section>
      </div>
    </main>
  );
}
