package com.whippet.corgi.sdk;

import java.util.Arrays;

/**
 * Binary payload and metadata returned by {@link AgentClient#downloadArtifact(String, RequestOptions)}.
 */
public final class ArtifactDownload {
    private final byte[] data;
    private final String contentType;
    private final String contentDisposition;

    public ArtifactDownload(byte[] data, String contentType, String contentDisposition) {
        this.data = data != null ? Arrays.copyOf(data, data.length) : new byte[0];
        this.contentType = contentType;
        this.contentDisposition = contentDisposition;
    }

    public byte[] getData() {
        return Arrays.copyOf(data, data.length);
    }

    public String getContentType() {
        return contentType;
    }

    public String getContentDisposition() {
        return contentDisposition;
    }
}
