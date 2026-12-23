import { CopyLine } from './components/feedback';
import { useGatewayUrl } from './deployment';

/** 用戶端呼叫時需要的網址。 */
export function DataEndpoints({ projectId, alias }: { projectId: string; alias?: string }) {
  const project = `${useGatewayUrl()}/v1/projects/${encodeURIComponent(projectId)}`;
  return (
    <div className="endpoints">
      {alias && (
        <CopyLine label="A2A Agent Card" value={`${project}/agents/${encodeURIComponent(alias)}/.well-known/agent-card.json`} />
      )}
      <CopyLine label="MCP" value={`${project}/mcp`} />
    </div>
  );
}
