import { resolveBearerToken, type TokenProvider } from "../auth.js";
import { CorgiApiError } from "../errors.js";
import {
  executeHttpRequest,
  joinUrlPath,
  normalizeRetryPolicy,
  validateUrl,
  type NormalizedRetryPolicy,
} from "../http.js";
import type { FetchLike } from "../types.js";
import type {
  AccessClientList,
  TaskBudget, TaskBudgetQuery, PutTaskBudgetRequest,
  AdminSubprojectList,
  SubprojectTransfer, SubprojectTransferList, SubprojectTransferPreview,
  SubprojectTransferDecision, SubprojectTransferRequest, SubprojectTransferOptions,
  AdminSubprojectSummary, AdminSubprojectRename, AdminSubprojectArchive,
  SubprojectGrant, SubprojectGrantCreate, SubprojectGrantUpdate, SubprojectAccessImpact,
  SubprojectBatchPreview, SubprojectBatchApply, SubprojectBatchResult,
  SubprojectBindingsRequest,
  SubprojectBindingsResult,
  SubprojectPolicyUpdate,
  SubprojectRateLimitUpdate,
  SubprojectPolicyResult,
  AccessClientResult,
  PutAccessClientRequest,
  AdminRequestOptions,
  AdminSession,
  AvailabilityResult,
  AvailabilityUpdate,
  KeyAction,
  Revision,
  Page,
  ConsumerConfig,
  CorgiAdminClientOptions,
  CreateKeyRequest,
  CreateKeyRequestInput,
  IssuedWorkspaceKey,
  KeyRequest,
  ListKeyRequestsQuery,
  LoginWithTokenOptions,
  WorkspaceKey,
  WorkspaceKeySummary,
  PutConsumerRequest,
  RotateKeyRequest,
  UpdateKeyRequest,
} from "./types.js";

const SESSION_COOKIE_NAME = "gateway_admin_session";

function extractSessionCookie(headers: Headers): string | undefined {
  const getSetCookie = (headers as Headers & { getSetCookie?: () => string[] }).getSetCookie;
  const rawCookies: string[] =
    typeof getSetCookie === "function"
      ? getSetCookie.call(headers)
      : (() => {
          const single = headers.get("set-cookie");
          return single ? [single] : [];
        })();

  for (const cookieHeader of rawCookies) {
    const firstPart = cookieHeader.split(";")[0]?.trim();
    if (!firstPart) {
      continue;
    }
    const eqIndex = firstPart.indexOf("=");
    if (eqIndex <= 0) {
      continue;
    }
    const name = firstPart.slice(0, eqIndex).trim();
    const value = firstPart.slice(eqIndex + 1).trim();
    if (name === SESSION_COOKIE_NAME) {
      return value;
    }
  }
  return undefined;
}

function positive(value: number) {
  return Number.isSafeInteger(value) && value > 0;
}

function budgetSubject({ scope, subject_id, period, currency }: TaskBudgetQuery) {
  if (!/^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$/.test(requiredText(subject_id)) || !["workspace", "key", "parent", "child"].includes(scope) ||
      !["day", "month"].includes(period) || typeof currency !== "string" || !/^[A-Z]{3}$/.test(currency))
    throw TypeError("Invalid task budget subject");
  return { scope, subject_id, period, currency };
}

function transferBody({ epoch, revision, reason }: SubprojectTransferDecision) {
  if (!positive(epoch) || !positive(revision) || typeof reason !== "string" ||
      !reason.trim() || [...reason].length > 500) throw TypeError("Invalid transfer version or reason");
  return { epoch, revision, reason };
}

function bindingRequest({ projectId, revision, bindings, accessClient }: SubprojectBindingsRequest) {
  if (!positive(revision) || typeof projectId !== "string" || !projectId.trim() ||
      !Array.isArray(bindings) || bindings.length > 100)
    throw TypeError("Invalid subproject bindings");
  const names = new Set<string>();
  const rows = bindings.map(({ name, publicationId, publicationRevision, enabled }) => {
    if (typeof name !== "string" || !/^[a-z0-9]+(?:-[a-z0-9]+)*$/.test(name) || names.has(name) ||
        typeof publicationId !== "string" || !publicationId.trim() || !positive(publicationRevision) ||
        typeof enabled !== "boolean") throw TypeError("Invalid subproject binding");
    names.add(name);
    return { name, publicationId, publicationRevision, enabled };
  });
  return { projectId, revision, bindings: rows,
    ...(accessClient !== undefined && { accessClient: requiredText(accessClient) }) };
}

function requiredText(value: string) {
  if (typeof value !== "string" || !value.trim() || value.includes("\0")) throw TypeError("Invalid text");
  return value;
}

function grantBody({ revision, independent, denied, rename, archive, reason }: SubprojectGrantUpdate) {
  if (!positive(revision) || [independent, denied, rename, archive].some(flag => typeof flag !== "boolean"))
    throw TypeError("Invalid subproject grant");
  return { revision, independent, denied, rename, archive, reason: requiredText(reason) };
}

function batchBody(req: SubprojectBatchPreview | SubprojectBatchApply, apply: boolean) {
  if (!Array.isArray(req.items) || !req.items.length || req.items.length > 100)
    throw TypeError("Expected 1–100 subprojects");
  const batchId = "batchId" in req ? req.batchId : undefined;
  if (apply && (typeof batchId !== "string" || !/^batch_[A-Za-z0-9_-]{43}$/.test(batchId)))
    throw TypeError("Invalid batch ID");
  const seen = new Set<string>();
  const items = Array.from(req.items, item => {
    const body = bindingRequest(item);
    if (seen.has(body.projectId) || typeof item.activate !== "boolean")
      throw TypeError("Duplicate project or missing activation choice");
    seen.add(body.projectId);
    const row = { ...body, activate: item.activate };
    if (!apply) return row;
    if (!body.bindings.length || !("previewHash" in item) || typeof item.previewHash !== "string" ||
        !/^sha256:[0-9a-f]{64}$/.test(item.previewHash)) throw TypeError("Invalid batch confirmation");
    return { ...row, previewHash: item.previewHash };
  });
  return apply ? { batchId, items } : { items };
}

function segment(value: string) {
  if (typeof value !== "string" || !value.trim() || value === "." || value === "..")
    throw TypeError("Invalid identifier");
  return encodeURIComponent(value);
}
function projectPrefix(workspaceId: string, projectId: string) {
  return `/v1/admin/workspaces/${segment(workspaceId)}/projects/${segment(projectId)}`;
}
function filters(query: { status?: string; cursor?: string } = {}) {
  const params = new URLSearchParams();
  if (query.status) params.set("status", query.status);
  if (query.cursor) params.set("cursor", query.cursor);
  return params.size ? "?" + params : "";
}

/**
 * Management-plane client (`@whippet/corgi-sdk/admin`) for Corgi admin sessions,
 * consumer authorization bindings, Workspace Keys, and production Key Requests.
 *
 * Kept strictly separate from the execution-plane client (`@whippet/corgi-sdk`).
 */
export class CorgiAdminClient {
  readonly #baseUrl: string;
  readonly #tokenProvider?: TokenProvider;
  readonly #origin?: string;
  readonly #fetch: FetchLike;
  readonly #allowInsecureHttp: boolean;
  readonly #retryPolicy: NormalizedRetryPolicy;
  #sessionCookie?: string;

  constructor(options: CorgiAdminClientOptions) {
    this.#allowInsecureHttp = options.allowInsecureHttp ?? false;
    this.#baseUrl = validateUrl(options.baseUrl, this.#allowInsecureHttp)
      .toString()
      .replace(/\/+$/, "");
    this.#tokenProvider = options.tokenProvider;
    this.#origin = options.origin;
    this.#fetch = options.fetch ?? globalThis.fetch.bind(globalThis);
    this.#retryPolicy = normalizeRetryPolicy(options.retryPolicy);
  }

  /**
   * Returns the currently stored `gateway_admin_session` cookie value, if logged in.
   */
  get sessionCookie(): string | undefined {
    return this.#sessionCookie;
  }

  /**
   * Authenticates with a bootstrap or emergency admin token (`POST /v1/admin/session`)
   * and stores the returned `gateway_admin_session` cookie for subsequent calls.
   */
  async loginWithToken(adminToken: string, opts?: LoginWithTokenOptions): Promise<AdminSession> {
    if (!adminToken) {
      throw new Error("adminToken is required");
    }
    const body: Record<string, string> = { admin_token: adminToken };
    if (opts?.reason !== undefined) {
      body.reason = opts.reason;
    }
    const response = await this.#request({
      method: "POST",
      path: "/v1/admin/session",
      body,
      opts,
      requireAuth: false,
      allowRetry: false,
    });
    const cookieVal = extractSessionCookie(response.headers);
    if (cookieVal !== undefined && cookieVal.length > 0) {
      this.#sessionCookie = cookieVal;
    }
    return (await response.json()) as AdminSession;
  }

  /**
   * Authenticates with LDAP username and password (`POST /v1/admin/session/ldap`)
   * and stores the returned `gateway_admin_session` cookie for subsequent calls.
   */
  async loginWithLdap(
    username: string,
    password: string,
    opts?: AdminRequestOptions,
  ): Promise<AdminSession> {
    if (!username || !password) {
      throw new Error("username and password are required");
    }
    const response = await this.#request({
      method: "POST",
      path: "/v1/admin/session/ldap",
      body: { username, password },
      opts,
      requireAuth: false,
      allowRetry: false,
    });
    const cookieVal = extractSessionCookie(response.headers);
    if (cookieVal !== undefined && cookieVal.length > 0) {
      this.#sessionCookie = cookieVal;
    }
    return (await response.json()) as AdminSession;
  }

  /**
   * Reads the current admin session (`GET /v1/admin/session`).
   */
  async getSession(opts?: AdminRequestOptions): Promise<AdminSession> {
    const response = await this.#request({
      method: "GET",
      path: "/v1/admin/session",
      opts,
      requireAuth: true,
      allowRetry: true,
    });
    return (await response.json()) as AdminSession;
  }

  /**
   * Ends the current admin session (`DELETE /v1/admin/session`) and clears the stored session cookie.
   */
  async logout(opts?: AdminRequestOptions): Promise<void> {
    await this.#request({
      method: "DELETE",
      path: "/v1/admin/session",
      opts,
      requireAuth: true,
      allowRetry: false,
    });
    this.#sessionCookie = undefined;
  }

  // --- Consumers ---

  async listConsumers(
    workspaceId: string,
    projectId: string,
    opts?: AdminRequestOptions,
  ): Promise<ConsumerConfig[]> {
    const response = await this.#request({
      method: "GET",
      path: `${projectPrefix(workspaceId, projectId)}/consumers`,
      opts,
      requireAuth: true,
      allowRetry: true,
    });
    const data = (await response.json()) as { consumers?: ConsumerConfig[] };
    return Array.isArray(data.consumers) ? data.consumers : [];
  }

  async getConsumer(
    workspaceId: string,
    projectId: string,
    consumerId: string,
    opts?: AdminRequestOptions,
  ): Promise<ConsumerConfig> {
    if (!consumerId) {
      throw new Error("consumerId is required");
    }
    const response = await this.#request({
      method: "GET",
      path: `${projectPrefix(workspaceId, projectId)}/consumers/${encodeURIComponent(consumerId)}`,
      opts,
      requireAuth: true,
      allowRetry: true,
    });
    return (await response.json()) as ConsumerConfig;
  }

  async putConsumer(
    workspaceId: string,
    projectId: string,
    consumerId: string,
    config: PutConsumerRequest,
    opts?: AdminRequestOptions,
  ): Promise<ConsumerConfig> {
    if (!consumerId) {
      throw new Error("consumerId is required");
    }
    const response = await this.#request({
      method: "PUT",
      path: `${projectPrefix(workspaceId, projectId)}/consumers/${encodeURIComponent(consumerId)}`,
      body: config,
      opts,
      requireAuth: true,
      allowRetry: false,
    });
    return (await response.json()) as ConsumerConfig;
  }

  async #workspace<T>(
    workspaceId: string,
    method: string,
    suffix: string,
    body: Revision | PutTaskBudgetRequest | undefined,
    opts?: AdminRequestOptions,
    idempotencyKey?: string,
  ): Promise<T> {
    const revision = body && (suffix === "/task-budgets" && "expected_version" in body
      ? body.expected_version : "revision" in body ? body.revision : undefined);
    if (method !== "GET" && (revision === undefined || !Number.isSafeInteger(revision) || revision < 0))
      throw TypeError("Invalid revision");
    if (body && "grants" in body && body.grants !== undefined) {
      const grants = body.grants;
      if (!Array.isArray(grants) || new Set(grants.map((g) => g.projectId)).size !== grants.length)
        throw TypeError("Invalid grants");
    }
    const response = await this.#request({
      method,
      path: `/v1/admin/workspaces/${segment(workspaceId)}${suffix}`,
      body,
      opts,
      requireAuth: true,
      allowRetry: method === "GET",
      idempotencyKey,
    });
    return (await response.json()) as T;
  }
  listAccessClients(workspaceId: string, opts?: AdminRequestOptions) {
    return this.#workspace<AccessClientList>(workspaceId, "GET", "/access-clients", undefined, opts);
  }

  putAccessClient(
    workspaceId: string,
    accessClient: string,
    req: PutAccessClientRequest,
    opts?: AdminRequestOptions,
  ) {
    return this.#workspace<AccessClientResult>(
      workspaceId,
      "PUT",
      `/access-clients/${segment(accessClient)}`,
      req,
      opts,
    );
  }

  listSubprojects(workspaceId: string, projectId: string, opts?: AdminRequestOptions) {
    return this.#workspace<AdminSubprojectList>(workspaceId, "GET",
      `/projects/${segment(projectId)}/subprojects`, undefined, opts);
  }

  getTaskBudget(workspaceId: string, query: TaskBudgetQuery, opts?: AdminRequestOptions) {
    const params = new URLSearchParams(budgetSubject(query));
    if (query.at !== undefined) params.set("at", requiredText(query.at));
    return this.#workspace<TaskBudget>(workspaceId, "GET", `/task-budgets?${params}`, undefined, opts);
  }

  putTaskBudget(workspaceId: string, req: PutTaskBudgetRequest, opts?: AdminRequestOptions) {
    const { mode, limit_minor, expected_version, reason } = req;
    if (!["hard", "shadow"].includes(mode) || typeof limit_minor !== "string" || !/^\d+$/.test(limit_minor) ||
        (limit_minor.replace(/^0+/, "").length > 19 || BigInt(limit_minor) > 9223372036854775807n) ||
        [...requiredText(reason)].length > 256)
      throw TypeError("Invalid task budget update");
    return this.#workspace<TaskBudget>(workspaceId, "PUT", "/task-budgets",
      { ...budgetSubject(req), mode, limit_minor, expected_version, reason }, opts);
  }

  listSubprojectTransfers(workspaceId: string, opts?: AdminRequestOptions) {
    return this.#workspace<SubprojectTransferList>(workspaceId, "GET", "/transfers", undefined, opts);
  }

  previewSubprojectTransfer(workspaceId: string, projectId: string, opts?: AdminRequestOptions) {
    return this.#workspace<SubprojectTransferPreview>(workspaceId, "GET",
      `/projects/${segment(projectId)}/transfers`, undefined, opts);
  }

  requestSubprojectTransfer(workspaceId: string, projectId: string, req: SubprojectTransferRequest,
    opts: SubprojectTransferOptions) {
    const { targetWorkspaceId, acceptImmediately } = req;
    const key = opts?.idempotencyKey;
    if (typeof targetWorkspaceId !== "string" || !/^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$/.test(targetWorkspaceId) ||
        typeof acceptImmediately !== "boolean" || typeof key !== "string" || !key.trim() ||
        /[\x00-\x1f\x7f]/.test(key) || key !== key.trim() || Buffer.from(key).toString() !== key)
      throw TypeError("Invalid transfer request or Idempotency-Key");
    const body = { ...transferBody(req), targetWorkspaceId, acceptImmediately };
    // Fetch header values are ByteStrings. Preserve the UTF-8 bytes on the wire.
    return this.#workspace<SubprojectTransfer>(workspaceId, "POST",
      `/projects/${segment(projectId)}/transfers`, body, opts, Buffer.from(key).toString("latin1"));
  }

  acceptSubprojectTransfer(workspaceId: string, transferId: string, req: SubprojectTransferDecision,
    opts?: AdminRequestOptions) {
    return this.#workspace<SubprojectTransfer>(workspaceId, "POST",
      `/transfers/${segment(transferId)}/accept`, transferBody(req), opts);
  }

  rejectSubprojectTransfer(workspaceId: string, transferId: string, req: SubprojectTransferDecision,
    opts?: AdminRequestOptions) {
    return this.#workspace<SubprojectTransfer>(workspaceId, "POST",
      `/transfers/${segment(transferId)}/reject`, transferBody(req), opts);
  }

  cancelSubprojectTransfer(workspaceId: string, transferId: string, req: SubprojectTransferDecision,
    opts?: AdminRequestOptions) {
    return this.#workspace<SubprojectTransfer>(workspaceId, "POST",
      `/transfers/${segment(transferId)}/cancel`, transferBody(req), opts);
  }

  listSubprojectGrants(workspaceId: string, projectId: string, opts?: AdminRequestOptions) {
    return this.#workspace<{ grants: SubprojectGrant[] }>(workspaceId, "GET",
      `/projects/${segment(projectId)}/subproject-access`, undefined, opts);
  }

  createSubprojectGrant(workspaceId: string, projectId: string, req: SubprojectGrantCreate,
    opts?: AdminRequestOptions) {
    const body = { ...grantBody(req), sourceWorkspaceId: requiredText(req.sourceWorkspaceId),
      accessClient: requiredText(req.accessClient) };
    return this.#workspace<SubprojectGrant>(workspaceId, "POST",
      `/projects/${segment(projectId)}/subproject-access`, body, opts);
  }

  updateSubprojectGrant(workspaceId: string, projectId: string, grantId: string, req: SubprojectGrantUpdate,
    opts?: AdminRequestOptions) {
    return this.#workspace<SubprojectGrant>(workspaceId, "PATCH",
      `/projects/${segment(projectId)}/subproject-access/${segment(grantId)}`, grantBody(req), opts);
  }

  subprojectAccessImpact(workspaceId: string, parentId: string, accessClient: string, opts?: AdminRequestOptions) {
    const query = new URLSearchParams({ accessClient: requiredText(accessClient) });
    return this.#workspace<{ results: SubprojectAccessImpact[] }>(workspaceId, "GET",
      `/projects/${segment(parentId)}/subproject-access/impact?${query}`, undefined, opts);
  }

  renameSubproject(workspaceId: string, projectId: string, { name, revision }: AdminSubprojectRename,
    opts?: AdminRequestOptions) {
    if (!positive(revision) || Buffer.byteLength(requiredText(name)) > 256) throw TypeError("Invalid rename");
    const body = { name, revision };
    return this.#workspace<AdminSubprojectSummary>(workspaceId, "PATCH",
      `/projects/${segment(projectId)}/subproject`, body, opts);
  }

  archiveSubproject(workspaceId: string, projectId: string, { reason, revision }: AdminSubprojectArchive,
    opts?: AdminRequestOptions) {
    if (!positive(revision)) throw TypeError("Invalid revision");
    const body = { reason: requiredText(reason), revision };
    return this.#workspace<AdminSubprojectSummary>(workspaceId, "POST",
      `/projects/${segment(projectId)}/subproject/archive`, body, opts);
  }

  previewSubprojectBindingsBatch(workspaceId: string, req: SubprojectBatchPreview, opts?: AdminRequestOptions) {
    return this.#bindingsBatch(workspaceId, req, false, opts);
  }

  applySubprojectBindingsBatch(workspaceId: string, req: SubprojectBatchApply, opts?: AdminRequestOptions) {
    return this.#bindingsBatch(workspaceId, req, true, opts);
  }

  #bindingsBatch<Applied extends boolean>(workspaceId: string,
    req: SubprojectBatchPreview | SubprojectBatchApply, apply: Applied,
    opts?: AdminRequestOptions): Promise<SubprojectBatchResult<Applied>> {
    const body = batchBody(req, apply);
    return this.#request({ method: "POST", requireAuth: true, allowRetry: false, body, opts,
      path: `/v1/admin/workspaces/${segment(workspaceId)}/subproject-bindings/${apply ? "apply" : "preview"}`,
    }).then(async response => {
      const batch: SubprojectBatchResult<Applied> = await response.json();
      if (typeof batch?.batchId !== "string" || !/^batch_[A-Za-z0-9_-]{43}$/.test(batch.batchId) ||
          apply && batch.batchId !== body.batchId || !Array.isArray(batch.results) ||
          batch.results.length !== body.items.length || batch.results.some((row, index) => {
            const item = body.items[index]!;
            if (row?.index !== index || row.projectId !== item.projectId) return true;
            if (row.error) return !!row.result || !row.error.code || !row.error.message;
            return !row.result || row.result.projectId !== item.projectId ||
              row.result.revision !== item.revision + Number(apply) || typeof row.result.activated !== "boolean" ||
              !/^sha256:[0-9a-f]{64}$/.test(row.result.previewHash) ||
              apply && (!("auditId" in row.result) || !row.result.auditId);
          })) throw new CorgiApiError({ code: "invalid_response", statusCode: response.status,
            message: "Invalid batch result", retryable: false });
      return batch;
    });
  }

  previewSubprojectBindings(workspaceId: string, req: SubprojectBindingsRequest, opts?: AdminRequestOptions) {
    return this.#workspace<SubprojectBindingsResult>(workspaceId, "POST",
      "/subproject-bindings/preview", bindingRequest(req), opts);
  }

  applySubprojectBindings(workspaceId: string, req: SubprojectBindingsRequest & { previewHash: string },
    opts?: AdminRequestOptions) {
    const body = bindingRequest(req);
    if (!body.bindings.length || typeof req.previewHash !== "string" || !/^sha256:[0-9a-f]{64}$/.test(req.previewHash))
      throw TypeError("Invalid subproject binding confirmation");
    const confirmed = { ...body, previewHash: req.previewHash };
    return this.#workspace<SubprojectBindingsResult & { auditId: string }>(workspaceId, "POST",
      "/subproject-bindings/apply", confirmed, opts);
  }

  updateSubprojectPolicy(workspaceId: string, projectId: string, req: SubprojectPolicyUpdate,
    opts?: AdminRequestOptions) {
    const { revision, limit, accessClient, createSubproject } = req;
    if (!positive(revision) || (limit !== undefined && !positive(limit)) ||
        (accessClient === undefined ? createSubproject !== undefined || limit === undefined :
          typeof accessClient !== "string" || !accessClient.trim() || typeof createSubproject !== "boolean"))
      throw TypeError("Invalid subproject policy");
    const policy = { revision, limit, accessClient, createSubproject };
    return this.#workspace<SubprojectPolicyResult>(workspaceId, "PATCH",
      `/projects/${segment(projectId)}/subproject-policy`, policy, opts);
  }

  updateSubprojectRateLimit(workspaceId: string, accessClient: string, req: SubprojectRateLimitUpdate,
    opts?: AdminRequestOptions) {
    const { revision, rateLimit } = req;
    if (!positive(revision) || !positive(rateLimit)) throw TypeError("Invalid subproject rate limit");
    const policy = { revision, rateLimit };
    return this.#workspace<SubprojectPolicyResult>(workspaceId, "PATCH",
      `/access-clients/${segment(accessClient)}/subproject-policy`, policy, opts);
  }

  listKeys(workspaceId: string, cursor?: string, opts?: AdminRequestOptions) {
    return this.#workspace<Page<WorkspaceKey | WorkspaceKeySummary>>(
      workspaceId,
      "GET",
      `/api-keys` + filters({ cursor }),
      undefined,
      opts,
    );
  }
  createKey(workspaceId: string, req: CreateKeyRequest, opts?: AdminRequestOptions) {
    return this.#workspace<IssuedWorkspaceKey>(workspaceId, "POST", `/api-keys`, req, opts);
  }
  getKey(workspaceId: string, lineage: string, opts?: AdminRequestOptions) {
    return this.#workspace<WorkspaceKey>(
      workspaceId,
      "GET",
      `/api-keys/${segment(lineage)}`,
      undefined,
      opts,
    );
  }
  updateKey(
    workspaceId: string,
    lineage: string,
    req: UpdateKeyRequest,
    opts?: AdminRequestOptions,
  ) {
    return this.#workspace<WorkspaceKey>(
      workspaceId,
      "PATCH",
      `/api-keys/${segment(lineage)}`,
      req,
      opts,
    );
  }
  rotateKey(
    workspaceId: string,
    lineage: string,
    req: RotateKeyRequest,
    opts?: AdminRequestOptions,
  ) {
    return this.#workspace<IssuedWorkspaceKey>(
      workspaceId,
      "POST",
      `/api-keys/${segment(lineage)}/rotate`,
      req,
      opts,
    );
  }
  issueKeyRequest(workspaceId: string, id: string, req: Revision, opts?: AdminRequestOptions) {
    return this.#workspace<IssuedWorkspaceKey>(
      workspaceId,
      "POST",
      `/key-requests/${segment(id)}/issue`,
      { revision: req.revision },
      opts,
    );
  }
  claimKey(
    workspaceId: string,
    lineage: string,
    req: Revision & { owningTeam?: string },
    opts?: AdminRequestOptions,
  ) {
    const body = { revision: req.revision, owningTeam: req.owningTeam };
    return this.#workspace<WorkspaceKey>(
      workspaceId,
      "POST",
      `/api-keys/${segment(lineage)}/claim`,
      body,
      opts,
    );
  }
  suspendKey(workspaceId: string, lineage: string, req: KeyAction, opts?: AdminRequestOptions) {
    return this.#workspace<WorkspaceKey>(
      workspaceId,
      "POST",
      `/api-keys/${segment(lineage)}/suspend`,
      req,
      opts,
    );
  }
  resumeKey(workspaceId: string, lineage: string, req: KeyAction, opts?: AdminRequestOptions) {
    return this.#workspace<WorkspaceKey>(
      workspaceId,
      "POST",
      `/api-keys/${segment(lineage)}/resume`,
      req,
      opts,
    );
  }
  revokeKey(workspaceId: string, lineage: string, req: KeyAction, opts?: AdminRequestOptions) {
    return this.#workspace<WorkspaceKey>(
      workspaceId,
      "POST",
      `/api-keys/${segment(lineage)}/revoke`,
      req,
      opts,
    );
  }
  createKeyRequest(workspaceId: string, req: CreateKeyRequestInput, opts?: AdminRequestOptions) {
    return this.#workspace<KeyRequest>(workspaceId, "POST", `/key-requests`, req, opts);
  }
  listKeyRequests(workspaceId: string, query?: ListKeyRequestsQuery, opts?: AdminRequestOptions) {
    return this.#workspace<Page<KeyRequest>>(
      workspaceId,
      "GET",
      `/key-requests` + filters(query),
      undefined,
      opts,
    );
  }
  approveKeyRequest(
    workspaceId: string,
    requestId: string,
    req: Revision & { note?: string },
    opts?: AdminRequestOptions,
  ) {
    return this.#workspace<KeyRequest>(
      workspaceId,
      "POST",
      `/key-requests/${segment(requestId)}/approve`,
      req,
      opts,
    );
  }
  rejectKeyRequest(
    workspaceId: string,
    requestId: string,
    req: KeyAction,
    opts?: AdminRequestOptions,
  ) {
    return this.#workspace<KeyRequest>(
      workspaceId,
      "POST",
      `/key-requests/${segment(requestId)}/reject`,
      req,
      opts,
    );
  }
  getProjectAvailability(workspaceId: string, projectId: string, opts?: AdminRequestOptions) {
    return this.#workspace<AvailabilityUpdate & AvailabilityResult>(
      workspaceId,
      "GET",
      `/projects/${segment(projectId)}/availability`,
      undefined,
      opts,
    );
  }
  setProjectAvailability(
    workspaceId: string,
    projectId: string,
    req: AvailabilityUpdate,
    opts?: AdminRequestOptions,
  ) {
    return this.#workspace<AvailabilityResult>(
      workspaceId,
      "PUT",
      `/projects/${segment(projectId)}/availability`,
      req,
      opts,
    );
  }
  getPublicationAvailability(
    workspaceId: string,
    projectId: string,
    alias: string,
    opts?: AdminRequestOptions,
  ) {
    return this.#workspace<AvailabilityUpdate & AvailabilityResult>(
      workspaceId,
      "GET",
      `/projects/${segment(projectId)}/publications/${segment(alias)}/availability`,
      undefined,
      opts,
    );
  }
  setPublicationAvailability(
    workspaceId: string,
    projectId: string,
    alias: string,
    req: AvailabilityUpdate,
    opts?: AdminRequestOptions,
  ) {
    return this.#workspace<AvailabilityResult>(
      workspaceId,
      "PUT",
      `/projects/${segment(projectId)}/publications/${segment(alias)}/availability`,
      req,
      opts,
    );
  }
  async #request(params: {
    method: string;
    path: string;
    body?: unknown;
    opts?: AdminRequestOptions;
    requireAuth: boolean;
    allowRetry: boolean;
    idempotencyKey?: string;
  }): Promise<Response> {
    return await this.#requestUrl({
      method: params.method,
      url: joinUrlPath(this.#baseUrl, params.path),
      body: params.body,
      opts: params.opts,
      requireAuth: params.requireAuth,
      allowRetry: params.allowRetry,
      idempotencyKey: params.idempotencyKey,
    });
  }

  async #requestUrl(params: {
    method: string;
    url: string;
    body?: unknown;
    opts?: AdminRequestOptions;
    requireAuth: boolean;
    allowRetry: boolean;
    idempotencyKey?: string;
  }): Promise<Response> {
    const headers: Record<string, string> = {
      Accept: "application/json",
    };

    if (params.idempotencyKey) headers["Idempotency-Key"] = params.idempotencyKey;
    const effectiveOrigin = params.opts?.origin ?? this.#origin;
    if (effectiveOrigin) {
      headers["Origin"] = effectiveOrigin;
    }

    if (params.requireAuth) {
      if (params.opts?.token !== undefined || params.opts?.tokenProvider !== undefined) {
        const token = await resolveBearerToken(this.#tokenProvider, params.opts);
        headers["Authorization"] = `Bearer ${token}`;
      } else if (this.#sessionCookie) {
        headers["Cookie"] = `${SESSION_COOKIE_NAME}=${this.#sessionCookie}`;
      } else if (this.#tokenProvider) {
        const token = await resolveBearerToken(this.#tokenProvider, params.opts);
        headers["Authorization"] = `Bearer ${token}`;
      } else {
        throw new CorgiApiError({
          statusCode: 0,
          code: "missing_credentials",
          message:
            "Admin request requires a session cookie (loginWithToken/loginWithLdap) or Bearer tokenProvider",
          retryable: false,
        });
      }
    }

    let serializedBody: string | undefined;
    if (params.body !== undefined) {
      headers["Content-Type"] = "application/json";
      serializedBody = JSON.stringify(params.body);
    }

    return await executeHttpRequest({
      fetch: this.#fetch,
      url: params.url,
      method: params.method,
      headers,
      body: serializedBody,
      signal: params.opts?.signal,
      allowInsecureHttp: this.#allowInsecureHttp,
      allowRetry: params.allowRetry,
      retryPolicy: this.#retryPolicy,
    });
  }
}
