import { useState } from 'react';
import { Button } from '@agent-gateway/ui';
import { TextField } from '../components';
import type { EffectivePublication, PublicationContract, PublicationSettings } from '../workbench/workbench-api';

function publicBase(input: string) {
  try {
    const url = new URL(input);
    if (!['http:', 'https:'].includes(url.protocol) || url.username || url.password || url.search || url.hash) return;
    return url.href.replace(/\/+$/, '') + '/';
  } catch { return; }
}

function CopyURL({ label, url }: { label: string; url: string }) {
  const [message, setMessage] = useState('');
  return <div>
    <div className="ag-actions">
      <strong>{label}</strong>
      <Button compact aria-label={`複製 ${label}`} onClick={async () => {
        try {
          await navigator.clipboard.writeText(url);
          setMessage('已複製');
        } catch { setMessage('無法存取剪貼簿，請選取下方網址複製。'); }
      }}>複製</Button>
      <span role="status">{message}</span>
    </div>
    <code style={{ overflowWrap: 'anywhere', userSelect: 'all' }}>{url}</code>
  </div>;
}

export function ContractDetail({ contract, title }: { contract: PublicationContract; title: string }) {
  return <details className="admin-details">
    <summary>{title} · {contract.contract_id} v{contract.version}</summary>
    <pre className="resource-text">{JSON.stringify(contract, null, 2)}</pre>
  </details>;
}

export function publicationPaths(projectId: string, alias: string) {
  const project = 'v1/projects/' + encodeURIComponent(projectId);
  const agent = project + '/agents/' + encodeURIComponent(alias);
  return [
    ['Agent Card URL', agent + '/.well-known/agent-card.json'],
    ['HTTP 基底', agent + '/http'],
    ['JSON-RPC URL', agent + '/a2a'],
    ['MCP URL', project + '/mcp'],
  ];
}

export function PublicationDirectory({ settings, publications, projectId }: {
  projectId: string;
  settings: PublicationSettings; publications?: EffectivePublication[];
}) {
  const [input, setInput] = useState(() => new URL('./', document.baseURI).href);
  const base = publicBase(input);
  if (!settings.aliases?.length && !publications?.length) return null;
  return <section className="ag-stack" style={{ minWidth: 0, overflowWrap: 'anywhere' }}>
    <h3>正式發布與串接資訊</h3>
    {publications?.length ? <>
      <TextField label="公開基底 URL" type="url" value={input} onChange={event => setInput(event.target.value)}
        hint="預設使用工作台所在位置。若對外網址不同，請填入包含部署前綴的公開基底，僅供本頁組合網址。" />
      {!base && <p role="alert">請填入不含帳密、查詢參數與片段的 HTTP 或 HTTPS 網址。</p>}
      <p>請向專案管理者申請具目標權限的消費端 Key，或向企業身分提供者取得服務權杖，以 Bearer 認證呼叫。</p>
    </> : <p>目前沒有可供串接的正式目標。</p>}
    {publications?.map(item => <details key={item.alias} className="admin-details">
      <summary>{item.alias} · {item.target.type} {item.target.id} · v{item.revision}</summary>
      <div className="ag-stack">
        <p>MCP 工具名稱 <code>{item.tool_name}</code></p>
        {base && publicationPaths(projectId, item.alias).map(([label, path]) =>
          <CopyURL key={base + path} label={label} url={base + path} />)}
        <ContractDetail title="核准契約與輸入輸出 Schema" contract={item.contract} />
        {(['input_schema', 'output_schema'] as const).map(key => <div key={key}>
          <strong>{key === 'input_schema' ? '輸入' : '輸出'}範例</strong>
          {item.contract[key].examples?.length
            ? <pre className="resource-text">{JSON.stringify(item.contract[key].examples, null, 2)}</pre>
            : <p className="ag-hint">核准的 Schema 未提供範例。</p>}
        </div>)}
      </div>
    </details>)}
  </section>;
}
