package com.whippet.corgi.sdk;

import java.time.Instant;
import java.util.*;

/** Immutable local projection. Client items are projects, project items are agents. */
public record Status(Connection connection, String projectId, String name, long revision, boolean required,
                     boolean enabled, String online, boolean available, boolean ready, String reason,
                     String bindingId, Long bindingRevision, String registration,
                     Long activeRevision, Long desiredRevision, boolean pendingApproval,
                     Instant observedAt, Instant lastOnlineAt, Instant onlineValidUntil, Instant statusValidUntil,
                     PlanResult.Problem error, List<Status> items) {
    public enum Connection { INITIALIZING, CONNECTED, DEGRADED, DISCONNECTED, UNAUTHORIZED, CLOSED }

    public Status { items = List.copyOf(items); }

    static Status group(Connection connection, String id, long revision, boolean enabled, String reason,
                        List<Status> items, Set<String> required) {
        boolean available = enabled, ready = enabled;
        for (var item : items) {
            if (required != null && !required.contains(item.name)) continue;
            available &= item.available;
            ready &= item.ready;
        }
        return new Status(connection, id, null, revision, true, enabled, "unknown", available, ready, reason,
                null, null, null, null, null, false, null, null, null, null, null, items);
    }

    public List<Status> unavailableItems() {
        return items.stream().filter(s -> s.required && !s.available).toList();
    }

    public List<Status> notReadyItems() {
        return items.stream().filter(s -> s.required && !s.ready).toList();
    }

    boolean sameState(Status other) {
        return other != null && enabled == other.enabled && online.equals(other.online)
                && available == other.available && ready == other.ready && Objects.equals(reason, other.reason);
    }

    boolean sameRegistration(Status other) {
        return other != null && Objects.equals(registration, other.registration)
                && Objects.equals(desiredRevision, other.desiredRevision) && pendingApproval == other.pendingApproval;
    }

    boolean sameBinding(Status other) {
        return other != null && Objects.equals(bindingId, other.bindingId)
                && Objects.equals(bindingRevision, other.bindingRevision) && Objects.equals(activeRevision, other.activeRevision);
    }
}
