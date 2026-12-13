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

export type ConsumerAction = "discover" | "invoke" | "read" | "resume" | "cancel";

export interface ConsumerConfig {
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
  issuer?: string;
  client_id?: string;
  enabled: boolean;
  actions: ConsumerAction[];
  targets: string[];
}

export type KeyEnvironment = "prod" | "non_prod";
export type KeyStatus = "active" | "suspended" | "expired" | "revoked";
export type KeyHandoverState = "none" | "pending" | "suspended_pending";

export interface ProjectKey {
  id: string;
  workspace_id: string;
  project_id: string;
  name: string;
  created_at: string;
  expires_at: string | null;
  revoked_at: string | null;
  last_used_at: string | null;
  lineage_id: string;
  supersedes_key_id: string | null;
  revoke_after: string | null;
  environment: KeyEnvironment;
  owner_actor_id: string;
  owning_team: string;
  description: string | null;
  status: KeyStatus;
  suspended_reason: string | null;
  handover_state: KeyHandoverState;
  rate_limit_rps: number;
  max_concurrency: number;
  [key: string]: unknown;
}

export interface IssuedProjectKey {
  key: ProjectKey;
  token: string;
}

export interface CreateKeyRequest {
  name: string;
  environment: KeyEnvironment;
  owner_actor_id: string;
  owning_team: string;
  description?: string;
  expires_at?: string;
  rate_limit_rps?: number;
  max_concurrency?: number;
}

export interface UpdateKeyRequest {
  owner_actor_id?: string;
  owning_team?: string;
  description?: string | null;
  rate_limit_rps?: number;
  max_concurrency?: number;
}

export interface RotateKeyRequest {
  expires_at?: string;
  overlap_days?: number;
}

export interface ClaimKeyRequest {
  owning_team?: string;
}

export type KeyRequestStatus = "pending" | "approved" | "rejected" | "expired" | "issued";

export interface KeyRequest {
  id: string;
  workspace_id: string;
  project_id: string;
  name: string;
  environment: KeyEnvironment;
  owner_actor_id: string;
  owning_team: string;
  description: string | null;
  expires_at: string | null;
  replaces_lineage_id: string | null;
  status: KeyRequestStatus;
  requested_by: string;
  decided_by: string | null;
  decided_at: string | null;
  reason: string | null;
  request_expires_at: string;
  key_id: string | null;
  [key: string]: unknown;
}

export interface CreateKeyRequestInput {
  name: string;
  environment: KeyEnvironment;
  owner_actor_id: string;
  owning_team: string;
  description?: string;
  expires_at?: string;
  replaces_lineage_id?: string;
}

export interface ListKeyRequestsQuery {
  workspaceId?: string;
  projectId?: string;
  status?: KeyRequestStatus;
}
