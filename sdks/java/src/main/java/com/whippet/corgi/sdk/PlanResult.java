package com.whippet.corgi.sdk;

import java.time.Instant;
import java.util.List;
import java.util.Objects;

/** Ordered, read-only handshake projections. One exchange per requested project. */
public record PlanResult(List<Handshake> projects) {
    public PlanResult { projects = List.copyOf(projects); }

    public record Workspace(String id, String name) {}
    public record ApiKey(String name, Instant expiresAt) {}
    public record Handshake(String ref, Workspace workspace, ApiKey apiKey,
                            List<String> supported, List<String> negotiated, ProjectResult project) {
        public Handshake {
            supported = List.copyOf(supported);
            negotiated = List.copyOf(negotiated);
        }
    }

    public record ProjectResult(Integer index, String id, String slug, String name, String parentProjectId,
                                String accessClient, ProjectInfo.Permissions permissions, boolean available,
                                long revision, List<AgentStatus> agents, List<Manifest.ResourceIndex> missing,
                                List<Problem> errors, Long serverMinInterval) {
        public ProjectResult {
            Objects.requireNonNull(index);
            agents = List.copyOf(agents);
            missing = List.copyOf(missing);
            errors = errors == null ? List.of() : List.copyOf(errors);
        }
    }

    public record AgentStatus(String name, String bindingId, Long bindingRevision, boolean enabled,
                              String online, boolean available, boolean ready, String reason, Problem error,
                              String registration, Instant observedAt, Instant lastOnlineAt, Instant onlineValidUntil,
                              Instant statusValidUntil, boolean allowQueue, Long activeRevision, Long desiredRevision,
                              boolean pendingApproval, List<String> capabilities) {
        public AgentStatus { capabilities = capabilities == null ? List.of() : List.copyOf(capabilities); }

        static AgentStatus unassigned(String name) {
            var error = new Problem("unassigned", "No assignment", false, "none", null, null, null, List.of());
            return new AgentStatus(name, null, null, false, "unknown", false, false, error.code(), error,
                    null, null, null, null, null, false, null, null, false, List.of());
        }
    }

    public record Problem(String code, String message, boolean retryable, String actionRequired,
                          String traceId, Long retryAfter, Integer index, List<String> reasons) {
        public Problem { reasons = reasons == null ? List.of() : List.copyOf(reasons); }
    }
}
