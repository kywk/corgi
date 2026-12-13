import { AgentClient } from "./agent-client.js";
import { resolveBearerToken, type TokenProvider } from "./auth.js";
import { CorgiApiError } from "./errors.js";
import {
  executeHttpRequest,
  joinUrlPath,
  normalizeRetryPolicy,
  validateUrl,
  type NormalizedRetryPolicy,
} from "./http.js";
import type {
  AgentCatalogItem,
  AgentCatalogPage,
  CorgiClientOptions,
  FetchLike,
  RequestOptions,
  RetryPolicy,
} from "./types.js";

interface RawAgentCatalogResponse {
  items?: Array<{ alias: string; card_url: string }>;
  next_cursor?: string;
}

/**
 * Execution-plane entry point for Corgi Web Backend consumers.
 *
 * Supports optional `/v1/agents` catalog discovery as well as direct, portable
 * binding via `fromCardUrl()` or `fromHttpBaseUrl()`.
 */
export class CorgiClient {
  readonly #baseUrl?: string;
  readonly #tokenProvider?: TokenProvider;
  readonly #fetch: FetchLike;
  readonly #allowInsecureHttp: boolean;
  readonly #retryPolicy?: RetryPolicy;
  readonly #normalizedRetryPolicy: NormalizedRetryPolicy;
  readonly #pollIntervalMs?: number;

  constructor(options: CorgiClientOptions = {}) {
    this.#allowInsecureHttp = options.allowInsecureHttp ?? false;
    if (options.baseUrl !== undefined) {
      this.#baseUrl = validateUrl(options.baseUrl, this.#allowInsecureHttp)
        .toString()
        .replace(/\/+$/, "");
    }
    this.#tokenProvider = options.tokenProvider;
    this.#fetch = options.fetch ?? globalThis.fetch.bind(globalThis);
    this.#retryPolicy = options.retryPolicy;
    this.#normalizedRetryPolicy = normalizeRetryPolicy(options.retryPolicy);
    this.#pollIntervalMs = options.pollIntervalMs;
  }

  /**
   * Lists published agents authorized for the caller (`GET /v1/agents?cursor=...`).
   */
  async listAgents(
    cursor?: string,
    opts?: RequestOptions,
  ): Promise<AgentCatalogPage> {
    if (!this.#baseUrl) {
      throw new CorgiApiError({
        statusCode: 0,
        code: "missing_base_url",
        message: "CorgiClient.listAgents() requires baseUrl to be configured",
        retryable: false,
      });
    }

    const token = await resolveBearerToken(this.#tokenProvider, opts);
    const url = new URL(joinUrlPath(this.#baseUrl, "/v1/agents"));
    if (cursor) {
      url.searchParams.set("cursor", cursor);
    }

    const response = await executeHttpRequest({
      fetch: this.#fetch,
      url: url.toString(),
      method: "GET",
      headers: {
        Authorization: `Bearer ${token}`,
        Accept: "application/json",
      },
      signal: opts?.signal,
      allowInsecureHttp: this.#allowInsecureHttp,
      allowRetry: true,
      retryPolicy: this.#normalizedRetryPolicy,
    });

    const raw = (await response.json()) as RawAgentCatalogResponse;
    const items: AgentCatalogItem[] = Array.isArray(raw.items)
      ? raw.items.map((item) => ({
          alias: item.alias,
          cardUrl: item.card_url,
        }))
      : [];

    const result: AgentCatalogPage = { items };
    if (typeof raw.next_cursor === "string" && raw.next_cursor.length > 0) {
      result.nextCursor = raw.next_cursor;
    }
    return result;
  }

  /**
   * Returns an `AgentClient` bound to `<baseUrl>/agents/<alias>`.
   */
  agent(alias: string): AgentClient {
    if (!this.#baseUrl) {
      throw new CorgiApiError({
        statusCode: 0,
        code: "missing_base_url",
        message: "CorgiClient.agent() requires baseUrl to be configured",
        retryable: false,
      });
    }
    if (!alias || alias.includes("/") || alias.includes("..")) {
      throw new CorgiApiError({
        statusCode: 0,
        code: "invalid_alias",
        message: `Invalid agent alias: "${alias}"`,
        retryable: false,
      });
    }

    const encodedAlias = encodeURIComponent(alias);
    const agentBase = joinUrlPath(this.#baseUrl, `/agents/${encodedAlias}`);
    return new AgentClient({
      cardUrl: joinUrlPath(agentBase, "/.well-known/agent-card.json"),
      httpBaseUrl: joinUrlPath(agentBase, "/http"),
      baseUrl: this.#baseUrl,
      tokenProvider: this.#tokenProvider,
      fetch: this.#fetch,
      allowInsecureHttp: this.#allowInsecureHttp,
      retryPolicy: this.#retryPolicy,
      pollIntervalMs: this.#pollIntervalMs,
    });
  }

  /**
   * Creates an `AgentClient` directly from an Agent Card URL without relying on `/v1/agents`.
   * Preserves portability to any A2A 1.0 compliant service.
   */
  fromCardUrl(cardUrl: string): AgentClient {
    return new AgentClient({
      cardUrl,
      baseUrl: this.#baseUrl,
      tokenProvider: this.#tokenProvider,
      fetch: this.#fetch,
      allowInsecureHttp: this.#allowInsecureHttp,
      retryPolicy: this.#retryPolicy,
      pollIntervalMs: this.#pollIntervalMs,
    });
  }

  /**
   * Creates an `AgentClient` directly from an A2A 1.0 HTTP+JSON base URL without relying on
   * `/v1/agents` or Agent Card discovery.
   */
  fromHttpBaseUrl(httpBaseUrl: string): AgentClient {
    return new AgentClient({
      httpBaseUrl,
      baseUrl: this.#baseUrl,
      tokenProvider: this.#tokenProvider,
      fetch: this.#fetch,
      allowInsecureHttp: this.#allowInsecureHttp,
      retryPolicy: this.#retryPolicy,
      pollIntervalMs: this.#pollIntervalMs,
    });
  }
}
