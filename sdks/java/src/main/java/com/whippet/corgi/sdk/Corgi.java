package com.whippet.corgi.sdk;

import java.time.*;
import java.util.List;
import java.util.function.LongSupplier;

public final class Corgi {
    private Corgi() {}

    public static Manifest validate(ManifestInput input) {
        return ManifestValidator.validate(input);
    }

    public static CorgiClient connect(Options options) {
        return new CorgiClient(options);
    }

    public static final class Options {
        final String endpoint, apiKey;
        final List<String> projects;
        boolean insecure;
        Duration interval = Duration.ofSeconds(30), timeout = Duration.ofSeconds(5),
                ttl = Duration.ofSeconds(90), initial = Duration.ofSeconds(5), maximum = Duration.ofSeconds(60);
        LongSupplier ticker = System::nanoTime;
        Clock clock = Clock.systemUTC();
        RetryPolicy retry = RetryPolicy.defaults();

        public Options(String endpoint, String apiKey, List<String> projects) {
            if (apiKey == null || !apiKey.matches("[!-~]+") || projects == null || projects.isEmpty())
                throw new IllegalArgumentException("API key and projects are required");
            projects.forEach(Corgi::validateRef);
            this.projects = List.copyOf(projects);
            this.endpoint = endpoint;
            this.apiKey = apiKey;
        }

        public Options allowInsecureHttp(boolean value) { insecure = value; return this; }
        public Options retryPolicy(RetryPolicy policy) { retry = policy; return this; }
        public Options interval(Duration value) { interval = positive(value); return this; }
        public Options timeout(Duration value) { timeout = positive(value); return this; }
        public Options ttl(Duration value) { ttl = positive(value); return this; }
        public Options backoff(Duration start, Duration cap) {
            if (positive(start).compareTo(positive(cap)) > 0) throw new IllegalArgumentException("Invalid backoff");
            initial = start;
            maximum = cap;
            return this;
        }
        Options ticker(LongSupplier value) { ticker = value; return this; }
        Options clock(Clock value) { clock = value; return this; }

        private static Duration positive(Duration value) {
            if (value == null || value.isNegative() || value.isZero())
                throw new IllegalArgumentException("Duration must be positive");
            value.toNanos();
            return value;
        }
    }

    static void validateRef(String ref) {
        if (ref == null || !ref.matches("prj_[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}|(?=.{3,63}$)[a-z0-9]+(?:-[a-z0-9]+)*"))
            throw new IllegalArgumentException("Invalid project ID or slug");
    }
}
