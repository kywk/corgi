import type { ResourceKind } from './agent-resources-api';
import type { ResourcePackage } from './agent-resource-package';

export interface AgentResourceEntryMetadata {
  kind: ResourceKind;
  source: string;
  trust: 'platform' | 'project';
  required: boolean;
  ref?: { resource_id: string; revision: number };
  manual_id?: string;
  text_sha256: string;
  text_size_bytes: number;
  package?: ResourcePackage;
}

export interface AgentResourceManifestMetadata {
  manifest_version: number;
  resolver_version: number;
  manifest_sha256: string;
  resolved_text_size_bytes: number;
  entries: AgentResourceEntryMetadata[];
}

export interface AgentResourceDelivery {
  attempt_id: string;
  node_id: string;
  dispatched_at: string;
  loaded_event?: {
    event_id: string;
    manifest_sha256: string;
    status: 'loaded' | 'failed';
    error_code?: string;
    reported_at: string;
  };
}

export interface NodeAgentResourceCapabilities {
  manifest_versions: number[];
  content_formats: string[];
  max_resolved_text_bytes: number;
}
