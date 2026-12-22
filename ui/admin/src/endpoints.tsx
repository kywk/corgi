import { CopyLine } from './components/feedback';

export function gatewayUrl(): string {
  const fallback = typeof location === 'undefined' ? 'https://gateway.example' : location.origin;
  return (import.meta.env?.VITE_GATEWAY_PUBLIC_URL || fallback).replace(/\/+$/, '');
}

/** 用戶端呼叫時需要的網址。 */
export function DataEndpoints({ projectId, alias }: { projectId: string; alias?: string }) {
  const project = `${gatewayUrl()}/v1/projects/${encodeURIComponent(projectId)}`;
  return (
    <div className="endpoints">
      {alias && (
        <CopyLine label="A2A Agent Card" value={`${project}/agents/${encodeURIComponent(alias)}/.well-known/agent-card.json`} />
      )}
      <CopyLine label="MCP" value={`${project}/mcp`} />
    </div>
  );
}
