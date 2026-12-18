package com.whippet.corgi.sdk;

import java.util.List;
import java.util.Map;

/**
 * Request body for {@code POST /message:send} and {@code POST /message:stream}.
 */
public final class SendMessageRequest {
    private Message message;
    private SendMessageConfiguration configuration;
    private Map<String, Object> metadata;

    @com.fasterxml.jackson.annotation.JsonIgnore
    public List<ConsumerTool> getConsumerTools() { return consumerTools; }

    private List<ConsumerTool> consumerTools = List.of();

    public SendMessageRequest() {}

    private SendMessageRequest(Builder builder) {
        this.message = builder.message;
        this.consumerTools = builder.consumerTools;
        this.configuration = builder.configuration;
        this.metadata = builder.metadata;
    }

    public static Builder builder() {
        return new Builder();
    }

    /**
     * Convenience factory for a structured data payload message.
     */
    public static SendMessageRequest ofData(Map<String, Object> data) {
        return builder()
                .message(Message.builder().addPart(Part.data(data)).build())
                .build();
    }

    /**
     * Convenience factory for a plain text message.
     */
    public static SendMessageRequest ofText(String text) {
        return builder()
                .message(Message.builder().addPart(Part.text(text)).build())
                .build();
    }

    public SendMessageRequest withMessage(Message updatedMessage) {
        SendMessageRequest copy = new SendMessageRequest();
        copy.consumerTools = consumerTools;
        copy.setMessage(updatedMessage);
        copy.setConfiguration(this.configuration);
        copy.setMetadata(this.metadata);
        return copy;
    }

    public Message getMessage() {
        return message;
    }

    public void setMessage(Message message) {
        this.message = message;
    }

    public SendMessageConfiguration getConfiguration() {
        return configuration;
    }

    public void setConfiguration(SendMessageConfiguration configuration) {
        this.configuration = configuration;
    }

    public Map<String, Object> getMetadata() {
        return metadata;
    }

    public void setMetadata(Map<String, Object> metadata) {
        this.metadata = metadata;
    }

    public static final class Builder {
        private Message message;
        private SendMessageConfiguration configuration;
        private Map<String, Object> metadata;

        private List<ConsumerTool> consumerTools = List.of();

        public Builder consumerTools(List<ConsumerTool> tools) {
            consumerTools = List.copyOf(tools);
            return this;
        }

        private Builder() {}

        public Builder message(Message message) {
            this.message = message;
            return this;
        }

        public Builder data(Map<String, Object> data) {
            this.message = Message.builder().parts(List.of(Part.data(data))).build();
            return this;
        }

        public Builder configuration(SendMessageConfiguration configuration) {
            this.configuration = configuration;
            return this;
        }

        public Builder returnImmediately(boolean returnImmediately) {
            SendMessageConfiguration cfg = this.configuration != null
                    ? this.configuration
                    : new SendMessageConfiguration();
            cfg.setReturnImmediately(returnImmediately);
            this.configuration = cfg;
            return this;
        }

        public Builder metadata(Map<String, Object> metadata) {
            this.metadata = metadata;
            return this;
        }

        public SendMessageRequest build() {
            if (message == null) {
                throw new IllegalArgumentException("message must not be null");
            }
            return new SendMessageRequest(this);
        }
    }
}
