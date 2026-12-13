package com.whippet.corgi.sdk;

import java.util.List;

/**
 * Optional configuration block for {@link SendMessageRequest}.
 */
public final class SendMessageConfiguration {
    private Boolean returnImmediately;
    private List<String> acceptedOutputModes;
    private Integer historyLength;

    public SendMessageConfiguration() {}

    public static Builder builder() {
        return new Builder();
    }

    public Boolean getReturnImmediately() {
        return returnImmediately;
    }

    public void setReturnImmediately(Boolean returnImmediately) {
        this.returnImmediately = returnImmediately;
    }

    public List<String> getAcceptedOutputModes() {
        return acceptedOutputModes;
    }

    public void setAcceptedOutputModes(List<String> acceptedOutputModes) {
        this.acceptedOutputModes = acceptedOutputModes;
    }

    public Integer getHistoryLength() {
        return historyLength;
    }

    public void setHistoryLength(Integer historyLength) {
        this.historyLength = historyLength;
    }

    public static final class Builder {
        private Boolean returnImmediately;
        private List<String> acceptedOutputModes;
        private Integer historyLength;

        private Builder() {}

        public Builder returnImmediately(Boolean returnImmediately) {
            this.returnImmediately = returnImmediately;
            return this;
        }

        public Builder acceptedOutputModes(List<String> acceptedOutputModes) {
            this.acceptedOutputModes = acceptedOutputModes;
            return this;
        }

        public Builder historyLength(Integer historyLength) {
            this.historyLength = historyLength;
            return this;
        }

        public SendMessageConfiguration build() {
            SendMessageConfiguration cfg = new SendMessageConfiguration();
            cfg.setReturnImmediately(returnImmediately);
            cfg.setAcceptedOutputModes(acceptedOutputModes);
            cfg.setHistoryLength(historyLength);
            return cfg;
        }
    }
}
