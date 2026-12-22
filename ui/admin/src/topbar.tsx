import type { ReactNode } from 'react';
import { message, type Client } from './api';
import { toast } from './components/feedback';
import { navigate } from './router';
import type { ActiveScope, Option } from './scope';

/** 清單尚未載入時保留目前的值，避免選單先顯示成別的項目。 */
function Unlisted({ id, options }: { id: string; options: Option[] }) {
  if (options.some((option) => option.id === id)) return null;
  return <option value={id}>{id ? '載入中…' : '工作區'}</option>;
}

function ScopeSelect({
  label,
  value,
  options,
  all,
  onChange,
}: {
  label: string;
  value: string;
  options: Option[];
  /** 可以不指定單一項目時的選項文字。 */
  all?: string;
  onChange: (id: string) => void;
}) {
  return (
    <select aria-label={label} value={value} onChange={(e) => onChange(e.target.value)}>
      {all && <option value="">{all}</option>}
      {(value || !all) && <Unlisted id={value} options={options} />}
      {options.map((item) => (
        <option key={item.id} value={item.id}>
          {item.name}
        </option>
      ))}
    </select>
  );
}

export function Account({ actor, client, logout }: { actor: string; client: Client; logout: () => void }) {
  async function leave() {
    try {
      await client.call('logoutAdminSession', {});
      logout();
    } catch (err) {
      toast(message(err));
    }
  }
  return (
    <>
      <span className="account">{actor}</span>
      <button type="button" className="quiet" onClick={leave}>
        登出
      </button>
    </>
  );
}

const shortcut = typeof navigator !== 'undefined' && /Mac|iP/.test(navigator.platform) ? '⌘K' : 'Ctrl K';
/** 換範圍時一併清除只屬於原範圍的條件。 */
const cleared = { item: '', query: '', filter: '' };

export function Topbar({
  scope,
  menuOpen,
  onMenu,
  onSearch,
  account,
}: {
  scope: ActiveScope;
  menuOpen: boolean;
  onMenu: () => void;
  onSearch: () => void;
  account: ReactNode;
}) {
  return (
    <header className="topbar">
      <button type="button" className="mobile" aria-expanded={menuOpen} aria-controls="sidebar" onClick={onMenu}>
        選單
      </button>
      <ScopeSelect
        label="工作區"
        value={scope.workspaceId}
        options={scope.workspaces}
        onChange={(workspaceId) => navigate({ workspaceId, projectId: '', ...cleared })}
      />
      <ScopeSelect
        label="專案"
        value={scope.projectId}
        options={scope.projects}
        all="全部專案"
        onChange={(id) => navigate({ projectId: id || 'all', ...cleared })}
      />
      <button type="button" className="search-trigger" onClick={onSearch}>
        搜尋
        <kbd>{shortcut}</kbd>
      </button>
      {account}
    </header>
  );
}
