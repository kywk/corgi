import type { components } from '../generated/api-types';
import { scope } from '../i18n';

const t = scope('upstream');

export type UpstreamAgentSummary = components['schemas']['UpstreamAgentSummary'];
export type UpstreamAgentDetail = components['schemas']['UpstreamAgentDetail'];
export type UpstreamAgentCredential = components['schemas']['UpstreamAgentCredential'];
export type IssuedUpstreamAgentCredential = components['schemas']['IssuedUpstreamAgentCredential'];
export type ProbeUpstreamAgentResponse = components['schemas']['ProbeUpstreamAgentResponse'];
export type UpstreamAuthType = components['schemas']['UpstreamAuthType'];
export type UpstreamAuthConfig = components['schemas']['UpstreamAuthConfig'];
export type UpstreamConnectionMode = components['schemas']['UpstreamConnectionMode'];
export type UpstreamAgentRole = components['schemas']['UpstreamAgentRole'];
export type UpstreamCardCheck = components['schemas']['UpstreamCardCheck'];
export type AgentMount = components['schemas']['AgentMount'];
export type MountResource = components['schemas']['MountResource'];
export type AgentResource = components['schemas']['AgentResource'];
export type AgentResourceVersion = components['schemas']['AgentResourceVersion'];
export type UpstreamCrewMember = components['schemas']['UpstreamCrewMember'];

export function credentialState(
  cred: UpstreamAgentCredential,
  now = Date.now(),
): 'active' | 'revoked' | 'expired' {
  if (cred.revokedAt) return 'revoked';
  if (Date.parse(cred.expiresAt) <= now) return 'expired';
  return 'active';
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
    t('skill.path'),
    t('skill.role', { role }),
    t('skill.tools', { tools }),
    '',
    t('skill.step1'),
    t('skill.step2'),
    t('skill.step3'),
  ].join('\n');
}
