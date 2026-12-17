import type { TokenProvider } from "../auth.js";
import type { FetchLike, RequestOptions, RetryPolicy } from "../types.js";

export interface CorgiAdminClientOptions {
  /**
   * Gateway public base URL (including any deployment prefix).
   */
  baseUrl: string;
  /**
   * Optional Bearer token provider (e.g. bootstrap token).
   * Can be omitted when using session cookie login (`loginWithToken` / `loginWithLdap`).
   */
  tokenProvider?: TokenProvider;
  /**
   * Optional `Origin` header (`scheme://host[:port]`) sent on admin requests when using session cookies.
   */
  origin?: string;
  /**
   * Custom fetch implementation. Defaults to global `fetch`.
   */
  fetch?: FetchLike;
  /**
   * Allow `http://` baseUrl (for local testing only). Default: `false`.
   */
  allowInsecureHttp?: boolean;
  /**
   * Retry policy for retryable admin `GET` requests.
   */
  retryPolicy?: RetryPolicy;
}

export interface AdminRequestOptions extends RequestOptions {
  /**
   * Optional per-request `Origin` header override.
   */
  origin?: string;
}

export interface LoginWithTokenOptions extends AdminRequestOptions {
  /**
   * Required when logging in with an emergency operator token.
   */
  reason?: string;
}

export interface AdminActor {
  kind: string;
  id: string;
  role?: string;
}

export interface RoleAssignmentScope {
  workspace_id?: string;
  project_id?: string;
}

export interface RoleAssignment {
  id: string;
  role: string;
  scope: RoleAssignmentScope;
  permissions?: string[];
  revision?: number;
  actions?: string[];
  revoked_at?: string | null;
}

export interface AdminWorkspaceSummary {
  id: string;
  project_ids: string[];
}

export interface AdminSession {
  actor: AdminActor;
  assignments: RoleAssignment[];
  workspaces?: AdminWorkspaceSummary[];
}

export type ConsumerAction =
  | "discover" | "invoke" | "read" | "resume" | "cancel"
  | "requestAgent" | "registerSkill" | "registerHarness";

export interface ConsumerConfig {
  accessClient?: string;
  consumer_id: string;
  workspace_id?: string;
  project_id?: string;
  issuer?: string;
  client_id?: string;
  enabled: boolean;
  actions: ConsumerAction[];
  targets: string[];
  [key: string]: unknown;
}

export interface PutConsumerRequest {
  accessClient?: string;
  issuer?: string;
  client_id?: string;
  enabled: boolean;
  actions: ConsumerAction[];
  targets: string[];
}

export type KeyEnvironment = "prod" | "non_prod";
export type KeyStatus = "active" | "suspended" | "expired" | "revoked";
export interface Revision {
  revision: number;
}
export interface Grant {
  projectId: string;
  enabled: boolean;
  actions: ConsumerAction[];
  targets: string[];
  createSubproject: boolean;
}
export interface AccessClient {
  accessClient: string;
  name: string;
  enabled: boolean;
  grants: Grant[];
}
export interface AccessClientList extends Revision {
  items: AccessClient[];
}
export type PutAccessClientRequest = Omit<AccessClient, "accessClient"> & Revision;
export type AccessClientResult = AccessClient & Revision;

export interface CreateKeyRequest extends Revision {
  accessClient?: string;
  name: string;
  environment: KeyEnvironment;
  owner: string;
  owningTeam: string;
  description?: string | null;
  expiresAt?: string | null;
  grants: Grant[];
  rateLimitRps?: number;
  maxConcurrency?: number;
}
export type UpdateKeyRequest = Revision & Partial<Omit<CreateKeyRequest, "environment" | "accessClient">>;
export interface WorkspaceKey extends CreateKeyRequest {
  id: string;
  workspaceId: string;
  lineageId: string;
  status: KeyStatus;
  handoverState: string;
  maskedKey: string;
  createdAt: string;
  lastUsedAt?: string | null;
}
/** settings.read returns response-local row IDs and omits management identifiers. */
export interface WorkspaceKeySummary
  extends Pick<WorkspaceKey, "id" | "workspaceId" | "environment" | "name" | "status" | "createdAt"> {
  expiresAt: string | null;
  lastUsedAt: string | null;
  revokedAt: string | null;
  grants: Array<Pick<Grant, "projectId" | "enabled"> & { actions: []; targets: [] }>;
}
export interface IssuedWorkspaceKey {
  key: WorkspaceKey;
  token: string;
}
export interface RotateKeyRequest extends Revision {
  expiresAt?: string;
  overlapDays?: number;
}
export interface KeyAction extends Revision {
  reason: string;
}
export type KeyRequestStatus = "pending" | "approved" | "rejected" | "expired" | "issued";
export interface CreateKeyRequestInput extends CreateKeyRequest {
  replacesLineageId?: string;
}
export interface KeyRequest extends CreateKeyRequestInput {
  id: string;
  workspaceId: string;
  keyId: string | null;
  status: KeyRequestStatus;
  requestedBy: string;
  decidedBy?: string | null;
  reason?: string | null;
}
export interface Page<T> extends Revision {
  items: T[];
  next_cursor?: string;
}
export interface ListKeyRequestsQuery {
  status?: KeyRequestStatus;
  cursor?: string;
}
export interface AvailabilityUpdate extends Revision {
  enabled: boolean;
}
export interface AvailabilityResult extends Revision {
  enabled?: boolean;
  available?: boolean;
  reason?: string | null;
}

export interface AdminSubprojectList extends Revision {
  limit: number;
  activeCount: number;
  pendingCount: number;
  latestRejection?: { at: string; code: string };
  clients: SubprojectClientPolicy[];
  subprojects: AdminSubproject[];
}

export interface SubprojectClientPolicy extends Revision {
  accessClient: string;
  name: string;
  createSubproject: boolean;
  rateLimit: number;
}

export type AdminSubproject = import("../subprojects.js").SubprojectSummary & {
  workspaceId: string;
  accessClient: string;
  createdAt: string;
  lastUsedAt: string | null;
};

export type SubprojectPolicyUpdate = Revision & (
  | { limit: number; accessClient?: never; createSubproject?: never }
  | { limit?: number; accessClient: string; createSubproject: boolean }
);

export interface SubprojectRateLimitUpdate extends Revision {
  rateLimit: number;
}

export interface SubprojectPolicyResult extends Revision {
  auditId: string;
}

export interface SubprojectBindingInput {
  name: string;
  publicationId: string;
  publicationRevision: number;
  enabled: boolean;
}

export interface SubprojectBindingsRequest extends Revision {
  accessClient?: string;
  projectId: string;
  bindings: SubprojectBindingInput[];
}

export interface SubprojectBindingsResult extends Revision {
  projectId: string;
  previewHash: string;
  publications: {
    publicationId: string;
    publicationRevision: number;
    alias: string;
    agentId: string;
    providerId?: string;
    modelId?: string;
  }[];
  bindings: {
    name: string;
    requirementId: string;
    requirementRevision: number;
    skills: string[];
    enabled: boolean;
    missing: string[];
    proposed?: SubprojectBindingInput;
    bindingId?: string;
    bindingRevision?: number;
    publicationId?: string;
    publicationRevision?: number;
  }[];
}

export type AdminSubprojectSummary = import("../subprojects.js").SubprojectSummary;
export interface AdminSubprojectRename extends Revision { name: string }
export interface AdminSubprojectArchive extends Revision { reason: string }

export interface SubprojectAccessImpact {
  projectId: string;
  derived: boolean;
  independent: boolean;
  denied: boolean;
}
export interface SubprojectGrant extends Revision, SubprojectAccessImpact {
  grantId: string;
  sourceWorkspaceId: string;
  accessClient: string;
  rename: boolean;
  archive: boolean;
}
export type SubprojectGrantUpdate = Pick<SubprojectGrant,
  "revision" | "independent" | "denied" | "rename" | "archive"> & { reason: string };
export type SubprojectGrantCreate = SubprojectGrantUpdate &
  Pick<SubprojectGrant, "sourceWorkspaceId" | "accessClient">;

export interface SubprojectBatchItem extends SubprojectBindingsRequest { activate: boolean }
export interface SubprojectBatchPreview { items: SubprojectBatchItem[] }
export interface SubprojectBatchApply {
  batchId: string;
  items: (SubprojectBatchItem & { previewHash: string })[];
}
export type SubprojectBatchRow<Applied extends boolean = boolean> = { index: number; projectId: string } & (
  | { result: SubprojectBindingsResult & { activated: boolean } &
      (Applied extends true ? { auditId: string } : {}); error?: never }
  | { error: { code: string; message: string }; result?: never }
);
export interface SubprojectBatchResult<Applied extends boolean = boolean> {
  batchId: string;
  results: SubprojectBatchRow<Applied>[];
}

export interface SubprojectTransferDecision {
  epoch: number;
  revision: number;
  reason: string;
}

export interface SubprojectTransferRequest extends SubprojectTransferDecision {
  targetWorkspaceId: string;
  acceptImmediately: boolean;
}

export interface SubprojectTransferOptions extends AdminRequestOptions {
  idempotencyKey: string;
}

export interface SubprojectTransferPreview {
  targets: string[];
  canAcceptImmediately: string[];
  epoch: number;
  revision: number;
  runningTasks: number;
  requirements: number;
}

export interface SubprojectTransfer extends SubprojectTransferDecision {
  transferId: string;
  projectId: string;
  sourceWorkspaceId: string;
  targetWorkspaceId: string;
  status: "pending" | "accepted" | "rejected" | "cancelled";
  decisionReason: string;
  runningTasks: number;
  requirements: number;
}

export interface SubprojectTransferList {
  transfers: SubprojectTransfer[];
}

interface TaskBudgetSubject {
  scope: "workspace" | "key" | "parent" | "child";
  subject_id: string;
  period: "day" | "month";
  currency: string;
}

export interface TaskBudgetQuery extends TaskBudgetSubject {
  at?: string;
}

export interface PutTaskBudgetRequest extends TaskBudgetSubject {
  mode: "hard" | "shadow";
  limit_minor: string;
  expected_version: number;
  reason: string;
}

export interface TaskBudget extends TaskBudgetSubject {
  from: string;
  before: string;
  mode: "none" | "hard" | "shadow";
  limit_minor: string;
  version: number;
  settled_minor: string;
  reserved_minor: string;
  state: "normal" | "hard_limit_reached" | "shadow_limit_reached" | "unpriced";
}
