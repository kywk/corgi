package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;

import java.time.Duration;
import java.util.List;

/**
 * Unchecked exception representing HTTP, Corgi Gateway, A2A protocol, or transport errors.
 */
public class CorgiApiException extends RuntimeException {
    private final int statusCode;
    private final String code;
    private final Duration retryAfter;
    private final boolean retryable;
    private final String rawBody;
    private final String category;
    private final PlanResult.Problem problem;

    public CorgiApiException(
            int statusCode,
            String code,
            String message,
            Duration retryAfter,
            boolean retryable,
            String rawBody,
            Throwable cause) {
        this(statusCode, code, message, retryAfter, retryable, rawBody, cause, null, null);
    }

    CorgiApiException(int statusCode, String code, String message, Duration retryAfter,
                      boolean retryable, String rawBody, Throwable cause, String category, PlanResult.Problem problem) {
        super(formatMessage(statusCode, code, message), cause);
        this.statusCode = statusCode;
        this.code = code;
        this.retryAfter = retryAfter;
        this.retryable = retryable;
        this.rawBody = rawBody;
        this.problem = problem;
        this.category = category;
    }

    public List<String> getReasons() { return problem == null ? List.of() : problem.reasons(); }
    public String getTraceId() { return problem == null ? null : problem.traceId(); }
    public String getActionRequired() { return problem == null ? null : problem.actionRequired(); }
    public PlanResult.Problem getProblem() { return problem; }

    public String getCategory() {
        if ("invalid_key".equals(code) || "key_expired".equals(code) || statusCode == 401 || "unauthenticated".equals(code) || "credential_suspended".equals(code))
            return "AuthenticationError";
        if (statusCode == 403 || statusCode == 404 || "permission_denied".equals(code)
                || "access_client_mismatch".equals(code) || "project_inaccessible".equals(code))
            return "AuthorizationError";
        if (statusCode == 409 || "version_conflict".equals(code) || "version_mismatch".equals(code)
                || "binding_conflict".equals(code)) return "VersionConflictError";
        if (statusCode == 429 || "rate_limited".equals(code)) return "RateLimitError";
        if (statusCode >= 502 && statusCode <= 504 || "transport_error".equals(code)) return "TransportError";
        if ("pending_review".equals(code) || "changes_requested".equals(code)) return "ApprovalRequiredError";
        if ("agent_offline".equals(code) || "offline".equals(code)) return "AgentOfflineError";
        if (this instanceof AgentUnavailableException) return "AgentUnavailableError";
        return category == null ? "ExecutionError" : category;
    }

    public CorgiApiException(
            int statusCode,
            String code,
            String message,
            Duration retryAfter,
            boolean retryable,
            String rawBody) {
        this(statusCode, code, message, retryAfter, retryable, rawBody, null);
    }

    private static String formatMessage(int statusCode, String code, String message) {
        StringBuilder sb = new StringBuilder();
        if (statusCode > 0) {
            sb.append("HTTP ").append(statusCode);
        } else {
            sb.append("Corgi API error");
        }
        if (code != null && !code.isBlank()) {
            sb.append(" [").append(code).append("]");
        }
        if (message != null && !message.isBlank()) {
            sb.append(": ").append(message);
        }
        return sb.toString();
    }

    public int getStatusCode() {
        return statusCode;
    }

    public String getCode() {
        return code;
    }

    public Duration getRetryAfter() {
        return retryAfter;
    }

    public boolean isRetryable() {
        return retryable;
    }

    public String getRawBody() {
        return rawBody;
    }

    /**
     * Parses both Corgi Gateway error payloads ({"error":{"code","message"}})
     * and A2A error payloads (google.rpc.Status, JSON-RPC error object, flat {"code","message"}, or RFC 7807 Problem Details).
     */
    public static CorgiApiException fromHttpResponse(
            int statusCode,
            String rawBody,
            Duration retryAfter,
            ObjectMapper mapper) {
        String code = null;
        String detailMessage = null;
        PlanResult.Problem problem = null;
        boolean serverAllowsRetry = true;

        if (rawBody != null && !rawBody.isBlank()) {
            try {
                JsonNode root = mapper.readTree(rawBody);
                if (root != null && root.isObject()) {
                    JsonNode errNode = root.get("error");
                    if (errNode != null && errNode.isObject()) {
                        code = extractErrorCode(errNode, statusCode);
                        serverAllowsRetry = errNode.path("retryable").asBoolean(true);
                        var seconds = errNode.path("retryAfter");
                        if (seconds.isIntegralNumber() && seconds.canConvertToLong() && seconds.longValue() >= 0
                                && (retryAfter == null || seconds.longValue() > retryAfter.getSeconds()))
                            retryAfter = Duration.ofSeconds(seconds.longValue());
                        if (errNode.has("traceId") && errNode.has("retryable"))
                            problem = mapper.treeToValue(errNode, PlanResult.Problem.class);
                        detailMessage = extractText(errNode.get("message"));
                        if (detailMessage == null) {
                            detailMessage = extractText(errNode.get("detail"));
                        }
                    } else if (errNode != null && errNode.isTextual()) {
                        code = errNode.asText();
                        detailMessage = extractText(root.get("error_description"));
                        if (detailMessage == null) {
                            detailMessage = extractText(root.get("message"));
                        }
                    }

                    if (code == null) {
                        code = extractScalarAsString(root.get("code"));
                    }
                    if (code == null) {
                        code = extractText(root.get("type"));
                    }
                    if (detailMessage == null) {
                        detailMessage = extractText(root.get("message"));
                    }
                    if (detailMessage == null) {
                        detailMessage = extractText(root.get("detail"));
                    }
                    if (detailMessage == null) {
                        detailMessage = extractText(root.get("title"));
                    }
                }
            } catch (Exception ignored) {
                // Non-JSON error body; keep rawBody for diagnostics.
            }
        }

        if (code == null || code.isBlank()) {
            if (statusCode >= 300 && statusCode < 400) {
                code = "redirect_rejected";
            } else {
                code = "http_" + statusCode;
            }
        }
        if (detailMessage == null || detailMessage.isBlank()) {
            if (statusCode >= 300 && statusCode < 400) {
                detailMessage = "HTTP redirects are disabled by security policy";
            } else if (rawBody != null && !rawBody.isBlank()) {
                detailMessage = rawBody.length() > 256 ? rawBody.substring(0, 256) : rawBody;
            } else {
                detailMessage = "Request failed with HTTP status " + statusCode;
            }
        }

        boolean retryable = serverAllowsRetry && isRetryableError(statusCode, code);
        return new CorgiApiException(statusCode, code, detailMessage, retryAfter, retryable, rawBody,
                null, null, problem);
    }

    public static boolean isRetryableError(int statusCode, String code) {
        if ("-32602".equals(code) || (code != null && (code.startsWith("budget_")
                || code.endsWith("_conflict") || code.endsWith("_revoked") || code.equals("version_mismatch")
                || code.equals("binding_disabled") || code.equals("project_inaccessible")
                || code.startsWith("subproject_limit")))) {
            return false;
        }
        if (statusCode == 400 || statusCode == 401 || statusCode == 403
                || statusCode == 404 || statusCode == 409) {
            return false;
        }
        return statusCode == 429 || statusCode == 502 || statusCode == 503 || statusCode == 504;
    }

    private static String extractErrorCode(JsonNode error, int statusCode) {
        JsonNode code = error.path("code");
        JsonNode details = error.path("details");
        // A2A puts the Gateway reason before the generic google.rpc.ErrorInfo reason.
        if (statusCode >= 400 && code.isIntegralNumber() && code.asLong() == statusCode && details.isArray()) {
            for (JsonNode detail : details) {
                String reason = extractText(detail.get("reason"));
                if (reason != null && !reason.isBlank()) return reason;
            }
        }
        return extractScalarAsString(code);
    }

    private static String extractScalarAsString(JsonNode node) {
        if (node == null || node.isNull()) {
            return null;
        }
        if (node.isTextual()) {
            return node.asText();
        }
        if (node.isNumber()) {
            return node.numberValue().toString();
        }
        return null;
    }

    private static String extractText(JsonNode node) {
        if (node == null || node.isNull() || !node.isTextual()) {
            return null;
        }
        return node.asText();
    }
}
