package com.whippet.corgi.sdk;

import com.sun.net.httpserver.HttpServer;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;

import java.io.IOException;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.time.Clock;
import java.time.Instant;
import java.time.ZoneId;
import java.time.ZoneOffset;
import java.util.ArrayList;
import java.util.List;
import java.util.concurrent.Callable;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.Future;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.concurrent.atomic.AtomicReference;

import static org.junit.jupiter.api.Assertions.*;

class OAuthClientCredentialsProviderTest {
    private HttpServer server;
    private String tokenUrl;

    @BeforeEach
    void setUp() throws IOException {
        server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.start();
        tokenUrl = "http://127.0.0.1:" + server.getAddress().getPort() + "/oauth/token";
    }

    @AfterEach
    void tearDown() {
        if (server != null) {
            server.stop(0);
        }
    }

    @Test
    void rejectsInsecureHttpByDefault() {
        assertThrows(
                IllegalArgumentException.class,
                () -> OAuthClientCredentialsProvider.builder()
                        .tokenUrl("http://idp.example/oauth/token")
                        .clientId("svc")
                        .clientSecret("sec")
                        .build());
    }

    @Test
    void cachesTokenAndRefreshes30SecondsBeforeExpiry() {
        AtomicInteger tokenCalls = new AtomicInteger();
        AtomicReference<String> seenContentType = new AtomicReference<>();
        AtomicReference<String> seenBody = new AtomicReference<>();

        server.createContext("/oauth/token", exchange -> {
            int n = tokenCalls.incrementAndGet();
            seenContentType.set(exchange.getRequestHeaders().getFirst("Content-Type"));
            seenBody.set(new String(exchange.getRequestBody().readAllBytes(), StandardCharsets.UTF_8));
            String resp = "{\"access_token\":\"jwt-" + n + "\",\"token_type\":\"Bearer\",\"expires_in\":120}";
            byte[] bytes = resp.getBytes(StandardCharsets.UTF_8);
            exchange.getResponseHeaders().add("Content-Type", "application/json");
            exchange.sendResponseHeaders(200, bytes.length);
            try (OutputStream os = exchange.getResponseBody()) {
                os.write(bytes);
            }
        });

        MutableClock clock = new MutableClock(Instant.parse("2026-01-01T00:00:00Z"));
        OAuthClientCredentialsProvider provider = OAuthClientCredentialsProvider.builder()
                .tokenUrl(tokenUrl)
                .clientId("notes-web")
                .clientSecret("super-secret")
                .scope("discover invoke read")
                .allowInsecureHttp(true)
                .clock(clock)
                .build();

        assertEquals("jwt-1", provider.getToken());
        assertEquals(1, tokenCalls.get());
        assertEquals("application/x-www-form-urlencoded", seenContentType.get());
        assertTrue(seenBody.get().contains("grant_type=client_credentials"));
        assertTrue(seenBody.get().contains("client_id=notes-web"));
        assertTrue(seenBody.get().contains("client_secret=super-secret"));
        assertTrue(seenBody.get().contains("scope=discover+invoke+read"));

        // 89 seconds elapsed -> 31s left (> 30s refresh window), still cached
        clock.advanceSeconds(89);
        assertEquals("jwt-1", provider.getToken());
        assertEquals(1, tokenCalls.get());

        // 90 seconds elapsed -> 30s left (within 30s refresh window), refreshes automatically
        clock.advanceSeconds(1);
        assertEquals("jwt-2", provider.getToken());
        assertEquals(2, tokenCalls.get());
    }

    @Test
    void concurrentTokenFetchIsThreadSafeAndSingleFlight() throws Exception {
        AtomicInteger tokenCalls = new AtomicInteger();
        server.createContext("/oauth/token", exchange -> {
            int n = tokenCalls.incrementAndGet();
            try {
                Thread.sleep(30);
            } catch (InterruptedException ignored) {
                Thread.currentThread().interrupt();
            }
            String resp = "{\"access_token\":\"shared-jwt-" + n + "\",\"expires_in\":300}";
            byte[] bytes = resp.getBytes(StandardCharsets.UTF_8);
            exchange.getResponseHeaders().add("Content-Type", "application/json");
            exchange.sendResponseHeaders(200, bytes.length);
            try (OutputStream os = exchange.getResponseBody()) {
                os.write(bytes);
            }
        });

        OAuthClientCredentialsProvider provider = OAuthClientCredentialsProvider.builder()
                .tokenUrl(tokenUrl)
                .clientId("svc")
                .clientSecret("sec")
                .allowInsecureHttp(true)
                .build();

        ExecutorService pool = Executors.newFixedThreadPool(8);
        try {
            List<Callable<String>> tasks = new ArrayList<>();
            for (int i = 0; i < 8; i++) {
                tasks.add(provider::getToken);
            }
            List<Future<String>> futures = pool.invokeAll(tasks);
            for (Future<String> f : futures) {
                assertEquals("shared-jwt-1", f.get());
            }
        } finally {
            pool.shutdownNow();
        }
        assertEquals(1, tokenCalls.get());
    }

    private static final class MutableClock extends Clock {
        private Instant current;

        MutableClock(Instant initial) {
            this.current = initial;
        }

        void advanceSeconds(long seconds) {
            this.current = this.current.plusSeconds(seconds);
        }

        @Override
        public ZoneId getZone() {
            return ZoneOffset.UTC;
        }

        @Override
        public Clock withZone(ZoneId zone) {
            return this;
        }

        @Override
        public Instant instant() {
            return current;
        }
    }
}
