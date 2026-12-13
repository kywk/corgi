import { CorgiApiError, parseApiError } from "./errors.js";
import { validateUrl } from "./http.js";
import type { FetchLike, RequestOptions } from "./types.js";

/**
 * Provides a Bearer access token (Project Key, OAuth service token, or delegated user token).
 */
export interface TokenProvider {
  getToken(signal?: AbortSignal): Promise<string> | string;
}

/**
 * Static Bearer token provider (e.g. for Project Key or pre-injected token).
 */
export class StaticTokenProvider implements TokenProvider {
  readonly #token: string;

  constructor(token: string) {
    if (!token || token.trim().length === 0) {
      throw new Error("Token must be a non-empty string");
    }
    this.#token = token;
  }

  getToken(): string {
    return this.#token;
  }
}

export interface OAuthClientCredentialsOptions {
  /**
   * OAuth 2.0 token endpoint URL. Must be HTTPS unless `allowInsecureHttp: true`.
   */
  tokenUrl: string;
  clientId: string;
  clientSecret: string;
  /**
   * Space-delimited scopes (or array of scope strings joined by space).
   */
  scope?: string | string[];
  /**
   * Optional audience parameter.
   */
  audience?: string;
  /**
   * Seconds before expiration to proactively refresh the cached token. Default: 30.
   */
  refreshLeewaySeconds?: number;
  /**
   * Custom fetch implementation. Defaults to global `fetch`.
   */
  fetch?: FetchLike;
  /**
   * Allow `http://` tokenUrl (for local testing only). Default: `false`.
   */
  allowInsecureHttp?: boolean;
  /**
   * Optional clock function returning current epoch milliseconds (primarily for testing).
   */
  now?: () => number;
}

interface CachedToken {
  accessToken: string;
  expiresAtMs: number;
}

/**
 * OAuth 2.0 `client_credentials` token provider with caching, proactive refresh
 * (30s before expiry by default), and single-flight deduplication for concurrent callers.
 */
export class OAuthClientCredentialsProvider implements TokenProvider {
  readonly #tokenUrl: string;
  readonly #clientId: string;
  readonly #clientSecret: string;
  readonly #scope?: string;
  readonly #audience?: string;
  readonly #refreshLeewayMs: number;
  readonly #fetch: FetchLike;
  readonly #now: () => number;

  #cached?: CachedToken;
  #inFlight?: Promise<CachedToken>;

  constructor(options: OAuthClientCredentialsOptions) {
    const parsedUrl = validateUrl(options.tokenUrl, options.allowInsecureHttp ?? false);
    this.#tokenUrl = parsedUrl.toString();
    if (!options.clientId) {
      throw new Error("OAuth clientId is required");
    }
    if (!options.clientSecret) {
      throw new Error("OAuth clientSecret is required");
    }
    this.#clientId = options.clientId;
    this.#clientSecret = options.clientSecret;
    if (Array.isArray(options.scope)) {
      this.#scope = options.scope.filter(Boolean).join(" ") || undefined;
    } else if (options.scope) {
      this.#scope = options.scope;
    }
    this.#audience = options.audience;
    this.#refreshLeewayMs = (options.refreshLeewaySeconds ?? 30) * 1000;
    this.#fetch = options.fetch ?? globalThis.fetch.bind(globalThis);
    this.#now = options.now ?? (() => Date.now());
  }

  async getToken(signal?: AbortSignal): Promise<string> {
    if (signal?.aborted) {
      throw signal.reason ?? new DOMException("The operation was aborted.", "AbortError");
    }

    const nowMs = this.#now();
    if (this.#cached && nowMs + this.#refreshLeewayMs < this.#cached.expiresAtMs) {
      return this.#cached.accessToken;
    }

    if (!this.#inFlight) {
      this.#inFlight = this.#fetchToken().finally(() => {
        this.#inFlight = undefined;
      });
    }

    const tokenPromise = this.#inFlight;
    if (!signal) {
      const result = await tokenPromise;
      return result.accessToken;
    }

    return await raceWithAbort(
      tokenPromise.then((res) => res.accessToken),
      signal,
    );
  }

  /**
   * Clears the cached token so the next call fetches a fresh token.
   */
  invalidate(): void {
    this.#cached = undefined;
  }

  async #fetchToken(): Promise<CachedToken> {
    const body = new URLSearchParams();
    body.set("grant_type", "client_credentials");
    body.set("client_id", this.#clientId);
    body.set("client_secret", this.#clientSecret);
    if (this.#scope) {
      body.set("scope", this.#scope);
    }
    if (this.#audience) {
      body.set("audience", this.#audience);
    }

    const response = await this.#fetch(this.#tokenUrl, {
      method: "POST",
      headers: {
        "Content-Type": "application/x-www-form-urlencoded",
        Accept: "application/json",
      },
      body: body.toString(),
      redirect: "manual",
    });

    if (response.status >= 300 && response.status < 400) {
      throw new CorgiApiError({
        statusCode: response.status,
        code: "redirect_not_allowed",
        message: `Redirect (${response.status}) is not allowed for OAuth token endpoint`,
        retryable: false,
      });
    }

    const rawBody = await response.text();
    if (!response.ok) {
      throw parseApiError(response.status, rawBody, response.headers.get("retry-after"));
    }

    let parsed: Record<string, unknown>;
    try {
      parsed = JSON.parse(rawBody) as Record<string, unknown>;
    } catch (err) {
      throw new CorgiApiError({
        statusCode: response.status,
        code: "invalid_token_response",
        message: "OAuth token endpoint returned non-JSON body",
        retryable: false,
        rawBody,
        cause: err,
      });
    }

    const accessToken = parsed.access_token;
    if (typeof accessToken !== "string" || accessToken.length === 0) {
      throw new CorgiApiError({
        statusCode: response.status,
        code: "invalid_token_response",
        message: "OAuth token response missing access_token",
        retryable: false,
        rawBody,
      });
    }

    const expiresInRaw = parsed.expires_in;
    const expiresInSeconds =
      typeof expiresInRaw === "number" && Number.isFinite(expiresInRaw) && expiresInRaw > 0
        ? expiresInRaw
        : 300;

    const cached: CachedToken = {
      accessToken,
      expiresAtMs: this.#now() + expiresInSeconds * 1000,
    };
    this.#cached = cached;
    return cached;
  }
}

async function raceWithAbort<T>(promise: Promise<T>, signal: AbortSignal): Promise<T> {
  if (signal.aborted) {
    throw signal.reason ?? new DOMException("The operation was aborted.", "AbortError");
  }
  return await new Promise<T>((resolve, reject) => {
    const onAbort = () => {
      reject(signal.reason ?? new DOMException("The operation was aborted.", "AbortError"));
    };
    signal.addEventListener("abort", onAbort, { once: true });
    promise.then(
      (value) => {
        signal.removeEventListener("abort", onAbort);
        resolve(value);
      },
      (err) => {
        signal.removeEventListener("abort", onAbort);
        reject(err);
      },
    );
  });
}

/**
 * Resolves the effective Bearer token from per-request overrides or client default provider.
 */
export async function resolveBearerToken(
  defaultProvider: TokenProvider | undefined,
  opts?: RequestOptions,
): Promise<string> {
  if (opts?.token !== undefined) {
    if (!opts.token) {
      throw new Error("Per-request token must be a non-empty string");
    }
    return opts.token;
  }
  const provider = opts?.tokenProvider ?? defaultProvider;
  if (!provider) {
    throw new CorgiApiError({
      statusCode: 0,
      code: "missing_credentials",
      message: "No token or tokenProvider configured for request",
      retryable: false,
    });
  }
  const token = await provider.getToken(opts?.signal);
  if (!token) {
    throw new CorgiApiError({
      statusCode: 0,
      code: "missing_credentials",
      message: "TokenProvider returned an empty token",
      retryable: false,
    });
  }
  return token;
}
