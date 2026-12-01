import { AdminError, agentConfigJSON, json, readAgentConfig } from '../api';
import type { AdminRequest } from '../api';
import type { Governance, ReleaseDraft, ReleaseDrafts, ReleasePreflight, ReleaseReview, ReleaseRevision, ReleaseTarget, ReleaseVersions } from './model';

function releasePath(target: ReleaseTarget) {
  const agent = encodeURIComponent(target.agent_id);
  if (!target.project_id) return `/company-agents/${agent}`;
  const project = encodeURIComponent(target.project_id);
  const workspace = encodeURIComponent(target.workspace_id ?? '');
  return `/projects/${project}/workspaces/${workspace}/agents/${agent}`;
}

function draftPath(target: ReleaseTarget, draft: string) {
  return `${releasePath(target)}/drafts/${encodeURIComponent(draft)}`;
}

const expected = (draft: ReleaseDraft) => ({ expected_draft_version: draft.draft_version });

export function releaseGovernance(request: AdminRequest): Governance {
  return {
    agentResourceRequest: request,
    versions: async (target, signal, options) => {
      const params = new URLSearchParams();
      if (options?.before) params.set('before_revision', String(options.before));
      if (options?.limit) params.set('limit', String(options.limit));
      const result = await request<ReleaseVersions>(
        `${releasePath(target)}/revisions${params.size ? `?${params}` : ''}`, { signal }, readAgentConfig);
      return { ...result, current_revision: result.revisions[0]?.revision };
    },
    version: (target, revision, linked, signal) => request<ReleaseRevision>(
      `${releasePath(target)}/${linked ? 'agent-revisions' : 'revisions'}/${revision}`, { signal }, readAgentConfig),
    drafts: (target, signal, options) => request<ReleaseDrafts>(
      `${releasePath(target)}/drafts${options?.before ? `?before_draft_id=${encodeURIComponent(options.before)}` : ''}`,
      { signal }, readAgentConfig),
    draft: (target, id, signal) => request<ReleaseDraft>(draftPath(target, id), { signal }, readAgentConfig),
    save: (target, editor, draft, signal) => {
      const { settings, change_reason_code } = editor;
      return draft
        ? request<ReleaseDraft>(draftPath(target, draft.draft_id), {
          ...agentConfigJSON('PATCH', { ...expected(draft), settings, change_reason_code }), signal,
        }, readAgentConfig)
        : request<ReleaseDraft>(`${releasePath(target)}/drafts`, {
          ...agentConfigJSON('POST', { base_revision: editor.base_revision ?? 0, settings, change_reason_code }), signal,
        }, readAgentConfig);
    },
    preflight: (target, draft, signal) => request<ReleasePreflight>(`${draftPath(target, draft.draft_id)}/preflight`, {
      ...json('POST', expected(draft)), signal,
    }, readAgentConfig),
    review: async (target, draft, decision, signal) => {
      const review = await request<ReleaseReview>(`${draftPath(target, draft.draft_id)}/${decision}`, {
        ...json('POST', expected(draft)), signal,
      });
      return { ...draft, review, state: review.reason_code };
    },
    publish: (target, draft, signal) => request<ReleaseRevision>(`${draftPath(target, draft.draft_id)}/publish`, {
      ...json('POST', expected(draft)), signal,
    }, readAgentConfig),
    restore: (target, revision, baseRevision, signal) => request<ReleaseDraft>(`${releasePath(target)}/revisions/${revision}/restore`, {
      ...json('POST', { base_revision: baseRevision, change_reason_code: 'restore_previous_configuration' }), signal,
    }, readAgentConfig),
    rebase: (target, draft, baseRevision, signal) => request<ReleaseDraft>(draftPath(target, draft.draft_id), {
      ...json('PATCH', { ...expected(draft), base_revision: baseRevision }), signal,
    }, readAgentConfig),
  };
}

export async function releaseEnabled(request: AdminRequest, project: string | undefined, signal: AbortSignal) {
  const path = project ? `/projects/${encodeURIComponent(project)}/release-governance` : '/release-governance';
  try {
    return (await request<{ enabled: boolean }>(path, { signal })).enabled;
  } catch (error) {
    // E1 Gateways lack this route. The catalog and assignments still recheck their own grants.
    if (error instanceof AdminError && error.status === 404) return false;
    throw error;
  }
}

export async function releaseTargetEnabled(governance: Governance, target: ReleaseTarget, signal: AbortSignal) {
  try {
    return (await governance.versions(target, signal, { limit: 1 })).governance_enabled;
  } catch (error) {
    if (error instanceof AdminError && error.status === 404) return false;
    throw error;
  }
}
