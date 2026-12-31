import { useId, useLayoutEffect, useRef, type ReactNode } from 'react';
import { NavIcon, type NavIconName } from '../brand';

export interface Tab<T extends string> {
  id: T;
  title: string;
  icon?: NavIconName;
  count?: number;
}

/**
 * DogStack 分頁。children 為函式時所有面板保持掛載，切換後保留排序、頁碼與輸入。
 */
export function Tabs<T extends string>({
  label,
  tabs,
  value,
  onChange,
  toolbar,
  children,
}: {
  label: string;
  tabs: Tab<T>[];
  value: T;
  onChange: (id: T) => void;
  /** 各分頁共用的條件，放在分頁列與內容之間。 */
  toolbar?: ReactNode;
  children: ReactNode | ((id: T) => ReactNode);
}) {
  const base = useId();
  const list = useRef<HTMLDivElement>(null);
  const each = typeof children === 'function' ? children : undefined;
  const panel = (id: T) => (each ? `${base}-${id}-panel` : `${base}-panel`);
  // 只捲動分頁列，頁面停在原處。
  useLayoutEffect(() => {
    const bar = list.current;
    const tab = bar?.querySelector<HTMLElement>('[aria-selected="true"]');
    if (!bar || !tab) return;
    const [outer, inner] = [bar.getBoundingClientRect(), tab.getBoundingClientRect()];
    if (inner.left < outer.left) bar.scrollLeft -= outer.left - inner.left;
    else if (inner.right > outer.right) bar.scrollLeft += inner.right - outer.right;
  }, [value]);
  function move(event: React.KeyboardEvent<HTMLDivElement>) {
    const at = tabs.findIndex((tab) => tab.id === value);
    const next = { ArrowRight: at + 1, ArrowLeft: at - 1, Home: 0, End: tabs.length - 1 }[event.key];
    if (next === undefined) return;
    event.preventDefault();
    const tab = tabs.at(next % tabs.length)!;
    onChange(tab.id);
    event.currentTarget.querySelector<HTMLElement>(`[data-tab="${tab.id}"]`)?.focus();
  }
  return (
    <>
      <div ref={list} className="ds-tabs" role="tablist" aria-label={label} onKeyDown={move}>
        {tabs.map((tab) => (
          <button
            key={tab.id}
            type="button"
            role="tab"
            className="ds-tab"
            id={`${base}-${tab.id}`}
            data-tab={tab.id}
            aria-selected={tab.id === value}
            aria-controls={panel(tab.id)}
            tabIndex={tab.id === value ? 0 : -1}
            onClick={() => onChange(tab.id)}
          >
            {tab.icon && <NavIcon name={tab.icon} />}
            {tab.title}
            {!!tab.count && <span className="ds-tab-count">{tab.count}</span>}
          </button>
        ))}
      </div>
      {toolbar}
      {each ? (
        tabs.map(({ id }) => (
          <div key={id} role="tabpanel" id={panel(id)} aria-labelledby={`${base}-${id}`} hidden={id !== value}>
            {each(id)}
          </div>
        ))
      ) : (
        <div role="tabpanel" id={panel(value)} aria-labelledby={`${base}-${value}`}>
          {children as ReactNode}
        </div>
      )}
    </>
  );
}
