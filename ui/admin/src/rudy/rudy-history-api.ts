import { json } from '../api';
import type { AdminRequest } from '../api';

export type RudyEvidenceRef =
  | { kind: 'model'; project_id?: string; provider_id: string; model_id: string }
  | { kind: 'task'; project_id?: string; work_id: string; attempt_id?: string }
  | { kind: 'sandbox'; project_id: string; work_id: string }
  | { kind: 'gateway'; work_id: string };

export interface RudyConversation {
  conversation_id: string;
  workspace_id: string;
  project_id?: string;
  has_evidence: boolean;
  created_at: string;
  updated_at: string;
}

export interface RudyExchange {
  work_id: string;
  question: string;
  answer: string;
  created_at: string;
}

export type RudyConversationDetail = RudyConversation & { exchanges: RudyExchange[] };

export interface RudyEvidenceFact { name: string; value: string }

export interface RudyEvidenceSummary {
  evidence: RudyEvidenceRef;
  checked: RudyEvidenceFact[];
  results: RudyEvidenceFact[];
  pending: string[];
  sandbox_source?: { workspace_id: string; project_id: string; resource_id: string };
}

export interface RudyHandoffPreview {
  preview_token: string;
  expires_at: string;
  summary: RudyEvidenceSummary;
}

export interface RudyHandoff {
  handoff_id: string;
  created_at: string;
  summary: RudyEvidenceSummary;
}

export function rudyHistoryAPI(request: AdminRequest, workspace: string, project?: string) {
  const root = `/workspaces/${encodeURIComponent(workspace)}/rudy`;
  const conversations = `${root}/conversations`;
  const conversation = (id: string) => `${conversations}/${encodeURIComponent(id)}`;
  const scoped = (path: string, before?: string) => {
    const query = new URLSearchParams();
    if (project) query.set('project_id', project);
    if (before) query.set('before', before);
    return query.size ? `${path}?${query}` : path;
  };
  return {
    list: (before?: string, signal?: AbortSignal) => request<{ conversations: RudyConversation[]; next_before?: string }>(
      scoped(conversations, before), { signal }),
    create: (evidence?: RudyEvidenceRef, signal?: AbortSignal) => request<RudyConversation>(scoped(conversations),
      { ...json('POST', { evidence }), signal }),
    get: (id: string, signal?: AbortSignal) => request<RudyConversationDetail>(scoped(conversation(id)), { signal }),
    remove: (id: string) => request<void>(scoped(conversation(id)), { method: 'DELETE' }),
    evidence: (id: string, signal?: AbortSignal) => request<RudyEvidenceSummary>(scoped(`${conversation(id)}/evidence`), { signal }),
    preview: (id: string) => request<RudyHandoffPreview>(scoped(`${conversation(id)}/handoff-preview`), { method: 'POST' }),
    share: (id: string, token: string) => request<RudyHandoff>(scoped(`${conversation(id)}/handoffs`), json('POST', { preview_token: token })),
    handoff: (id: string, signal?: AbortSignal) => request<RudyHandoff>(scoped(`${root}/handoffs/${encodeURIComponent(id)}`), { signal }),
  };
}
