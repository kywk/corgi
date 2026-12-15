export interface CorgiApiErrorInit {
  statusCode: number;
  code: string;
  message: string;
  retryAfterSeconds?: number;
  retryable: boolean;
  rawBody?: string;
  rpcCode?: number;
  cause?: unknown;
}

/**
 * Unified error class for Corgi Gateway REST errors, A2A 1.0 protocol errors,
 * and client-side security guard rejections.
 */
export class CorgiApiError extends Error {
  readonly statusCode: number;
  readonly code: string;
  readonly retryAfterSeconds?: number;
  readonly retryable: boolean;
  readonly rawBody?: string;
  readonly rpcCode?: number;

  constructor(init: CorgiApiErrorInit) {
    super(init.message, init.cause !== undefined ? { cause: init.cause } : undefined);
    this.name = "CorgiApiError";
    this.statusCode = init.statusCode;
    this.code = init.code;
    this.retryAfterSeconds = init.retryAfterSeconds;
    this.retryable = init.retryable;
    this.rawBody = init.rawBody;
    this.rpcCode = init.rpcCode;
    Object.setPrototypeOf(this, new.target.prototype);
  }
}

const NON_RETRYABLE_STATUSES = new Set([400, 401, 403, 404, 409]);
const RETRYABLE_STATUSES = new Set([429, 502, 503, 504]);

/**
 * Parses a delta-seconds or HTTP-date `Retry-After` HTTP header value.
 * Returns `undefined` if missing or invalid.
 */
export function parseRetryAfterSeconds(headerValue: string | null | undefined): number | undefined {
  if (!headerValue) {
    return undefined;
  }
  const trimmed = headerValue.trim();
  if (/^[A-Za-z]{3}, .* GMT$/.test(trimmed)) {
    const date = Date.parse(trimmed);
    if (Number.isFinite(date)) return Math.max(0, Math.ceil((date - Date.now()) / 1000));
  }
  if (!/^\d+$/.test(trimmed)) {
    return undefined;
  }
  const parsed = Number.parseInt(trimmed, 10);
  if (!Number.isSafeInteger(parsed) || parsed < 0) {
    return undefined;
  }
  return parsed;
}

/**
 * Determines whether a response error is eligible for retry.
 * Never retries 400/401/403/404/409 or A2A `-32602` (invalid params).
 */
export function isRetryableApiError(statusCode: number, code?: string, rpcCode?: number): boolean {
  if (
    code &&
    /budget|subproject_limit|slug_conflict|key_expired|invalid_key|project_inaccessible/.test(code)
  )
    return false;
  if (rpcCode === -32602 || code === "-32602") {
    return false;
  }
  if (NON_RETRYABLE_STATUSES.has(statusCode)) {
    return false;
  }
  return RETRYABLE_STATUSES.has(statusCode);
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

// Match protocolService.run. Only the first reason precedes the generic A2A ErrorInfo.
const GATEWAY_REASONS = new Map([
  ["target_disabled", 403],
  ["project_suspended", 403],
  ["action_denied", 403],
  ["no_eligible_member", 403],
  ["unpublished", 403],
  ["target_inaccessible", 404],
  ["project_inaccessible", 404],
]);

function gatewayReason(status: number, details: unknown): string | undefined {
  if (!Array.isArray(details)) return;
  for (const detail of details) {
    if (!isRecord(detail) || typeof detail.reason !== "string") continue;
    return GATEWAY_REASONS.get(detail.reason) === status ? detail.reason : undefined;
  }
  return undefined;
}

/**
 * Parses both Corgi Gateway REST error bodies (`{"error":{"code","message"}}`)
 * and A2A / JSON-RPC / Google-style HTTP error responses into `CorgiApiError`.
 */
export function parseApiError(
  statusCode: number,
  rawBody: string,
  retryAfterHeader?: string | null,
): CorgiApiError {
  const retryAfterSeconds = parseRetryAfterSeconds(retryAfterHeader);
  let code = `http_${statusCode}`;
  let message = rawBody.trim() || `HTTP ${statusCode}`;
  let rpcCode: number | undefined;

  if (rawBody.trim().length > 0) {
    try {
      const parsed: unknown = JSON.parse(rawBody);
      if (isRecord(parsed)) {
        // Layer 1: Corgi Gateway error or JSON-RPC error object: {"error": {"code": ..., "message": ...}}
        if (isRecord(parsed.error)) {
          const errObj = parsed.error;
          if (typeof errObj.code === "string" && errObj.code.length > 0) {
            code = errObj.code;
          } else if (typeof errObj.code === "number") {
            rpcCode = errObj.code;
            const reason =
              rpcCode === statusCode ? gatewayReason(statusCode, errObj.details) : undefined;
            code = reason ?? String(rpcCode);
          } else if (typeof errObj.status === "string" && errObj.status.length > 0) {
            code = errObj.status;
          }
          if (typeof errObj.message === "string" && errObj.message.length > 0) {
            message = errObj.message;
          }
        } else if (typeof parsed.error === "string" && parsed.error.length > 0) {
          // OAuth2 style error: {"error": "invalid_client", "error_description": "..."}
          code = parsed.error;
          if (typeof parsed.error_description === "string" && parsed.error_description.length > 0) {
            message = parsed.error_description;
          } else {
            message = parsed.error;
          }
        } else {
          // Layer 2: A2A HTTP+JSON / AIP-193 / Problem Details top-level error
          if (typeof parsed.code === "number") {
            if (parsed.code < 0) {
              rpcCode = parsed.code;
              code = String(parsed.code);
            } else if (typeof parsed.status === "string" && parsed.status.length > 0) {
              code = parsed.status;
            } else {
              code = String(parsed.code);
            }
          } else if (typeof parsed.code === "string" && parsed.code.length > 0) {
            code = parsed.code;
          } else if (typeof parsed.status === "string" && parsed.status.length > 0) {
            code = parsed.status;
          } else if (typeof parsed.type === "string" && parsed.type.length > 0) {
            code = parsed.type;
          }

          if (typeof parsed.message === "string" && parsed.message.length > 0) {
            message = parsed.message;
          } else if (typeof parsed.detail === "string" && parsed.detail.length > 0) {
            message = parsed.detail;
          } else if (typeof parsed.title === "string" && parsed.title.length > 0) {
            message = parsed.title;
          }
        }
      }
    } catch {
      // Not JSON; keep trimmed raw text as message
    }
  }

  return new CorgiApiError({
    statusCode,
    code,
    message,
    retryAfterSeconds,
    retryable: isRetryableApiError(statusCode, code, rpcCode),
    rawBody,
    rpcCode,
  });
}
