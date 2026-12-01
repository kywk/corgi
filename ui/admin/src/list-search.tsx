import type { Ref } from 'react';

export function ListSearch({ entity, query, onChange, matches, total, inputRef }: {
  entity: string; query: string; onChange: (value: string) => void;
  matches: number; total: number; inputRef?: Ref<HTMLInputElement>;
}) {
  return <div className="project-toolbar">
    <label className="project-search"><span className="ag-sr-only">搜尋 {entity} 名稱或 ID</span>
      <input type="search" ref={inputRef} placeholder="搜尋名稱或 ID" value={query}
        onChange={event => onChange(event.target.value)} />
    </label>
    <span className="project-results" role="status">{query.trim()
      ? `符合 ${matches.toLocaleString('zh-TW')}／${total.toLocaleString('zh-TW')} 個 ${entity}`
      : `共 ${total.toLocaleString('zh-TW')} 個 ${entity}`}</span>
  </div>;
}
