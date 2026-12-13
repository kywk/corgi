export interface ResourceAttachment {
  path: string;
  size_bytes: number;
  sha256: string;
}

export interface ResourcePackage {
  host_type: string;
  version: string;
  entrypoint: string;
  sha256: string;
  attachments: ResourceAttachment[];
}

export type PackageHeader = Pick<ResourcePackage, 'host_type' | 'version' | 'entrypoint'>;
export type PackageFiles = ReadonlyMap<string, File>;
export type PackageFileRow = Pick<ResourceAttachment, 'path' | 'size_bytes'> & { key: number } &
  ({ sha256: string } | { file: File });

export const packageFileLimit = 16;
const fileByteLimit = 8_388_608;
const packageByteLimit = 33_554_432;
const utf8 = new TextEncoder();

export class PackageFileError extends Error {}

export function packageSizeProblem(sizes: number[]) {
  if (!sizes.length || sizes.length > packageFileLimit) return '請選擇 1 至 16 個附件。';
  if (sizes.some(size => size < 1 || size > fileByteLimit)) return '每個附件必須介於 1 位元組與 8 MiB。';
  if (sizes.reduce((total, size) => total + size, 0) > packageByteLimit) return '附件總大小上限為 32 MiB。';
}

async function sha256(bytes: BufferSource) {
  const subtle = globalThis.crypto?.subtle;
  if (!subtle) throw new PackageFileError('此瀏覽器環境無法計算 SHA-256。請透過 HTTPS 或 localhost 開啟管理台。');
  const digest = await subtle.digest('SHA-256', bytes);
  return Array.from(new Uint8Array(digest), byte => byte.toString(16).padStart(2, '0')).join('');
}

export async function fileSHA256(file: File) {
  const bytes = await file.arrayBuffer().catch(() => {
    throw new PackageFileError(`無法讀取「${file.name}」。請重新選取檔案。`);
  });
  return sha256(bytes);
}

export async function packageSHA256(manifest: Omit<ResourcePackage, 'sha256'>, text: string, tools: string[]) {
  const textDigest = await sha256(utf8.encode(text));
  const rows = [
    'corgi-agent-resource-package-v1',
    [manifest.host_type, manifest.entrypoint, manifest.version, textDigest].join('\t'),
    'tools\t' + tools.length,
    ...tools,
    'attachments\t' + manifest.attachments.length,
    ...manifest.attachments.map(({ path, size_bytes, sha256 }) => [path, size_bytes, sha256].join('\t')),
  ];
  return sha256(utf8.encode(rows.join('\n') + '\n'));
}

export async function buildResourcePackage(header: PackageHeader, rows: PackageFileRow[], text: string, tools: string[]) {
  const attachments = await Promise.all(rows.map(async row => ({
    path: row.path,
    size_bytes: row.size_bytes,
    sha256: 'file' in row ? await fileSHA256(row.file) : row.sha256,
  })));
  const manifest = { ...header, attachments };
  const files = new Map<string, File>();
  rows.forEach((row, index) => {
    if ('file' in row) files.set(attachments[index].sha256, row.file);
  });
  return { manifest: { ...manifest, sha256: await packageSHA256(manifest, text, tools) }, files };
}
