import { useId, useRef, useState } from 'react';
import { Button, Field } from '@agent-gateway/ui';
import { field, idHint, identifier, isIdentifier, TextField } from './components';
import { packageSizeProblem } from './agent-resource-package';
import type { PackageFileRow, PackageHeader, ResourcePackage } from './agent-resource-package';
import './agent-resource-package.css';

const pathPart = '[A-Za-z0-9_][A-Za-z0-9._\\-]{0,127}';
const pathPattern = `${pathPart}(?:/${pathPart})*`;
const relativePath = new RegExp(`^(?:${pathPattern})$`);
const hostField = 'package_host_type';
const versionField = 'package_version';
const entryField = 'package_entrypoint';
const filesField = 'package_files';
const pathField = (key: number) => 'package_path_' + key;

export function readPackageHeader(data: FormData, rows: PackageFileRow[]): PackageHeader | { field: string; message: string } {
  const host_type = field(data, hostField);
  const version = field(data, versionField);
  if (!isIdentifier(host_type)) return { field: hostField, message: idHint };
  if (!isIdentifier(version)) return { field: versionField, message: idHint };
  const sizeProblem = packageSizeProblem(rows.map(row => row.size_bytes));
  if (sizeProblem) return { field: filesField, message: sizeProblem };
  const paths: string[] = [];
  for (const row of rows) {
    if (row.path.length > 255 || !relativePath.test(row.path)) {
      return { field: pathField(row.key), message: '請輸入有效的 ASCII 相對路徑。' };
    }
    const path = row.path.toLowerCase();
    if (paths.some(other => path === other || path.startsWith(other + '/') || other.startsWith(path + '/'))) {
      return { field: pathField(row.key), message: '附件路徑重複，或與另一個檔案的目錄路徑衝突。' };
    }
    paths.push(path);
  }
  const entry = rows.find(row => String(row.key) === field(data, entryField));
  return entry ? { host_type, version, entrypoint: entry.path }
    : { field: entryField, message: '請從附件中選擇入口檔案。' };
}

function clearPathValidity(form: HTMLFormElement | null) {
  for (const input of form?.querySelectorAll<HTMLInputElement>('input[name^="package_path_"]') ?? []) {
    input.setCustomValidity('');
    input.removeAttribute('aria-invalid');
  }
}

export function ResourcePackageEditor({ manifest, rows, setRows, hidden }: {
  manifest?: ResourcePackage;
  rows: PackageFileRow[];
  setRows: (rows: PackageFileRow[]) => void;
  hidden: boolean;
}) {
  const fieldsId = useId();
  const [enabled, setEnabled] = useState(Boolean(manifest));
  const [fileError, setFileError] = useState<string>();
  const nextKey = useRef(rows.length);
  return <fieldset className="admin-fields resource-package-editor" hidden={hidden} disabled={hidden}>
    <legend>Skill 套件</legend>
    <label className="admin-check">
      <input type="checkbox" name="package" checked={enabled} aria-controls={fieldsId}
        onChange={event => setEnabled(event.currentTarget.checked)} />
      附加套件清單
    </label>
    <fieldset id={fieldsId} className="admin-fields ag-stack" disabled={!enabled} hidden={!enabled}>
      <legend className="ag-sr-only">套件清單與附件</legend>
      <p className="ag-hint">套件草稿須由具名管理者儲存，並由另一位具名管理者覆核。儲存後可上傳已選檔案。</p>
      <div className="resource-editor-fields">
        <TextField label="宿主類型" name={hostField} defaultValue={manifest?.host_type}
          hint={idHint} required {...identifier} autoCorrect="off" />
        <TextField label="套件版本" name={versionField} defaultValue={manifest?.version}
          hint={idHint} required {...identifier} autoCorrect="off" />
      </div>
      <Field label="新增附件" hint="最多 16 個檔案，每檔 8 MiB，總計 32 MiB。" error={fileError} required={!rows.length}>
        {control => <input {...control} name={filesField} type="file" multiple onChange={event => {
          const input = event.currentTarget;
          const picked = Array.from(input.files ?? []);
          input.value = '';
          if (!picked.length) return;
          const sizeProblem = packageSizeProblem([...rows.map(row => row.size_bytes), ...picked.map(file => file.size)]);
          setFileError(sizeProblem);
          if (sizeProblem) return;
          setRows([...rows, ...picked.map(file => ({
            key: nextKey.current++, path: file.name, size_bytes: file.size, file,
          }))]);
        }} />}
      </Field>
      {rows.length ? <ul className="resource-package-files" role="list">
        {rows.map(row => <li className="resource-package-path-row" key={row.key}>
          <TextField label="套件內路徑" name={pathField(row.key)} value={row.path} required maxLength={255}
            hint={('file' in row ? row.file.name + ' · ' : '') + row.size_bytes.toLocaleString('zh-TW') + ' 位元組'}
            pattern={pathPattern} autoCapitalize="none" autoCorrect="off" spellCheck={false}
            onChange={event => {
              const path = event.currentTarget.value;
              clearPathValidity(event.currentTarget.form);
              setRows(rows.map(item => item.key === row.key ? { ...item, path } : item));
            }} />
          <Button compact variant="quiet" aria-label={`移除附件 ${row.path || row.key + 1}`} onClick={event => {
            const form = event.currentTarget.form;
            clearPathValidity(form);
            const picker = form?.elements.namedItem(filesField);
            if (picker instanceof HTMLInputElement) picker.focus();
            setFileError(undefined);
            setRows(rows.filter(item => item.key !== row.key));
          }}>移除附件</Button>
        </li>)}
      </ul> : null}
      <Field label="入口檔案" required>{control => <select {...control} name={entryField}
        defaultValue={rows.find(row => row.path === manifest?.entrypoint)?.key ?? ''}
        onChange={event => event.currentTarget.setCustomValidity('')}>
        <option value="">選擇入口檔案</option>
        {rows.map(row => <option key={row.key} value={row.key}>{row.path || '尚未命名的附件'}</option>)}
      </select>}</Field>
      {rows.length ? <p className="ag-hint">路徑使用英數或底線開頭的 ASCII 檔名，可用斜線指定子目錄。</p> : null}
    </fieldset>
  </fieldset>;
}
