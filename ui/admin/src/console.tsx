import { DataEndpoints } from './overview';
import { useEffect, useRef, useState } from 'react';
import { message, type Client, type Fields, type KeyEntry } from './api';
import { FormFields, label, parseForm } from './form';
import { routes } from './generated/admin-routes';
import { context, type Action, type Page } from './pages';
import { matchesKeyLifecycle, type KeyLifecycleFilter } from './keys/key-lifecycle';
import { UpstreamAgentsPage } from './upstream/UpstreamAgentsPage';

function display(value: unknown): string {
  if (value == null) return '—';
  if (typeof value === 'boolean') return value ? '是' : '否';
  if (Array.isArray(value)) return value.map(display).join('、') || '—';
  if (typeof value === 'object') return Object.values(value).map(display).join(' · ');
  return String(value);
}

export function availableActions(page: Page, row: Fields, actor: string) {
  if (page.list === 'listReleaseReviews' && (row.status !== 'pending' || row.requestedBy === actor))
    return [];
  if (page.list === 'listWorkspaceKeys' && !row.lineageId) return [];
  return page.row;
}

function Editor({
  action: [id, title],
  initial,
  scope,
  client,
  close,
  refresh,
}: {
  action: Action;
  initial: Fields;
  scope: Fields;
  client: Client;
  close: () => void;
  refresh: () => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [result, setResult] = useState<unknown>();
  useEffect(() => {
    dialog.current?.showModal();
  }, []);
  return (
    <dialog ref={dialog} onCancel={(e) => (busy ? e.preventDefault() : close())} aria-label={title}>
      <h2>{title}</h2>
      {result !== undefined ? (
        <>
          <p>操作成功。若含一次性憑證，請先安全保存再關閉。</p>
          <pre>{JSON.stringify(result, null, 2)}</pre>
          <button onClick={close}>關閉</button>
        </>
      ) : (
        <form
          onSubmit={async (event) => {
            event.preventDefault();
            if (busy) return;
            setBusy(true);
            setError('');
            try {
              const { values, body } = parseForm(id, new FormData(event.currentTarget));
              if (initial.idempotencyKey) values.idempotencyKey = initial.idempotencyKey;
              const response = await client.execute(id, values, body);
              setResult(response ?? '完成');
              if (routes[id].method !== 'GET') refresh();
            } catch (err) {
              setError(message(err));
            } finally {
              setBusy(false);
            }
          }}
        >
          <FormFields id={id} initial={initial} client={client} scope={scope} />
          {error && <p role="alert">{error}</p>}
          <footer>
            <button type="button" disabled={busy} onClick={close}>
              取消
            </button>
            <button className="primary" disabled={busy}>
              {busy ? '處理中…' : '確認' + title}
            </button>
          </footer>
        </form>
      )}
    </dialog>
  );
}

export function ResourcePage({
  page,
  client,
  scope,
  actor,
  refreshMenus,
}: {
  page: Page;
  client: Client;
  scope: Fields;
  actor: string;
  refreshMenus: () => void;
}) {
  const [data, setData] = useState<unknown>();
  const [error, setError] = useState('');
  const [query, setQuery] = useState('');
  const [filter, setFilter] = useState<KeyLifecycleFilter>('');
  const [version, setVersion] = useState(0);
  const [params, setParams] = useState<Fields>({});
  const [editor, setEditor] = useState<{ action: Action; initial: Fields }>();
  const { workspaceId, projectId } = scope;
  const needsWorkspace = page.scope === 'workspace' || page.scope === 'project';
  const missing = (needsWorkspace && !workspaceId) || (page.scope === 'project' && !projectId);
  const customUpstream = page.list === 'listUpstreamAgents' && !missing;

  useEffect(() => {
    if (missing || customUpstream) return;
    const abort = new AbortController();
    setData(undefined);
    setError('');
    const values = {
      ...params,
      workspaceId,
      projectId: page.scope === 'workspace' ? undefined : projectId,
      kind: page.list === 'listProjectAgentResources' ? 'skill' : undefined,
    };
    client
      .execute(page.list, values, undefined, abort.signal)
      .then((result) => {
        if (!abort.signal.aborted) setData(result);
      })
      .catch((err) => {
        if (!abort.signal.aborted) setError(message(err));
      });
    return () => abort.abort();
  }, [page, client, missing, customUpstream, workspaceId, projectId, version, params]);

  function open(action: Action, row: Fields = {}) {
    const initial = context(
      page,
      { ...(page.scope === 'global' ? {} : scope), revision: (data as Fields | undefined)?.revision },
      row,
    );
    if (action[0] === 'requestReleaseReview' && page.target === 'project') initial.projectId = row.id;
    if (action[0] === 'redeliverConsumerEvent') delete initial.id;
    if (action[0] === 'requestSubprojectTransfer') initial.idempotencyKey = crypto.randomUUID();
    setEditor({ action, initial });
  }

  if (customUpstream) {
    return (
      <>
        <UpstreamAgentsPage
          client={client}
          workspaceId={String(workspaceId)}
          projectId={String(projectId)}
          onRequestReview={(agent) => open(['requestReleaseReview', '送交覆核'], agent as Fields)}
        />
        {editor && (
          <Editor
            {...editor}
            scope={scope}
            client={client}
            close={() => setEditor(undefined)}
            refresh={() => setVersion((v) => v + 1)}
          />
        )}
      </>
    );
  }

  const { [page.collection ?? '']: items, ...meta } = (Array.isArray(data) ? {} : (data ?? {})) as Fields;
  const rows: Fields[] = Array.isArray(data) ? data : Array.isArray(items) ? items : [];
  const visible = rows.filter(
    (row) =>
      display(row).toLowerCase().includes(query.toLowerCase()) &&
      (!filter || matchesKeyLifecycle(row as KeyEntry, filter, Date.now())),
  );
  const extra = routes[page.list].parameters.filter(
    (p) => p.location === 'query' && !['workspaceId', 'projectId', 'kind', 'view'].includes(p.name),
  );
  return (
    <main>
      <div className="heading">
        <h1>{page.title}</h1>
        {!missing &&
          page.actions.map((a, i) => (
            <button key={a[0]} className={i ? '' : 'primary'} onClick={() => open(a)}>
              {a[1]}
            </button>
          ))}
      </div>
      {page.hint && <p>{page.hint}</p>}
      {page.target && <p>發布與啟停須送交另一位管理者覆核。</p>}
      {page.list === 'listProjectAgentResources' && (
        <p>先預檢草稿，再依預檢結果請另一位管理者覆核。發布時使用同一份草稿版本與預檢 ID。</p>
      )}
      {missing ? (
        <p>請先選擇{!workspaceId ? '工作區' : '專案'}。</p>
      ) : (
        <section>
          <div className="tools">
            <input
              type="search"
              placeholder="搜尋本頁"
              aria-label="搜尋本頁"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
            />
            {page.list === 'listWorkspaceKeys' && (
              <select aria-label="Key 狀態" onChange={(e) => setFilter(e.target.value as KeyLifecycleFilter)}>
                <option value="">全部狀態</option>
                <option value="expiring">30 天內到期</option>
                <option value="idle">閒置暫停</option>
              </select>
            )}
            <span>{visible.length} 筆</span>
            <button onClick={() => setVersion((v) => v + 1)}>重新整理</button>
          </div>
          {extra.length > 0 && (
            <details>
              <summary>查詢條件</summary>
              <form
                className="filters"
                onSubmit={(e) => {
                  e.preventDefault();
                  setParams(Object.fromEntries(new FormData(e.currentTarget)));
                }}
              >
                {extra.map((p) => (
                  <label key={p.name}>
                    {label(p.name)}
                    <input name={p.name} />
                  </label>
                ))}
                <button>套用</button>
              </form>
            </details>
          )}
          {error ? (
            <p role="alert">{error}</p>
          ) : data === undefined ? (
            <p>載入中…</p>
          ) : (
            <>
              {Object.keys(meta).length > 0 && (
                <details>
                  <summary>統計與版本資訊</summary>
                  <pre>{JSON.stringify(meta, null, 2)}</pre>
                </details>
              )}
              {!visible.length ? (
                <p className="empty">沒有符合條件的資料</p>
              ) : (
                <div className="table">
                  <table>
                    <thead>
                      <tr>
                        {page.columns.map((c) => (
                          <th key={c}>{label(c)}</th>
                        ))}
                        <th>管理</th>
                      </tr>
                    </thead>
                    <tbody>
                      {visible.map((row, i) => (
                        <tr key={i}>
                          {page.columns.map((c) => (
                            <td key={c}>{display(row[c])}</td>
                          ))}
                          <td>
                            {page.target && page.target !== 'project' && typeof row.alias === 'string' && (
                              <DataEndpoints projectId={String(projectId)} alias={row.alias} />
                            )}
                            <details>
                              <summary>詳細資料</summary>
                              <pre>{JSON.stringify(row, null, 2)}</pre>
                            </details>
                            {availableActions(page, row, actor).map((a) => (
                              <button key={a[0]} onClick={() => open(a, row)}>
                                {a[1]}
                              </button>
                            ))}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </>
          )}
        </section>
      )}
      {editor && (
        <Editor
          {...editor}
          scope={scope}
          client={client}
          close={() => setEditor(undefined)}
          refresh={() => {
            setVersion((v) => v + 1);
            if (['listProjects', 'listWorkspaces'].includes(page.list)) refreshMenus();
          }}
        />
      )}
    </main>
  );
}
