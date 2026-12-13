package com.whippet.corgi.sdk;

import java.util.Collections;
import java.util.List;
import java.util.Map;

/**
 * A2A 1.0 Agent Card returned by {@code GET /.well-known/agent-card.json}.
 */
public final class AgentCard {
    private String name;
    private String description;
    private String version;
    private AgentCapabilities capabilities;
    private List<AgentInterface> supportedInterfaces;
    private List<Map<String, Object>> skills;
    private List<String> defaultInputModes;
    private List<String> defaultOutputModes;

    public AgentCard() {}

    public String getName() {
        return name;
    }

    public void setName(String name) {
        this.name = name;
    }

    public String getDescription() {
        return description;
    }

    public void setDescription(String description) {
        this.description = description;
    }

    public String getVersion() {
        return version;
    }

    public void setVersion(String version) {
        this.version = version;
    }

    public AgentCapabilities getCapabilities() {
        return capabilities;
    }

    public void setCapabilities(AgentCapabilities capabilities) {
        this.capabilities = capabilities;
    }

    public List<AgentInterface> getSupportedInterfaces() {
        return supportedInterfaces != null ? supportedInterfaces : Collections.emptyList();
    }

    public void setSupportedInterfaces(List<AgentInterface> supportedInterfaces) {
        this.supportedInterfaces = supportedInterfaces;
    }

    public List<Map<String, Object>> getSkills() {
        return skills != null ? skills : Collections.emptyList();
    }

    public void setSkills(List<Map<String, Object>> skills) {
        this.skills = skills;
    }

    public List<String> getDefaultInputModes() {
        return defaultInputModes != null ? defaultInputModes : Collections.emptyList();
    }

    public void setDefaultInputModes(List<String> defaultInputModes) {
        this.defaultInputModes = defaultInputModes;
    }

    public List<String> getDefaultOutputModes() {
        return defaultOutputModes != null ? defaultOutputModes : Collections.emptyList();
    }

    public void setDefaultOutputModes(List<String> defaultOutputModes) {
        this.defaultOutputModes = defaultOutputModes;
    }

    public static final class AgentInterface {
        private String url;
        private String protocolBinding;
        private String protocolVersion;

        public AgentInterface() {}

        public AgentInterface(String url, String protocolBinding, String protocolVersion) {
            this.url = url;
            this.protocolBinding = protocolBinding;
            this.protocolVersion = protocolVersion;
        }

        public String getUrl() {
            return url;
        }

        public void setUrl(String url) {
            this.url = url;
        }

        public String getProtocolBinding() {
            return protocolBinding;
        }

        public void setProtocolBinding(String protocolBinding) {
            this.protocolBinding = protocolBinding;
        }

        public String getProtocolVersion() {
            return protocolVersion;
        }

        public void setProtocolVersion(String protocolVersion) {
            this.protocolVersion = protocolVersion;
        }
    }

    public static final class AgentCapabilities {
        private boolean streaming;
        private boolean pushNotifications;
        private boolean stateTransitionHistory;

        public AgentCapabilities() {}

        public boolean isStreaming() {
            return streaming;
        }

        public void setStreaming(boolean streaming) {
            this.streaming = streaming;
        }

        public boolean isPushNotifications() {
            return pushNotifications;
        }

        public void setPushNotifications(boolean pushNotifications) {
            this.pushNotifications = pushNotifications;
        }

        public boolean isStateTransitionHistory() {
            return stateTransitionHistory;
        }

        public void setStateTransitionHistory(boolean stateTransitionHistory) {
            this.stateTransitionHistory = stateTransitionHistory;
        }
    }
}
