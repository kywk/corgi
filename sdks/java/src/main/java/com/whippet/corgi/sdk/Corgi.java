package com.whippet.corgi.sdk;

import java.time.*;
import java.util.*;
import java.util.function.LongSupplier;

public final class Corgi {
    private Corgi() {}

    public static Manifest validate(ManifestInput input) {
        return ManifestValidator.validate(input);
    }

    public static CorgiClient connect(Options options) {
        return new CorgiClient(options, true);
    }

    public static PlanResult plan(Options options) throws InterruptedException {
        return RegistrationProtocol.run(options, false).plan();
    }

    public static RegistrationResult register(Options options) throws InterruptedException {
        return RegistrationProtocol.run(options, true);
    }

    public enum Source { DISCOVER, MANIFEST, HYBRID }
    public enum Registration { AUTO, VERIFY_ONLY }

    public enum Profile {
        REALTIME(5), STANDARD(10), BACKGROUND(30);
        final int seconds;
        Profile(int seconds) { this.seconds = seconds; }
    }
    public enum Dispatch { REQUIRE_ONLINE, ALLOW_QUEUE }

    public record Project(String ref, Manifest manifest, Source source, Registration registration,
                          Profile profile, Dispatch dispatch) {
        public Project(String ref, Manifest manifest, Source source, Registration registration) {
            this(ref, manifest, source, registration, Profile.STANDARD, Dispatch.REQUIRE_ONLINE);
        }

        public Project withProfile(Profile value) {
            return new Project(ref, manifest, source, registration, value, dispatch);
        }

        public Project withDispatch(Dispatch value) {
            return new Project(ref, manifest, source, registration, profile, value);
        }

        public Project {
            validateRef(ref);
            if (profile == null || dispatch == null || source == null || registration == null
                    || (source == Source.DISCOVER) != (manifest == null)
                    || (manifest != null && !ref.equals(manifest.ref())))
                throw RegistrationProtocol.configuration("Invalid project source or reference");
        }

        public Project(String ref) { this(ref, null, Source.DISCOVER, Registration.AUTO); }

        public Project(ManifestInput input, Source source, Registration registration) {
            this(validate(input), source, registration);
        }

        public Project(Manifest manifest, Source source, Registration registration) {
            this(manifest.ref(), manifest, source, registration);
        }
    }

    public static final class Options {
        final String endpoint, apiKey;
        final List<Project> projects;
        int attempts = 3;
        boolean insecure;
        boolean automaticHeartbeat = true;
        String application, version, instanceId;
        Duration timeout = Duration.ofSeconds(5),
                initial = Duration.ofSeconds(5), maximum = Duration.ofSeconds(60);
        LongSupplier ticker = System::nanoTime;
        Clock clock = Clock.systemUTC();
        RetryPolicy retry = RetryPolicy.defaults();

        public Options(String endpoint, String apiKey, List<String> projects) {
            this(endpoint, apiKey, projects == null ? new Project[0] :
                    projects.stream().distinct().map(Project::new).toArray(Project[]::new));
        }

        public Options(String endpoint, String apiKey, ManifestInput input) {
            this(endpoint, apiKey, new Project(input, Source.MANIFEST, Registration.AUTO));
        }

        public Options(String endpoint, String apiKey, Project... projects) {
            if (apiKey == null || !apiKey.matches("[!-~]+") || projects == null || projects.length == 0)
                throw RegistrationProtocol.configuration("API key and projects are required");
            this.projects = List.of(projects);
            if (this.projects.stream().map(Project::ref).distinct().count() != projects.length)
                throw RegistrationProtocol.configuration("Duplicate project");
            this.endpoint = endpoint;
            this.apiKey = apiKey;
        }

        public Options maxAttempts(int value) {
            if (value < 1 || value > 3) throw RegistrationProtocol.configuration("Expected 1 to 3 attempts");
            attempts = value;
            return this;
        }

        public Options allowInsecureHttp(boolean value) { insecure = value; return this; }
        /** Keep the initial handshake and manual refreshes, without periodic polling. */
        public Options automaticHeartbeat(boolean value) { automaticHeartbeat = value; return this; }
        public Options retryPolicy(RetryPolicy policy) { retry = policy; return this; }
        public Options observe(String name, String version, UUID instance) {
            for (String value : new String[]{name, version})
                if (value != null && !value.matches("[A-Za-z0-9._-]{1,64}"))
                    throw RegistrationProtocol.configuration("Invalid observation header");
            this.application = name;
            this.version = version;
            this.instanceId = instance == null ? null : instance.toString();
            return this;
        }

        public Options timeout(Duration value) {
            if (positive(value).compareTo(Duration.ofSeconds(5)) > 0)
                throw RegistrationProtocol.configuration("Timeout exceeds five seconds");
            timeout = value;
            return this;
        }
        public Options backoff(Duration start, Duration cap) {
            if (positive(start).compareTo(positive(cap)) > 0) throw RegistrationProtocol.configuration("Invalid backoff");
            initial = start;
            maximum = cap;
            return this;
        }
        Options ticker(LongSupplier value) { ticker = value; return this; }
        Options clock(Clock value) { clock = value; return this; }

        private static Duration positive(Duration value) {
            if (value == null || value.isNegative() || value.isZero())
                throw RegistrationProtocol.configuration("Duration must be positive");
            value.toNanos();
            return value;
        }
    }

    static void validateRef(String ref) {
        if (ref == null || !ref.matches("prj_[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}|(?=.{3,63}$)[a-z0-9]+(?:-[a-z0-9]+)*"))
            throw RegistrationProtocol.configuration("Invalid project ID or slug");
    }
}
