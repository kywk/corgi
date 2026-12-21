import type { components } from '../generated/api-types';

export type UpstreamAgentSummary = components['schemas']['UpstreamAgentSummary'];
export type UpstreamAgentDetail = components['schemas']['UpstreamAgentDetail'];
export type UpstreamAgentCredential = components['schemas']['UpstreamAgentCredential'];
export type IssuedUpstreamAgentCredential = components['schemas']['IssuedUpstreamAgentCredential'];
export type ProbeUpstreamAgentResponse = components['schemas']['ProbeUpstreamAgentResponse'];
export type UpstreamAuthType = components['schemas']['UpstreamAuthType'];
export type UpstreamAuthConfig = components['schemas']['UpstreamAuthConfig'];
export type UpstreamConnectionMode = components['schemas']['UpstreamConnectionMode'];
export type UpstreamAgentRole = components['schemas']['UpstreamAgentRole'];
export type UpstreamCrewMember = components['schemas']['UpstreamCrewMember'];

export const modeLabels: Record<UpstreamConnectionMode, string> = {
  direct: '直連 Direct',
  outbound: '外連 Outbound',
};

export const roleLabels: Record<UpstreamAgentRole, string> = {
  manager: '工頭 Manager',
  worker: '工班 Worker',
};

export const statusLabels: Record<UpstreamAgentSummary['status'], string> = {
  online: '在線',
  busy: '忙碌',
  offline: '離線',
};

export const authTypeLabels: Record<UpstreamAuthType, string> = {
  none: '無認證 (none)',
  bearer: 'Bearer Token',
  api_key_header: 'API Key Header',
  oauth2_client_credentials: 'OAuth2 Client Credentials',
};

export function formatFreshness(iso?: string | null, now = Date.now()): string {
  if (!iso) return '尚無心跳';
  const ts = Date.parse(iso);
  if (Number.isNaN(ts)) return iso;
  const sec = Math.max(0, Math.floor((now - ts) / 1000));
  if (sec < 60) return `剛剛（${sec} 秒前）`;
  if (sec < 3600) return `${Math.floor(sec / 60)} 分鐘前`;
  if (sec < 86400) return `${Math.floor(sec / 3600)} 小時前`;
  return `${Math.floor(sec / 86400)} 天前`;
}

export function credentialState(
  cred: UpstreamAgentCredential,
  now = Date.now(),
): 'active' | 'revoked' | 'expired' {
  if (cred.revokedAt) return 'revoked';
  if (Date.parse(cred.expiresAt) <= now) return 'expired';
  return 'active';
}

export function gatewayPublicUrl(): string {
  const envUrl =
    typeof import.meta !== 'undefined' && import.meta.env
      ? (import.meta.env.VITE_GATEWAY_PUBLIC_URL as string | undefined)
      : undefined;
  const fallback = typeof location !== 'undefined' ? location.origin : 'https://gateway.example';
  return (envUrl || fallback).replace(/\/+$/, '');
}

export function buildMcpConfigSnippet(opts: {
  gatewayUrl: string;
  role: UpstreamAgentRole;
  name: string;
  token?: string;
}): string {
  return JSON.stringify(
    {
      mcpServers: {
        corgi: {
          command: 'corgi-bridge',
          args: [
            'mcp',
            '--gateway-url',
            opts.gatewayUrl,
            '--role',
            opts.role,
            '--name',
            opts.name,
          ],
          env: {
            CORGI_AGENT_TOKEN: opts.token || '<CORGI_AGENT_TOKEN>',
          },
        },
      },
    },
    null,
    2,
  );
}

export function buildA2AProxySnippet(opts: {
  gatewayUrl: string;
  role: UpstreamAgentRole;
  name: string;
  token?: string;
}): string {
  const tok = opts.token || '<CORGI_AGENT_TOKEN>';
  return [
    `export CORGI_AGENT_TOKEN="${tok}"`,
    `corgi-bridge a2a-proxy \\`,
    `  --gateway-url "${opts.gatewayUrl}" \\`,
    `  --target-url "http://127.0.0.1:8080" \\`,
    `  --role ${opts.role} \\`,
    `  --name "${opts.name}"`,
  ].join('\n');
}

export function buildSkillSnippet(role: UpstreamAgentRole): string {
  const tools =
    role === 'manager'
      ? 'corgi_wait_task, corgi_report_progress, corgi_request_input, corgi_complete_task, corgi_list_workers, corgi_delegate_task'
      : 'corgi_wait_task, corgi_report_progress, corgi_request_input, corgi_complete_task';
  return [
    '# Skill 路徑：skills/corgi-agent/SKILL.md',
    `# 角色：${role}`,
    `# 可用 MCP 工具：${tools}`,
    '',
    '1. 將專案根目錄的 skills/corgi-agent/SKILL.md 掛載或複製到您的開源 Agent Skill 目錄。',
    '2. 依上方 MCP 設定啟動 corgi-bridge mcp，並以環境變數 CORGI_AGENT_TOKEN 傳入憑證（切勿把 Token 寫入 Prompt）。',
    '3. Agent 啟動後依 SKILL.md 持續呼叫 corgi_wait_task 接單，並於完成時呼叫 corgi_complete_task。',
  ].join('\n');
}

export async function copyToClipboard(text: string): Promise<boolean> {
  if (typeof navigator === 'undefined' || !navigator.clipboard?.writeText) return false;
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    return false;
  }
}
