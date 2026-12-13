package com.whippet.corgi.sdk;

import java.util.Map;

/**
 * A2A 1.0 message or artifact part.
 */
public final class Part {
    private String text;
    private Map<String, Object> data;
    private String url;
    private String raw;
    private String mediaType;
    private String filename;
    private Map<String, Object> metadata;

    public Part() {}

    public static Part text(String text) {
        Part part = new Part();
        part.setText(text);
        return part;
    }

    public static Part data(Map<String, Object> data) {
        Part part = new Part();
        part.setData(data);
        return part;
    }

    public static Part url(String url, String mediaType, String filename) {
        Part part = new Part();
        part.setUrl(url);
        part.setMediaType(mediaType);
        part.setFilename(filename);
        return part;
    }

    public String getText() {
        return text;
    }

    public void setText(String text) {
        this.text = text;
    }

    public Map<String, Object> getData() {
        return data;
    }

    public void setData(Map<String, Object> data) {
        this.data = data;
    }

    public String getUrl() {
        return url;
    }

    public void setUrl(String url) {
        this.url = url;
    }

    public String getRaw() {
        return raw;
    }

    public void setRaw(String raw) {
        this.raw = raw;
    }

    public String getMediaType() {
        return mediaType;
    }

    public void setMediaType(String mediaType) {
        this.mediaType = mediaType;
    }

    public String getFilename() {
        return filename;
    }

    public void setFilename(String filename) {
        this.filename = filename;
    }

    public Map<String, Object> getMetadata() {
        return metadata;
    }

    public void setMetadata(Map<String, Object> metadata) {
        this.metadata = metadata;
    }
}
