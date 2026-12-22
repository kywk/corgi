import { useEffect, useRef, useState, type RefObject } from 'react';

export interface MenuItem {
  label: string;
  danger?: boolean;
  onSelect: () => void;
}

/** 開啟時貼齊按鈕，下方放不下就往上開；捲動或縮放時收合。 */
function usePlacement(open: boolean, trigger: RefObject<HTMLButtonElement | null>, menu: RefObject<HTMLDivElement | null>) {
  useEffect(() => {
    const element = menu.current;
    if (!open || !element) return;
    const anchor = trigger.current!.getBoundingClientRect();
    element.showPopover();
    const below = anchor.bottom + element.offsetHeight + 8 < innerHeight;
    element.style.top = `${below ? anchor.bottom + 4 : Math.max(8, anchor.top - element.offsetHeight - 4)}px`;
    element.style.left = `${Math.max(8, anchor.right - element.offsetWidth)}px`;
    element.querySelector('button')?.focus();
    const close = () => element.hidePopover();
    window.addEventListener('scroll', close, { capture: true, once: true });
    window.addEventListener('resize', close, { once: true });
    return () => {
      window.removeEventListener('scroll', close, { capture: true });
      window.removeEventListener('resize', close);
    };
  }, [open, trigger, menu]);
}

/** 方向鍵、Home、End 在項目間移動，Tab 離開選單。 */
function moveFocus(event: React.KeyboardEvent<HTMLElement>, close: () => void) {
  const buttons = [...event.currentTarget.querySelectorAll('button')];
  const at = buttons.indexOf(document.activeElement as HTMLButtonElement);
  const next = { ArrowDown: at + 1, ArrowUp: at - 1, Home: 0, End: -1 }[event.key];
  if (event.key === 'Tab') return close();
  if (event.key === 'Escape') event.stopPropagation();
  if (next === undefined) return;
  event.preventDefault();
  buttons.at(next % buttons.length)?.focus();
}

function onArrowDown(event: React.KeyboardEvent, open: () => void) {
  if (event.key !== 'ArrowDown') return;
  event.preventDefault();
  open();
}

const dots = (
  <svg width="18" height="18" viewBox="0 0 24 24" aria-hidden="true" fill="currentColor">
    <circle cx="5" cy="12" r="1.8" />
    <circle cx="12" cy="12" r="1.8" />
    <circle cx="19" cy="12" r="1.8" />
  </svg>
);

/** 選單內容只在開啟時才建立，長清單不必預先產生每列的動作。 */
export function Menu({ label, items }: { label: string; items: MenuItem[] }) {
  const [open, setOpen] = useState(false);
  const trigger = useRef<HTMLButtonElement>(null);
  const menu = useRef<HTMLDivElement>(null);
  const openedBefore = useRef(false);

  usePlacement(open, trigger, menu);

  if (!items.length) return null;

  function close() {
    trigger.current?.focus();
    menu.current?.hidePopover();
  }
  function select(item: MenuItem) {
    close();
    item.onSelect();
  }
  return (
    <>
      <button
        ref={trigger}
        type="button"
        className="icon-button"
        aria-label={label}
        aria-haspopup="menu"
        aria-expanded={open}
        // 點擊前瀏覽器已先收合選單，要記住原本是否開啟才不會立刻重開。
        onPointerDown={() => (openedBefore.current = open)}
        onClick={() => {
          setOpen(!openedBefore.current);
          openedBefore.current = false;
        }}
        onKeyDown={(event) => onArrowDown(event, () => setOpen(true))}
      >
        {dots}
      </button>
      {open && (
        <div
          ref={menu}
          popover="auto"
          role="menu"
          aria-label={label}
          className="menu"
          onKeyDown={(event) => moveFocus(event, close)}
          onToggle={(event) => setOpen(event.newState === 'open')}
        >
          {items.map((item) => (
            <button key={item.label} type="button" role="menuitem" className={item.danger ? 'danger' : undefined} onClick={() => select(item)}>
              {item.label}
            </button>
          ))}
        </div>
      )}
    </>
  );
}
