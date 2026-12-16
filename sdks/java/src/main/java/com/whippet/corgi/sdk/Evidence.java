package com.whippet.corgi.sdk;

import com.whippet.corgi.sdk.PlanResult.AgentStatus;
import java.time.Instant;
import java.util.Objects;

/** Both deadlines use monotonic time. Repeated observations cannot extend the same evidence. */
record Evidence(AgentStatus agent, Manifest manifest, long onlineUntil, long validUntil) {
    static Evidence from(AgentStatus a, Manifest manifest, Heartbeat.Time time, Evidence previous) {
        if (a.observedAt() == null || a.onlineValidUntil() == null || a.statusValidUntil() == null) {
            if (a.enabled() || a.available()) throw Heartbeat.invalid();
            return new Evidence(a, manifest, time.start(), time.start());
        }
        Instant health = a.onlineValidUntil();
        if (health.isAfter(a.observedAt().plusSeconds(30))) health = a.observedAt().plusSeconds(30);
        long online = time.deadline(health, 30);
        long valid = time.deadline(a.statusValidUntil(), 90);
        if (previous != null && Objects.equals(a.bindingId(), previous.agent.bindingId())
                && Objects.equals(a.bindingRevision(), previous.agent.bindingRevision())) {
            if (a.observedAt().equals(previous.agent.observedAt()))
                online = Math.min(online, previous.onlineUntil);
            if (a.statusValidUntil().equals(previous.agent.statusValidUntil()))
                valid = Math.min(valid, previous.validUntil);
        }
        return new Evidence(a, manifest, online, valid);
    }

    NativeMessage.Binding binding() {
        return agent.bindingId() == null ? null : new NativeMessage.Binding(agent.name(), agent.bindingId(),
                agent.bindingRevision(), manifest == null ? null : manifest.manifestHash());
    }

    boolean sameVersion(Evidence other) {
        return Objects.equals(agent.bindingId(), other.agent.bindingId())
                && Objects.equals(agent.bindingRevision(), other.agent.bindingRevision());
    }

    boolean replaces(Evidence old) {
        if (approved() || sameVersion(old)) return true;
        return agent.error() != null && java.util.Set.of("permission_denied", "resource_revoked",
                "project_inaccessible").contains(agent.error().code());
    }

    boolean approved() {
        return agent.enabled() && (agent.registration() == null || "enabled".equals(agent.registration()));
    }
}
