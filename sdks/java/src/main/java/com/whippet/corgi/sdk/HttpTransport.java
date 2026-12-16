package com.whippet.corgi.sdk;

import com.fasterxml.jackson.annotation.JsonInclude;
import com.fasterxml.jackson.databind.DeserializationFeature;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.fasterxml.jackson.databind.SerializationFeature;
import com.fasterxml.jackson.datatype.jsr310.JavaTimeModule;

import java.io.IOException;
import java.io.InputStream;
import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.nio.charset.StandardCharsets;
import java.time.Duration;
import java.util.Map;
import java.util.Optional;
import java.util.concurrent.ExecutionException;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.TimeoutException;

/**
 * Shared HTTP transport with Redirect.NEVER, Retry-After handling, and structured error parsing.
 */
public final class HttpTransport {
    private static final Duration DEFAULT_CONNECT_TIMEOUT = Duration.ofSeconds(10);
    private static final Duration DEFAULT_REQUEST_TIMEOUT = Duration.ofSeconds(30);

    private final HttpClient httpClient;
    private final ObjectMapper objectMapper;
    private final RetryPolicy retryPolicy;
    private final boolean allowInsecureHttp;
    private final Sleeper sleeper;
    private final java.util.Set<java.util.concurrent.CompletableFuture<?>> pendingRequests =
            java.util.concurrent.ConcurrentHashMap.newKeySet();
    private volatile boolean closed;

    void cancelPending() {
        closed = true;
        pendingRequests.forEach(future -> future.cancel(true));
    }

    private <T> HttpResponse<T> exchange(HttpRequest request, HttpResponse.BodyHandler<T> handler)
            throws IOException, InterruptedException {
        if (closed || Thread.currentThread().isInterrupted()) throw cancelled();
        var pending = httpClient.sendAsync(request, handler);
        pendingRequests.add(pending);
        try {
            if (closed) throw cancelled();
            return pending.get(request.timeout().orElse(DEFAULT_REQUEST_TIMEOUT).toNanos(), TimeUnit.NANOSECONDS);
        } catch (java.util.concurrent.CancellationException e) {
            throw cancelled();
        } catch (ExecutionException e) {
            if (e.getCause() instanceof IOException io) throw io;
            throw new IOException("HTTP request failed", e.getCause());
        } catch (TimeoutException e) {
            throw new java.net.http.HttpTimeoutException("Request timed out");
        } finally {
            pendingRequests.remove(pending);
            pending.cancel(true);
        }
    }

    private CorgiApiException cancelled() {
        return new CorgiApiException(0, "interrupted", "HTTP request cancelled", null, false, null);
    }

    @FunctionalInterface
    public interface Sleeper {
        void sleep(Duration duration) throws InterruptedException;
    }

    public HttpTransport(
            HttpClient httpClient,
            RetryPolicy retryPolicy,
            boolean allowInsecureHttp) {
        this(httpClient, retryPolicy, allowInsecureHttp, d -> Thread.sleep(d.toMillis()));
    }

    public HttpTransport(
            HttpClient httpClient,
            RetryPolicy retryPolicy,
            boolean allowInsecureHttp,
            Sleeper sleeper) {
        this.httpClient = httpClient != null
                ? httpClient
                : HttpClient.newBuilder()
                        .followRedirects(HttpClient.Redirect.NEVER)
                        .connectTimeout(DEFAULT_CONNECT_TIMEOUT)
                        .build();
        this.objectMapper = createObjectMapper();
        this.retryPolicy = retryPolicy != null ? retryPolicy : RetryPolicy.defaults();
        this.allowInsecureHttp = allowInsecureHttp;
        this.sleeper = sleeper != null ? sleeper : d -> Thread.sleep(d.toMillis());
    }

    public static ObjectMapper createObjectMapper() {
        return new ObjectMapper()
                .registerModule(new JavaTimeModule())
                .configure(DeserializationFeature.FAIL_ON_UNKNOWN_PROPERTIES, false)
                .configure(SerializationFeature.WRITE_DATES_AS_TIMESTAMPS, false)
                .setSerializationInclusion(JsonInclude.Include.NON_NULL);
    }

    public ObjectMapper objectMapper() {
        return objectMapper;
    }

    public HttpClient httpClient() {
        return httpClient;
    }

    public RetryPolicy retryPolicy() {
        return retryPolicy;
    }

    public boolean isAllowInsecureHttp() {
        return allowInsecureHttp;
    }

    // Bound the entire background exchange, including a stalled response body. No transport retries.
    HttpResponse<byte[]> check(URI uri, Map<String, String> headers, byte[] body, Duration timeout) {
        UrlGuard.validateUri(uri, allowInsecureHttp);
        HttpRequest request = buildRequest(body == null ? "GET" : "POST", uri, headers, body, timeout);
        try {
            var response = exchange(request, HttpResponse.BodyHandlers.ofByteArray());
            if (response.statusCode() == 200 || (body == null && response.statusCode() == 304) ||
                    (response.statusCode() == 201 && uri.getPath().endsWith("/registrations"))) return response;
            throw CorgiApiException.fromHttpResponse(response.statusCode(),
                    new String(response.body(), StandardCharsets.UTF_8), parseRetryAfter(response), objectMapper);
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            throw new CorgiApiException(0, "interrupted", "Check interrupted", null, false, null, e);
        } catch (IOException e) {
            throw new CorgiApiException(0, "transport_error", "Check failed", null, true, null, e);
        }
    }

    public HttpResponse<byte[]> sendBytes(
            String method,
            URI uri,
            Map<String, String> headers,
            byte[] body,
            Duration timeout,
            boolean allowRetry) {
        return sendBytes(method, uri, headers, body, timeout, allowRetry, () -> {});
    }

    HttpResponse<byte[]> sendBytes(String method, URI uri, Map<String, String> headers, byte[] body,
                                   Duration timeout, boolean allowRetry, Runnable beforeAttempt) {
        UrlGuard.validateUri(uri, allowInsecureHttp);
        int maxAttempts = allowRetry ? retryPolicy.getMaxAttempts() : 1;

        for (int attempt = 1; attempt <= maxAttempts; attempt++) {
            beforeAttempt.run();
            HttpRequest request = buildRequest(method, uri, headers, body, timeout);
            try {
                HttpResponse<byte[]> response = exchange(request, HttpResponse.BodyHandlers.ofByteArray());
                int status = response.statusCode();
                if (status >= 200 && status < 300) {
                    return response;
                }
                String rawBody = response.body() != null
                        ? new String(response.body(), StandardCharsets.UTF_8)
                        : "";
                Duration retryAfter = parseRetryAfter(response);
                CorgiApiException error = CorgiApiException.fromHttpResponse(status, rawBody, retryAfter, objectMapper);
                if (allowRetry && error.isRetryable() && attempt < maxAttempts) {
                    sleepBeforeRetry(attempt, error.getRetryAfter());
                    continue;
                }
                throw error;
            } catch (CorgiApiException e) {
                throw e;
            } catch (IOException e) {
                if (allowRetry && attempt < maxAttempts) {
                    sleepBeforeRetry(attempt, null);
                    continue;
                }
                throw new CorgiApiException(
                        0,
                        "transport_error",
                        e.getMessage() != null ? e.getMessage() : e.getClass().getSimpleName(),
                        null,
                        true,
                        null,
                        e);
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
                throw new CorgiApiException(0, "interrupted", "HTTP request interrupted", null, false, null, e);
            }
        }
        throw new CorgiApiException(0, "transport_error", "Exhausted retry attempts", null, false, null);
    }

    public HttpResponse<InputStream> sendStream(
            String method,
            URI uri,
            Map<String, String> headers,
            byte[] body,
            Duration timeout) {
        UrlGuard.validateUri(uri, allowInsecureHttp);
        HttpRequest request = buildRequest(method, uri, headers, body, timeout);
        try {
            HttpResponse<InputStream> response = exchange(request, HttpResponse.BodyHandlers.ofInputStream());
            int status = response.statusCode();
            if (status >= 200 && status < 300) {
                return response;
            }
            String rawBody;
            try (InputStream in = response.body()) {
                rawBody = in != null ? new String(in.readAllBytes(), StandardCharsets.UTF_8) : "";
            }
            Duration retryAfter = parseRetryAfter(response);
            throw CorgiApiException.fromHttpResponse(status, rawBody, retryAfter, objectMapper);
        } catch (CorgiApiException e) {
            throw e;
        } catch (IOException e) {
            throw new CorgiApiException(
                    0,
                    "transport_error",
                    e.getMessage() != null ? e.getMessage() : e.getClass().getSimpleName(),
                    null,
                    true,
                    null,
                    e);
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            throw new CorgiApiException(0, "interrupted", "HTTP stream request interrupted", null, false, null, e);
        }
    }

    public byte[] writeJson(Object value) {
        try {
            return objectMapper.writeValueAsBytes(value);
        } catch (IOException e) {
            throw new IllegalArgumentException("Failed to serialize JSON request body", e);
        }
    }

    public <T> T readJson(byte[] bytes, Class<T> type) {
        try {
            return objectMapper.readValue(bytes, type);
        } catch (IOException e) {
            String raw = bytes != null ? new String(bytes, StandardCharsets.UTF_8) : "";
            throw new CorgiApiException(0, "invalid_json", "Failed to parse JSON response: " + e.getMessage(), null, false, raw, e);
        }
    }

    private HttpRequest buildRequest(
            String method,
            URI uri,
            Map<String, String> headers,
            byte[] body,
            Duration timeout) {
        HttpRequest.Builder builder = HttpRequest.newBuilder()
                .uri(uri)
                .timeout(timeout != null ? timeout : DEFAULT_REQUEST_TIMEOUT);

        if (headers != null) {
            for (Map.Entry<String, String> entry : headers.entrySet()) {
                if (entry.getKey() != null && entry.getValue() != null) {
                    builder.header(entry.getKey(), entry.getValue());
                }
            }
        }

        HttpRequest.BodyPublisher publisher = (body != null && body.length > 0)
                ? HttpRequest.BodyPublishers.ofByteArray(body)
                : HttpRequest.BodyPublishers.noBody();

        builder.method(method, publisher);
        return builder.build();
    }

    public static Duration parseRetryAfter(HttpResponse<?> response) {
        Optional<String> header = response.headers().firstValue("Retry-After");
        if (header.isEmpty()) {
            return null;
        }
        String raw = header.get().trim();
        if (raw.isEmpty()) {
            return null;
        }
        try {
            long seconds = Long.parseLong(raw);
            if (seconds >= 0) {
                return Duration.ofSeconds(seconds);
            }
        } catch (NumberFormatException ignored) {
            try {
                var date = java.time.ZonedDateTime.parse(raw, java.time.format.DateTimeFormatter.RFC_1123_DATE_TIME);
                Duration remaining = Duration.between(java.time.Instant.now(), date.toInstant());
                return remaining.isNegative() ? Duration.ZERO : remaining;
            } catch (java.time.format.DateTimeParseException invalid) {
                return null;
            }
        }
        return null;
    }

    private void sleepBeforeRetry(int attempt, Duration retryAfter) {
        Duration delay = retryPolicy.delayForAttempt(attempt, retryAfter);
        if (delay.isZero() || delay.isNegative()) {
            return;
        }
        try {
            sleeper.sleep(delay);
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            throw new CorgiApiException(0, "interrupted", "Retry sleep interrupted", null, false, null, e);
        }
    }
}
