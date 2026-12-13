import type { AdminRequest } from '../api';
import type { ResourceVersion } from './agent-resources-api';
import type { PackageFiles, ResourcePackage } from './agent-resource-package';

export const selectedPackageFiles = Symbol('selectedPackageFiles');
export const downloadPackageAttachment = Symbol('downloadPackageAttachment');
export interface PackageDownload {
  revision: number;
  load: (digest: string, signal: AbortSignal) => Promise<Blob>;
}

const binary = 'application/octet-stream';
const emptyFiles: PackageFiles = new Map();

export function resourcePackageAPI(request: AdminRequest, resource: (id: string) => string) {
  // Keep browser file handles for the flow from the editor to its saved draft.
  let selection: { id: string; files: PackageFiles } | undefined;
  return {
    keepFiles(id: string, manifest: ResourcePackage | undefined, picked?: PackageFiles) {
      const previous = selection?.id === id ? selection.files : undefined;
      const files = new Map<string, File>();
      for (const { sha256, size_bytes } of manifest?.attachments ?? []) {
        const file = picked?.get(sha256) ?? previous?.get(sha256);
        if (file?.size === size_bytes) files.set(sha256, file);
      }
      selection = files.size ? { id, files } : undefined;
    },
    filesFor(id: string) {
      return selection?.id === id ? selection.files : emptyFiles;
    },
    clearFiles(id: string) {
      if (selection?.id === id) selection = undefined;
    },
    upload(id: string, draftVersion: number, digest: string, file: File, signal?: AbortSignal) {
      return request<void>(`${resource(id)}/draft/attachments/${encodeURIComponent(digest)}?expected_draft_version=${draftVersion}`,
        { method: 'PUT', headers: { 'Content-Type': binary }, body: file, signal });
    },
    withDownload(version: ResourceVersion): ResourceVersion {
      const settings = version.settings;
      if (!settings?.package || version.content_purged) return version;
      const path = `${resource(version.resource_id)}/versions/${version.revision}/attachments`;
      return {
        ...version,
        settings: {
          ...settings,
          [downloadPackageAttachment]: {
            revision: version.revision,
            load: (digest, signal) => request<Blob>(`${path}/${encodeURIComponent(digest)}`,
              { signal, headers: { Accept: binary } }, response => response.blob()),
          },
        },
      };
    },
  };
}
