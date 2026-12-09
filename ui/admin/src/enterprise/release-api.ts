import { AdminError, agentConfigJSON, json, readAgentConfig } from '../api';
import type { AdminRequest, AdminScope } from '../api';
import type { Governance, ReleaseConfig, ReleaseDraft, ReleaseDrafts, ReleasePreflight, ReleaseReview, ReleaseRevision, ReleaseTarget, ReleaseVersions } from './model';

function releasePath(target: ReleaseTarget) {
  const agent = encodeURIComponent(target.agent_id);
  if (!target.project_id || !target.workspace_id) return `/company-agents/${agent}`;
  const project = encodeURIComponent(target.project_id);
  const workspace = encodeURIComponent(target.workspace_id);
  return `/workspaces/${workspace}/projects/${project}/agents/${agent}`;
}

const expected = (draft: Pick<ReleaseDraft, 'draft_version'>) => ({ expected_draft_version: draft.draft_version });

export function releaseGovernance<Settings = ReleaseConfig>(
  request: AdminRequest, path = releasePath, read = readAgentConfig,
): Governance<Settings> {
  const draftPath = (target: ReleaseTarget, draft: string) => `${path(target)}/drafts/${encodeURIComponent(draft)}`;
  return {
    agentResourceRequest: request,
    versions: async (target, signal, options) => {
      const params = new URLSearchParams();
      if (options?.before) params.set('before_revision', String(options.before));
      if (options?.limit) params.set('limit', String(options.limit));
      const result = await request<ReleaseVersions<Settings>>(
        `${path(target)}/revisions${params.size ? `?${params}` : ''}`, { signal }, read);
      return { ...result, current_revision: result.revisions[0]?.revision };
    },
    version: (target, revision, linked, signal) => request<ReleaseRevision<Settings>>(
      `${path(target)}/${linked ? 'agent-revisions' : 'revisions'}/${revision}`, { signal }, read),
    drafts: (target, signal, options) => request<ReleaseDrafts<Settings>>(
      `${path(target)}/drafts${options?.before ? `?before_draft_id=${encodeURIComponent(options.before)}` : ''}`,
      { signal }, read),
    draft: (target, id, signal) => request<ReleaseDraft<Settings>>(draftPath(target, id), { signal }, read),
    save: (target, editor, draft, signal) => {
      const { settings, change_reason_code } = editor;
      return draft
        ? request<ReleaseDraft<Settings>>(draftPath(target, draft.draft_id), {
          ...agentConfigJSON('PATCH', { ...expected(draft), settings, change_reason_code }), signal,
        }, read)
        : request<ReleaseDraft<Settings>>(`${path(target)}/drafts`, {
          ...agentConfigJSON('POST', { base_revision: editor.base_revision ?? 0, settings, change_reason_code }), signal,
        }, read);
    },
    preflight: (target, draft, signal) => request<ReleasePreflight>(`${draftPath(target, draft.draft_id)}/preflight`, {
      ...json('POST', expected(draft)), signal,
    }, read),
    review: async (target, draft, decision, signal) => {
      const review = await request<ReleaseReview>(`${draftPath(target, draft.draft_id)}/${decision}`, {
        ...json('POST', expected(draft)), signal,
      });
      return { ...draft, review, state: review.reason_code };
    },
    publish: (target, draft, signal) => request<ReleaseRevision<Settings>>(`${draftPath(target, draft.draft_id)}/publish`, {
      ...json('POST', expected(draft)), signal,
    }, read),
    restore: (target, revision, baseRevision, signal) => request<ReleaseDraft<Settings>>(`${path(target)}/revisions/${revision}/restore`, {
      ...json('POST', { base_revision: baseRevision, change_reason_code: 'restore_previous_configuration' }), signal,
    }, read),
    rebase: (target, draft, baseRevision, signal) => request<ReleaseDraft<Settings>>(draftPath(target, draft.draft_id), {
      ...json('PATCH', { ...expected(draft), base_revision: baseRevision }), signal,
    }, read),
  };
}

export async function releaseEnabled(request: AdminRequest, scope: AdminScope | undefined, signal: AbortSignal) {
  const path = scope?.workspace_id && scope?.project_id
    ? `/workspaces/${encodeURIComponent(scope.workspace_id)}/projects/${encodeURIComponent(scope.project_id)}/release-governance`
    : '/release-governance';
  try {
    return (await request<{ enabled: boolean }>(path, { signal })).enabled;
  } catch (error) {
    if (error instanceof AdminError && [403, 404, 501].includes(error.status)) return false;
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
