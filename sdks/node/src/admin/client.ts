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
  AdminRequestOptions,
  AdminSession,
  ClaimKeyRequest,
  ConsumerConfig,
  CorgiAdminClientOptions,
  CreateKeyRequest,
  CreateKeyRequestInput,
  IssuedProjectKey,
  KeyRequest,
  ListKeyRequestsQuery,
  LoginWithTokenOptions,
  ProjectKey,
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

function projectPrefix(workspaceId: string, projectId: string): string {
  if (!workspaceId) {
    throw new Error("workspaceId is required");
  }
  if (!projectId) {
    throw new Error("projectId is required");
  }
  return `/v1/admin/workspaces/${encodeURIComponent(workspaceId)}/projects/${encodeURIComponent(projectId)}`;
}

/**
 * Management-plane client (`@whippet/corgi-sdk/admin`) for Corgi admin sessions,
 * consumer authorization bindings, Project Keys, and production Key Requests.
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
  async loginWithToken(
    adminToken: string,
    opts?: LoginWithTokenOptions,
  ): Promise<AdminSession> {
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

  // --- Project Keys ---

  async listKeys(
    workspaceId: string,
    projectId: string,
    opts?: AdminRequestOptions,
  ): Promise<ProjectKey[]> {
    const response = await this.#request({
      method: "GET",
      path: `${projectPrefix(workspaceId, projectId)}/keys`,
      opts,
      requireAuth: true,
      allowRetry: true,
    });
    const data = (await response.json()) as { keys?: ProjectKey[] };
    return Array.isArray(data.keys) ? data.keys : [];
  }

  async createKey(
    workspaceId: string,
    projectId: string,
    req: CreateKeyRequest,
    opts?: AdminRequestOptions,
  ): Promise<IssuedProjectKey> {
    const response = await this.#request({
      method: "POST",
      path: `${projectPrefix(workspaceId, projectId)}/keys`,
      body: req,
      opts,
      requireAuth: true,
      allowRetry: false,
    });
    return (await response.json()) as IssuedProjectKey;
  }

  async updateKey(
    workspaceId: string,
    projectId: string,
    keyId: string,
    req: UpdateKeyRequest,
    opts?: AdminRequestOptions,
  ): Promise<ProjectKey> {
    if (!keyId) {
      throw new Error("keyId is required");
    }
    const response = await this.#request({
      method: "PATCH",
      path: `${projectPrefix(workspaceId, projectId)}/keys/${encodeURIComponent(keyId)}`,
      body: req,
      opts,
      requireAuth: true,
      allowRetry: false,
    });
    return (await response.json()) as ProjectKey;
  }

  async rotateKey(
    workspaceId: string,
    projectId: string,
    keyId: string,
    req?: RotateKeyRequest,
    opts?: AdminRequestOptions,
  ): Promise<IssuedProjectKey> {
    if (!keyId) {
      throw new Error("keyId is required");
    }
    const response = await this.#request({
      method: "POST",
      path: `${projectPrefix(workspaceId, projectId)}/keys/${encodeURIComponent(keyId)}/rotate`,
      body: req ?? {},
      opts,
      requireAuth: true,
      allowRetry: false,
    });
    return (await response.json()) as IssuedProjectKey;
  }

  async suspendKey(
    workspaceId: string,
    projectId: string,
    keyId: string,
    reason: string,
    opts?: AdminRequestOptions,
  ): Promise<ProjectKey> {
    if (!keyId) {
      throw new Error("keyId is required");
    }
    const response = await this.#request({
      method: "POST",
      path: `${projectPrefix(workspaceId, projectId)}/keys/${encodeURIComponent(keyId)}/suspend`,
      body: { reason },
      opts,
      requireAuth: true,
      allowRetry: false,
    });
    return (await response.json()) as ProjectKey;
  }

  async resumeKey(
    workspaceId: string,
    projectId: string,
    keyId: string,
    reason: string,
    opts?: AdminRequestOptions,
  ): Promise<ProjectKey> {
    if (!keyId) {
      throw new Error("keyId is required");
    }
    const response = await this.#request({
      method: "POST",
      path: `${projectPrefix(workspaceId, projectId)}/keys/${encodeURIComponent(keyId)}/resume`,
      body: { reason },
      opts,
      requireAuth: true,
      allowRetry: false,
    });
    return (await response.json()) as ProjectKey;
  }

  async claimKey(
    workspaceId: string,
    projectId: string,
    keyId: string,
    req?: ClaimKeyRequest,
    opts?: AdminRequestOptions,
  ): Promise<ProjectKey> {
    if (!keyId) {
      throw new Error("keyId is required");
    }
    const response = await this.#request({
      method: "POST",
      path: `${projectPrefix(workspaceId, projectId)}/keys/${encodeURIComponent(keyId)}/claim`,
      body: req ?? {},
      opts,
      requireAuth: true,
      allowRetry: false,
    });
    return (await response.json()) as ProjectKey;
  }

  async deleteKey(
    workspaceId: string,
    projectId: string,
    keyId: string,
    opts?: AdminRequestOptions,
  ): Promise<void> {
    if (!keyId) {
      throw new Error("keyId is required");
    }
    await this.#request({
      method: "DELETE",
      path: `${projectPrefix(workspaceId, projectId)}/keys/${encodeURIComponent(keyId)}`,
      opts,
      requireAuth: true,
      allowRetry: false,
    });
  }

  // --- Key Requests ---

  async createKeyRequest(
    workspaceId: string,
    projectId: string,
    req: CreateKeyRequestInput,
    opts?: AdminRequestOptions,
  ): Promise<KeyRequest> {
    const response = await this.#request({
      method: "POST",
      path: `${projectPrefix(workspaceId, projectId)}/key-requests`,
      body: req,
      opts,
      requireAuth: true,
      allowRetry: false,
    });
    return (await response.json()) as KeyRequest;
  }

  async listKeyRequests(
    query?: ListKeyRequestsQuery,
    opts?: AdminRequestOptions,
  ): Promise<KeyRequest[]> {
    const url = new URL(joinUrlPath(this.#baseUrl, "/v1/admin/key-requests"));
    if (query?.workspaceId !== undefined) {
      url.searchParams.set("workspace_id", query.workspaceId);
    }
    if (query?.projectId !== undefined) {
      url.searchParams.set("project_id", query.projectId);
    }
    if (query?.status !== undefined) {
      url.searchParams.set("status", query.status);
    }

    const response = await this.#requestUrl({
      method: "GET",
      url: url.toString(),
      opts,
      requireAuth: true,
      allowRetry: true,
    });
    const data = (await response.json()) as { requests?: KeyRequest[] };
    return Array.isArray(data.requests) ? data.requests : [];
  }

  async approveKeyRequest(
    workspaceId: string,
    projectId: string,
    requestId: string,
    note?: string,
    opts?: AdminRequestOptions,
  ): Promise<KeyRequest> {
    if (!requestId) {
      throw new Error("requestId is required");
    }
    const body = note !== undefined ? { note } : {};
    const response = await this.#request({
      method: "POST",
      path: `${projectPrefix(workspaceId, projectId)}/key-requests/${encodeURIComponent(requestId)}/approve`,
      body,
      opts,
      requireAuth: true,
      allowRetry: false,
    });
    return (await response.json()) as KeyRequest;
  }

  async rejectKeyRequest(
    workspaceId: string,
    projectId: string,
    requestId: string,
    reason: string,
    opts?: AdminRequestOptions,
  ): Promise<KeyRequest> {
    if (!requestId) {
      throw new Error("requestId is required");
    }
    const response = await this.#request({
      method: "POST",
      path: `${projectPrefix(workspaceId, projectId)}/key-requests/${encodeURIComponent(requestId)}/reject`,
      body: { reason },
      opts,
      requireAuth: true,
      allowRetry: false,
    });
    return (await response.json()) as KeyRequest;
  }

  async issueKeyRequest(
    workspaceId: string,
    projectId: string,
    requestId: string,
    opts?: AdminRequestOptions,
  ): Promise<IssuedProjectKey> {
    if (!requestId) {
      throw new Error("requestId is required");
    }
    const response = await this.#request({
      method: "POST",
      path: `${projectPrefix(workspaceId, projectId)}/key-requests/${encodeURIComponent(requestId)}/issue`,
      body: {},
      opts,
      requireAuth: true,
      allowRetry: false,
    });
    return (await response.json()) as IssuedProjectKey;
  }

  async #request(params: {
    method: string;
    path: string;
    body?: unknown;
    opts?: AdminRequestOptions;
    requireAuth: boolean;
    allowRetry: boolean;
  }): Promise<Response> {
    return await this.#requestUrl({
      method: params.method,
      url: joinUrlPath(this.#baseUrl, params.path),
      body: params.body,
      opts: params.opts,
      requireAuth: params.requireAuth,
      allowRetry: params.allowRetry,
    });
  }

  async #requestUrl(params: {
    method: string;
    url: string;
    body?: unknown;
    opts?: AdminRequestOptions;
    requireAuth: boolean;
    allowRetry: boolean;
  }): Promise<Response> {
    const headers: Record<string, string> = {
      Accept: "application/json",
    };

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
