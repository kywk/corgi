import { useId, useLayoutEffect, useRef, useState } from 'react';
import { Button } from './primitives.js';

export function SortableList<T extends { id: string; label: string }>({
  label, items, onChange, moveError, disabled = false,
}: {
  label: string;
  items: readonly T[];
  onChange: (next: T[]) => void;
  moveError?: (item: T, to: number) => string | undefined;
  disabled?: boolean;
}) {
  const hint = useId();
  const [drag, setDrag] = useState<{ id: string; button: HTMLButtonElement } | null>(null);
  const [over, setOver] = useState<string | null>(null);
  const [message, setMessage] = useState('');
  const focus = useRef<HTMLButtonElement | null>(null);
  const source = items.findIndex(item => item.id === drag?.id);
  const destination = items.findIndex(item => item.id === over);

  useLayoutEffect(() => {
    focus.current?.focus();
    focus.current = null;
  }, [items]);

  function error(from: number, to: number) {
    if (to < 0 || to >= items.length) return '已到清單邊界';
    if (from === to) return '位置相同';
    return moveError?.(items[from], to);
  }

  function move(from: number, to: number, button: HTMLButtonElement) {
    if (disabled || button.matches(':disabled')) return;
    const reason = error(from, to);
    if (reason) {
      setMessage(reason);
      button.focus();
      return;
    }
    const next = [...items];
    const [moved] = next.splice(from, 1);
    next.splice(to, 0, moved);
    focus.current = button;
    onChange(next);
    setMessage(`${items[from].label} 已移至第 ${to + 1} 位，共 ${items.length} 項。`);
  }

  function cancel() {
    setDrag(null);
    setOver(null);
    setMessage('已取消拖曳。');
  }

  return <div className="ag-sort">
    <div className="ag-hint" id={hint}>拖曳項目或在按鈕上按 ↑、↓ 調整順序，Esc 取消拖曳。</div>
    <ol aria-label={label} aria-describedby={hint} onKeyDown={event => {
      if (event.key === 'Escape' && drag !== null) cancel();
    }}>
      {items.map((item, index) => {
        const target = source >= 0 && over === item.id;
        const reason = target && error(source, index);
        return <li key={item.id} draggable={!disabled && items.length > 1}
          data-drop={target ? reason ? 'invalid' : 'valid' : undefined}
          onDragStart={event => {
            const button = event.currentTarget.querySelector('button')!;
            if (disabled || button.matches(':disabled')) return event.preventDefault();
            event.dataTransfer.effectAllowed = 'move';
            event.dataTransfer.setData('application/x-ag-sort', String(index + 1));
            button.focus();
            setDrag({ id: item.id, button });
            setMessage('');
          }}
          onDragOver={event => {
            if (source < 0 || disabled) return;
            event.preventDefault();
            setOver(item.id);
            event.dataTransfer.dropEffect = error(source, index) ? 'none' : 'move';
          }}
          onDragLeave={event => {
            if (event.relatedTarget instanceof Node && event.currentTarget.contains(event.relatedTarget)) return;
            if (target) setOver(null);
          }}
          onDrop={event => {
            if (!drag || source < 0) return;
            event.preventDefault();
            setDrag(null);
            setOver(null);
            move(source, index, drag.button);
          }}
          onDragEnd={() => { if (drag !== null) cancel(); }}>
          <span>{index + 1}. {item.label}</span>
          <div className="ag-sort-actions">
            {([-1, 1] as const).map(delta => {
              const action = delta < 0 ? '上移' : '下移';
              const blocked = error(index, index + delta);
              return <Button key={delta} disabled={disabled} aria-label={`${action}${item.label}`}
                aria-disabled={!!blocked} title={blocked} aria-describedby={hint}
                onClick={event => move(index, index + delta, event.currentTarget)}
                onKeyDown={event => {
                  if (drag !== null || !['ArrowUp', 'ArrowDown'].includes(event.key)) return;
                  event.preventDefault();
                  move(index, index + (event.key === 'ArrowUp' ? -1 : 1), event.currentTarget);
                }}>{action}</Button>;
            })}
          </div>
        </li>;
      })}
    </ol>
    <div role="status">{source >= 0 && destination >= 0
      ? error(source, destination) ||
        `放開將「${items[source].label}」移至第 ${destination + 1} 位。`
      : message}</div>
  </div>;
}
