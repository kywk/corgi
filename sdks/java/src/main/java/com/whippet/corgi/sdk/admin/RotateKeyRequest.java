package com.whippet.corgi.sdk.admin;

import java.time.Instant;

public record RotateKeyRequest(long revision, Instant expiresAt, Integer overlapDays) {}
