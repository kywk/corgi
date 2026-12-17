export interface CorgiApiErrorInit {
  statusCode: number;
  code: string;
  message: string;
  retryAfterSeconds?: number;
  retryable: boolean;
  rawBody?: string;
  rpcCode?: number;
  category?: string;
  reasons?: string[];
  traceId?: string;
  actionRequired?: string;
  externalProjectId?: string;
  agentName?: string;
  cause?: unknown;
}

/**
 * Unified error class for Corgi Gateway REST errors, A2A 1.0 protocol errors,
 * and client-side security guard rejections.
 */
export class CorgiApiError extends Error {
  readonly externalProjectId?: string;
  readonly agentName?: string;
  readonly category: string;
  readonly reasons: string[];
  readonly actionRequired?: string;
  readonly traceId?: string;
  readonly retryAfter?: number;
  readonly statusCode: number;
  readonly code: string;
  readonly retryAfterSeconds?: number;
  readonly retryable: boolean;
  readonly rawBody?: string;
  readonly rpcCode?: number;

  constructor(init: CorgiApiErrorInit) {
    super(init.message, init.cause !== undefined ? { cause: init.cause } : undefined);
    this.name = "CorgiApiError";
    this.externalProjectId = init.externalProjectId;
    this.agentName = init.agentName;
    this.category = init.category ?? category(init.statusCode, init.code);
    this.reasons = init.reasons ?? [];
    this.traceId = init.traceId;
    this.actionRequired = init.actionRequired;
    this.retryAfter = init.retryAfterSeconds;
    this.statusCode = init.statusCode;
    this.code = init.code;
    this.retryAfterSeconds = init.retryAfterSeconds;
    this.retryable = init.retryable;
    this.rawBody = init.rawBody;
    this.rpcCode = init.rpcCode;
    Object.setPrototypeOf(this, new.target.prototype);
  }
}

function category(status: number, code: string) {
  if (status === 401 || ["unauthenticated", "credential_suspended", "key_expired"].includes(code))
    return "AuthenticationError";
  if (status === 403 || status === 404 ||
      ["permission_denied", "access_client_mismatch", "project_inaccessible"].includes(code))
    return "AuthorizationError";
  if (status === 409 || /version_conflict|version_mismatch|binding_conflict/.test(code))
    return "VersionConflictError";
  if (status === 429) return "RateLimitError";
  if (status >= 502 || code === "network_error" || code === "transport_error") return "TransportError";
  if (code === "approval_required") return "ApprovalRequiredError";
  return "ExecutionError";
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
  ["task_budget_exhausted", 403],
  ["task_price_unavailable", 403],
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
  let retryAfterSeconds = parseRetryAfterSeconds(retryAfterHeader);
  let details: Partial<CorgiApiErrorInit> = {};
  let retryAllowed = true;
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
          if (typeof errObj.code === "string") {
            if (typeof errObj.retryAfter === "number" && Number.isSafeInteger(errObj.retryAfter)
                && errObj.retryAfter >= 0)
              retryAfterSeconds = Math.max(retryAfterSeconds ?? 0, errObj.retryAfter);
            retryAllowed = errObj.retryable !== false;
            details = {
              traceId: typeof errObj.traceId === "string" ? errObj.traceId : undefined,
              actionRequired: typeof errObj.actionRequired === "string" ? errObj.actionRequired : undefined,
              reasons: Array.isArray(errObj.reasons) ? errObj.reasons.filter(r => typeof r === "string") : [],
            };
          }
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
    ...details,
    retryable: retryAllowed && isRetryableApiError(statusCode, code, rpcCode),
    rawBody,
    rpcCode,
  });
}
