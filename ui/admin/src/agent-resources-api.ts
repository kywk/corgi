import { AdminError, describeAdminError, json } from './api';
import type { AdminActor, AdminGrant, AdminRequest, AdminRole, AdminScope } from './api';
import { downloadPackageAttachment, resourcePackageAPI, selectedPackageFiles } from './agent-resource-package-api';
import type { PackageDownload } from './agent-resource-package-api';
import type { PackageFiles, ResourcePackage } from './agent-resource-package';
import { hasGrant, managementRoles, platformRoles } from './enterprise/model';

export type ResourceKind = 'harness' | 'skill';
export type ResourceStatus = 'active' | 'archived';
export type ResourceAccess = 'manage' | 'read';

export interface ResourceSettings {
  slug: string;
  name: string;
  description: string;
  content_format: 'text/plain';
  text_body: string;
  required_tools: string[];
  package?: ResourcePackage;
  [downloadPackageAttachment]?: PackageDownload;
}

interface ResourceEvent {
  actor: AdminActor;
  at: string;
  change_reason_code: string;
}

export interface AgentResource extends Pick<ResourceSettings, 'slug' | 'name' | 'description'> {
  resource_id: string;
  scope: 'platform' | 'project';
  project_id?: string;
  kind: ResourceKind;
  status: ResourceStatus;
  latest_revision: number;
  created_at: string;
  archive?: ResourceEvent;
}

export interface ResourceProblem {
  code: string;
  field?: string;
  limit_bytes?: number;
  actual_bytes?: number;
}

interface ResourcePreflight {
  preflight_id: string;
  resource_id: string;
  base_revision: number;
  draft_version: number;
  at: string;
  review_required: boolean;
  blockers: ResourceProblem[];
  rudy_evidence?: import('./rudy-sandbox-api').ResourceEvidence;
}

export interface ResourceReview extends ResourceEvent {
  resource_id: string;
  draft_version: number;
  preflight_id: string;
  scope: AdminScope;
  decision: 'approved' | 'rejected';
}

export interface ResourceDraft {
  resource_id: string;
  base_revision: number;
  draft_version: number;
  settings: ResourceSettings;
  text_sha256: string;
  text_size_bytes: number;
  author: AdminActor;
  updated_at: string;
  change_reason_code: string;
  state: 'draft' | ResourceReview['decision'];
  review_required: boolean;
  rudy_evidence_required?: boolean;
  preflight?: ResourcePreflight;
  review?: ResourceReview;
}

export interface ResourceVersion extends Pick<ResourceSettings, 'slug' | 'name' | 'description' | 'content_format'> {
  resource_id: string;
  revision: number;
  previous_revision: number;
  draft_version: number;
  status: 'published' | 'revoked';
  text_sha256: string;
  text_size_bytes: number;
  author: AdminActor;
  published_by: AdminActor;
  published_at: string;
  change_reason_code: string;
  settings?: ResourceSettings;
  review?: ResourceReview;
  rudy_evidence?: import('./rudy-sandbox-api').ResourceEvidence;
  revocation?: ResourceEvent;
  content_purged?: boolean;
}

export interface ResourceFilters {
  kind?: ResourceKind;
  status?: ResourceStatus;
  q?: string;
  cursor?: string;
}

export interface ResourceEdit {
  settings: ResourceSettings;
  change_reason_code: string;
  [selectedPackageFiles]?: PackageFiles;
}

const readers: readonly AdminRole[] = ['auditor', 'operator'];

export function resourceLibraryAccess(grants: AdminGrant[], projectId?: string): ResourceAccess | undefined {
  const scope = { project_id: projectId };
  if (hasGrant(grants, projectId ? managementRoles : platformRoles, scope)) return 'manage';
  if (hasGrant(grants, readers, scope)) return 'read';
}

export function canBrowseProjectResources(grants: AdminGrant[]) {
  return grants.some(grant => !grant.scope.workspace_id && readers.includes(grant.role));
}

const settingsLabels = {
  name: '名稱', slug: 'Slug', description: '用途', required_tools: '必要工具', text_body: '正文', package: 'Skill 套件',
};
export const resourceFields = Object.keys(settingsLabels) as (keyof typeof settingsLabels)[];
export const resourceFieldLabel = (field: keyof typeof settingsLabels) => settingsLabels[field];
export const resourceSettingField = (path?: string) => resourceFields.find(name =>
  path === '/settings/' + name || path?.startsWith('/settings/' + name + '/'));
export const resourceKindLabel: Record<ResourceKind, string> = { harness: 'Harness', skill: 'Skill' };
export const resourceStatusLabel: Record<ResourceStatus, string> = { active: '使用中', archived: '已封存' };

const resourceErrors: Record<string, string> = {
  invalid_request: '欄位格式有誤。請檢查輸入或篩選條件。',
  version_conflict: '資源或草稿已被更新。請重新載入並核對目前版本。',
  invalid_state: '目前狀態無法進行這項操作。請重新載入並確認草稿與覆核狀態。',
  policy_denied: '這項操作未通過目前政策。請檢查必要工具或發布治理設定。',
  idempotency_conflict: '這次操作與 Gateway 已接受的操作不同。請重新載入確認結果。',
  resource_archived: '資源已封存。',
  resource_revoked: '此版本已撤銷。',
  resource_content_too_large: '內容超出位元組上限。',
  resource_digest_mismatch: 'SHA-256 或位元組數與清單不符。請核對套件清單及原始檔案。',
  resource_attachment_missing: '附件尚未驗證。請上傳這版草稿所宣告的原始檔案。',
  rudy_evidence_required: '請在隔離試跑取得目前設定的通過證據。',
  rudy_plan_required: '請先在隔離試跑儲存發布必要案例。',
};

export function resourceProblemText({ code, field, limit_bytes, actual_bytes }: ResourceProblem) {
  const fieldName = resourceSettingField(field);
  const label = fieldName ? resourceFieldLabel(fieldName) : field === '/change_reason_code' ? '變更原因代碼' : field;
  const message = resourceErrors[code] ?? code;
  const limit = limit_bytes === undefined ? '' : `（上限 ${limit_bytes} 位元組${actual_bytes === undefined ? '' : `，目前 ${actual_bytes} 位元組`}）`;
  return `${label ? `${label} · ` : ''}${message}${limit}`;
}

export function describeResourceError(error: unknown) {
  return error instanceof AdminError && error.code && (resourceErrors[error.code] || error.details?.field)
    ? resourceProblemText({ ...error.details, code: error.code }) : describeAdminError(error);
}

export function resourceNeedsReload(error: unknown) {
  return error instanceof AdminError && (error.status === 403 || error.status === 404 ||
    error.status === 409 && error.code !== 'resource_digest_mismatch' && error.code !== 'resource_attachment_missing');
}

export function agentResourcesAPI(request: AdminRequest, projectId?: string) {
  const scope = projectId ? `/projects/${encodeURIComponent(projectId)}` : '';
  const collection = `${scope}/agent-resources`;
  const resource = (id: string) => `${collection}/${encodeURIComponent(id)}`;
  const draft = (id: string) => `${resource(id)}/draft`;
  const packages = resourcePackageAPI(request, resource);
  return {
    packages,
    async governance(signal: AbortSignal) {
      return (await request<{ enabled: boolean }>(`${scope}/release-governance`, { signal })).enabled;
    },
    list({ kind, status, q, cursor }: ResourceFilters, signal: AbortSignal) {
      const query = new URLSearchParams();
      for (const [key, value] of Object.entries({ kind, status, q, cursor })) {
        if (value) query.set(key, value);
      }
      return request<{ resources: AgentResource[]; next_cursor?: string }>(`${collection}${query.size ? `?${query}` : ''}`, { signal });
    },
    get: (id: string, signal: AbortSignal) => request<AgentResource>(resource(id), { signal }),
    async create(kind: ResourceKind, edit: ResourceEdit, idempotency_key: string, rudy_evidence_required?: true) {
      const result = await request<{ resource: AgentResource; draft: ResourceDraft }>(
        collection, json('POST', { kind, ...edit, idempotency_key, rudy_evidence_required }));
      packages.keepFiles(result.draft.resource_id, result.draft.settings.package, edit[selectedPackageFiles]);
      return result;
    },
    async draft(id: string, signal: AbortSignal) {
      try {
        return await request<ResourceDraft>(draft(id), { signal });
      } catch (error) {
        if (error instanceof AdminError && error.status === 404 && error.code === 'not_found') return null;
        throw error;
      }
    },
    async save(id: string, base_revision: number, expected_draft_version: number, edit: ResourceEdit) {
      const saved = await request<ResourceDraft>(draft(id), json('PUT', { base_revision, expected_draft_version, ...edit }));
      packages.keepFiles(id, saved.settings.package, edit[selectedPackageFiles]);
      return saved;
    },
    preflight: (id: string, expected_draft_version: number) =>
      request<ResourcePreflight>(`${draft(id)}/preflight`, json('POST', { expected_draft_version })),
    review: (id: string, decision: 'approve' | 'reject', expected_draft_version: number, preflight_id: string) =>
      request<ResourceReview>(`${draft(id)}/${decision}`, json('POST', { expected_draft_version, preflight_id })),
    publish: (id: string, expected_draft_version: number, idempotency_key: string, preflight_id?: string) =>
      request<ResourceVersion>(`${resource(id)}/publish`, json('POST', { expected_draft_version, idempotency_key, preflight_id })),
    versions: (id: string, before: number | undefined, signal: AbortSignal) =>
      request<{ versions: ResourceVersion[]; next_before_revision?: number }>(
        `${resource(id)}/versions${before ? `?before_revision=${before}` : ''}`, { signal }),
    async version(id: string, revision: number, signal: AbortSignal) {
      return packages.withDownload(await request<ResourceVersion>(`${resource(id)}/versions/${revision}`, { signal }));
    },
    archive: (id: string, change_reason_code: string, idempotency_key: string) =>
      request<AgentResource>(`${resource(id)}/archive`, json('POST', { change_reason_code, idempotency_key })),
  };
}

export type AgentResourcesAPI = ReturnType<typeof agentResourcesAPI>;
