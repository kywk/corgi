import { NavIcon, SidebarIcon } from './brand';
import type { Navigation } from './sidebar';
import { navigate } from './router';
import type { ActiveScope, Option } from './scope';
import { scope } from './i18n';

const t = scope('shell');

/** 清單尚未載入時保留目前的值，避免選單先顯示成別的項目。 */
function Unlisted({ id, options }: { id: string; options: Option[] }) {
  if (options.some((option) => option.id === id)) return null;
  return <option value={id}>{id ? t('loadingNow') : t('workspace')}</option>;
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

const shortcut = typeof navigator !== 'undefined' && /Mac|iP/.test(navigator.platform) ? '⌘K' : 'Ctrl K';
/** 換範圍時一併清除只屬於原範圍的條件。 */
const cleared = { item: '', query: '', filter: '' };

type Props = { scope: ActiveScope; navigation: Navigation; onSearch: () => void };

export function Topbar({ scope, navigation, onSearch }: Props) {
  const { mobile, expanded, toggle } = navigation;
  const label = mobile ? t('openNav') : expanded ? t('collapse') : t('expand');
  return (
    <header className="topbar">
      <button type="button" className="icon-button" aria-label={label} title={label}
        aria-expanded={expanded} aria-controls="sidebar" onClick={toggle}>
        {mobile ? <NavIcon name="menu" /> : <SidebarIcon expanded={expanded} />}
      </button>
      <ScopeSelect
        label={t('workspace')}
        value={scope.workspaceId}
        options={scope.workspaces}
        all={scope.platform ? t('allWorkspaces') : undefined}
        onChange={(workspaceId) => navigate({ workspaceId: workspaceId || 'all', projectId: workspaceId ? '' : 'all', ...cleared })}
      />
      <ScopeSelect
        label={t('project')}
        value={scope.projectId}
        options={scope.projects}
        all={t('allProjects')}
        onChange={(id) => navigate({ projectId: id || 'all', ...cleared })}
      />
      <button type="button" className="search-trigger" onClick={onSearch}>
        <NavIcon name="search" /> <span>{t('search')}</span>
        <kbd>{shortcut}</kbd>
      </button>
    </header>
  );
}
