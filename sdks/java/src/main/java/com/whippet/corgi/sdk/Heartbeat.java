package com.whippet.corgi.sdk;

import com.fasterxml.jackson.core.JsonParser;
import com.fasterxml.jackson.databind.*;
import com.fasterxml.jackson.databind.node.ObjectNode;
import com.whippet.corgi.sdk.PlanResult.*;
import java.io.IOException;
import java.net.URI;
import java.net.http.HttpResponse;
import java.time.*;
import java.time.format.DateTimeFormatter;
import java.util.*;
import java.util.concurrent.ThreadLocalRandom;

final class Heartbeat {
    record Snapshot(String id, String accessClient, Boolean available, long revision,
                    List<AgentStatus> agents, Long serverMinInterval) {}
    record Reply(Snapshot snapshot, Time time, String tag) {}

    record Time(long start, long end, Instant date) {
        long deadline(Instant until, long cap) {
            if (until == null || !until.isAfter(date)) return start;
            Duration remaining = Duration.between(date, until);
            return start + (remaining.getSeconds() >= cap ? Duration.ofSeconds(cap) : remaining).toNanos();
        }
    }

    static Time time(CorgiClient client, long start, HttpResponse<?> response) {
        try {
            var date = response.headers().firstValue("Date").orElseThrow();
            return new Time(start, client.ticker.getAsLong(),
                    ZonedDateTime.parse(date, DateTimeFormatter.RFC_1123_DATE_TIME).toInstant());
        } catch (DateTimeException | NoSuchElementException e) {
            throw invalid();
        }
    }

    static long connectionMillis(Corgi.Profile profile, long minimumMillis) {
        long interval = Math.max(profile.seconds * 1100L, minimumMillis);
        return Math.max(30000, Math.min(interval, Long.MAX_VALUE - 6000) + 6000);
    }

    static long delayMillis(Corgi.Profile profile, int failures, int jitter) {
        if (failures == 0) return profile.seconds * (100 + jitter) * 10L;
        return Math.min(60000, Math.min(60, 5 << Math.min(4, failures - 1)) * (100 + jitter) * 10L);
    }

    static long delayMillis(Corgi.Profile profile, int failures) {
        return delayMillis(profile, failures, ThreadLocalRandom.current().nextInt(-10, 11));
    }

    static CorgiApiException invalid() {
        return new CorgiApiException(0, "invalid_response", "Invalid availability snapshot", null, true, null);
    }

    static Reply read(CorgiClient client, Corgi.Project spec, ProjectResult project, String tag) {
        var headers = new HashMap<>(client.observation);
        String path = client.endpoint + "/v1/projects/" + project.id() + "/availability";
        byte[] body = null;
        var mapper = client.transport.objectMapper();
        var request = mapper.createObjectNode();
        if (spec.manifest() == null) {
            if (tag != null) headers.put("If-None-Match", tag);
        } else {
            String hash = spec.manifest().manifestHash();
            headers.put("Corgi-Manifest-Hash", hash);
            path += "/query";
            request.put("manifestHash", hash).put("includeDiscovered", spec.source() == Corgi.Source.HYBRID);
            var agents = request.putArray("agents");
            for (var demand : spec.manifest().handshakeProject("manifest").path("agents"))
                agents.add(((ObjectNode) demand).retain("name", "requirementHash", "bindingId", "bindingRevision"));
            body = client.transport.writeJson(request);
        }
        long start = client.ticker.getAsLong();
        var response = client.transport.check(URI.create(path), headers, body, client.timeout);
        var time = time(client, start, response);
        var etag = response.headers().firstValue("ETag").orElse(null);
        if (body == null && (etag == null || etag.isBlank())) throw invalid();
        if (response.statusCode() == 304) {
            if (tag == null || !tag.equals(etag)) throw invalid();
            return new Reply(null, time, tag);
        }
        try {
            Snapshot s = mapper.readerFor(Snapshot.class).with(JsonParser.Feature.STRICT_DUPLICATE_DETECTION)
                    .with(DeserializationFeature.FAIL_ON_TRAILING_TOKENS)
                    .without(DeserializationFeature.ACCEPT_FLOAT_AS_INT).readValue(response.body());
            if (s == null || s.available == null || s.agents == null || s.revision < 1
                    || s.serverMinInterval != null && s.serverMinInterval < 0) throw invalid();
            if (!project.id().equals(s.id) || !project.accessClient().equals(s.accessClient))
                throw new CorgiApiException(403, "project_inaccessible", "Snapshot scope changed", null, false, null);
            var ordered = RegistrationProtocol.reconcile(request, s.agents, spec.source());
            return new Reply(new Snapshot(s.id, s.accessClient, s.available, s.revision,
                    ordered, s.serverMinInterval), time, body == null ? etag : null);
        } catch (IOException e) {
            throw invalid();
        }
    }

    static ProjectResult projectWithAgents(ProjectResult p, Snapshot s, List<AgentStatus> agents) {
        return new ProjectResult(p.index(), p.id(), p.slug(), p.name(), p.parentProjectId(), p.accessClient(),
                p.permissions(), s.available, s.revision, agents, p.missing(), p.errors(), s.serverMinInterval);
    }
}
