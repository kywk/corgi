import { useEffect, useRef, useState } from 'react';
import type { RefObject } from 'react';
import { Button, Field, Notice } from '@agent-gateway/ui';
import { useAdminAction } from '../components';
import { fileSHA256, PackageFileError, packageFileLimit } from './agent-resource-package';
import type { PackageFiles, ResourceAttachment, ResourcePackage } from './agent-resource-package';
import type { PackageDownload, resourcePackageAPI } from './agent-resource-package-api';
import { describeResourceError, resourceNeedsReload } from './agent-resources-api';

export function ResourceDraftAttachments({ packages, manifest, id, draftVersion, locked, busy, run, announce, headingRef }: {
  packages: ReturnType<typeof resourcePackageAPI>;
  manifest: ResourcePackage;
  id: string;
  draftVersion: number;
  locked: boolean;
  busy: boolean;
  run: (action: () => Promise<void>) => Promise<void>;
  announce: (message: string) => void;
  headingRef: RefObject<HTMLHeadingElement | null>;
}) {
  const [files, setFiles] = useState<PackageFiles>(() => packages.filesFor(id));
  const [receipts, setReceipts] = useState(() => new Map<string, string | null>());
  const [selectionError, setSelectionError] = useState<string>();
  const lifetime = useRef<AbortController>(undefined);
  useEffect(() => {
    const controller = new AbortController();
    lifetime.current = controller;
    return () => controller.abort();
  }, []);
  const pending = new Map<string, File>();
  for (const { sha256, size_bytes } of manifest.attachments) {
    const file = files.get(sha256);
    if (file?.size === size_bytes && receipts.get(sha256) !== null) pending.set(sha256, file);
  }

  function selectFiles(picked: File[]) {
    setSelectionError(undefined);
    if (picked.length > packageFileLimit) {
      setSelectionError('每次最多可選取 16 個附件。');
      return;
    }
    void run(async () => {
      const signal = lifetime.current?.signal;
      try {
        const declared = new Map(manifest.attachments.map(({ sha256, size_bytes }) => [sha256, size_bytes]));
        const sizes = new Set(declared.values());
        const digests = await Promise.all(picked.map(file => sizes.has(file.size) ? fileSHA256(file) : undefined));
        if (signal?.aborted) return;
        const matching = new Map<string, File>();
        let unmatched = 0;
        picked.forEach((file, index) => {
          const digest = digests[index];
          if (digest && declared.get(digest) === file.size) matching.set(digest, file);
          else unmatched += 1;
        });
        packages.keepFiles(id, manifest, matching);
        setFiles(packages.filesFor(id));
        if (unmatched) setSelectionError(`${unmatched} 個檔案的大小或 SHA-256 與清單不符。請重新選取原始檔案。`);
        if (matching.size) announce(`已比對 ${matching.size} 個檔案。可上傳到草稿版本 ${draftVersion}。`);
      } catch (error) {
        if (!(error instanceof PackageFileError)) throw error;
        setSelectionError(error.message);
      }
    });
  }

  function upload() {
    void run(async () => {
      const attempts = [...pending];
      const signal = lifetime.current?.signal;
      const results = await Promise.allSettled(attempts.map(([digest, file]) => packages.upload(id, draftVersion, digest, file, signal)));
      if (signal?.aborted) return;
      const next = new Map(receipts);
      let uploaded = 0;
      let reloadError: unknown;
      results.forEach((result, index) => {
        const [digest] = attempts[index];
        if (result.status === 'fulfilled') {
          next.set(digest, null);
          uploaded += 1;
        } else {
          next.set(digest, describeResourceError(result.reason));
          if (resourceNeedsReload(result.reason)) reloadError ??= result.reason;
        }
      });
      setReceipts(next);
      if (reloadError) throw reloadError;
      const failed = attempts.length - uploaded;
      if (failed) {
        announce(`已上傳 ${uploaded} 個檔案，${failed} 個檔案可重試。`);
      } else {
        headingRef.current?.focus();
        announce('選取的附件已上傳。請執行預檢。');
      }
    });
  }

  return <div className="resource-package-upload ag-stack">
    <h4 ref={headingRef} tabIndex={-1}>草稿附件</h4>
    <Field label="重新選取原始檔案" hint={`上傳目標為草稿版本 ${draftVersion}。預檢可確認已驗證的附件。`} error={selectionError}>
      {control => <input {...control} name="draft_attachment_files" type="file" multiple disabled={locked || busy}
        onChange={event => {
          const input = event.currentTarget;
          const picked = Array.from(input.files ?? []);
          input.value = '';
          if (picked.length) selectFiles(picked);
        }} />}
    </Field>
    <ul className="resource-package-files" role="list">
      {manifest.attachments.map(({ path, sha256 }) => {
        const receipt = receipts.get(sha256);
        return <li className="resource-package-file-action" key={path}>
          <code>{path}</code>
          <span className={receipt === null ? 'admin-success' : 'ag-hint'}>
            {receipt === null ? '已上傳' : receipt ? '上傳失敗' : pending.has(sha256) ? '可上傳' : '未選取本機檔案'}
          </span>
          {receipt ? <p className="ag-hint">{receipt}</p> : null}
        </li>;
      })}
    </ul>
    {pending.size ? <div className="ag-actions">
      <Button disabled={locked || busy} onClick={upload}>
        {[...pending.keys()].some(digest => receipts.has(digest)) ? '重試上傳附件' : '上傳附件'}
      </Button>
    </div> : null}
  </div>;
}

export function PackageAttachmentDownload({ attachment, download }: { attachment: ResourceAttachment; download: PackageDownload }) {
  const { busy, failure, run } = useAdminAction();
  const controller = useRef<AbortController>(undefined);
  const [status, setStatus] = useState('');
  useEffect(() => () => controller.current?.abort(), []);

  return <>
    <Button compact disabled={busy} aria-label={`下載附件 v${download.revision} ${attachment.path}`} onClick={() => {
      void run(async () => {
        setStatus('');
        const attempt = new AbortController();
        controller.current = attempt;
        try {
          const blob = await download.load(attachment.sha256, attempt.signal);
          attempt.signal.throwIfAborted();
          const url = URL.createObjectURL(blob);
          const link = document.createElement('a');
          link.href = url;
          link.download = attachment.path.split('/').at(-1) ?? attachment.path;
          link.click();
          window.setTimeout(() => URL.revokeObjectURL(url), 30_000);
          setStatus('下載已開始。');
        } finally {
          controller.current = undefined;
        }
      });
    }}>{busy ? '下載中…' : '下載附件'}</Button>
    {failure ? <Notice message={describeResourceError(failure)} /> : null}
    <span className="ag-sr-only" role="status">{status}</span>
  </>;
}
