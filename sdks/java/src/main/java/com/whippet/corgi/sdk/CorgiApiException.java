package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;

import java.time.Duration;

/**
 * Unchecked exception representing HTTP, Corgi Gateway, A2A protocol, or transport errors.
 */
public class CorgiApiException extends RuntimeException {
    private final int statusCode;
    private final String code;
    private final Duration retryAfter;
    private final boolean retryable;
    private final String rawBody;

    public CorgiApiException(
            int statusCode,
            String code,
            String message,
            Duration retryAfter,
            boolean retryable,
            String rawBody,
            Throwable cause) {
        super(formatMessage(statusCode, code, message), cause);
        this.statusCode = statusCode;
        this.code = code;
        this.retryAfter = retryAfter;
        this.retryable = retryable;
        this.rawBody = rawBody;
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

        if (rawBody != null && !rawBody.isBlank()) {
            try {
                JsonNode root = mapper.readTree(rawBody);
                if (root != null && root.isObject()) {
                    JsonNode errNode = root.get("error");
                    if (errNode != null && errNode.isObject()) {
                        code = extractErrorCode(errNode, statusCode);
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

        boolean retryable = isRetryableError(statusCode, code);
        return new CorgiApiException(statusCode, code, detailMessage, retryAfter, retryable, rawBody);
    }

    public static boolean isRetryableError(int statusCode, String code) {
        if ("-32602".equals(code) || (code != null && (code.startsWith("budget_")
                || code.startsWith("subproject_limit") || code.equals("slug_conflict")))) {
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
