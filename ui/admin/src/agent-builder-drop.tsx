import { useId, useState } from 'react';
import { Button } from '@agent-gateway/ui';
import './agent-builder.css';

export function DropAction({ label, choice, onApply, sourceId, targetOnly }: {
  label: string; choice?: string; sourceId?: string; targetOnly?: boolean; onApply: () => void;
}) {
  const localId = useId();
  const id = sourceId ?? localId;
  const [over, setOver] = useState(false);
  const type = 'application/x-corgi-choice-' + id.toLowerCase();
  return <div className="builder-action">
    {choice && !targetOnly ? <span draggable className="builder-source" onDragStart={event => {
      event.dataTransfer.effectAllowed = 'copy';
      event.dataTransfer.setData(type, id);
    }} onDragEnd={() => setOver(false)}>⠿ {choice}</span> : null}
    <div className="builder-drop" data-over={over} onDragOver={event => {
      if (!choice || !event.dataTransfer.types.includes(type)) return;
      event.preventDefault();
      event.dataTransfer.dropEffect = 'copy';
      setOver(true);
    }} onDragLeave={() => setOver(false)} onDrop={event => {
      event.preventDefault();
      setOver(false);
      if (choice && event.dataTransfer.getData(type) === id && !event.currentTarget.closest('fieldset:disabled')) onApply();
    }}>
      {choice && <span className="ag-hint">{targetOnly ? '拖入所選模型或' : '拖到這裡或'}</span>}
      <Button compact disabled={!choice} onClick={onApply}>{label}</Button>
    </div>
  </div>;
}
