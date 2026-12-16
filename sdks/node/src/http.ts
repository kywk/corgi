import { CorgiApiError, parseApiError } from "./errors.js";
import type { FetchLike, RetryPolicy } from "./types.js";

export interface NormalizedRetryPolicy {
  maxRetries: number;
  initialBackoffMs: number;
  maxBackoffMs: number;
  backoffMultiplier: number;
  jitter: boolean;
}

export function normalizeRetryPolicy(policy?: RetryPolicy): NormalizedRetryPolicy {
  return {
    maxRetries: Math.min(3, Math.max(0, Math.floor(policy?.maxRetries ?? 3))),
    initialBackoffMs: policy?.initialBackoffMs ?? 200,
    maxBackoffMs: policy?.maxBackoffMs ?? 5000,
    backoffMultiplier: policy?.backoffMultiplier ?? 2,
    jitter: policy?.jitter ?? true,
  };
}

/**
 * Validates that a URL is well-formed, contains no embedded userinfo (username/password),
 * and uses `https:` (or `http:` when `allowInsecureHttp` is explicitly enabled).
 */
export function validateUrl(rawUrl: string, allowInsecureHttp: boolean): URL {
  let parsed: URL;
  try {
    parsed = new URL(rawUrl);
  } catch (err) {
    throw new CorgiApiError({
      statusCode: 0,
      code: "invalid_url",
      message: `Invalid URL: ${rawUrl}`,
      retryable: false,
      cause: err,
    });
  }

  if (parsed.username !== "" || parsed.password !== "") {
    throw new CorgiApiError({
      statusCode: 0,
      code: "invalid_url",
      message: "URLs with embedded credentials (username/password) are not allowed",
      retryable: false,
    });
  }

  if (parsed.protocol === "https:") {
    return parsed;
  }
  if (parsed.protocol === "http:" && allowInsecureHttp) {
    return parsed;
  }

  throw new CorgiApiError({
    statusCode: 0,
    code: "insecure_url",
    message: `HTTPS is required (got protocol "${parsed.protocol}"). Set allowInsecureHttp: true only for local testing.`,
    retryable: false,
  });
}

/**
 * Validates both URLs and ensures they share the exact same origin (protocol + host).
 */
export function assertSameOrigin(
  targetRawUrl: string,
  referenceRawUrl: string,
  allowInsecureHttp: boolean,
): URL {
  const target = validateUrl(targetRawUrl, allowInsecureHttp);
  const reference = validateUrl(referenceRawUrl, allowInsecureHttp);
  if (target.protocol !== reference.protocol || target.host !== reference.host) {
    throw new CorgiApiError({
      statusCode: 0,
      code: "origin_mismatch",
      message: `URL origin mismatch: expected ${reference.protocol}//${reference.host}, got ${target.protocol}//${target.host}`,
      retryable: false,
    });
  }
  return target;
}

/**
 * Appends a relative path suffix to a base URL while preserving any deployment path prefix.
 */
export function joinUrlPath(baseUrl: string, suffix: string): string {
  const trimmedBase = baseUrl.replace(/\/+$/, "");
  const normalizedSuffix = suffix.startsWith("/") ? suffix : `/${suffix}`;
  return `${trimmedBase}${normalizedSuffix}`;
}

/**
 * Sleep helper that respects an optional `AbortSignal`.
 */
export async function sleepWithSignal(ms: number, signal?: AbortSignal): Promise<void> {
  while (ms > 2147483647) {
    await sleepWithSignal(2147483647, signal);
    ms -= 2147483647;
  }
  if (ms <= 0) {
    if (signal?.aborted) {
      throw signal.reason ?? new DOMException("The operation was aborted.", "AbortError");
    }
    return;
  }
  if (signal?.aborted) {
    throw signal.reason ?? new DOMException("The operation was aborted.", "AbortError");
  }
  await new Promise<void>((resolve, reject) => {
    const timer = setTimeout(() => {
      signal?.removeEventListener("abort", onAbort);
      resolve();
    }, ms);
    const onAbort = () => {
      clearTimeout(timer);
      reject(signal?.reason ?? new DOMException("The operation was aborted.", "AbortError"));
    };
    signal?.addEventListener("abort", onAbort, { once: true });
  });
}

function computeBackoffMs(
  attemptIndex: number,
  policy: NormalizedRetryPolicy,
  retryAfterSeconds?: number,
): number {
  if (retryAfterSeconds !== undefined) {
    return retryAfterSeconds * 1000;
  }
  const base = Math.min(
    policy.maxBackoffMs,
    policy.initialBackoffMs * Math.pow(policy.backoffMultiplier, attemptIndex),
  );
  if (!policy.jitter) {
    return Math.round(base);
  }
  // Full jitter in [50%, 100%] of base delay
  return Math.round(base * (0.5 + Math.random() * 0.5));
}

function isAbortError(err: unknown, signal?: AbortSignal): boolean {
  if (signal?.aborted) {
    return true;
  }
  if (err instanceof Error && err.name === "AbortError") {
    return true;
  }
  return false;
}

function transientNetworkError(err: unknown): boolean {
  if (!(err instanceof Error)) return false;
  const code = (err.cause as NodeJS.ErrnoException | undefined)?.code ?? (err as NodeJS.ErrnoException).code;
  if (code) return ["ECONNRESET", "ECONNREFUSED", "ECONNABORTED", "EPIPE", "ETIMEDOUT", "EAI_AGAIN",
    "ENETUNREACH", "EHOSTUNREACH", "UND_ERR_SOCKET", "UND_ERR_CONNECT_TIMEOUT",
    "UND_ERR_HEADERS_TIMEOUT", "UND_ERR_BODY_TIMEOUT"].includes(code);
  return err.name === "NetworkError" || /^(fetch failed|terminated|network error|unexpected EOF)\b/i.test(err.message);
}

export interface HttpRequestParams {
  fetch: FetchLike;
  url: string;
  method: string;
  headers?: Record<string, string>;
  body?: string;
  signal?: AbortSignal;
  allowInsecureHttp: boolean;
  allowRetry: boolean;
  conditional?: boolean;
  /** Buffer successful creates so a dropped body can replay with the same key. */
  subprojectCreate?: boolean;
  /** Only buffered native messages:send can replay after validating the original pin. */
  checkNativeSend?: () => void;
  retryPolicy: NormalizedRetryPolicy;
}

/**
 * Executes an HTTP request with security guards (`redirect: "manual"`, HTTPS check)
 * and policy-governed retry logic.
 * Returns the raw `Response` on 2xx success; throws `CorgiApiError` on 3xx/4xx/5xx.
 */
export async function executeHttpRequest(params: HttpRequestParams): Promise<Response> {
  validateUrl(params.url, params.allowInsecureHttp);

  const buffered = params.subprojectCreate || !!params.checkNativeSend;
  const maxAttempts = params.allowRetry ? Math.max(1, params.retryPolicy.maxRetries + 1) : 1;

  for (let attempt = 0; attempt < maxAttempts; attempt++) {
    if (params.signal?.aborted) {
      throw params.signal.reason ?? new DOMException("The operation was aborted.", "AbortError");
    }

    params.checkNativeSend?.();
    let response: Response;
    try {
      response = await params.fetch(params.url, {
        method: params.method,
        headers: buffered ? { ...params.headers } : params.headers,
        body: params.body,
        redirect: "manual",
        signal: params.signal,
      });
      if (buffered && (response.status === 200 || params.subprojectCreate && response.status === 201)) {
        // Include a dropped response body in the same retry budget as fetch.
        const bytes = await response.arrayBuffer();
        params.signal?.throwIfAborted();
        return new Response(bytes, { status: response.status, headers: response.headers });
      }
    } catch (err) {
      if (err instanceof CorgiApiError || isAbortError(err, params.signal)) {
        throw err;
      }
      const transient = !buffered || transientNetworkError(err);
      const isLast = !transient || attempt >= maxAttempts - 1;
      if (isLast) {
        throw new CorgiApiError({
          statusCode: 0,
          code: "network_error",
          message: err instanceof Error ? err.message : "Network request failed",
          retryable: transient,
          cause: err,
        });
      }
      const delayMs = computeBackoffMs(attempt, params.retryPolicy);
      await sleepWithSignal(delayMs, params.signal);
      continue;
    }

    if (params.conditional && response.status === 304) return response;
    if (response.status >= 300 && response.status < 400) {
      // Drain body if any to free socket
      try {
        await response.body?.cancel();
      } catch {
        // ignore cancel errors
      }
      throw new CorgiApiError({
        statusCode: response.status,
        code: "redirect_not_allowed",
        message: `HTTP redirect (${response.status}) is not allowed`,
        retryable: false,
      });
    }

    if (response.ok) {
      return response;
    }

    const rawBody = await response.text();
    const apiError = parseApiError(response.status, rawBody, response.headers.get("retry-after"));

    // A transient HTTP status must never override a definitive Gateway rejection.
    if (buffered && apiError.retryable &&
        (/_(conflict|mismatch|revoked|disabled|suspended|denied|expired|canceled|cancelled)$/.test(apiError.code) ||
         ["dependency_unavailable", "unauthenticated", "approval_required"].includes(apiError.code))) {
      throw new CorgiApiError({ ...apiError, message: apiError.message, retryable: false });
    }
    const isLast = attempt >= maxAttempts - 1;
    if (!params.allowRetry || !apiError.retryable || isLast) {
      throw apiError;
    }

    const delayMs = buffered
      ? Math.max(computeBackoffMs(attempt, params.retryPolicy), (apiError.retryAfterSeconds ?? 0) * 1000)
      : computeBackoffMs(attempt, params.retryPolicy, apiError.retryAfterSeconds);
    await sleepWithSignal(delayMs, params.signal);
  }

  // Unreachable, satisfies TypeScript control-flow analysis
  throw new CorgiApiError({
    statusCode: 0,
    code: "unexpected_error",
    message: "Request loop terminated unexpectedly",
    retryable: false,
  });
}
