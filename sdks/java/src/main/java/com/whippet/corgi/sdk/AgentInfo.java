package com.whippet.corgi.sdk;

public record AgentInfo(String projectId, String name, String bindingId, Long bindingRevision,
                        Long activeRevision, Long desiredRevision, boolean pendingApproval) {}
